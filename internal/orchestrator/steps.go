package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/workspace"
)

const maxTitle = 200

var errSecret = errors.New("the patch contains a secret")

// plan asks the orchestrator agent to classify and split the issue.
func (s *service) plan(ctx context.Context, j *job) error {
	sha, err := s.fetch(ctx, j, j.proj.DefaultBranch)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	res, err := s.runAgent(ctx, j, sha, nil, runner.JobRequest{
		Mode: domain.JobModeReadOnly, Schema: []byte(planSchema),
		Prompt: prompt(j.agent, planTask, itemData(j.item)...),
	})
	if err != nil {
		return s.abort(ctx, j, err)
	}
	plan, err := ParsePlan(output(res))
	if err != nil {
		return s.retryOutput(ctx, j, err)
	}
	// Only the harness may name a task a conflict resolution.
	for i := range plan.Tasks {
		if plan.Tasks[i].Title == conflictTitle {
			plan.Tasks[i].Title = "Planned: " + conflictTitle
		}
	}
	j.run.Result.Plan = &plan
	return s.finish(ctx, j, domain.TaskStateSucceeded,
		func(tx repository.Store, it *domain.Item, p *domain.Project) error {
			it.Type, it.ReplyDraft = plan.Classification, plan.ReplyDraft
			if len(plan.Tasks) == 0 {
				return s.needsHuman(ctx, tx, it, "the issue is classified as "+string(plan.Classification))
			}
			if it.Branch == "" {
				it.Branch = fmt.Sprintf("antline/issue-%d", it.Number)
			}
			t := plan.Tasks[0]
			return s.enqueueImplement(ctx, tx, it, p, j.task.Seq+1, t.Title, t.Instructions)
		})
}

// currentPlan is the latest accepted plan and the Seq of its task.
func (s *service) currentPlan(ctx context.Context, itemID uint) (domain.Plan, int, error) {
	tasks, err := s.Store.Tasks(ctx, itemID)
	if err != nil {
		return domain.Plan{}, 0, err
	}
	var last *domain.Task
	for i := range tasks {
		if tasks[i].Kind == domain.TaskKindPlan && (last == nil || tasks[i].ID > last.ID) {
			last = &tasks[i]
		}
	}
	if last == nil {
		return domain.Plan{}, 0, errors.New("the item has no plan")
	}
	runs, err := s.Store.Runs(ctx, last.ID)
	if err != nil {
		return domain.Plan{}, 0, err
	}
	for _, r := range slices.Backward(runs) {
		if r.Result.Plan != nil {
			return *r.Result.Plan, last.Seq, nil
		}
	}
	return domain.Plan{}, 0, errors.New("the item has no plan")
}

// previous returns the last run of the task if its verification failed, so the
// next attempt continues from that work.
func (s *service) previous(ctx context.Context, taskID uint) (*domain.Run, error) {
	runs, err := s.Store.Runs(ctx, taskID)
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	if r := runs[len(runs)-1]; !passed(r.Result.Checks) {
		return &r, nil
	}
	return nil, nil
}

// implement writes, verifies, commits, and pushes one task. A task that already
// has a commit only needs its pull request.
func (s *service) implement(ctx context.Context, j *job) error {
	if j.task.HeadSHA != "" {
		unlock, err := s.Store.LockProject(ctx, j.proj.ID)
		if err != nil {
			return s.abort(ctx, j, err)
		}
		defer unlock()
		return s.deliver(ctx, j)
	}
	if isResolution(*j.task) && j.item.PRNumber != 0 {
		return s.resolve(ctx, j)
	}
	ref := j.proj.DefaultBranch
	if j.item.HeadSHA != "" {
		ref = j.item.Branch
	}
	base, err := s.fetch(ctx, j, ref)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	prev, err := s.previous(ctx, j.task.ID)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	data := append(itemData(j.item), [2]string{"task", j.task.Title + "\n" + j.task.Instructions})
	var carry []byte
	if prev != nil {
		carry = prev.Patch
		data = append(data, [2]string{"failed verification to fix", failures(prev.Result.Checks)})
	}
	res, err := s.runAgent(ctx, j, base, carry, runner.JobRequest{
		Mode: domain.JobModeWrite, Prompt: prompt(j.agent, implementTask, data...),
	})
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if err := s.checkPatch(ctx, j, base, res.Patch, nil); err != nil {
		if errors.Is(err, workspace.ErrEmptyPatch) {
			return s.closePlan(ctx, j, err)
		}
		return s.abort(ctx, j, err)
	}
	return s.verifyAndPush(ctx, j, base, true)
}

