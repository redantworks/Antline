package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/workspace"
)

const secret = "sk-ant-credential-0123456789abcdef"

// fakeCLI behaves as the prompt says: its stdin is the script it runs.
const fakeCLI = "#!/bin/sh\nexec sh\n"

type fake struct {
	path string
	mu   *sync.Mutex
	log  *[]string
}

func (f fake) Check(context.Context) (agentcli.Status, error) {
	if f.path != "" {
		return agentcli.Status{State: domain.CLIStateReady, Path: f.path, Version: "1"}, nil
	}
	return agentcli.Status{}, errors.New("broken " + secret)
}
func (f fake) Models(context.Context) ([]string, error) { return []string{"m1"}, nil }

func (f fake) Command(j agentcli.Job) ([]string, []string, io.Reader, error) {
	if j.Model == "bad" {
		return nil, nil, nil, errors.New("no command for " + secret)
	}
	if _, err := os.Stat(j.PromptFile); err != nil {
		return nil, nil, nil, err
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "TOKEN=" + secret, "PROMPT_FILE=" + j.PromptFile, "SCHEMA_FILE=" + j.SchemaFile, "DIR=" + j.Dir}
	return []string{f.path}, env, strings.NewReader(j.Prompt), nil
}

func (f fake) Parse(line []byte) ([]domain.Event, error) {
	var e domain.Event
	if json.Unmarshal(line, &e) != nil || e.Type == "" {
		if string(line) == "boom" {
			return nil, errors.New("parser failed")
		}
		data, err := json.Marshal(domain.MessageData{Text: string(line)})
		return []domain.Event{{Type: domain.EventTypeRaw, Data: data}}, err
	}
	return []domain.Event{e}, nil
}

func (f fake) Login(_ context.Context, c agentcli.Credential) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c.Method == "import" {
		return errors.New("cannot import " + c.Secret)
	}
	*f.log = append(*f.log, "login "+c.Method)
	return nil
}

func (f fake) Logout(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(*f.log) == 0 {
		return errors.New("not logged in " + secret)
	}
	*f.log = append(*f.log, "logout")
	return nil
}
func (f fake) Isolated() bool    { return true }
func (f fake) Secrets() []string { return []string{secret, ""} }

type harness struct {
	c      *client
	s      *server
	home   string
	socket string
	log    *[]string
}

func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "r") // unix socket paths are short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	return dir
}

func start(t *testing.T, role string) *harness {
	t.Helper()
	dir := shortDir(t)
	h := &harness{home: t.TempDir(), socket: filepath.Join(dir, "r.sock"), log: &[]string{}}
	cli := filepath.Join(h.home, "claude")
	if err := os.WriteFile(cli, []byte(fakeCLI), 0o700); err != nil {
		t.Fatal(err)
	}
	h.s = newServer(ServerConfig{Role: role, SocketPath: h.socket, HomeDir: h.home})
	var mu sync.Mutex
	h.s.newAdapter = func(name domain.CLIName, o agentcli.Options) (agentcli.Adapter, error) {
		if name == domain.CLIMuse {
			return nil, errors.New("no muse")
		}
		path := o.Path
		if path == "" && name == domain.CLIClaude {
			path = cli
		}
		return fake{path: path, mu: &mu, log: h.log}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.s.serve(ctx, h.socket) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	})
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(h.socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no socket")
		}
	}
	h.c = NewClient(h.socket).(*client)
	h.c.backoff = time.Millisecond
	return h
}

