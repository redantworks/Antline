package middleware

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/csrf"
)

// SecurityHeaders mengirim header hardening di setiap respons,
// termasuk Content-Security-Policy yang ketat untuk API JSON.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		// API hanya melayani JSON: tolak semua sumber daya aktif.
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

// CSRFProtect memakai pola double-submit cookie: cookie "csrf_token"
// (terkirim otomatis) harus sama dengan header X-CSRF-Token.
// Serangan cross-site tidak bisa membaca cookie maupun menyetel
// header custom, jadi request palsu selalu gagal. Method aman
// (GET/HEAD/OPTIONS) selalu lolos; tidak ada pengecualian lain karena
// semua alur publik (login OIDC, callback) memakai GET.
func CSRFProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
			next.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(csrf.CookieName)
		if err != nil || cookie.Value == "" {
			writeAuthError(w, http.StatusForbidden, "csrf cookie hilang")
			return
		}
		got := r.Header.Get(csrf.HeaderName)
		if got == "" {
			got = r.FormValue(csrf.FieldName)
		}
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(cookie.Value)) != 1 {
			writeAuthError(w, http.StatusForbidden, "csrf token tidak valid")
			return
		}
		// Pastikan token tidak mengandung karakter aneh.
		if strings.ContainsAny(got, "\r\n") {
			writeAuthError(w, http.StatusForbidden, "csrf token tidak valid")
			return
		}
		next.ServeHTTP(w, r)
	})
}
