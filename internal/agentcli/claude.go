package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/redantworks/antline/internal/domain"
)

const (
	claudeReadTools  = "Read,Grep,Glob"
	claudeWriteTools = "Read,Grep,Glob,Edit,Write,Bash"
)

type claude struct{ base }

// claudeEnvVars maps a login method to the variable the stored secret is passed in.
var claudeEnvVars = map[string]string{"token": "CLAUDE_CODE_OAUTH_TOKEN", "api_key": "ANTHROPIC_API_KEY"}

func (c *claude) credentialFile() string {
	return filepath.Join(c.home, ".antline", "claude_credential.json")
}

func (c *claude) credential() (Credential, error) {
	var cred Credential
	raw, err := os.ReadFile(c.credentialFile())
	if errors.Is(err, fs.ErrNotExist) {
		return cred, nil // logged in through the CLI itself, or not at all
	}
	if err != nil {
		return cred, fmt.Errorf("claude credential: %w", err)
	}
	if err := json.Unmarshal(raw, &cred); err != nil {
		return cred, fmt.Errorf("claude credential: %w", err)
	}
	return cred, nil
}

func (c *claude) environ() ([]string, error) {
	cred, err := c.credential()
	if err != nil {
		return nil, err
	}
	// Every call has a fresh HOME, where an update would be downloaded again.
	env := c.env("DISABLE_AUTOUPDATER=1")
	if name := claudeEnvVars[cred.Method]; name != "" {
		env = append(env, name+"="+cred.Secret)
	}
	return env, nil
}

func (c *claude) Check(ctx context.Context) (Status, error) {
	env, err := c.environ()
	if err != nil {
		return Status{State: domain.CLIStateError, Detail: err.Error()}, nil
	}
	return c.check(ctx, env, func(ctx context.Context, bin string, env []string) (domain.CLIState, string) {
		out, err := run(ctx, call{bin: bin, args: []string{"auth", "status", "--json"}, env: env, timeout: probeTimeout})
		// The reply also holds the account e-mail: only loggedIn is read.
		var status struct {
			LoggedIn *bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(out.stdout), &status) != nil || status.LoggedIn == nil {
			return domain.CLIStateError, fmt.Sprintf("auth status gave no answer: %v", err)
		}
		if !*status.LoggedIn {
			return domain.CLIStateNotLoggedIn, ""
		}
		return domain.CLIStateReady, ""
	})
}

// Models returns the model aliases of code.claude.com/docs/en/model-config: the
// CLI has no command that lists models. "default" is the empty choice, and the
// "[1m]" aliases do not pass the model name pattern.
func (c *claude) Models(context.Context) ([]string, error) {
	return []string{"best", "fable", "opus", "sonnet", "haiku", "opusplan"}, nil
}

func (c *claude) Command(j Job) ([]string, []string, io.Reader, error) {
	bin, err := c.find()
	if err != nil {
		return nil, nil, nil, err
	}
	env, err := c.environ()
	if err != nil {
		return nil, nil, nil, err
	}
	// --setting-sources user and --strict-mcp-config keep repository hooks and
	// MCP servers out. plan mode is not used: it is not read-only.
	argv := []string{bin, "-p", "--output-format", "stream-json", "--verbose", "--no-session-persistence",
		"--setting-sources", "user", "--strict-mcp-config", "--permission-mode", "dontAsk"}
	switch j.Mode {
	case domain.JobModeReadOnly:
		argv = append(argv, "--tools", claudeReadTools)
	case domain.JobModeWrite:
		argv = append(argv, "--tools", claudeWriteTools, "--allowedTools", claudeWriteTools)
	default:
		return nil, nil, nil, badMode(j.Mode)
	}
	if j.Model != "" {
		argv = append(argv, "--model", j.Model)
	}
	if j.Schema != nil {
		argv = append(argv, "--json-schema", string(j.Schema))
	}
	if j.MaxSteps > 0 {
		argv = append(argv, "--max-turns", strconv.Itoa(j.MaxSteps))
	}
	return argv, env, strings.NewReader(j.Prompt), nil
}

