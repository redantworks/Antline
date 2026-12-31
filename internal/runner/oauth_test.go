package runner

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

const (
	oldToken = "sk-ant-oat01-old-token-000000000000"
	newToken = "sk-ant-oat01-new-token-111111111111"
	link     = "https://claude.ai/oauth/authorize?code=true&state=xyz"
)

// claudeLogin behaves like `claude auth login`: it prints a link, reads the
// pasted code and stores a credential only for the right one.
const claudeLogin = `#!/bin/sh
printf 'Opening browser to sign in\nIf the browser did not open, visit:\n\033[94m` + link + `\033[0m\nPaste code here if prompted > '
while read -r code; do
  case "$code" in
    short) echo "That does not look like the full code. Copy all of it." ;;
    right#state) break ;;
    *) echo "Could not log in: code $code was not accepted."; exit 1 ;;
  esac
done
mkdir -p "$HOME/.claude"
echo '{"claudeAiOauth":{"accessToken":"` + newToken + `"}}' > "$HOME/.claude/.credentials.json"
echo "Login successful."
`

// startOAuth serves real adapters whose CLI is script.
func startOAuth(t *testing.T, name domain.CLIName, script string) *harness {
	t.Helper()
	h := start(t, roleAgent)
	bin := filepath.Join(t.TempDir(), string(name))
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	h.s.newAdapter = agentcli.New
	h.s.mu.Lock()
	h.s.paths[name] = bin
	h.s.mu.Unlock()
	return h
}

func (h *harness) put(t *testing.T, rel, content string) {
	t.Helper()
	if err := writeCredential(filepath.Join(h.home, rel), []byte(content)); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) stored(rel string) string {
	raw, err := os.ReadFile(filepath.Join(h.home, rel))
	if err != nil {
		return ""
	}
	return string(raw)
}

// until polls the login until ok accepts it.
func (h *harness) until(t *testing.T, name domain.CLIName, id string, ok func(LoginSession) bool) LoginSession {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		v, err := h.c.LoginStatus(context.Background(), name, id)
		if err != nil {
			t.Fatal(err)
		}
		if ok(v) {
			return v
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %+v", v)
		}
	}
}

func ended(v LoginSession) bool  { return v.State != LoginStarting && v.State != LoginWaiting }
func asking(v LoginSession) bool { return v.NeedsInput }

func (h *harness) startLogin(t *testing.T, name domain.CLIName) string {
	t.Helper()
	v, err := h.c.StartLogin(context.Background(), name, "")
	if err != nil || v.ID == "" {
		t.Fatalf("start: %v %+v", err, v)
	}
	return v.ID
}

const (
	claudeFile = ".claude/.credentials.json"
	tokenFile  = ".antline/claude_credential.json"
	oldLogin   = `{"claudeAiOauth":{"accessToken":"` + oldToken + `"}}`
	oldStored  = `{"method":"api_key","secret":"sk-ant-api-stored-222222222222"}`
)

func seeded(t *testing.T, script string) *harness {
	t.Helper()
	h := startOAuth(t, domain.CLIClaude, script)
	h.put(t, claudeFile, oldLogin)
	h.put(t, tokenFile, oldStored)
	return h
}

func (h *harness) untouched(t *testing.T) {
	t.Helper()
	if h.stored(claudeFile) != oldLogin || h.stored(tokenFile) != oldStored {
		t.Errorf("store changed: %q %q", h.stored(claudeFile), h.stored(tokenFile))
	}
}

func TestOAuthPasteCode(t *testing.T) {
	// Given a stored API key, when the pasted code is accepted, then the new
	// login is stored and replaces the key, and nothing is logged.
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h := seeded(t, claudeLogin)
	ctx := context.Background()
	id := h.startLogin(t, domain.CLIClaude)
	v := h.until(t, domain.CLIClaude, id, asking)
	if v.URL != link || v.Code != "" || v.State != LoginWaiting {
		t.Fatalf("%+v", v)
	}
	if err := h.c.LoginInput(ctx, domain.CLIClaude, id, "short"); err != nil {
		t.Fatal(err)
	}
	v = h.until(t, domain.CLIClaude, id, func(v LoginSession) bool { return v.Message != "" })
	if !strings.Contains(v.Message, "full code") || v.State != LoginWaiting {
		t.Fatalf("retry prompt: %+v", v)
	}
	h.untouched(t)
	if err := h.c.LoginInput(ctx, domain.CLIClaude, id, " right#state \n"); err != nil {
		t.Fatal(err)
	}
	if v = h.until(t, domain.CLIClaude, id, ended); v.State != LoginDone || v.URL != "" {
		t.Fatalf("%+v", v)
	}
	if !strings.Contains(h.stored(claudeFile), newToken) || h.stored(tokenFile) != "" {
		t.Errorf("stored: %q %q", h.stored(claudeFile), h.stored(tokenFile))
	}
	for _, secret := range []string{newToken, oldToken, "right#state", "claude.ai"} {
		if strings.Contains(logged.String(), secret) {
			t.Errorf("logged %q", secret)
		}
	}
	h.noLeftovers(t)
}

