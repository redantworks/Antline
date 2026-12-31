package orchestrator

import (
	"errors"
	"slices"
	"testing"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
)

func TestActionsPerStatus(t *testing.T) {
	all := []domain.Status{"todo", "in_progress", "review", "needs_human", "done"}
	col := uint(3)
	cases := []struct {
		name    string
		allowed []domain.Status
		do      func(*world, uint) error
	}{
		{"process", []domain.Status{"todo"}, func(w *world, id uint) error { return w.svc.Process(ctx, id) }},
		{"retry", []domain.Status{"needs_human"}, func(w *world, id uint) error { return w.svc.Retry(ctx, id) }},
		{"cancel", []domain.Status{"in_progress", "review"}, func(w *world, id uint) error { return w.svc.Cancel(ctx, id) }},
		{"approve", []domain.Status{"review", "needs_human"}, func(w *world, id uint) error { return w.svc.Approve(ctx, id, "h") }},
		{"send back", []domain.Status{"review", "needs_human"}, func(w *world, id uint) error { return w.svc.SendBack(ctx, id, "n") }},
		{"change agent", all[:4], func(w *world, id uint) error { return w.svc.ChangeAgent(ctx, id, 2) }},
		{"manual column", []domain.Status{"todo"}, func(w *world, id uint) error { return w.svc.SetManualColumn(ctx, id, &col) }},
	}
	for _, c := range cases {
		for _, st := range all {
			t.Run(c.name+" "+string(st), func(t *testing.T) {
				w := newWorld(t)
				w.store.columns = []domain.BoardColumn{{ID: 3, Name: "Later"}}
				w.gh.pulls[100] = pull(100, "h", true)
				it := w.put(domain.Item{Kind: "issue", Number: 1, Status: st, PRNumber: 100, HeadSHA: "h"})
				err := c.do(w, it.ID)
				if allowed := slices.Contains(c.allowed, st); allowed == errors.Is(err, domain.ErrInvalidState) || (allowed && err != nil) {
					t.Fatalf("err = %v", err)
				}
			})
		}
	}
}

func TestRetryResumesTheStoppedStep(t *testing.T) {
	cases := []struct {
		name     string
		task     domain.Task
		reviewed string
		want     domain.Status
		queued   domain.TaskKind
	}{
		{"failed plan", domain.Task{Kind: "plan", State: "failed", Attempt: 2}, "", "in_progress", "plan"},
		{"failed implement", domain.Task{Kind: "implement", State: "failed"}, "", "in_progress", "implement"},
		{"failed review", domain.Task{Kind: "review", State: "failed", HeadSHA: "h"}, "", "review", "review"},
		{"rounds exhausted", domain.Task{Kind: "review", State: "succeeded", HeadSHA: "h"}, "", "in_progress", "implement"},
		{"merge stopped", domain.Task{Kind: "review", State: "succeeded", HeadSHA: "h"}, "h", "review", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			it := w.put(domain.Item{Kind: "issue", Number: 1, Status: "needs_human", PRNumber: 100, HeadSHA: "h", ReviewedSHA: c.reviewed, ReviewRounds: 2})
			c.task.ItemID, c.task.AgentID = it.ID, 9
			tk := w.task(c.task)
			w.store.runs[1] = domain.Run{ID: 1, TaskID: tk.ID, Result: domain.RunResult{Verdict: &domain.Verdict{Summary: "why"}}}
			w.ok(w.svc.Retry(ctx, it.ID))
			w.want("issue", c.want, "")
			q := w.queued()
			if c.queued == "" {
				if len(q) != 0 {
					t.Fatalf("queued %+v", q)
				}
				return
			}
			if len(q) != 1 || q[0].Kind != c.queued || q[0].Attempt != 0 || q[0].AgentID == 9 {
				t.Fatalf("queued %+v", q)
			}
		})
	}
}

func TestRetryGuards(t *testing.T) {
	w := newWorld(t)
	it := w.put(domain.Item{Kind: "issue", Number: 1, Status: "needs_human"})
	w.ok(w.svc.Retry(ctx, it.ID)) // never started
	w.want("issue", "in_progress", "")

	w = newWorld(t)
	it = w.put(domain.Item{Kind: "issue", Number: 1, Status: "needs_human"})
	w.task(domain.Task{ItemID: it.ID, Kind: "plan", State: "running"})
	if err := w.svc.Retry(ctx, it.ID); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatal(err)
	}

	w = newWorld(t)
	it = w.put(domain.Item{Kind: "issue", Number: 1, Status: "needs_human"})
	w.task(domain.Task{ItemID: it.ID, Kind: "plan", State: "failed"})
	w.store.agents = nil
	if err := w.svc.Retry(ctx, it.ID); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatal(err)
	}
}

func TestSendBack(t *testing.T) {
	w := newWorld(t)
	it := w.toReview()
	w.ok(w.svc.SendBack(ctx, it.ID, "rename it"))
	q := w.queued()
	if len(q) != 1 || q[0].Instructions != "rename it" || w.item("issue").ReviewedSHA != "" {
		t.Fatalf("queued %+v", q)
	}
	w.steps("implement", "review")

	w = newWorld(t)
	w.seePull(pull(5, "h1", true))
	if err := w.svc.SendBack(ctx, w.item("pr").ID, "n"); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatal(err)
	}
}

