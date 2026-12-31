package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

const (
	attempts  = 3
	maxOutput = 8 << 20 // codex prints a model catalog of about 1 MB
)

var (
	probeTimeout = 30 * time.Second
	loginTimeout = time.Minute
	retryBackoff = 500 * time.Millisecond
)

// New returns the adapter for one CLI. Command leaves the working directory to
// the caller, who must run argv in Job.Dir with exactly the returned env.
func New(name domain.CLIName, o Options) (Adapter, error) {
	if o.Home == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("agentcli %s: home directory: %w", name, err)
		}
		o.Home = home
	}
	b := base{name: name, manual: o.Path, home: o.Home, binHome: o.BinHome}
	switch name {
	case domain.CLIClaude:
		return &claude{base: b}, nil
	case domain.CLICodex:
		return newCodex(b)
	case domain.CLIOpenCode:
		return &openCode{base: b}, nil
	case domain.CLIMuse:
		return &muse{base: b}, nil
	case domain.CLIAgy:
		return &agy{base: b}, nil
	}
	return nil, fmt.Errorf("agentcli: unknown CLI %q: %w", name, domain.ErrInvalidInput)
}

type base struct {
	name         domain.CLIName
	manual, home string
	binHome      string // "" = home
}

// CredentialFiles are the files, relative to HOME, that hold a CLI's login.
// They are all a job's fresh HOME starts with.
func CredentialFiles(name domain.CLIName) []string {
	switch name {
	case domain.CLIClaude:
		return []string{".antline/claude_credential.json", ".claude/.credentials.json"}
	case domain.CLICodex:
		return []string{".antline/codex/auth.json"}
	case domain.CLIOpenCode:
		const data = ".local/share/opencode/"
		return []string{data + "auth.json", data + "opencode.db", data + "opencode.db-wal", data + "opencode.db-shm"}
	case domain.CLIMuse:
		return []string{".config/muse/auth.json"}
	case domain.CLIAgy:
		// settings.json is generated.
		return append([]string{".antline/agy_credential.json"}, agyTokenFiles...)
	}
	return nil
}

// env is an allowlist: nothing else from the runner's environment is passed on.
func (b base) env(extra ...string) []string {
	lang := os.Getenv("LANG")
	if lang == "" {
		lang = "C.UTF-8"
	}
	return append([]string{"HOME=" + b.home, "PATH=" + os.Getenv("PATH"), "LANG=" + lang}, extra...)
}

// find resolves the binary: the manual path only if set, else PATH and the
// usual per-user install directories.
func (b base) find() (string, error) {
	candidates := []string{b.manual}
	if b.manual == "" {
		home := b.binHome
		if home == "" {
			home = b.home
		}
		candidates = []string{
			string(b.name),
			filepath.Join(home, ".local", "bin", string(b.name)),
			filepath.Join(home, ".opencode", "bin", string(b.name)),
		}
	}
	var err error
	for _, c := range candidates {
		var p string
		if p, err = exec.LookPath(c); err == nil {
			return filepath.Abs(p)
		}
	}
	return "", fmt.Errorf("%s not found: %w: %w", b.name, domain.ErrUnavailable, err)
}

type call struct {
	bin       string
	args, env []string
	stdin     string
	timeout   time.Duration
	retryExit bool // also retry a non-zero exit (network reads)
}

type output struct{ stdout, stderr string }

func (o output) all() string { return strings.TrimSpace(o.stdout + "\n" + o.stderr) }

// run executes a management command with a timeout. Timeouts (and, if asked,
// failed exits) are retried with exponential backoff.
func run(ctx context.Context, c call) (out output, err error) {
	tries := attempts
	if c.stdin != "" {
		tries = 1 // never resend a credential
	}
	for i := range tries {
		if i > 0 {
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(retryBackoff << (i - 1)):
			}
		}
		var timedOut bool
		out, timedOut, err = runOnce(ctx, c)
		var exit *exec.ExitError
		if err == nil || ctx.Err() != nil || !(timedOut || c.retryExit && errors.As(err, &exit)) {
			break
		}
	}
	return out, err
}

