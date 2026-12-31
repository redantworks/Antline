package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/repository"
)

// action runs a user action and records it when the item is in one of from.
func (s *service) action(ctx context.Context, itemID uint, name string, from []domain.Status,
	fn func(repository.Store, *domain.Item, *domain.Project) error,
) error {
	return s.mutate(ctx, itemID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		if !slices.Contains(from, it.Status) {
			return domain.ErrInvalidState
		}
		if err := fn(tx, it, p); err != nil {
			return err
		}
		return audit(ctx, tx, p, it, name, "", p.UserID, 0)
	})
}

func (s *service) Process(ctx context.Context, itemID uint) error {
	return s.action(ctx, itemID, "process", []domain.Status{domain.StatusTodo},
		func(tx repository.Store, it *domain.Item, p *domain.Project) error {
			return s.start(ctx, tx, it, p)
		})
}

// Cancel stops the work; the worker sees the flag and kills the job.
func (s *service) Cancel(ctx context.Context, itemID uint) error {
	return s.action(ctx, itemID, "cancel", []domain.Status{domain.StatusInProgress, domain.StatusReview},
		func(tx repository.Store, it *domain.Item, _ *domain.Project) error {
			return s.needsHuman(ctx, tx, it, reasonCanceled)
		})
}

// Retry resumes from the step that stopped.
func (s *service) Retry(ctx context.Context, itemID uint) error {
	if handled, err := s.retryConflicts(ctx, itemID); handled || err != nil {
		return err
	}
	return s.action(ctx, itemID, "retry", []domain.Status{domain.StatusNeedsHuman},
		func(tx repository.Store, it *domain.Item, p *domain.Project) error {
			tasks, err := tx.Tasks(ctx, it.ID)
			if err != nil {
				return err
			}
			last := latestTask(tasks)
			switch {
			case slices.ContainsFunc(tasks, func(t domain.Task) bool { return t.State == domain.TaskStateRunning }):
				return fmt.Errorf("the canceled job is still stopping: %w", domain.ErrInvalidState)
			case it.Kind == domain.ItemKindPR:
				it.ReviewRounds = 0
				return s.startReview(ctx, tx, it, p)
			case last == nil:
				return s.start(ctx, tx, it, p)
			case isResolution(*last) && last.HeadSHA == "":
				// The conflicts are gone: what is on the branch is reviewed.
				return s.startReview(ctx, tx, it, p)
			case last.Kind == domain.TaskKindReview:
				return s.retryReview(ctx, tx, it, p, tasks, last)
			}
			tm, err := loadTeam(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			a, ok, err := tm.forKind(ctx, tx, last.Kind, it, tasks)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("no usable agent: %w", domain.ErrInvalidState)
			}
			setStatus(it, domain.StatusInProgress, "")
			return requeue(ctx, tx, last, a.ID)
		})
}

func (s *service) retryReview(ctx context.Context, tx repository.Store, it *domain.Item,
	p *domain.Project, tasks []domain.Task, last *domain.Task,
) error {
	if last.State != domain.TaskStateSucceeded || last.HeadSHA != it.HeadSHA {
		return s.startReview(ctx, tx, it, p)
	}
	if it.ReviewedSHA == it.HeadSHA {
		// Passed already: only the merge is tried again.
		setStatus(it, domain.StatusReview, "")
		it.ChecksWaitSince, it.MergeAttempts = nil, 0
		return nil
	}
	it.ReviewRounds = 0
	runs, err := tx.Runs(ctx, last.ID)
	if err != nil {
		return err
	}
	notes := ""
	if n := len(runs); n > 0 && runs[n-1].Result.Verdict != nil {
		notes = reviewText(*runs[n-1].Result.Verdict)
	}
	return s.enqueueImplement(ctx, tx, it, p, nextSeq(tasks), "Address review", notes)
}

// SendBack returns a harness PR to the implementer.
func (s *service) SendBack(ctx context.Context, itemID uint, note string) error {
	return s.action(ctx, itemID, "send_back", []domain.Status{domain.StatusReview, domain.StatusNeedsHuman},
		func(tx repository.Store, it *domain.Item, p *domain.Project) error {
			if it.Kind != domain.ItemKindIssue || it.PRNumber == 0 {
				return domain.ErrInvalidState
			}
			if err := tx.CancelTasks(ctx, it.ID); err != nil {
				return err
			}
			tasks, err := tx.Tasks(ctx, it.ID)
			if err != nil {
				return err
			}
			it.ReviewRounds, it.ReviewedSHA, it.ChecksWaitSince = 0, "", nil
			return s.enqueueImplement(ctx, tx, it, p, nextSeq(tasks), "Address feedback", note)
		})
}

