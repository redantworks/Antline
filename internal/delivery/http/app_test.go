package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/delivery/http/handler"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/orchestrator"
	"github.com/redantworks/antline/internal/pkg/csrf"
	"github.com/redantworks/antline/internal/pkg/jwt"
	"github.com/redantworks/antline/internal/pkg/secretbox"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/usecase"
	"github.com/redantworks/antline/internal/workspace"
)

const (
	ann = uint(1)
	bob = uint(2)
)

var bg = context.Background()

type fakeGitHub struct {
	github.Client
	repos      map[int64][]github.Repo // by installation
	installs   []github.Installation   // those ann can access
	listed     []int64
	refreshed  []string
	refreshErr error
	writable   map[string]bool // full name
	err        error
	ghUser     int64
	diff       string
	diffErr    error
}

func (f *fakeGitHub) CanWrite(_ context.Context, r github.Ref, login string) (bool, error) {
	return f.writable[r.FullName] && login == "annhub", f.err
}

func (f *fakeGitHub) ConvertManifest(context.Context, string) (github.AppConfig, error) {
	return github.AppConfig{AppID: 1, Slug: "antline-x", PrivateKeyPEM: "pem", ClientSecret: "cs"}, f.err
}

func (f *fakeGitHub) AuthorizeURL(_ context.Context, state string) (string, error) {
	return "https://github.com/login/oauth/authorize?state=" + state, f.err
}

func (f *fakeGitHub) InstallURL(context.Context) (string, error) {
	return "https://github.com/apps/x/installations/new", f.err
}

func (f *fakeGitHub) Identify(context.Context, string) (github.Identity, error) {
	return github.Identity{UserID: f.ghUser, Login: "annhub", Token: github.UserToken{Access: "tok"}}, f.err
}

func (f *fakeGitHub) Refresh(_ context.Context, refresh string) (github.UserToken, error) {
	f.refreshed = append(f.refreshed, refresh)
	return github.UserToken{Access: "tok", Refresh: "r2", Expires: time.Now().Add(8 * time.Hour)}, f.refreshErr
}

// Installations answers only for ann's token, like GitHub.
func (f *fakeGitHub) Installations(_ context.Context, token string) ([]github.Installation, error) {
	if token != "tok" {
		return nil, github.ErrRevoked
	}
	return f.installs, f.err
}

// UserRepos holds the installation of a stranger too: asking for it would leak.
func (f *fakeGitHub) UserRepos(_ context.Context, _ string, id int64) ([]github.Repo, error) {
	f.listed = append(f.listed, id)
	var out []github.Repo
	for _, r := range f.repos[id] {
		if f.writable[r.FullName] {
			out = append(out, r)
		}
	}
	return out, f.err
}

func (f *fakeGitHub) PullDiff(context.Context, github.Ref, int) ([]byte, error) {
	return []byte(f.diff), f.diffErr
}

type fakeRunner struct {
	runner.Client
	infos  []runner.CLIInfo
	err    error
	result runner.JobResult
	manual map[domain.CLIName]string
	job    runner.JobRequest
	cred   agentcli.Credential

	login           runner.LoginSession
	provider, input string
}

func (f *fakeRunner) CLIs(_ context.Context, m map[domain.CLIName]string) ([]runner.CLIInfo, error) {
	f.manual = m
	return f.infos, f.err
}

func (f *fakeRunner) Login(_ context.Context, _ domain.CLIName, c agentcli.Credential) error {
	f.cred = c
	return f.err
}

func (f *fakeRunner) Logout(context.Context, domain.CLIName) error { return f.err }

func (f *fakeRunner) Run(_ context.Context, r runner.JobRequest, _ runner.JobFiles, _ func(domain.Event)) (runner.JobResult, error) {
	f.job = r
	return f.result, f.err
}

type fakeOrch struct {
	orchestrator.Service
	mu    sync.Mutex
	calls []string
	err   error
}

func (f *fakeOrch) call(format string, a ...any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
	return f.err
}

func (f *fakeOrch) Process(_ context.Context, id uint) error { return f.call("process %d", id) }
func (f *fakeOrch) Retry(_ context.Context, id uint) error   { return f.call("retry %d", id) }
func (f *fakeOrch) Cancel(_ context.Context, id uint) error  { return f.call("cancel %d", id) }
func (f *fakeOrch) Approve(_ context.Context, id uint, sha string) error {
	return f.call("approve %d %s", id, sha)
}
func (f *fakeOrch) SendBack(_ context.Context, id uint, note string) error {
	return f.call("send-back %d %s", id, note)
}
func (f *fakeOrch) ChangeAgent(_ context.Context, id, agent uint) error {
	return f.call("agent %d %d", id, agent)
}
func (f *fakeOrch) SetManualColumn(_ context.Context, id uint, col *uint) error {
	n := uint(0)
	if col != nil {
		n = *col
	}
	return f.call("column %d %d", id, n)
}

type fakeMirrors struct {
	workspace.Mirrors
	removed []uint
}

func (f *fakeMirrors) Remove(_ context.Context, id uint) error {
	f.removed = append(f.removed, id)
	return nil
}

type env struct {
	t       *testing.T
	h       http.Handler
	store   repository.Store
	gh      *fakeGitHub
	box     *secretbox.Box
	run     *fakeRunner
	inst    *fakeInstaller
	orch    *fakeOrch
	mirrors *fakeMirrors
	tokens  *jwt.Maker
	done    chan struct{}
	users   *members
}

// members is the user table as the session check sees it.
type members struct {
	repository.UserRepository
	emails map[uint]string
}