// repo returns a bundle of a one-commit repository and its sha.
func repo(t *testing.T) ([]byte, string) {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("sh", "-ec", `git init -q -b main . && echo one > a.txt && git add a.txt &&
git -c user.name=t -c user.email=t@t commit -qm base && git bundle create -q ../b.bundle main 2>/dev/null || git bundle create -q b.bundle main
git rev-parse HEAD`)
	cmd.Dir = filepath.Join(dir, "w")
	if err := os.Mkdir(cmd.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := os.ReadFile(filepath.Join(dir, "b.bundle"))
	if err != nil {
		t.Fatal(err)
	}
	return bundle, strings.TrimSpace(string(out))
}

func request(id, script string) JobRequest {
	return JobRequest{ID: id, Kind: kindAgent, CLI: domain.CLIClaude, Mode: domain.JobModeWrite, Prompt: script, TimeoutSeconds: 30}
}

// run executes script as the fake CLI in a clone of the test repository.
func (h *harness) run(t *testing.T, ctx context.Context, q JobRequest) (JobResult, []domain.Event, error) {
	t.Helper()
	bundle, sha := repo(t)
	q.BaseSHA = sha
	var events []domain.Event
	res, err := h.c.Run(ctx, q, JobFiles{Bundle: bytes.NewReader(bundle)}, func(e domain.Event) { events = append(events, e) })
	return res, events, err
}

func (h *harness) noLeftovers(t *testing.T) {
	t.Helper()
	left, err := os.ReadDir(h.s.jobs)
	if err != nil || len(left) != 0 {
		t.Errorf("job files left: %v %v", left, err)
	}
}

func gone(t *testing.T, pidFile string) {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for range 200 {
		// A zombie awaiting its new parent counts as dead.
		stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) || (err == nil && strings.Contains(string(stat), ") Z ")) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("process %d is still alive", pid)
}

func TestWriteJob(t *testing.T) {
	h := start(t, roleAgent)
	q := request("run-1", `
echo two > "$DIR/a.txt"; test "$(pwd)" = "$DIR" || echo wrong-dir
env | grep -c ANTLINE_LEAK
echo "schema=$(cat "$SCHEMA_FILE")"
echo '{"type":"message","data":{"text":"key '$TOKEN'"}}'
echo '{broken'; echo boom
echo '{"type":"usage","data":{"tokens_in":1,"tokens_out":1,"cost_usd":0.1}}'
echo '{"type":"usage","data":{"tokens_in":5,"tokens_out":7,"cost_usd":0.5}}'
echo '{"type":"result","data":{"text":"done '$TOKEN'","output":{"k":"'$TOKEN'"}}}'`)
	q.Schema = json.RawMessage(`{"type":"object"}`)
	t.Setenv("ANTLINE_LEAK", "database-password")
	res, events, err := h.run(t, context.Background(), q)
	if err != nil || res.ExitCode != 0 || res.Error != "" {
		t.Fatalf("%v %+v", err, res)
	}
	if !bytes.Contains(res.Patch, []byte("+two")) {
		t.Errorf("patch: %s", res.Patch)
	}
	all, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`{"text":"0"}`, "{broken", "boom", `key [REDACTED]`, `schema={\"type\":\"object\"}`} {
		if !bytes.Contains(all, []byte(want)) {
			t.Errorf("missing %s in %s", want, all)
		}
	}
	if bytes.Contains(all, []byte(secret)) || bytes.Contains(all, []byte("wrong-dir")) {
		t.Errorf("events: %s", all)
	}
	if res.Text != "done [REDACTED]" || string(res.Output) != `{"k":"[REDACTED]"}` {
		t.Errorf("result: %q %s", res.Text, res.Output)
	}
	if u := res.Usage; u.TokensIn != 5 || u.TokensOut != 7 || u.CostUSD == nil || *u.CostUSD != 0.5 {
		t.Errorf("usage: %+v", u)
	}
	h.noLeftovers(t)
}

