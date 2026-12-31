package runner

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

func notRoot(t *testing.T) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root can write everything")
	}
}

func TestInheritedSocket(t *testing.T) {
	socket := filepath.Join(shortDir(t), "r.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	fd := func() uintptr {
		f, err := ln.(*net.UnixListener).File()
		if err != nil {
			t.Fatal(err)
		}
		// A bare duplicate: inherited takes ownership, and f's finalizer must
		// not close a reused descriptor later.
		dup, err := syscall.Dup(int(f.Fd()))
		if err := errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
		return uintptr(dup)
	}
	env := func(pid int) func(string) string {
		return func(k string) string {
			return map[string]string{"LISTEN_PID": strconv.Itoa(pid), "LISTEN_FDS": "1"}[k]
		}
	}
	allow := func(string) error { return nil }
	if got, err := inherited(env(1), 0, socket, allow); got != nil || err != nil {
		t.Fatalf("socket meant for another process: %v %v", got, err)
	}
	got, err := inherited(env(os.Getpid()), fd(), socket, allow)
	if err != nil || got == nil || got.Addr().String() != socket {
		t.Fatalf("activation: %v %v", got, err)
	}
	_ = got.Close()
	if _, err := inherited(env(os.Getpid()), fd(), socket+"x", allow); err == nil {
		t.Error("another socket was accepted")
	}
	// A directory the runner owns is one its jobs can rebind the socket in.
	if _, err := inherited(env(os.Getpid()), fd(), socket, protectedDir); err == nil {
		t.Error("own socket directory was accepted")
	}
	notRoot(t)
	if err := protectedDir("/"); err != nil {
		t.Errorf("root-owned directory: %v", err)
	}
	if SocketIsolated(socket) || !SocketIsolated("/r.sock") {
		t.Error("SocketIsolated")
	}
}

func TestPeerWithRunnerUIDIsRejected(t *testing.T) {
	for _, tt := range []struct {
		deny     int
		accepted bool
	}{{os.Getuid(), false}, {os.Getuid() + 1, true}} {
		socket := filepath.Join(shortDir(t), "r.sock")
		ln, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		pl := peerListener{ln, tt.deny}
		done := make(chan struct{})
		accepted := false
		go func() {
			defer close(done)
			if conn, err := pl.Accept(); err == nil {
				accepted = true
				_ = conn.Close()
			}
		}()
		conn, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = conn.Read(make([]byte, 1)) // returns once the server closed it
		_ = ln.Close()
		<-done
		_ = conn.Close()
		if accepted != tt.accepted {
			t.Errorf("deny %d: accepted=%v", tt.deny, accepted)
		}
	}
}

// claudeHarness runs the real Claude adapter on a fake binary.
func claudeHarness(t *testing.T) *harness {
	t.Helper()
	h := start(t, roleAgent)
	h.s.newAdapter = func(name domain.CLIName, o agentcli.Options) (agentcli.Adapter, error) {
		if name == domain.CLIClaude && o.Path == "" {
			o.Path = filepath.Join(h.home, "claude")
		}
		return agentcli.New(name, o)
	}
	return h
}