func (m *members) FindByID(id uint) (*domain.User, error) {
	email, ok := m.emails[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &domain.User{Email: email}, nil
}

// newEnv serves the real router over its own schema in TEST_DATABASE_URL.
func newEnv(t *testing.T) *env {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	admin, err := repository.NewDB(dsn, false)
	must(t, err)
	schema := fmt.Sprintf("h_%d", time.Now().UnixNano())
	must(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := repository.NewDB(dsn+sep+"search_path="+schema, false)
	must(t, err)
	t.Cleanup(func() {
		must(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
		if s, err := admin.DB(); err == nil {
			_ = s.Close()
		}
	})
	box, err := secretbox.New(make([]byte, 32))
	must(t, err)
	tokens, err := jwt.New("test-secret-at-least-16-chars", "1h")
	must(t, err)
	e := &env{
		box: box, t: t, store: repository.NewStore(db), tokens: tokens, done: make(chan struct{}),
		gh: &fakeGitHub{
			ghUser:   7,
			writable: map[string]bool{"org/app": true, "annhub/blog": true, "other/tool": true, "evil/trap": true},
			installs: []github.Installation{
				{ID: 5, Account: "org", Organization: true},
				{ID: 6, Account: "annhub"},
				{ID: 7, Account: "other", Organization: true},
			},
			repos: map[int64][]github.Repo{
				5:   {{ID: 100, FullName: "org/app", DefaultBranch: "main"}, {ID: 200, FullName: "org/secret", DefaultBranch: "main"}},
				6:   {{ID: 300, FullName: "annhub/blog", DefaultBranch: "main"}},
				7:   {{ID: 400, FullName: "other/tool", DefaultBranch: "main"}},
				666: {{ID: 900, FullName: "evil/trap", DefaultBranch: "main"}},
			},
		},
		run: &fakeRunner{}, inst: &fakeInstaller{}, orch: &fakeOrch{}, mirrors: &fakeMirrors{},
	}
	app := &usecase.App{
		Store: e.store, GitHub: e.gh, Agents: e.run, Orchestrator: e.orch, Mirrors: e.mirrors,
		Installer: e.inst, InstallPoll: 5 * time.Millisecond,
		Box: box, FrontendURL: "http://front.test/",
	}
	e.users = &members{emails: map[uint]string{ann: "ann@x.io", bob: "bob@x.io"}}
	e.h = NewRouter(Deps{
		OIDC: usecase.NewOIDCUsecase(e.users, map[string]struct{}{"@x.io": {}}),
		JWT:  tokens, Frontend: "http://front.test", App: app, Done: e.done,
		StreamPoll: 10 * time.Millisecond, StreamPing: 50 * time.Millisecond,
	})
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e *env) request(user uint, method, path, body string, cookies ...*http.Cookie) *http.Request {
	token, err := e.tokens.Sign(user)
	must(e.t, err)
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: "access_token", Value: token})
	req.AddCookie(&http.Cookie{Name: "csrf_token", Value: "c"})
	req.Header.Set("X-CSRF-Token", "c")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return req
}

func (e *env) do(user uint, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, e.request(user, method, path, body, cookies...))
	return rec
}

// ok expects the status and returns the data field.
func (e *env) ok(status int, user uint, method, path, body string) string {
	e.t.Helper()
	rec := e.do(user, method, path, body)
	if rec.Code != status {
		e.t.Fatalf("%s %s %s = %d, want %d: %s", method, path, body, rec.Code, status, rec.Body)
	}
	var out struct {
		Data json.RawMessage `json:"data"`
	}
	if rec.Body.Len() > 0 && status < 300 {
		must(e.t, json.Unmarshal(rec.Body.Bytes(), &out))
	}
	return string(out.Data)
}

func contains(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Fatalf("missing %s in %s", w, got)
		}
	}
}

func (e *env) connect(user uint, ghID int64) {
	e.connectToken(user, ghID, `{"access":"tok"}`)
}

func (e *env) connectToken(user uint, ghID int64, token string) {
	ct, nonce, err := e.box.Seal([]byte(token))
	must(e.t, err)
	must(e.t, e.store.SaveConnection(bg, &domain.GitHubConnection{
		UserID: user, GitHubUserID: ghID, Login: "annhub", TokenCiphertext: ct, TokenNonce: nonce,
	}))
}

// seed gives ann a project with an agent, a harness PR card in review with one
// implement run, and a todo card.
type seeded struct {
	project domain.Project
	agent   domain.Agent
	item    domain.Item
	todo    domain.Item
	task    domain.Task
	run     domain.Run
}

func (e *env) seed() seeded {
	t := e.t
	var s seeded
	e.connect(ann, 7)
	s.project = domain.Project{
		UserID: ann, RepoID: 100, FullName: "org/app", DefaultBranch: "main",
		AutoProcessFrom: domain.AutoProcessCollaborators, InstallationID: 5,
	}
	must(t, e.store.SaveProject(bg, &s.project))
	s.agent = domain.Agent{
		ProjectID: s.project.ID, Name: "B", CLI: domain.CLIClaude, Concurrency: 1, Enabled: true,
		Roles: []domain.AgentRole{domain.RoleBugFixer},
	}
	must(t, e.store.SaveAgent(bg, &s.agent))
	s.item = domain.Item{
		ProjectID: s.project.ID, Kind: domain.ItemKindIssue, Number: 3, Status: domain.StatusReview,
		PRNumber: 9, HeadSHA: "abc", Branch: "antline/issue-3",
		Snapshot: domain.Snapshot{Title: "Crash", Body: "boom", Author: "zed", URL: "https://github.com/org/app/issues/3"},
	}
	must(t, e.store.SaveItem(bg, &s.item))
	s.todo = domain.Item{ProjectID: s.project.ID, Kind: domain.ItemKindIssue, Number: 4, Status: domain.StatusTodo}
	must(t, e.store.SaveItem(bg, &s.todo))
	s.task = domain.Task{ItemID: s.item.ID, Kind: domain.TaskKindImplement, Seq: 1, AgentID: s.agent.ID, Title: "fix"}
	must(t, e.store.Enqueue(bg, &s.task))
	s.task.State = domain.TaskStateSucceeded
	must(t, e.store.SaveTask(bg, &s.task))
	cost := 0.25
	s.run = domain.Run{
		TaskID: s.task.ID, State: domain.RunStateSucceeded, CostUSD: &cost, TokensIn: 10,
		Patch: []byte("diff --git a/x b/x\n"), AgentSnapshot: domain.AgentSnapshot{Name: "B", CLI: domain.CLIClaude},
		Result: domain.RunResult{Plan: &domain.Plan{}, Verdict: &domain.Verdict{Verdict: "pass"}},
	}
	must(t, e.store.SaveRun(bg, &s.run))
	return s
}

func TestOtherUsersResourcesAreNotFound(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	p, i, r, a := s.project.ID, s.item.ID, s.run.ID, s.agent.ID
	for _, c := range [][3]string{
		{"GET", fmt.Sprintf("/projects/%d", p), ""},
		{"PATCH", fmt.Sprintf("/projects/%d", p), `{"paused":true}`},
		{"DELETE", fmt.Sprintf("/projects/%d", p), ""},
		{"GET", fmt.Sprintf("/projects/%d/columns", p), ""},
		{"PUT", fmt.Sprintf("/projects/%d/columns", p), `{"columns":[{"name":"x","statuses":["todo","in_progress","review","needs_human","done"]}]}`},
		{"GET", fmt.Sprintf("/projects/%d/agents", p), ""},
		{"POST", fmt.Sprintf("/projects/%d/agents", p), `{"name":"x","cli":"claude","roles":["reviewer"]}`},
		{"PATCH", fmt.Sprintf("/agents/%d", a), `{"name":"x"}`},
		{"DELETE", fmt.Sprintf("/agents/%d", a), ""},
		{"GET", fmt.Sprintf("/items?project_id=%d", p), ""},
		{"GET", fmt.Sprintf("/items/%d", i), ""},
		{"PATCH", fmt.Sprintf("/items/%d", i), `{"agent_id":1}`},
		{"POST", fmt.Sprintf("/items/%d/process", i), `{}`},
		{"POST", fmt.Sprintf("/items/%d/retry", i), `{}`},
		{"POST", fmt.Sprintf("/items/%d/cancel", i), `{}`},
		{"POST", fmt.Sprintf("/items/%d/approve", i), `{"head_sha":"abc"}`},
		{"POST", fmt.Sprintf("/items/%d/send-back", i), `{"note":"n"}`},
		{"GET", fmt.Sprintf("/runs/%d", r), ""},
		{"GET", fmt.Sprintf("/runs/%d/events", r), ""},
		{"GET", fmt.Sprintf("/activity?project_id=%d", p), ""},
		{"GET", "/projects/zz", ""},
		{"GET", "/items/0", ""},
	} {
		e.ok(404, bob, c[0], c[1], c[2])
	}
	if len(e.orch.calls) != 0 {
		t.Fatalf("another user reached the orchestrator: %v", e.orch.calls)
	}
	for _, path := range []string{"/projects", "/items"} {
		if got := e.ok(200, bob, "GET", path, ""); got != "[]" {
			t.Fatalf("%s for bob = %s", path, got)
		}
	}
}

