package repository

import (
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/redantworks/antline/internal/domain"
)

func NewDB(dsn string, debug bool) (*gorm.DB, error) {
	cfg := &gorm.Config{
		TranslateError: true,
		// Postgres keeps microseconds; the SSE cursor compares updated_at.
		NowFunc: now,
	}
	if !debug {
		cfg.Logger = logger.Default.LogMode(logger.Silent)
	}
	db, err := gorm.Open(postgres.Open(dsn), cfg)
	if err != nil {
		return nil, err
	}
	// The API and the worker start together: migrate one at a time.
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?, 0)", lockMigrate).Error; err != nil {
			return err
		}
		return tx.AutoMigrate(
			&domain.User{}, &domain.GitHubConnection{}, &domain.Project{},
			&domain.BoardColumn{}, &domain.CLI{}, &domain.Agent{}, &domain.Item{},
			&domain.Task{}, &domain.Run{}, &domain.RunEvent{}, &domain.Secret{},
			&domain.AuditLog{}, &domain.UserSettings{},
			&domain.Notification{}, &domain.NotificationMark{},
		)
	})
	if err != nil {
		return nil, err
	}
	return db, nil
}

func now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }
