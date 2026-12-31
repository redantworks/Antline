package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

var (
	ctx  = context.Background()
	boom = errors.New("boom")
)

// TECH_SPEC section 5.1, one case per row.
func TestStateRows(t *testing.T) {
	cases := []struct {
		name string
		run  func(w *world)
		kind domain.ItemKind
		want domain.Status
	}{
		{"detected issue is todo", func(w *world) { w.ok(w.svc.IssueSeen(ctx, 1, issue(1, false))) }, "issue", "todo"},
		{"detected PR is todo", func(w *world) { w.seePull(pull(5, "h1", false)) }, "pr", "todo"},
		{"auto processing", func(w *world) { w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true))) }, "issue", "in_progress"},
		{"auto processing of a PR", func(w *world) { w.seePull(pull(5, "h1", true)) }, "pr", "review"},
		{"process", func(w *world) {
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, false)))
			w.ok(w.svc.Process(ctx, w.item("issue").ID))
		}, "issue", "in_progress"},
		{"patch verified and PR opened", func(w *world) {
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			w.steps("plan", "implement")
		}, "issue", "review"},
		{"changes requested with rounds left", func(w *world) {
			w.verdict = changes
			w.toReview()
		}, "issue", "in_progress"},
		{"merged on GitHub", func(w *world) {
			w.toReview()
			p := pull(100, "c1", true)
			p.Merged = true
			w.seePull(p)
		}, "issue", "done"},
		{"merged by the harness", func(w *world) {
			w.store.project.AutoApproval = true
			w.toReview()
			w.reconcile()
			w.clock = w.clock.Add(domain.ChecksGrace)
			w.reconcile()
		}, "issue", "done"},
		{"rounds exhausted", func(w *world) {
			w.verdict = changes
			w.toReview()
			w.steps("implement", "review", "implement", "review")
		}, "issue", "needs_human"},
		{"unclear", func(w *world) {
			w.plan = `{"classification":"unclear","summary":"s","reply_draft":"which?","tasks":[]}`
			i := issue(1, true)
			i.Title, i.Body = "", ""
			w.ok(w.svc.IssueSeen(ctx, 1, i))
			w.steps("plan")
		}, "issue", "needs_human"},
		{"merge refused", func(w *world) {
			w.toReview()
			w.gh.faults["Merge"] = github.ErrMergeRefused
			if err := w.svc.Approve(ctx, w.item("issue").ID, "c1"); !errors.Is(err, domain.ErrConflict) {
				w.t.Fatal(err)
			}
		}, "issue", "needs_human"},
		{"retry issue", func(w *world) {
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			w.ok(w.svc.Cancel(ctx, w.item("issue").ID))
			w.ok(w.svc.Retry(ctx, w.item("issue").ID))
		}, "issue", "in_progress"},
		{"retry PR", func(w *world) {
			w.seePull(pull(5, "h1", true))
			w.ok(w.svc.Cancel(ctx, w.item("pr").ID))
			w.ok(w.svc.Retry(ctx, w.item("pr").ID))
		}, "pr", "review"},
		{"issue closed on GitHub", func(w *world) {
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			i := issue(1, true)
			i.State = "closed"
			w.ok(w.svc.IssueSeen(ctx, 1, i))
			w.ok(w.svc.IssueSeen(ctx, 1, i))
		}, "issue", "done"},
		{"PR closed on GitHub", func(w *world) {
			w.seePull(pull(5, "h1", true))
			p := pull(5, "h1", true)
			p.State = "closed"
			w.seePull(p)
			w.seePull(p)
		}, "pr", "done"},
		{"PR merged on GitHub", func(w *world) {
			w.seePull(pull(5, "h1", false))
			p := pull(5, "h1", false)
			p.Merged = true
			w.seePull(p)
		}, "pr", "done"},
		{"harness PR closed unmerged", func(w *world) {
			w.toReview()
			p := pull(100, "c1", true)
			p.State = "closed"
			w.seePull(p)
			w.seePull(p)
		}, "issue", "done"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			c.run(w)
			w.want(c.kind, c.want, "")
			if c.want == domain.StatusDone || c.want == domain.StatusNeedsHuman {
				if q := w.queued(); len(q) != 0 {
					t.Fatalf("still queued: %+v", q)
				}
			}
		})
	}
}

