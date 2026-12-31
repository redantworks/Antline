package repository

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

// A running task that has reported no cost yet reserves the average run cost.
func TestClaimReservesBudgetForRunningWork(t *testing.T) {
	for name, scope := range map[string]string{"project": "project", "user": "your daily budget"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.agent.Concurrency = 5
			must(t, f.s.SaveAgent(ctx, &f.agent))
			cost := 1.0
			f.enqueue(t, f.newItem(t, 9).ID)
			done, err := f.s.Claim(ctx, time.Minute)
			must(t, err)
			done.State = domain.TaskStateSucceeded
			must(t, f.s.SaveTask(ctx, done))
			must(t, f.s.SaveRun(ctx, &domain.Run{TaskID: done.ID, State: domain.RunStateSucceeded, CostUSD: &cost}))
			// Spent 1 of 2: one more may run, and its expected cost fills the rest.
			if name == "project" {
				f.project.DailyBudgetUSD = 2
				must(t, f.s.SaveProject(ctx, &f.project))
			} else {
				must(t, f.s.SaveSettings(ctx, &domain.UserSettings{UserID: 1, DailyBudgetUSD: 2}))
			}
			f.enqueue(t, f.item.ID)
			waiting := f.enqueue(t, f.newItem(t, 2).ID)
			_, err = f.s.Claim(ctx, time.Minute)
			must(t, err)
			if got, err := f.s.Claim(ctx, time.Minute); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("claimed %+v over the budget, err %v", got, err)
			}
			reason, err := f.s.Blocked(ctx, waiting.ID)
			must(t, err)
			if !strings.Contains(reason, scope) || !strings.Contains(reason, "budget") {
				t.Fatalf("reason = %q", reason)
			}
		})
	}
}

func TestBlockedSaysWhy(t *testing.T) {
	f := newFixture(t)
	task := f.enqueue(t, f.item.ID)
	why := func(want string) {
		t.Helper()
		got, err := f.s.Blocked(ctx, task.ID)
		must(t, err)
		if got != want && (want == "" || !strings.Contains(got, want)) {
			t.Fatalf("reason = %q, want %q", got, want)
		}
	}
	why("")
	must(t, f.s.SaveCLI(ctx, &domain.CLI{Name: domain.CLIClaude, Status: domain.CLIStateNotLoggedIn}))
	why("claude CLI is not ready")
	f.agent.Enabled = false
	must(t, f.s.SaveAgent(ctx, &f.agent))
	why("disabled")
	f.project.Paused = true
	must(t, f.s.SaveProject(ctx, &f.project))
	why("paused")
}

func TestItemsChangedByTasksAndRuns(t *testing.T) {
	f := newFixture(t)
	since := func() time.Time {
		time.Sleep(2 * time.Millisecond)
		at := now()
		time.Sleep(2 * time.Millisecond)
		return at
	}
	changed := func(at time.Time, want int) {
		t.Helper()
		got, err := f.s.Items(ctx, 0, 0, at)
		must(t, err)
		if len(got) != want {
			t.Fatalf("changed items = %d, want %d", len(got), want)
		}
	}
	at := since()
	task := f.enqueue(t, f.item.ID)
	changed(at, 1)
	claimed, err := f.s.Claim(ctx, time.Minute)
	must(t, err)
	at = since()
	_, err = f.s.RenewLease(ctx, claimed.ID, time.Minute)
	must(t, err)
	changed(at, 0) // a heartbeat is not news
	must(t, f.s.SaveRun(ctx, &domain.Run{TaskID: task.ID, State: domain.RunStateRunning}))
	changed(at, 1)
}

func TestLoadCountsQueuedAndRunning(t *testing.T) {
	f := newFixture(t)
	f.enqueue(t, f.item.ID)
	f.enqueue(t, f.newItem(t, 2).ID)
	_, err := f.s.Claim(ctx, time.Minute)
	must(t, err)
	load, err := f.s.LoadByAgent(ctx, f.project.ID)
	must(t, err)
	running, err := f.s.RunningByAgent(ctx, f.project.ID)
	must(t, err)
	if load[f.agent.ID] != 2 || running[f.agent.ID] != 1 {
		t.Fatalf("load %v, running %v", load, running)
	}
}