// closePlan accepts an empty patch from the last planned task, which may only
// check what earlier tasks of the plan pushed. Anywhere else the task has failed.
func (s *service) closePlan(ctx context.Context, j *job, empty error) error {
	ok, err := s.onlyChecks(ctx, j)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if !ok {
		return s.abort(ctx, j, empty)
	}
	unlock, err := s.Store.LockProject(ctx, j.proj.ID)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	defer unlock()
	stop, err := s.canceled(ctx, j.task)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if stop {
		return s.abort(ctx, j, errJobCanceled)
	}
	// Saved first: after a restart the task is delivered without the agent.
	j.task.HeadSHA = j.item.HeadSHA
	err = s.mutate(context.WithoutCancel(ctx), j.item.ID,
		func(tx repository.Store, _ *domain.Item, _ *domain.Project) error {
			return tx.SaveTask(ctx, j.task)
		})
	if err != nil {
		return s.abort(ctx, j, err)
	}
	return s.deliver(ctx, j)
}

// onlyChecks reports whether the task is the last of its plan, never failed
// verification, and follows a task that pushed the current head.
func (s *service) onlyChecks(ctx context.Context, j *job) (bool, error) {
	if j.item.PRNumber != 0 || j.item.HeadSHA == "" {
		return false, nil
	}
	plan, planSeq, err := s.currentPlan(ctx, j.item.ID)
	if err != nil || j.task.Seq-planSeq != len(plan.Tasks) {
		return false, err
	}
	runs, err := s.Store.Runs(ctx, j.task.ID)
	if err != nil || slices.ContainsFunc(runs, func(r domain.Run) bool { return !passed(r.Result.Checks) }) {
		return false, err
	}
	tasks, err := s.Store.Tasks(ctx, j.item.ID)
	return slices.ContainsFunc(tasks, func(t domain.Task) bool {
		return t.Seq > planSeq && t.Seq < j.task.Seq && t.HeadSHA == j.item.HeadSHA
	}), err
}

func failures(checks []domain.CheckResult) string {
	var out strings.Builder
	for _, c := range checks {
		if c.ExitCode != 0 {
			fmt.Fprintf(&out, "$ %s (exit %d)\n%s\n", c.Command, c.ExitCode, c.Output)
		}
	}
	return out.String()
}

// checkPatch vets what the agent changed on base and records it on the run.
// conflicted lists the files of a merge that must be free of markers again.
func (s *service) checkPatch(ctx context.Context, j *job, base string, patch []byte, conflicted []string) error {
	if err := s.validatePatch(patch, domain.MaxPatchBytes); err != nil {
		return err
	}
	// Secrets are judged on the resulting files and names, against what the
	// changed files held: the patch text hides what a binary file holds, and
	// shows an edited line with a sample credential as new.
	bundle, err := s.bundle(ctx, j, base)
	if err != nil {
		return err
	}
	if len(conflicted) > 0 {
		left, err := s.leftoverMarkers(ctx, bytes.NewReader(bundle), base, patch, conflicted)
		if err != nil {
			return fmt.Errorf("conflict marker check: %w", err)
		}
		if len(left) > 0 {
			return fmt.Errorf("conflict markers are left in %s (a line of only = signs that belongs "+
				"to the file also counts): resolve on GitHub", strings.Join(left, ", "))
		}
	}
	leaked, err := s.patchLeaks(ctx, bytes.NewReader(bundle), base, patch, s.Redact)
	if err != nil {
		return fmt.Errorf("secret scan: %w", err)
	}
	if leaked {
		return errSecret
	}
	j.run.Patch = patch
	return nil
}