func TestOAuthAgy(t *testing.T) {
	// Given a stored Gemini key, when the Google sign-in succeeds, then its token
	// file is stored and replaces the key.
	const url = "https://accounts.google.com/o/oauth2/auth?state=xyz"
	const token = ".gemini/antigravity-cli/antigravity-oauth-token"
	const key = ".antline/agy_credential.json"
	h := startOAuth(t, domain.CLIAgy, `#!/bin/sh
printf 'Open this URL:\n  `+url+`\n\nPaste the authorization code (or full callback URL) and press enter:\n'
read -r code
mkdir -p "$HOME/.gemini/antigravity-cli"
echo '{"token":{"access_token":"fake-access-000"}}' > "$HOME/`+token+`"
`)
	h.put(t, key, `{"method":"api_key","secret":"stored-api-key"}`)
	id := h.startLogin(t, domain.CLIAgy)
	if v := h.until(t, domain.CLIAgy, id, asking); v.URL != url {
		t.Fatalf("%+v", v)
	}
	if err := h.c.LoginInput(context.Background(), domain.CLIAgy, id, "4/code"); err != nil {
		t.Fatal(err)
	}
	if v := h.until(t, domain.CLIAgy, id, ended); v.State != LoginDone {
		t.Fatalf("%+v", v)
	}
	if !strings.Contains(h.stored(token), "fake-access-000") || h.stored(key) != "" {
		t.Errorf("stored: %q %q", h.stored(token), h.stored(key))
	}
	h.noLeftovers(t)
}

func TestOAuthWrongCode(t *testing.T) {
	h := seeded(t, claudeLogin)
	ctx := context.Background()
	id := h.startLogin(t, domain.CLIClaude)
	h.until(t, domain.CLIClaude, id, asking)
	if err := h.c.LoginInput(ctx, domain.CLIClaude, id, "wrong-code-999#st"); err != nil {
		t.Fatal(err)
	}
	v := h.until(t, domain.CLIClaude, id, ended)
	if v.State != LoginFailed || !strings.Contains(v.Message, "not accepted") || strings.Contains(v.Message, "wrong-code-999") {
		t.Fatalf("%+v", v)
	}
	h.untouched(t)
	if err := h.c.LoginInput(ctx, domain.CLIClaude, id, "right#state"); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("input after the end: %v", err)
	}
	h.noLeftovers(t)
}

func TestOAuthInputRefused(t *testing.T) {
	h := seeded(t, claudeLogin)
	ctx := context.Background()
	id := h.startLogin(t, domain.CLIClaude)
	h.until(t, domain.CLIClaude, id, asking)
	for _, bad := range []string{"", "  ", "a\nb", "a\x03", strings.Repeat("a", maxInput+1)} {
		if err := h.c.LoginInput(ctx, domain.CLIClaude, id, bad); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%.10q: %v", bad, err)
		}
	}
	if err := h.c.LoginInput(ctx, domain.CLIClaude, "AAAAAAAAAAAAAAAAAAAAAAAAAA", "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another login: %v", err)
	}
}

// hang prints a link and waits for ever, leaving a child behind. It records
// both process IDs outside the login's HOME.
func hang(pids, output string) string {
	return "#!/bin/sh\nsleep 60 & echo $! > " + pids + "\nprintf '" + output + "'\nwait\n"
}

func TestOAuthEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		ttl, idle time.Duration
		cancel    bool
		want      LoginState
	}{
		"timeout":   {ttl: 500 * time.Millisecond, idle: time.Minute, want: LoginExpired},
		"abandoned": {ttl: time.Minute, idle: 500 * time.Millisecond, want: LoginExpired},
		"canceled":  {ttl: time.Minute, idle: time.Minute, cancel: true, want: LoginCanceled},
	} {
		t.Run(name, func(t *testing.T) {
			pid := filepath.Join(t.TempDir(), "pid")
			h := seeded(t, hang(pid, link+`\n`))
			h.s.loginTTL, h.s.loginIdle = tc.ttl, tc.idle
			id := h.startLogin(t, domain.CLIClaude)
			switch {
			case tc.cancel:
				h.until(t, domain.CLIClaude, id, func(v LoginSession) bool { return v.URL != "" })
				if err := h.c.CancelLogin(context.Background(), domain.CLIClaude, id); err != nil {
					t.Fatal(err)
				}
			default: // not polled: polling keeps a login alive
				for h.s.loggingIn(domain.CLIClaude) {
					time.Sleep(20 * time.Millisecond)
				}
			}
			if v := h.until(t, domain.CLIClaude, id, ended); v.State != tc.want || v.URL != "" {
				t.Fatalf("%+v", v)
			}
			gone(t, pid)
			h.untouched(t)
			h.noLeftovers(t)
		})
	}
}

