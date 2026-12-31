package agentcli

import (
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// These are the regression tests for the M1 isolation and read-only flags
// (testdata/SPIKE.md). Change them only with a new spike result.
func TestCommandIsolationAndModes(t *testing.T) {
	t.Setenv("LANG", "")
	t.Setenv("ANTLINE_MASTER_KEY", "must-not-leak")
	t.Setenv("ANTHROPIC_API_KEY", "must-not-leak")
	t.Setenv("OPENCODE_CONFIG_CONTENT", "must-not-leak")

	const claudeBase = "-p --output-format stream-json --verbose --no-session-persistence --setting-sources user --strict-mcp-config --permission-mode dontAsk"
	const codexBase = "exec --json --ephemeral --ignore-user-config --ignore-rules --skip-git-repo-check"
	const openCodeArgs = "run --standalone --format json --auto"
	const museBase = "exec --json --approval-mode never --contributor-mode off --workspace /job --prompt-file /p"
	tests := []struct {
		name  domain.CLIName
		mode  domain.JobMode
		args  string
		env   []string // besides HOME, PATH, LANG; HOME-relative values end up under the fake home
		stdin string
	}{
		{domain.CLIClaude, domain.JobModeReadOnly, claudeBase + " --tools Read,Grep,Glob", []string{"DISABLE_AUTOUPDATER=1"}, "do it"},
		{domain.CLIClaude, domain.JobModeWrite, claudeBase + " --tools Read,Grep,Glob,Edit,Write,Bash --allowedTools Read,Grep,Glob,Edit,Write,Bash", []string{"DISABLE_AUTOUPDATER=1"}, "do it"},
		{domain.CLICodex, domain.JobModeReadOnly, codexBase + " -s read-only --disable shell_tool --disable unified_exec -C /job -", []string{"CODEX_HOME"}, "do it"},
		{domain.CLICodex, domain.JobModeWrite, codexBase + " -s workspace-write -C /job -", []string{"CODEX_HOME"}, "do it"},
		{domain.CLIOpenCode, domain.JobModeReadOnly, openCodeArgs, []string{"OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_CONFIG_CONTENT=" + openCodeReadOnly}, "do it"},
		{domain.CLIOpenCode, domain.JobModeWrite, openCodeArgs, []string{"OPENCODE_DISABLE_PROJECT_CONFIG=1"}, "do it"},
		{domain.CLIMuse, domain.JobModeReadOnly, museBase + " --disable-write --disable-shell --disable-web-tools", []string{"MUSE_NO_AUTO_UPDATE=1"}, ""},
		{domain.CLIMuse, domain.JobModeWrite, museBase, []string{"MUSE_NO_AUTO_UPDATE=1"}, ""},
	}
	for _, tt := range tests {
		t.Run(string(tt.name)+"/"+string(tt.mode), func(t *testing.T) {
			f := newFake(t, "")
			a := f.adapter(t, tt.name)
			argv, env, stdin, err := a.Command(Job{Dir: "/job", Prompt: "do it", PromptFile: "/p", Mode: tt.mode})
			if err != nil {
				t.Fatal(err)
			}
			if argv[0] != f.bin || strings.Join(argv[1:], " ") != tt.args {
				t.Errorf("argv = %q", argv)
			}
			for _, banned := range []string{"--trust", "--trust-workspace", "--yolo", "--dangerously", "plan"} {
				if slices.ContainsFunc(argv, func(s string) bool { return s == banned || strings.HasPrefix(s, "--dangerously") }) {
					t.Errorf("banned flag in %q", argv)
				}
			}
			want := []string{"HOME=" + f.home, "LANG=C.UTF-8"}
			for _, e := range tt.env {
				if e == "CODEX_HOME" {
					e = "CODEX_HOME=" + filepath.Join(f.home, ".antline", "codex")
				}
				want = append(want, e)
			}
			got := slices.DeleteFunc(slices.Clone(env), func(s string) bool { return strings.HasPrefix(s, "PATH=") })
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("env = %q, want %q", got, want)
			}
			var in []byte
			if stdin != nil {
				if in, err = io.ReadAll(stdin); err != nil {
					t.Fatal(err)
				}
			}
			if string(in) != tt.stdin {
				t.Errorf("stdin = %q", in)
			}
			if !a.Isolated() {
				t.Error("not isolated")
			}
		})
	}
}

