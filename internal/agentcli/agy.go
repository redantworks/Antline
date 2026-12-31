package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/redantworks/antline/internal/domain"
)

// The agy adapter follows the official documentation only
// (antigravity.google/docs/cli/headless and /reference). UNVERIFIED: agy has
// never been run by Antline.

// agyWriteSettings lets sandboxed commands run without a prompt. Anything that
// needs approval is denied in headless mode; --dangerously-skip-permissions is
// never passed.
const agyWriteSettings = `{"toolPermission":"proceed-in-sandbox","enableTerminalSandbox":true,"allowNonWorkspaceAccess":false}`

var agyModel = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)+$`)

type agy struct{ base }

func (a *agy) credentialFile() string {
	return filepath.Join(a.home, ".antline", "agy_credential.json")
}

func (a *agy) settingsFile() string {
	return filepath.Join(a.home, ".gemini", "antigravity-cli", "settings.json")
}

// apiKey returns "" when no key is stored: agy then uses its keyring sign-in.
func (a *agy) apiKey() (string, error) {
	var cred Credential
	raw, err := os.ReadFile(a.credentialFile())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &cred)
	}
	if err != nil {
		return "", fmt.Errorf("agy credential: %w", err)
	}
	return cred.Secret, nil
}

// environ passes the session bus on only for a keyring sign-in, which needs it.
func (a *agy) environ() ([]string, error) {
	key, err := a.apiKey()
	if err != nil {
		return nil, err
	}
	env := a.env("AGY_CLI_DISABLE_AUTO_UPDATE=true")
	if key != "" {
		// Written here too: a fresh HOME has the key but no settings.
		if err := a.setProvider(true); err != nil {
			return nil, err
		}
		return append(env, "GEMINI_API_KEY="+key), nil
	}
	if bus := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); bus != "" {
		env = append(env, "DBUS_SESSION_BUS_ADDRESS="+bus)
	}
	return env, nil
}

// Check trusts a stored API key: it creates no account session to query, and
// trying it would spend quota.
func (a *agy) Check(ctx context.Context) (Status, error) {
	key, err := a.apiKey()
	if err != nil {
		return Status{State: domain.CLIStateError, Detail: err.Error()}, nil
	}
	env, err := a.environ()
	if err != nil {
		return Status{State: domain.CLIStateError, Detail: err.Error()}, nil
	}
	return a.check(ctx, env, func(ctx context.Context, bin string, env []string) (domain.CLIState, string) {
		if key != "" {
			return domain.CLIStateReady, ""
		}
		out, err := run(ctx, call{bin: bin, args: []string{"login", "--status"}, env: env, timeout: probeTimeout})
		var exit *exec.ExitError
		switch {
		case err == nil:
			return domain.CLIStateReady, ""
		case errors.As(err, &exit) && exit.ExitCode() == 1:
			return domain.CLIStateNotLoggedIn, ""
		}
		return domain.CLIStateError, fmt.Sprintf("login --status: %v: %s", err, firstLine(out.all()))
	})
}

// Models reads the slug column of `agy models`.
func (a *agy) Models(ctx context.Context) ([]string, error) {
	env, err := a.environ()
	if err != nil {
		return nil, err
	}
	out, err := a.list(ctx, env, "models")
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(out) {
		if f := strings.Fields(line); len(f) > 0 && agyModel.MatchString(f[0]) {
			names = append(names, f[0])
		}
	}
	return names, nil
}

// Command refuses read-only jobs: agy documents no read-only mode (plan mode is
// only a prompt prefix). The prompt goes through stdin as a stream-json message.
func (a *agy) Command(j Job) ([]string, []string, io.Reader, error) {
	bin, err := a.find()
	if err != nil {
		return nil, nil, nil, err
	}
	if j.Mode == domain.JobModeReadOnly {
		return nil, nil, nil, fmt.Errorf("agy has no read-only mode: %w", domain.ErrInvalidInput)
	}
	if j.Mode != domain.JobModeWrite {
		return nil, nil, nil, badMode(j.Mode)
	}
	env, err := a.environ()
	if err != nil {
		return nil, nil, nil, err
	}
	argv := []string{bin, "--no-server", "--input-format", "stream-json", "--output-format", "stream-json",
		"--disable-slash-commands", "--mode", "accept-edits", "--sandbox", "--settings", agyWriteSettings}
	if j.Model != "" {
		argv = append(argv, "--model", j.Model)
	}
	if j.Schema != nil {
		argv = append(argv, "--json-schema", string(j.Schema))
	}
	msg, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": j.Prompt}})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("agy prompt: %w", err)
	}
	return argv, env, bytes.NewReader(append(msg, '\n')), nil
}

type agyLine struct {
	Event string `json:"event"`
	Step  struct {
		State string `json:"state"`
		Type  string `json:"step_type"`
		Name  string `json:"tool_name"`
		Text  string `json:"text_delta"`
		Tool  struct {
			Parameters json.RawMessage `json:"parameters"`
			Output     string          `json:"output"`
			Error      *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"tool_info"`
	} `json:"step_update"`
	Result struct {
		Status     string          `json:"status"`
		Response   string          `json:"response"`
		Error      string          `json:"error"`
		Structured json.RawMessage `json:"structured_output"`
		Usage      struct {
			Input     int64 `json:"input_tokens"` // excludes cache reads
			CacheRead int64 `json:"cache_read_tokens"`
			Output    int64 `json:"output_tokens"` // includes thinking
		} `json:"usage"`
	} `json:"result"`
}

