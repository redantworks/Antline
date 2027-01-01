package orchestrator

import (
	"context"
	"testing"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/runner"
)

const (
	twoTasks = `{"classification":"bug","summary":"s","reply_draft":"","tasks":[` +
		`{"title":"fix","instructions":"do"},{"title":"check","instructions":"run the tests"}]}`
	threeTasks = `{"classification":"bug","summary":"s","reply_draft":"","tasks":[` +
		`{"title":"fix","instructions":"do"},{"title":"more","instructions":"do"},` +
		`{"title":"check","instructions":"run the tests"}]}`
)

// changesOnce makes only the first write job change a file.
func changesOnce(w *world) {
	next, writes := w.agents.run, 0
	w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
		if r.Mode != domain.JobModeWrite {
			return next(r)
		}
		if writes++; writes > 1 {
			return runner.JobResult{}, nil
		}
		return next(r)
	}
}

// Given a plan whose last task changes nothing, when it runs after earlier tasks
// pushed, then the pull request is opened and reviewed without another commit.
func TestLastTaskWithoutChangesOpensThePull(t *testing.T) {
	w := newWorld(t)
	w.plan = twoTasks
	changesOnce(w)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement", "implement")
	w.want("issue", "review", "")
	if it := w.item("issue"); it.PRNumber == 0 || it.HeadSHA != "c1" {
		t.Fatalf("card = %+v", it)
	}
	if len(w.mirrors.commits) != 1 || w.gh.did("CreatePull") != 1 {
		t.Fatalf("commits = %d, pulls = %d", len(w.mirrors.commits), w.gh.did("CreatePull"))
	}
	w.steps("review")
}

// Given an empty patch that does not complete a pushed plan, when the task runs,
// then the card needs a person and no pull request is opened.
func TestEmptyPatchNeedsHuman(t *testing.T) {
	t.Run("middle task", func(t *testing.T) {
		w := newWorld(t)
		w.plan = threeTasks
		changesOnce(w)
		w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
		w.steps("plan", "implement")
		_, err := w.step()
		if err == nil {
			t.Fatal("want an error")
		}
		w.want("issue", "needs_human", "patch is empty")
		if w.gh.did("CreatePull") != 0 {
			t.Fatal("opened a pull request")
		}
	})
	t.Run("nothing pushed yet", func(t *testing.T) {
		w := newWorld(t)
		w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
			if r.Mode == domain.JobModeWrite {
				return runner.JobResult{}, nil
			}
			return runner.JobResult{Text: w.plan}, nil
		}
		w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
		w.steps("plan")
		if _, err := w.step(); err == nil {
			t.Fatal("want an error")
		}
		w.want("issue", "needs_human", "patch is empty")
	})
	t.Run("review feedback", func(t *testing.T) {
		w := newWorld(t)
		w.verdict = changes
		changesOnce(w)
		w.toReview()
		if _, err := w.step(); err == nil {
			t.Fatal("want an error")
		}
		w.want("issue", "needs_human", "patch is empty")
	})
}

type beforePull struct {
	*fakeGitHub
	check func()
}

func (g beforePull) CreatePull(c context.Context, r github.Ref, p github.NewPull) (github.Pull, error) {
	g.check()
	return g.fakeGitHub.CreatePull(c, r, p)
}

// Given a last task without changes, when its pull request is about to open,
// then the task already holds the head, so a restart resumes without the agent.
func TestEmptyLastTaskRecordsHeadBeforeDelivery(t *testing.T) {
	w := newWorld(t)
	w.plan = twoTasks
	changesOnce(w)
	head := ""
	w.svc.GitHub = beforePull{w.gh, func() {
		for _, tk := range w.store.tasks {
			if tk.Title == "check" {
				head = tk.HeadSHA
			}
		}
	}}
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement", "implement")
	if head != "c1" {
		t.Fatalf("head at delivery = %q", head)
	}
}

// Given a last task whose earlier attempt failed verification, when a later
// attempt changes nothing, then that work is not silently dropped.
func TestEmptyPatchAfterFailedVerificationNeedsHuman(t *testing.T) {
	w := newWorld(t)
	w.plan = twoTasks
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement")
	w.checksExit = 1
	w.steps("implement")
	run := w.agents.run
	w.agents.run = func(runner.JobRequest) (runner.JobResult, error) { return runner.JobResult{}, boom }
	if _, err := w.step(); err == nil {
		t.Fatal("want an error")
	}
	w.agents.run, w.checksExit = run, 0
	w.agents.run = func(runner.JobRequest) (runner.JobResult, error) { return runner.JobResult{}, nil }
	w.ok(w.svc.Retry(ctx, w.item("issue").ID))
	if _, err := w.step(); err == nil {
		t.Fatal("want an error")
	}
	w.want("issue", "needs_human", "patch is empty")
}

// Given a head that no task of the current plan pushed, when the only task
// changes nothing, then no pull request is opened for the old commit.
func TestEmptyPatchOnAnOldHeadNeedsHuman(t *testing.T) {
	w := newWorld(t)
	changesOnce(w)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps(domain.TaskKindPlan)
	it := w.item("issue")
	it.HeadSHA = "old"
	w.put(it)
	w.agents.run = func(runner.JobRequest) (runner.JobResult, error) { return runner.JobResult{}, nil }
	if _, err := w.step(); err == nil {
		t.Fatal("want an error")
	}
	w.want("issue", "needs_human", "patch is empty")
}
