package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/redantworks/antline/internal/domain"
)

// openCodeReadOnly leaves only the three reading tools offered to the model.
const openCodeReadOnly = `{"permission":{"*":"deny","read":"allow","glob":"allow","grep":"allow"}}`

type openCode struct {
	base
	usage    domain.Usage
	lastText string
}

// environ disables project config. The variable is undocumented (found in the
// 2.5.1 binary): re-run the M1 isolation check after every OpenCode upgrade.
func (o *openCode) environ(extra ...string) []string {
	return o.env(append([]string{"OPENCODE_DISABLE_PROJECT_CONFIG=1"}, extra...)...)
}

type openCodeIntegration struct {
	ID          string `json:"id"`
	Connections []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	} `json:"connections"`
}

// integrations uses --standalone so that no background server, possibly started
// with another environment, is created or reused.
func (o *openCode) integrations(ctx context.Context, bin string) ([]openCodeIntegration, error) {
	out, err := run(ctx, call{bin: bin, args: []string{"auth", "list", "--standalone", "--format", "json"}, env: o.environ(), timeout: probeTimeout})
	if err != nil {
		return nil, fmt.Errorf("auth list: %w: %s", err, firstLine(out.all()))
	}
	var list []openCodeIntegration
	if err := json.Unmarshal([]byte(out.stdout), &list); err != nil {
		return nil, fmt.Errorf("auth list: %w", err)
	}
	return list, nil
}

func (o *openCode) Check(ctx context.Context) (Status, error) {
	return o.check(ctx, o.environ(), func(ctx context.Context, bin string, _ []string) (domain.CLIState, string) {
		list, err := o.integrations(ctx, bin)
		if err != nil {
			return domain.CLIStateError, err.Error()
		}
		for _, i := range list {
			if len(i.Connections) > 0 {
				return domain.CLIStateReady, ""
			}
		}
		return domain.CLIStateNotLoggedIn, ""
	})
}

func (o *openCode) Models(ctx context.Context) ([]string, error) {
	out, err := o.list(ctx, o.environ(), "models", "--standalone")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "/") && !strings.ContainsAny(line, " \t") {
			names = append(names, line)
		}
	}
	return names, nil
}

// Command sends the prompt on stdin, which `run` reads when it has no message
// argument. There is no schema flag, so the schema is part of the prompt.
func (o *openCode) Command(j Job) ([]string, []string, io.Reader, error) {
	bin, err := o.find()
	if err != nil {
		return nil, nil, nil, err
	}
	argv := []string{bin, "run", "--standalone", "--format", "json", "--auto"}
	env := o.environ()
	switch j.Mode {
	case domain.JobModeReadOnly:
		env = o.environ("OPENCODE_CONFIG_CONTENT=" + openCodeReadOnly)
	case domain.JobModeWrite:
	default:
		return nil, nil, nil, badMode(j.Mode)
	}
	if j.Model != "" {
		argv = append(argv, "--model", j.Model)
	}
	prompt := j.Prompt
	if j.Schema != nil {
		prompt += "\n\nAnswer with only one JSON object matching this JSON Schema, with no other text:\n" + string(j.Schema)
	}
	return argv, env, strings.NewReader(prompt), nil
}

type openCodeLine struct {
	Type  string `json:"type"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
	Part struct {
		Text   string  `json:"text"`
		Tool   string  `json:"tool"`
		Reason string  `json:"reason"`
		Cost   float64 `json:"cost"`
		Tokens struct {
			Input     int64 `json:"input"`
			Output    int64 `json:"output"`
			Reasoning int64 `json:"reasoning"`
			Cache     struct {
				Read  int64 `json:"read"`
				Write int64 `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
		State struct {
			Status string          `json:"status"`
			Input  json.RawMessage `json:"input"`
			Output string          `json:"output"`
			Error  string          `json:"error"`
		} `json:"state"`
	} `json:"part"`
}

