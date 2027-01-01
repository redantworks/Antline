package usecase

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/orchestrator"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
)

var bg = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testStore(t *testing.T) repository.Store {
	t.Helper()
	return repository.NewStore(testDB(t))
}

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	admin, err := repository.NewDB(dsn, false)
	must(t, err)
	schema := fmt.Sprintf("w_%d", time.Now().UnixNano())
	must(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := repository.NewDB(dsn+sep+"search_path="+schema, false)
	must(t, err)
	t.Cleanup(func() {
		must(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		for _, d := range []interface{ Close() error }{must2(db.DB()), must2(admin.DB())} {
			_ = d.Close()
		}
	})
	return db
}

func must2[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

type workerOrch struct {
	orchestrator.Service
	execute    func(context.Context, *domain.Task) error
	reconciled chan struct{}
	once       sync.Once
}

func (o *workerOrch) Execute(ctx context.Context, t *domain.Task) error { return o.execute(ctx, t) }
func (o *workerOrch) Reconcile(context.Context) error {
	o.once.Do(func() { close(o.reconciled) })
	return errors.New("logged, not fatal")
}

type killer struct {
	runner.Client
	mu     sync.Mutex
	killed []string
	onKill func()
}

func (k *killer) Kill(_ context.Context, id string) error {
	k.mu.Lock()
	k.killed = append(k.killed, id)
	k.mu.Unlock()
	if k.onKill != nil {
		k.onKill()
	}
	return nil
}

func (k *killer) CLIs(context.Context, map[domain.CLIName]string) ([]runner.CLIInfo, error) {
	return []runner.CLIInfo{{Name: domain.CLIClaude, Status: domain.CLIStateReady}}, nil
}

// queued is one project with a ready CLI and one queued task.
func queued(t *testing.T, s repository.Store) (domain.Project, domain.Task) {
	t.Helper()
	p := domain.Project{UserID: 1, RepoID: 1, FullName: "o/r", DefaultBranch: "main"}
	must(t, s.SaveProject(bg, &p))
	must(t, s.SaveCLI(bg, &domain.CLI{Name: domain.CLIClaude, Status: domain.CLIStateReady}))
	a := domain.Agent{ProjectID: p.ID, Name: "a", CLI: domain.CLIClaude, Concurrency: 1, Enabled: true}
	must(t, s.SaveAgent(bg, &a))
	i := domain.Item{ProjectID: p.ID, Kind: domain.ItemKindIssue, Number: 1, Status: domain.StatusInProgress}
	must(t, s.SaveItem(bg, &i))
	task := domain.Task{ItemID: i.ID, Kind: domain.TaskKindPlan, AgentID: a.ID}
	must(t, s.Enqueue(bg, &task))
	return p, task
}

var fast = Intervals{
	Claim: 10 * time.Millisecond, Heartbeat: 10 * time.Millisecond, Reconcile: time.Hour,
	Poll: time.Hour, Scan: time.Hour, Prune: time.Hour, Grace: 5 * time.Second,
}

func wait(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
}

// startRun records a run and blocks until the job is killed.
func startRun(t *testing.T, s repository.Store, started chan<- uint, stop <-chan struct{}) func(context.Context, *domain.Task) error {
	return func(_ context.Context, task *domain.Task) error {
		r := domain.Run{TaskID: task.ID, State: domain.RunStateRunning}
		if err := s.SaveRun(bg, &r); err != nil {
			t.Error(err)
		}
		started <- r.ID
		<-stop
		return errors.New("job killed")
	}
}

func TestWorkerKillsJobOnCancelAndShutdown(t *testing.T) {
	for _, name := range []string{"cancel", "task gone", "shutdown"} {
		t.Run(name, func(t *testing.T) {
			s := testStore(t)
			p, task := queued(t, s)
			started, stop := make(chan uint, 1), make(chan struct{})
			var once sync.Once
			agents := &killer{onKill: func() { once.Do(func() { close(stop) }) }}
			verify := &killer{}
			orch := &workerOrch{execute: startRun(t, s, started, stop), reconciled: make(chan struct{})}
			w := &Worker{Store: s, Orchestrator: orch, Agents: agents, Verify: verify, Every: fast,
				Poll: github.Poll}
			ctx, cancel := context.WithCancel(bg)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- w.Run(ctx) }()
			run := <-started
			time.Sleep(50 * time.Millisecond) // a few heartbeats
			select {
			case <-stop:
				t.Fatal("killed without a reason")
			default:
			}
			switch name {
			case "cancel":
				must(t, s.CancelTasks(bg, task.ItemID))
			case "task gone":
				must(t, s.DeleteProject(bg, p.ID))
			case "shutdown":
				cancel()
			}
			wait(t, stop)
			cancel()
			must(t, <-done)
			want := fmt.Sprintf("run-%d", run)
			agents.mu.Lock()
			defer agents.mu.Unlock()
			verify.mu.Lock()
			defer verify.mu.Unlock()
			if agents.killed[0] != want || len(verify.killed) == 0 || verify.killed[0] != want {
				t.Fatalf("killed %v and %v, want %s", agents.killed, verify.killed, want)
			}
		})
	}
}

func TestWorkerSurvivesPanicAndReportsStuckTasks(t *testing.T) {
	s := testStore(t)
	queued(t, s)
	ran := make(chan struct{})
	orch := &workerOrch{reconciled: make(chan struct{}), execute: func(context.Context, *domain.Task) error {
		close(ran)
		panic("boom")
	}}
	every := fast
	every.Reconcile = 10 * time.Millisecond
	w := &Worker{Store: s, Orchestrator: orch, Agents: &killer{}, Verify: &killer{}, Every: every, Poll: github.Poll}
	ctx, cancel := context.WithCancel(bg)
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	wait(t, ran)
	wait(t, orch.reconciled)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		rows, err := s.CLIs(bg)
		must(t, err)
		if !rows[0].CheckedAt.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("startup scan did not run")
		}
	}
	cancel()
	must(t, <-done)

	w.Every.Grace = time.Millisecond
	stuck := make(chan struct{})
	defer close(stuck)
	w.tasks.Go(func() { <-stuck })
	if err := w.Run(ctx); err == nil {
		t.Fatal("stuck task not reported")
	}
}