func TestOutcomes(t *testing.T) {
	h := start(t, roleAgent)
	tests := []struct {
		name, script string
		mode         domain.JobMode
		check        func(JobResult) bool
	}{
		{"read only returns no patch", "echo two > a.txt; echo '{\"type\":\"message\",\"data\":{\"text\":\"hi\"}}'", domain.JobModeReadOnly,
			func(r JobResult) bool { return r.Patch == nil && r.Text == "hi" && r.Error == "" }},
		{"failure", "echo two > a.txt; echo \"bad $TOKEN\" >&2; exit 3", domain.JobModeWrite,
			func(r JobResult) bool {
				return r.ExitCode == 3 && r.Patch == nil && r.Error == "exit code 3: bad [REDACTED]"
			}},
		{"CLI error result", `echo '{"type":"result","data":{"text":"no","is_error":true}}'; echo two > a.txt`, domain.JobModeWrite,
			func(r JobResult) bool { return r.Patch == nil && strings.Contains(r.Error, "no") }},
		{"credential in patch", "echo $TOKEN > a.txt", domain.JobModeWrite,
			func(r JobResult) bool {
				return r.Patch == nil && r.Error == "patch contains a credential" && r.ExitCode != 0
			}},
		{"git dir in tree is ignored", "git config core.fsmonitor 'touch pwned'; mkdir -p d/.git && echo x > d/.git/config; echo two > a.txt", domain.JobModeWrite,
			func(r JobResult) bool {
				return r.Error == "" && !bytes.Contains(r.Patch, []byte(".git/")) && !bytes.Contains(r.Patch, []byte("pwned"))
			}},
		{"workflow is returned for the worker to reject", "mkdir -p .github/workflows && echo x > .github/workflows/c.yml", domain.JobModeWrite,
			func(r JobResult) bool {
				return errors.Is(workspace.ValidatePatch(r.Patch, 1<<20), workspace.ErrWorkflowChange)
			}},
		{"escaping symlink", "ln -s /etc/passwd p", domain.JobModeWrite,
			func(r JobResult) bool {
				return errors.Is(workspace.ValidatePatch(r.Patch, 1<<20), workspace.ErrUnsafeSymlink)
			}},
		{"replaced tree", "cd .. && mv repo old && ln -s /etc repo", domain.JobModeWrite,
			func(r JobResult) bool { return r.Patch == nil && strings.Contains(r.Error, "replaced") }},
		{"background child is reaped", "sleep 30 & echo $! > " + filepath.Join(h.home, "bg"), domain.JobModeWrite,
			func(r JobResult) bool { return r.Error == "" && r.ExitCode == 0 }},
	}
	for i, tc := range tests {
		q := request("run-"+strconv.Itoa(i), tc.script)
		q.Mode = tc.mode
		res, _, err := h.run(t, context.Background(), q)
		if err != nil || !tc.check(res) {
			t.Errorf("%s: %v %+v %s", tc.name, err, res, res.Patch)
		}
	}
	gone(t, filepath.Join(h.home, "bg"))
	h.noLeftovers(t)
}

func TestHugeOutputIsBounded(t *testing.T) {
	h := start(t, roleAgent)
	res, events, err := h.run(t, context.Background(), request("run-1", `head -c 5000000 /dev/zero | tr '\0' a; echo; printf tail`))
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("%v %+v", err, res)
	}
	if len(events) != 2 || events[0].Type != domain.EventTypeRaw || len(events[0].Data) > maxLine ||
		!strings.Contains(string(events[1].Data), "tail") {
		t.Fatalf("%d events, first %d bytes", len(events), len(events[0].Data))
	}
}

func TestTimeoutKillsGroup(t *testing.T) {
	h := start(t, roleAgent)
	pid := filepath.Join(h.home, "pid")
	q := request("run-1", "echo two > a.txt; sleep 30 & echo $! > "+pid+"; wait")
	q.TimeoutSeconds = 1
	res, _, err := h.run(t, context.Background(), q)
	if err != nil || !res.TimedOut || res.Canceled || res.Patch != nil || res.ExitCode == 0 {
		t.Fatalf("%v %+v", err, res)
	}
	gone(t, pid)
	h.noLeftovers(t)
}