func TestDuoBugFlow(t *testing.T) {
	w := newWorld(t)
	it := w.toReview()
	agents := map[domain.TaskKind]uint{}
	for _, tk := range w.store.tasks {
		agents[tk.Kind] = tk.AgentID
	}
	if agents["plan"] != 1 || agents["implement"] != 2 || agents["review"] != 1 {
		t.Fatalf("agents = %v", agents)
	}
	if it.PRNumber != 100 || it.ReviewedSHA != "c1" || it.Branch != "antline/issue-1" || it.Type != "bug" {
		t.Fatalf("card = %+v", it)
	}
	if !w.gh.created[0].Draft || w.gh.did("MarkReady") != 1 || w.gh.did("Merge") != 0 {
		t.Fatalf("calls = %v", w.gh.calls)
	}
	for _, e := range w.store.events {
		if strings.Contains(string(e.Data), secret) {
			t.Fatal("secret stored in an event")
		}
	}
	for _, r := range w.store.runs {
		if r.State != domain.RunStateSucceeded || (len(r.Result.Checks) > 0 && strings.Contains(r.Result.Checks[0].Output, secret)) {
			t.Fatalf("run = %+v", r)
		}
	}
	// The same events again change nothing.
	saves, tasks := w.store.saves, len(w.store.tasks)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.seePull(pull(100, "c1", true))
	if len(w.store.items) != 1 || len(w.store.tasks) != tasks || w.store.saves != saves {
		t.Fatal("duplicate events changed state")
	}
}

func TestPlannedTasksRunInOrder(t *testing.T) {
	w := newWorld(t)
	w.plan = `{"classification":"feature","summary":"s","tasks":[{"title":"one","instructions":"i"},{"title":"two","instructions":"i"}]}`
	w.store.project.VerifyCommands = nil
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement")
	w.want("issue", "in_progress", "")
	if w.gh.did("CreatePull") != 0 {
		t.Fatal("PR opened before the last task")
	}
	w.steps("implement", "review")
	if len(w.mirrors.commits) != 2 || w.mirrors.commits[1].BaseSHA != "sha-antline/issue-1" || w.mirrors.commits[1].Message != "two" {
		t.Fatalf("commits = %+v", w.mirrors.commits)
	}
	if !strings.Contains(w.gh.created[0].Body, "unverified") || len(w.verify.requests) != 0 {
		t.Fatal("must be marked unverified")
	}
	// Unverified harness PRs are never merged automatically.
	w.gh.pulls[100] = pull(100, "c2", true)
	w.store.project.AutoApproval = true
	w.reconcile()
	w.want("issue", "needs_human", "verification")
}

func TestNoReviewerWaitsForHuman(t *testing.T) {
	w := newWorld(t)
	w.store.agents[0].Roles = []domain.AgentRole{domain.RoleOrchestrator}
	w.store.project.AutoApproval = true
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement")
	w.reconcile()
	w.want("issue", "review", "")
	if len(w.queued()) != 0 || w.gh.did("Merge") != 0 {
		t.Fatal("must wait for a human")
	}
	w.ok(w.svc.Approve(ctx, w.item("issue").ID, "c1"))
	w.want("issue", "done", "merged")
}

func TestInvalidOutputTwice(t *testing.T) {
	for _, kind := range []domain.TaskKind{"plan", "review"} {
		w := newWorld(t)
		w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
		if kind == "plan" {
			w.plan = "not json"
		} else {
			w.verdict = `{}`
			w.steps("plan", "implement")
		}
		w.steps(kind)
		_, err := w.step()
		if !errors.Is(err, errInvalidOutput) {
			t.Fatal(err)
		}
		w.want("issue", "needs_human", "invalid model output")
	}
}

