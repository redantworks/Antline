package usecase

import (
	"errors"
	"testing"

	"github.com/redantworks/antline/internal/domain"
)

type memUsers struct {
	rows      []domain.User
	updates   int
	findErr   error
	updateErr error
	// createErr fails Create; raced, if set, is the row another request inserted.
	createErr error
	raced     *domain.User
}

func (m *memUsers) Create(u *domain.User) error {
	if m.createErr != nil {
		if m.raced != nil {
			m.rows = append(m.rows, *m.raced)
		}
		return m.createErr
	}
	u.ID = uint(len(m.rows) + 1)
	m.rows = append(m.rows, *u)
	return nil
}

func (m *memUsers) FindByID(id uint) (*domain.User, error) {
	for _, u := range m.rows {
		if u.ID == id {
			return &u, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (m *memUsers) FindByGoogleSub(sub string) (*domain.User, error) {
	if m.findErr != nil {
		return nil, m.findErr
	}
	for _, u := range m.rows {
		if u.GoogleSub == sub {
			return &u, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (m *memUsers) Update(u *domain.User) error {
	if m.updateErr != nil {
		return m.updateErr
	}
	m.updates++
	for i := range m.rows {
		if m.rows[i].ID == u.ID {
			m.rows[i] = *u
		}
	}
	return nil
}

func identity(sub, email string) domain.Identity {
	return domain.Identity{Subject: sub, Email: email, EmailVerified: true, Name: "Ann"}
}

func TestSignInAllowlist(t *testing.T) {
	list := map[string]struct{}{"ann@x.io": {}, "@team.dev": {}}
	cases := []struct {
		name  string
		list  map[string]struct{}
		email string
		want  error
	}{
		{"listed email", list, "ann@x.io", nil},
		{"case and spaces are ignored", list, "  Ann@X.IO ", nil},
		{"listed domain", list, "bob@team.dev", nil},
		{"other address on a listed email's domain", list, "bob@x.io", domain.ErrForbidden},
		{"subdomain of a listed domain", list, "bob@sub.team.dev", domain.ErrForbidden},
		{"lookalike domain", list, "bob@evilteam.dev", domain.ErrForbidden},
		{"listed domain as local part", list, "bob@team.dev@evil.io", domain.ErrForbidden},
		{"domain entry is not an address", list, "@team.dev", domain.ErrForbidden},
		{"empty email", list, "", domain.ErrForbidden},
		{"empty list", map[string]struct{}{}, "ann@x.io", domain.ErrForbidden},
		{"nil list", nil, "ann@x.io", domain.ErrForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			users := &memUsers{}
			_, err := NewOIDCUsecase(users, tc.list).SignIn(identity("sub-1", tc.email))
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want != nil && len(users.rows) != 0 {
				t.Fatalf("rejected login created a user: %+v", users.rows)
			}
		})
	}
}

func TestSignInRequiresVerifiedEmailAndSubject(t *testing.T) {
	users := &memUsers{}
	uc := NewOIDCUsecase(users, map[string]struct{}{"ann@x.io": {}})

	unverified := identity("sub-1", "ann@x.io")
	unverified.EmailVerified = false
	for _, id := range []domain.Identity{unverified, identity("", "ann@x.io")} {
		if _, err := uc.SignIn(id); !errors.Is(err, domain.ErrUnauthorized) {
			t.Fatalf("SignIn(%+v) err = %v, want unauthorized", id, err)
		}
	}
	if len(users.rows) != 0 {
		t.Fatalf("rejected login created a user: %+v", users.rows)
	}
}

func TestSignInKeysUsersBySubject(t *testing.T) {
	users := &memUsers{}
	uc := NewOIDCUsecase(users, map[string]struct{}{"@x.io": {}})

	first, err := uc.SignIn(identity("sub-1", "ann@x.io"))
	if err != nil {
		t.Fatal(err)
	}
	// Same login again: nothing to write.
	if _, err := uc.SignIn(identity("sub-1", "ann@x.io")); err != nil || users.updates != 0 {
		t.Fatalf("err = %v, updates = %d", err, users.updates)
	}
	// Same subject, new email and picture: same user, updated.
	renamed := identity("sub-1", "ann.new@x.io")
	renamed.AvatarURL = "https://img/a.png"
	got, err := uc.SignIn(renamed)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != first.ID || users.rows[0].Email != "ann.new@x.io" || users.rows[0].AvatarURL != "https://img/a.png" {
		t.Fatalf("user not updated in place: %+v", users.rows)
	}
	// Reassigned email, different subject: a different user.
	other, err := uc.SignIn(identity("sub-2", "ann.new@x.io"))
	if err != nil {
		t.Fatal(err)
	}
	if other.ID == first.ID {
		t.Fatal("a different subject must not take over an existing user")
	}
}

func TestSignInDefaultsNameToLocalPart(t *testing.T) {
	uc := NewOIDCUsecase(&memUsers{}, map[string]struct{}{"@x.io": {}})
	id := identity("sub-1", "ann@x.io")
	id.Name = "  "
	u, err := uc.SignIn(id)
	if err != nil || u.Name != "ann" {
		t.Fatalf("user = %+v, err = %v", u, err)
	}
}

func TestSignInRepositoryFailures(t *testing.T) {
	boom := errors.New("boom")
	list := map[string]struct{}{"@x.io": {}}
	existing := domain.User{ID: 9, GoogleSub: "sub-1", Name: "Ann", Email: "ann@x.io"}

	u, err := NewOIDCUsecase(&memUsers{createErr: boom, raced: &existing}, list).SignIn(identity("sub-1", "ann@x.io"))
	if err != nil || u.ID != 9 {
		t.Fatalf("concurrent first login: user = %+v, err = %v", u, err)
	}

	for name, repo := range map[string]*memUsers{
		"find":   {findErr: boom},
		"create": {createErr: boom},
		"update": {updateErr: boom, rows: []domain.User{{ID: 1, GoogleSub: "sub-1", Name: "Old"}}},
	} {
		if _, err := NewOIDCUsecase(repo, list).SignIn(identity("sub-1", "ann@x.io")); !errors.Is(err, boom) {
			t.Fatalf("%s: err = %v, want boom", name, err)
		}
	}
}
