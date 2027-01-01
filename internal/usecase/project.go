package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/repository"
)

const (
	maxCommands    = 20
	maxCommandLen  = 2000
	maxColumns     = 20
	maxNameLen     = 80
	maxDailyTasks  = 100000
	maxDailyBudget = 1e6
)

var statuses = []domain.Status{
	domain.StatusTodo, domain.StatusInProgress, domain.StatusReview, domain.StatusNeedsHuman, domain.StatusDone,
}

type Project struct {
	domain.Project
	TeamReady bool `json:"team_ready"`
}

type NewProject struct {
	InstallationID int64    `json:"installation_id"`
	RepoID         int64    `json:"repo_id"`
	VerifyCommands []string `json:"verify_commands"`
}

type ProjectPatch struct {
	VerifyCommands       *[]string           `json:"verify_commands"`
	AutoProcessFrom      *domain.AutoProcess `json:"auto_process_from"`
	AutoApproval         *bool               `json:"auto_approval"`
	AutoApprovalExternal *bool               `json:"auto_approval_external"`
	DailyTaskLimit       *int                `json:"daily_task_limit"`
	DailyBudgetUSD       *float64            `json:"daily_budget_usd"`
	Paused               *bool               `json:"paused"`
	SkipIssues           *bool               `json:"skip_issues"`
	SkipFeatures         *bool               `json:"skip_features"`
	SkipPulls            *bool               `json:"skip_pulls"`
}

// teamReady reports an enabled orchestrator and implementer (PRD section 6).
func teamReady(agents []domain.Agent) bool {
	return hasRole(agents, domain.RoleOrchestrator) &&
		(hasRole(agents, domain.RoleBugFixer) || hasRole(agents, domain.RoleFeatureBuilder))
}

func hasRole(agents []domain.Agent, role domain.AgentRole) bool {
	return slices.ContainsFunc(agents, func(a domain.Agent) bool { return a.Enabled && slices.Contains(a.Roles, role) })
}

func (a *App) view(ctx context.Context, p domain.Project) (Project, error) {
	agents, err := a.Store.Agents(ctx, p.ID)
	if err != nil {
		return Project{}, err
	}
	if p.VerifyCommands == nil {
		p.VerifyCommands = []string{}
	}
	return Project{Project: p, TeamReady: teamReady(agents)}, nil
}

