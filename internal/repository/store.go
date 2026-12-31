package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/redantworks/antline/internal/domain"
)

// Store is the persistence of everything except users.
// Missing rows are domain.ErrNotFound and unique violations domain.ErrConflict.
// The *For methods only return what belongs to userID.
// Save* inserts when ID is 0 and otherwise updates the existing row.
type Store interface {
	// Tx runs fn in a transaction. After an error inside it, fn must return.
	Tx(ctx context.Context, fn func(Store) error) error
	// LockProject blocks until this caller holds the project's lock.
	LockProject(ctx context.Context, projectID uint) (unlock func(), err error)

	Connection(ctx context.Context, userID uint) (*domain.GitHubConnection, error)
	SaveConnection(ctx context.Context, c *domain.GitHubConnection) error
	DeleteConnection(ctx context.Context, userID uint) error

	Projects(ctx context.Context, userID uint) ([]domain.Project, error) // 0 = all
	Project(ctx context.Context, id uint) (*domain.Project, error)
	ProjectFor(ctx context.Context, userID, id uint) (*domain.Project, error)
	SaveProject(ctx context.Context, p *domain.Project) error
	// DeleteProject also deletes its columns, agents, items, tasks, and runs.
	DeleteProject(ctx context.Context, id uint) error
	// SetProjectAccess writes only AccessError.
	SetProjectAccess(ctx context.Context, id uint, accessError string) error
	// SetProjectInstallation moves the project to an installation and clears
	// AccessError.
	SetProjectInstallation(ctx context.Context, id uint, installationID int64) error
	Columns(ctx context.Context, projectID uint) ([]domain.BoardColumn, error)
	// ReplaceColumns keeps the given IDs, takes positions from the slice order,
	// and clears Item.ManualColumnID for removed columns.
	ReplaceColumns(ctx context.Context, projectID uint, cols []domain.BoardColumn) error

	Agents(ctx context.Context, projectID uint) ([]domain.Agent, error)
	Agent(ctx context.Context, id uint) (*domain.Agent, error)
	AgentFor(ctx context.Context, userID, id uint) (*domain.Agent, error)
	SaveAgent(ctx context.Context, a *domain.Agent) error
	DeleteAgent(ctx context.Context, id uint) error
	RunningByAgent(ctx context.Context, projectID uint) (map[uint]int, error)
	// LoadByAgent counts queued and running tasks.
	LoadByAgent(ctx context.Context, projectID uint) (map[uint]int, error)

	CLIs(ctx context.Context) ([]domain.CLI, error)
	// SaveCLI upserts by name and writes every field, ManualPath included.
	SaveCLI(ctx context.Context, c *domain.CLI) error

	Item(ctx context.Context, id uint) (*domain.Item, error)
	ItemFor(ctx context.Context, userID, id uint) (*domain.Item, error)
	ItemForUpdate(ctx context.Context, id uint) (*domain.Item, error) // inside Tx
	ItemByNumber(ctx context.Context, projectID uint, kind domain.ItemKind, number int) (*domain.Item, error)
	// ItemByPR prefers the issue that owns the PR over the PR's own card.
	ItemByPR(ctx context.Context, projectID uint, pr int) (*domain.Item, error)
	// Items filters by the last change of the card, its tasks, or their runs;
	// a zero changedSince means no filter.
	Items(ctx context.Context, userID, projectID uint, changedSince time.Time) ([]domain.Item, error)
	SaveItem(ctx context.Context, i *domain.Item) error

	// Enqueue inserts a queued task. A second review task for the same item and
	// head SHA is a conflict.
	Enqueue(ctx context.Context, t *domain.Task) error
	// Claim starts the oldest task that may run now: agent enabled and below its
	// concurrency, CLI ready, nothing paused, daily limits not reached, and no
	// other task of the item running. domain.ErrNotFound when there is none.
	Claim(ctx context.Context, lease time.Duration) (*domain.Task, error)
	// Blocked says why Claim passes over a queued task, "" when nothing but its
	// turn is missing.
	Blocked(ctx context.Context, taskID uint) (string, error)
	// RenewLease returns domain.ErrNotFound when the task is no longer running;
	// the caller must then stop the job.
	RenewLease(ctx context.Context, taskID uint, lease time.Duration) (cancelRequested bool, err error)
	// SaveTask never changes LeaseUntil or CancelRequested of an existing task.
	SaveTask(ctx context.Context, t *domain.Task) error
	Tasks(ctx context.Context, itemID uint) ([]domain.Task, error)
	// CancelTasks cancels queued tasks and flags running ones.
	CancelTasks(ctx context.Context, itemID uint) error
	// ExpireLeases fails running tasks, and their runs, whose lease ended.
	ExpireLeases(ctx context.Context, now time.Time) ([]domain.Task, error)

	SaveRun(ctx context.Context, r *domain.Run) error
	Runs(ctx context.Context, taskID uint) ([]domain.Run, error)
	RunFor(ctx context.Context, userID, id uint) (*domain.Run, error)
	AppendEvent(ctx context.Context, runID uint, e domain.Event) error // assigns seq
	Events(ctx context.Context, runID uint, afterSeq int64, limit int) ([]domain.RunEvent, error)
	PruneEvents(ctx context.Context, before time.Time) error

	Settings(ctx context.Context, userID uint) (*domain.UserSettings, error) // zero value if absent
	SaveSettings(ctx context.Context, s *domain.UserSettings) error          // upserts by user
	Secret(ctx context.Context, name string) (*domain.Secret, error)
	PutSecret(ctx context.Context, s *domain.Secret) error // upserts by name
	Audit(ctx context.Context, a *domain.AuditLog) error
	// Activity is newest first: the user's entries and system entries of the
	// user's projects. projectID and beforeID 0 mean no filter.
	Activity(ctx context.Context, userID, projectID, beforeID uint, limit int) ([]ActivityRow, error)
	CostSince(ctx context.Context, userID, projectID uint, since time.Time) (float64, error) // 0 = any
}

