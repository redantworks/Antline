package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

// autoReviewed is a harness PR that passed review with auto approval on and the
// checks grace over, so the next reconcile would merge it.
func autoReviewed(t *testing.T) *world {
	w := newWorld(t)
	w.store.project.AutoApproval = true
	w.toReview()
	w.editPull(100, func(p *github.Pull) { p.Mergeable = new(true) })
	w.reconcile()
	w.clock = w.clock.Add(domain.ChecksGrace)
	return w
}

func (w *world) editPull(n int, edit func(*github.Pull)) {
	p := w.gh.pulls[n]
	edit(&p)
	w.gh.pulls[n] = p
}

func (w *world) notMerged() {
	w.t.Helper()
	if w.gh.did("Merge") != 0 {
		w.t.Fatalf("merged: %v", w.gh.calls)
	}
}

func TestRetargetAfterPassIsNotMerged(t *testing.T) {
	for name, edit := range map[string]func(*github.Pull){
		"other branch":    func(p *github.Pull) { p.BaseRef = "release" },
		"base commit":     func(p *github.Pull) { p.BaseSHA = "moved" },
		"head and nobase": func(p *github.Pull) { p.BaseRef = "" },
	} {
		t.Run(name, func(t *testing.T) {
			w := autoReviewed(t)
			w.editPull(100, edit)
			w.reconcile()
			w.notMerged()
			if it := w.item("issue"); it.ReviewedSHA != "" || len(w.queued()) != 1 {
				t.Fatalf("the verdict must be dropped and redone: %+v, queued %v", it, w.queued())
			}
		})
	}
}

// The second pass judges the new base, which is not the default branch.
func TestOnlyTheDefaultBranchIsMergedAutomatically(t *testing.T) {
	w := autoReviewed(t)
	w.editPull(100, func(p *github.Pull) { p.BaseRef = "release" })
	w.reconcile()
	w.steps("review")
	for range 2 {
		w.reconcile()
		w.clock = w.clock.Add(domain.ChecksGrace)
	}
	w.notMerged()
	w.want("issue", "review", "")
}

func TestPollInvalidatesVerdictOnRetarget(t *testing.T) {
	w := newWorld(t)
	w.toReview()
	moved := w.gh.pulls[100]
	moved.BaseRef = "release"
	w.seePull(moved)
	if it := w.item("issue"); it.ReviewedSHA != "" || len(w.queued()) != 1 {
		t.Fatalf("card = %+v", it)
	}

	w = newWorld(t)
	w.seePull(pull(5, "h1", true))
	w.steps("review")
	retargeted := pull(5, "h1", true)
	retargeted.BaseRef = "release"
	w.seePull(retargeted)
	if it := w.item("pr"); it.ReviewedSHA != "" || len(w.queued()) != 1 {
		t.Fatalf("card = %+v", it)
	}
}

func TestApproveRefusesARetargetedPull(t *testing.T) {
	w := newWorld(t)
	it := w.toReview()
	w.editPull(100, func(p *github.Pull) { p.BaseRef = "release" })
	if err := w.svc.Approve(ctx, it.ID, "c1"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	w.notMerged()
}

func TestExternalReviewDiffsExplicitCommits(t *testing.T) {
	w := newWorld(t)
	p := pull(5, "h1", true)
	p.BaseSHA = "b0"
	w.seePull(p)
	w.steps("review")
	if w.gh.did("Compare b0 h1") != 1 || w.gh.did("PullDiff") != 0 {
		t.Fatalf("calls = %v", w.gh.calls)
	}
}

func TestBacklogWaitsForATeam(t *testing.T) {
	w := newWorld(t)
	team := w.store.agents
	w.store.agents = nil
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.want("issue", "todo", "team")
	w.reconcile()
	w.want("issue", "todo", "team")
	w.store.agents = team
	w.reconcile()
	w.want("issue", "in_progress", "")
	if len(w.queued()) != 1 {
		t.Fatal("no plan task")
	}
}

// A card the user asked to process also waits, although it would not start itself.
func TestProcessWithoutATeamStartsLater(t *testing.T) {
	w := newWorld(t)
	team := w.store.agents
	w.store.agents = nil
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, false)))
	w.reconcile()
	w.want("issue", "todo", "")
	w.ok(w.svc.Process(ctx, w.item("issue").ID))
	w.store.agents = team
	w.reconcile()
	w.want("issue", "in_progress", "")
}