func TestWorkerPoll(t *testing.T) {
	s := testStore(t)
	p, _ := queued(t, s)
	cursor := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var calls int
	var result error
	gh := &accessGitHub{write: map[int64]bool{5: true}, fail: map[int64]error{}}
	w := &Worker{Store: s, Orchestrator: &workerOrch{}, GitHub: gh}
	w.Poll = func(_ context.Context, _ github.Client, id uint, r github.Ref, _ time.Time, _ string, _ github.Sink) (time.Time, string, error) {
		calls++
		if id != p.ID || r.FullName != "o/r" || r.InstallationID != 5 {
			t.Errorf("polled %d %+v", id, r)
		}
		// Settings saved during the poll must survive it.
		fresh, err := s.Project(bg, p.ID)
		must(t, err)
		fresh.Paused = true
		must(t, s.SaveProject(bg, fresh))
		return cursor, "tag", result
	}
	w.pollAll(bg) // not connected
	must(t, s.SaveConnection(bg, &domain.GitHubConnection{UserID: 1, GitHubUserID: 7}))
	p.InstallationID = 5
	must(t, s.SaveProject(bg, &p))
	w.pollAll(bg)
	got, err := s.Project(bg, p.ID)
	must(t, err)
	if calls != 1 || !got.PollSince.Equal(cursor) || got.PollETag != "tag" || !got.Paused {
		t.Fatalf("calls %d, project %+v", calls, got)
	}

	// An error keeps the cursor.
	cursor, result = cursor.Add(time.Hour), errors.New("boom")
	w.pollAll(bg)
	got, _ = s.Project(bg, p.ID)
	if got.PollSince.Equal(cursor) {
		t.Fatal("cursor advanced on error")
	}
	// Rate limited: no calls until the reset.
	result = &github.RateLimitError{Reset: time.Now().Add(time.Hour)}
	w.pollAll(bg)
	before := calls
	w.pollAll(bg)
	if calls != before {
		t.Fatal("polled while rate limited")
	}
	// A removed installation marks the project, not the connection.
	w.limited, result = nil, github.ErrRevoked
	w.pollAll(bg)
	got, _ = s.Project(bg, p.ID)
	c, err := s.Connection(bg, 1)
	must(t, err)
	if c.Revoked || got.AccessError != domain.AccessLost {
		t.Fatalf("revoked %v, access %q", c.Revoked, got.AccessError)
	}
}

type accessGitHub struct {
	github.Client
	write map[int64]bool // the owner has write access, by installation
	fail  map[int64]error
}

func (g *accessGitHub) CanWrite(_ context.Context, r github.Ref, _ string) (bool, error) {
	return g.write[r.InstallationID], g.fail[r.InstallationID]
}

