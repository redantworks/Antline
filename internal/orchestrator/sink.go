package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/repository"
)

const stateClosed = "closed"

func autoAllowed(p *domain.Project, it *domain.Item) bool {
	return it.ManualColumnID == nil && !p.SwitchedOff(it) &&
		(p.AutoProcessFrom == domain.AutoProcessEveryone || it.Snapshot.AuthorIsCollaborator)
}

func snapshot(i github.Issue) domain.Snapshot {
	return domain.Snapshot{
		Title: i.Title, Body: i.Body, Author: i.Author, URL: i.URL, Labels: i.Labels,
		AuthorIsCollaborator: i.AuthorIsCollaborator,
	}
}

// reopened requires that GitHub was seen closed: a comment on an issue that
// Antline failed to close must not start the work again. It also ignores a poll
// result older than the moment the card was done.
func reopened(it *domain.Item, updated time.Time) bool {
	return it.Status == domain.StatusDone && it.GitHubClosed && updated.After(it.UpdatedAt)
}

func (s *service) reopen(it *domain.Item) {
	if it.Kind == domain.ItemKindIssue && it.PRNumber != 0 {
		// The old branch may still exist and pushes are never forced.
		it.Branch = fmt.Sprintf("antline/issue-%d-%d", it.Number, s.Now().Unix())
		it.PRNumber, it.HeadSHA = 0, ""
	}
	it.ReviewedSHA, it.ReviewRounds, it.Type, it.ReplyDraft = "", 0, domain.ItemTypeNone, ""
	it.GitHubClosed, it.NotedSHA = false, ""
	setStatus(it, domain.StatusTodo, "")
}

// lockedProject serializes ingestion with opening harness PRs.
func (s *service) lockedProject(ctx context.Context, projectID uint) (*domain.Project, func(), error) {
	unlock, err := s.Store.LockProject(ctx, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("lock project %d: %w", projectID, err)
	}
	p, err := s.Store.Project(ctx, projectID)
	if err != nil {
		unlock()
		return nil, nil, fmt.Errorf("project %d: %w", projectID, err)
	}
	return p, unlock, nil
}

// create inserts a new card and starts it when the project allows.
func (s *service) create(ctx context.Context, p *domain.Project, it *domain.Item) error {
	return s.Store.Tx(ctx, func(tx repository.Store) error {
		it.ProjectID, it.Status = p.ID, domain.StatusTodo
		if err := tx.SaveItem(ctx, it); err != nil {
			return err
		}
		if !autoAllowed(p, it) {
			return nil
		}
		if err := s.start(ctx, tx, it, p); err != nil {
			return err
		}
		return tx.SaveItem(ctx, it)
	})
}

// IssueSeen is idempotent: the same event changes nothing the second time.
func (s *service) IssueSeen(ctx context.Context, projectID uint, i github.Issue) error {
	p, unlock, err := s.lockedProject(ctx, projectID)
	if err != nil {
		return err
	}
	defer unlock()

	found, err := s.Store.ItemByNumber(ctx, projectID, domain.ItemKindIssue, i.Number)
	if errors.Is(err, domain.ErrNotFound) {
		if i.State == stateClosed {
			return nil
		}
		return s.create(ctx, p, &domain.Item{Kind: domain.ItemKindIssue, Number: i.Number, Snapshot: snapshot(i)})
	}
	if err != nil {
		return fmt.Errorf("issue %d: %w", i.Number, err)
	}
	return s.mutate(ctx, found.ID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		again := reopened(it, i.UpdatedAt)
		it.Snapshot = snapshot(i)
		switch {
		case i.State == stateClosed:
			it.GitHubClosed = true
			if it.Status == domain.StatusDone {
				return nil
			}
			return s.closeItem(ctx, tx, it, reasonClosed)
		case again:
			s.reopen(it)
		}
		if it.Status == domain.StatusTodo && autoAllowed(p, it) {
			return s.start(ctx, tx, it, p)
		}
		return nil
	})
}

// PullSeen routes harness PRs to their issue card and others to a PR card.
func (s *service) PullSeen(ctx context.Context, projectID uint, pull github.Pull) error {
	p, unlock, err := s.lockedProject(ctx, projectID)
	if err != nil {
		return err
	}
	defer unlock()

	found, err := s.Store.ItemByPR(ctx, projectID, pull.Number)
	if err == nil && found.Kind == domain.ItemKindIssue {
		return s.harnessPull(ctx, p, found, pull)
	}
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return fmt.Errorf("pull %d: %w", pull.Number, err)
	}

	snap := snapshot(pull.Issue)
	snap.Fork, snap.BaseRef = pull.Fork, pull.BaseRef
	closed := pull.Merged || pull.State == stateClosed
	found, err = s.Store.ItemByNumber(ctx, projectID, domain.ItemKindPR, pull.Number)
	if errors.Is(err, domain.ErrNotFound) {
		if closed {
			return nil
		}
		return s.create(ctx, p, &domain.Item{
			Kind: domain.ItemKindPR, Number: pull.Number, PRNumber: pull.Number,
			HeadSHA: pull.HeadSHA, Snapshot: snap,
		})
	}
	if err != nil {
		return fmt.Errorf("pull %d: %w", pull.Number, err)
	}
	return s.mutate(ctx, found.ID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		again := reopened(it, pull.UpdatedAt)
		moved := it.HeadSHA != pull.HeadSHA || rebased(it, pull)
		it.Snapshot = snap
		if closed {
			it.GitHubClosed = true
			if it.Status == domain.StatusDone {
				return nil
			}
			reason := reasonClosed
			if pull.Merged {
				reason = reasonMerged
			}
			return s.closeItem(ctx, tx, it, reason)
		}
		if again {
			s.reopen(it)
		}
		if it.Status == domain.StatusDone {
			return nil
		}
		it.HeadSHA = pull.HeadSHA
		switch {
		case it.Status == domain.StatusTodo:
			if autoAllowed(p, it) {
				return s.start(ctx, tx, it, p)
			}
		case moved && it.Reason != reasonCanceled:
			return s.startReview(ctx, tx, it, p)
		}
		return nil
	})
}

func (s *service) harnessPull(ctx context.Context, p *domain.Project, it *domain.Item, pull github.Pull) error {
	if it.Status == domain.StatusDone {
		return nil
	}
	switch {
	case pull.Merged:
		return s.merged(ctx, p, it.ID, "merged on GitHub", 0)
	case pull.State == stateClosed:
		return s.mutate(ctx, it.ID, func(tx repository.Store, it *domain.Item, _ *domain.Project) error {
			return s.closeItem(ctx, tx, it, reasonClosed)
		})
	case pull.HeadSHA == it.HeadSHA && !rebased(it, pull), it.Status == domain.StatusInProgress:
		return nil
	}
	ref, err := s.connection(ctx, p)
	if err != nil {
		return err
	}
	// The poll result may predate the harness's own push.
	cur, err := s.GitHub.Pull(ctx, ref, pull.Number)
	if err != nil {
		return fmt.Errorf("pull %d: %w", pull.Number, err)
	}
	return s.mutate(ctx, it.ID, func(tx repository.Store, it *domain.Item, p *domain.Project) error {
		if it.HeadSHA == cur.HeadSHA && !rebased(it, cur) {
			return nil
		}
		it.HeadSHA, it.ReviewedSHA = cur.HeadSHA, ""
		if it.Status == domain.StatusReview {
			return s.startReview(ctx, tx, it, p)
		}
		return nil
	})
}