func waitFile(t *testing.T, name string) {
	t.Helper()
	for range 500 {
		if b, err := os.ReadFile(name); err == nil && len(b) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not start")
}

func TestKillAndCallerCancel(t *testing.T) {
	h := start(t, roleAgent)
	for _, how := range []string{"kill", "context"} {
		pid := filepath.Join(h.home, how)
		ctx, cancel := context.WithCancel(context.Background())
		type out struct {
			res JobResult
			err error
		}
		done := make(chan out, 1)
		bundle, sha := repo(t)
		q := request("run-"+how, "sleep 30 & echo $! > "+pid+"; wait")
		q.BaseSHA = sha
		go func() {
			res, err := h.c.Run(ctx, q, JobFiles{Bundle: bytes.NewReader(bundle)}, nil)
			done <- out{res, err}
		}()
		waitFile(t, pid)
		if how == "kill" {
			if _, err := h.c.Run(context.Background(), q, JobFiles{}, nil); !errors.Is(err, domain.ErrConflict) {
				t.Errorf("duplicate id: %v", err)
			}
			if err := h.c.Kill(context.Background(), q.ID); err != nil {
				t.Fatal(err)
			}
			if o := <-done; o.err != nil || !o.res.Canceled || o.res.TimedOut {
				t.Errorf("killed: %v %+v", o.err, o.res)
			}
		} else {
			cancel()
			if o := <-done; !errors.Is(o.err, context.Canceled) {
				t.Errorf("canceled: %v", o.err)
			}
		}
		cancel()
		gone(t, pid)
	}
	if err := h.c.Kill(context.Background(), "run-none"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown job: %v", err)
	}
}

func TestTestJobAndBadCommand(t *testing.T) {
	h := start(t, roleAgent)
	q := request("test-1", "ls | wc -l")
	q.Kind = kindTest
	res, err := h.c.Run(context.Background(), q, JobFiles{}, nil)
	if err != nil || res.Text != "" || res.ExitCode != 0 || res.Error != "" {
		t.Fatalf("%v %+v", err, res)
	}
	q.Model = "bad"
	res, err = h.c.Run(context.Background(), q, JobFiles{}, nil)
	if err != nil || res.Error != "no command for [REDACTED]" || res.ExitCode == 0 {
		t.Fatalf("command: %v %+v", err, res)
	}
	q.Model, q.CLI = "", domain.CLIMuse
	if res, err = h.c.Run(context.Background(), q, JobFiles{}, nil); err != nil || res.Error != "no muse" {
		t.Fatalf("adapter: %v %+v", err, res)
	}
	q.CLI, q.CLIPath = domain.CLIClaude, "/nonexistent/claude"
	if res, err = h.c.Run(context.Background(), q, JobFiles{}, nil); err != nil || !strings.Contains(res.Error, "start") {
		t.Fatalf("missing binary: %v %+v", err, res)
	}
}

func TestInvalidJobs(t *testing.T) {
	h := start(t, roleAgent)
	for name, change := range map[string]func(*JobRequest){
		"id":      func(q *JobRequest) { q.ID = "../x" },
		"timeout": func(q *JobRequest) { q.TimeoutSeconds = 0 },
		"kind":    func(q *JobRequest) { q.Kind = "shell" },
		"cli":     func(q *JobRequest) { q.CLI = "sh" },
		"model":   func(q *JobRequest) { q.Model = "--yolo" },
		"mode":    func(q *JobRequest) { q.Mode = "" },
		"path":    func(q *JobRequest) { q.CLIPath = "/bin/sh" },
		"relpath": func(q *JobRequest) { q.CLIPath = "claude" },
		"nul":     func(q *JobRequest) { q.CLIPath = "\x00" },
	} {
		q := request("run-1", "true")
		change(&q)
		if _, err := h.c.Run(context.Background(), q, JobFiles{}, nil); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	verify := JobRequest{ID: "v", Kind: kindVerify, Commands: []string{"env"}, TimeoutSeconds: 5}
	if _, err := h.c.Run(context.Background(), verify, JobFiles{}, nil); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("verify on agent runner: %v", err)
	}
	if _, err := h.c.Run(context.Background(), request("big", "true"), JobFiles{Patch: make([]byte, domain.MaxPatchBytes+1)}, nil); err == nil {
		t.Error("oversize patch accepted")
	}
}

func TestBadBodies(t *testing.T) {
	h := start(t, roleAgent)
	job := `--b
Content-Disposition: form-data; name="job"

{"id":"x","kind":"test","cli":"claude","mode":"write","timeout_seconds":5}
`
	part := func(name string) string {
		return "--b\nContent-Disposition: form-data; name=\"" + name + "\"\n\nz\n"
	}
	for name, body := range map[string]string{
		"no parts":    "",
		"wrong first": part("bundle") + "--b--\n",
		"unknown":     job + part("extra") + "--b--\n",
		"two bundles": job + part("bundle") + part("bundle") + "--b--\n",
		"cut off":     job + "--b\nContent-Disposition",
	} {
		req, err := http.NewRequest(http.MethodPost, "http://runner/jobs", strings.NewReader(strings.ReplaceAll(body, "\n", "\r\n")))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
		if res, err := h.c.do(req); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: %v %v", name, res, err)
		}
	}
	for _, path := range []string{"/jobs", "/clis/claude/login"} {
		if err := h.c.call(context.Background(), time.Second, http.MethodPost, path, "text", nil); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: %v", path, err)
		}
	}
}