// ChangeAgent prefers an agent for the item and moves queued tasks it can do.
func (s *service) ChangeAgent(ctx context.Context, itemID, agentID uint) error {
	open := []domain.Status{domain.StatusTodo, domain.StatusInProgress, domain.StatusReview, domain.StatusNeedsHuman}
	return s.action(ctx, itemID, "change_agent", open,
		func(tx repository.Store, it *domain.Item, p *domain.Project) error {
			tm, err := loadTeam(ctx, tx, p.ID)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(tm.agents, func(a domain.Agent) bool { return a.ID == agentID })
			if i < 0 {
				return domain.ErrNotFound
			}
			if a := tm.agents[i]; !a.Enabled || !tm.allowed(a.CLI, it) {
				return fmt.Errorf("agent cannot work on this item: %w", domain.ErrInvalidInput)
			}
			it.PreferredAgentID = &agentID
			tasks, err := tx.Tasks(ctx, it.ID)
			if err != nil {
				return err
			}
			for i := range tasks {
				t := &tasks[i]
				if t.State != domain.TaskStateQueued {
					continue
				}
				a, ok, err := tm.forKind(ctx, tx, t.Kind, it, tasks)
				if err != nil {
					return err
				}
				if ok && a.ID == agentID {
					t.AgentID = agentID
					if err := tx.SaveTask(ctx, t); err != nil {
						return err
					}
				}
			}
			return nil
		})
}

// SetManualColumn parks a todo card; taking it out resumes processing.
func (s *service) SetManualColumn(ctx context.Context, itemID uint, columnID *uint) error {
	return s.mutate(ctx, itemID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		if columnID == nil {
			// Also when unset: deleting the column has already cleared it.
			it.ManualColumnID = nil
			if it.Status == domain.StatusTodo && autoAllowed(p, it) {
				return s.start(ctx, tx, it, p)
			}
			return nil
		}
		if it.Status != domain.StatusTodo {
			return domain.ErrInvalidState
		}
		cols, err := tx.Columns(ctx, p.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(cols, func(c domain.BoardColumn) bool { return c.ID == *columnID })
		if i < 0 {
			return domain.ErrNotFound
		}
		if len(cols[i].Statuses) > 0 {
			return fmt.Errorf("column has a status: %w", domain.ErrInvalidInput)
		}
		it.ManualColumnID = columnID
		return nil
	})
}

// Approve merges on the user's decision. headSHA is what the user saw.
func (s *service) Approve(ctx context.Context, itemID uint, headSHA string) error {
	it, err := s.Store.Item(ctx, itemID)
	if err != nil {
		return err
	}
	p, unlock, err := s.lockedProject(ctx, it.ProjectID)
	if err != nil {
		return err
	}
	defer unlock()
	if it, err = s.Store.Item(ctx, itemID); err != nil {
		return err
	}
	if (it.Status != domain.StatusReview && it.Status != domain.StatusNeedsHuman) || it.PRNumber == 0 {
		tasks, err := s.Store.Tasks(ctx, itemID)
		if err != nil {
			return err
		}
		if it.Status == domain.StatusInProgress && resolving(tasks) {
			return domain.ErrResolvingConflicts
		}
		return domain.ErrInvalidState
	}
	if headSHA == "" || headSHA != it.HeadSHA {
		return fmt.Errorf("pull request head moved: %w", domain.ErrConflict)
	}
	tasks, err := s.Store.Tasks(ctx, itemID)
	if err != nil {
		return err
	}
	if it.Status == domain.StatusReview && slices.ContainsFunc(tasks, func(t domain.Task) bool {
		return t.State == domain.TaskStateQueued || t.State == domain.TaskStateRunning
	}) {
		return fmt.Errorf("the review is not finished: %w", domain.ErrInvalidState)
	}
	ref, err := s.connection(ctx, p)
	if err != nil {
		return err
	}
	pull, err := s.GitHub.Pull(ctx, ref, it.PRNumber)
	if err == nil && !pull.Merged {
		if pull.HeadSHA != headSHA {
			return fmt.Errorf("pull request head moved: %w", domain.ErrConflict)
		}
		// A canceled card is not restarted.
		if it.Reason != reasonCanceled && conflicting(p, it, pull) {
			if err := s.queueResolution(ctx, it.ID, headSHA, p.UserID, onApproval); err != nil {
				return err
			}
			return domain.ErrResolvingConflicts
		}
		if rebased(it, pull) {
			again := s.mutate(ctx, it.ID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
				return s.startReview(ctx, tx, it, p)
			})
			return errors.Join(fmt.Errorf("pull request base changed since the review: %w", domain.ErrConflict), again)
		}
		err = s.merge(ctx, ref, it, pull, "Approved in Antline.")
	}
	if err == nil {
		return s.merged(ctx, p, it.ID, "approved by the user at "+headSHA, p.UserID)
	}
	switch {
	case errors.Is(err, github.ErrHeadMoved):
		return errors.Join(domain.ErrConflict, err)
	case conflictRefusal(err) && it.Reason != reasonCanceled && resolvable(p, it, pull):
		if err := s.queueResolution(ctx, it.ID, headSHA, p.UserID, onApproval); err != nil {
			return err
		}
		return domain.ErrResolvingConflicts
	case errors.Is(err, github.ErrMergeRefused):
		stop := s.mutate(ctx, it.ID, func(tx repository.Store, it *domain.Item, _ *domain.Project) error {
			return s.needsHuman(ctx, tx, it, err.Error())
		})
		return errors.Join(domain.ErrConflict, err, stop)
	}
	return errors.Join(err, s.noteRevoked(ctx, p, err))
}
