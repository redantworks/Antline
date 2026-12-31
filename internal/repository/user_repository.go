package repository

import (
	"gorm.io/gorm"

	"github.com/redantworks/antline/internal/domain"
)

type UserRepository interface {
	Create(u *domain.User) error
	FindByID(id uint) (*domain.User, error)
	FindByGoogleSub(sub string) (*domain.User, error)
	Update(u *domain.User) error
}

type userRepo struct {
	db *gorm.DB
}

func NewUserRepository(db *gorm.DB) UserRepository {
	return &userRepo{db: db}
}

func (r *userRepo) Create(u *domain.User) error {
	return r.db.Create(u).Error
}

func (r *userRepo) FindByID(id uint) (*domain.User, error) {
	var u domain.User
	if err := r.db.First(&u, id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *userRepo) FindByGoogleSub(sub string) (*domain.User, error) {
	var u domain.User
	if err := r.db.Where("google_sub = ?", sub).First(&u).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return &u, nil
}

func (r *userRepo) Update(u *domain.User) error {
	return r.db.Save(u).Error
}