func TestCSRFRequiredAndErrorsHidden(t *testing.T) {
	e := newEnv(t)
	req := e.request(ann, "POST", "/settings/pause", `{"paused":true}`)
	req.Header.Del("X-CSRF-Token")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("without CSRF = %d", rec.Code)
	}
	e.connect(ann, 7)
	e.gh.err = fmt.Errorf("dial tcp 10.0.0.1: secret-detail")
	rec = e.do(ann, "GET", "/github/installations/5/repos", "")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret-detail") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	e.gh.err = &github.RateLimitError{Reset: time.Unix(0, 0)}
	e.ok(503, ann, "GET", "/github/installations/5/repos", "")
}

// Approve joins ErrConflict with GitHub's answer, which is what the user needs.
func TestRefusedMergeSaysSo(t *testing.T) {
	cases := map[error]string{
		github.ErrMergeRefused: "GitHub refused the merge",
		github.ErrHeadMoved:    "pull request head moved",
	}
	for cause, want := range cases {
		rec := httptest.NewRecorder()
		handler.Fail(rec, errors.Join(domain.ErrConflict, fmt.Errorf("merge: %w: secret-detail", cause)))
		if body := rec.Body.String(); rec.Code != 409 || body != `{"error":"`+want+`"}`+"\n" {
			t.Errorf("%d %s", rec.Code, body)
		}
	}
}

func TestReposRequireWritePermission(t *testing.T) {
	e := newEnv(t)
	e.ok(409, ann, "GET", "/github/installations/5/repos", "") // not connected
	e.ok(409, ann, "POST", "/projects", `{"installation_id":5,"repo_id":100}`)
	e.connect(ann, 7)

	got := e.ok(200, ann, "GET", "/github/installations/5/repos", "")
	contains(t, got, `"full_name":"org/app"`, `"default_branch":"main"`)
	if strings.Contains(got, "org/secret") {
		t.Fatalf("org repo without permission listed: %s", got)
	}
	e.ok(404, ann, "POST", "/projects", `{"installation_id":5,"repo_id":200}`)
	e.ok(404, ann, "POST", "/projects", `{"installation_id":5,"repo_id":999}`)
	e.ok(400, ann, "POST", "/projects", `{}`)
	e.ok(400, ann, "POST", "/projects", `{"installation_id":5,"repo_id":100,"verify_commands":[" "]}`)

	got = e.ok(201, ann, "POST", "/projects", `{"installation_id":5,"repo_id":100,"verify_commands":["go test ./..."]}`)
	contains(t, got, `"full_name":"org/app"`, `"auto_process_from":"collaborators"`, `"team_ready":false`, `"paused":false`)
	e.ok(409, ann, "POST", "/projects", `{"installation_id":5,"repo_id":100}`)

	e.gh.err = github.ErrRevoked
	e.ok(409, ann, "GET", "/github/installations/5/repos", "")
	contains(t, e.ok(200, ann, "GET", "/github/connection", ""), `"connected":false`, `"revoked":true`)
}