// Given projects on two installations, when one is removed or the owner loses
// write access, then only that project stops and it resumes once access is back.
func TestWorkerPollAccessPerProject(t *testing.T) {
	s := testStore(t)
	must(t, s.SaveConnection(bg, &domain.GitHubConnection{UserID: 1, GitHubUserID: 7, Login: "ann"}))
	one := domain.Project{UserID: 1, RepoID: 1, FullName: "ann/a", DefaultBranch: "main", InstallationID: 1}
	two := domain.Project{UserID: 1, RepoID: 2, FullName: "org/b", DefaultBranch: "main", InstallationID: 2}
	must(t, s.SaveProject(bg, &one))
	must(t, s.SaveProject(bg, &two))
	gh := &accessGitHub{write: map[int64]bool{1: true, 2: true}, fail: map[int64]error{1: github.ErrRevoked}}
	var polled []uint
	w := &Worker{Store: s, Orchestrator: &workerOrch{}, GitHub: gh}
	w.Poll = func(_ context.Context, _ github.Client, id uint, _ github.Ref, since time.Time, etag string, _ github.Sink) (time.Time, string, error) {
		polled = append(polled, id)
		return since, etag, nil
	}
	check := func(wantOne string, wantPolled ...uint) {
		t.Helper()
		polled = nil
		w.pollAll(bg)
		got, err := s.Project(bg, one.ID)
		must(t, err)
		other, err := s.Project(bg, two.ID)
		must(t, err)
		if got.AccessError != wantOne || other.AccessError != "" || !slices.Equal(polled, wantPolled) {
			t.Fatalf("access %q / %q, polled %v", got.AccessError, other.AccessError, polled)
		}
	}
	check(domain.AccessLost, two.ID)
	gh.fail[1], gh.write[1] = nil, false
	check(domain.AccessNoWrite, two.ID)
	gh.write[1] = true
	check("", one.ID, two.ID)
	c, err := s.Connection(bg, 1)
	must(t, err)
	if c.Revoked {
		t.Fatal("the whole connection was revoked")
	}
}

func TestPrune(t *testing.T) {
	s := testStore(t)
	_, task := queued(t, s)
	r := domain.Run{TaskID: task.ID, State: domain.RunStateRunning}
	must(t, s.SaveRun(bg, &r))
	must(t, s.AppendEvent(bg, r.ID, domain.Event{Type: domain.EventTypeRaw, At: time.Now().Add(-domain.EventRetention - time.Hour)}))
	must(t, s.AppendEvent(bg, r.ID, domain.Event{Type: domain.EventTypeRaw, At: time.Now()}))
	(&Worker{Store: s}).prune(bg)
	left, err := s.Events(bg, r.ID, 0, 0)
	must(t, err)
	if len(left) != 1 {
		t.Fatalf("%d events left", len(left))
	}
}

type lateRunner struct {
	runner.Client
	calls, fails int
}

func (l *lateRunner) CLIs(context.Context, map[domain.CLIName]string) ([]runner.CLIInfo, error) {
	if l.calls++; l.calls <= l.fails {
		return nil, errors.New("connect: no such file or directory")
	}
	return []runner.CLIInfo{{Name: domain.CLIClaude, Status: domain.CLIStateReady}}, nil
}

// The worker can start before the runner's socket exists.
func TestScanRetriesUntilRunnerListens(t *testing.T) {
	s := testStore(t)
	agents := &lateRunner{fails: 2}
	w := &Worker{Store: s, Agents: agents, Every: Intervals{Claim: time.Millisecond, Scan: time.Second}}
	w.scan(bg)
	rows, err := s.CLIs(bg)
	must(t, err)
	if agents.calls != 3 || len(rows) != 1 || rows[0].Status != domain.CLIStateReady {
		t.Fatalf("calls %d, rows %+v", agents.calls, rows)
	}

	// A runner that stays away does not hold the loop past the interval.
	agents = &lateRunner{fails: 1000}
	w.Agents, w.Every.Scan = agents, 4*time.Millisecond
	w.scan(bg)
	if agents.calls != 3 {
		t.Fatalf("calls %d", agents.calls)
	}
}

// A sign-in refused for a running job must not read as "already in progress".
func TestBusyRunnerIsExplained(t *testing.T) {
	err := oauthError(domain.CLIClaude, fmt.Errorf("runner: %w", runner.ErrBusy), "")
	var public *PublicError
	if !errors.As(err, &public) || public.Kind != domain.ErrConflict || !strings.Contains(public.Msg, "jobs are running") {
		t.Errorf("%v", err)
	}
}