func TestChangeAgent(t *testing.T) {
	w := newWorld(t)
	w.store.agents = append(w.store.agents, agent(3, domain.RoleBugFixer))
	it := w.put(domain.Item{Kind: "issue", Number: 1, Status: "in_progress", Type: "bug"})
	tk := w.task(domain.Task{ItemID: it.ID, Kind: "implement", State: "queued", AgentID: 2})
	w.ok(w.svc.ChangeAgent(ctx, it.ID, 3))
	if w.store.tasks[tk.ID].AgentID != 3 || *w.item("issue").PreferredAgentID != 3 {
		t.Fatal("not reassigned")
	}
	if err := w.svc.ChangeAgent(ctx, it.ID, 99); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	w.store.agents[2].Enabled = false
	if err := w.svc.ChangeAgent(ctx, it.ID, 3); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatal(err)
	}
}

func TestManualColumn(t *testing.T) {
	w := newWorld(t)
	w.store.columns = []domain.BoardColumn{{ID: 3}, {ID: 4, Statuses: []domain.Status{"todo"}}}
	it := w.put(domain.Item{Kind: "issue", Number: 1, Status: "todo", Snapshot: domain.Snapshot{AuthorIsCollaborator: true}})
	three, four, five := uint(3), uint(4), uint(5)
	if err := w.svc.SetManualColumn(ctx, it.ID, &four); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatal(err)
	}
	if err := w.svc.SetManualColumn(ctx, it.ID, &five); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	w.ok(w.svc.SetManualColumn(ctx, it.ID, &three))
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.want("issue", "todo", "") // parked cards are not processed
	w.ok(w.svc.SetManualColumn(ctx, it.ID, nil))
	w.want("issue", "in_progress", "")
	w.ok(w.svc.SetManualColumn(ctx, it.ID, nil))

	w = newWorld(t)
	col := three
	it = w.put(domain.Item{Kind: "issue", Number: 1, Status: "todo", ManualColumnID: &col})
	w.ok(w.svc.SetManualColumn(ctx, it.ID, nil))
	w.want("issue", "todo", "") // not a collaborator
}

func TestApprove(t *testing.T) {
	cases := []struct {
		name, fault string
		err         error
		head        string
		want        error
		status      domain.Status
	}{
		{"merges", "", nil, "c1", nil, "done"},
		{"stale head from the client", "", nil, "old", domain.ErrConflict, "review"},
		{"empty head", "", nil, "", domain.ErrConflict, "review"},
		{"head moved at merge", "Merge", github.ErrHeadMoved, "c1", domain.ErrConflict, "review"},
		{"comment fails", "Comment", boom, "c1", boom, "review"},
		{"mark ready fails", "MarkReady", boom, "c1", boom, "review"},
		{"pull fails", "Pull", boom, "c1", boom, "review"},
		{"revoked", "Merge", github.ErrRevoked, "c1", github.ErrRevoked, "review"},
		{"close issue fails", "CloseIssue", boom, "c1", nil, "done"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			it := w.toReview()
			p := w.gh.pulls[100]
			p.Draft = true
			w.gh.pulls[100] = p
			if c.fault != "" {
				w.gh.faults[c.fault] = c.err
			}
			if err := w.svc.Approve(ctx, it.ID, c.head); !errors.Is(err, c.want) {
				t.Fatalf("err = %v", err)
			}
			w.want("issue", c.status, "")
		})
	}
	w := newWorld(t)
	it := w.toReview()
	moved := w.gh.pulls[100]
	moved.HeadSHA = "other"
	w.gh.pulls[100] = moved
	if err := w.svc.Approve(ctx, it.ID, "c1"); !errors.Is(err, domain.ErrConflict) || w.gh.did("Merge") != 0 {
		t.Fatal(err)
	}
	w.store.conn = nil
	if err := w.svc.Approve(ctx, it.ID, "c1"); !errors.Is(err, domain.ErrNotConnected) {
		t.Fatal(err)
	}

	w = newWorld(t)
	w.seePull(pull(5, "h1", false))
	w.ok(w.svc.Process(ctx, w.item("pr").ID))
	w.steps("review")
	w.ok(w.svc.Approve(ctx, w.item("pr").ID, "h1"))
	w.want("pr", "done", "merged")
	if w.gh.did("Review 5 h1 APPROVE") != 1 || w.gh.did("CloseIssue") != 0 {
		t.Fatalf("calls = %v", w.gh.calls)
	}
}

func TestActionStoreErrors(t *testing.T) {
	for _, fault := range []string{"Item", "Project", "Tx", "Tasks", "Agents", "CancelTasks", "Audit", "SaveItem"} {
		t.Run(fault, func(t *testing.T) {
			w := newWorld(t)
			it := w.put(domain.Item{Kind: "issue", Number: 1, Status: "review", PRNumber: 100, HeadSHA: "h"})
			w.store.faults[fault] = boom
			if err := w.svc.SendBack(ctx, it.ID, "n"); !errors.Is(err, boom) {
				t.Fatal(err)
			}
		})
	}
}