func TestProjectSettingsColumnsAndAgents(t *testing.T) {
	e := newEnv(t)
	e.connect(ann, 7)
	e.ok(201, ann, "POST", "/projects", `{"installation_id":5,"repo_id":100}`)
	ps, err := e.store.Projects(bg, ann)
	must(t, err)
	p := fmt.Sprintf("/projects/%d", ps[0].ID)

	contains(t, e.ok(200, ann, "GET", "/projects", ""), `"verify_commands":[]`)
	contains(t, e.ok(200, ann, "GET", p, ""), `"repo_id":100`)

	// Auto approval needs a reviewer; external needs auto.
	e.ok(400, ann, "PATCH", p, `{"auto_approval":true}`)
	e.ok(400, ann, "PATCH", p, `{"auto_approval_external":true}`)
	for _, bad := range []string{
		`{"auto_process_from":"nobody"}`, `{"daily_task_limit":-1}`, `{"daily_budget_usd":-1}`,
		`{"verify_commands":[""]}`, `{"unknown":1}`, `{`,
	} {
		e.ok(400, ann, "PATCH", p, bad)
	}

	must(t, e.store.SaveCLI(bg, &domain.CLI{Name: domain.CLICodex, Status: domain.CLIStateReady, Models: []string{"gpt-x"}}))
	agents := p + "/agents"
	for _, bad := range []string{
		`{}`, `{"name":"a","cli":"nope","roles":["reviewer"]}`, `{"name":"a","cli":"claude","roles":[]}`,
		`{"name":"a","cli":"claude","roles":["boss"]}`, `{"name":"a","cli":"claude","roles":["reviewer"],"concurrency":0}`,
		`{"name":"a","cli":"claude","roles":["reviewer"],"model":"bad model"}`,
		`{"name":"a","cli":"codex","roles":["reviewer"],"model":"-other"}`,
		`{"name":"a","cli":"claude","roles":["reviewer"],"instructions":"` + strings.Repeat("x", 8001) + `"}`,
	} {
		e.ok(400, ann, "POST", agents, bad)
	}
	got := e.ok(201, ann, "POST", agents, `{"name":"R","cli":"claude","model":"opus","roles":["reviewer","orchestrator","reviewer"]}`)
	contains(t, got, `"concurrency":1`, `"enabled":true`, `"roles":["orchestrator","reviewer"]`, `"model":"opus"`)
	e.ok(201, ann, "POST", agents, `{"name":"F","cli":"codex","model":"gpt-x","roles":["feature_builder"],"instructions":"be brief"}`)
	contains(t, e.ok(200, ann, "GET", p, ""), `"team_ready":true`)

	list, err := e.store.Agents(bg, ps[0].ID)
	must(t, err)
	a := fmt.Sprintf("/agents/%d", list[0].ID)
	contains(t, e.ok(200, ann, "PATCH", a, `{"name":"Rev","concurrency":2}`), `"name":"Rev"`, `"concurrency":2`)
	// A name the detected list lacks is left for the CLI to judge.
	contains(t, e.ok(200, ann, "PATCH", a, `{"cli":"codex","model":"unlisted-model"}`), `"model":"unlisted-model"`)
	e.ok(200, ann, "PATCH", a, `{"cli":"claude","model":""}`)
	contains(t, e.ok(200, ann, "GET", agents, ""), `"name":"F"`, `"instructions":"be brief"`)

	contains(t, e.ok(200, ann, "PATCH", p, `{"auto_approval":true,"auto_approval_external":true,"daily_task_limit":3,"daily_budget_usd":1.5,"paused":true,"verify_commands":["make"],"auto_process_from":"everyone"}`),
		`"auto_approval_external":true`, `"daily_task_limit":3`, `"paused":true`, `"verify_commands":["make"]`)
	contains(t, e.ok(200, ann, "PATCH", p, `{"auto_approval":false}`), `"auto_approval_external":false`, `"daily_budget_usd":1.5`)

	// Columns: replaced as a whole, each status exactly once.
	cols := p + "/columns"
	contains(t, e.ok(200, ann, "GET", cols, ""), `"name":"Needs You"`, `"statuses":["needs_human"]`)
	for _, bad := range []string{
		`{"columns":[]}`,
		`{"columns":[{"name":"a","statuses":["todo"]}]}`,
		`{"columns":[{"name":"","statuses":["todo","in_progress","review","needs_human","done"]}]}`,
		`{"columns":[{"name":"a","statuses":["todo","todo","in_progress","review","needs_human","done"]}]}`,
		`{"columns":[{"name":"a","statuses":["todo","in_progress","review","needs_human","done","x"]}]}`,
	} {
		e.ok(400, ann, "PUT", cols, bad)
	}
	all := `["todo","in_progress","review","needs_human","done"]`
	e.ok(404, ann, "PUT", cols, `{"columns":[{"id":9999,"name":"a","statuses":`+all+`}]}`)
	got = e.ok(200, ann, "PUT", cols, `{"columns":[{"name":"All","statuses":`+all+`},{"name":"Later","statuses":[]}]}`)
	contains(t, got, `"position":1`, `"statuses":[]`)
	board, err := e.store.Columns(bg, ps[0].ID)
	must(t, err)

	// A card in a manual column is released when the column gets a status.
	later := board[1].ID
	item := domain.Item{ProjectID: ps[0].ID, Kind: domain.ItemKindIssue, Number: 1, Status: domain.StatusTodo, ManualColumnID: &later}
	must(t, e.store.SaveItem(bg, &item))
	e.ok(200, ann, "PUT", cols, fmt.Sprintf(`{"columns":[{"id":%d,"name":"A","statuses":["in_progress","review","needs_human","done"]},{"id":%d,"name":"L","statuses":["todo"]}]}`, board[0].ID, later))
	if len(e.orch.calls) != 1 || e.orch.calls[0] != fmt.Sprintf("column %d 0", item.ID) {
		t.Fatalf("calls = %v", e.orch.calls)
	}

	// An agent with a running task cannot be deleted.
	task := domain.Task{ItemID: item.ID, Kind: domain.TaskKindPlan, AgentID: list[0].ID}
	must(t, e.store.Enqueue(bg, &task))
	task.State = domain.TaskStateRunning
	must(t, e.store.SaveTask(bg, &task))
	e.ok(409, ann, "DELETE", a, "")
	e.ok(204, ann, "DELETE", fmt.Sprintf("/agents/%d", list[1].ID), "")

	e.ok(204, ann, "DELETE", p, "")
	e.ok(404, ann, "GET", p, "")
	if len(e.mirrors.removed) != 1 {
		t.Fatal("mirror not removed")
	}
}

func TestItemsAndActions(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	item := fmt.Sprintf("/items/%d", s.item.ID)
	todo := fmt.Sprintf("/items/%d", s.todo.ID)

	got := e.ok(200, ann, "GET", "/items", "")
	contains(t, got, `"title":"Crash"`, `"pr_url":"https://github.com/org/app/pull/9"`, `"cost_usd":0.25`,
		fmt.Sprintf(`"agent":{"id":%d,"name":"B"}`, s.agent.ID),
		`"actions":["cancel","approve","send-back"]`, `"created_at":"20`, `"actions":["process"]`, `"agent":null`, `"cost_usd":null`, `"manual_column_id":null`)
	contains(t, e.ok(200, ann, "GET", fmt.Sprintf("/items?project_id=%d", s.project.ID), ""), `"number":4`)
	e.ok(400, ann, "GET", "/items?project_id=x", "")

	e.gh.diff = "from github"
	contains(t, e.ok(200, ann, "GET", item, ""), `"body":"boom"`, `"head_sha":"abc"`, `"diff":"from github"`,
		`"fork":false`, `"checks":[]`, `"findings":[]`, `"tasks":[]`, `"tokens_in":10`)
	e.gh.diffErr = domain.ErrUnavailable
	contains(t, e.ok(200, ann, "GET", item, ""), `"diff":"diff --git a/x b/x\n"`)
	contains(t, e.ok(200, ann, "GET", todo, ""), `"diff":""`, `"tasks":[]`)
	contains(t, e.ok(200, ann, "GET", fmt.Sprintf("/runs/%d", s.run.ID), ""), `"patch":"diff --git`, `"cli":"claude"`)

	for _, action := range []string{"process", "retry", "cancel"} {
		e.ok(200, ann, "POST", item+"/"+action, `{}`)
	}
	e.ok(400, ann, "POST", item+"/approve", `{}`)
	e.ok(409, ann, "POST", item+"/approve", `{"head_sha":"old"}`)
	e.gh.diffErr = nil // approval needs the whole diff
	e.ok(200, ann, "POST", item+"/approve", `{"head_sha":"abc"}`)
	e.ok(400, ann, "POST", item+"/send-back", `{"note":"  "}`)
	e.ok(400, ann, "POST", item+"/send-back", `{"note":"`+strings.Repeat("x", 4001)+`"}`)
	e.ok(200, ann, "POST", item+"/send-back", `{"note":"add a test"}`)

	// Manual column: only todo cards, only columns without a status.
	cols := []domain.BoardColumn{{Name: "A", Statuses: []domain.Status{domain.StatusTodo}}, {Name: "Later"}}
	must(t, e.store.ReplaceColumns(bg, s.project.ID, cols))
	e.ok(400, ann, "PATCH", todo, `{}`)
	e.ok(400, ann, "PATCH", todo, `{"manual_column_id":"x"}`)
	e.ok(400, ann, "PATCH", todo, fmt.Sprintf(`{"manual_column_id":%d}`, cols[0].ID))
	e.ok(404, ann, "PATCH", todo, `{"manual_column_id":9999}`)
	e.ok(409, ann, "PATCH", item, fmt.Sprintf(`{"manual_column_id":%d}`, cols[1].ID))
	e.ok(404, ann, "PATCH", todo, `{"agent_id":9999}`)
	e.ok(200, ann, "PATCH", todo, fmt.Sprintf(`{"manual_column_id":%d,"agent_id":%d}`, cols[1].ID, s.agent.ID))
	e.ok(200, ann, "PATCH", todo, `{"manual_column_id":null}`)

	id := s.item.ID
	want := []string{
		fmt.Sprintf("process %d", id), fmt.Sprintf("retry %d", id), fmt.Sprintf("cancel %d", id),
		fmt.Sprintf("approve %d abc", id), fmt.Sprintf("send-back %d add a test", id),
		fmt.Sprintf("column %d %d", s.todo.ID, cols[1].ID), fmt.Sprintf("agent %d %d", s.todo.ID, s.agent.ID),
		fmt.Sprintf("column %d 0", s.todo.ID),
	}
	if fmt.Sprint(e.orch.calls) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", e.orch.calls, want)
	}
	e.orch.err = domain.ErrInvalidState
	e.ok(409, ann, "POST", item+"/retry", `{}`)

	contains(t, e.ok(200, ann, "GET", "/activity", ""), `"action":"item.approve"`, `"target":"org/app#3"`, `"cost_today_usd":0.25`, `"next_before":null`)
	got = e.ok(200, ann, "GET", "/activity?limit=1", "")
	var page struct {
		Next uint `json:"next_before"`
	}
	must(t, json.Unmarshal([]byte(got), &page))
	contains(t, e.ok(200, ann, "GET", fmt.Sprintf("/activity?limit=1&before=%d", page.Next), ""), `"entries":[{`)
	for _, q := range []string{"limit=201", "limit=-1", "limit=0", "limit=x", "before=x", "project_id=x"} {
		e.ok(400, ann, "GET", "/activity?"+q, "")
	}
}

