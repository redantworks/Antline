package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

const (
	agyRead    = ".gemini/antigravity-cli/antigravity-oauth-token"
	agyWritten = ".gemini/antigravity-cli/antigravity-oauth-token-unified"
)

// agy167 behaves like agy 1.6.7 with file token storage: sign-in writes only
// the -unified file, while every later command reads only the other one. It
// logs out by removing just the file it reads.
const agy167 = `#!/bin/sh
dir="$HOME/.gemini/antigravity-cli"
case "$*" in
  "login --no-browser")
    printf 'https://accounts.google.com/o/oauth2/auth?state=xyz\nPaste the authorization code and press enter:\n'
    read -r code
    mkdir -p "$dir"
    printf '{"token":{"access_token":"%s"}}' "$code" > "$dir/antigravity-oauth-token-unified" ;;
  "login --status") test -f "$dir/antigravity-oauth-token" || exit 1 ;;
  models) test -f "$dir/antigravity-oauth-token" || exit 1; echo "gemini-3.8-flash  Gemini" ;;
  logout) rm -f "$dir/antigravity-oauth-token" ;;
  *) echo 1.6.7 ;;
esac
`

func agyToken(value string) string { return `{"token":{"access_token":"` + value + `"}}` }

func (h *harness) agy(t *testing.T) CLIInfo {
	t.Helper()
	h.s.mu.Lock()
	path := h.s.paths[domain.CLIAgy]
	h.s.mu.Unlock()
	return h.s.detect(context.Background(), domain.CLIAgy, path)
}

func (h *harness) signIn(t *testing.T, code string) {
	t.Helper()
	id := h.startLogin(t, domain.CLIAgy)
	h.until(t, domain.CLIAgy, id, asking)
	if err := h.c.LoginInput(context.Background(), domain.CLIAgy, id, code); err != nil {
		t.Fatal(err)
	}
	if v := h.until(t, domain.CLIAgy, id, ended); v.State != LoginDone {
		t.Fatalf("%+v", v)
	}
}

func TestAgyUnifiedOnlySignIn(t *testing.T) {
	// Given a stored sign-in under the -unified name only, then status and
	// models see it without signing in again, and logout removes it.
	h := startOAuth(t, domain.CLIAgy, agy167)
	h.put(t, agyWritten, agyToken("stored-access-000"))
	if info := h.agy(t); info.Status != domain.CLIStateReady || len(info.Models) != 1 {
		t.Fatalf("%+v", info)
	}
	h.put(t, agyRead, agyToken("stored-access-000"))
	if err := h.c.Logout(context.Background(), domain.CLIAgy); err != nil {
		t.Fatal(err)
	}
	if h.stored(agyRead) != "" || h.stored(agyWritten) != "" {
		t.Errorf("stored: %q %q", h.stored(agyRead), h.stored(agyWritten))
	}
	if info := h.agy(t); info.Status != domain.CLIStateNotLoggedIn {
		t.Errorf("after logout: %+v", info)
	}
}

func TestAgyNewSignInWins(t *testing.T) {
	// Given a stale file under the read name, when another account signs in,
	// then the stale file is gone and the new sign-in is the one used.
	h := startOAuth(t, domain.CLIAgy, agy167)
	h.put(t, agyRead, agyToken("stale-access-000"))
	h.put(t, agyWritten, agyToken("stale-access-000"))
	h.signIn(t, "new-access-111")
	if h.stored(agyRead) != "" || !strings.Contains(h.stored(agyWritten), "new-access-111") {
		t.Errorf("stored: %q %q", h.stored(agyRead), h.stored(agyWritten))
	}
	if info := h.agy(t); info.Status != domain.CLIStateReady {
		t.Errorf("%+v", info)
	}
}

func TestAgyFailedSignInKeepsTokens(t *testing.T) {
	h := startOAuth(t, domain.CLIAgy, "#!/bin/sh\nexit 1\n")
	h.put(t, agyRead, agyToken("kept-access-000"))
	id := h.startLogin(t, domain.CLIAgy)
	if v := h.until(t, domain.CLIAgy, id, ended); v.State != LoginFailed {
		t.Fatalf("%+v", v)
	}
	if !strings.Contains(h.stored(agyRead), "kept-access-000") {
		t.Errorf("stored: %q", h.stored(agyRead))
	}
}

func TestAgyJobHomeSeesSignIn(t *testing.T) {
	h := startOAuth(t, domain.CLIAgy, agy167)
	h.put(t, agyWritten, agyToken("stored-access-000"))
	home := t.TempDir()
	if _, err := h.s.seed(home, domain.CLIAgy); err != nil {
		t.Fatal(err)
	}
	a, err := h.s.adapter(domain.CLIAgy, h.s.paths[domain.CLIAgy], home)
	if err != nil {
		t.Fatal(err)
	}
	command := func() {
		t.Helper()
		if _, _, _, err := a.Command(agentcli.Job{Mode: domain.JobModeWrite}); err != nil {
			t.Fatal(err)
		}
	}
	command()
	read := filepath.Join(home, agyRead)
	info, err := os.Lstat(read)
	if err != nil || info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
		t.Fatalf("%v %v", info, err)
	}
	// A token agy refreshed is not replaced by the older one.
	if err := writeCredential(read, []byte(agyToken("refreshed-access-222"))); err != nil {
		t.Fatal(err)
	}
	command()
	if raw, err := os.ReadFile(read); err != nil || !strings.Contains(string(raw), "refreshed") {
		t.Errorf("%q %v", raw, err)
	}
	if got := strings.Join(a.Secrets(), " "); !strings.Contains(got, "refreshed-access-222") || !strings.Contains(got, "stored-access-000") {
		t.Errorf("secrets = %v", got)
	}
}

func TestAgyTokenLinksNotFollowed(t *testing.T) {
	// Given a link under either name, then nothing is read or written through it.
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := startOAuth(t, domain.CLIAgy, agy167)
	for linked, other := range map[string]string{agyRead: agyWritten, agyWritten: agyRead} {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(home, linked)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(home, linked)); err != nil {
			t.Fatal(err)
		}
		if linked == agyRead {
			if err := writeCredential(filepath.Join(home, other), []byte(agyToken("stored-access-000"))); err != nil {
				t.Fatal(err)
			}
		}
		a, err := h.s.adapter(domain.CLIAgy, h.s.paths[domain.CLIAgy], home)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := a.Command(agentcli.Job{Mode: domain.JobModeWrite}); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(outside); err != nil || string(raw) != "outside" {
			t.Errorf("%s: written through: %q %v", linked, raw, err)
		}
		if _, err := os.Lstat(filepath.Join(home, other)); linked == agyWritten && err == nil {
			t.Error("copied from a link")
		}
	}
}