func TestVerificationRetriesAtMostTwice(t *testing.T) {
	w := newWorld(t)
	w.checksExit = 1
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan", "implement", "implement")
	if _, err := w.step(); err == nil {
		t.Fatal("want error")
	}
	w.want("issue", "needs_human", "verification")
	last := w.agents.requests[len(w.agents.requests)-1]
	if len(w.verify.requests) != 3 || len(w.mirrors.commits) != 0 || string(w.agents.patches[2]) != "patch" ||
		!strings.Contains(last.Prompt, "go test (exit 1)") || strings.Contains(last.Prompt, secret) {
		t.Fatalf("verify=%d prompt=%q", len(w.verify.requests), last.Prompt)
	}
	// Retry grants a fresh budget.
	w.ok(w.svc.Retry(ctx, w.item("issue").ID))
	w.checksExit = 0
	w.steps("implement", "review")
}

func TestVerificationWithoutResultIsNotAPass(t *testing.T) {
	for name, res := range map[string]runner.JobResult{"timeout": {TimedOut: true}, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.verify.run = func(runner.JobRequest) (runner.JobResult, error) { return res, nil }
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			w.steps("plan", "implement")
			if len(w.mirrors.commits) != 0 {
				t.Fatal("committed")
			}
		})
	}
}

func TestExternalPR(t *testing.T) {
	for _, verdict := range []string{pass, changes} {
		w := newWorld(t)
		w.verdict = verdict
		w.store.project.AutoApproval = true // external stays off
		p := pull(5, "h1", false)
		p.Fork = true
		w.seePull(p)
		w.want("pr", "todo", "")
		w.ok(w.svc.Process(ctx, w.item("pr").ID))
		w.steps("review")
		w.clock = w.clock.Add(domain.ChecksGrace)
		w.reconcile()
		if verdict == pass {
			w.want("pr", "review", "")
		} else {
			w.want("pr", "needs_human", "requested changes")
		}
		// Fork: nothing from the repository runs, only the base is checked out.
		if len(w.verify.requests) != 0 || w.mirrors.bundled[0] != "sha-main" || len(w.mirrors.commits) != 0 {
			t.Fatalf("bundled %v", w.mirrors.bundled)
		}
		if w.gh.did("Review 5 h1 COMMENT") != 1 || w.gh.did("Merge") != 0 {
			t.Fatalf("calls = %v", w.gh.calls)
		}
	}
}

func TestNewCommitNeedsNewReview(t *testing.T) {
	w := newWorld(t)
	w.seePull(pull(5, "h1", true))
	w.steps("review")
	w.seePull(pull(5, "h2", true))
	w.want("pr", "review", "")
	if q := w.queued(); len(q) != 1 || q[0].HeadSHA != "h2" {
		t.Fatalf("queued = %+v", q)
	}
	// Force-push back reuses the review row of that commit.
	w.seePull(pull(5, "h1", true))
	if q := w.queued(); len(q) != 1 || q[0].HeadSHA != "h1" || len(w.store.tasks) != 2 {
		t.Fatalf("queued = %+v", q)
	}
	// Canceled by the user: a new commit does not restart it.
	w.ok(w.svc.Cancel(ctx, w.item("pr").ID))
	w.seePull(pull(5, "h3", true))
	w.want("pr", "needs_human", reasonCanceled)
}

func TestHarnessPRNewCommit(t *testing.T) {
	w := newWorld(t)
	w.toReview()
	w.seePull(pull(100, "h9", true))
	if q := w.queued(); len(q) != 1 || q[0].HeadSHA != "h9" || w.item("issue").ReviewedSHA == "h9" {
		t.Fatalf("queued = %+v", q)
	}
	w.steps("review")
	// A stale poll result of an older head changes nothing.
	w.gh.pulls[100] = pull(100, "h9", true)
	w.ok(w.svc.PullSeen(ctx, 1, pull(100, "c1", true)))
	if len(w.queued()) != 0 || w.item("issue").HeadSHA != "h9" {
		t.Fatal("stale poll applied")
	}
}

func TestReopen(t *testing.T) {
	w := newWorld(t)
	w.toReview()
	p := pull(100, "c1", true)
	p.Merged = true
	w.seePull(p)
	stale := issue(1, true)
	w.ok(w.svc.IssueSeen(ctx, 1, stale))
	w.want("issue", "done", "")
	stale.UpdatedAt = w.clock.Add(1)
	w.ok(w.svc.IssueSeen(ctx, 1, stale))
	it := w.item("issue")
	if it.Status != "in_progress" || it.PRNumber != 0 || it.Branch == "antline/issue-1" {
		t.Fatalf("card = %+v", it)
	}
	w.steps("plan", "implement", "review")

	w = newWorld(t)
	w.seePull(pull(5, "h1", true))
	closed := pull(5, "h1", true)
	closed.State = "closed"
	w.seePull(closed)
	again := pull(5, "h1", true)
	again.UpdatedAt = w.clock.Add(1)
	w.seePull(again)
	w.want("pr", "review", "")
}