func (a *App) Projects(ctx context.Context, userID uint) ([]Project, error) {
	if userID == 0 { // 0 means "all users" to the store
		return nil, domain.ErrUnauthorized
	}
	rows, err := a.Store.Projects(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]Project, 0, len(rows))
	for _, p := range rows {
		v, err := a.view(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (a *App) Project(ctx context.Context, userID, id uint) (Project, error) {
	p, err := a.Store.ProjectFor(ctx, userID, id)
	if err != nil {
		return Project{}, err
	}
	return a.view(ctx, *p)
}

func cleanCommands(in []string) ([]string, error) {
	if len(in) > maxCommands {
		return nil, invalid("too many verification commands")
	}
	out := make([]string, 0, len(in))
	for _, c := range in {
		c = strings.TrimSpace(c)
		if c == "" || len(c) > maxCommandLen || strings.ContainsRune(c, 0) {
			return nil, invalid("invalid verification command")
		}
		out = append(out, c)
	}
	return out, nil
}

// defaultColumns is the Full preset (PRD section 8.1).
func defaultColumns() []domain.BoardColumn {
	names := []string{"Todo", "In Progress", "Review", "Needs You", "Done"}
	cols := make([]domain.BoardColumn, len(names))
	for i, n := range names {
		cols[i] = domain.BoardColumn{Name: n, Statuses: []domain.Status{statuses[i]}}
	}
	return cols
}

// CreateProject adds a repository the user has write access to. Others are
// not found.
func (a *App) CreateProject(ctx context.Context, userID uint, in NewProject) (Project, error) {
	commands, err := cleanCommands(in.VerifyCommands)
	if err != nil {
		return Project{}, err
	}
	if in.RepoID <= 0 || in.InstallationID <= 0 {
		return Project{}, invalid("installation_id and repo_id are required")
	}
	repos, err := a.Repos(ctx, userID, in.InstallationID)
	if err != nil {
		return Project{}, err
	}
	i := slices.IndexFunc(repos, func(r github.Repo) bool { return r.ID == in.RepoID })
	if i < 0 {
		return Project{}, domain.ErrNotFound
	}
	p := domain.Project{
		UserID: userID, RepoID: in.RepoID, FullName: repos[i].FullName, DefaultBranch: repos[i].DefaultBranch,
		InstallationID: in.InstallationID, VerifyCommands: commands, AutoProcessFrom: domain.AutoProcessCollaborators,
	}
	err = a.Store.Tx(ctx, func(tx repository.Store) error {
		if err := tx.SaveProject(ctx, &p); err != nil {
			return err
		}
		return tx.ReplaceColumns(ctx, p.ID, defaultColumns())
	})
	if errors.Is(err, domain.ErrConflict) {
		return Project{}, &PublicError{Kind: domain.ErrConflict, Msg: "this repository already has a project"}
	}
	if err != nil {
		return Project{}, err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: p.ID, Action: "project.created", Target: p.FullName})
	return a.view(ctx, p)
}

func (a *App) UpdateProject(ctx context.Context, userID, id uint, in ProjectPatch) (Project, error) {
	if _, err := a.Store.ProjectFor(ctx, userID, id); err != nil {
		return Project{}, err
	}
	// The worker saves the poll cursor under the same lock.
	unlock, err := a.Store.LockProject(ctx, id)
	if err != nil {
		return Project{}, err
	}
	defer unlock()
	p, err := a.Store.ProjectFor(ctx, userID, id)
	if err != nil {
		return Project{}, err
	}
	if err := a.applyPatch(ctx, p, in); err != nil {
		return Project{}, err
	}
	if err := a.Store.SaveProject(ctx, p); err != nil {
		return Project{}, err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: p.ID, Action: "project.updated", Target: p.FullName})
	return a.view(ctx, *p)
}

func validLimits(tasks int, budget float64) error {
	if tasks < 0 || tasks > maxDailyTasks {
		return invalid("invalid daily task limit")
	}
	if budget < 0 || budget > maxDailyBudget || math.IsNaN(budget) {
		return invalid("invalid daily budget")
	}
	return nil
}

func set[T any](dst, v *T) {
	if v != nil {
		*dst = *v
	}
}

func (a *App) applyPatch(ctx context.Context, p *domain.Project, in ProjectPatch) error {
	if in.VerifyCommands != nil {
		commands, err := cleanCommands(*in.VerifyCommands)
		if err != nil {
			return err
		}
		p.VerifyCommands = commands
	}
	set(&p.AutoProcessFrom, in.AutoProcessFrom)
	set(&p.AutoApproval, in.AutoApproval)
	// Turning auto approval off also turns the external option off.
	if in.AutoApproval != nil && !*in.AutoApproval && in.AutoApprovalExternal == nil {
		p.AutoApprovalExternal = false
	}
	set(&p.AutoApprovalExternal, in.AutoApprovalExternal)
	set(&p.DailyTaskLimit, in.DailyTaskLimit)
	set(&p.DailyBudgetUSD, in.DailyBudgetUSD)
	set(&p.Paused, in.Paused)
	set(&p.SkipIssues, in.SkipIssues)
	set(&p.SkipFeatures, in.SkipFeatures)
	set(&p.SkipPulls, in.SkipPulls)

	if p.AutoProcessFrom != domain.AutoProcessCollaborators && p.AutoProcessFrom != domain.AutoProcessEveryone {
		return invalid("auto_process_from must be collaborators or everyone")
	}
	if p.AutoApprovalExternal && !p.AutoApproval {
		return invalid("external auto approval requires auto approval")
	}
	if in.AutoApproval != nil && *in.AutoApproval {
		agents, err := a.Store.Agents(ctx, p.ID)
		if err != nil {
			return err
		}
		if !hasRole(agents, domain.RoleReviewer) {
			return invalid("auto approval requires a reviewer agent")
		}
	}
	return validLimits(p.DailyTaskLimit, p.DailyBudgetUSD)
}

