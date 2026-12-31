package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/redantworks/antline/internal/pkg/csrf"
)

// SecurityHeaders sends hardening headers on every response, including a
// strict Content-Security-Policy for the JSON API.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// The API serves only JSON: reject all active resources.
		h.Set("Content-Security-Policy",
			"default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// CSRFProtect uses the double-submit cookie pattern: the "csrf_token" cookie
// (sent automatically) must equal the X-CSRF-Token header. A cross-site
// attacker can neither read the cookie nor set a custom header, so forged
// requests always fail. Safe methods (GET/HEAD/OPTIONS) always pass; there
// are no other exceptions because every public flow (OIDC login, callback)
// uses GET.
func CSRFProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			next.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(csrf.CookieName)
		if err != nil || cookie.Value == "" {
			writeAuthError(w, http.StatusForbidden, "csrf cookie missing")
			return
		}
		got := r.Header.Get(csrf.HeaderName)
		if got == "" {
			got = r.FormValue(csrf.FieldName)
		}
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(cookie.Value)) != 1 {
			writeAuthError(w, http.StatusForbidden, "invalid csrf token")
			return
		}
		// Make sure the token holds no unexpected characters.
		if strings.ContainsAny(got, "\r\n") {
			writeAuthError(w, http.StatusForbidden, "invalid csrf token")
			return
		}
		next.ServeHTTP(w, r)
	})
}
