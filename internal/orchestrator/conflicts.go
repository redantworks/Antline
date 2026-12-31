package orchestrator

import (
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
)

const (
	// conflictTitle marks the implement tasks that resolve conflicts.
	conflictTitle = "Resolve merge conflicts"

	reasonResolving  = "Antline is resolving merge conflicts"
	reasonUnresolved = "merge conflicts remain after 2 resolution attempts: resolve them on GitHub"

	maxResolutions = 2
	// conflictCheckEvery spaces the requests for a card that waits for a person.
	conflictCheckEvery = 5 * time.Minute

	resolveTask = "The default branch was merged into this branch and left conflict markers in the files " +
		"listed below. Resolve every conflict, keeping the intent of both sides, and remove all the markers. " +
		"Do not commit and do not touch .github/workflows or .github/actions."
	onlyConflicted = " Change no other file."
	fixChecks      = " Change other files only as far as the failed verification needs it."
)

// conflictCheck is when GitHub last answered about a head.
type conflictCheck struct {
	head string
	at   time.Time
}

// The states a card may be in for each caller of queueResolution. Only Retry
// resumes a canceled card.
func whileInReview(it *domain.Item) bool { return it.Status == domain.StatusReview }

func onApproval(it *domain.Item) bool {
	return whileInReview(it) || it.Status == domain.StatusNeedsHuman && it.Reason != reasonCanceled
}

func onRetry(it *domain.Item) bool { return it.Status == domain.StatusNeedsHuman }

func isResolution(t domain.Task) bool {
	return t.Kind == domain.TaskKindImplement && t.Title == conflictTitle
}

func resolving(tasks []domain.Task) bool {
	return slices.ContainsFunc(tasks, func(t domain.Task) bool {
		return isResolution(t) && (t.State == domain.TaskStateQueued || t.State == domain.TaskStateRunning)
	})
}

// resolvable reports a pull request whose conflicts Antline may resolve: its
// own, against the default branch.
func resolvable(p *domain.Project, it *domain.Item, pull github.Pull) bool {
	return it.Kind == domain.ItemKindIssue && it.PRNumber != 0 && !pull.Fork && pull.BaseRef == p.DefaultBranch
}

// conflicting reports that GitHub cannot merge the card's current head.
func conflicting(p *domain.Project, it *domain.Item, pull github.Pull) bool {
	return resolvable(p, it, pull) && !pull.Merged && pull.State != stateClosed &&
		pull.HeadSHA == it.HeadSHA && pull.Mergeable != nil && !*pull.Mergeable
}

// conflictRefusal is GitHub refusing a merge before it reports the conflict.
func conflictRefusal(err error) bool {
	return errors.Is(err, github.ErrMergeRefused) && strings.Contains(err.Error(), "merge conflicts")
}

// queueResolution queues one attempt to resolve the conflicts of head, unless
// one is waiting already. allowed is asked about the card as locked. After the
// last attempt the card needs a human.
func (s *service) queueResolution(ctx context.Context, itemID uint, head string, userID uint,
	allowed func(*domain.Item) bool,
) error {
	var outcome error
	err := s.mutate(ctx, itemID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		tasks, err := tx.Tasks(ctx, it.ID)
		if err != nil {
			return err
		}
		switch {
		case it.Status == domain.StatusInProgress && resolving(tasks):
			return nil
		case it.HeadSHA != head || !allowed(it):
			outcome = domain.ErrConflict // the card moved on
			return nil
		case slices.ContainsFunc(tasks, func(t domain.Task) bool { return t.State == domain.TaskStateRunning }):
			outcome = fmt.Errorf("the canceled job is still stopping: %w", domain.ErrInvalidState)
			return nil
		}
		attempts := 0
		for _, t := range tasks {
			if isResolution(t) {
				attempts++
			}
		}
		if attempts >= maxResolutions {
			outcome = domain.ErrUnresolvedConflicts
			return s.needsHuman(ctx, tx, it, reasonUnresolved)
		}
		if err := tx.CancelTasks(ctx, it.ID); err != nil {
			return err
		}
		it.ReviewedSHA, it.ChecksWaitSince, it.MergeAttempts = "", nil, 0
		if err := s.enqueueImplement(ctx, tx, it, p, nextSeq(tasks), conflictTitle, ""); err != nil {
			return err
		}
		if it.Status != domain.StatusInProgress {
			outcome = domain.ErrInvalidState // no implementer; the card says so
			return nil
		}
		setStatus(it, domain.StatusInProgress, reasonResolving)
		return audit(ctx, tx, p, it, "resolve_conflicts", head, userID, 0)
	})
	return errors.Join(err, outcome)
}

// autoResolve is queueResolution for reconcile, where a card that moved on or
// ran out of attempts is not a failure: the card itself says what happens.
func (s *service) autoResolve(ctx context.Context, it *domain.Item) error {
	err := s.queueResolution(ctx, it.ID, it.HeadSHA, 0, whileInReview)
	if errors.Is(err, domain.ErrUnresolvedConflicts) || errors.Is(err, domain.ErrConflict) {
		return nil
	}
	return err
}

// checkConflicts asks GitHub about a card that is not merged automatically,
// not on every pass: the API has a rate limit.
func (s *service) checkConflicts(ctx context.Context, p *domain.Project, it *domain.Item) error {
	if last, ok := s.conflictChecks.Load(it.ID); ok {
		if c := last.(conflictCheck); c.head == it.HeadSHA && s.Now().Sub(c.at) < conflictCheckEvery {
			return nil
		}
	}
	ref, err := s.connection(ctx, p)
	if err != nil {
		return err
	}
	pull, err := s.GitHub.Pull(ctx, ref, it.PRNumber)
	// Without an answer on mergeability yet, the next pass asks again.
	if err != nil || pull.Mergeable != nil {
		s.conflictChecks.Store(it.ID, conflictCheck{it.HeadSHA, s.Now()})
	}
	if err != nil {
		return fmt.Errorf("pull %d: %w", it.PRNumber, err)
	}
	if !conflicting(p, it, pull) {
		return nil
	}
	return s.autoResolve(ctx, it)
}