func (o *openCode) Parse(line []byte) ([]domain.Event, error) {
	var l openCodeLine
	if events, ok := decode(line, &l); !ok {
		return events, nil
	}
	switch l.Type {
	case "step_start":
		return nil, nil
	case "text":
		o.lastText = l.Part.Text
		return []domain.Event{textEvent(domain.EventTypeMessage, l.Part.Text)}, nil
	case "tool_use":
		return openCodeTool(l), nil
	case "step_finish":
		return o.finishStep(l), nil
	case "error":
		return []domain.Event{
			textEvent(domain.EventTypeError, l.Error.Message),
			event(domain.EventTypeResult, domain.ResultData{Text: l.Error.Message, IsError: true}),
		}, nil
	}
	return rawLine(line), nil
}

func openCodeTool(l openCodeLine) []domain.Event {
	s := l.Part.State
	failed := s.Status == "error"
	out := s.Output
	if failed {
		out = s.Error
	}
	events := []domain.Event{event(domain.EventTypeToolCall, toolData{Name: l.Part.Tool, Input: s.Input, Output: out, IsError: failed})}
	var in struct {
		Path     string `json:"path"`
		FilePath string `json:"filePath"`
	}
	writes := l.Part.Tool == "write" || l.Part.Tool == "edit"
	if writes && !failed && json.Unmarshal(s.Input, &in) == nil && in.Path+in.FilePath != "" {
		path := in.Path
		if path == "" {
			path = in.FilePath
		}
		events = append(events, event(domain.EventTypeFileChange, fileData{path}))
	}
	return events
}

// finishStep adds up the steps and reports one usage total with the last one.
func (o *openCode) finishStep(l openCodeLine) []domain.Event {
	t := l.Part.Tokens
	o.usage.TokensIn += t.Input + t.Cache.Read + t.Cache.Write
	o.usage.TokensOut += t.Output + t.Reasoning
	cost := l.Part.Cost
	if o.usage.CostUSD != nil {
		cost += *o.usage.CostUSD
	}
	o.usage.CostUSD = &cost
	if l.Part.Reason == "tool-calls" {
		return nil
	}
	return []domain.Event{
		event(domain.EventTypeUsage, o.usage),
		event(domain.EventTypeResult, domain.ResultData{Text: o.lastText, Output: structured(o.lastText)}),
	}
}

// Login only imports the output of `opencode auth export`: `auth login` would
// need the key in argv. Import without a terminal is UNVERIFIED.
func (o *openCode) Login(ctx context.Context, c Credential) error {
	if c.Method != "import" {
		return o.badMethod(c.Method)
	}
	if err := checkSecret(c); err != nil {
		return err
	}
	return o.manage(ctx, o.environ(), c.Secret, "auth", "import", "--standalone")
}

func (o *openCode) Logout(ctx context.Context) error {
	bin, err := o.find()
	if err != nil {
		return err
	}
	list, err := o.integrations(ctx, bin)
	if err != nil {
		return fmt.Errorf("opencode logout: %w", err)
	}
	var errs []error
	for _, i := range list {
		for _, c := range i.Connections {
			if c.Type == "credential" { // "env" connections cannot be removed
				errs = append(errs, o.manage(ctx, o.environ(), "", "auth", "logout", "--standalone", i.ID, c.ID))
			}
		}
	}
	return errors.Join(errs...)
}

func (o *openCode) Isolated() bool { return true }

// openCodeSecret finds credential fields in the raw database. OpenCode 2 keeps
// its logins there, as JSON, and Antline has no SQLite driver.
var openCodeSecret = regexp.MustCompile(`"(?:key|apiKey|api_key|token|access|refresh|secret|access_token|refresh_token)"\s*:\s*"([^"\\]{8,512})"`)

func (o *openCode) Secrets() []string {
	data := filepath.Join(o.home, ".local", "share", "opencode")
	found := secretsIn(filepath.Join(data, "auth.json"))
	for _, name := range []string{"opencode.db", "opencode.db-wal"} {
		raw, err := os.ReadFile(filepath.Join(data, name))
		if err != nil {
			continue // missing: nothing to redact
		}
		for _, m := range openCodeSecret.FindAllSubmatch(raw, -1) {
			found = append(found, string(m[1]))
		}
	}
	return found
}
