package orchestrator

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

// faults makes a named call fail.
type faults map[string]error

type fakeStore struct {
	repository.Store // unused methods panic
	faults
	now      func() time.Time
	nextID   uint
	conn     *domain.GitHubConnection
	project  domain.Project
	columns  []domain.BoardColumn
	agents   []domain.Agent
	clis     []domain.CLI
	items    map[uint]domain.Item
	tasks    map[uint]domain.Task
	runs     map[uint]domain.Run
	events   []domain.Event
	audits   []domain.AuditLog
	settings domain.UserSettings
	saves    int // item writes
}

func (f *fakeStore) id() uint { f.nextID++; return f.nextID }

func (f *fakeStore) Tx(_ context.Context, fn func(repository.Store) error) error {
	if err := f.faults["Tx"]; err != nil {
		return err
	}
	return fn(f)
}

func (f *fakeStore) LockProject(context.Context, uint) (func(), error) {
	return func() {}, f.faults["LockProject"]
}

func (f *fakeStore) Connection(context.Context, uint) (*domain.GitHubConnection, error) {
	if f.conn == nil {
		return nil, domain.ErrNotFound
	}
	c := *f.conn
	return &c, f.faults["Connection"]
}

func (f *fakeStore) SaveConnection(_ context.Context, c *domain.GitHubConnection) error {
	v := *c
	f.conn = &v
	return nil
}

func (f *fakeStore) SetProjectAccess(_ context.Context, _ uint, msg string) error {
	f.project.AccessError = msg
	return nil
}

func (f *fakeStore) Projects(context.Context, uint) ([]domain.Project, error) {
	return []domain.Project{f.project}, f.faults["Projects"]
}

func (f *fakeStore) Project(context.Context, uint) (*domain.Project, error) {
	p := f.project
	return &p, f.faults["Project"]
}

func (f *fakeStore) Columns(context.Context, uint) ([]domain.BoardColumn, error) {
	return f.columns, f.faults["Columns"]
}

func (f *fakeStore) Agents(context.Context, uint) ([]domain.Agent, error) {
	return slices.Clone(f.agents), f.faults["Agents"]
}

func (f *fakeStore) CLIs(context.Context) ([]domain.CLI, error) { return f.clis, f.faults["CLIs"] }

func (f *fakeStore) RunningByAgent(context.Context, uint) (map[uint]int, error) {
	out := map[uint]int{}
	for _, t := range f.tasks {
		if t.State == domain.TaskStateRunning {
			out[t.AgentID]++
		}
	}
	return out, f.faults["RunningByAgent"]
}

func (f *fakeStore) LoadByAgent(context.Context, uint) (map[uint]int, error) {
	out := map[uint]int{}
	for _, t := range f.tasks {
		if t.State == domain.TaskStateRunning || t.State == domain.TaskStateQueued {
			out[t.AgentID]++
		}
	}
	return out, f.faults["RunningByAgent"]
}