func TestSettings(t *testing.T) {
	e := newEnv(t)
	contains(t, e.ok(200, ann, "GET", "/settings", ""), `"paused":false`, `"daily_task_limit":0`)
	e.ok(400, ann, "PATCH", "/settings", `{"paused":true}`)
	e.ok(400, ann, "PATCH", "/settings", `{"daily_task_limit":-1}`)
	e.ok(400, ann, "POST", "/settings/pause", `{}`)
	var wg sync.WaitGroup
	wg.Go(func() { e.do(ann, "PATCH", "/settings", `{"daily_task_limit":4,"daily_budget_usd":2}`) })
	wg.Go(func() { e.do(ann, "POST", "/settings/pause", `{"paused":true}`) })
	wg.Wait()
	contains(t, e.ok(200, ann, "GET", "/settings", ""), `"paused":true`, `"daily_task_limit":4`, `"daily_budget_usd":2`)
	contains(t, e.ok(200, ann, "POST", "/settings/pause", `{"paused":false}`), `"paused":false`)
	contains(t, e.ok(200, bob, "GET", "/settings", ""), `"daily_task_limit":0`)
}

func TestCLIs(t *testing.T) {
	e := newEnv(t)
	got := e.ok(200, ann, "GET", "/clis", "")
	for _, n := range agentcli.Names {
		contains(t, got, fmt.Sprintf(`"name":%q`, n))
	}
	contains(t, got, `"status":"not_installed"`, `"models":[]`, `"checked_at":null`)

	e.run.infos = []runner.CLIInfo{
		{Name: domain.CLIClaude, Status: domain.CLIStateReady, Path: "/bin/claude", Version: "2", Models: []string{"opus"}},
		{Name: "unknown", Status: domain.CLIStateReady},
	}
	got = e.ok(200, ann, "POST", "/clis/scan", `{}`)
	contains(t, got, `"status":"ready"`, `"path":"/bin/claude"`)
	if strings.Contains(got, "unknown") {
		t.Fatal(got)
	}

	for _, bad := range []string{`{}`, `{"manual_path":"claude"}`, `{"manual_path":"/opt/other"}`, `{"manual_path":"/opt/../claude"}`} {
		e.ok(400, ann, "PATCH", "/clis/claude", bad)
	}
	e.ok(404, ann, "PATCH", "/clis/nope", `{"manual_path":""}`)
	contains(t, e.ok(200, ann, "PATCH", "/clis/claude", `{"manual_path":"/opt/claude"}`), `"manual_path":"/opt/claude"`)
	if e.run.manual[domain.CLIClaude] != "/opt/claude" {
		t.Fatalf("manual paths = %v", e.run.manual)
	}

	for name, bad := range map[string]string{
		"claude":   `{"method":"password","secret":"s"}`,
		"codex":    `{"method":"api_key","secret":""}`,
		"muse":     `{"method":"api_key","secret":"s","provider":"a b"}`,
		"opencode": `{"method":"api_key","secret":"s"}`,
	} {
		e.ok(400, ann, "POST", "/clis/"+name+"/login", bad)
	}
	e.ok(404, ann, "POST", "/clis/nope/login", `{"method":"token","secret":"s"}`)
	e.ok(200, ann, "POST", "/clis/opencode/login", `{"method":"import","secret":"{}"}`)
	e.ok(200, ann, "POST", "/clis/claude/login", `{"method":"token","secret":"tok-123456"}`)
	if e.run.cred.Secret != "tok-123456" {
		t.Fatal("credential not passed on")
	}
	activity := e.ok(200, ann, "GET", "/activity", "")
	if strings.Contains(activity, "tok-123456") {
		t.Fatal("secret in activity")
	}
	e.ok(200, ann, "POST", "/clis/claude/logout", `{}`)

	e.run.result = runner.JobResult{Text: "OK"}
	contains(t, e.ok(200, ann, "POST", "/clis/claude/test", `{"model":"opus"}`), `"ok":true`, `"output":"OK"`, `"duration_ms":`)
	if j := e.run.job; j.Kind != "test" || j.Mode != domain.JobModeReadOnly || !strings.HasPrefix(j.ID, "test-") || j.CLIPath != "/bin/claude" {
		t.Fatalf("job = %+v", j)
	}
	e.run.result = runner.JobResult{ExitCode: 1, Error: "not logged in"}
	contains(t, e.ok(200, ann, "POST", "/clis/claude/test", `{}`), `"ok":false`, `"output":"not logged in"`)
	e.ok(400, ann, "POST", "/clis/claude/test", `{"model":"a b"}`)
	e.ok(404, ann, "POST", "/clis/nope/test", `{}`)

	e.run.err = fmt.Errorf("socket /run/x: tok-123456")
	for _, path := range []string{"login", "logout", "test"} {
		body := `{}`
		if path == "login" {
			body = `{"method":"token","secret":"tok-123456"}`
		}
		rec := e.do(ann, "POST", "/clis/claude/"+path, body)
		if rec.Code != 503 || strings.Contains(rec.Body.String(), "tok-") || strings.Contains(rec.Body.String(), "socket") {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	e.ok(503, ann, "POST", "/clis/scan", `{}`)
	// The path change still succeeds when the rescan fails.
	e.ok(200, ann, "PATCH", "/clis/claude", `{"manual_path":""}`)
	e.run.err = domain.ErrInvalidInput
	e.ok(400, ann, "POST", "/clis/claude/login", `{"method":"token","secret":"abcd"}`)
}

func cookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestGitHubAppSetup(t *testing.T) {
	e := newEnv(t)
	contains(t, e.ok(200, ann, "GET", "/github/app", ""), `"configured":false`)
	e.ok(400, ann, "POST", "/github/app/manifest", `{"organization":"a/b"}`)
	rec := e.do(ann, "POST", "/github/app/manifest", `{"organization":"redantworks"}`)
	state := cookie(rec, "gh_app_state")
	if rec.Code != 200 || state == nil || !state.HttpOnly {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	contains(t, rec.Body.String(), `https://github.com/organizations/redantworks/settings/apps/new?state=`+state.Value,
		`http://front.test/api/v1/github/app/callback`)
	if strings.Contains(rec.Body.String(), "workflows") {
		t.Fatal("the App must not ask for the workflows permission")
	}

	e.ok(403, ann, "GET", "/github/app/callback?code=c&state=forged", "")
	if rec := e.do(ann, "GET", "/github/app/callback?state="+state.Value, "", state); rec.Code != 400 {
		t.Fatalf("no code = %d", rec.Code)
	}
	path := "/github/app/callback?code=c&state=" + state.Value
	rec = e.do(ann, "GET", path, "", state)
	if rec.Code != 302 || rec.Header().Get("Location") != "http://front.test/settings" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got := e.ok(200, ann, "GET", "/github/app", "")
	contains(t, got, `"configured":true`, `"slug":"antline-x"`)
	s, err := e.store.Secret(bg, github.AppSecretName)
	must(t, err)
	if strings.Contains(string(s.Ciphertext), "pem") {
		t.Fatal("app key stored in clear")
	}
	if rec := e.do(ann, "GET", path, "", state); rec.Code != 409 {
		t.Fatalf("configured twice = %d", rec.Code)
	}
	e.ok(409, ann, "POST", "/github/app/manifest", `{}`)
}

func TestGitHubConnect(t *testing.T) {
	e := newEnv(t)
	contains(t, e.ok(200, ann, "GET", "/github/connection", ""), `"connected":false`, `"login":null`)
	rec := e.do(ann, "GET", "/github/connect", "")
	state := cookie(rec, "gh_state")
	if rec.Code != 302 || state == nil || !strings.HasSuffix(rec.Header().Get("Location"), state.Value) {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	cb := "/github/callback?state=" + state.Value
	e.ok(403, ann, "GET", "/github/callback?state=x&code=c", "")
	if rec := e.do(ann, "GET", cb, "", state); rec.Code != 400 {
		t.Fatalf("without code = %d", rec.Code)
	}
	rec = e.do(ann, "GET", cb+"&code=c", "", state)
	if rec.Code != 302 || rec.Header().Get("Location") != "http://front.test/onboarding" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	got := e.ok(200, ann, "GET", "/github/connection", "")
	contains(t, got, `"connected":true`, `"login":"annhub"`)
	stored, err := e.store.Connection(bg, ann)
	must(t, err)
	if strings.Contains(got, "tok") || bytes.Contains(stored.TokenCiphertext, []byte("tok")) {
		t.Fatalf("token exposed: %s", got)
	}

	// One GitHub account per user and per GitHub account.
	if rec := e.do(bob, "GET", cb+"&code=c", "", state); rec.Code != 409 {
		t.Fatalf("bound to two users = %d", rec.Code)
	}
	e.gh.ghUser = 8
	if rec := e.do(ann, "GET", cb+"&code=c", "", state); rec.Code != 409 {
		t.Fatalf("second account = %d", rec.Code)
	}

	rec = e.do(ann, "GET", "/github/install", "")
	if rec.Code != 302 || !strings.HasSuffix(rec.Header().Get("Location"), "/installations/new") {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	e.ok(204, ann, "DELETE", "/github/connection", "")
	contains(t, e.ok(200, ann, "GET", "/github/connection", ""), `"connected":false`)
}

// The setup redirect needs no session and trusts nothing GitHub sends.
func TestGitHubSetupRedirect(t *testing.T) {
	e := newEnv(t)
	for query, want := range map[string]string{
		"?installation_id=666&setup_action=install": "http://front.test/onboarding",
		"?setup_action=request":                     "http://front.test/onboarding?install=requested",
	} {
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/github/setup"+query, nil))
		if rec.Code != 302 || rec.Header().Get("Location") != want {
			t.Fatalf("%s: %d %v", query, rec.Code, rec.Header())
		}
	}
}

// Given a user with three installations and a stranger who installed the same
// public App, then only the user's three are offered and the stranger's
// repositories cannot be listed or added.
func TestOnlyTheUsersInstallations(t *testing.T) {
	e := newEnv(t)
	e.connect(ann, 7)
	got := e.ok(200, ann, "GET", "/github/installations", "")
	contains(t, got, `"login":"org"`, `"login":"annhub"`, `"login":"other"`, `"organization":true`)
	if strings.Contains(got, "evil") || strings.Contains(got, "666") {
		t.Fatalf("stranger listed: %s", got)
	}
	e.ok(404, ann, "GET", "/github/installations/666/repos", "")
	e.ok(404, ann, "POST", "/projects", `{"installation_id":666,"repo_id":900}`)
	e.ok(404, ann, "GET", "/github/installations/x/repos", "")
	if len(e.gh.listed) != 0 {
		t.Fatalf("asked GitHub about %v", e.gh.listed)
	}
	// A repository of one installation cannot be added through another.
	e.ok(404, ann, "POST", "/projects", `{"installation_id":6,"repo_id":100}`)
	e.ok(400, ann, "POST", "/projects", `{"repo_id":100}`)
	contains(t, e.ok(201, ann, "POST", "/projects", `{"installation_id":5,"repo_id":100}`), `"installation_id":5`)
	contains(t, e.ok(201, ann, "POST", "/projects", `{"installation_id":6,"repo_id":300}`), `"installation_id":6`)
	contains(t, e.ok(201, ann, "POST", "/projects", `{"installation_id":7,"repo_id":400}`), `"installation_id":7`)

	// A suspended account does not stop the others.
	e.gh.installs[0].Suspended = true
	e.ok(409, ann, "GET", "/github/installations/5/repos", "")
	e.ok(200, ann, "GET", "/github/installations/6/repos", "")
	contains(t, e.ok(200, ann, "GET", "/github/connection", ""), `"connected":true`)
}

// Given the App was reinstalled, when the user lists the account's
// repositories, then their project moves to the new installation.
func TestReinstallReconnectsProject(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	must(t, e.store.SetProjectAccess(bg, s.project.ID, domain.AccessLost))
	contains(t, e.ok(200, ann, "GET", "/projects", ""), `"access_error":"the GitHub App was removed`)
	e.gh.installs[0].ID = 8
	e.gh.repos[8] = e.gh.repos[5]
	e.ok(200, ann, "GET", "/github/installations/6/repos", "") // another account: untouched
	p, err := e.store.Project(bg, s.project.ID)
	must(t, err)
	if p.InstallationID != 5 || p.AccessError == "" {
		t.Fatalf("project %+v", p)
	}
	e.ok(200, ann, "GET", "/github/installations/8/repos", "")
	p, err = e.store.Project(bg, s.project.ID)
	must(t, err)
	if p.InstallationID != 8 || p.AccessError != "" {
		t.Fatalf("project %+v", p)
	}
}

func TestExpiredUserTokenIsRefreshedOnce(t *testing.T) {
	e := newEnv(t)
	e.connectToken(ann, 7, `{"access":"old","refresh":"r1","expires":"2020-01-01T00:00:00Z"}`)
	e.ok(200, ann, "GET", "/github/installations", "")
	e.ok(200, ann, "GET", "/github/installations", "")
	if len(e.gh.refreshed) != 1 || e.gh.refreshed[0] != "r1" {
		t.Fatalf("refreshed %v", e.gh.refreshed)
	}
	e.connectToken(bob, 8, `{"access":"old","refresh":"dead","expires":"2020-01-01T00:00:00Z"}`)
	e.gh.refreshErr = github.ErrRevoked
	e.ok(409, bob, "GET", "/github/installations", "")
	contains(t, e.ok(200, bob, "GET", "/github/connection", ""), `"revoked":true`)
}

// agy has no read-only mode: it may implement, never plan or review.
func TestAgyCannotPlanOrReview(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	agents := fmt.Sprintf("/projects/%d/agents", s.project.ID)
	for _, role := range []string{"orchestrator", "reviewer"} {
		contains(t, e.do(ann, "POST", agents, `{"name":"g","cli":"agy","roles":["bug_fixer","`+role+`"]}`).Body.String(), "read-only")
		e.ok(400, ann, "POST", agents, `{"name":"g","cli":"agy","roles":["`+role+`"]}`)
	}
	e.ok(201, ann, "POST", agents, `{"name":"g","cli":"agy","roles":["bug_fixer","feature_builder"]}`)
	contains(t, e.do(ann, "POST", "/clis/agy/test", `{}`).Body.String(), "read-only")
}

func (e *env) stream(user uint, path, last string) *http.Response {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Like cmd/antline: a per-request write deadline, here very short.
		must(e.t, http.NewResponseController(w).SetWriteDeadline(time.Now().Add(150*time.Millisecond)))
		e.h.ServeHTTP(w, r)
	}))
	srv.Config.ReadTimeout = 150 * time.Millisecond
	srv.Start()
	e.t.Cleanup(srv.Close)
	req := e.request(user, "GET", path, "")
	out, err := http.NewRequest("GET", srv.URL+req.URL.Path, nil)
	must(e.t, err)
	out.Header = req.Header.Clone()
	if last != "" {
		out.Header.Set("Last-Event-ID", last)
	}
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(out)
	must(e.t, err)
	e.t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// readUntil reads the stream until it has seen want.
func readUntil(t *testing.T, r io.Reader, want string) string {
	t.Helper()
	var got strings.Builder
	buf := make([]byte, 4096)
	for !strings.Contains(got.String(), want) {
		n, err := r.Read(buf)
		got.Write(buf[:n])
		if err != nil {
			t.Fatalf("waiting for %q: %v in %q", want, err, got.String())
		}
	}
	return got.String()
}

func TestRunEventStreamResumesAndOutlivesDeadline(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	s.run.State = domain.RunStateRunning
	must(t, e.store.SaveRun(bg, &s.run))
	for _, text := range []string{"one", "two"} {
		data, _ := json.Marshal(domain.MessageData{Text: text})
		must(t, e.store.AppendEvent(bg, s.run.ID, domain.Event{Type: domain.EventTypeMessage, At: time.Now(), Data: data}))
	}
	res := e.stream(ann, fmt.Sprintf("/runs/%d/events", s.run.ID), "1")
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(res.Status)
	}
	got := readUntil(t, res.Body, "two")
	contains(t, got, "event: log\nid: 2\ndata: {\"seq\":2,\"type\":\"message\"")
	if strings.Contains(got, "one") {
		t.Fatalf("replayed an acknowledged event: %s", got)
	}
	time.Sleep(400 * time.Millisecond) // past both server deadlines
	readUntil(t, res.Body, "event: ping")
	must(t, e.store.AppendEvent(bg, s.run.ID, domain.Event{Type: domain.EventTypeResult, At: time.Now()}))
	s.run.State = domain.RunStateSucceeded
	must(t, e.store.SaveRun(bg, &s.run))
	rest, err := io.ReadAll(res.Body)
	must(t, err)
	contains(t, string(rest), "id: 3\n", `"data":{}`, "event: end\ndata: {\"state\":\"succeeded\"}")
}

func TestBoardEventStream(t *testing.T) {
	e := newEnv(t)
	s := e.seed()
	res := e.stream(ann, "/events", "")
	other := e.stream(bob, "/events", "0")
	time.Sleep(300 * time.Millisecond)
	s.todo.Status = domain.StatusInProgress
	must(t, e.store.SaveItem(bg, &s.todo))
	got := readUntil(t, res.Body, `"status":"in_progress"`)
	contains(t, got, "event: item\nid: ")
	if got := readUntil(t, other.Body, "event: ping"); strings.Contains(got, "event: item") {
		t.Fatalf("bob sees ann's cards: %s", got)
	}
	// Resuming from 0 replays every card.
	contains(t, readUntil(t, e.stream(ann, "/events", "0").Body, `"number":4`), `"number":3`)

	close(e.done) // shutdown ends the streams
	_, err := io.ReadAll(res.Body)
	must(t, err)
}

func (f *fakeRunner) StartLogin(_ context.Context, _ domain.CLIName, provider string) (runner.LoginSession, error) {
	f.provider = provider
	return f.login, f.err
}

func (f *fakeRunner) LoginStatus(context.Context, domain.CLIName, string) (runner.LoginSession, error) {
	return f.login, f.err
}

func (f *fakeRunner) LoginInput(_ context.Context, _ domain.CLIName, _, input string) error {
	f.input = input
	return f.err
}

func (f *fakeRunner) CancelLogin(context.Context, domain.CLIName, string) error { return f.err }

func TestCLIOAuth(t *testing.T) {
	e := newEnv(t)
	const id = "ABCDEFGHIJKLMNOPQRSTUVWXY2"
	session := "/clis/claude/oauth/" + id
	e.run.login = runner.LoginSession{ID: id, State: runner.LoginWaiting, URL: "https://claude.ai/x", NeedsInput: true}

	// The same rules as the other logins: signed in, and CSRF on writes.
	writes := []struct{ method, path, body string }{
		{"POST", "/clis/claude/oauth", `{}`},
		{"POST", session + "/input", `{"input":"c0de#st"}`},
		{"DELETE", session, ""},
	}
	for _, w := range writes {
		e.ok(401, 0, w.method, w.path, w.body)
		rec := httptest.NewRecorder()
		req := e.request(ann, w.method, w.path, w.body)
		req.Header.Del(csrf.HeaderName)
		e.h.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Errorf("%s %s without CSRF = %d", w.method, w.path, rec.Code)
		}
	}
	e.ok(401, 0, "GET", session, "")
	if e.run.input != "" {
		t.Fatal("refused request reached the runner")
	}

	contains(t, e.ok(200, ann, "POST", "/clis/claude/oauth", `{}`), `"state":"waiting"`, `"url":"https://claude.ai/x"`, `"needs_input":true`)
	e.ok(200, ann, "POST", "/clis/opencode/oauth", `{"provider":"openai"}`)
	if e.run.provider != "openai" {
		t.Fatalf("provider = %q", e.run.provider)
	}
	rec := e.do(ann, "GET", session, "")
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status: %d %v", rec.Code, rec.Header())
	}
	e.ok(204, ann, "POST", session+"/input", `{"input":"c0de#st"}`)
	e.ok(204, ann, "DELETE", session, "")
	activity := e.ok(200, ann, "GET", "/activity", "")
	contains(t, activity, `"detail":"oauth started openai"`)
	if e.run.input != "c0de#st" || strings.Contains(activity, "c0de") {
		t.Fatalf("input = %q, activity %s", e.run.input, activity)
	}

	e.ok(404, ann, "POST", "/clis/nope/oauth", `{}`)
	e.ok(400, ann, "POST", "/clis/claude/oauth", `{"provider":"a b"}`)
	e.ok(400, ann, "POST", session+"/input", `{"input":""}`)
	e.ok(404, ann, "GET", "/clis/claude/oauth/short", "")

	for err, status := range map[error]int{domain.ErrConflict: 409, domain.ErrNotFound: 404, domain.ErrInvalidInput: 400, domain.ErrUnavailable: 503} {
		e.run.err = fmt.Errorf("socket /run/x c0de#st: %w", err)
		for _, w := range writes {
			rec := e.do(ann, w.method, w.path, w.body)
			if rec.Code != status || strings.Contains(rec.Body.String(), "socket") || strings.Contains(rec.Body.String(), "c0de") {
				t.Errorf("%v %s %s: %d %s", err, w.method, w.path, rec.Code, rec.Body)
			}
		}
	}
}