func TestReviewIsQueuedWhenAReviewerIsAdded(t *testing.T) {
	w := newWorld(t)
	w.store.agents = nil
	w.seePull(pull(5, "h1", true))
	w.reconcile()
	if len(w.queued()) != 0 {
		t.Fatal("no reviewer yet")
	}
	w.store.agents = []domain.Agent{agent(1, domain.RoleReviewer)}
	w.reconcile()
	w.reconcile()
	if q := w.queued(); len(q) != 1 || q[0].Kind != domain.TaskKindReview || q[0].HeadSHA != "h1" {
		t.Fatalf("queued = %v", q)
	}
}

func TestCommentDoesNotReopenAnUnclosedIssue(t *testing.T) {
	w := newWorld(t)
	w.gh.faults["CloseIssue"] = boom
	it := w.toReview()
	w.ok(w.svc.Approve(ctx, it.ID, "c1"))
	later := issue(1, true)
	later.UpdatedAt = w.clock.Add(1)
	w.ok(w.svc.IssueSeen(ctx, 1, later))
	w.want("issue", "done", "merged")
	if len(w.queued()) != 0 {
		t.Fatal("reprocessed")
	}
}

func TestMergeErrorsAreCappedAndCommentedOnce(t *testing.T) {
	w := autoReviewed(t)
	w.gh.faults["Merge"] = boom
	before := w.gh.did("Comment")
	for range domain.MaxMergeAttempts + 3 {
		_ = w.svc.Reconcile(ctx)
	}
	w.want("issue", "needs_human", "keeps failing")
	if got := w.gh.did("Merge"); got != domain.MaxMergeAttempts {
		t.Fatalf("merges = %d", got)
	}
	if got := w.gh.did("Comment") - before; got != 1 {
		t.Fatalf("approval comments = %d", got)
	}
}

// An agent that wrote code stays excluded after its task moved to another one.
func TestAuthorNeverReviewsAfterReassignment(t *testing.T) {
	w := newWorld(t)
	w.store.agents = []domain.Agent{
		agent(1, domain.RoleOrchestrator),
		agent(2, domain.RoleBugFixer, domain.RoleReviewer),
		agent(3, domain.RoleBugFixer),
	}
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement")
	for id, task := range w.store.tasks {
		if task.Kind == domain.TaskKindImplement {
			task.AgentID = 3
			w.store.tasks[id] = task
		}
	}
	for _, task := range w.queued() {
		if task.AgentID == 2 {
			t.Fatalf("agent 2 reviews its own code: %+v", task)
		}
	}
	it := w.item("issue")
	it.Status = domain.StatusNeedsHuman
	w.put(it)
	w.store.tasks = map[uint]domain.Task{}
	for _, r := range w.store.runs {
		if r.AgentSnapshot.AgentID == 2 {
			w.task(domain.Task{ID: r.TaskID, ItemID: it.ID, Kind: domain.TaskKindImplement, AgentID: 3, State: domain.TaskStateSucceeded})
		}
	}
	w.ok(w.svc.mutate(ctx, it.ID, w.startReviewOf))
	if len(w.queued()) != 0 {
		t.Fatalf("queued = %v", w.queued())
	}
}