func (a *agy) Parse(line []byte) ([]domain.Event, error) {
	var l agyLine
	if events, ok := decode(line, &l); !ok {
		return events, nil
	}
	switch l.Event {
	case "init":
		return nil, nil
	case "step_update":
		return agyStep(l), nil
	case "result":
		r := l.Result
		res := domain.ResultData{Text: r.Response, Output: r.Structured, IsError: r.Status != "SUCCESS"}
		if res.Output == nil {
			res.Output = structured(r.Response)
		}
		if res.IsError && res.Text == "" {
			if res.Text = r.Error; res.Text == "" {
				res.Text = r.Status
			}
		}
		return []domain.Event{
			event(domain.EventTypeUsage, domain.Usage{TokensIn: r.Usage.Input + r.Usage.CacheRead, TokensOut: r.Usage.Output}),
			event(domain.EventTypeResult, res),
		}, nil
	}
	return rawLine(line), nil
}

func agyStep(l agyLine) []domain.Event {
	s := l.Step
	if s.Type == "agent_response" && s.Text != "" {
		return []domain.Event{textEvent(domain.EventTypeMessage, s.Text)}
	}
	if s.Type != "tool" || s.State != "DONE" {
		return nil
	}
	data := toolData{Name: s.Name, Input: s.Tool.Parameters, Output: s.Tool.Output}
	if s.Tool.Error != nil {
		data.Output, data.IsError = s.Tool.Error.Message, true
	}
	events := []domain.Event{event(domain.EventTypeToolCall, data)}
	var in struct {
		Path string `json:"Path"`
	}
	switch s.Name { // the last two are the retired names
	case "write_file", "edit_file", "write_to_file", "replace_file_content":
		if !data.IsError && json.Unmarshal(s.Tool.Parameters, &in) == nil && in.Path != "" {
			events = append(events, event(domain.EventTypeFileChange, fileData{in.Path}))
		}
	}
	return events
}

// setProvider edits modelProvider, the one setting that makes agy use
// GEMINI_API_KEY, and keeps every other setting.
func (a *agy) setProvider(gemini bool) error {
	settings := map[string]any{}
	raw, err := os.ReadFile(a.settingsFile())
	if err == nil {
		err = json.Unmarshal(raw, &settings)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return fmt.Errorf("agy settings: %w", err)
	}
	if gemini {
		settings["modelProvider"] = "gemini"
	} else {
		delete(settings, "modelProvider")
	}
	if raw, err = json.MarshalIndent(settings, "", "  "); err != nil {
		return fmt.Errorf("agy settings: %w", err)
	}
	if err := writePrivate(a.settingsFile(), raw); err != nil {
		return fmt.Errorf("agy settings: %w", err)
	}
	return nil
}

// Login stores a Gemini API key. A Google sign-in needs a terminal and is done
// with `agy login` by hand.
func (a *agy) Login(_ context.Context, c Credential) error {
	if c.Method != "api_key" {
		return a.badMethod(c.Method)
	}
	c.Secret = strings.TrimSpace(c.Secret)
	if err := checkSecret(c); err != nil {
		return err
	}
	if strings.ContainsAny(c.Secret, "\r\n\x00") {
		return fmt.Errorf("secret holds a line break: %w", domain.ErrInvalidInput)
	}
	raw, err := json.Marshal(Credential{Method: c.Method, Secret: c.Secret})
	if err != nil {
		return err
	}
	if err := a.setProvider(true); err != nil {
		return err
	}
	if err := writePrivate(a.credentialFile(), raw); err != nil {
		return fmt.Errorf("agy credential: %w", err)
	}
	return nil
}

// Logout drops a stored key, or else ends the keyring sign-in.
func (a *agy) Logout(ctx context.Context) error {
	// agy will not start with modelProvider set and no key, so that goes first.
	if _, err := os.Stat(a.credentialFile()); err == nil {
		if err := a.setProvider(false); err != nil {
			return err
		}
		if err := os.Remove(a.credentialFile()); err != nil {
			return fmt.Errorf("agy credential: %w", err)
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("agy credential: %w", err)
	}
	env, err := a.environ()
	if err != nil {
		return err
	}
	return a.manage(ctx, env, "", "logout")
}

// Isolated is false: repository hooks and MCP servers live in .agents/, and no
// documented flag or setting is proven to keep them out of a headless run.
func (a *agy) Isolated() bool { return false }

func (a *agy) Secrets() []string {
	key, err := a.apiKey()
	if err != nil || key == "" {
		return nil
	}
	return []string{key}
}