func TestCancelWhileRunning(t *testing.T) {
	for _, mode := range []domain.JobMode{"read_only", "write"} {
		w := newWorld(t)
		w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
		if mode == "write" {
			w.steps("plan")
		}
		w.agents.run = func(runner.JobRequest) (runner.JobResult, error) {
			w.ok(w.svc.Cancel(ctx, w.item("issue").ID))
			return runner.JobResult{Canceled: true}, nil
		}
		_, err := w.step()
		w.ok(err)
		w.want("issue", "needs_human", reasonCanceled)
		for _, r := range w.store.runs {
			if r.State == domain.RunStateRunning || (r.Patch == nil && r.State == domain.RunStateSucceeded && mode == "write" && r.Result.Plan == nil) {
				t.Fatalf("run = %+v", r)
			}
		}
		if len(w.mirrors.commits) != 0 {
			t.Fatal("pushed after cancel")
		}
	}
}

// A job that finishes after the card was canceled changes nothing.
func TestLateResultIsDiscarded(t *testing.T) {
	for _, stage := range []string{"plan", "implement", "review"} {
		t.Run(stage, func(t *testing.T) {
			w := newWorld(t)
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			if stage != "plan" {
				w.steps("plan")
			}
			if stage == "review" {
				w.steps("implement")
			}
			inner := w.agents.run
			w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
				w.ok(w.svc.Cancel(ctx, w.item("issue").ID))
				return inner(r)
			}
			comments, commits := w.gh.did("Comment"), len(w.mirrors.commits)
			if _, err := w.step(); err != nil {
				t.Fatal(err)
			}
			w.want("issue", "needs_human", reasonCanceled)
			if w.gh.did("Comment") != comments || len(w.mirrors.commits) != commits || len(w.queued()) != 0 {
				t.Fatal("late result applied")
			}
		})
	}
}

func TestStaleTaskIsCanceled(t *testing.T) {
	w := newWorld(t)
	w.seePull(pull(5, "h1", true))
	tk := w.claim()
	tk.HeadSHA = "old"
	w.ok(w.svc.Execute(ctx, tk))
	if w.store.tasks[tk.ID].State != "canceled" || len(w.agents.requests) != 0 {
		t.Fatal("stale task ran")
	}
}