type ActivityRow struct {
	domain.AuditLog
	CostUSD *float64
}

// Advisory lock namespaces.
const (
	lockClaim = iota + 1
	lockProject
	lockMigrate
)

const (
	defaultEvents   = 500
	defaultActivity = 50
)

type store struct {
	db   *gorm.DB
	pool *sql.DB // set even inside a transaction, for LockProject
	err  error
}

// NewStore expects a db opened by NewDB.
func NewStore(db *gorm.DB) Store {
	pool, err := db.DB()
	return &store{db: db, pool: pool, err: err}
}

func (s *store) q(ctx context.Context) *gorm.DB { return s.db.WithContext(ctx) }

func (s *store) Tx(ctx context.Context, fn func(Store) error) error {
	return mapErr(s.q(ctx).Transaction(func(tx *gorm.DB) error {
		return fn(&store{db: tx, pool: s.pool, err: s.err})
	}))
}

// LockProject holds a transaction-scoped lock on its own connection, so ending
// that transaction always releases it.
func (s *store) LockProject(ctx context.Context, projectID uint) (func(), error) {
	if s.err != nil {
		return nil, fmt.Errorf("lock project: %w", s.err)
	}
	// The transaction must outlive ctx: only unlock may end it.
	tx, err := s.pool.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return nil, fmt.Errorf("lock project: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1, $2)", lockProject, int32(projectID)); err != nil {
		return nil, errors.Join(fmt.Errorf("lock project: %w", err), tx.Rollback())
	}
	return func() {
		// If rollback fails the connection is broken, which releases the lock too.
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			s.db.Logger.Error(context.Background(), "unlock project %d: %v", projectID, err)
		}
	}, nil
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return domain.ErrNotFound
	case errors.Is(err, gorm.ErrDuplicatedKey):
		return domain.ErrConflict
	}
	return err
}

func first[T any](q *gorm.DB) (*T, error) {
	var v T
	if err := q.First(&v).Error; err != nil {
		return nil, mapErr(err)
	}
	return &v, nil
}

// list never returns a nil slice without an error.
func list[T any](q *gorm.DB) ([]T, error) {
	out := []T{}
	if err := q.Find(&out).Error; err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// save avoids gorm's Save, which re-inserts a row that was deleted meanwhile.
func save(q *gorm.DB, id uint, v any, keep ...string) error {
	if id == 0 {
		return mapErr(q.Create(v).Error)
	}
	res := q.Model(v).Select("*").Omit(slices.Concat([]string{"created_at"}, keep)...).Updates(v)
	if res.Error != nil {
		return mapErr(res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}