// retryConflicts handles Retry on a stopped card whose pull request conflicts.
func (s *service) retryConflicts(ctx context.Context, itemID uint) (bool, error) {
	it, err := s.Store.Item(ctx, itemID)
	if err != nil {
		return false, err
	}
	if it.Status != domain.StatusNeedsHuman || it.Kind != domain.ItemKindIssue || it.PRNumber == 0 {
		return false, nil
	}
	p, unlock, err := s.lockedProject(ctx, it.ProjectID)
	if err != nil {
		return false, err
	}
	defer unlock()
	ref, err := s.connection(ctx, p)
	if err != nil {
		return false, err
	}
	pull, err := s.GitHub.Pull(ctx, ref, it.PRNumber)
	if err != nil {
		return false, errors.Join(fmt.Errorf("pull %d: %w", it.PRNumber, err), s.noteRevoked(ctx, p, err))
	}
	// A push made while the card was in progress was not taken over, and is
	// not reported again: the old head must not be reviewed.
	moved := resolvable(p, it, pull) && !pull.Merged && pull.State != stateClosed && pull.HeadSHA != it.HeadSHA
	if moved {
		err = s.mutate(ctx, it.ID, func(_ repository.Store, cur *domain.Item, _ *domain.Project) error {
			if onRetry(cur) {
				cur.HeadSHA, cur.ReviewedSHA = pull.HeadSHA, ""
			}
			return nil
		})
		if err != nil {
			return false, err
		}
		it.HeadSHA = pull.HeadSHA
	}
	if !conflicting(p, it, pull) {
		return false, nil
	}
	err = s.queueResolution(ctx, it.ID, it.HeadSHA, p.UserID, onRetry)
	if errors.Is(err, domain.ErrUnresolvedConflicts) {
		err = nil // the card now says so
	}
	return true, err
}

// stillResolvable re-checks, when the task runs and again before it pushes,
// what was true when it was queued.
func (s *service) stillResolvable(ctx context.Context, j *job) error {
	stop, err := s.canceled(ctx, j.task)
	if err != nil {
		return err
	}
	if stop {
		return errJobCanceled
	}
	pull, err := s.GitHub.Pull(ctx, j.ref, j.item.PRNumber)
	if err != nil {
		return fmt.Errorf("pull %d: %w", j.item.PRNumber, err)
	}
	if pull.Merged || pull.State == stateClosed || !resolvable(j.proj, j.item, pull) {
		return fmt.Errorf("conflicts not resolved: the pull request is no longer open against %s "+
			"from this repository", j.proj.DefaultBranch)
	}
	return nil
}

// onlyTouches rejects a patch that changes files outside allowed.
func (s *service) onlyTouches(patch []byte, allowed []string) error {
	files, err := s.patchFiles(patch)
	if err != nil {
		return err
	}
	other := slices.DeleteFunc(files, func(f string) bool { return slices.Contains(allowed, f) })
	if len(other) > 0 {
		return fmt.Errorf("the conflict resolution changed files without a conflict (%s): resolve on GitHub",
			strings.Join(other, ", "))
	}
	return nil
}

// resolve merges the default branch into the pull request head, lets the agent
// remove the conflict markers, then verifies and pushes the merge commit.
func (s *service) resolve(ctx context.Context, j *job) error {
	if err := s.stillResolvable(ctx, j); err != nil {
		return s.abort(ctx, j, err)
	}
	head, err := s.fetch(ctx, j, j.item.Branch)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	main, err := s.fetch(ctx, j, j.proj.DefaultBranch)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	base, conflicted, err := s.Mirrors.Merge(ctx, j.proj.ID, head, main)
	if err != nil {
		return s.abort(ctx, j, fmt.Errorf("merge %s: %w", j.proj.DefaultBranch, err))
	}
	j.mergeParents = []string{head, main}
	if len(conflicted) == 0 {
		// A clean merge needs no agent, but a run to hold the verification.
		run := &domain.Run{
			TaskID: j.task.ID, State: domain.RunStateRunning,
			AgentSnapshot: domain.AgentSnapshot{Name: "Antline"},
		}
		if err := s.Store.SaveRun(ctx, run); err != nil {
			return s.abort(ctx, j, fmt.Errorf("save run: %w", err))
		}
		j.run = run
		return s.verifyAndPush(ctx, j, base, false)
	}
	prev, err := s.previous(ctx, j.task.ID)
	if err != nil {
		return s.abort(ctx, j, err)
	}
	data := append(itemData(j.item), [2]string{"conflicted files", strings.Join(conflicted, "\n")})
	task := resolveTask + onlyConflicted
	if prev != nil {
		task = resolveTask + fixChecks
		// Its patch is not carried: the merge it applied to may be gone.
		data = append(data, [2]string{"failed verification to fix", failures(prev.Result.Checks)})
	}
	res, err := s.runAgent(ctx, j, base, nil, runner.JobRequest{
		Mode: domain.JobModeWrite, Prompt: prompt(j.agent, task, data...),
	})
	if err != nil {
		return s.abort(ctx, j, err)
	}
	if err := s.checkPatch(ctx, j, base, res.Patch, conflicted); err != nil {
		return s.abort(ctx, j, err)
	}
	if prev == nil {
		if err := s.onlyTouches(res.Patch, conflicted); err != nil {
			return s.abort(ctx, j, err)
		}
	}
	return s.verifyAndPush(ctx, j, base, true)
}