func TestImplementFailures(t *testing.T) {
	result := func(r runner.JobResult, err error) func(*world) {
		return func(w *world) {
			w.agents.run = func(runner.JobRequest) (runner.JobResult, error) { return r, err }
		}
	}
	cases := []struct {
		name   string
		break_ func(*world)
		reason string
	}{
		{"runner unreachable", result(runner.JobResult{}, boom), "agent run"},
		{"timeout", result(runner.JobResult{TimedOut: true}, nil), "timed out"},
		{"runner error", result(runner.JobResult{Error: "no disk"}, nil), "no disk"},
		{"exit code", result(runner.JobResult{ExitCode: 2}, nil), "code 2"},
		{"canceled by shutdown", result(runner.JobResult{Canceled: true}, nil), reasonCanceled},
		{"empty patch", result(runner.JobResult{}, nil), "empty"},
		{"secret in patch", func(w *world) {
			w.svc.patchLeaks = func(context.Context, io.Reader, string, []byte, *redact.Redactor) (bool, error) {
				return true, nil
			}
		}, "secret"},
		{"workflow change", func(w *world) {
			w.svc.validatePatch = func([]byte, int) error { return workspace.ErrWorkflowChange }
		}, "workflows"},
		{"token", func(w *world) { w.gh.faults["Token"] = boom }, "token"},
		{"fetch", func(w *world) { w.mirrors.faults["Fetch"] = boom }, "fetch"},
		{"resolve", func(w *world) { w.mirrors.faults["Resolve"] = boom }, "resolve"},
		{"bundle", func(w *world) { w.mirrors.faults["Bundle"] = boom }, "bundle"},
		{"events", func(w *world) { w.store.faults["AppendEvent"] = boom }, "store event"},
		{"no verify runner", func(w *world) { w.svc.Verify = nil }, "verify runner"},
		{"verify unreachable", func(w *world) {
			w.verify.run = func(runner.JobRequest) (runner.JobResult, error) { return runner.JobResult{}, boom }
		}, "verification"},
		{"verify error", func(w *world) {
			w.verify.run = func(runner.JobRequest) (runner.JobResult, error) { return runner.JobResult{Error: "x"}, nil }
		}, "failed to run"},
		{"verify canceled", func(w *world) {
			w.verify.run = func(runner.JobRequest) (runner.JobResult, error) { return runner.JobResult{Canceled: true}, nil }
		}, reasonCanceled},
		{"push rejected", func(w *world) { w.mirrors.faults["CommitPush"] = workspace.ErrPushRejected }, "rejected"},
		{"open PR", func(w *world) { w.gh.faults["CreatePull"] = boom }, "open pull request"},
		{"find PR", func(w *world) { w.gh.faults["FindPull"] = boom }, "open pull request"},
		{"lock", func(w *world) { w.store.faults["LockProject"] = boom }, "boom"},
		{"runs", func(w *world) { w.store.faults["Runs"] = boom }, "boom"},
		{"no agent", func(w *world) { w.store.agents = w.store.agents[:1] }, "no usable agent"},
		{"not connected", func(w *world) { w.store.conn = nil }, "not connected"},
		{"revoked", func(w *world) { w.gh.faults["Token"] = github.ErrRevoked }, "revoked"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			w.steps("plan")
			c.break_(w)
			_, _ = w.step()
			w.want("issue", "needs_human", c.reason)
			// Only this project loses access, not the whole connection.
			if c.name == "revoked" && (w.store.project.AccessError == "" || w.store.conn.Revoked) {
				t.Fatalf("access %q, connection revoked %v", w.store.project.AccessError, w.store.conn.Revoked)
			}
		})
	}
}

// A commit that was pushed is not made again: Retry only opens the PR.
func TestRetryAfterPullRequestFailure(t *testing.T) {
	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.steps("plan")
	w.gh.faults["CreatePull"] = boom
	if _, err := w.step(); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	delete(w.gh.faults, "CreatePull")
	w.ok(w.svc.Retry(ctx, w.item("issue").ID))
	runs := len(w.agents.requests)
	w.steps("implement")
	w.want("issue", "review", "")
	if len(w.agents.requests) != runs || len(w.mirrors.commits) != 1 {
		t.Fatal("work was repeated")
	}
}

func TestReviewFailures(t *testing.T) {
	cases := []struct {
		name, reason string
		external     bool
		break_       func(*world)
	}{
		{"mirror diff", "boom", false, func(w *world) { w.mirrors.faults["Diff"] = boom }},
		{"fetch", "fetch", false, func(w *world) { w.mirrors.faults["Fetch"] = boom }},
		{"huge diff", "too large", false, func(w *world) { w.mirrors.diff = make([]byte, domain.MaxPatchBytes+1) }},
		{"agent", "agent run", false, func(w *world) {
			w.agents.run = func(runner.JobRequest) (runner.JobResult, error) { return runner.JobResult{}, boom }
		}},
		{"comment", "post review", false, func(w *world) { w.gh.faults["Comment"] = boom }},
		{"mark ready", "post review", false, func(w *world) { w.gh.faults["MarkReady"] = boom }},
		{"PR diff", "diff", true, func(w *world) { w.gh.faults["Compare"] = boom }},
		{"PR fetch", "fetch", true, func(w *world) { w.mirrors.faults["Fetch"] = boom }},
		{"PR review", "post review", true, func(w *world) { w.gh.faults["Review"] = boom }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			kind := domain.ItemKindIssue
			if c.external {
				kind = domain.ItemKindPR
				w.seePull(pull(5, "h1", true))
			} else {
				w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
				w.steps("plan", "implement")
			}
			c.break_(w)
			_, _ = w.step()
			w.want(kind, "needs_human", c.reason)
		})
	}
}