// fakeInstaller finishes an install when finish is called.
type fakeInstaller struct {
	mu    sync.Mutex
	err   error
	state runner.InstallState
	fault string
	calls []domain.CLIName
}

func (f *fakeInstaller) info(name domain.CLIName) runner.Install {
	return runner.Install{Name: name, Version: "1.2.3", Download: "https://vendor.example/" + string(name),
		Supported: true, State: f.state, Error: f.fault, Log: []string{}}
}

func (f *fakeInstaller) Installs(context.Context) (runner.Installs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return runner.Installs{Isolated: true, CLIs: []runner.Install{f.info(domain.CLIClaude)}}, f.err
}

func (f *fakeInstaller) Install(_ context.Context, name domain.CLIName) (runner.Install, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return runner.Install{}, f.err
	}
	f.calls, f.state = append(f.calls, name), runner.InstallRunning
	return f.info(name), nil
}

func (f *fakeInstaller) set(state runner.InstallState, fault string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.state, f.fault, f.err = state, fault, err
}

func TestCLIInstall(t *testing.T) {
	e := newEnv(t)
	contains(t, e.ok(200, ann, "GET", "/clis/installs", ""), `"available":true`, `"isolated":true`, `"version":"1.2.3"`)
	e.ok(401, 0, "GET", "/clis/installs", "")

	const path = "/clis/claude/install"
	req := e.request(ann, "POST", path, `{}`)
	req.Header.Del("X-CSRF-Token")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("without CSRF = %d", rec.Code)
	}
	e.ok(401, 0, "POST", path, `{}`)
	// Nothing but the name in the path reaches the installer.
	for _, body := range []string{`{"url":"https://evil.example/x"}`, `{"version":"9"}`, `{"args":["-x"]}`} {
		e.ok(400, ann, "POST", path, body)
	}
	e.ok(404, ann, "POST", "/clis/nope/install", `{}`)
	if len(e.inst.calls) != 0 {
		t.Fatalf("refused request reached the installer: %v", e.inst.calls)
	}

	await := func(want ...string) {
		t.Helper()
		var activity string
		for range 200 {
			activity = e.ok(200, ann, "GET", "/activity", "")
			if !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(activity, w) }) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("activity lacks %v: %s", want, activity)
	}
	contains(t, e.ok(200, ann, "POST", path, `{}`), `"state":"running"`)
	await(`"action":"cli.install"`, `"detail":"1.2.3 from https://vendor.example/claude"`)
	e.inst.set(runner.InstallDone, "", nil)
	await(`"action":"cli.install_done"`)
	e.ok(200, ann, "POST", path, `{}`)
	e.inst.set(runner.InstallFailed, "checksum mismatch", nil)
	await(`"action":"cli.install_failed"`, `"detail":"checksum mismatch"`)

	for err, status := range map[error]int{domain.ErrConflict: 409, domain.ErrNotFound: 404, domain.ErrInvalidInput: 400, domain.ErrUnavailable: 503} {
		e.inst.set(runner.InstallIdle, "", fmt.Errorf("socket /run/x: %w", err))
		rec := e.do(ann, "POST", path, `{}`)
		if rec.Code != status || strings.Contains(rec.Body.String(), "socket") {
			t.Errorf("%v: %d %s", err, rec.Code, rec.Body)
		}
	}
	e.inst.set(runner.InstallIdle, "", fmt.Errorf("installer: %w", domain.ErrUnavailable))
	contains(t, e.ok(200, ann, "GET", "/clis/installs", ""), `"available":false`, `"clis":[]`)
}
