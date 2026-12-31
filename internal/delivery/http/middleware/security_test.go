package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/csrf"
	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/jwt"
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
		t.Fatal("CSP header tidak diset")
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
		t.Fatalf("GET harus lolos, dapat %d", rec.Code)
	}
	if rec := withCookies(http.MethodPost, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("POST tanpa header harus 403, dapat %d", rec.Code)
	}
	if rec := withCookies(http.MethodPost, "salah"); rec.Code != http.StatusForbidden {
		t.Fatalf("POST token salah harus 403, dapat %d", rec.Code)
	}
	if rec := withCookies(http.MethodPost, tok); rec.Code != http.StatusNoContent {
		t.Fatalf("POST token cocok harus lolos, dapat %d", rec.Code)
	}

	// Alur OIDC publik memakai GET sehingga selalu lolos tanpa pengecualian.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?code=x&state=y", nil)
	rec := httptest.NewRecorder()
	CSRFProtect(okHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("GET callback harus lolos, dapat %d", rec.Code)
	}
}

func TestAuthenticateViaCookie(t *testing.T) {
	m, err := jwt.New("rahasia-untuk-tes-min-16-karakter", "1h")
	if err != nil {
		t.Fatal(err)
	}
	signed, err := m.Sign(7, domain.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}

	var got domain.AuthClaims
	h := Authenticate(m)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ok bool
		got, ok = Claims(r)
		if !ok {
			t.Error("claims hilang di context")
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	req.AddCookie(&http.Cookie{Name: "access_token", Value: signed})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("cookie valid harus lolos, dapat %d", rec.Code)
	}
	if got.UserID != 7 || got.Role != domain.RoleAdmin {
		t.Fatalf("claims salah: %+v", got)
	}

	// Tanpa cookie maupun Bearer harus 401.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("tanpa token harus 401, dapat %d", rec2.Code)
	}
}
