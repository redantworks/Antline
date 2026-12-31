package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

// conflictWorld has a reviewed harness PR, #100 at c1, that no longer merges.
func conflictWorld(t *testing.T) *world {
	w := newWorld(t)
	w.toReview()
	w.mergeable("c1", false)
	w.mirrors.conflicted = []string{"a.go"}
	w.svc.leftoverMarkers = func(context.Context, io.Reader, string, []byte, []string) ([]string, error) {
		return nil, nil
	}
	// The fake patch is not a diff.
	w.svc.patchFiles = func([]byte) ([]string, error) { return []string{"a.go"}, nil }
	return w
}

func (w *world) mergeable(head string, ok bool) {
	p := w.gh.pulls[100]
	p.HeadSHA, p.Mergeable = head, &ok
	w.gh.pulls[100] = p
}

func (w *world) resolutions() (n int) {
	for _, t := range w.store.tasks {
		if isResolution(t) {
			n++
		}
	}
	return n
}

func (w *world) approve(head string) error {
	return w.svc.Approve(context.Background(), w.item(domain.ItemKindIssue).ID, head)
}

func (w *world) retry() {
	w.t.Helper()
	w.ok(w.svc.Retry(context.Background(), w.item(domain.ItemKindIssue).ID))
}

// Given a PR waiting for a person, when GitHub cannot merge it, then exactly one
// resolution is queued however often it is looked at.
func TestReconcileQueuesOneResolution(t *testing.T) {
	w := conflictWorld(t)
	w.reconcile()
	w.reconcile()
	w.want("issue", "in_progress", "resolving merge conflicts")
	if q := w.queued(); len(q) != 1 || !isResolution(q[0]) {
		t.Fatalf("queued = %+v", q)
	}
	if err := w.approve("c1"); !errors.Is(err, domain.ErrResolvingConflicts) {
		t.Fatalf("approve while resolving = %v", err)
	}
}

// Given conflicts, when the agent removes them, then the merge of both heads is
// verified on the synthetic base, pushed, reviewed again, and can be merged.
func TestResolutionIsVerifiedPushedAndReviewed(t *testing.T) {
	w := conflictWorld(t)
	w.store.project.AutoApproval = true
	w.reconcile()
	w.steps("implement")

	req := w.agents.requests[len(w.agents.requests)-1]
	if req.BaseSHA != "sha-merge" || !strings.Contains(req.Prompt, "a.go") {
		t.Fatalf("agent request = %+v", req)
	}
	if v := w.verify.requests[len(w.verify.requests)-1]; v.BaseSHA != "sha-merge" {
		t.Fatalf("verify base = %s", v.BaseSHA)
	}
	c := w.mirrors.commits[1]
	if c.BaseSHA != "sha-merge" || c.Branch != "antline/issue-1" || string(c.Patch) != "patch" ||
		!slices.Equal(c.MergeParents, []string{"sha-antline/issue-1", "sha-main"}) {
		t.Fatalf("commit = %+v", c)
	}
	w.want("issue", "review", "")
	if it := w.item("issue"); it.HeadSHA != "c2" || it.ReviewedSHA != "" {
		t.Fatalf("card = %+v", it)
	}
	w.mergeable("c2", true)
	w.steps("review")
	w.reconcile()
	w.clock = w.clock.Add(domain.ChecksGrace)
	w.reconcile()
	w.want("issue", "done", "merged")
}

// Given a merge without conflicts, when it runs, then no agent is asked and the
// merge is verified and pushed without a patch.
func TestCleanMergeSkipsTheAgent(t *testing.T) {
	w := conflictWorld(t)
	w.mirrors.conflicted = nil
	w.svc.validatePatch = func([]byte, int) error { return workspace.ErrEmptyPatch }
	agentRuns := len(w.agents.requests)
	w.reconcile()
	w.steps("implement")
	c := w.mirrors.commits[1]
	if len(w.agents.requests) != agentRuns || c.Patch != nil || len(c.MergeParents) != 2 || c.BaseSHA != "sha-merge" {
		t.Fatalf("commit = %+v, agent runs = %d", c, len(w.agents.requests))
	}
	ok, err := verified(ctx, w.store, new(w.item("issue")), mustTasks(w))
	if err != nil || !ok {
		t.Fatalf("verified = %v %v", ok, err)
	}
}

func mustTasks(w *world) []domain.Task {
	tasks, err := w.store.Tasks(ctx, w.item("issue").ID)
	w.ok(err)
	return tasks
}