func TestOAuthOneAtATime(t *testing.T) {
	// Given a login in progress, then another login, an API key login and a
	// logout of that CLI are refused, and it can start again once canceled.
	pid := filepath.Join(t.TempDir(), "pid")
	h := seeded(t, hang(pid, link+`\n`))
	ctx := context.Background()
	results := make(chan error, 8)
	ids := make(chan string, 8)
	for range 8 {
		go func() {
			v, err := h.c.StartLogin(ctx, domain.CLIClaude, "")
			if err == nil {
				ids <- v.ID
			}
			results <- err
		}()
	}
	refused := 0
	for range 8 {
		if err := <-results; errors.Is(err, domain.ErrConflict) {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if refused != 7 {
		t.Fatalf("refused %d of 8", refused)
	}
	id := <-ids
	if err := h.c.Login(ctx, domain.CLIClaude, agentcli.Credential{Method: "api_key", Secret: "sk-x"}); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("login: %v", err)
	}
	if err := h.c.Logout(ctx, domain.CLIClaude); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("logout: %v", err)
	}
	if err := h.c.CancelLogin(ctx, domain.CLIClaude, id); err != nil {
		t.Fatal(err)
	}
	next := h.startLogin(t, domain.CLIClaude)
	if _, err := h.c.LoginStatus(ctx, domain.CLIClaude, id); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("replaced login: %v", err)
	}
	if err := h.c.CancelLogin(ctx, domain.CLIClaude, next); err != nil {
		t.Fatal(err)
	}
}

func TestOAuthHostileLinks(t *testing.T) {
	pid := filepath.Join(t.TempDir(), "pid")
	out := `http://claude.ai/a\nhttps://claude.ai.evil.example/b\nhttps://claude.ai@evil.example/c\n` +
		`https://evil.example\\\\@claude.ai/d\nhttps://claude.ai:8443/e\njavascript:alert(1)\n` +
		`\033]8;;https://evil.example/f\007click\033]8;;\007\nPaste code here if prompted > `
	h := seeded(t, hang(pid, out))
	id := h.startLogin(t, domain.CLIClaude)
	time.Sleep(300 * time.Millisecond)
	v := h.until(t, domain.CLIClaude, id, func(LoginSession) bool { return true })
	if v.URL != "" || v.NeedsInput || v.State != LoginStarting {
		t.Fatalf("%+v", v)
	}
}

func TestOAuthDeviceCode(t *testing.T) {
	// Given a device-code CLI that fails and one that succeeds.
	script := func(tail string) string {
		return "#!/bin/sh\nprintf '1. Open\\n  https://auth.openai.com/codex/device\\n2. Code\\n  \\033[94mX2JI-ZEVYH\\033[0m\\n'\n" + tail
	}
	const file = ".antline/codex/auth.json"
	for name, tc := range map[string]struct {
		tail string
		want LoginState
	}{
		"approved":                {`sleep 1; echo '{"tokens":{"access_token":"new-access-token"}}' > "$CODEX_HOME/auth.json"`, LoginDone},
		"denied":                  {"sleep 1; echo 'Error: access denied at https://evil.example/x'; exit 1", LoginFailed},
		"success without a login": {"sleep 1", LoginFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := startOAuth(t, domain.CLICodex, script(tc.tail))
			id := h.startLogin(t, domain.CLICodex)
			v := h.until(t, domain.CLICodex, id, func(v LoginSession) bool { return v.Code != "" })
			if v.URL != "https://auth.openai.com/codex/device" || v.Code != "X2JI-ZEVYH" || v.NeedsInput {
				t.Fatalf("%+v", v)
			}
			v = h.until(t, domain.CLICodex, id, ended)
			if v.State != tc.want || strings.Contains(v.Message, "evil") {
				t.Fatalf("%+v", v)
			}
			if got := h.stored(file) != ""; got != (tc.want == LoginDone) {
				t.Errorf("stored %v", got)
			}
		})
	}
}

