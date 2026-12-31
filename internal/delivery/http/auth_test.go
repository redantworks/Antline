package http

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	gojwt "github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/jwt"
	"github.com/redantworks/antline/internal/usecase"
)

type oneUser struct{ user *domain.User }

func (s *oneUser) Create(u *domain.User) error { u.ID = 1; s.user = u; return nil }
func (s *oneUser) Update(u *domain.User) error { s.user = u; return nil }

func (s *oneUser) FindByID(id uint) (*domain.User, error) {
	if s.user == nil || s.user.ID != id {
		return nil, domain.ErrNotFound
	}
	return s.user, nil
}

func (s *oneUser) FindByGoogleSub(sub string) (*domain.User, error) {
	if s.user == nil || s.user.GoogleSub != sub {
		return nil, domain.ErrNotFound
	}
	return s.user, nil
}

// authRouter wires the router to a fake provider whose ID token carries extra.
func authRouter(t *testing.T, users *oneUser, extra map[string]any) (http.Handler, *jwt.Maker) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	claims := gojwt.MapClaims{"iss": "https://issuer.test", "aud": "client", "sub": "sub-1", "exp": time.Now().Add(time.Hour).Unix()}
	for k, v := range extra {
		claims[k] = v
	}
	idToken, err := gojwt.NewWithClaims(gojwt.SigningMethodRS256, claims).SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "a", "token_type": "Bearer", "id_token": idToken})
	}))
	t.Cleanup(tokenServer.Close)

	m, err := jwt.New("test-secret-at-least-16-chars", "1h")
	if err != nil {
		t.Fatal(err)
	}
	return NewRouter(Deps{
		OIDC:  usecase.NewOIDCUsecase(users, map[string]struct{}{"@x.io": {}}),
		OAuth: &oauth2.Config{Endpoint: oauth2.Endpoint{TokenURL: tokenServer.URL}},
		Verify: oidc.NewVerifier("https://issuer.test",
			&oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{key.Public()}}, &oidc.Config{ClientID: "client"}),
		Users:    usecase.NewUserUsecase(users, nil),
		JWT:      m,
		Frontend: "http://front.test",
	}), m
}

func callback(h http.Handler) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?code=c&state=s", nil)
	req.AddCookie(&http.Cookie{Name: "oauth_state", Value: "s"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "access_token" {
			return c
		}
	}
	return nil
}

func TestCallback(t *testing.T) {
	cases := []struct {
		name   string
		claims map[string]any
		status int
	}{
		{"allowed and verified", map[string]any{"email": "ann@x.io", "email_verified": true}, http.StatusFound},
		{"email_verified false", map[string]any{"email": "ann@x.io", "email_verified": false}, http.StatusUnauthorized},
		{"email_verified absent", map[string]any{"email": "ann@x.io"}, http.StatusUnauthorized},
		{"not on the allowlist", map[string]any{"email": "ann@other.io", "email_verified": true}, http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			users := &oneUser{}
			h, _ := authRouter(t, users, tc.claims)
			rec := callback(h)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			signedIn := tc.status == http.StatusFound
			if (sessionCookie(rec) != nil) != signedIn || (users.user != nil) != signedIn {
				t.Fatalf("session or user created = %v, want %v", !signedIn, signedIn)
			}
			if signedIn && (rec.Header().Get("Location") != "http://front.test/" || users.user.GoogleSub != "sub-1") {
				t.Fatalf("location = %q, user = %+v", rec.Header().Get("Location"), users.user)
			}
		})
	}
}

func TestMeReturnsUserWithoutRole(t *testing.T) {
	users := &oneUser{}
	h, m := authRouter(t, users, map[string]any{"email": "ann@x.io", "email_verified": true})
	cookie := sessionCookie(callback(h))
	if cookie == nil {
		t.Fatal("no session cookie")
	}
	me := func(c *http.Cookie, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(c)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := me(cookie, "/api/v1/auth/me")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"email":"ann@x.io"`) {
		t.Fatalf("me = %d %s", rec.Code, body)
	}
	if strings.Contains(body, "role") || strings.Contains(body, "sub-1") {
		t.Fatalf("me must expose neither role nor subject: %s", body)
	}
	// The user management API is gone: the path only reaches the SPA fallback.
	if got := me(cookie, "/api/v1/users").Body.String(); strings.Contains(got, `"data"`) {
		t.Fatalf("user list still served: %s", got)
	}

	gone, err := m.Sign(99)
	if err != nil {
		t.Fatal(err)
	}
	if rec := me(&http.Cookie{Name: "access_token", Value: gone}, "/api/v1/auth/me"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session of a missing user = %d, want 401", rec.Code)
	}
}
