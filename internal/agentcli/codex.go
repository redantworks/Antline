package agentcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/redantworks/antline/internal/domain"
)

type codex struct {
	base
	codexHome   string
	lastMessage string
}

// newCodex gives Codex a CODEX_HOME of its own. Repository isolation was only
// proven with a home that holds no saved project trust.
func newCodex(b base) (*codex, error) {
	c := &codex{base: b, codexHome: filepath.Join(b.home, ".antline", "codex")}
	if err := os.MkdirAll(c.codexHome, 0o700); err != nil {
		return nil, fmt.Errorf("codex home: %w", err)
	}
	return c, nil
}

func (c *codex) environ() []string { return c.env("CODEX_HOME=" + c.codexHome) }

func (c *codex) Check(ctx context.Context) (Status, error) {
	return c.check(ctx, c.environ(), func(ctx context.Context, bin string, env []string) (domain.CLIState, string) {
		out, err := run(ctx, call{bin: bin, args: []string{"login", "status"}, env: env, timeout: probeTimeout})
		switch {
		case err == nil:
			return domain.CLIStateReady, ""
		case strings.Contains(out.all(), "Not logged in"):
			return domain.CLIStateNotLoggedIn, ""
		}
		return domain.CLIStateError, fmt.Sprintf("login status: %v", err)
	})
}

func (c *codex) Models(ctx context.Context) ([]string, error) {
	out, err := c.list(ctx, c.environ(), "debug", "models")
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(out), &catalog); err != nil {
		return nil, fmt.Errorf("codex models: %w", err)
	}
	var names []string
	for _, m := range catalog.Models {
		if m.Visibility != "hide" {
			names = append(names, m.Slug)
		}
	}
	return names, nil
}

// Command: the read-only sandbox blocks writes and network access but not
// command execution (M1 spike), so read-only jobs also switch the shell tools
// off. That the switch removes them from a model run is UNVERIFIED; the sandbox
// is the proven limit.
func (c *codex) Command(j Job) ([]string, []string, io.Reader, error) {
	bin, err := c.find()
	if err != nil {
		return nil, nil, nil, err
	}
	// Never --trust: it would let the repository's config.toml and hooks run.
	argv := []string{bin, "exec", "--json", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check"}
	switch j.Mode {
	case domain.JobModeReadOnly:
		argv = append(argv, "-s", "read-only", "--disable", "shell_tool", "--disable", "unified_exec")
	case domain.JobModeWrite:
		argv = append(argv, "-s", "workspace-write")
	default:
		return nil, nil, nil, badMode(j.Mode)
	}
	argv = append(argv, "-C", j.Dir)
	if j.Model != "" {
		argv = append(argv, "-m", j.Model)
	}
	if j.Schema != nil {
		if err := needFile(j.SchemaFile, "schema"); err != nil {
			return nil, nil, nil, err
		}
		argv = append(argv, "--output-schema", j.SchemaFile)
	}
	return append(argv, "-"), c.environ(), strings.NewReader(j.Prompt), nil
}

type codexLine struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Error   struct {
		Message string `json:"message"`
	} `json:"error"`
	Item  codexItem `json:"item"`
	Usage struct {
		Input  int64 `json:"input_tokens"` // includes cached input
		Output int64 `json:"output_tokens"`
	} `json:"usage"`
}

type codexItem struct {
	Type     string `json:"type"`
	Message  string `json:"message"`
	Text     string `json:"text"`
	Command  string `json:"command"`
	Output   string `json:"aggregated_output"`
	ExitCode int    `json:"exit_code"`
	Server   string `json:"server"`
	Tool     string `json:"tool"`
	Changes  []struct {
		Path string `json:"path"`
	} `json:"changes"`
}

// Parse: only the failure lines (thread.started, turn.started, error,
// item.completed/error, turn.failed) come from a recording. The success shapes
// (agent_message, command_execution, file_change, mcp_tool_call,
// turn.completed) are UNVERIFIED: record them after `codex login`.
func (c *codex) Parse(line []byte) ([]domain.Event, error) {
	var l codexLine
	if events, ok := decode(line, &l); !ok {
		return events, nil
	}
	switch l.Type {
	case "thread.started", "turn.started", "item.started", "item.updated":
		return nil, nil
	case "error":
		return []domain.Event{textEvent(domain.EventTypeError, l.Message)}, nil
	case "turn.failed":
		return []domain.Event{event(domain.EventTypeResult, domain.ResultData{Text: l.Error.Message, IsError: true})}, nil
	case "item.completed":
		if events, ok := c.item(l.Item); ok {
			return events, nil
		}
	case "turn.completed":
		return []domain.Event{
			event(domain.EventTypeUsage, domain.Usage{TokensIn: l.Usage.Input, TokensOut: l.Usage.Output}),
			event(domain.EventTypeResult, domain.ResultData{Text: c.lastMessage, Output: structured(c.lastMessage)}),
		}, nil
	}
	return rawLine(line), nil
}

func (c *codex) item(it codexItem) ([]domain.Event, bool) {
	switch it.Type {
	case "reasoning":
		return nil, true
	case "error":
		return []domain.Event{textEvent(domain.EventTypeError, it.Message)}, true
	case "agent_message":
		c.lastMessage = it.Text
		return []domain.Event{textEvent(domain.EventTypeMessage, it.Text)}, true
	case "command_execution":
		input, err := json.Marshal(map[string]string{"command": it.Command})
		if err != nil {
			return nil, false
		}
		return []domain.Event{event(domain.EventTypeToolCall, toolData{Name: "shell", Input: input, Output: it.Output, IsError: it.ExitCode != 0})}, true
	case "mcp_tool_call":
		return []domain.Event{event(domain.EventTypeToolCall, toolData{Name: it.Server + "." + it.Tool})}, true
	case "file_change":
		var events []domain.Event
		for _, ch := range it.Changes {
			events = append(events, event(domain.EventTypeFileChange, fileData{ch.Path}))
		}
		return events, true
	}
	return nil, false
}

func (c *codex) Login(ctx context.Context, cred Credential) error {
	flag := map[string]string{"api_key": "--with-api-key", "token": "--with-access-token"}[cred.Method]
	if flag == "" {
		return c.badMethod(cred.Method)
	}
	if err := checkSecret(cred); err != nil {
		return err
	}
	return c.manage(ctx, c.environ(), cred.Secret, "login", flag)
}

func (c *codex) Logout(ctx context.Context) error {
	return c.manage(ctx, c.environ(), "", "logout")
}

// Isolated is false if a project trust was saved by hand in Antline's
// CODEX_HOME, since that could let repository configuration take effect.
func (c *codex) Isolated() bool {
	raw, err := os.ReadFile(filepath.Join(c.codexHome, "config.toml"))
	if os.IsNotExist(err) {
		return true
	}
	return err == nil && !strings.Contains(string(raw), "trust_level")
}

func (c *codex) Secrets() []string { return secretsIn(filepath.Join(c.codexHome, "auth.json")) }
