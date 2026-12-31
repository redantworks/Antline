package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/csrf"
	"github.com/redantworks/antline/internal/pkg/jwt"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestSecurityHeadersSetsCSP(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	SecurityHeaders(okHandler()).ServeHTTP(rec, req)

	if got := rec.Header().Get("Content-Security-Policy"); got == "" {
		t.Fatal("CSP header not set")
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q", got)
	}
}

func TestCSRFProtect(t *testing.T) {
	tok, err := csrf.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	withCookies := func(method string, headerTok string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/users", nil)
		req.AddCookie(&http.Cookie{Name: csrf.CookieName, Value: tok})
		if headerTok != "" {
			req.Header.Set(csrf.HeaderName, headerTok)
		}
		rec := httptest.NewRecorder()
		CSRFProtect(okHandler()).ServeHTTP(rec, req)
		return rec
	}

	if rec := withCookies(http.MethodGet, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("GET must pass, got %d", rec.Code)
	}
	if rec := withCookies(http.MethodPost, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("POST without header must be 403, got %d", rec.Code)
	}
	if rec := withCookies(http.MethodPost, "wrong"); rec.Code != http.StatusForbidden {
		t.Fatalf("POST with wrong token must be 403, got %d", rec.Code)
	}
	if rec := withCookies(http.MethodPost, tok); rec.Code != http.StatusNoContent {
		t.Fatalf("POST with matching token must pass, got %d", rec.Code)
	}

	// The public OIDC flow uses GET, so it always passes without exceptions.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?code=x&state=y", nil)
	rec := httptest.NewRecorder()
	CSRFProtect(okHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("GET callback must pass, got %d", rec.Code)
	}
}

func TestAuthenticateViaCookie(t *testing.T) {
	m, err := jwt.New("test-secret-at-least-16-chars", "1h")
	if err != nil {
		t.Fatal(err)
	}
	signed, err := m.Sign(7)
	if err != nil {
		t.Fatal(err)
	}

	var got domain.AuthClaims
	h := Authenticate(m, func(uint) error { return nil })(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		got, ok = Claims(r)
		if !ok {
			t.Error("claims missing from context")
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	req.AddCookie(&http.Cookie{Name: "access_token", Value: signed})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("valid cookie must pass, got %d", rec.Code)
	}
	if got.UserID != 7 {
		t.Fatalf("wrong claims: %+v", got)
	}

	// Neither cookie nor Bearer must be 401.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("missing token must be 401, got %d", rec2.Code)
	}
}