// Given a resolution that cannot be pushed safely, when it runs, then nothing is
// pushed and the card needs a person.
func TestResolutionStops(t *testing.T) {
	cases := []struct {
		name, reason string
		set          func(w *world)
	}{
		{"markers left", "markers are left in a.go", func(w *world) {
			w.svc.leftoverMarkers = func(context.Context, io.Reader, string, []byte, []string) ([]string, error) {
				return []string{"a.go"}, nil
			}
		}},
		{"unsupported conflict", "needs a person", func(w *world) {
			w.mirrors.faults["Merge"] = workspace.ErrConflictUnsupported
		}},
		{"push rejected", "push was rejected", func(w *world) {
			w.mirrors.faults["CommitPush"] = workspace.ErrPushRejected
		}},
		{"clean merge fails verification", "verification still fails", func(w *world) {
			w.mirrors.conflicted, w.checksExit = nil, 1
		}},
		{"secret", "secret", func(w *world) {
			w.svc.patchLeaks = func(context.Context, io.Reader, string, []byte, *redact.Redactor) (bool, error) {
				return true, nil
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := conflictWorld(t)
			c.set(w)
			w.reconcile()
			if _, err := w.step(); err == nil {
				t.Fatal("want an error")
			}
			w.want("issue", "needs_human", c.reason)
			if len(w.mirrors.commits) != 1 || len(w.queued()) != 0 {
				t.Fatalf("commits = %d, queued = %+v", len(w.mirrors.commits), w.queued())
			}
		})
	}
}

// Given two attempts that did not end the conflicts, when they are seen again,
// then no third one is queued and the card needs a person.
func TestTwoResolutionsAtMost(t *testing.T) {
	w := conflictWorld(t)
	for i := range 2 {
		w.reconcile()
		w.steps("implement")
		head := fmt.Sprintf("c%d", i+2)
		w.mergeable(head, true)
		w.steps("review")
		w.mergeable(head, false)
	}
	w.reconcile()
	w.want("issue", "needs_human", "after 2 resolution attempts")
	w.retry()
	w.want("issue", "needs_human", "after 2 resolution attempts")
	if err := w.approve("c3"); !errors.Is(err, domain.ErrUnresolvedConflicts) {
		t.Fatalf("approve = %v", err)
	}
	if w.resolutions() != 2 || len(w.queued()) != 0 {
		t.Fatalf("resolutions = %d", w.resolutions())
	}
}

// Given a conflict, when the user approves, then nothing is merged, the message
// says Antline is resolving it, and one task is queued.
func TestApproveResolvesConflicts(t *testing.T) {
	for _, refusal := range []bool{false, true} {
		t.Run(fmt.Sprint("refusal=", refusal), func(t *testing.T) {
			w := conflictWorld(t)
			if refusal { // GitHub has not computed mergeability yet
				p := w.gh.pulls[100]
				p.Mergeable = nil
				w.gh.pulls[100] = p
				w.gh.faults["Merge"] = fmt.Errorf("%w: HTTP 405: Pull Request has merge conflicts", github.ErrMergeRefused)
			}
			if err := w.approve("c1"); !errors.Is(err, domain.ErrResolvingConflicts) {
				t.Fatalf("approve = %v", err)
			}
			w.want("issue", "in_progress", "resolving merge conflicts")
			if w.resolutions() != 1 || (!refusal && w.gh.did("Merge") != 0) {
				t.Fatalf("calls = %v", w.gh.calls)
			}
		})
	}
}

// Given a card stopped by conflicts, when the user retries, then a resolution is
// queued.
func TestRetryResolvesConflicts(t *testing.T) {
	w := conflictWorld(t)
	w.mirrors.faults["Merge"] = boom
	w.reconcile()
	_, _ = w.step() // fails
	delete(w.mirrors.faults, "Merge")
	w.retry()
	w.want("issue", "in_progress", "resolving merge conflicts")
	if q := w.queued(); len(q) != 1 || !isResolution(q[0]) || w.resolutions() != 2 {
		t.Fatalf("queued = %+v", q)
	}
}

// Given a failed resolution and conflicts since solved on GitHub, when the user
// retries, then the branch is reviewed instead of merged again.
func TestRetryAfterConflictsWereSolved(t *testing.T) {
	w := conflictWorld(t)
	w.mirrors.faults["Merge"] = boom
	w.reconcile()
	_, _ = w.step()
	w.mergeable("c1", true)
	w.retry()
	w.want("issue", "review", "")
	if q := w.queued(); len(q) != 1 || q[0].Kind != domain.TaskKindReview {
		t.Fatalf("queued = %+v", q)
	}
}

// Given a canceled card, a fork, or someone else's PR, when it conflicts, then
// no resolution is queued.
func TestNoResolution(t *testing.T) {
	t.Run("canceled", func(t *testing.T) {
		w := conflictWorld(t)
		w.ok(w.svc.Cancel(ctx, w.item("issue").ID))
		w.reconcile()
		w.gh.faults["Merge"] = fmt.Errorf("%w: has merge conflicts", github.ErrMergeRefused)
		if err := w.approve("c1"); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("approve = %v", err)
		}
		if w.resolutions() != 0 {
			t.Fatal("canceled card restarted")
		}
	})
	t.Run("fork", func(t *testing.T) {
		w := conflictWorld(t)
		p := w.gh.pulls[100]
		p.Fork = true
		w.gh.pulls[100] = p
		w.reconcile()
		if w.resolutions() != 0 {
			t.Fatal("fork resolved")
		}
	})
	t.Run("external", func(t *testing.T) {
		w := newWorld(t)
		p := pull(5, "h1", true)
		p.Mergeable = new(false)
		w.seePull(p)
		w.steps("review")
		w.reconcile()
		w.gh.faults["Merge"] = fmt.Errorf("%w: has merge conflicts", github.ErrMergeRefused)
		err := w.svc.Approve(ctx, w.item("pr").ID, "h1")
		if !errors.Is(err, github.ErrMergeRefused) || w.resolutions() != 0 {
			t.Fatalf("approve = %v", err)
		}
	})
}

