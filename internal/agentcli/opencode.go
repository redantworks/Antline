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
	"slices"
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
// 2.5.1 binary, re-checked on 2.7.0): re-run the M1 isolation check after every
// OpenCode upgrade.
func (o *openCode) environ(extra ...string) []string {
	return o.env(append([]string{"OPENCODE_DISABLE_PROJECT_CONFIG=1"}, extra...)...)
}

type openCodeConnection struct {
	Type   string          `json:"type"`
	ID     string          `json:"id"`
	Status json.RawMessage `json:"status"`
}

type openCodeIntegration struct {
	ID          string               `json:"id"`
	Connections []openCodeConnection `json:"connections"`
}

func (c openCodeConnection) expired() bool {
	var s struct {
		Status string `json:"status"`
	}
	// Only the shape seen from 2.5.1 means expired; any other counts as usable.
	return json.Unmarshal(c.Status, &s) == nil && s.Status == "needs_auth"
}

// openCodeLogins summarizes the stored logins. allExpired: there are logins and
// none works. blocked: free models fail too, because the login they would use
// (OpenCode Console) or every login has expired.
func openCodeLogins(list []openCodeIntegration) (connected, allExpired, blocked bool) {
	usable := false
	for _, i := range list {
		expired := 0
		for _, c := range i.Connections {
			connected = true
			if c.expired() {
				expired++
			} else {
				usable = true
			}
		}
		if i.ID == "opencode" && expired > 0 && expired == len(i.Connections) {
			blocked = true
		}
	}
	allExpired = connected && !usable
	return connected, allExpired, blocked || allExpired
}

// noLogin points OpenCode at an empty data directory, so that it ignores the
// stored logins without changing them. Free models need none.
func (o *openCode) noLogin() string {
	return "XDG_DATA_HOME=" + filepath.Join(o.home, ".antline", "no-login")
}

// stored reports whether there is anything that could hold a login.
func (o *openCode) stored() (bool, error) {
	for _, rel := range CredentialFiles(domain.CLIOpenCode) {
		_, err := os.Stat(filepath.Join(o.home, rel))
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return false, fmt.Errorf("stored login: %w", err)
		}
	}
	return false, nil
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

// Check reports ready without a login too: the free models work without one.
func (o *openCode) Check(ctx context.Context) (Status, error) {
	return o.check(ctx, o.environ(), func(ctx context.Context, bin string, _ []string) (domain.CLIState, string) {
		list, err := o.integrations(ctx, bin)
		if err != nil {
			return domain.CLIStateError, err.Error()
		}
		switch connected, _, blocked := openCodeLogins(list); {
		case blocked:
			return domain.CLIStateReady, "A sign-in has expired: sign in again. Free models still work."
		case !connected:
			return domain.CLIStateReady, "Free models only: sign in for more."
		}
		return domain.CLIStateReady, ""
	})
}

func (o *openCode) Models(ctx context.Context) ([]string, error) {
	bin, err := o.find()
	if err != nil {
		return nil, err
	}
	stored, err := o.stored()
	if err != nil {
		return nil, err
	}
	// With only expired logins OpenCode still lists the paid models.
	var extra []string
	if stored {
		list, err := o.integrations(ctx, bin)
		if err != nil {
			return nil, fmt.Errorf("opencode models: %w", err)
		}
		if _, allExpired, _ := openCodeLogins(list); allExpired {
			extra = []string{o.noLogin()}
		}
	}
	return o.models(ctx, extra...)
}

func (o *openCode) models(ctx context.Context, extra ...string) ([]string, error) {
	out, err := o.list(ctx, o.environ(extra...), "models", "--standalone")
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

// ignoreLogin reports whether a job has to run without the stored logins: an
// expired one fails even a free model ("Reconnect OpenCode Console"). Paid
// models keep them, so that the job reports the expiry.
func (o *openCode) ignoreLogin(ctx context.Context, bin, model string) (bool, error) {
	if stored, err := o.stored(); err != nil || !stored {
		return false, err
	}
	list, err := o.integrations(ctx, bin)
	if err != nil {
		return false, err
	}
	_, allExpired, blocked := openCodeLogins(list)
	switch {
	case !blocked:
		return false, nil
	case model == "": // with another login left, the default may be that one's
		return allExpired, nil
	}
	free, err := o.models(ctx, o.noLogin())
	return slices.Contains(free, model), err
}

// Command sends the prompt on stdin, which `run` reads when it has no message
// argument. There is no schema flag, so the schema is part of the prompt.
func (o *openCode) Command(j Job) ([]string, []string, io.Reader, error) {
	bin, err := o.find()
	if err != nil {
		return nil, nil, nil, err
	}
	argv := []string{bin, "run", "--standalone", "--format", "json", "--auto"}
	var extra []string
	switch j.Mode {
	case domain.JobModeReadOnly:
		extra = []string{"OPENCODE_CONFIG_CONTENT=" + openCodeReadOnly}
	case domain.JobModeWrite:
	default:
		return nil, nil, nil, badMode(j.Mode)
	}
	// The interface carries no context; each call below has its own timeout.
	ignore, err := o.ignoreLogin(context.Background(), bin, j.Model)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("opencode: %w", err)
	}
	if ignore {
		extra = append(extra, o.noLogin())
	}
	if j.Model != "" {
		argv = append(argv, "--model", j.Model)
	}
	prompt := j.Prompt
	if j.Schema != nil {
		prompt += "\n\nAnswer with only one JSON object matching this JSON Schema, with no other text:\n" + string(j.Schema)
	}
	return argv, o.environ(extra...), strings.NewReader(prompt), nil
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