// DeleteProject removes the project; running jobs stop at their next lease
// renewal.
func (a *App) DeleteProject(ctx context.Context, userID, id uint) error {
	p, err := a.Store.ProjectFor(ctx, userID, id)
	if err != nil {
		return err
	}
	if err := a.Store.DeleteProject(ctx, id); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if err := a.Mirrors.Remove(ctx, id); err != nil {
		log.Printf("remove mirror of project %d: %v", id, err)
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: id, Action: "project.deleted", Target: p.FullName})
	return nil
}

type ColumnInput struct {
	ID       uint            `json:"id"`
	Name     string          `json:"name"`
	Statuses []domain.Status `json:"statuses"`
}

func (a *App) Columns(ctx context.Context, userID, projectID uint) ([]domain.BoardColumn, error) {
	if _, err := a.Store.ProjectFor(ctx, userID, projectID); err != nil {
		return nil, err
	}
	cols, err := a.Store.Columns(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for i := range cols {
		if cols[i].Statuses == nil {
			cols[i].Statuses = []domain.Status{}
		}
	}
	return cols, nil
}

func buildColumns(in []ColumnInput) ([]domain.BoardColumn, error) {
	if len(in) == 0 || len(in) > maxColumns {
		return nil, invalid("a board needs 1 to 20 columns")
	}
	seen := map[domain.Status]bool{}
	cols := make([]domain.BoardColumn, len(in))
	for i, c := range in {
		name := strings.TrimSpace(c.Name)
		if name == "" || utf8.RuneCountInString(name) > maxNameLen {
			return nil, invalid("invalid column name")
		}
		for _, s := range c.Statuses {
			if !slices.Contains(statuses, s) || seen[s] {
				return nil, invalid("each status must be in exactly one column")
			}
			seen[s] = true
		}
		if c.Statuses == nil {
			c.Statuses = []domain.Status{}
		}
		cols[i] = domain.BoardColumn{ID: c.ID, Name: name, Statuses: c.Statuses}
	}
	if len(seen) != len(statuses) {
		return nil, invalid("each status must be in exactly one column")
	}
	return cols, nil
}

// ReplaceColumns sets the whole board. Cards in a manual column that now has a
// status resume processing.
func (a *App) ReplaceColumns(ctx context.Context, userID, projectID uint, in []ColumnInput) ([]domain.BoardColumn, error) {
	cols, err := buildColumns(in)
	if err != nil {
		return nil, err
	}
	old, err := a.Columns(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	// Columns keep their created_at.
	for i := range cols {
		if n := slices.IndexFunc(old, func(o domain.BoardColumn) bool { return o.ID == cols[i].ID }); n >= 0 {
			cols[i].CreatedAt = old[n].CreatedAt
		}
	}
	// Read before the replace, which clears the column of deleted ones.
	items, err := a.Store.Items(ctx, userID, projectID, time.Time{})
	if err != nil {
		return nil, err
	}
	if err := a.Store.ReplaceColumns(ctx, projectID, cols); err != nil {
		return nil, err
	}
	for _, it := range items {
		stays := it.ManualColumnID == nil || slices.ContainsFunc(cols, func(c domain.BoardColumn) bool {
			return c.ID == *it.ManualColumnID && len(c.Statuses) == 0
		})
		if stays {
			continue
		}
		if err := a.Orchestrator.SetManualColumn(ctx, it.ID, nil); err != nil {
			return nil, fmt.Errorf("release card %d: %w", it.ID, err)
		}
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: projectID, Action: "columns.updated"})
	return a.Columns(ctx, userID, projectID)
}
