package agentcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

// script answers --version and runs body for everything else.
func script(body string) string {
	return "[ \"$1\" = --version ] && { echo 'v1.2.3'; exit 0; }\n" + body
}

func TestCheck(t *testing.T) {
	fastRetry(t, 0)
	const ready, out, bad = domain.CLIStateReady, domain.CLIStateNotLoggedIn, domain.CLIStateError
	tests := []struct {
		name domain.CLIName
		body string
		want domain.CLIState
	}{
		{domain.CLIClaude, `echo '{"loggedIn":true,"email":"a@b.c"}'`, ready},
		{domain.CLIClaude, `echo '{"loggedIn":false}'; exit 1`, out},
		{domain.CLIClaude, `echo garbage`, bad},
		{domain.CLICodex, `exit 0`, ready},
		{domain.CLICodex, `echo 'Not logged in' >&2; exit 1`, out},
		{domain.CLICodex, `echo boom >&2; exit 2`, bad},
		{domain.CLIOpenCode, `echo '[{"id":"x","connections":[{"type":"credential","id":"c"}]}]'`, ready},
		{domain.CLIOpenCode, `echo '[]'`, ready}, // free models need no login
		{domain.CLIOpenCode, `echo nope`, bad},
		{domain.CLIOpenCode, `exit 1`, bad},
		{domain.CLIMuse, `echo muse-a`, ready},
		{domain.CLIMuse, `echo 'missing meta credentials: run muse login' >&2; exit 1`, out},
		{domain.CLIMuse, `echo boom >&2; exit 1`, bad},
	}
	for _, tt := range tests {
		f := newFake(t, script(tt.body))
		s, err := f.adapter(t, tt.name).Check(context.Background())
		if err != nil || s.State != tt.want || s.Version != "v1.2.3" || s.Path != f.bin || strings.Contains(s.Detail, "a@b.c") {
			t.Errorf("%s %q: %+v %v", tt.name, tt.body, s, err)
		}
	}
}

func TestCheckFailures(t *testing.T) {
	fastRetry(t, 200*time.Millisecond)
	ctx := context.Background()
	f := newFake(t, "exit 3")
	if s, err := f.adapter(t, domain.CLIMuse).Check(ctx); err != nil || s.State != domain.CLIStateError || len(f.calls(t)) != 1 {
		t.Errorf("broken --version: %+v %v %v", s, err, f.calls(t))
	}
	// A hung CLI is killed with its children and retried.
	hung := newFake(t, "sleep 30 & wait")
	start := time.Now()
	s, err := hung.adapter(t, domain.CLIMuse).Check(ctx)
	if err != nil || s.State != domain.CLIStateError || !strings.Contains(s.Detail, "timed out") {
		t.Errorf("hung: %+v %v", s, err)
	}
	if n := len(hung.calls(t)); n != attempts || time.Since(start) > 10*time.Second {
		t.Errorf("hung: %d attempts in %s", n, time.Since(start))
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.adapter(t, domain.CLIMuse).Check(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	a, err := New(domain.CLIMuse, Options{Home: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if s, err := a.Check(ctx); err != nil || s.State != domain.CLIStateNotInstalled {
		t.Errorf("not installed: %+v %v", s, err)
	}
}

func TestFindsUserInstallDirs(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, dir := range []string{".local/bin", ".opencode/bin"} {
		home := t.TempDir()
		bin := filepath.Join(home, dir, "opencode")
		fake{home: home}.write(t, filepath.Join(dir, "opencode"), "#!/bin/sh\n")
		if err := os.Chmod(bin, 0o700); err != nil {
			t.Fatal(err)
		}
		if got, err := (base{name: domain.CLIOpenCode, home: home}).find(); err != nil || got != bin {
			t.Errorf("%s: %q %v", dir, got, err)
		}
	}
	if a, err := New(domain.CLIMuse, Options{}); err != nil || a == nil {
		t.Errorf("default home: %v", err)
	}
}

func TestCheckConcurrent(t *testing.T) {
	f := newFake(t, script("echo m"))
	a := f.adapter(t, domain.CLIMuse)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if s, err := a.Check(context.Background()); err != nil || s.State != domain.CLIStateReady {
				t.Errorf("%+v %v", s, err)
			}
		})
	}
	wg.Wait()
}

func TestModels(t *testing.T) {
	fastRetry(t, 0)
	ctx := context.Background()
	tests := []struct {
		name domain.CLIName
		body string
		want []string
	}{
		{domain.CLIClaude, "exit 1", []string{"best", "fable", "opus", "sonnet", "haiku", "opusplan"}},
		{domain.CLICodex, `echo '{"models":[{"slug":"a","visibility":"list"},{"slug":"b","visibility":"hide"}]}'`, []string{"a"}},
		{domain.CLIOpenCode, `printf 'opencode/a\n\nsome warning here\nx/b\n'`, []string{"opencode/a", "x/b"}},
		{domain.CLIMuse, `echo 'muse: a warning' >&2; printf 'muse-a\nmuse-b\n'`, []string{"muse-a", "muse-a:contributor", "muse-b", "muse-b:contributor"}},
	}
	for _, tt := range tests {
		got, err := newFake(t, tt.body).adapter(t, tt.name).Models(ctx)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v %v", tt.name, got, err)
		}
	}
	for _, name := range []domain.CLIName{domain.CLICodex, domain.CLIOpenCode, domain.CLIMuse} {
		f := newFake(t, "exit 1")
		if _, err := f.adapter(t, name).Models(ctx); err == nil || len(f.calls(t)) != attempts {
			t.Errorf("%s failing: %v after %d calls", name, err, len(f.calls(t)))
		}
	}
	if _, err := newFake(t, "echo x").adapter(t, domain.CLICodex).Models(ctx); err == nil {
		t.Error("codex: bad catalog accepted")
	}
}

