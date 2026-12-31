package repository

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm/clause"

	"github.com/redantworks/antline/internal/domain"
)

// upsert inserts v, or overwrites the row with the same key except created_at.
func (s *store) upsert(ctx context.Context, key string, v any, columns ...string) error {
	return mapErr(s.q(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: key}},
		DoUpdates: clause.AssignmentColumns(append(columns, "updated_at")),
	}).Create(v).Error)
}

func (s *store) CLIs(ctx context.Context) ([]domain.CLI, error) {
	return list[domain.CLI](s.q(ctx).Order("name"))
}

func (s *store) SaveCLI(ctx context.Context, c *domain.CLI) error {
	c.ID = 0 // the name is the key
	return s.upsert(ctx, "name", c,
		"path", "manual_path", "version", "detail", "status", "models", "isolated", "checked_at")
}

func (s *store) Settings(ctx context.Context, userID uint) (*domain.UserSettings, error) {
	v, err := first[domain.UserSettings](s.q(ctx).Where("user_id = ?", userID))
	if errors.Is(err, domain.ErrNotFound) {
		return &domain.UserSettings{UserID: userID}, nil
	}
	return v, err
}

func (s *store) SaveSettings(ctx context.Context, v *domain.UserSettings) error {
	v.ID = 0
	return s.upsert(ctx, "user_id", v, "paused", "daily_task_limit", "daily_budget_usd")
}

func (s *store) Secret(ctx context.Context, name string) (*domain.Secret, error) {
	return first[domain.Secret](s.q(ctx).Where("name = ?", name))
}

func (s *store) PutSecret(ctx context.Context, v *domain.Secret) error {
	v.ID = 0
	return s.upsert(ctx, "name", v, "ciphertext", "nonce")
}

func (s *store) Audit(ctx context.Context, a *domain.AuditLog) error {
	return mapErr(s.q(ctx).Create(a).Error)
}

func (s *store) Activity(ctx context.Context, userID, projectID, beforeID uint, limit int) ([]ActivityRow, error) {
	if limit <= 0 {
		limit = defaultActivity
	}
	q := s.q(ctx).Table("audit_logs a").Select("a.*, r.cost_usd").
		Joins("LEFT JOIN runs r ON r.id = a.run_id").
		Where("a.user_id = ? OR (a.user_id = 0 AND a.project_id IN ("+ownedProjects+"))", userID, userID).
		Order("a.id DESC").Limit(limit)
	if projectID != 0 {
		q = q.Where("a.project_id = ?", projectID)
	}
	if beforeID != 0 {
		q = q.Where("a.id < ?", beforeID)
	}
	out := []ActivityRow{}
	if err := q.Scan(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (s *store) CostSince(ctx context.Context, userID, projectID uint, since time.Time) (float64, error) {
	var sum float64
	err := s.q(ctx).Raw(`SELECT COALESCE(sum(r.cost_usd), 0) FROM runs r
JOIN tasks t ON t.id = r.task_id JOIN items i ON i.id = t.item_id JOIN projects p ON p.id = i.project_id
WHERE (? = 0 OR p.user_id = ?) AND (? = 0 OR p.id = ?) AND r.created_at >= ?`,
		userID, userID, projectID, projectID, since).Scan(&sum).Error
	return sum, err
}