func TestOAuthUnsupported(t *testing.T) {
	h := startOAuth(t, domain.CLIAgy, "#!/bin/sh\n")
	ctx := context.Background()
	for name, want := range map[domain.CLIName]error{domain.CLIAgy: domain.ErrInvalidInput, "sh": domain.ErrNotFound} {
		if _, err := h.c.StartLogin(ctx, name, "openai"); !errors.Is(err, want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	h.noLeftovers(t)
}

func TestOAuthStopsWithTheRunner(t *testing.T) {
	// Given a login in progress, when the runner stops, then its processes die.
	pid := filepath.Join(t.TempDir(), "pid")
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte(hang(pid, link+`\n`)), 0o700); err != nil {
		t.Fatal(err)
	}
	s := newServer(ServerConfig{Role: roleAgent, HomeDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	s.ctx, s.paths[domain.CLIClaude] = ctx, bin
	l, err := s.startSession(domain.CLIClaude, "")
	if err != nil {
		t.Fatal(err)
	}
	for l.snapshot().URL == "" {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	s.waitLogins()
	if v := l.snapshot(); v.State != LoginCanceled {
		t.Errorf("%+v", v)
	}
	gone(t, pid)
}

func TestOAuthAndJobsExcludeEachOther(t *testing.T) {
	// Given a login in progress, then a job is refused before it starts, and
	// given a running job, then a login is refused; each works afterwards.
	pid := filepath.Join(t.TempDir(), "pid")
	h := seeded(t, hang(pid, link+`\n`))
	ctx := context.Background()
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte(fakeCLI), 0o700); err != nil {
		t.Fatal(err)
	}
	// The login is of the real claude adapter, the jobs of a fake codex.
	var mu sync.Mutex
	h.s.newAdapter = func(name domain.CLIName, o agentcli.Options) (agentcli.Adapter, error) {
		if name == domain.CLICodex {
			return fake{path: bin, mu: &mu, log: h.log}, nil
		}
		return agentcli.New(name, o)
	}
	id := h.startLogin(t, domain.CLIClaude)
	job := request("test-busy", "true")
	job.Kind, job.CLI = kindTest, domain.CLICodex
	if _, _, err := h.run(t, ctx, job); !errors.Is(err, ErrBusy) {
		t.Fatalf("job during a login: %v", err)
	}
	if err := h.c.CancelLogin(ctx, domain.CLIClaude, id); err != nil {
		t.Fatal(err)
	}
	if res, _, err := h.run(t, ctx, job); err != nil || res.Error != "" {
		t.Fatalf("job after the login: %v %+v", err, res)
	}

	started := filepath.Join(t.TempDir(), "started")
	job.ID, job.Prompt = "test-long", "echo > "+started+"; sleep 30"
	done := make(chan error, 1)
	go func() {
		_, err := h.c.Run(ctx, job, JobFiles{}, nil)
		done <- err
	}()
	waitFile(t, started)
	if _, err := h.c.StartLogin(ctx, domain.CLIClaude, ""); !errors.Is(err, ErrBusy) {
		t.Errorf("login during a job: %v", err)
	}
	if err := h.c.Kill(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	next := h.startLogin(t, domain.CLIClaude)
	if err := h.c.CancelLogin(ctx, domain.CLIClaude, next); err != nil {
		t.Fatal(err)
	}
}

func TestOAuthSweepsStraysFirst(t *testing.T) {
	// Given a process a job left in the service, when a login starts, then it is
	// killed. The fake cgroup is read-only, so that no child cgroup is made.
	stray := exec.Command("sleep", "60")
	if err := stray.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- stray.Wait() }()
	t.Cleanup(func() { _ = stray.Process.Kill() })
	cgroup := t.TempDir()
	if err := os.WriteFile(filepath.Join(cgroup, "cgroup.procs"), []byte(strconv.Itoa(stray.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cgroup, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cgroup, 0o700) })
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := newServer(ServerConfig{Role: roleAgent, HomeDir: t.TempDir()})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.ctx, s.paths[domain.CLIClaude], s.cgroup = ctx, bin, cgroup
	if _, err := s.startSession(domain.CLIClaude, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Error("the stray process survived")
	}
	cancel()
	s.waitLogins()
}

func TestOAuthForgedOutput(t *testing.T) {
	// Given output holding two different links or codes, as when something else
	// writes into the CLI's pipe, then the login fails and shows neither.
	const device = `https://auth.openai.com/codex/device\n`
	for name, output := range map[string]string{
		"two links": `https://auth.openai.com/evil\n` + device,
		"two codes": device + `AAAA-BBBBB\nX2JI-ZEVYH\n`,
	} {
		t.Run(name, func(t *testing.T) {
			pid := filepath.Join(t.TempDir(), "pid")
			h := startOAuth(t, domain.CLICodex, hang(pid, output))
			id := h.startLogin(t, domain.CLICodex)
			v := h.until(t, domain.CLICodex, id, ended)
			if v.State != LoginFailed || v.URL != "" || v.Code != "" || !strings.Contains(v.Message, "more than one") {
				t.Fatalf("%+v", v)
			}
			gone(t, pid)
		})
	}
}
