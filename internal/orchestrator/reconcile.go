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
)

func working(st domain.Status) bool {
	return st == domain.StatusInProgress || st == domain.StatusReview
}

// Reconcile is safe to repeat. One failing item does not stop the others.
func (s *service) Reconcile(ctx context.Context) error {
	errs := []error{s.expire(ctx)}
	projects, err := s.Store.Projects(ctx, 0)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("projects: %w", err))...)
	}
	for i := range projects {
		errs = append(errs, s.reconcileProject(ctx, &projects[i]))
	}
	return errors.Join(errs...)
}

// expire fails items whose worker stopped renewing. Nothing is replayed.
func (s *service) expire(ctx context.Context) error {
	return s.Store.Tx(ctx, func(tx repository.Store) error {
		tasks, err := tx.ExpireLeases(ctx, s.Now())
		if err != nil {
			return fmt.Errorf("expire leases: %w", err)
		}
		for _, t := range tasks {
			if t.CancelRequested {
				continue
			}
			it, err := tx.ItemForUpdate(ctx, t.ItemID)
			if err != nil {
				return err
			}
			if !working(it.Status) {
				continue
			}
			if err := s.needsHuman(ctx, tx, it, "the worker stopped during a run"); err != nil {
				return err
			}
			if err := tx.SaveItem(ctx, it); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *service) reconcileProject(ctx context.Context, p *domain.Project) error {
	items, err := s.Store.Items(ctx, 0, p.ID, time.Time{})
	if err != nil {
		return fmt.Errorf("items of project %d: %w", p.ID, err)
	}
	_, connErr := s.connection(ctx, p)
	disconnected := errors.Is(connErr, github.ErrRevoked) || errors.Is(connErr, domain.ErrNotConnected)
	if connErr != nil && !disconnected {
		return connErr
	}
	var errs []error
	for _, it := range items {
		if it.Status == domain.StatusTodo && !disconnected {
			errs = append(errs, s.startHeld(ctx, it.ID))
			continue
		}
		if !working(it.Status) {
			continue
		}
		if disconnected {
			errs = append(errs, s.mutate(ctx, it.ID,
				func(tx repository.Store, it *domain.Item, _ *domain.Project) error {
					if !working(it.Status) {
						return nil
					}
					return s.needsHuman(ctx, tx, it, connErr.Error())
				}))
			continue
		}
		errs = append(errs, s.reassign(ctx, it.ID))
		if it.Status == domain.StatusReview {
			errs = append(errs, s.queueReview(ctx, it.ID))
		}
		if it.Status == domain.StatusReview && (it.ReviewedSHA != "" || it.Kind == domain.ItemKindIssue) {
			errs = append(errs, s.pendingMerge(ctx, p.ID, it.ID))
		}
	}
	return errors.Join(errs...)
}

// startHeld starts a todo card that was waiting for a usable team.
func (s *service) startHeld(ctx context.Context, itemID uint) error {
	return s.mutate(ctx, itemID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		if it.Status != domain.StatusTodo || it.ManualColumnID != nil || p.SwitchedOff(it) || (!autoAllowed(p, it) && it.Reason != reasonNoTeam) {
			return nil
		}
		return s.start(ctx, tx, it, p)
	})
}

// queueReview queues the review a card is still missing, because no reviewer was
// eligible when it entered review.
func (s *service) queueReview(ctx context.Context, itemID uint) error {
	return s.mutate(ctx, itemID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		if it.Status != domain.StatusReview || it.PRNumber == 0 || it.ReviewedSHA == it.HeadSHA {
			return nil
		}
		tasks, err := tx.Tasks(ctx, it.ID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(tasks, func(t domain.Task) bool {
			return t.State == domain.TaskStateQueued || t.State == domain.TaskStateRunning ||
				(t.Kind == domain.TaskKindReview && t.HeadSHA == it.HeadSHA && t.State != domain.TaskStateCanceled)
		}) {
			return nil
		}
		tm, err := loadTeam(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		if _, ok, err := tm.forKind(ctx, tx, domain.TaskKindReview, it, tasks); err != nil || !ok {
			return err
		}
		return s.startReview(ctx, tx, it, p)
	})
}

// reassign moves queued tasks of deleted or disabled agents, which Claim never
// picks up.
func (s *service) reassign(ctx context.Context, itemID uint) error {
	return s.mutate(ctx, itemID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		tm, err := loadTeam(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		tasks, err := tx.Tasks(ctx, it.ID)
		if err != nil {
			return err
		}
		wrote, err := implementers(ctx, tx, tasks)
		if err != nil {
			return err
		}
		for i := range tasks {
			t := &tasks[i]
			usable := slices.ContainsFunc(tm.agents, func(a domain.Agent) bool {
				return a.ID == t.AgentID && a.Enabled && (t.Kind == domain.TaskKindImplement || a.CLI.HasReadOnly()) &&
					(t.Kind != domain.TaskKindReview || !wrote[a.ID])
			})
			if t.State != domain.TaskStateQueued || usable {
				continue
			}
			a, ok, err := tm.forKind(ctx, tx, t.Kind, it, tasks)
			if err != nil {
				return err
			}
			switch {
			case ok:
				t.AgentID = a.ID
			case t.Kind == domain.TaskKindReview:
				t.State = domain.TaskStateCanceled // the card waits for a human
			default:
				t.State = domain.TaskStateFailed
			}
			if err := tx.SaveTask(ctx, t); err != nil {
				return err
			}
			if t.State == domain.TaskStateFailed {
				return s.needsHuman(ctx, tx, it, "no agent is available for the queued "+string(t.Kind)+" task")
			}
		}
		return nil
	})
}

// pendingMerge applies the merge policy to a card that passed review, and
// looks for conflicts on a harness PR that waits for a human.
func (s *service) pendingMerge(ctx context.Context, projectID, itemID uint) error {
	p, unlock, err := s.lockedProject(ctx, projectID)
	if err != nil {
		return err
	}
	defer unlock()
	it, err := s.Store.Item(ctx, itemID)
	if err != nil {
		return err
	}
	harness := it.Kind == domain.ItemKindIssue
	auto := p.AutoApproval && (harness || p.AutoApprovalExternal) && it.ReviewedSHA != ""
	if it.Status != domain.StatusReview || it.PRNumber == 0 || (!harness && !auto) {
		return nil
	}
	tasks, err := s.Store.Tasks(ctx, it.ID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(tasks, func(t domain.Task) bool {
		return t.State == domain.TaskStateQueued || t.State == domain.TaskStateRunning
	}) {
		return nil
	}
	if auto {
		err = s.tryMerge(ctx, p, it, tasks)
	} else {
		err = s.checkConflicts(ctx, p, it)
	}
	return errors.Join(err, s.noteRevoked(ctx, p, err))
}

func (s *service) tryMerge(ctx context.Context, p *domain.Project, it *domain.Item, tasks []domain.Task) error {
	ref, err := s.connection(ctx, p)
	if err != nil {
		return err
	}
	pull, err := s.GitHub.Pull(ctx, ref, it.PRNumber)
	if err != nil {
		return fmt.Errorf("pull %d: %w", it.PRNumber, err)
	}
	if pull.Merged {
		return s.merged(ctx, p, it.ID, "merged on GitHub", 0)
	}
	if pull.State == stateClosed {
		return nil // PullSeen closes the card
	}
	if conflicting(p, it, pull) {
		return s.autoResolve(ctx, it)
	}
	in, since, err := s.mergeInput(ctx, ref, p, it, tasks, pull)
	if err != nil {
		return err
	}
	action, reason := EvaluateMerge(in)
	// update applies fn unless the card changed since it was read.
	update := func(fn func(repository.Store, *domain.Item, *domain.Project) error) error {
		return s.mutate(ctx, it.ID, func(tx repository.Store, cur *domain.Item, p *domain.Project) error {
			if cur.Status != domain.StatusReview || cur.HeadSHA != it.HeadSHA {
				return nil
			}
			return fn(tx, cur, p)
		})
	}
	stop := func(reason string) error {
		return update(func(tx repository.Store, cur *domain.Item, _ *domain.Project) error {
			return s.needsHuman(ctx, tx, cur, reason)
		})
	}
	review := func() error {
		cur, err := s.GitHub.Pull(ctx, ref, it.PRNumber)
		if err != nil {
			return fmt.Errorf("pull %d: %w", it.PRNumber, err)
		}
		return update(func(tx repository.Store, it *domain.Item, p *domain.Project) error {
			it.HeadSHA = cur.HeadSHA
			return s.startReview(ctx, tx, it, p)
		})
	}
	switch action {
	case MergeNeedsHuman:
		return stop(reason)
	case MergeReview:
		return review()
	case MergeWait, MergeAwaitHuman:
		return update(noteWait(action, reason, since))
	case MergeNow:
		// A cancel or send-back may have arrived while GitHub was queried.
		cur, err := s.Store.Item(ctx, it.ID)
		if err != nil || cur.Status != domain.StatusReview || cur.HeadSHA != it.HeadSHA {
			return err
		}
		// A retarget does not move the head, which is all the merge call pins.
		latest, err := s.GitHub.Pull(ctx, ref, it.PRNumber)
		if err != nil {
			return fmt.Errorf("pull %d: %w", it.PRNumber, err)
		}
		if rebased(cur, latest) {
			return review()
		}
		note := "Antline: review and checks passed for " + it.HeadSHA + ". Merging automatically."
		switch err := s.merge(ctx, ref, it, pull, note); {
		case errors.Is(err, github.ErrHeadMoved):
			return review()
		case conflictRefusal(err) && resolvable(p, it, pull):
			return s.autoResolve(ctx, it)
		case errors.Is(err, github.ErrMergeRefused):
			return stop(err.Error())
		case err != nil:
			return errors.Join(err, update(s.countMergeFailure(ctx, err)))
		}
		detail, err := s.mergeDetail(ctx, it, tasks, in.Checks)
		return errors.Join(err, s.merged(ctx, p, it.ID, detail, 0))
	}
	return nil
}

// noteWait records why a card stays in review, or since when it waits.
func noteWait(action MergeAction, reason string, since time.Time) apply {
	return func(_ repository.Store, it *domain.Item, _ *domain.Project) error {
		if action == MergeAwaitHuman {
			it.Reason = reason // the card stays in review and says why
		} else if it.ChecksWaitSince == nil {
			it.ChecksWaitSince = &since
		}
		return nil
	}
}

// countMergeFailure lets the next pass retry, a few times.
func (s *service) countMergeFailure(ctx context.Context, cause error) apply {
	return func(tx repository.Store, it *domain.Item, _ *domain.Project) error {
		if it.MergeAttempts++; it.MergeAttempts < domain.MaxMergeAttempts {
			return nil
		}
		return s.needsHuman(ctx, tx, it, "merging keeps failing: "+cause.Error())
	}
}

// mergeInput gathers what the policy looks at, and when waiting began.
func (s *service) mergeInput(ctx context.Context, ref github.Ref, p *domain.Project, it *domain.Item,
	tasks []domain.Task, pull github.Pull,
) (MergeInput, time.Time, error) {
	in := MergeInput{
		Harness: it.Kind == domain.ItemKindIssue, Fork: pull.Fork,
		AutoApproval: p.AutoApproval, AutoApprovalExternal: p.AutoApprovalExternal,
		HeadSHA: pull.HeadSHA, ReviewedSHA: it.ReviewedSHA, Mergeable: pull.Mergeable,
		DefaultBranch: p.DefaultBranch, BaseRef: pull.BaseRef, BaseSHA: pull.BaseSHA,
		ReviewedBaseRef: it.ReviewedBaseRef, ReviewedBaseSHA: it.ReviewedBaseSHA,
	}
	settings, err := s.Store.Settings(ctx, p.UserID)
	if err != nil {
		return in, time.Time{}, err
	}
	in.Paused = p.Paused || settings.Paused
	if in.Verified, err = verified(ctx, s.Store, it, tasks); err != nil {
		return in, time.Time{}, err
	}
	if in.Checks, err = s.GitHub.Checks(ctx, ref, pull.HeadSHA); err != nil {
		return in, time.Time{}, fmt.Errorf("checks: %w", err)
	}
	files, err := s.GitHub.PullFiles(ctx, ref, it.PRNumber)
	if err != nil {
		return in, time.Time{}, fmt.Errorf("files: %w", err)
	}
	in.TouchesWorkflows = slices.ContainsFunc(files, func(f string) bool {
		// Actions run inside the workflows, with their secrets.
		return strings.HasPrefix(f, ".github/workflows/") || strings.HasPrefix(f, ".github/actions/")
	})
	since := s.Now()
	if it.ChecksWaitSince != nil {
		since = *it.ChecksWaitSince
	}
	in.WaitedFor = s.Now().Sub(since)

	return in, since, nil
}

// mergeDetail is the log entry of an automatic merge.
func (s *service) mergeDetail(ctx context.Context, it *domain.Item, tasks []domain.Task,
	checks github.CheckSummary,
) (string, error) {
	detail := fmt.Sprintf("automatic merge of %s; %d checks passed", it.HeadSHA, checks.Total)
	for _, t := range tasks {
		if t.Kind != domain.TaskKindReview || t.HeadSHA != it.HeadSHA {
			continue
		}
		runs, err := s.Store.Runs(ctx, t.ID)
		if err != nil || len(runs) == 0 {
			return detail, err
		}
		r := runs[len(runs)-1]
		if r.Result.Verdict != nil {
			detail += fmt.Sprintf("; reviewer %s: %s", r.AgentSnapshot.Name, r.Result.Verdict.Verdict)
		}
	}
	return detail, nil
}
