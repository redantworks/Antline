package orchestrator

import (
	"errors"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
)

func TestExpiredLease(t *testing.T) {
	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	tk := w.claim()
	w.clock = w.clock.Add(domain.LeaseDuration + 1)
	w.reconcile()
	w.want("issue", "needs_human", "worker stopped")
	if len(w.queued()) != 0 || w.store.tasks[tk.ID].State != "failed" {
		t.Fatal("replayed")
	}
	// The dead worker's late result is ignored.
	w.ok(w.svc.Execute(ctx, tk))
	w.want("issue", "needs_human", "worker stopped")
}

func TestExpiredCanceledTaskKeepsTheCard(t *testing.T) {
	w := newWorld(t)
	w.seePull(pull(5, "h1", true))
	w.claim()
	w.seePull(pull(5, "h2", true))
	w.clock = w.clock.Add(domain.LeaseDuration + 1)
	w.reconcile()
	w.want("pr", "review", "")
}

func TestDisconnected(t *testing.T) {
	for name, edit := range map[string]func(*world){
		"revoked": func(w *world) { w.store.conn.Revoked = true },
		"removed": func(w *world) { w.store.conn = nil },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			w.ok(w.svc.IssueSeen(ctx, 1, issue(2, false)))
			edit(w)
			w.reconcile()
			for _, i := range w.store.items {
				want := domain.StatusNeedsHuman
				if i.Number == 2 {
					want = domain.StatusTodo
				}
				if i.Status != want {
					t.Fatalf("card %d = %s", i.Number, i.Status)
				}
			}
			if len(w.queued()) != 0 {
				t.Fatal("still queued")
			}
		})
	}
}

// Claim never picks a task of a deleted or disabled agent.
func TestReassignQueuedTasks(t *testing.T) {
	spare := []domain.AgentRole{"orchestrator", "bug_fixer", "reviewer"}
	cases := []struct {
		name, kind string
		edit       func(*world)
		agent      uint
		state      domain.TaskState
		status     domain.Status
	}{
		{"deleted, replaced", "plan", func(w *world) { w.store.agents = []domain.Agent{agent(3, spare...), agent(2, "bug_fixer")} }, 3, "queued", "in_progress"},
		{"disabled, replaced", "implement", func(w *world) {
			w.store.agents[1].Enabled = false
			w.store.agents = append(w.store.agents, agent(3, spare...))
		}, 3, "queued", "in_progress"},
		{"nobody left", "implement", func(w *world) { w.store.agents = w.store.agents[:1] }, 9, "failed", "needs_human"},
		{"no reviewer waits", "review", func(w *world) { w.store.agents = w.store.agents[1:] }, 9, "canceled", "review"},
		{"usable stays", "plan", func(w *world) { w.store.tasks = map[uint]domain.Task{} }, 1, "", "in_progress"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			status := expected(domain.TaskKind(c.kind))
			it := w.put(domain.Item{Kind: "issue", Number: 1, Status: status, Type: "bug", PRNumber: 100, HeadSHA: "h"})
			tk := w.task(domain.Task{ItemID: it.ID, Kind: domain.TaskKind(c.kind), State: "queued", AgentID: 9, HeadSHA: "h"})
			c.edit(w)
			w.reconcile()
			w.want("issue", c.status, "")
			if got := w.store.tasks[tk.ID]; c.state != "" && (got.State != c.state || got.AgentID != c.agent) {
				t.Fatalf("task = %+v", got)
			}
		})
	}
}