func TestCommandOptions(t *testing.T) {
	job := Job{Dir: "/job", Prompt: "x", PromptFile: "/p", SchemaFile: "/s", Model: "m1", Mode: domain.JobModeWrite, Schema: []byte(`{"type":"object"}`), MaxSteps: 7}
	want := map[domain.CLIName][]string{
		domain.CLIClaude:   {"--model m1", `--json-schema {"type":"object"}`, "--max-turns 7"},
		domain.CLICodex:    {"-m m1", "--output-schema /s"},
		domain.CLIOpenCode: {"--model m1"},
		domain.CLIMuse:     {"--model m1", "--output-schema /s", "--max-model-steps 7"},
	}
	f := newFake(t, "")
	for _, name := range Names {
		argv, _, stdin, err := f.adapter(t, name).Command(job)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range want[name] {
			if !strings.Contains(strings.Join(argv, " "), w) {
				t.Errorf("%s: %q lacks %q", name, argv, w)
			}
		}
		if name == domain.CLIOpenCode {
			in, err := io.ReadAll(stdin)
			if err != nil || !strings.Contains(string(in), `{"type":"object"}`) {
				t.Errorf("opencode prompt lacks schema: %q %v", in, err)
			}
		}
	}
}

func TestMuseContributorVariant(t *testing.T) {
	a := newFake(t, "").adapter(t, domain.CLIMuse)
	tests := []struct{ model, mode, flag string }{
		{"", "off", ""},
		{"muse-a", "off", "--model muse-a"},
		{"muse-a:contributor", "on", "--model muse-a"},
	}
	for _, tt := range tests {
		for _, job := range []domain.JobMode{domain.JobModeReadOnly, domain.JobModeWrite} {
			argv, _, _, err := a.Command(Job{Dir: "/job", PromptFile: "/p", Model: tt.model, Mode: job})
			got := strings.Join(argv, " ")
			if err != nil || !strings.Contains(got, "--contributor-mode "+tt.mode+" ") ||
				!strings.Contains(got, tt.flag) || strings.Contains(got, ":contributor") {
				t.Errorf("%q %s: %q %v", tt.model, job, got, err)
			}
		}
	}
}

func TestCommandErrors(t *testing.T) {
	f := newFake(t, "")
	missing := []Job{
		{Mode: ""}, // unknown mode must not fall back to write
		{Mode: "admin"},
	}
	for _, name := range Names {
		a := f.adapter(t, name)
		for _, j := range missing {
			j.PromptFile = "/p"
			if _, _, _, err := a.Command(j); !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("%s mode %q: %v", name, j.Mode, err)
			}
		}
		gone, err := New(name, Options{Path: "/nonexistent/cli", Home: f.home})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := gone.Command(Job{Mode: domain.JobModeWrite}); !errors.Is(err, domain.ErrUnavailable) {
			t.Errorf("%s missing binary: %v", name, err)
		}
	}
	schema := []byte("{}")
	for _, c := range []struct {
		name domain.CLIName
		job  Job
	}{
		{domain.CLIMuse, Job{Mode: domain.JobModeWrite}},
		{domain.CLIMuse, Job{Mode: domain.JobModeWrite, PromptFile: "/p", Schema: schema}},
		{domain.CLICodex, Job{Mode: domain.JobModeWrite, Schema: schema}},
	} {
		if _, _, _, err := f.adapter(t, c.name).Command(c.job); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s without file: %v", c.name, err)
		}
	}
	if _, err := New("nope", Options{Home: f.home}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("unknown CLI: %v", err)
	}
}

func TestCodexIsolatedRefusesSavedTrust(t *testing.T) {
	f := newFake(t, "")
	a := f.adapter(t, domain.CLICodex)
	f.write(t, ".antline/codex/config.toml", "model = \"x\"\n")
	if !a.Isolated() {
		t.Error("config without trust must stay isolated")
	}
	f.write(t, ".antline/codex/config.toml", "[projects.\"/\"]\ntrust_level = \"trusted\"\n")
	if a.Isolated() {
		t.Error("saved trust must break isolation")
	}
}
