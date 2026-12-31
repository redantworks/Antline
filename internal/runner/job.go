package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/workspace"
)

const (
	kindAgent  = "agent"
	kindVerify = "verify"
	kindTest   = "test"
)

// job is one running request.
type job struct {
	req   JobRequest
	dir   *workspace.JobDir
	event func(domain.Event)

	home   string   // fresh for this job
	bundle *os.File // the uploaded base, nil = none
	cgroup *os.File // nil = process group only

	mu       sync.Mutex
	redact   *redact.Redactor
	res      JobResult
	lastText string
}

// runAgent runs one CLI invocation in the prepared job directory.
func (s *server) runAgent(ctx context.Context, j *job) error {
	was, err := s.seed(j.home, j.req.CLI)
	if err != nil {
		return err
	}
	adapter, err := s.adapter(j.req.CLI, j.req.CLIPath, j.home)
	if err != nil {
		return err
	}
	// Files for the CLI live outside the tree it works in.
	meta, err := os.MkdirTemp(s.jobs, "meta-")
	if err != nil {
		return fmt.Errorf("meta dir: %w", err)
	}
	defer os.RemoveAll(meta) // best effort: swept at the next start

	spec := agentcli.Job{
		Dir: j.dir.Dir(), Prompt: j.req.Prompt, Model: j.req.Model, Mode: j.req.Mode,
		Schema: j.req.Schema, MaxSteps: j.req.MaxSteps, PromptFile: filepath.Join(meta, "prompt"),
	}
	if err := os.WriteFile(spec.PromptFile, []byte(spec.Prompt), 0o600); err != nil {
		return fmt.Errorf("prompt file: %w", err)
	}
	if len(spec.Schema) > 0 {
		spec.SchemaFile = filepath.Join(meta, "schema.json")
		if err := os.WriteFile(spec.SchemaFile, spec.Schema, 0o600); err != nil {
			return fmt.Errorf("schema file: %w", err)
		}
	}
	argv, env, stdin, err := adapter.Command(spec)
	// Collected before the run and after it: a CLI may refresh its token.
	secrets := append(s.secrets(s.home, j.home), adapter.Secrets()...)
	j.redact = redact.New(secrets...)
	if err != nil {
		return err
	}

	// stdout is the CLI's protocol; stderr is only kept for the error text.
	out := &lines{emit: func(line []byte, truncated bool) {
		if truncated {
			j.emit(textEvent(domain.EventTypeRaw, string(line)))
			return
		}
		events, err := adapter.Parse(bytes.Clone(line))
		if err != nil {
			events = []domain.Event{textEvent(domain.EventTypeRaw, string(line))}
		}
		for _, e := range events {
			j.emit(e)
		}
	}}
	stderr := &tail{max: maxCheck}
	j.res.ExitCode, err = runGroup(ctx, command{
		argv: argv, dir: j.dir.Dir(), env: append(env, "TMPDIR="+tmpDir(j.home)), stdin: stdin,
		stdout: out, stderr: stderr, cgroup: j.cgroup,
	})
	out.flush()
	secrets = append(append(secrets, s.secrets(s.home, j.home)...), adapter.Secrets()...)
	j.redact = redact.New(secrets...)
	if keepErr := s.keep(j.home, j.req.CLI, was, false); keepErr != nil {
		log.Printf("runner: job %s: %v", j.req.ID, keepErr)
	}
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil // timed out or canceled: the caller reports which
	}
	if j.res.ExitCode != 0 && j.res.Error == "" {
		j.res.Error = strings.TrimSpace(fmt.Sprintf("exit code %d: %s", j.res.ExitCode, stderr.buf))
	}
	if j.res.Error != "" || j.req.Mode != domain.JobModeWrite {
		return nil
	}
	// A patch is pushed to GitHub, and masking would corrupt it: drop it. The
	// new file contents are scanned too, since binary patches are compressed.
	patch, leaked, err := j.dir.DiffScan(ctx, j.redact)
	if err != nil {
		return fmt.Errorf("diff: %w", err)
	}
	for _, secret := range secrets {
		leaked = leaked || (len(secret) >= 8 && bytes.Contains(patch, []byte(secret)))
	}
	if leaked {
		return errors.New("patch contains a credential")
	}
	j.res.Patch = patch
	return nil
}

// emit redacts an event, keeps what the result needs, and sends it on.
func (j *job) emit(e domain.Event) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	if len(e.Data) > 0 {
		e.Data = j.redact.Bytes(e.Data)
		if !json.Valid(e.Data) {
			e.Data = textEvent(e.Type, string(e.Data)).Data
		}
	}
	// Events of an unexpected shape are still forwarded; they only do not
	// count towards the result.
	switch e.Type {
	case domain.EventTypeMessage:
		var d domain.MessageData
		if json.Unmarshal(e.Data, &d) == nil {
			j.lastText = d.Text
		}
	case domain.EventTypeResult:
		var d domain.ResultData
		if json.Unmarshal(e.Data, &d) == nil {
			j.res.Text, j.res.Output = d.Text, d.Output
			if d.IsError {
				j.res.Error = "CLI reported an error: " + d.Text
			}
		}
	case domain.EventTypeUsage:
		// Every adapter reports totals, so the last one wins.
		var u domain.Usage
		if json.Unmarshal(e.Data, &u) == nil {
			j.res.Usage = u
		}
	}
	j.event(e)
}

func textEvent(t domain.EventType, text string) domain.Event {
	data, err := json.Marshal(domain.MessageData{Text: text})
	if err != nil { // cannot happen for a string
		data = nil
	}
	return domain.Event{Type: t, At: time.Now().UTC(), Data: data}
}

// runVerify runs the project's commands and stops at the first failure. They
// are the user's shell lines, so they go through sh.
func (s *server) runVerify(ctx context.Context, j *job) error {
	for _, line := range j.req.Commands {
		out := &tail{max: maxCheck}
		var w io.Writer = out // one writer for both streams keeps their order
		code, err := runGroup(ctx, command{
			argv: []string{"sh", "-c", line}, dir: j.dir.Dir(), env: environ(j.home),
			stdout: w, stderr: w, cgroup: j.cgroup,
		})
		if out.cut { // drop the partial first line: it may hold half a secret
			if _, rest, ok := bytes.Cut(out.buf, []byte("\n")); ok {
				out.buf = rest
			}
		}
		j.res.Checks = append(j.res.Checks, domain.CheckResult{
			Command: line, ExitCode: code, Output: string(j.redact.Bytes(out.buf)),
		})
		j.res.ExitCode = code
		if err != nil {
			return err
		}
		if code != 0 || ctx.Err() != nil {
			break
		}
	}
	return nil
}

// finish redacts the free text of the result.
func (j *job) finish(err error) JobResult {
	if err != nil {
		j.res.Error = err.Error()
		if j.res.ExitCode == 0 {
			j.res.ExitCode = exitFailed
		}
		j.res.Patch = nil
	}
	if j.res.Text == "" {
		j.res.Text = j.lastText
	}
	j.res.Text = string(j.redact.Bytes([]byte(j.res.Text)))
	j.res.Error = string(j.redact.Bytes([]byte(j.res.Error)))
	if len(j.res.Output) > 0 {
		if out := j.redact.Bytes(j.res.Output); json.Valid(out) {
			j.res.Output = out
		} else {
			j.res.Output = nil
		}
	}
	return j.res
}