func TestAutoMerge(t *testing.T) {
	cases := []struct {
		name   string
		edit   func(*world)
		status domain.Status
		reason string
		merges int
	}{
		{"all pass", func(*world) {}, "done", "merged", 1},
		{"auto approval off", func(w *world) { w.store.project.AutoApproval = false }, "review", "", 0},
		{"CI red", func(w *world) { w.gh.checks = github.CheckSummary{Total: 1, Failed: 1, Names: []string{"ci"}} }, "needs_human", "ci", 0},
		{"checks pending", func(w *world) { w.gh.checks.Pending = 1 }, "review", "", 0},
		{"project paused", func(w *world) { w.store.project.Paused = true }, "needs_human", "paused", 0},
		{"harness paused", func(w *world) { w.store.settings.Paused = true }, "needs_human", "paused", 0},
		{"workflow file", func(w *world) { w.gh.files = []string{".github/workflows/ci.yml"} }, "needs_human", "workflows", 0},
		{"action file", func(w *world) { w.gh.files = []string{".github/actions/setup/action.yml"} }, "needs_human", "actions", 0},
		{"not the default branch", func(w *world) { w.store.project.DefaultBranch = "release" }, "review", "default branch", 0},
		{"new commit", func(w *world) { w.gh.pulls[100] = pull(100, "h9", true) }, "review", "", 0},
		{"refused", func(w *world) { w.gh.faults["Merge"] = github.ErrMergeRefused }, "needs_human", "refused", 1},
		{"head moved at merge", func(w *world) { w.gh.faults["Merge"] = github.ErrHeadMoved }, "review", "", 1},
		{"merged by a human", func(w *world) {
			p := w.gh.pulls[100]
			p.Merged = true
			w.gh.pulls[100] = p
		}, "done", "merged", 0},
		{"closed, left to the poller", func(w *world) {
			p := w.gh.pulls[100]
			p.State = "closed"
			w.gh.pulls[100] = p
		}, "review", "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.store.project.AutoApproval = true
			w.toReview()
			yes := true
			p := w.gh.pulls[100]
			p.Mergeable = &yes
			w.gh.pulls[100] = p
			c.edit(w)
			w.reconcile()
			w.clock = w.clock.Add(domain.ChecksGrace)
			// Pause and red CI may already have stopped the card.
			w.reconcile()
			w.want("issue", c.status, c.reason)
			if got := w.gh.did("Merge"); got < c.merges || (c.merges == 0 && got != 0) {
				t.Fatalf("merges = %d, calls %v", got, w.gh.calls)
			}
		})
	}
}

func TestAutoMergeExternal(t *testing.T) {
	w := newWorld(t)
	w.store.project.AutoApproval, w.store.project.AutoApprovalExternal = true, true
	yes := true
	p := pull(5, "h1", true)
	p.Mergeable = &yes
	w.seePull(p)
	w.steps("review")
	w.reconcile()
	w.clock = w.clock.Add(domain.ChecksGrace)
	w.reconcile()
	w.want("pr", "done", "merged")
	if w.gh.did("Review 5 h1 APPROVE") != 1 || w.gh.did("Merge 5 h1") != 1 {
		t.Fatalf("calls = %v", w.gh.calls)
	}
	log := ""
	for _, a := range w.store.audits {
		if a.Action == "merge" {
			log = a.Detail
		}
	}
	for _, want := range []string{"h1", "1 checks passed", "reviewer a1: pass"} {
		if !strings.Contains(log, want) {
			t.Fatalf("log = %q", log)
		}
	}
}

func TestReconcileErrors(t *testing.T) {
	for _, fault := range []string{"ExpireLeases", "Projects", "Items", "Connection", "Tasks", "LockProject", "Settings", "Runs"} {
		t.Run(fault, func(t *testing.T) {
			w := newWorld(t)
			w.store.project.AutoApproval = true
			w.toReview()
			w.store.faults[fault] = boom
			if err := w.svc.Reconcile(ctx); !errors.Is(err, boom) {
				t.Fatal(err)
			}
		})
	}
	for _, fault := range []string{"Pull", "Checks", "PullFiles", "Comment", "Merge"} {
		t.Run(fault, func(t *testing.T) {
			w := newWorld(t)
			w.store.project.AutoApproval = true
			w.toReview()
			yes := true
			p := w.gh.pulls[100]
			p.Mergeable = &yes
			w.gh.pulls[100] = p
			w.reconcile()
			w.clock = w.clock.Add(domain.ChecksGrace)
			w.gh.faults[fault] = boom
			if err := w.svc.Reconcile(ctx); !errors.Is(err, boom) {
				t.Fatal(err)
			}
			w.want("issue", "review", "") // retried on the next pass
		})
	}
}
