package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

// Everything here follows the agy documentation. The fake CLI and the fixture
// are SYNTHETIC, not recordings.

func TestAgyCommand(t *testing.T) {
	t.Setenv("LANG", "")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	t.Setenv("GEMINI_API_KEY", "must-not-leak")
	f := newFake(t, "")
	a := f.adapter(t, domain.CLIAgy)
	if a.Isolated() {
		t.Error("agy must not claim isolation")
	}
	if _, _, _, err := a.Command(Job{Mode: domain.JobModeReadOnly}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("read-only must be refused: %v", err)
	}
	argv, env, stdin, err := a.Command(Job{Dir: "/job", Prompt: "/do \"it\"\nnow", Model: "m-1", Schema: []byte(`{}`), Mode: domain.JobModeWrite})
	if err != nil {
		t.Fatal(err)
	}
	want := "--no-server --input-format stream-json --output-format stream-json --disable-slash-commands --mode accept-edits --sandbox --settings " +
		agyWriteSettings + " --model m-1 --json-schema {}"
	if argv[0] != f.bin || strings.Join(argv[1:], " ") != want || !json.Valid([]byte(agyWriteSettings)) {
		t.Errorf("argv = %q", argv)
	}
	env = slices.DeleteFunc(env, func(s string) bool { return strings.HasPrefix(s, "PATH=") })
	if !slices.Equal(env, []string{"HOME=" + f.home, "LANG=C.UTF-8", "AGY_CLI_DISABLE_AUTO_UPDATE=true", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=true"}) {
		t.Errorf("env = %q", env)
	}
	in, err := io.ReadAll(stdin)
	if err != nil || string(in) != `{"event":"user","message":{"content":"/do \"it\"\nnow"}}`+"\n" {
		t.Errorf("stdin = %q %v", in, err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/bus")
	if _, env, _, err = a.Command(Job{Mode: domain.JobModeWrite}); err != nil ||
		slices.ContainsFunc(env, func(s string) bool { return strings.HasPrefix(s, "DBUS") }) {
		t.Errorf("the sign-in is a file, the bus is not needed: %q %v", env, err)
	}
}

func TestAgyCheckAndModels(t *testing.T) {
	fastRetry(t, 0)
	ctx := context.Background()
	for body, want := range map[string]domain.CLIState{
		"exit 0": domain.CLIStateReady,
		"exit 1": domain.CLIStateNotLoggedIn,
		"exit 2": domain.CLIStateError,
	} {
		f := newFake(t, script(body))
		s, err := f.adapter(t, domain.CLIAgy).Check(ctx)
		if err != nil || s.State != want || f.calls(t)[1] != "login --status|" {
			t.Errorf("%s: %+v %v", body, s, err)
		}
	}
	f := newFake(t, `printf 'gemini-3.8-flash-high    Gemini 3.8 Flash (High)\ngemini-pro-orchestrator  Orchestrator\n...\n\nAvailable models:\n'`)
	got, err := f.adapter(t, domain.CLIAgy).Models(ctx)
	if err != nil || !slices.Equal(got, []string{"gemini-3.8-flash-high", "gemini-pro-orchestrator"}) {
		t.Errorf("models = %v %v", got, err)
	}
	if _, err := newFake(t, "exit 1").adapter(t, domain.CLIAgy).Models(ctx); err == nil {
		t.Error("failed listing accepted")
	}
}

func TestAgyAPIKey(t *testing.T) {
	ctx := context.Background()
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/bus")
	const settings = ".gemini/antigravity-cli/settings.json"
	f := newFake(t, script("exit 9"))
	f.write(t, settings, `{"colorScheme":"dark"}`)
	a := f.adapter(t, domain.CLIAgy)
	read := func() string {
		raw, err := os.ReadFile(a.(*agy).settingsFile())
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if err := a.Login(ctx, Credential{Method: "api_key", Secret: "a\nb"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("line break: %v", err)
	}
	if err := a.Login(ctx, Credential{Method: "api_key", Secret: " s3cret-value\n"}); err != nil {
		t.Fatal(err)
	}
	if s := read(); !strings.Contains(s, `"modelProvider": "gemini"`) || !strings.Contains(s, "colorScheme") || strings.Contains(s, "s3cret") {
		t.Errorf("settings = %s", s)
	}
	info, err := os.Stat(a.(*agy).credentialFile())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credential file: %v %v", info, err)
	}
	argv, env, _, err := a.Command(Job{Mode: domain.JobModeWrite})
	if err != nil || !slices.Contains(env, "GEMINI_API_KEY=s3cret-value") || strings.Contains(strings.Join(argv, " "), "s3cret") ||
		slices.ContainsFunc(env, func(s string) bool { return strings.HasPrefix(s, "DBUS") }) {
		t.Errorf("argv %q env %q %v", argv, env, err)
	}
	if got := a.Secrets(); !slices.Equal(got, []string{"s3cret-value"}) {
		t.Errorf("secrets = %v", got)
	}
	if s, err := a.Check(ctx); err != nil || s.State != domain.CLIStateReady {
		t.Errorf("check: %+v %v", s, err)
	}
	if err := a.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if s := read(); strings.Contains(s, "modelProvider") || !strings.Contains(s, "colorScheme") || a.Secrets() != nil {
		t.Errorf("after logout: %s", s)
	}

	// Without a stored key, logout is the CLI's own.
	ok := newFake(t, "")
	if err := ok.adapter(t, domain.CLIAgy).Logout(ctx); err != nil || ok.calls(t)[0] != "logout|" {
		t.Errorf("logout: %v", err)
	}
}

func TestAgyBrokenFiles(t *testing.T) {
	ctx := context.Background()
	const settings, cred = ".gemini/antigravity-cli/settings.json", ".antline/agy_credential.json"
	// Settings that cannot be parsed are never overwritten.
	f := newFake(t, "")
	f.write(t, settings, "{ // mine\n}")
	a := f.adapter(t, domain.CLIAgy)
	if err := a.Login(ctx, Credential{Method: "api_key", Secret: "s3cret-value"}); err == nil || a.Secrets() != nil {
		t.Errorf("login over broken settings: %v", err)
	}
	f.write(t, cred, `{"secret":"s3cret-value"}`)
	if err := a.Logout(ctx); err == nil {
		t.Error("logout over broken settings")
	}
	f.write(t, cred, "{")
	if _, _, _, err := a.Command(Job{Mode: domain.JobModeWrite}); err == nil {
		t.Error("corrupt credential accepted by Command")
	}
	if s, err := a.Check(ctx); err != nil || s.State != domain.CLIStateError {
		t.Errorf("check: %+v %v", s, err)
	}
	if _, err := a.Models(ctx); err == nil {
		t.Error("corrupt credential accepted by Models")
	}
}

func TestParseAgySynthetic(t *testing.T) {
	events := golden(t, domain.CLIAgy, "synthetic.jsonl")
	if raw := of(events, domain.EventTypeRaw); len(raw) != 0 {
		t.Errorf("raw = %v", raw)
	}
	tools := of(events, domain.EventTypeToolCall)
	if len(tools) != 2 || !strings.Contains(tools[1], `"is_error":true`) || !strings.Contains(tools[1], "permission denied") {
		t.Errorf("tools = %v", tools)
	}
	if got := of(events, domain.EventTypeFileChange); !slices.Equal(got, []string{`{"path":"a.go"}`}) {
		t.Errorf("files = %v", got)
	}
	if n := len(of(events, domain.EventTypeMessage)); n != 2 {
		t.Errorf("messages = %d", n)
	}
	if u := last[domain.Usage](t, events, domain.EventTypeUsage); u.TokensIn != 40 || u.TokensOut != 5 || u.CostUSD != nil {
		t.Errorf("usage = %+v", u)
	}
	if res := last[domain.ResultData](t, events, domain.EventTypeResult); res.IsError || string(res.Output) != `{"ok":true}` {
		t.Errorf("result = %+v", res)
	}
	for line, want := range map[string]string{
		`{"event":"result","result":{"status":"ERROR","error":"bad model"}}`: "bad model",
		`{"event":"result","result":{"status":"CANCELED"}}`:                  "CANCELED",
	} {
		res := last[domain.ResultData](t, parseAll(t, domain.CLIAgy, []string{line}), domain.EventTypeResult)
		if !res.IsError || res.Text != want {
			t.Errorf("result = %+v", res)
		}
	}
}