func TestReviewOfMovedHeadIsDropped(t *testing.T) {
	w := newWorld(t)
	w.seePull(pull(5, "h1", true))
	w.gh.pulls[5] = pull(5, "h2", true)
	w.steps("review")
	w.want("pr", "review", "")
	if len(w.agents.requests) != 0 || len(w.queued()) != 0 {
		t.Fatal("reviewed a different head")
	}
}

func TestNonIsolatedCLI(t *testing.T) {
	w := newWorld(t)
	w.store.clis[0].Isolated = false
	w.store.project.AutoProcessFrom = domain.AutoProcessEveryone
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, false)))
	w.want("issue", "todo", "usable")
	w.ok(w.svc.IssueSeen(ctx, 1, issue(2, true)))
	if len(w.queued()) != 1 {
		t.Fatal("collaborators may use it")
	}
}

func TestCLINotReadyStaysQueued(t *testing.T) {
	w := newWorld(t)
	w.store.clis[0].Status = domain.CLIStateNotLoggedIn
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	w.want("issue", "in_progress", "")
	if len(w.queued()) != 1 {
		t.Fatal("want a queued task")
	}
}

func TestSinkErrors(t *testing.T) {
	for _, fault := range []string{"LockProject", "Project", "ItemByNumber", "ItemByPR", "Tx", "SaveItem", "Agents", "CLIs", "RunningByAgent", "Tasks", "Enqueue"} {
		t.Run(fault, func(t *testing.T) {
			w := newWorld(t)
			w.store.faults[fault] = boom
			ierr := w.svc.IssueSeen(ctx, 1, issue(1, true))
			perr := w.svc.PullSeen(ctx, 1, pull(5, "h1", true))
			if !errors.Is(errors.Join(ierr, perr), boom) {
				t.Fatalf("errors = %v, %v", ierr, perr)
			}
		})
	}
	w := newWorld(t)
	closed := issue(9, true)
	closed.State = "closed"
	w.ok(w.svc.IssueSeen(ctx, 1, closed))
	p := pull(8, "h", true)
	p.Merged = true
	w.seePull(p)
	if len(w.store.items) != 0 {
		t.Fatal("closed things never seen create no card")
	}
}

// A CLI sign-in makes the runner refuse jobs: the task waits for it.
func TestJobWaitsForSignIn(t *testing.T) {
	old := busyWait
	busyWait = time.Millisecond
	t.Cleanup(func() { busyWait = old })
	w := newWorld(t)
	w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
	inner, refused := w.agents.run, 0
	w.agents.run = func(r runner.JobRequest) (runner.JobResult, error) {
		if refused < 3 {
			refused++
			return runner.JobResult{}, fmt.Errorf("runner: %w", runner.ErrBusy)
		}
		return inner(r)
	}
	w.steps("plan")
	w.want("issue", "in_progress", "")
	if refused != 3 || len(w.store.runs) != 1 {
		t.Fatalf("refused %d, %d runs", refused, len(w.store.runs))
	}
}

// Stopping the worker while a task waits queues it again; cancel cancels it.
func TestWaitingJobIsStopped(t *testing.T) {
	for _, how := range []string{"shutdown", "cancel"} {
		t.Run(how, func(t *testing.T) {
			w := newWorld(t)
			w.ok(w.svc.IssueSeen(ctx, 1, issue(1, true)))
			old := busyWait
			busyWait = time.Millisecond
			t.Cleanup(func() { busyWait = old })
			running, stop := context.WithCancel(ctx)
			defer stop()
			w.agents.run = func(runner.JobRequest) (runner.JobResult, error) {
				if how == "shutdown" {
					stop()
				} else {
					w.ok(w.svc.Cancel(ctx, w.item("issue").ID))
				}
				return runner.JobResult{}, runner.ErrBusy
			}
			tk := w.claim()
			_ = w.svc.Execute(running, tk)
			if how == "cancel" {
				w.want("issue", "needs_human", reasonCanceled)
				return
			}
			w.want("issue", "in_progress", "")
			if got := w.store.tasks[tk.ID]; got.State != domain.TaskStateQueued || got.Attempt != tk.Attempt {
				t.Fatalf("%+v", got)
			}
		})
	}
}
