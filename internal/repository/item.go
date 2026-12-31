package repository

import (
	"context"
	"time"

	"gorm.io/gorm/clause"

	"github.com/redantworks/antline/internal/domain"
)

func (s *store) Item(ctx context.Context, id uint) (*domain.Item, error) {
	return first[domain.Item](s.q(ctx).Where("id = ?", id))
}

func (s *store) ItemFor(ctx context.Context, userID, id uint) (*domain.Item, error) {
	return first[domain.Item](s.q(ctx).Where("id = ? AND project_id IN ("+ownedProjects+")", id, userID))
}

func (s *store) ItemForUpdate(ctx context.Context, id uint) (*domain.Item, error) {
	return first[domain.Item](s.q(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id))
}

func (s *store) ItemByNumber(ctx context.Context, projectID uint, kind domain.ItemKind, number int) (*domain.Item, error) {
	return first[domain.Item](s.q(ctx).Where("project_id = ? AND kind = ? AND number = ?", projectID, kind, number))
}

func (s *store) ItemByPR(ctx context.Context, projectID uint, pr int) (*domain.Item, error) {
	if pr <= 0 { // 0 means "no PR yet"
		return nil, domain.ErrNotFound
	}
	var i domain.Item
	err := s.q(ctx).Where("project_id = ? AND pr_number = ?", projectID, pr).Order("kind, id").Take(&i).Error
	if err != nil {
		return nil, mapErr(err)
	}
	return &i, nil
}

func (s *store) Items(ctx context.Context, userID, projectID uint, changedSince time.Time) ([]domain.Item, error) {
	q := s.q(ctx).Order("updated_at, id")
	if userID != 0 {
		q = q.Where("project_id IN ("+ownedProjects+")", userID)
	}
	if projectID != 0 {
		q = q.Where("project_id = ?", projectID)
	}
	if !changedSince.IsZero() {
		q = q.Where(`updated_at > ? OR id IN (SELECT item_id FROM tasks WHERE updated_at > ?)
OR id IN (SELECT t.item_id FROM tasks t JOIN runs r ON r.task_id = t.id WHERE r.updated_at > ?)`,
			changedSince, changedSince, changedSince)
	}
	return list[domain.Item](q)
}

func (s *store) SaveItem(ctx context.Context, i *domain.Item) error {
	return save(s.q(ctx), i.ID, i)
}
