package repository

import (
	"context"
	"database/sql"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/redantworks/antline/internal/domain"
)

// Daily limits count tasks started and cost of runs created since midnight UTC.
// The conditions are shared by Claim and Blocked, which must agree.
const (
	queueFrom = `
FROM tasks t
JOIN items i ON i.id = t.item_id
JOIN projects p ON p.id = i.project_id
LEFT JOIN agents a ON a.id = t.agent_id AND a.project_id = p.id
LEFT JOIN clis c ON c.name = a.cli
LEFT JOIN user_settings u ON u.user_id = p.user_id
`
	projectTasksOK = `(p.daily_task_limit = 0 OR p.daily_task_limit > (
    SELECT count(*) FROM tasks d JOIN items di ON di.id = d.item_id
    WHERE di.project_id = p.id AND d.started_at >= @day))`
	userTasksOK = `(COALESCE(u.daily_task_limit, 0) = 0 OR u.daily_task_limit > (
    SELECT count(*) FROM tasks d JOIN items di ON di.id = d.item_id JOIN projects dp ON dp.id = di.project_id
    WHERE dp.user_id = p.user_id AND d.started_at >= @day))`
	// A running task that has reported no cost yet reserves the average cost of
	// a finished run; without any history nothing can be reserved.
	projectBudgetOK = `(p.daily_budget_usd = 0 OR p.daily_budget_usd > (
    SELECT COALESCE(sum(x.cost_usd), 0) FROM runs x JOIN tasks d ON d.id = x.task_id JOIN items di ON di.id = d.item_id
    WHERE di.project_id = p.id AND x.created_at >= @day) + (
    SELECT count(*) FROM tasks r JOIN items ri ON ri.id = r.item_id
    WHERE ri.project_id = p.id AND r.state = 'running' AND NOT EXISTS (
      SELECT 1 FROM runs y WHERE y.task_id = r.id AND y.state = 'running' AND y.cost_usd IS NOT NULL)) * (
    SELECT COALESCE(avg(x.cost_usd), 0) FROM runs x JOIN tasks d ON d.id = x.task_id JOIN items di ON di.id = d.item_id
    WHERE di.project_id = p.id AND x.state <> 'running'))`
	userBudgetOK = `(COALESCE(u.daily_budget_usd, 0) = 0 OR u.daily_budget_usd > (
    SELECT COALESCE(sum(x.cost_usd), 0) FROM runs x JOIN tasks d ON d.id = x.task_id JOIN items di ON di.id = d.item_id
    JOIN projects dp ON dp.id = di.project_id
    WHERE dp.user_id = p.user_id AND x.created_at >= @day) + (
    SELECT count(*) FROM tasks r JOIN items ri ON ri.id = r.item_id JOIN projects rp ON rp.id = ri.project_id
    WHERE rp.user_id = p.user_id AND r.state = 'running' AND NOT EXISTS (
      SELECT 1 FROM runs y WHERE y.task_id = r.id AND y.state = 'running' AND y.cost_usd IS NOT NULL)) * (
    SELECT COALESCE(avg(x.cost_usd), 0) FROM runs x JOIN tasks d ON d.id = x.task_id JOIN items di ON di.id = d.item_id
    JOIN projects dp ON dp.id = di.project_id
    WHERE dp.user_id = p.user_id AND x.state <> 'running'))`

	claimSQL = `SELECT t.*` + queueFrom + `
WHERE t.state = 'queued'
  AND a.enabled AND c.status = 'ready'
  AND NOT p.paused AND NOT COALESCE(u.paused, false)
  AND (SELECT count(*) FROM tasks r WHERE r.agent_id = a.id AND r.state = 'running') < a.concurrency
  AND NOT EXISTS (SELECT 1 FROM tasks r WHERE r.item_id = i.id AND r.state = 'running')
  AND ` + projectTasksOK + `
  AND ` + userTasksOK + `
  AND ` + projectBudgetOK + `
  AND ` + userBudgetOK + `
ORDER BY t.created_at, t.seq, t.id
LIMIT 1
FOR UPDATE OF t SKIP LOCKED`

	blockedSQL = `SELECT CASE
  WHEN p.paused THEN 'the project is paused'
  WHEN COALESCE(u.paused, false) THEN 'all projects are paused'
  WHEN NOT COALESCE(a.enabled, false) THEN 'the assigned agent is disabled or deleted'
  WHEN COALESCE(c.status, '') <> 'ready' THEN 'the ' || a.cli || ' CLI is not ready'
  WHEN NOT ` + projectTasksOK + ` THEN 'the project reached its daily task limit'
  WHEN NOT ` + userTasksOK + ` THEN 'your daily task limit is reached'
  WHEN NOT ` + projectBudgetOK + ` THEN 'the project reached its daily budget'
  WHEN NOT ` + userBudgetOK + ` THEN 'your daily budget is reached'
  ELSE '' END` + queueFrom + `WHERE t.id = @task AND t.state = 'queued'`
)

