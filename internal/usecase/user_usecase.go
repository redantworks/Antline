package usecase

import (
	"context"
	"strings"

	"github.com/go-playground/validator/v10"

	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/repository"
	"github.com/redantworks/redantworks-go-boilerplate/internal/storage"
)

var validate = validator.New()

type UserUsecase struct {
	users repository.UserRepository
	store storage.Storage
}

func NewUserUsecase(users repository.UserRepository, store storage.Storage) *UserUsecase {
	return &UserUsecase{users: users, store: store}
}

func (uc *UserUsecase) List(f domain.UserFilter) (domain.PagedUsers, error) {
	data, total, err := uc.users.List(f)
	if err != nil {
		return domain.PagedUsers{}, err
	}
	if data == nil {
		data = []domain.User{}
	}
	return domain.PagedUsers{Data: data, Total: total, Page: f.Page, Limit: f.Limit}, nil
}

func (uc *UserUsecase) Get(id uint) (*domain.User, error) {
	return uc.users.FindByID(id)
}

func (uc *UserUsecase) Create(in domain.CreateUserInput) (*domain.User, error) {
	if err := validate.Struct(in); err != nil {
		return nil, domain.ErrInvalidInput
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if _, err := uc.users.FindByEmail(email); err == nil {
		return nil, domain.ErrEmailTaken
	}
	u := &domain.User{Name: strings.TrimSpace(in.Name), Email: email, Role: in.Role}
	if err := uc.users.Create(u); err != nil {
		return nil, err
	}
	return u, nil
}

func (uc *UserUsecase) Update(ctx context.Context, id uint, actorID uint, in domain.UpdateUserInput) (*domain.User, error) {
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
	if in.Role != nil {
		if id == actorID && *in.Role != u.Role {
			return nil, domain.ErrCannotDemoteSelf
		}
		u.Role = *in.Role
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

func (uc *UserUsecase) Delete(id uint, actorID uint) error {
	if id == actorID {
		return domain.ErrForbidden
	}
	return uc.users.Delete(id)
}

// UpdateProfile mengubah nama/avatar milik sendiri.
// AvatarKey harus key aset valid milik storage ("avatar/<uuid>.webp").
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

// resolveAvatar memastikan key valid, bertipe avatar, dan bendanya ada,
// lalu mengembalikan URL publiknya.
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
