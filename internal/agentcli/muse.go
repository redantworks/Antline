package agentcli

import (
	"context"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/redantworks/antline/internal/domain"
)

type muse struct{ base }

// museContributor marks a model variant that opts the run into contributor mode,
// under which Meta may train on what is sent. Muse lists only the base ids.
const museContributor = ":contributor"

// environ stops the launcher script from updating itself mid-job.
func (m *muse) environ() []string { return m.env("MUSE_NO_AUTO_UPDATE=1") }

// listModels names a workspace: Muse otherwise takes the working directory ("/"
// for management commands) and refuses to start with TMPDIR inside it.
func (m *muse) listModels() []string {
	return []string{"exec", "--list-models", "--workspace", m.home}
}

// Check asks for the model list: there is no status command, and listing fails
// with a clear message when there are no credentials.
func (m *muse) Check(ctx context.Context) (Status, error) {
	return m.check(ctx, m.environ(), func(ctx context.Context, bin string, env []string) (domain.CLIState, string) {
		out, err := run(ctx, call{bin: bin, args: m.listModels(), env: env, timeout: probeTimeout})
		switch {
		case err == nil:
			return domain.CLIStateReady, ""
		case strings.Contains(out.all(), "missing meta credentials"):
			return domain.CLIStateNotLoggedIn, ""
		}
		return domain.CLIStateError, firstLine(out.all())
	})
}

func (m *muse) Models(ctx context.Context) ([]string, error) {
	out, err := m.list(ctx, m.environ(), m.listModels()...)
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.ContainsAny(line, " \t") {
			names = append(names, line, line+museContributor)
		}
	}
	return names, nil
}

// Command: --approval-mode never ALLOWS every tool, so read-only rests on the
// disable flags alone. --trust-workspace and --yolo are never passed: either
// would run repository hooks and MCP servers. --contributor-mode is always
// passed, so that no saved setting opts a run in silently.
func (m *muse) Command(j Job) ([]string, []string, io.Reader, error) {
	bin, err := m.find()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := needFile(j.PromptFile, "prompt"); err != nil {
		return nil, nil, nil, err
	}
	model, contributor := strings.CutSuffix(j.Model, museContributor)
	mode := "off"
	if contributor {
		mode = "on"
	}
	argv := []string{bin, "exec", "--json", "--approval-mode", "never", "--contributor-mode", mode,
		"--workspace", j.Dir, "--prompt-file", j.PromptFile}
	switch j.Mode {
	case domain.JobModeReadOnly:
		argv = append(argv, "--disable-write", "--disable-shell", "--disable-web-tools")
	case domain.JobModeWrite:
	default:
		return nil, nil, nil, badMode(j.Mode)
	}
	if model != "" {
		argv = append(argv, "--model", model)
	}
	if j.Schema != nil {
		if err := needFile(j.SchemaFile, "schema"); err != nil {
			return nil, nil, nil, err
		}
		argv = append(argv, "--output-schema", j.SchemaFile)
	}
	if j.MaxSteps > 0 {
		argv = append(argv, "--max-model-steps", strconv.Itoa(j.MaxSteps))
	}
	return argv, m.environ(), nil, nil
}

type museLine struct {
	Type    string `json:"payload_type"`
	Payload struct {
		Text     string  `json:"text"`
		Terminal string  `json:"terminal"`
		Reason   *string `json:"reason"`
		Facts    struct {
			Tool    string `json:"tool_name"`
			Outcome string `json:"outcome"`
		} `json:"correlation_facts"`
		Edit struct {
			Path string `json:"path"`
		} `json:"edit_facts"`
		Models []struct {
			Input  int64 `json:"input_tokens"` // includes cached input
			Output int64 `json:"output_tokens"`
		} `json:"models"`
	} `json:"payload"`
}

// museInternal are bookkeeping events with nothing to show.
var museInternal = []string{"runtime.", "session.", "turn.", "task.", "run.lifecycle.", "run.model."}

func (m *muse) Parse(line []byte) ([]domain.Event, error) {
	var l museLine
	if events, ok := decode(line, &l); !ok {
		return events, nil
	}
	p := l.Payload
	switch {
	case l.Type == "run.output.delta":
		return []domain.Event{textEvent(domain.EventTypeMessage, p.Text)}, nil
	case l.Type == "tool.result":
		failed := p.Facts.Outcome != "success"
		events := []domain.Event{event(domain.EventTypeToolCall, toolData{Name: p.Facts.Tool, Output: p.Text, IsError: failed})}
		if p.Edit.Path != "" && !failed {
			events = append(events, event(domain.EventTypeFileChange, fileData{p.Edit.Path}))
		}
		return events, nil
	case l.Type == "run.usage":
		var u domain.Usage
		for _, model := range p.Models {
			u.TokensIn += model.Input
			u.TokensOut += model.Output
		}
		return []domain.Event{event(domain.EventTypeUsage, u)}, nil
	case strings.HasPrefix(l.Type, "run.terminal."):
		res := domain.ResultData{Text: p.Text, Output: structured(p.Text), IsError: p.Terminal != "completed"}
		if res.IsError && res.Text == "" && p.Reason != nil {
			res.Text = *p.Reason
		}
		return []domain.Event{event(domain.EventTypeResult, res)}, nil
	}
	for _, prefix := range museInternal {
		if strings.HasPrefix(l.Type, prefix) {
			return nil, nil
		}
	}
	return rawLine(line), nil
}

func (m *muse) Login(ctx context.Context, c Credential) error {
	if c.Method != "api_key" {
		return m.badMethod(c.Method)
	}
	if err := checkSecret(c); err != nil {
		return err
	}
	return m.manage(ctx, m.environ(), c.Secret, "auth", "set", "--api-key-stdin")
}

func (m *muse) Logout(ctx context.Context) error {
	return m.manage(ctx, m.environ(), "", "logout")
}

func (m *muse) Isolated() bool { return true }

func (m *muse) Secrets() []string {
	return secretsIn(filepath.Join(m.home, ".config", "muse", "auth.json"))
}