func (s *store) Blocked(ctx context.Context, taskID uint) (string, error) {
	var reason string
	err := s.q(ctx).Raw(blockedSQL, sql.Named("day", now().Truncate(24*time.Hour)), sql.Named("task", taskID)).
		Scan(&reason).Error
	return reason, err
}

func (s *store) Enqueue(ctx context.Context, t *domain.Task) error {
	t.State = domain.TaskStateQueued
	return mapErr(s.q(ctx).Create(t).Error)
}

// Claim serializes claimers with an advisory lock: concurrency and daily limits
// are counts, which row locks alone cannot protect.
func (s *store) Claim(ctx context.Context, lease time.Duration) (*domain.Task, error) {
	var t domain.Task
	err := s.q(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?, 0)", lockClaim).Error; err != nil {
			return err
		}
		at := now()
		if err := tx.Raw(claimSQL, sql.Named("day", at.Truncate(24*time.Hour))).Scan(&t).Error; err != nil {
			return err
		}
		if t.ID == 0 {
			return domain.ErrNotFound
		}
		until := at.Add(lease)
		t.State, t.StartedAt, t.LeaseUntil = domain.TaskStateRunning, &at, &until
		t.Attempt++
		t.CancelRequested = false
		return save(tx, t.ID, &t)
	})
	if err != nil {
		return nil, mapErr(err)
	}
	return &t, nil
}

func (s *store) RenewLease(ctx context.Context, taskID uint, lease time.Duration) (bool, error) {
	var t domain.Task
	res := s.q(ctx).Model(&t).Clauses(clause.Returning{}).
		Where("id = ? AND state = ?", taskID, domain.TaskStateRunning).
		UpdateColumn("lease_until", now().Add(lease)) // not a change to show
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		return false, domain.ErrNotFound
	}
	return t.CancelRequested, nil
}

func (s *store) SaveTask(ctx context.Context, t *domain.Task) error {
	return save(s.q(ctx), t.ID, t, "lease_until", "cancel_requested")
}

func (s *store) Tasks(ctx context.Context, itemID uint) ([]domain.Task, error) {
	return list[domain.Task](s.q(ctx).Where("item_id = ?", itemID).Order("seq, id"))
}

func (s *store) CancelTasks(ctx context.Context, itemID uint) error {
	return s.q(ctx).Transaction(func(tx *gorm.DB) error {
		// Queued first: a task claimed in between is caught by the second update.
		queued := tx.Model(&domain.Task{}).Where("item_id = ? AND state = ?", itemID, domain.TaskStateQueued).
			Update("state", domain.TaskStateCanceled)
		if queued.Error != nil {
			return queued.Error
		}
		return tx.Model(&domain.Task{}).Where("item_id = ? AND state = ?", itemID, domain.TaskStateRunning).
			Update("cancel_requested", true).Error
	})
}

func (s *store) ExpireLeases(ctx context.Context, at time.Time) ([]domain.Task, error) {
	expired := []domain.Task{}
	err := s.q(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&expired).Clauses(clause.Returning{}).
			Where("state = ? AND lease_until < ?", domain.TaskStateRunning, at).
			Update("state", domain.TaskStateFailed)
		if res.Error != nil || len(expired) == 0 {
			return res.Error
		}
		ids := make([]uint, len(expired))
		for i, t := range expired {
			ids[i] = t.ID
		}
		return tx.Model(&domain.Run{}).Where("task_id IN ? AND state = ?", ids, domain.RunStateRunning).
			Update("state", domain.RunStateFailed).Error
	})
	if err != nil {
		return nil, err
	}
	return expired, nil
}
