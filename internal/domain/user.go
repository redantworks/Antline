package domain

import (
	"errors"
	"time"
)

var (
	ErrNotFound     = errors.New("not found")
	ErrUnauthorized = errors.New("not authenticated")
	ErrForbidden    = errors.New("access denied")
	ErrInvalidInput = errors.New("invalid input")
)

// User is filled from the OIDC provider; there are no local passwords.
// GoogleSub is the identity key: an email address can change or be reassigned.
type User struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	GoogleSub string    `json:"-" gorm:"size:255;uniqueIndex;not null"`
	Name      string    `json:"name" gorm:"size:120;not null"`
	Email     string    `json:"email" gorm:"size:180;not null"`
	AvatarURL string    `json:"avatar_url" gorm:"size:1024;not null;default:''"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Identity is what a verified ID token says about the person signing in.
type Identity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	AvatarURL     string
}

type AuthClaims struct {
	UserID uint `json:"user_id"`
}

// UpdateProfileInput is the body of PATCH /users/me.
type UpdateProfileInput struct {
	Name      *string `json:"name" validate:"omitempty,min=2,max=120"`
	AvatarKey *string `json:"avatar_key" validate:"omitempty,max=128"`
}