// verifyAndPush runs the project's commands on the run's patch, then commits
// it. retry queues another agent attempt when they fail.
func (s *service) verifyAndPush(ctx context.Context, j *job, base string, retry bool) error {
	if len(j.proj.VerifyCommands) > 0 {
		checks, err := s.verify(ctx, j, base, j.run.Patch)
		if err != nil {
			return s.abort(ctx, j, err)
		}
		j.run.Result.Checks = checks
		if !passed(checks) {
			if !retry || j.task.Attempt > domain.MaxVerifyRetries {
				return s.abort(ctx, j, errors.New("verification still fails after retries"))
			}
			j.run.State = domain.RunStateFailed
			return s.finish(ctx, j, domain.TaskStateQueued, nil)
		}
	}
	return s.push(ctx, j, base)
}

// verify runs the project's commands on the patch in the verify runner.
func (s *service) verify(ctx context.Context, j *job, base string, patch []byte) ([]domain.CheckResult, error) {
	if s.Verify == nil {
		return nil, fmt.Errorf("no verify runner: %w", domain.ErrUnavailable)
	}
	bundle, err := s.bundle(ctx, j, base)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, domain.VerifyTimeout+writeTimeout)
	defer cancel()
	res, err := s.Verify.Run(ctx, runner.JobRequest{
		ID: fmt.Sprintf("run-%d", j.run.ID), Kind: "verify", BaseSHA: base,
		Commands: j.proj.VerifyCommands, TimeoutSeconds: int(domain.VerifyTimeout / time.Second),
	}, runner.JobFiles{Bundle: bytes.NewReader(bundle), Patch: patch}, func(domain.Event) {})
	switch {
	case err != nil:
		return nil, fmt.Errorf("verification: %w", err)
	case res.Canceled:
		return nil, errJobCanceled
	case res.Error != "":
		return nil, errors.New("verification failed to run: " + s.redacted(res.Error, maxReason))
	}
	checks := res.Checks
	for i := range checks {
		checks[i].Command = string(s.Redact.Bytes([]byte(checks[i].Command)))
		checks[i].Output = string(s.Redact.Bytes([]byte(checks[i].Output)))
	}
	// A timeout or an empty report must never count as a pass.
	if res.TimedOut || len(checks) == 0 {
		checks = append(checks, domain.CheckResult{
			Command: "verification", ExitCode: -1, Output: "timed out or reported no result",
		})
	}
	return checks, nil
}

// canceled reports whether the running task was told to stop.
func (s *service) canceled(ctx context.Context, t *domain.Task) (bool, error) {
	tasks, err := s.Store.Tasks(ctx, t.ItemID)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(tasks, func(x domain.Task) bool { return x.ID == t.ID })
	return i < 0 || tasks[i].State != domain.TaskStateRunning || tasks[i].CancelRequested, nil
}

// push commits the patch and records the commit before anything else can fail.
func (s *service) push(ctx context.Context, j *job, base string) error {
	unlock, err := s.Store.LockProject(ctx, j.proj.ID)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	defer unlock()
	stop, err := s.canceled(ctx, j.task)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if stop {
		return s.abort(ctx, j, errJobCanceled)
	}
	// The pull request may have been closed or retargeted during the run.
	if len(j.mergeParents) > 0 {
		if err := s.stillResolvable(ctx, j); err != nil {
			return s.abort(ctx, j, err)
		}
	}
	repo, err := s.repo(ctx, j)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	sha, err := s.Mirrors.CommitPush(ctx, repo, workspace.CommitRequest{
		BaseSHA: base, Branch: j.item.Branch, Patch: j.run.Patch, MergeParents: j.mergeParents,
		Message:    s.redacted(j.task.Title, maxTitle),
		AuthorName: "Antline", AuthorEmail: "antline@users.noreply.github.com",
	})
	if err != nil {
		return s.abort(ctx, j, fmt.Errorf("push: %w", err))
	}
	j.task.HeadSHA = sha
	err = s.mutate(context.WithoutCancel(ctx), j.item.ID,
		func(tx repository.Store, it *domain.Item, _ *domain.Project) error {
			it.HeadSHA = sha
			return tx.SaveTask(ctx, j.task)
		})
	if err != nil {
		return s.abort(ctx, j, err)
	}
	j.item.HeadSHA = sha
	return s.deliver(ctx, j)
}