func TestSecretInContextLinesIsNotAnAddition(t *testing.T) {
	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan")
	w.agents.run = func(runner.JobRequest) (runner.JobResult, error) {
		return runner.JobResult{Patch: []byte("@@ -1 +1 @@\n " + secret + "\n-" + secret + "\n+ok\n")}, nil
	}
	w.steps("implement")
	w.want("issue", "review", "")
}

func TestCancelDuringPullOpenKeepsThePull(t *testing.T) {
	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan")
	w.gh.onCreate = func() { w.ok(w.svc.Cancel(ctx, w.item("issue").ID)) }
	_, err := w.step()
	w.ok(err)
	w.want("issue", "needs_human", reasonCanceled)
	if w.item("issue").PRNumber != 100 {
		t.Fatal("the pull request is orphaned")
	}
}

func TestCostIsSavedWhileTheRunIsActive(t *testing.T) {
	w := newWorld(t)
	w.agents.usage = `{"cost_usd":0.5}`
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	inner := w.agents.run
	var seen *float64
	w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
		for _, run := range w.store.runs {
			seen = run.CostUSD
		}
		return inner(r)
	}
	w.steps("plan")
	if seen == nil || *seen != 0.5 {
		t.Fatalf("cost during run = %v", seen)
	}
}

// The tests below pin guards that once could be removed without a failure.

func TestImplementerIsNotPickedToReview(t *testing.T) {
	w := newWorld(t)
	w.store.agents = []domain.Agent{
		agent(1, domain.RoleOrchestrator),
		agent(2, domain.RoleBugFixer, domain.RoleReviewer),
		agent(3, domain.RoleReviewer),
	}
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement")
	if q := w.queued(); len(q) != 1 || q[0].AgentID != 3 {
		t.Fatalf("queued = %v", q)
	}
}

func TestVerdictOfAStaleHeadIsIgnored(t *testing.T) {
	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement")
	inner := w.agents.run
	w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
		it := w.item("issue")
		it.HeadSHA = "newer"
		w.put(it)
		return inner(r)
	}
	w.steps("review")
	if it := w.item("issue"); it.ReviewedSHA != "" {
		t.Fatalf("stale verdict applied: %+v", it)
	}
}

func TestFinishTreatsCancelAndMovedCardAsStale(t *testing.T) {
	for name, change := range map[string]func(*world){
		"cancel requested": func(w *world) {
			for id, task := range w.store.tasks {
				if task.State == domain.TaskStateRunning {
					task.CancelRequested = true
					w.store.tasks[id] = task
				}
			}
		},
		"card moved": func(w *world) {
			it := w.item("issue")
			it.Status = domain.StatusNeedsHuman
			w.put(it)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			inner := w.agents.run
			w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
				change(w)
				return inner(r)
			}
			w.steps("plan")
			if len(w.queued()) != 0 {
				t.Fatalf("late result applied: %v", w.queued())
			}
			for _, r := range w.store.runs {
				if r.State != domain.RunStateCanceled {
					t.Fatalf("run = %s", r.State)
				}
			}
		})
	}
}

func TestMergeRechecksTheCardAfterAskingGitHub(t *testing.T) {
	for name, change := range map[string]func(*domain.Item){
		"status": func(it *domain.Item) { it.Status = domain.StatusNeedsHuman },
		"head":   func(it *domain.Item) { it.HeadSHA = "newer" },
	} {
		t.Run(name, func(t *testing.T) {
			w := autoReviewed(t)
			w.gh.onFiles = func() {
				it := w.item("issue")
				change(&it)
				w.put(it)
			}
			w.reconcile()
			w.notMerged()
		})
	}
}

func TestStaleStopDoesNotTouchAChangedCard(t *testing.T) {
	w := autoReviewed(t)
	w.gh.checks = github.CheckSummary{Total: 1, Failed: 1, Names: []string{"ci"}}
	w.gh.onFiles = func() {
		it := w.item("issue")
		it.HeadSHA = "newer"
		w.put(it)
	}
	w.reconcile()
	w.want("issue", "review", "")
}

