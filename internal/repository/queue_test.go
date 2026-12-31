package repository

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

// slowClaims keeps each claim uncommitted for a while, so that claimers really
// overlap; without it the race window is too small to test.
func slowClaims(t *testing.T, f *fixture) {
	t.Helper()
	must(t, f.db.Exec(`CREATE FUNCTION slow() RETURNS trigger LANGUAGE plpgsql
AS $$ BEGIN PERFORM pg_sleep(0.2); RETURN NEW; END $$`).Error)
	must(t, f.db.Exec("CREATE TRIGGER slow BEFORE UPDATE ON tasks FOR EACH ROW EXECUTE FUNCTION slow()").Error)
}

// claimAll runs n workers claiming at the same moment.
func claimAll(t *testing.T, f *fixture, n int) []uint {
	t.Helper()
	slowClaims(t, f)
	s := f.s
	var (
		mu    sync.Mutex
		ids   []uint
		wg    sync.WaitGroup
		start = make(chan struct{})
	)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			task, err := s.Claim(ctx, time.Minute)
			if errors.Is(err, domain.ErrNotFound) {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			ids = append(ids, task.ID)
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()
	return ids
}

func TestClaimTwoWorkersNeverShareATask(t *testing.T) {
	f := newFixture(t)
	f.agent.Concurrency = 2
	must(t, f.s.SaveAgent(ctx, &f.agent))
	second := f.newItem(t, 2)
	f.enqueue(t, f.item.ID)
	f.enqueue(t, second.ID)

	ids := claimAll(t, f, 2)
	if len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("claimed %v, want two different tasks", ids)
	}
}

func TestClaimHoldsAgentConcurrency(t *testing.T) {
	f := newFixture(t)
	for n := 2; n <= 6; n++ {
		f.enqueue(t, f.newItem(t, n).ID)
	}
	if ids := claimAll(t, f, 5); len(ids) != 1 {
		t.Fatalf("agent concurrency 1, claimed %v", ids)
	}
}

func TestClaimSetsLeaseAndOrder(t *testing.T) {
	f := newFixture(t)
	if _, err := f.s.Claim(ctx, time.Minute); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty queue: %v", err)
	}
	oldest := f.enqueue(t, f.item.ID)
	f.enqueue(t, f.newItem(t, 2).ID)

	got, err := f.s.Claim(ctx, time.Minute)
	must(t, err)
	if got.ID != oldest.ID || got.State != domain.TaskStateRunning || got.Attempt != 1 {
		t.Fatalf("got %+v", got)
	}
	if got.StartedAt == nil || got.LeaseUntil.Sub(*got.StartedAt) != time.Minute {
		t.Fatalf("lease %v start %v", got.LeaseUntil, got.StartedAt)
	}
	running, err := f.s.RunningByAgent(ctx, f.project.ID)
	must(t, err)
	if running[f.agent.ID] != 1 {
		t.Fatalf("running %v", running)
	}
}

func TestClaimRunsOneTaskPerItem(t *testing.T) {
	f := newFixture(t)
	f.agent.Concurrency = 5
	must(t, f.s.SaveAgent(ctx, &f.agent))
	f.enqueue(t, f.item.ID)
	f.enqueue(t, f.item.ID)
	if ids := claimAll(t, f, 2); len(ids) != 1 {
		t.Fatalf("one branch per item, claimed %v", ids)
	}
}