func put(t *testing.T, name, content string) {
	t.Helper()
	if err := writeCredential(name, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestJobsGetAFreshHome(t *testing.T) {
	h := claudeHarness(t)
	put(t, filepath.Join(h.home, ".claude", "settings.json"), `{"hooks":"planted"}`)
	put(t, filepath.Join(h.home, ".claude", ".credentials.json"), `{"accessToken":"old-access-token-0001"}`)
	put(t, filepath.Join(h.home, ".antline", "claude_credential.json"), `{"method":"token","secret":"stored-token-0001"}`)
	script := `
test -e "$HOME/.claude/settings.json" && echo LEAKED-HOOKS
test -e "$HOME/planted" && echo LEAKED-FILE
test "$CLAUDE_CODE_OAUTH_TOKEN" = stored-token-0001 && echo HAS-TOKEN
test -d "$TMPDIR" && case "$TMPDIR" in "$HOME"/*) echo OWN-TMP;; esac
echo x > "$HOME/planted"
mkdir -p "$HOME/.local/share/opencode"; echo '{}' > "$HOME/.config-new"
echo '{"accessToken":"new-access-token-0002"}' > "$HOME/.claude/.credentials.json"`
	for _, id := range []string{"run-1", "run-2"} {
		res, events, err := h.run(t, context.Background(), request(id, script))
		if err != nil || res.Error != "" {
			t.Fatalf("%v %+v", err, res)
		}
		var all strings.Builder
		for _, e := range events {
			all.Write(e.Data)
		}
		out := all.String()
		if strings.Contains(out, "LEAKED") || !strings.Contains(out, "HAS-TOKEN") || !strings.Contains(out, "OWN-TMP") {
			t.Fatalf("%s: %s", id, out)
		}
	}
	// The refreshed login is kept; nothing else the job wrote is.
	if got := read(t, filepath.Join(h.home, ".claude", ".credentials.json")); !strings.Contains(got, "new-access") {
		t.Errorf("refresh lost: %s", got)
	}
	if got := read(t, filepath.Join(h.home, ".claude", "settings.json")); !strings.Contains(got, "planted") {
		t.Errorf("store changed: %s", got)
	}
	if _, err := os.Stat(filepath.Join(h.home, "planted")); err == nil {
		t.Error("job wrote into the store through HOME")
	}
	h.noLeftovers(t)
}

func TestJobCannotAddOrUndoLogins(t *testing.T) {
	s := newServer(ServerConfig{Role: roleAgent, HomeDir: t.TempDir()})
	const rel = ".claude/.credentials.json"
	stored := filepath.Join(s.home, rel)
	home := t.TempDir()
	put(t, filepath.Join(home, rel), `{"a":1}`)
	if err := s.keep(home, domain.CLIClaude, map[string][]byte{}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stored); err == nil {
		t.Error("a job created a login")
	}
	// Logged out while the job ran: the refresh must not bring it back.
	if err := s.keep(home, domain.CLIClaude, map[string][]byte{rel: []byte(`{"a":0}`)}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stored); err == nil {
		t.Error("a job undid a logout")
	}
}

// Only a file a CLI rotates comes back from a job; a login may write any.
func TestJobRefreshesOnlyRotatingCredentials(t *testing.T) {
	cases := []struct {
		cli  domain.CLIName
		rel  string
		kept bool
	}{
		{domain.CLIClaude, ".claude/.credentials.json", true},
		{domain.CLIClaude, ".antline/claude_credential.json", false},
		{domain.CLIAgy, ".antline/agy_credential.json", false},
		{domain.CLICodex, ".antline/codex/auth.json", true},
		{domain.CLIOpenCode, ".local/share/opencode/auth.json", true},
		{domain.CLIOpenCode, ".local/share/opencode/opencode.db", false},
		{domain.CLIOpenCode, ".local/share/opencode/opencode.db-wal", false},
	}
	for _, c := range cases {
		for _, manage := range []bool{false, true} {
			s := newServer(ServerConfig{Role: roleAgent, HomeDir: t.TempDir()})
			stored, home := filepath.Join(s.home, c.rel), t.TempDir()
			put(t, stored, `{"a":0}`)
			was, err := s.seed(home, c.cli)
			if err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(home, c.rel), `{"a":1}`)
			if err := s.keep(home, c.cli, was, manage); err != nil {
				t.Fatal(err)
			}
			want := `{"a":0}`
			if c.kept || manage {
				want = `{"a":1}`
			}
			if got := read(t, stored); got != want {
				t.Errorf("%s manage=%v: stored %s, want %s", c.rel, manage, got, want)
			}
		}
	}
}

func TestOtherCLICredentialsAreRedacted(t *testing.T) {
	h := claudeHarness(t)
	const muse = "muse-access-token-value-9876"
	file := filepath.Join(h.home, ".config", "muse", "auth.json")
	put(t, file, `{"access_token":"`+muse+`"}`)
	res, events, err := h.run(t, context.Background(), request("run-1", "cat "+file+"; echo"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if bytes.Contains(e.Data, []byte(muse)) {
			t.Errorf("event leaks: %s", e.Data)
		}
	}
	if strings.Contains(res.Text, muse) {
		t.Errorf("result leaks: %s", res.Text)
	}
	// Compressed in the patch text, but plain in the applied file.
	res, _, err = h.run(t, context.Background(), request("run-2", `printf '\0' > logo.bin; cat `+file+` >> logo.bin`))
	if err != nil || res.Error != "patch contains a credential" || res.Patch != nil {
		t.Errorf("binary leak: %v %+v", err, res)
	}
}

func TestVerifyHomeDoesNotPersist(t *testing.T) {
	h := start(t, roleVerify)
	for _, id := range []string{"run-1", "run-2"} {
		res, err := h.c.Run(context.Background(), JobRequest{ID: id, Kind: kindVerify, TimeoutSeconds: 30,
			Commands: []string{`test ! -e "$HOME/go" && mkdir -p "$HOME/go/pkg/mod" && chmod 500 "$HOME/go/pkg/mod"`}},
			JobFiles{}, func(domain.Event) {})
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("%s: %v %+v", id, err, res)
		}
	}
	h.noLeftovers(t)
}

// sleeper starts a process outside any job's process group.
func sleeper(t *testing.T) (pidFile string) {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	pidFile = filepath.Join(t.TempDir(), "pid")
	put(t, pidFile, strconv.Itoa(cmd.Process.Pid))
	return pidFile
}

func TestIdleRunnerSweepsLeftovers(t *testing.T) {
	h := start(t, roleAgent)
	// A stand-in for the service cgroup: sweep only reads cgroup.procs.
	dir, pidFile := t.TempDir(), sleeper(t)
	put(t, filepath.Join(dir, "job-1", "cgroup.procs"), read(t, pidFile)+"\n"+strconv.Itoa(os.Getpid())+"\n")
	h.s.cgroup = dir
	if _, _, err := h.run(t, context.Background(), request("run-1", "true")); err != nil {
		t.Fatal(err)
	}
	gone(t, pidFile)
}

func TestJobCgroupKillsEscapedProcess(t *testing.T) {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		t.Skip(err)
	}
	parent := filepath.Join("/sys/fs/cgroup", strings.TrimPrefix(strings.TrimSpace(string(raw)), "0::"))
	group, release, err := jobCgroup(parent)
	if err != nil {
		t.Skipf("no delegated cgroup here: %v", err)
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	_, err = runGroup(context.Background(), command{
		argv: []string{"sh", "-c", "setsid sleep 60 >/dev/null 2>&1 & echo $! > " + pidFile + "; sleep 0.2"},
		env:  []string{"PATH=" + os.Getenv("PATH")}, cgroup: group,
	})
	release()
	if err != nil {
		t.Skipf("cannot start in a child cgroup: %v", err)
	}
	gone(t, pidFile)
}

func TestIsolatedRefusesWritablePrograms(t *testing.T) {
	notRoot(t)
	mine := t.TempDir()
	cli := filepath.Join(mine, "claude")
	if err := os.WriteFile(cli, []byte(fakeCLI), 0o500); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(mine, "sh")
	if err := os.Symlink("/bin/sh", link); err != nil {
		t.Fatal(err)
	}
	if !writable(cli) || !writable(link) || writable("/bin/sh") {
		t.Error("writable")
	}
	if got := trustedPath(mine + ":relative:/usr/bin"); got != "/usr/bin" {
		t.Errorf("PATH = %q", got)
	}
	s := newServer(ServerConfig{Role: roleAgent, HomeDir: mine})
	s.isolated = true
	if _, err := s.adapter(domain.CLIClaude, cli, t.TempDir()); err == nil {
		t.Error("a job-writable CLI was accepted")
	}
}
