package repository

import (
	"context"

	"gorm.io/gorm/clause"

	"github.com/redantworks/antline/internal/domain"
)

// NotifyStore persists notifications. The Store of NewStore implements it.
type NotifyStore interface {
	// Marks maps an item ID to its last seen state.
	Marks(ctx context.Context) (map[uint]string, error)
	PutMark(ctx context.Context, itemID uint, state string) error
	// AddNotification reports false when the user already has this key.
	AddNotification(ctx context.Context, n *domain.Notification) (bool, error)
	Notifications(ctx context.Context, userID uint, limit int) ([]domain.Notification, error) // newest first
	Unread(ctx context.Context, userID uint) (int, error)
	MarkAllRead(ctx context.Context, userID uint) error
	UserIDs(ctx context.Context) ([]uint, error)
}

func (s *store) Marks(ctx context.Context) (map[uint]string, error) {
	rows, err := list[domain.NotificationMark](s.q(ctx))
	if err != nil {
		return nil, err
	}
	out := make(map[uint]string, len(rows))
	for _, r := range rows {
		out[r.ItemID] = r.State
	}
	return out, nil
}

func (s *store) PutMark(ctx context.Context, itemID uint, state string) error {
	return mapErr(s.q(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "item_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"state"}),
	}).Create(&domain.NotificationMark{ItemID: itemID, State: state}).Error)
}

func (s *store) AddNotification(ctx context.Context, n *domain.Notification) (bool, error) {
	res := s.q(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(n)
	return res.RowsAffected == 1, mapErr(res.Error)
}

func (s *store) Notifications(ctx context.Context, userID uint, limit int) ([]domain.Notification, error) {
	return list[domain.Notification](s.q(ctx).Where("user_id = ?", userID).Order("id DESC").Limit(limit))
}

func (s *store) Unread(ctx context.Context, userID uint) (int, error) {
	var n int64
	err := s.q(ctx).Model(&domain.Notification{}).Where("user_id = ? AND NOT read", userID).Count(&n).Error
	return int(n), mapErr(err)
}

func (s *store) MarkAllRead(ctx context.Context, userID uint) error {
	return mapErr(s.q(ctx).Model(&domain.Notification{}).
		Where("user_id = ? AND NOT read", userID).Update("read", true).Error)
}

func (s *store) UserIDs(ctx context.Context) ([]uint, error) {
	ids := []uint{}
	err := s.q(ctx).Model(&domain.User{}).Order("id").Pluck("id", &ids).Error
	return ids, mapErr(err)
}
