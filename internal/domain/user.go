package domain

import (
	"errors"
	"time"
)

type Role string

const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

func (r Role) Valid() bool {
	return r == RoleAdmin || r == RoleUser
}

var (
	ErrNotFound         = errors.New("data tidak ditemukan")
	ErrConflict         = errors.New("data sudah ada")
	ErrUnauthorized     = errors.New("tidak terautentikasi")
	ErrForbidden        = errors.New("akses ditolak")
	ErrInvalidInput     = errors.New("input tidak valid")
	ErrEmailTaken       = errors.New("email sudah terdaftar")
	ErrCannotDemoteSelf = errors.New("tidak bisa menurunkan peran diri sendiri")
)

// User diisi dari provider OIDC; tidak ada kata sandi lokal.
type User struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	Name      string    `json:"name" gorm:"size:120;not null"`
	Email     string    `json:"email" gorm:"size:180;uniqueIndex;not null"`
	AvatarURL string    `json:"avatar_url" gorm:"size:1024;not null;default:''"`
	Role      Role      `json:"role" gorm:"size:20;not null;default:user"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (u *User) IsAdmin() bool { return u.Role == RoleAdmin }

type AuthClaims struct {
	UserID uint `json:"user_id"`
	Role   Role `json:"role"`
}

type CreateUserInput struct {
	Name  string `json:"name" validate:"required,min=2,max=120"`
	Email string `json:"email" validate:"required,email,max=180"`
	Role  Role   `json:"role" validate:"required,oneof=admin user"`
}

type UpdateUserInput struct {
	Name      *string `json:"name" validate:"omitempty,min=2,max=120"`
	Role      *Role   `json:"role" validate:"omitempty,oneof=admin user"`
	AvatarKey *string `json:"avatar_key" validate:"omitempty,max=128"`
}

// UpdateProfileInput adalah body PATCH /users/me (tanpa peran:
// peran admin ditentukan ADMIN_EMAILS, bukan oleh user sendiri).
type UpdateProfileInput struct {
	Name      *string `json:"name" validate:"omitempty,min=2,max=120"`
	AvatarKey *string `json:"avatar_key" validate:"omitempty,max=128"`
}

type UserFilter struct {
	Q     string
	Role  string
	Page  int
	Limit int
}

type PagedUsers struct {
	Data  []User `json:"data"`
	Total int64  `json:"total"`
	Page  int    `json:"page"`
	Limit int    `json:"limit"`
}