// Given a resolution queued since the caller read the card, when it queues one
// too, then that succeeds without a second task.
func TestConcurrentQueueIsNotDuplicated(t *testing.T) {
	w := conflictWorld(t)
	id := w.item("issue").ID
	w.ok(w.svc.queueResolution(ctx, id, "c1", 0, onApproval))
	w.ok(w.svc.queueResolution(ctx, id, "c1", 0, onApproval))
	if w.resolutions() != 1 {
		t.Fatalf("resolutions = %d", w.resolutions())
	}
}

// hooked runs on once, after GitHub answered a Pull.
type hooked struct {
	*fakeGitHub
	on func()
}

func (h *hooked) Pull(ctx context.Context, r github.Ref, n int) (github.Pull, error) {
	p, err := h.fakeGitHub.Pull(ctx, r, n)
	if f := h.on; f != nil {
		h.on = nil
		f()
	}
	return p, err
}

// Given a card the user cancels while GitHub is being asked, when reconcile or
// Approve goes on, then the card stays stopped.
func TestCancelWhileAskingGitHub(t *testing.T) {
	cases := map[string]func(w *world){
		"reconcile": func(w *world) { w.reconcile() },
		"reconcile with auto approval": func(w *world) {
			w.store.project.AutoApproval = true
			w.reconcile()
		},
		"approve": func(w *world) {
			if err := w.approve("c1"); !errors.Is(err, domain.ErrConflict) {
				w.t.Fatalf("approve = %v", err)
			}
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			w := conflictWorld(t)
			h := &hooked{fakeGitHub: w.gh}
			w.svc.GitHub = h
			h.on = func() { w.ok(w.svc.Cancel(ctx, w.item("issue").ID)) }
			run(w)
			w.want("issue", "needs_human", reasonCanceled)
			if w.resolutions() != 0 {
				t.Fatal("canceled card restarted")
			}
		})
	}
}

// Given a push made while the card was in progress, when the user retries, then
// the new head is the one worked on.
func TestRetryTakesOverAMovedHead(t *testing.T) {
	for _, mergeable := range []bool{false, true} {
		t.Run(fmt.Sprint("mergeable=", mergeable), func(t *testing.T) {
			w := conflictWorld(t)
			w.reconcile()
			w.mirrors.faults["CommitPush"] = workspace.ErrPushRejected
			_, _ = w.step()
			w.mergeable("theirs", mergeable)
			w.retry()
			q := w.queued()
			if w.item("issue").HeadSHA != "theirs" || len(q) != 1 || isResolution(q[0]) == mergeable ||
				(mergeable && q[0].HeadSHA != "theirs") {
				t.Fatalf("card = %+v, queued = %+v", w.item("issue"), q)
			}
		})
	}
}