type claudeLine struct {
	Type    string          `json:"type"`
	Subtype string          `json:"subtype"`
	Error   string          `json:"error"`
	Message json.RawMessage `json:"message"`
	// result
	Result           string          `json:"result"`
	IsError          bool            `json:"is_error"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	TotalCostUSD     *float64        `json:"total_cost_usd"`
	Usage            struct {
		Input         int64 `json:"input_tokens"`
		CacheCreation int64 `json:"cache_creation_input_tokens"`
		CacheRead     int64 `json:"cache_read_input_tokens"`
		Output        int64 `json:"output_tokens"`
	} `json:"usage"`
	ToolUseResult json.RawMessage `json:"tool_use_result"`
}

type claudeBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func (c *claude) Parse(line []byte) ([]domain.Event, error) {
	var l claudeLine
	if events, ok := decode(line, &l); !ok {
		return events, nil
	}
	switch l.Type {
	case "system", "rate_limit_event":
		return nil, nil // permission denials also arrive as tool results
	case "assistant":
		return claudeAssistant(l), nil
	case "user":
		var res struct {
			FilePath string `json:"filePath"`
			Type     string `json:"type"`
		}
		// A string here is a failed tool; only edits report a filePath with a
		// type other than a read's "text".
		if json.Unmarshal(l.ToolUseResult, &res) == nil && res.FilePath != "" && res.Type != "text" {
			return []domain.Event{event(domain.EventTypeFileChange, fileData{res.FilePath})}, nil
		}
		return nil, nil
	case "result":
		text := l.Result
		if text == "" && l.IsError {
			text = l.Subtype // e.g. error_max_turns carries no result text
		}
		u := l.Usage
		return []domain.Event{
			event(domain.EventTypeUsage, domain.Usage{TokensIn: u.Input + u.CacheCreation + u.CacheRead, TokensOut: u.Output, CostUSD: l.TotalCostUSD}),
			event(domain.EventTypeResult, domain.ResultData{Text: text, Output: l.StructuredOutput, IsError: l.IsError}),
		}, nil
	}
	return rawLine(line), nil
}

func claudeAssistant(l claudeLine) []domain.Event {
	var msg struct {
		Content []claudeBlock `json:"content"`
	}
	if json.Unmarshal(l.Message, &msg) != nil {
		return []domain.Event{textEvent(domain.EventTypeError, "unreadable assistant message")}
	}
	var events []domain.Event
	for _, b := range msg.Content {
		switch {
		case b.Type == "text" && l.Error != "":
			events = append(events, textEvent(domain.EventTypeError, b.Text))
		case b.Type == "text":
			events = append(events, textEvent(domain.EventTypeMessage, b.Text))
		case b.Type == "tool_use":
			events = append(events, event(domain.EventTypeToolCall, toolData{Name: b.Name, Input: b.Input}))
		}
	}
	return events
}

func (c *claude) Login(_ context.Context, cred Credential) error {
	if claudeEnvVars[cred.Method] == "" {
		return c.badMethod(cred.Method)
	}
	cred.Secret = strings.TrimSpace(cred.Secret)
	if err := checkSecret(cred); err != nil {
		return err
	}
	if strings.ContainsAny(cred.Secret, "\r\n\x00") {
		return fmt.Errorf("secret holds a line break: %w", domain.ErrInvalidInput)
	}
	raw, err := json.Marshal(Credential{Method: cred.Method, Secret: cred.Secret})
	if err != nil {
		return err
	}
	if err := writePrivate(c.credentialFile(), raw); err != nil {
		return fmt.Errorf("claude credential: %w", err)
	}
	return nil
}

func (c *claude) Logout(ctx context.Context) error {
	if err := os.Remove(c.credentialFile()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("claude credential: %w", err)
	}
	return c.manage(ctx, c.env(), "", "auth", "logout")
}

func (c *claude) Isolated() bool { return true }

// Secrets covers the stored token and a login made with the CLI itself.
func (c *claude) Secrets() []string {
	found := secretsIn(filepath.Join(c.home, ".claude", ".credentials.json"))
	if cred, err := c.credential(); err == nil && cred.Secret != "" {
		found = append(found, cred.Secret)
	}
	return found
}
