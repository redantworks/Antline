package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/redact"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/workspace"
)

const (
	reasonCanceled = "canceled"
	reasonRevoked  = "GitHub access was revoked"
	reasonClosed   = "closed on GitHub"
	reasonMerged   = "merged"
	reasonNoTeam   = "waiting for a team with a usable orchestrator and implementer"

	maxReason = 2000
	// GitHub rejects bodies over 65536 characters.
	maxBody = 60000
	// writeTimeout bounds persistence that must survive a canceled context.
	writeTimeout = time.Minute
)

type service struct {
	Deps
	validatePatch func([]byte, int) error
	patchLeaks    func(context.Context, io.Reader, string, []byte, *redact.Redactor) (bool, error)

	leftoverMarkers func(context.Context, io.Reader, string, []byte, []string) ([]string, error)
	patchFiles      func([]byte) ([]string, error)
	conflictChecks  sync.Map // item ID to conflictCheck; a restart only asks again
}

// New returns the orchestrator. Redact and Now default to the standard ones.
func New(d Deps) Service {
	if d.Redact == nil {
		d.Redact = redact.New()
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &service{
		Deps: d, validatePatch: workspace.ValidatePatch, patchLeaks: workspace.PatchLeaks,
		leftoverMarkers: workspace.LeftoverMarkers, patchFiles: workspace.PatchFiles,
	}
}

func (s *service) redacted(text string, max int) string {
	out := string(s.Redact.Bytes([]byte(text)))
	if len(out) <= max {
		return out
	}
	for max > 0 && !utf8.RuneStart(out[max]) {
		max--
	}
	return out[:max]
}

// mutate runs fn on the locked item inside a transaction and saves it if it changed.
func (s *service) mutate(ctx context.Context, itemID uint,
	fn func(repository.Store, *domain.Item, *domain.Project) error,
) error {
	return s.Store.Tx(ctx, func(tx repository.Store) error {
		it, err := tx.ItemForUpdate(ctx, itemID)
		if err != nil {
			return fmt.Errorf("item %d: %w", itemID, err)
		}
		p, err := tx.Project(ctx, it.ProjectID)
		if err != nil {
			return fmt.Errorf("project %d: %w", it.ProjectID, err)
		}
		before := *it
		if err := fn(tx, it, p); err != nil {
			return err
		}
		if reflect.DeepEqual(before, *it) {
			return nil
		}
		return tx.SaveItem(ctx, it)
	})
}

// setStatus is the only writer of Item.Status.
func setStatus(it *domain.Item, st domain.Status, reason string) {
	it.Status, it.Reason = st, reason
	if st != domain.StatusTodo {
		it.ManualColumnID = nil
	}
}

// needsHuman stops all work on the item. A running task that must end as
// failed has to be saved before this, or it is only flagged for cancel.
func (s *service) needsHuman(ctx context.Context, tx repository.Store, it *domain.Item, reason string) error {
	setStatus(it, domain.StatusNeedsHuman, s.redacted(reason, maxReason))
	return tx.CancelTasks(ctx, it.ID)
}

func (s *service) closeItem(ctx context.Context, tx repository.Store, it *domain.Item, reason string) error {
	setStatus(it, domain.StatusDone, reason)
	it.ChecksWaitSince = nil
	return tx.CancelTasks(ctx, it.ID)
}

func audit(ctx context.Context, tx repository.Store, p *domain.Project, it *domain.Item,
	action, detail string, userID, runID uint,
) error {
	return tx.Audit(ctx, &domain.AuditLog{
		UserID: userID, ProjectID: p.ID, RunID: runID, Action: action,
		Target: fmt.Sprintf("%s#%d", p.FullName, it.Number), Detail: detail,
	})
}

// connection returns how to reach the project's repository, if the owner's
// connection and the project's installation are usable.
func (s *service) connection(ctx context.Context, p *domain.Project) (github.Ref, error) {
	c, err := s.Store.Connection(ctx, p.UserID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return github.Ref{}, domain.ErrNotConnected
	case err != nil:
		return github.Ref{}, fmt.Errorf("connection: %w", err)
	case c.Revoked:
		return github.Ref{}, github.ErrRevoked
	case p.AccessError != "":
		return github.Ref{}, fmt.Errorf("%s: %w", p.AccessError, github.ErrRevoked)
	}
	return github.Ref{InstallationID: p.InstallationID, FullName: p.FullName}, nil
}

// noteRevoked records on the project that GitHub refused it. The user's other
// projects keep working; the poller clears the mark once access is back.
func (s *service) noteRevoked(ctx context.Context, p *domain.Project, cause error) error {
	if !errors.Is(cause, github.ErrRevoked) || p.AccessError != "" {
		return nil
	}
	return s.Store.SetProjectAccess(ctx, p.ID, domain.AccessLost)
}
