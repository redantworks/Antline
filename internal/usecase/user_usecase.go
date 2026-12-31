package usecase

import (
	"context"
	"strings"

	"github.com/go-playground/validator/v10"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/storage"
)

var validate = validator.New()

type UserUsecase struct {
	users repository.UserRepository
	store storage.Storage
}

func NewUserUsecase(users repository.UserRepository, store storage.Storage) *UserUsecase {
	return &UserUsecase{users: users, store: store}
}

// UpdateProfile changes the user's own name or avatar.
// AvatarKey must be a valid asset key held by storage ("avatar/<uuid>.webp").
func (uc *UserUsecase) UpdateProfile(ctx context.Context, id uint, in domain.UpdateProfileInput) (*domain.User, error) {
	if err := validate.Struct(in); err != nil {
		return nil, domain.ErrInvalidInput
	}
	u, err := uc.users.FindByID(id)
	if err != nil {
		return nil, err
	}
	if in.Name != nil {
		u.Name = strings.TrimSpace(*in.Name)
	}
	if in.AvatarKey != nil {
		url, err := uc.resolveAvatar(ctx, *in.AvatarKey)
		if err != nil {
			return nil, err
		}
		u.AvatarURL = url
	}
	if err := uc.users.Update(u); err != nil {
		return nil, err
	}
	return u, nil
}

// resolveAvatar checks that the key is valid, is an avatar, and exists,
// then returns its public URL.
func (uc *UserUsecase) resolveAvatar(ctx context.Context, key string) (string, error) {
	if !storage.ValidKey(key) || !strings.HasPrefix(key, string(domain.AssetAvatar)+"/") {
		return "", domain.ErrInvalidInput
	}
	ok, err := uc.store.Exists(ctx, key)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", domain.ErrNotFound
	}
	return uc.store.URL(key), nil
}