func TestMergeWaitsForOpenTasks(t *testing.T) {
	for _, state := range []domain.TaskState{domain.TaskStateQueued, domain.TaskStateRunning} {
		t.Run(string(state), func(t *testing.T) {
			w := autoReviewed(t)
			until := w.clock.Add(domain.LeaseDuration)
			w.task(domain.Task{ItemID: w.item("issue").ID, Kind: domain.TaskKindImplement, AgentID: 2, State: state, LeaseUntil: &until})
			w.reconcile()
			w.notMerged()
		})
	}
}

func TestForkIsNeverTreatedAsAHarnessPull(t *testing.T) {
	w := autoReviewed(t)
	w.editPull(100, func(p *github.Pull) { p.Fork = true })
	w.reconcile()
	w.notMerged()
}

func TestLeastBusyCountsQueuedWork(t *testing.T) {
	w := newWorld(t)
	w.store.agents = []domain.Agent{
		agent(1, domain.RoleOrchestrator), agent(2, domain.RoleOrchestrator), agent(3, domain.RoleBugFixer),
	}
	for n := range 2 {
		w.ok(w.svc.IssueSeen(ctx, 1, issue(n+1, true)))
	}
	q := w.queued()
	if len(q) != 2 || q[0].AgentID != 1 || q[1].AgentID != 2 {
		t.Fatalf("queued = %v", q)
	}
}

// GitHub already has a newer head than the card: the approval of the old one is
// refused before anything is posted.
func TestApproveComparesTheHeadOnGitHub(t *testing.T) {
	w := newWorld(t)
	it := w.toReview()
	w.editPull(100, func(p *github.Pull) { p.HeadSHA = "newer" })
	comments := w.gh.did("Comment")
	if err := w.svc.Approve(ctx, it.ID, "c1"); !errors.Is(err, domain.ErrConflict) || !strings.Contains(err.Error(), "head moved") {
		t.Fatal(err)
	}
	if w.gh.did("Comment") != comments {
		t.Fatal("approval posted")
	}
}

// The card has not caught up with a new head: a client that names it may not
// approve it, although GitHub agrees on the head.
func TestApproveComparesTheHeadOfTheCard(t *testing.T) {
	w := newWorld(t)
	it := w.toReview()
	w.editPull(100, func(p *github.Pull) { p.HeadSHA = "newer" })
	if err := w.svc.Approve(ctx, it.ID, "newer"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	w.notMerged()
}

func TestSecretInBinaryFileIsNotPushed(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return out
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	sha := strings.TrimSpace(string(git("rev-parse", "HEAD")))
	bundle := git("bundle", "create", "--quiet", "-", "main")
	if err := os.WriteFile(filepath.Join(dir, "logo.bin"), []byte("\x00"+secret), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "logo.bin")
	patch := git("diff", "--cached", "--binary", "--full-index")
	if bytes.Contains(patch, []byte(secret)) {
		t.Fatal("the binary patch is not compressed: this test proves nothing")
	}

	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan")
	w.mirrors.sha, w.mirrors.bundle = sha, bundle
	w.svc.patchLeaks = workspace.PatchLeaks
	w.agents.run = func(runner.JobRequest) (runner.JobResult, error) {
		return runner.JobResult{Patch: patch}, nil
	}
	_, _ = w.step()
	w.want("issue", "needs_human", "the patch contains a secret")
	if len(w.mirrors.commits) != 0 {
		t.Fatal("the secret was pushed")
	}
}

func TestFailedSecretScanIsNotPushed(t *testing.T) {
	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan")
	w.svc.patchLeaks = func(context.Context, io.Reader, string, []byte, *redact.Redactor) (bool, error) {
		return false, boom
	}
	_, _ = w.step()
	w.want("issue", "needs_human", "secret scan: boom")
	if len(w.mirrors.commits) != 0 {
		t.Fatal("pushed without a scan")
	}
}