func TestCLIManagement(t *testing.T) {
	h := start(t, roleAgent)
	ctx := context.Background()
	if err := h.c.Logout(ctx, domain.CLIClaude); err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("logout error: %v", err)
	}
	manual := filepath.Join(h.home, "codex")
	infos, err := h.c.CLIs(ctx, map[domain.CLIName]string{domain.CLICodex: manual, domain.CLIClaude: ""})
	if err != nil || len(infos) != len(agentcli.Names) {
		t.Fatalf("%v %+v", err, infos)
	}
	by := map[domain.CLIName]CLIInfo{}
	for _, i := range infos {
		by[i.Name] = i
	}
	if i := by[domain.CLIClaude]; i.Status != domain.CLIStateReady || len(i.Models) != 1 || !i.Isolated {
		t.Errorf("claude: %+v", i)
	}
	if i := by[domain.CLICodex]; i.Path != manual {
		t.Errorf("manual path: %+v", i)
	}
	if i := by[domain.CLIOpenCode]; i.Status != domain.CLIStateError || i.Detail != "broken [REDACTED]" || i.Models == nil {
		t.Errorf("opencode: %+v", i)
	}
	if i := by[domain.CLIMuse]; i.Detail != "no muse" {
		t.Errorf("muse: %+v", i)
	}
	if _, err := h.c.CLIs(ctx, map[domain.CLIName]string{domain.CLICodex: "/bin/sh"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("path: %v", err)
	}

	if err := h.c.Login(ctx, domain.CLIClaude, agentcli.Credential{Method: "token", Secret: "s3cret-value"}); err != nil {
		t.Fatal(err)
	}
	err = h.c.Login(ctx, domain.CLIClaude, agentcli.Credential{Method: "import", Secret: "s3cret-value"})
	if !errors.Is(err, domain.ErrInvalidInput) || strings.Contains(err.Error(), "s3cret-value") {
		t.Errorf("login error: %v", err)
	}
	if err := h.c.Logout(ctx, domain.CLIClaude); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*h.log, ","); got != "login token,logout" {
		t.Errorf("calls: %s", got)
	}
	for _, err := range []error{
		h.c.Login(ctx, "sh", agentcli.Credential{}), h.c.Logout(ctx, "sh"),
	} {
		if !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("unknown CLI: %v", err)
		}
	}
	if err := h.c.Login(ctx, domain.CLIMuse, agentcli.Credential{}); err == nil {
		t.Error("adapter error lost")
	}
}