// Given a patch that also changes a file without a conflict, when it is the
// first attempt, then nothing is pushed; after failed checks it is allowed.
func TestResolutionOnlyTouchesConflictedFiles(t *testing.T) {
	patch := "diff --git a/unrelated.go b/unrelated.go\nnew file mode 100644\n--- /dev/null\n" +
		"+++ b/unrelated.go\n@@ -0,0 +1 @@\n+package x\n"
	setup := func(t *testing.T) *world {
		w := conflictWorld(t)
		w.svc.patchFiles = workspace.PatchFiles
		w.agents.run = func(runner.JobRequest) (runner.JobResult, error) {
			return runner.JobResult{Patch: []byte(patch)}, nil
		}
		w.reconcile()
		return w
	}
	t.Run("first attempt", func(t *testing.T) {
		w := setup(t)
		if _, err := w.step(); err == nil {
			t.Fatal("want an error")
		}
		w.want("issue", "needs_human", "without a conflict (unrelated.go)")
		if len(w.mirrors.commits) != 1 {
			t.Fatal("pushed")
		}
	})
	t.Run("after failed verification", func(t *testing.T) {
		w := setup(t)
		w.svc.patchFiles = func([]byte) ([]string, error) { return []string{"a.go"}, nil }
		w.checksExit = 1
		w.steps("implement")
		w.svc.patchFiles = workspace.PatchFiles
		w.checksExit = 0
		w.steps("implement")
		if len(w.mirrors.commits) != 2 {
			t.Fatalf("commits = %d", len(w.mirrors.commits))
		}
	})
}

// Given a planner that names a task like a resolution, when it is queued, then
// it is neither run nor counted as one.
func TestPlannedTaskIsNeverAResolution(t *testing.T) {
	w := newWorld(t)
	w.plan = `{"classification":"bug","summary":"s","tasks":[{"title":"` + conflictTitle + `","instructions":"i"},` +
		`{"title":"` + conflictTitle + `","instructions":"i"}]}`
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement", "implement")
	if w.resolutions() != 0 || len(w.mirrors.merges) != 0 {
		t.Fatalf("resolutions = %d, merges = %v", w.resolutions(), w.mirrors.merges)
	}
}

// Given a card that waits for a person, when reconcile repeats, then GitHub is
// asked again only after a while, or for another head.
func TestConflictCheckIsThrottled(t *testing.T) {
	w := conflictWorld(t)
	w.mergeable("c1", true)
	asked := w.gh.did("Pull 100")
	w.reconcile()
	w.reconcile()
	if got := w.gh.did("Pull 100") - asked; got != 1 {
		t.Fatalf("asked %d times", got)
	}
	w.mergeable("c1", false)
	w.clock = w.clock.Add(conflictCheckEvery)
	w.reconcile()
	if w.resolutions() != 1 {
		t.Fatal("not asked again")
	}
}

// Given mergeability not computed yet, then the next pass asks again.
func TestUnknownMergeabilityIsNotThrottled(t *testing.T) {
	w := conflictWorld(t)
	p := w.gh.pulls[100]
	p.Mergeable = nil
	w.gh.pulls[100] = p
	w.reconcile()
	w.mergeable("c1", false)
	w.reconcile()
	if w.resolutions() != 1 {
		t.Fatal("not asked again")
	}
}

// Given a queued resolution, when the pull request changed before it runs, then
// nothing is merged.
func TestResolutionRechecksThePull(t *testing.T) {
	for name, edit := range map[string]func(*github.Pull){
		"closed":     func(p *github.Pull) { p.State = "closed" },
		"merged":     func(p *github.Pull) { p.Merged = true },
		"retargeted": func(p *github.Pull) { p.BaseRef = "release" },
		"fork":       func(p *github.Pull) { p.Fork = true },
	} {
		t.Run(name, func(t *testing.T) {
			w := conflictWorld(t)
			w.reconcile()
			p := w.gh.pulls[100]
			edit(&p)
			w.gh.pulls[100] = p
			if _, err := w.step(); err == nil {
				t.Fatal("want an error")
			}
			w.want("issue", "needs_human", "no longer open against main")
			if len(w.mirrors.merges) != 0 {
				t.Fatal("merged")
			}
		})
	}
}

// Given a pull request closed or retargeted while the agent works, when the
// merge is ready, then it is not pushed.
func TestResolutionRechecksBeforePush(t *testing.T) {
	for name, edit := range map[string]func(*github.Pull){
		"closed":     func(p *github.Pull) { p.State = "closed" },
		"retargeted": func(p *github.Pull) { p.BaseRef = "release" },
	} {
		t.Run(name, func(t *testing.T) {
			w := conflictWorld(t)
			w.reconcile()
			run := w.agents.run
			w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
				p := w.gh.pulls[100]
				edit(&p)
				w.gh.pulls[100] = p
				return run(r)
			}
			if _, err := w.step(); err == nil {
				t.Fatal("want an error")
			}
			w.want("issue", "needs_human", "no longer open against main")
			if len(w.mirrors.commits) != 1 {
				t.Fatal("pushed")
			}
		})
	}
}