// deliver queues the next planned task, or opens the pull request and starts
// the review. The caller holds the project lock.
func (s *service) deliver(ctx context.Context, j *job) error {
	plan, planSeq, err := s.currentPlan(ctx, j.item.ID)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if done := j.task.Seq - planSeq; j.item.PRNumber == 0 && done < len(plan.Tasks) {
		next := plan.Tasks[done]
		return s.finish(ctx, j, domain.TaskStateSucceeded,
			func(tx repository.Store, it *domain.Item, p *domain.Project) error {
				return s.enqueueImplement(ctx, tx, it, p, j.task.Seq+1, next.Title, next.Instructions)
			})
	}
	pr := j.item.PRNumber
	if pr == 0 {
		if pr, err = s.openPull(ctx, j, plan); err != nil {
			return s.abort(ctx, j, err)
		}
		// Recorded at once: a cancel meanwhile must not orphan the pull request.
		err = s.mutate(context.WithoutCancel(ctx), j.item.ID,
			func(_ repository.Store, it *domain.Item, _ *domain.Project) error {
				it.PRNumber = pr
				return nil
			})
		if err != nil {
			return s.abort(ctx, j, err)
		}
	}
	return s.finish(ctx, j, domain.TaskStateSucceeded,
		func(tx repository.Store, it *domain.Item, p *domain.Project) error {
			it.PRNumber = pr
			return s.startReview(ctx, tx, it, p)
		})
}

func (s *service) openPull(ctx context.Context, j *job, plan domain.Plan) (int, error) {
	pull, err := s.GitHub.FindPull(ctx, j.ref, j.item.Branch)
	if errors.Is(err, domain.ErrNotFound) {
		status := "Verification: passed."
		if len(j.proj.VerifyCommands) == 0 {
			status = "Verification: **unverified**, no commands are configured."
		}
		pull, err = s.GitHub.CreatePull(ctx, j.ref, github.NewPull{
			Title: s.redacted(j.item.Snapshot.Title, maxTitle),
			Body:  s.redacted(fmt.Sprintf("For #%d.\n\n%s\n\n%s", j.item.Number, plan.Summary, status), maxBody),
			Head:  j.item.Branch, Base: j.proj.DefaultBranch, Draft: true,
		})
	}
	if err != nil {
		return 0, fmt.Errorf("open pull request: %w", err)
	}
	return pull.Number, nil
}

// reviewSource returns the commit to check out and the diff to judge, and notes
// the base on j. Both diffs are of explicit commits, so a head that moves and
// moves back cannot swap the content. An external head is never checked out.
func (s *service) reviewSource(ctx context.Context, j *job) (sha string, diff []byte, err error) {
	pull, err := s.GitHub.Pull(ctx, j.ref, j.item.PRNumber)
	if err != nil {
		return "", nil, fmt.Errorf("pull %d: %w", j.item.PRNumber, err)
	}
	j.baseRef, j.baseSHA = pull.BaseRef, pull.BaseSHA
	ref := pull.BaseRef
	if ref == "" {
		ref = j.proj.DefaultBranch
	}
	harness := j.item.Kind == domain.ItemKindIssue
	if !harness && pull.HeadSHA != j.task.HeadSHA {
		return "", nil, github.ErrHeadMoved
	}
	base, err := s.fetch(ctx, j, ref)
	if err != nil {
		return "", nil, err
	}
	if harness {
		if _, err := s.fetch(ctx, j, j.item.Branch); err != nil {
			return "", nil, err
		}
		diff, err = s.Mirrors.Diff(ctx, j.proj.ID, base, j.task.HeadSHA)
		return j.task.HeadSHA, diff, err
	}
	if diff, err = s.GitHub.Compare(ctx, j.ref, pull.BaseSHA, j.task.HeadSHA); err != nil {
		return "", nil, fmt.Errorf("diff: %w", err)
	}
	return base, diff, nil
}