func TestVerifyRole(t *testing.T) {
	h := start(t, roleVerify)
	ctx := context.Background()
	bundle, sha := repo(t)
	patch := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-one\n+two\n"
	t.Setenv("ANTLINE_LEAK", "database-password")
	q := JobRequest{ID: "v1", Kind: kindVerify, BaseSHA: sha, TimeoutSeconds: 30, Commands: []string{
		"cat a.txt; env | grep -c ANTLINE_LEAK; echo err >&2",
		"yes line | head -n 100000; exit 4",
		"echo never",
	}}
	res, err := h.c.Run(ctx, q, JobFiles{Bundle: bytes.NewReader(bundle), Patch: []byte(patch)}, nil)
	if err != nil || res.ExitCode != 4 || len(res.Checks) != 2 || res.Patch != nil {
		t.Fatalf("%v %+v", err, res)
	}
	if got := res.Checks[0].Output; got != "two\n0\nerr\n" {
		t.Errorf("output: %q", got)
	}
	if got := res.Checks[1].Output; len(got) > maxCheck || !strings.HasPrefix(got, "line\n") {
		t.Errorf("tail: %d %.10q", len(got), got)
	}

	q.ID, q.Commands, q.TimeoutSeconds = "v2", []string{"sleep 30", "echo never"}, 1
	res, err = h.c.Run(ctx, q, JobFiles{Bundle: bytes.NewReader(bundle)}, nil)
	if err != nil || !res.TimedOut || len(res.Checks) != 1 {
		t.Fatalf("timeout: %v %+v", err, res)
	}
	q.ID = "v3"
	res, err = h.c.Run(ctx, q, JobFiles{Bundle: bytes.NewReader(bundle), Patch: []byte("junk")}, nil)
	if err != nil || res.Error == "" || len(res.Checks) != 0 {
		t.Fatalf("bad patch: %v %+v", err, res)
	}

	if _, err := h.c.CLIs(ctx, nil); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("/clis: %v", err)
	}
	if _, err := h.c.Run(ctx, request("a", "true"), JobFiles{}, nil); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("agent job: %v", err)
	}
	q.ID, q.Commands = "v4", nil
	if _, err := h.c.Run(ctx, q, JobFiles{}, nil); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("no commands: %v", err)
	}
	h.noLeftovers(t)
}

func TestServeSocket(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	config := ServerConfig{Role: roleVerify, HomeDir: t.TempDir()}
	fails := func(socket string) {
		t.Helper()
		config.SocketPath = socket
		if err := Serve(ctx, config); !errors.Is(err, domain.ErrUnavailable) {
			t.Errorf("%s: %v", socket, err)
		}
	}
	dir := shortDir(t)
	fails(filepath.Join(dir, "missing", "r.sock"))
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fails(file)
	open := shortDir(t)
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	fails(filepath.Join(open, "r.sock"))
	if err := Serve(ctx, ServerConfig{Role: "root"}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("role: %v", err)
	}

	h := start(t, roleVerify)
	fails(h.socket) // another runner is listening

	// A stale socket is replaced, and leftover job files are removed.
	socket := filepath.Join(dir, "stale.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	left := filepath.Join(config.HomeDir, "antline-jobs", roleVerify, "job-old")
	if err := os.MkdirAll(left, 0o700); err != nil {
		t.Fatal(err)
	}
	config.SocketPath = socket
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, config) }()
	for range 500 {
		if _, err := os.Stat(left); os.IsNotExist(err) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(left); !os.IsNotExist(err) {
		t.Error("old job files kept")
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("serve: %v", err)
	}
}

// answer is a runner that replies with a fixed body.
func answer(t *testing.T, status int, body string) *client {
	t.Helper()
	socket := filepath.Join(shortDir(t), "r.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return NewClient(socket).(*client)
}

func TestClientRejectsBadAnswers(t *testing.T) {
	ctx := context.Background()
	q := request("run-1", "true")
	for name, c := range map[string]*client{
		"no result":  answer(t, 200, `{"event":{"type":"raw"}}`+"\n"),
		"not json":   answer(t, 200, "nope\n"),
		"bad status": answer(t, 418, "nope"),
	} {
		if _, err := c.Run(ctx, q, JobFiles{}, nil); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := answer(t, 200, "nope").CLIs(ctx, nil); err == nil {
		t.Error("bad CLI list accepted")
	}

	down := NewClient(filepath.Join(t.TempDir(), "none")).(*client)
	down.backoff = time.Millisecond
	if err := down.Kill(ctx, "x"); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("down: %v", err)
	}
	if _, err := down.Run(ctx, q, JobFiles{}, nil); !errors.Is(err, domain.ErrUnavailable) {
		t.Errorf("down run: %v", err)
	}
	down.backoff = time.Minute
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := down.Kill(short, "x"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("retry wait: %v", err)
	}
}