func TestLoginLogout(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name          domain.CLIName
		method        string
		login, logout string // "argv|stdin" as the CLI saw it
	}{
		{domain.CLICodex, "api_key", "login --with-api-key|s3cret-value", "logout|"},
		{domain.CLICodex, "token", "login --with-access-token|s3cret-value", "logout|"},
		{domain.CLIMuse, "api_key", "auth set --api-key-stdin|s3cret-value", "logout|"},
		{domain.CLIOpenCode, "import", "auth import --standalone|s3cret-value", "auth logout --standalone int cred|"},
	}
	for _, tt := range tests {
		f := newFake(t, `case "$*" in "auth list"*) echo '[{"id":"int","connections":[{"type":"env"},{"type":"credential","id":"cred"}]}]';; esac`)
		a := f.adapter(t, tt.name)
		if err := a.Login(ctx, Credential{Method: tt.method, Secret: "s3cret-value"}); err != nil {
			t.Fatal(err)
		}
		if err := a.Logout(ctx); err != nil {
			t.Fatal(err)
		}
		calls := f.calls(t)
		if calls[0] != tt.login || calls[len(calls)-1] != tt.logout {
			t.Errorf("%s: %q", tt.name, calls)
		}
	}
}

func TestLoginRejects(t *testing.T) {
	ctx := context.Background()
	f := newFake(t, `echo "bad key s3cret-value" >&2; exit 1`)
	valid := map[domain.CLIName]string{domain.CLIClaude: "token", domain.CLICodex: "api_key", domain.CLIOpenCode: "import", domain.CLIMuse: "api_key", domain.CLIAgy: "api_key"}
	for _, name := range Names {
		a := f.adapter(t, name)
		for _, c := range []Credential{{Method: "password", Secret: "x"}, {Method: valid[name], Secret: "  "}} {
			if err := a.Login(ctx, c); !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("%s %+v: %v", name, c, err)
			}
		}
		if name == domain.CLIClaude || name == domain.CLIAgy { // the key is stored, not sent to the CLI
			continue
		}
		before := len(f.calls(t))
		err := a.Login(ctx, Credential{Method: valid[name], Secret: "s3cret-value"})
		if err == nil || strings.Contains(err.Error(), "s3cret-value") || len(f.calls(t)) != before+1 {
			t.Errorf("%s: failed login must not retry or echo the secret: %v", name, err)
		}
		if err := a.Logout(ctx); err == nil {
			t.Errorf("%s: failed logout ignored", name)
		}
	}
	for _, name := range Names {
		gone, err := New(name, Options{Path: "/nonexistent", Home: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if err := gone.Logout(ctx); !errors.Is(err, domain.ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := gone.Models(ctx); name != domain.CLIClaude && !errors.Is(err, domain.ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestClaudeCredential(t *testing.T) {
	ctx := context.Background()
	f := newFake(t, script(`echo '{"loggedIn":true}'`))
	a := f.adapter(t, domain.CLIClaude)
	for method, variable := range map[string]string{"token": "CLAUDE_CODE_OAUTH_TOKEN", "api_key": "ANTHROPIC_API_KEY"} {
		if err := a.Login(ctx, Credential{Method: method, Secret: " s3cret-value\n"}); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(f.home, ".antline", "claude_credential.json"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("credential file: %v %v", info, err)
		}
		argv, env, _, err := a.Command(Job{Mode: domain.JobModeWrite})
		if err != nil || !slices.Contains(env, variable+"=s3cret-value") || strings.Contains(strings.Join(argv, " "), "s3cret") {
			t.Errorf("%s: env %q argv %q %v", method, env, argv, err)
		}
		if got := a.Secrets(); !slices.Equal(got, []string{"s3cret-value"}) {
			t.Errorf("secrets = %v", got)
		}
		if _, err := a.Check(ctx); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(filepath.Join(f.home, "env")); err != nil || !strings.Contains(string(raw), variable+"=s3cret-value") {
			t.Errorf("status run without the credential: %v", err)
		}
	}
	if err := a.Login(ctx, Credential{Method: "token", Secret: "a\nb"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("line break: %v", err)
	}
	if err := a.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if calls := f.calls(t); calls[len(calls)-1] != "auth logout|" || a.Secrets() != nil {
		t.Errorf("after logout: %v %v", calls, a.Secrets())
	}
	// A corrupt credential file is reported, never silently ignored.
	f.write(t, ".antline/claude_credential.json", "{")
	if _, _, _, err := a.Command(Job{Mode: domain.JobModeWrite}); err == nil {
		t.Error("corrupt credential accepted by Command")
	}
	if s, err := a.Check(ctx); err != nil || s.State != domain.CLIStateError {
		t.Errorf("check: %+v %v", s, err)
	}
}

func TestSecrets(t *testing.T) {
	f := newFake(t, "")
	f.write(t, ".antline/codex/auth.json", `{"OPENAI_API_KEY":"sk-aaaaaaaa","tokens":{"access_token":"at-bbbbbbbb","account":"not-secret-field"}}`)
	f.write(t, ".local/share/opencode/auth.json", `{"go":{"type":"api","key":"oc-cccccccc"}}`)
	f.write(t, ".config/muse/auth.json", `{"providers":[{"api_key":"mu-dddddddd","user_email":"a@b.c"}]}`)
	want := map[domain.CLIName][]string{
		domain.CLICodex:    {"at-bbbbbbbb", "sk-aaaaaaaa"},
		domain.CLIOpenCode: {"oc-cccccccc"},
		domain.CLIMuse:     {"mu-dddddddd"},
	}
	for name, w := range want {
		got := f.adapter(t, name).Secrets()
		slices.Sort(got)
		if !slices.Equal(got, w) {
			t.Errorf("%s: %v", name, got)
		}
	}
	f.write(t, ".config/muse/auth.json", "{")
	if got := f.adapter(t, domain.CLIMuse).Secrets(); got != nil {
		t.Errorf("broken file: %v", got)
	}
}

func TestEveryLoginIsRedacted(t *testing.T) {
	f := newFake(t, "")
	f.write(t, ".claude/.credentials.json", `{"claudeAiOauth":{"accessToken":"claude-access-0001","refreshToken":"claude-refresh-001"}}`)
	f.write(t, ".local/share/opencode/opencode.db", "\x00\x01"+`{"type":"oauth","access": "opencode-access-01","refresh":"opencode-refresh-1"}`+"\x00")
	for name, want := range map[domain.CLIName][]string{
		domain.CLIClaude:   {"claude-access-0001", "claude-refresh-001"},
		domain.CLIOpenCode: {"opencode-access-01", "opencode-refresh-1"},
	} {
		got := f.adapter(t, name).Secrets()
		for _, w := range want {
			if !slices.Contains(got, w) {
				t.Errorf("%s: %q missing from %q", name, w, got)
			}
		}
	}
}

func TestFreshHomeHasWhatTheCLINeeds(t *testing.T) {
	// Per-user installs are found outside the job's HOME.
	installs, home := t.TempDir(), t.TempDir()
	bin := filepath.Join(installs, ".local", "bin", "claude")
	fake{home: installs}.write(t, ".local/bin/claude", "")
	if err := os.Chmod(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	if got, err := (base{name: domain.CLIClaude, home: home, binHome: installs}).find(); err != nil || got != bin {
		t.Errorf("find: %q %v", got, err)
	}
	// agy needs its provider setting, which only the stored key brings along.
	f := newFake(t, "")
	f.write(t, ".antline/agy_credential.json", `{"method":"api_key","secret":"gemini-key-0001"}`)
	if _, _, _, err := f.adapter(t, domain.CLIAgy).Command(Job{Mode: domain.JobModeWrite}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(f.home, ".gemini", "antigravity-cli", "settings.json"))
	if err != nil || !strings.Contains(string(raw), `"gemini"`) {
		t.Errorf("settings: %s %v", raw, err)
	}
}

// Muse takes the working directory as its workspace and refuses to start when
// TMPDIR lies inside it. Management commands run in "/", which holds everything.
func TestMuseListsModelsOutsideTheWorkingDirectory(t *testing.T) {
	f := newFake(t, script(`[ "$*" = "exec --list-models --workspace $HOME" ] || { echo "runtime host failed to start: TMPDIR inside the workspace" >&2; exit 1; }; echo muse-a`))
	a := f.adapter(t, domain.CLIMuse)
	s, err := a.Check(context.Background())
	if err != nil || s.State != domain.CLIStateReady {
		t.Errorf("check: %+v %v", s, err)
	}
	if got, err := a.Models(context.Background()); err != nil || !slices.Equal(got, []string{"muse-a", "muse-a:contributor"}) {
		t.Errorf("models: %v %v", got, err)
	}
}