func (f *fakeStore) Item(_ context.Context, id uint) (*domain.Item, error) {
	i, ok := f.items[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return &i, f.faults["Item"]
}

func (f *fakeStore) ItemForUpdate(ctx context.Context, id uint) (*domain.Item, error) {
	return f.Item(ctx, id)
}

func (f *fakeStore) find(match func(domain.Item) bool) (*domain.Item, error) {
	var best *domain.Item
	for _, i := range f.items {
		if match(i) && (best == nil || i.Kind < best.Kind) {
			best = &i
		}
	}
	if best == nil {
		return nil, domain.ErrNotFound
	}
	return best, nil
}

func (f *fakeStore) ItemByNumber(_ context.Context, _ uint, k domain.ItemKind, n int) (*domain.Item, error) {
	if err := f.faults["ItemByNumber"]; err != nil {
		return nil, err
	}
	return f.find(func(i domain.Item) bool { return i.Kind == k && i.Number == n })
}

func (f *fakeStore) ItemByPR(_ context.Context, _ uint, pr int) (*domain.Item, error) {
	if err := f.faults["ItemByPR"]; err != nil {
		return nil, err
	}
	return f.find(func(i domain.Item) bool { return i.PRNumber == pr })
}

func (f *fakeStore) Items(context.Context, uint, uint, time.Time) ([]domain.Item, error) {
	out := []domain.Item{}
	for _, i := range f.items {
		out = append(out, i)
	}
	return out, f.faults["Items"]
}

func (f *fakeStore) SaveItem(_ context.Context, i *domain.Item) error {
	if i.ID == 0 {
		i.ID = f.id()
	}
	i.UpdatedAt = f.now()
	f.saves++
	f.items[i.ID] = *i
	return f.faults["SaveItem"]
}

func (f *fakeStore) Enqueue(_ context.Context, t *domain.Task) error {
	for _, x := range f.tasks {
		if t.Kind == domain.TaskKindReview && x.Kind == t.Kind && x.ItemID == t.ItemID && x.HeadSHA == t.HeadSHA {
			return domain.ErrConflict
		}
	}
	t.ID, t.State = f.id(), domain.TaskStateQueued
	f.tasks[t.ID] = *t
	return f.faults["Enqueue"]
}

func (f *fakeStore) SaveTask(_ context.Context, t *domain.Task) error {
	v := *t
	v.CancelRequested = f.tasks[t.ID].CancelRequested
	f.tasks[t.ID] = v
	return f.faults["SaveTask"]
}

func (f *fakeStore) Tasks(_ context.Context, itemID uint) ([]domain.Task, error) {
	out := []domain.Task{}
	for _, t := range f.tasks {
		if t.ItemID == itemID {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b domain.Task) int { return (a.Seq-b.Seq)*1000 + int(a.ID) - int(b.ID) })
	return out, f.faults["Tasks"]
}

func (f *fakeStore) CancelTasks(_ context.Context, itemID uint) error {
	for id, t := range f.tasks {
		switch {
		case t.ItemID != itemID:
			continue
		case t.State == domain.TaskStateQueued:
			t.State = domain.TaskStateCanceled
		case t.State == domain.TaskStateRunning:
			t.CancelRequested = true
		}
		f.tasks[id] = t
	}
	return f.faults["CancelTasks"]
}

func (f *fakeStore) ExpireLeases(_ context.Context, now time.Time) ([]domain.Task, error) {
	out := []domain.Task{}
	for id, t := range f.tasks {
		if t.State == domain.TaskStateRunning && t.LeaseUntil != nil && t.LeaseUntil.Before(now) {
			t.State = domain.TaskStateFailed
			f.tasks[id] = t
			out = append(out, t)
		}
	}
	return out, f.faults["ExpireLeases"]
}

func (f *fakeStore) SaveRun(_ context.Context, r *domain.Run) error {
	if r.ID == 0 {
		r.ID = f.id()
	}
	f.runs[r.ID] = *r
	return f.faults["SaveRun"]
}

func (f *fakeStore) Runs(_ context.Context, taskID uint) ([]domain.Run, error) {
	out := []domain.Run{}
	for _, r := range f.runs {
		if r.TaskID == taskID {
			out = append(out, r)
		}
	}
	slices.SortFunc(out, func(a, b domain.Run) int { return int(a.ID) - int(b.ID) })
	return out, f.faults["Runs"]
}

func (f *fakeStore) AppendEvent(_ context.Context, _ uint, e domain.Event) error {
	f.events = append(f.events, e)
	return f.faults["AppendEvent"]
}

func (f *fakeStore) Settings(context.Context, uint) (*domain.UserSettings, error) {
	v := f.settings
	return &v, f.faults["Settings"]
}

func (f *fakeStore) Audit(_ context.Context, a *domain.AuditLog) error {
	f.audits = append(f.audits, *a)
	return f.faults["Audit"]
}

type fakeGitHub struct {
	github.Client
	faults
	pulls   map[int]github.Pull
	checks  github.CheckSummary
	files   []string
	diff    []byte
	calls   []string
	created []github.NewPull
	// onCreate and onFiles run during the call, to change things meanwhile.
	onCreate, onFiles func()
}

func (g *fakeGitHub) call(name string, args ...any) error {
	g.calls = append(g.calls, strings.TrimSpace(name+" "+fmt.Sprint(args...)))
	return g.faults[name]
}

func (g *fakeGitHub) did(prefix string) int {
	n := 0
	for _, c := range g.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (g *fakeGitHub) Token(context.Context, int64) (string, error) { return "tok", g.call("Token") }
func (g *fakeGitHub) Pull(_ context.Context, _ github.Ref, n int) (github.Pull, error) {
	return g.pulls[n], g.call("Pull", n)
}
func (g *fakeGitHub) PullFiles(context.Context, github.Ref, int) ([]string, error) {
	if g.onFiles != nil {
		g.onFiles()
	}
	return g.files, g.call("PullFiles")
}
func (g *fakeGitHub) PullDiff(context.Context, github.Ref, int) ([]byte, error) {
	return g.diff, g.call("PullDiff")
}
func (g *fakeGitHub) Compare(_ context.Context, _ github.Ref, base, head string) ([]byte, error) {
	return g.diff, g.call("Compare", base, " ", head)
}
func (g *fakeGitHub) FindPull(context.Context, github.Ref, string) (github.Pull, error) {
	if err := g.call("FindPull"); err != nil {
		return github.Pull{}, err
	}
	return github.Pull{}, domain.ErrNotFound
}
func (g *fakeGitHub) CreatePull(_ context.Context, _ github.Ref, p github.NewPull) (github.Pull, error) {
	if err := g.call("CreatePull"); err != nil {
		return github.Pull{}, err
	}
	g.created = append(g.created, p)
	if g.onCreate != nil {
		g.onCreate()
	}
	pull := github.Pull{Issue: github.Issue{Number: 100, State: "open"}, NodeID: "n", HeadSHA: "c1", BaseRef: p.Base, Draft: true, Mergeable: new(true)}
	g.pulls[100] = pull
	return pull, nil
}
func (g *fakeGitHub) MarkReady(context.Context, github.Ref, string) error { return g.call("MarkReady") }
func (g *fakeGitHub) Comment(_ context.Context, _ github.Ref, n int, body string) error {
	return g.call("Comment", n, " ", body)
}
func (g *fakeGitHub) Review(_ context.Context, _ github.Ref, n int, sha, event, _ string) error {
	return g.call("Review", n, " ", sha, " ", event)
}
func (g *fakeGitHub) Checks(context.Context, github.Ref, string) (github.CheckSummary, error) {
	return g.checks, g.call("Checks")
}
func (g *fakeGitHub) Merge(_ context.Context, _ github.Ref, n int, sha string) error {
	return g.call("Merge", n, " ", sha)
}
func (g *fakeGitHub) CloseIssue(_ context.Context, _ github.Ref, n int) error {
	return g.call("CloseIssue", n)
}

type fakeMirrors struct {
	workspace.Mirrors
	faults
	commits []workspace.CommitRequest
	diff    []byte
	bundled []string
	// sha and bundle, when set, stand for a real repository.
	sha    string
	bundle []byte
	// conflicted is what Merge reports; merges lists the "head base" asked for.
	conflicted []string
	merges     []string
}

func (m *fakeMirrors) Merge(_ context.Context, _ uint, head, base string) (string, []string, error) {
	m.merges = append(m.merges, head+" "+base)
	return "sha-merge", m.conflicted, m.faults["Merge"]
}

func (m *fakeMirrors) Fetch(context.Context, workspace.Repo, ...string) error {
	return m.faults["Fetch"]
}
func (m *fakeMirrors) Resolve(_ context.Context, _ uint, ref string) (string, error) {
	if m.sha != "" {
		return m.sha, m.faults["Resolve"]
	}
	return "sha-" + ref, m.faults["Resolve"]
}
func (m *fakeMirrors) Bundle(_ context.Context, _ uint, sha string, w io.Writer) error {
	m.bundled = append(m.bundled, sha)
	data := m.bundle
	if data == nil {
		data = []byte(sha)
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	return m.faults["Bundle"]
}
func (m *fakeMirrors) Diff(context.Context, uint, string, string) ([]byte, error) {
	return m.diff, m.faults["Diff"]
}
func (m *fakeMirrors) CommitPush(_ context.Context, _ workspace.Repo, c workspace.CommitRequest) (string, error) {
	if err := m.faults["CommitPush"]; err != nil {
		return "", err
	}
	m.commits = append(m.commits, c)
	return fmt.Sprintf("c%d", len(m.commits)), nil
}

type fakeRunner struct {
	runner.Client
	requests []runner.JobRequest
	patches  [][]byte
	run      func(runner.JobRequest) (runner.JobResult, error)
	usage    string // data of a usage event, sent before run
}

func (r *fakeRunner) Run(_ context.Context, req runner.JobRequest, f runner.JobFiles,
	on func(domain.Event),
) (runner.JobResult, error) {
	r.requests = append(r.requests, req)
	r.patches = append(r.patches, f.Patch)
	on(domain.Event{Type: domain.EventTypeMessage, Data: []byte(`{"text":"key ` + secret + `"}`)})
	if r.usage != "" {
		on(domain.Event{Type: domain.EventTypeUsage, Data: []byte(r.usage)})
	}
	return r.run(req)
}

const (
	secret  = "hunter2secret"
	bugPlan = `{"classification":"bug","summary":"s","reply_draft":"","tasks":[{"title":"fix","instructions":"do"}]}`
	pass    = `{"verdict":"pass","summary":"ok","findings":[]}`
	changes = `{"verdict":"changes_requested","summary":"no","findings":[{"file":"a","line":1,"severity":"major","note":"x"}]}`
)

type world struct {
	t       *testing.T
	store   *fakeStore
	gh      *fakeGitHub
	mirrors *fakeMirrors
	agents  *fakeRunner
	verify  *fakeRunner
	svc     *service
	clock   time.Time
	// outputs of the agent CLI
	plan, verdict string
	checksExit    int
}

func agent(id uint, roles ...domain.AgentRole) domain.Agent {
	return domain.Agent{ID: id, Name: fmt.Sprintf("a%d", id), CLI: domain.CLIClaude, Roles: roles, Enabled: true, Concurrency: 1}
}

// newWorld has a Duo team: agent 1 orchestrates and reviews, agent 2 implements.
func newWorld(t *testing.T) *world {
	w := &world{t: t, clock: time.Unix(1_000_000, 0), plan: bugPlan, verdict: pass}
	now := func() time.Time { return w.clock }
	w.store = &fakeStore{
		faults: faults{}, now: now, nextID: 10,
		conn: &domain.GitHubConnection{ID: 1, UserID: 7},
		project: domain.Project{ID: 1, UserID: 7, InstallationID: 5, FullName: "o/r", DefaultBranch: "main",
			AutoProcessFrom: domain.AutoProcessCollaborators, VerifyCommands: []string{"go test ./..."}},
		agents: []domain.Agent{
			agent(1, domain.RoleOrchestrator, domain.RoleReviewer),
			agent(2, domain.RoleBugFixer, domain.RoleFeatureBuilder),
		},
		clis:  []domain.CLI{{Name: domain.CLIClaude, Status: domain.CLIStateReady, Isolated: true, Path: "/bin/claude"}},
		items: map[uint]domain.Item{}, tasks: map[uint]domain.Task{}, runs: map[uint]domain.Run{},
	}
	w.gh = &fakeGitHub{faults: faults{}, pulls: map[int]github.Pull{}, diff: []byte("diff"),
		checks: github.CheckSummary{Total: 1}}
	w.mirrors = &fakeMirrors{faults: faults{}, diff: []byte("diff")}
	w.agents = &fakeRunner{}
	w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
		switch {
		case r.Mode == domain.JobModeWrite:
			return runner.JobResult{Patch: []byte("patch")}, nil
		case string(r.Schema) == planSchema:
			return runner.JobResult{Text: w.plan}, nil
		}
		return runner.JobResult{Output: []byte(w.verdict)}, nil
	}
	w.verify = &fakeRunner{run: func(runner.JobRequest) (runner.JobResult, error) {
		return runner.JobResult{Checks: []domain.CheckResult{{Command: "go test", ExitCode: w.checksExit, Output: "out " + secret}}}, nil
	}}
	w.svc = New(Deps{Store: w.store, GitHub: w.gh, Agents: w.agents, Verify: w.verify, Mirrors: w.mirrors,
		Redact: redact.New(secret), Now: now}).(*service)
	// The fake bundle is not a git bundle.
	w.svc.patchLeaks = func(context.Context, io.Reader, string, []byte, *redact.Redactor) (bool, error) {
		return false, nil
	}
	w.svc.validatePatch = func(p []byte, _ int) error {
		if len(p) == 0 {
			return workspace.ErrEmptyPatch
		}
		return nil
	}
	return w
}

func (w *world) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

func issue(n int, collaborator bool) github.Issue {
	return github.Issue{Number: n, Title: "T", Body: "B", State: "open", AuthorIsCollaborator: collaborator}
}

func pull(n int, sha string, collaborator bool) github.Pull {
	return github.Pull{Issue: issue(n, collaborator), HeadSHA: sha, BaseRef: "main", NodeID: "n"}
}

func (w *world) seePull(p github.Pull) {
	w.t.Helper()
	w.gh.pulls[p.Number] = p
	w.ok(w.svc.PullSeen(context.Background(), 1, p))
}

// item returns the only card of that kind.
func (w *world) item(kind domain.ItemKind) domain.Item {
	w.t.Helper()
	for _, i := range w.store.items {
		if i.Kind == kind {
			return i
		}
	}
	w.t.Fatalf("no %s card", kind)
	return domain.Item{}
}

func (w *world) put(i domain.Item) domain.Item {
	if i.ID == 0 {
		i.ID = w.store.id()
	}
	i.ProjectID = 1
	w.store.items[i.ID] = i
	return i
}

func (w *world) task(t domain.Task) domain.Task {
	if t.ID == 0 {
		t.ID = w.store.id()
	}
	w.store.tasks[t.ID] = t
	return t
}

func (w *world) queued() []domain.Task {
	var out []domain.Task
	for _, t := range w.store.tasks {
		if t.State == domain.TaskStateQueued {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b domain.Task) int { return int(a.ID) - int(b.ID) })
	return out
}

// startReviewOf is startReview as a mutate callback.
func (w *world) startReviewOf(tx repository.Store, it *domain.Item, p *domain.Project) error {
	return w.svc.startReview(context.Background(), tx, it, p)
}

// claim does what Store.Claim does to the oldest queued task.
func (w *world) claim() *domain.Task {
	w.t.Helper()
	q := w.queued()
	if len(q) != 1 {
		w.t.Fatalf("queued tasks = %+v, want 1", q)
	}
	t := q[0]
	until := w.clock.Add(domain.LeaseDuration)
	t.State, t.LeaseUntil, t.CancelRequested = domain.TaskStateRunning, &until, false
	t.Attempt++
	w.store.tasks[t.ID] = t
	return &t
}

// step executes the next task and reports its kind.
func (w *world) step() (domain.TaskKind, error) {
	w.t.Helper()
	t := w.claim()
	return t.Kind, w.svc.Execute(context.Background(), t)
}

func (w *world) steps(kinds ...domain.TaskKind) {
	w.t.Helper()
	for _, want := range kinds {
		kind, err := w.step()
		w.ok(err)
		if kind != want {
			w.t.Fatalf("ran %s, want %s", kind, want)
		}
	}
}

func (w *world) want(kind domain.ItemKind, st domain.Status, reason string) {
	w.t.Helper()
	i := w.item(kind)
	if i.Status != st || !strings.Contains(i.Reason, reason) {
		w.t.Fatalf("card = %s %q, want %s %q", i.Status, i.Reason, st, reason)
	}
}

// toReview takes a collaborator bug issue to a reviewed, passing PR.
func (w *world) toReview() domain.Item {
	w.t.Helper()
	w.ok(w.svc.IssueSeen(context.Background(), 1, issue(1, true)))
	w.steps(domain.TaskKindPlan, domain.TaskKindImplement, domain.TaskKindReview)
	return w.item(domain.ItemKindIssue)
}

func (w *world) reconcile() {
	w.t.Helper()
	w.ok(w.svc.Reconcile(context.Background()))
}
