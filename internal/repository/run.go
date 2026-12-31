package repository

import (
	"context"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/redantworks/antline/internal/domain"
)

const ownedTasks = `SELECT t.id FROM tasks t JOIN items i ON i.id = t.item_id
JOIN projects p ON p.id = i.project_id WHERE p.user_id = ?`

func (s *store) SaveRun(ctx context.Context, r *domain.Run) error {
	return save(s.q(ctx), r.ID, r)
}

func (s *store) Runs(ctx context.Context, taskID uint) ([]domain.Run, error) {
	return list[domain.Run](s.q(ctx).Where("task_id = ?", taskID).Order("id"))
}

func (s *store) RunFor(ctx context.Context, userID, id uint) (*domain.Run, error) {
	return first[domain.Run](s.q(ctx).Where("id = ? AND task_id IN ("+ownedTasks+")", id, userID))
}

func (s *store) AppendEvent(ctx context.Context, runID uint, e domain.Event) error {
	return mapErr(s.q(ctx).Transaction(func(tx *gorm.DB) error {
		// Locking the run makes concurrent appends take turns on seq.
		var run domain.Run
		err := tx.Clauses(clause.Locking{Strength: "NO KEY UPDATE"}).Select("id").Take(&run, runID).Error
		if err != nil {
			return err
		}
		var last int64
		err = tx.Model(&domain.RunEvent{}).Where("run_id = ?", runID).Select("COALESCE(max(seq), 0)").Scan(&last).Error
		if err != nil {
			return err
		}
		return tx.Create(&domain.RunEvent{
			RunID: runID, Seq: last + 1, Type: e.Type, Payload: e.Data, CreatedAt: e.At,
		}).Error
	}))
}

func (s *store) Events(ctx context.Context, runID uint, afterSeq int64, limit int) ([]domain.RunEvent, error) {
	if limit <= 0 {
		limit = defaultEvents
	}
	return list[domain.RunEvent](s.q(ctx).Where("run_id = ? AND seq > ?", runID, afterSeq).Order("seq").Limit(limit))
}

func (s *store) PruneEvents(ctx context.Context, before time.Time) error {
	return s.q(ctx).Where("created_at < ?", before).Delete(&domain.RunEvent{}).Error
}