// review asks a reviewer for a verdict on the task's head.
func (s *service) review(ctx context.Context, j *job) error {
	sha, diff, err := s.reviewSource(ctx, j)
	if errors.Is(err, github.ErrHeadMoved) {
		return s.finish(ctx, j, domain.TaskStateCanceled, nil) // the next poll queues the new head
	}
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if len(diff) > domain.MaxPatchBytes {
		return s.abort(ctx, j, errors.New("the diff is too large to review"))
	}
	data := append(itemData(j.item), [2]string{"diff", string(diff)})
	res, err := s.runAgent(ctx, j, sha, nil, runner.JobRequest{
		Mode: domain.JobModeReadOnly, Schema: []byte(verdictSchema),
		Prompt: prompt(j.agent, reviewTask, data...),
	})
	if err != nil {
		return s.abort(ctx, j, err)
	}
	v, err := ParseVerdict(output(res))
	if err != nil {
		return s.retryOutput(ctx, j, err)
	}
	j.run.Result.Verdict = &v
	stop, err := s.canceled(ctx, j.task)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if !stop {
		if err := s.publish(ctx, j, v); err != nil {
			return s.abort(ctx, j, fmt.Errorf("post review: %w", err))
		}
	}
	return s.finish(ctx, j, domain.TaskStateSucceeded, s.judge(ctx, j, v))
}

// publish posts the verdict and, for a passing harness PR, marks it ready.
func (s *service) publish(ctx context.Context, j *job, v domain.Verdict) error {
	body := s.redacted("Antline review: "+v.Verdict+"\n\n"+reviewText(v), maxBody)
	if j.item.Kind == domain.ItemKindPR {
		return s.GitHub.Review(ctx, j.ref, j.item.PRNumber, j.task.HeadSHA, "COMMENT", body)
	}
	if err := s.GitHub.Comment(ctx, j.ref, j.item.PRNumber, body); err != nil {
		return err
	}
	if v.Verdict != verdictPass {
		return nil
	}
	pull, err := s.GitHub.Pull(ctx, j.ref, j.item.PRNumber)
	if err != nil || !pull.Draft {
		return err
	}
	return s.GitHub.MarkReady(ctx, j.ref, pull.NodeID)
}

// judge is the transition of a verdict.
func (s *service) judge(ctx context.Context, j *job, v domain.Verdict) apply {
	return func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		if it.HeadSHA != j.task.HeadSHA {
			return nil // a newer head has its own review
		}
		switch {
		case v.Verdict == verdictPass:
			it.ReviewedSHA, it.ChecksWaitSince = it.HeadSHA, nil
			it.ReviewedBaseRef, it.ReviewedBaseSHA = j.baseRef, j.baseSHA
			return nil
		case it.Kind == domain.ItemKindPR:
			return s.needsHuman(ctx, tx, it, "the review requested changes")
		case it.ReviewRounds >= domain.MaxReviewRounds:
			return s.needsHuman(ctx, tx, it, "review rounds are exhausted")
		}
		it.ReviewRounds++
		tasks, err := tx.Tasks(ctx, it.ID)
		if err != nil {
			return err
		}
		return s.enqueueImplement(ctx, tx, it, p, nextSeq(tasks), "Address review", reviewText(v))
	}
}
