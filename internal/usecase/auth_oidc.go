package usecase

import (
	"errors"
	"strings"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/repository"
)

// OIDCUsecase links an external provider identity to a local user.
type OIDCUsecase struct {
	users   repository.UserRepository
	allowed map[string]struct{}
}

// NewOIDCUsecase takes lowercase emails and "@domain" entries.
// An empty set rejects everyone.
func NewOIDCUsecase(users repository.UserRepository, allowed map[string]struct{}) *OIDCUsecase {
	return &OIDCUsecase{users: users, allowed: allowed}
}

func (uc *OIDCUsecase) isAllowed(email string) bool {
	at := strings.LastIndex(email, "@")
	if at < 1 {
		return false
	}
	if _, ok := uc.allowed[email]; ok {
		return true
	}
	_, ok := uc.allowed[email[at:]]
	return ok
}

// User returns the user behind a session.
func (uc *OIDCUsecase) User(id uint) (*domain.User, error) {
	return uc.users.FindByID(id)
}

// Authorize rejects the session of a user who is no longer allowed.
func (uc *OIDCUsecase) Authorize(id uint) error {
	if uc == nil {
		return domain.ErrUnauthorized
	}
	u, err := uc.users.FindByID(id)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if !uc.isAllowed(strings.ToLower(u.Email)) {
		return domain.ErrUnauthorized
	}
	return nil
}

// SignIn returns the user for a verified, allowed identity, creating it on the
// first login. Name, email, and avatar follow the provider on every login.
func (uc *OIDCUsecase) SignIn(id domain.Identity) (*domain.User, error) {
	email := strings.ToLower(strings.TrimSpace(id.Email))
	if id.Subject == "" || !id.EmailVerified {
		return nil, domain.ErrUnauthorized
	}
	if !uc.isAllowed(email) {
		return nil, domain.ErrForbidden
	}
	name := strings.TrimSpace(id.Name)
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}

	u, err := uc.users.FindByGoogleSub(id.Subject)
	if errors.Is(err, domain.ErrNotFound) {
		u = &domain.User{GoogleSub: id.Subject, Name: name, Email: email, AvatarURL: id.AvatarURL}
		createErr := uc.users.Create(u)
		if createErr == nil {
			return u, nil
		}
		// A concurrent first login may have created the row already.
		if u, err = uc.users.FindByGoogleSub(id.Subject); err != nil {
			return nil, createErr
		}
	}
	if err != nil {
		return nil, err
	}

	changed := u.Name != name || u.Email != email
	u.Name, u.Email = name, email
	if id.AvatarURL != "" && u.AvatarURL != id.AvatarURL {
		u.AvatarURL = id.AvatarURL
		changed = true
	}
	if changed {
		if err := uc.users.Update(u); err != nil {
			return nil, err
		}
	}
	return u, nil
}