// Given a limit, pause, or unusable agent, the task stays queued.
func TestClaimBlocked(t *testing.T) {
	cost := 2.5
	// spend records an earlier started task, with cost, on another item.
	spend := func(t *testing.T, f *fixture) {
		f.enqueue(t, f.newItem(t, 9).ID)
		task, err := f.s.Claim(ctx, time.Minute)
		must(t, err)
		task.State = domain.TaskStateSucceeded
		must(t, f.s.SaveTask(ctx, task))
		must(t, f.s.SaveRun(ctx, &domain.Run{TaskID: task.ID, State: domain.RunStateSucceeded, CostUSD: &cost}))
	}
	settings := func(v domain.UserSettings) func(*testing.T, *fixture) {
		return func(t *testing.T, f *fixture) {
			spend(t, f)
			v.UserID = f.project.UserID
			must(t, f.s.SaveSettings(ctx, &v))
		}
	}
	project := func(change func(*domain.Project)) func(*testing.T, *fixture) {
		return func(t *testing.T, f *fixture) {
			spend(t, f)
			change(&f.project)
			must(t, f.s.SaveProject(ctx, &f.project))
		}
	}
	cases := map[string]func(*testing.T, *fixture){
		"project paused":     project(func(p *domain.Project) { p.Paused = true }),
		"project task limit": project(func(p *domain.Project) { p.DailyTaskLimit = 1 }),
		"project budget":     project(func(p *domain.Project) { p.DailyBudgetUSD = 2.5 }),
		"user paused":        settings(domain.UserSettings{Paused: true}),
		"user task limit":    settings(domain.UserSettings{DailyTaskLimit: 1}),
		"user budget":        settings(domain.UserSettings{DailyBudgetUSD: 1}),
		"agent disabled": func(t *testing.T, f *fixture) {
			f.agent.Enabled = false
			must(t, f.s.SaveAgent(ctx, &f.agent))
		},
		"cli not ready": func(t *testing.T, f *fixture) {
			must(t, f.s.SaveCLI(ctx, &domain.CLI{Name: domain.CLIClaude, Status: domain.CLIStateNotLoggedIn}))
		},
		"agent deleted": func(t *testing.T, f *fixture) { must(t, f.s.DeleteAgent(ctx, f.agent.ID)) },
	}
	for name, block := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			block(t, f)
			queued := f.enqueue(t, f.item.ID)
			if got, err := f.s.Claim(ctx, time.Minute); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("claimed %+v, err %v", got, err)
			}
			tasks, err := f.s.Tasks(ctx, f.item.ID)
			must(t, err)
			if len(tasks) != 1 || tasks[0].ID != queued.ID || tasks[0].State != domain.TaskStateQueued {
				t.Fatalf("task must stay queued: %+v", tasks)
			}
		})
	}
}

func TestClaimUnderLimits(t *testing.T) {
	f := newFixture(t)
	f.project.DailyTaskLimit, f.project.DailyBudgetUSD = 1, 1
	must(t, f.s.SaveProject(ctx, &f.project))
	must(t, f.s.SaveSettings(ctx, &domain.UserSettings{UserID: 1, DailyTaskLimit: 1, DailyBudgetUSD: 1}))
	f.enqueue(t, f.item.ID)
	_, err := f.s.Claim(ctx, time.Minute)
	must(t, err)
}

func TestRenewCancelAndSaveTask(t *testing.T) {
	f := newFixture(t)
	f.enqueue(t, f.item.ID)
	queued := f.enqueue(t, f.item.ID)
	task, err := f.s.Claim(ctx, time.Minute)
	must(t, err)

	cancel, err := f.s.RenewLease(ctx, task.ID, time.Hour)
	must(t, err)
	if cancel {
		t.Fatal("not canceled yet")
	}
	must(t, f.s.CancelTasks(ctx, f.item.ID))
	if cancel, err = f.s.RenewLease(ctx, task.ID, time.Hour); err != nil || !cancel {
		t.Fatalf("cancel = %v, %v", cancel, err)
	}
	if _, err := f.s.RenewLease(ctx, queued.ID, time.Hour); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("canceled queued task: %v", err)
	}

	// The worker's stale copy must not undo the flag or shorten the lease.
	task.Title = "done"
	must(t, f.s.SaveTask(ctx, task))
	tasks, err := f.s.Tasks(ctx, f.item.ID)
	must(t, err)
	got := tasks[0]
	if got.Title != "done" || !got.CancelRequested || !got.LeaseUntil.After(*task.LeaseUntil) {
		t.Fatalf("got %+v", got)
	}
	if tasks[1].State != domain.TaskStateCanceled {
		t.Fatalf("queued task: %s", tasks[1].State)
	}
}

// Given an expired lease after a restart, the task and run fail and stay failed.
func TestExpireLeases(t *testing.T) {
	f := newFixture(t)
	f.enqueue(t, f.item.ID)
	task, err := f.s.Claim(ctx, time.Minute)
	must(t, err)
	run := domain.Run{TaskID: task.ID, State: domain.RunStateRunning}
	must(t, f.s.SaveRun(ctx, &run))

	got, err := f.s.ExpireLeases(ctx, time.Now())
	must(t, err)
	if len(got) != 0 {
		t.Fatalf("lease still valid: %+v", got)
	}
	got, err = f.s.ExpireLeases(ctx, time.Now().Add(time.Hour))
	must(t, err)
	if len(got) != 1 || got[0].ID != task.ID || got[0].State != domain.TaskStateFailed {
		t.Fatalf("got %+v", got)
	}
	runs, err := f.s.Runs(ctx, task.ID)
	must(t, err)
	if runs[0].State != domain.RunStateFailed {
		t.Fatalf("run %s", runs[0].State)
	}
	if _, err := f.s.Claim(ctx, time.Minute); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("agent runs are never replayed: %v", err)
	}
}