func runOnce(ctx context.Context, c call) (output, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.bin, c.args...)
	cmd.Env, cmd.Dir = c.env, "/" // no repository configuration can be picked up here
	cmd.Stdin = strings.NewReader(c.stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &capped{&stdout}, &capped{&stderr}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	if timedOut {
		err = fmt.Errorf("timed out after %s: %w", c.timeout, context.DeadlineExceeded)
	}
	return output{stdout.String(), stderr.String()}, timedOut, err
}

// capped drops output beyond maxOutput.
type capped struct{ buf *bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	c.buf.Write(p[:min(len(p), maxOutput-c.buf.Len())])
	return len(p), nil
}

type loginState func(ctx context.Context, bin string, env []string) (domain.CLIState, string)

func (b base) check(ctx context.Context, env []string, login loginState) (Status, error) {
	bin, err := b.find()
	if err != nil {
		return Status{State: domain.CLIStateNotInstalled, Detail: err.Error()}, nil
	}
	s := Status{State: domain.CLIStateError, Path: bin}
	out, err := run(ctx, call{bin: bin, args: []string{"--version"}, env: env, timeout: probeTimeout})
	if err != nil {
		s.Detail = fmt.Sprintf("--version: %v: %s", err, firstLine(out.all()))
		return s, ctx.Err()
	}
	s.Version = firstLine(out.stdout)
	s.State, s.Detail = login(ctx, bin, env)
	return s, ctx.Err()
}

// manage runs a login or logout command; the secret never reaches the error.
func (b base) manage(ctx context.Context, env []string, secret string, args ...string) error {
	bin, err := b.find()
	if err != nil {
		return err
	}
	out, err := run(ctx, call{bin: bin, args: args, env: env, stdin: secret, timeout: loginTimeout})
	if err != nil {
		msg := out.all()
		if secret != "" {
			msg = strings.ReplaceAll(msg, strings.TrimSpace(secret), "[redacted]")
		}
		return fmt.Errorf("%s %s: %w: %s", b.name, args[0], err, msg)
	}
	return nil
}

func (b base) list(ctx context.Context, env []string, args ...string) (string, error) {
	bin, err := b.find()
	if err != nil {
		return "", err
	}
	out, err := run(ctx, call{bin: bin, args: args, env: env, timeout: probeTimeout, retryExit: true})
	if err != nil {
		return "", fmt.Errorf("%s models: %w: %s", b.name, err, firstLine(out.all()))
	}
	return out.stdout, nil
}

func (b base) badMethod(method string) error {
	return fmt.Errorf("%s: login method %q is not supported: %w", b.name, method, domain.ErrInvalidInput)
}

func checkSecret(c Credential) error {
	if strings.TrimSpace(c.Secret) == "" {
		return fmt.Errorf("empty secret: %w", domain.ErrInvalidInput)
	}
	return nil
}

// writePrivate replaces path at once with a file only the owner can read
// (CreateTemp makes it 0600).
func writePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	err = errors.Join(werr, tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(tmp.Name()))
	}
	return nil
}

// needFile fails if the runner left out a file the CLI reads.
func needFile(path, what string) error {
	if path == "" {
		return fmt.Errorf("job has no %s file: %w", what, domain.ErrInvalidInput)
	}
	return nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// secretsIn collects credential values from a CLI's JSON credential file. A
// missing or unreadable file yields nothing: there is nothing to redact then.
func secretsIn(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc any
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	var found []string
	var walk func(key string, v any)
	walk = func(key string, v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, x := range v {
				walk(strings.ToLower(k), x)
			}
		case []any:
			for _, x := range v {
				walk(key, x)
			}
		case string:
			if len(v) >= 8 && (strings.Contains(key, "key") || strings.Contains(key, "token") || strings.Contains(key, "secret")) {
				found = append(found, v)
			}
		}
	}
	walk("", doc)
	return found
}

func badMode(m domain.JobMode) error {
	return fmt.Errorf("job mode %q: %w", m, domain.ErrInvalidInput)
}
