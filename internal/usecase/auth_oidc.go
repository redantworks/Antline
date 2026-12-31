package usecase

import (
	"strings"

	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/repository"
)

// OIDCUsecase menautkan identitas provider luar ke user lokal.
// Peran admin SELALU mengikuti ADMIN_EMAILS (upgrade saja, tak pernah
// menurunkan), sehingga env adalah sumber kebenaran peran admin.
type OIDCUsecase struct {
	users  repository.UserRepository
	admins map[string]struct{}
}

func NewOIDCUsecase(users repository.UserRepository, admins map[string]struct{}) *OIDCUsecase {
	if admins == nil {
		admins = map[string]struct{}{}
	}
	return &OIDCUsecase{users: users, admins: admins}
}

func (uc *OIDCUsecase) IsAdminEmail(email string) bool {
	_, ok := uc.admins[strings.ToLower(strings.TrimSpace(email))]
	return ok
}

// EnsureUser mencari user by email atau membuatnya bila belum ada.
// Dipakai tiap callback OIDC berhasil. Avatar diperbarui tiap login
// selama provider mengirim picture yang tidak kosong.
func (uc *OIDCUsecase) EnsureUser(email, name, avatarURL string) (*domain.User, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return nil, domain.ErrInvalidInput
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = strings.Split(email, "@")[0]
	}

	u, err := uc.users.FindByEmail(email)
	if err == nil {
		changed := false
		if uc.IsAdminEmail(email) && u.Role != domain.RoleAdmin {
			u.Role = domain.RoleAdmin
			changed = true
		}
		if u.Name != name {
			u.Name = name
			changed = true
		}
		if avatarURL != "" && u.AvatarURL != avatarURL {
			u.AvatarURL = avatarURL
			changed = true
		}
		if changed {
			if err := uc.users.Update(u); err != nil {
				return nil, err
			}
		}
		return u, nil
	}
	if err != domain.ErrNotFound {
		return nil, err
	}

	role := domain.RoleUser
	if uc.IsAdminEmail(email) {
		role = domain.RoleAdmin
	}
	u = &domain.User{Name: name, Email: email, AvatarURL: avatarURL, Role: role}
	if err := uc.users.Create(u); err != nil {
		return nil, err
	}
	return u, nil
}
