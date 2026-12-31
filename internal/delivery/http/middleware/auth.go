package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/jwt"
)

type ctxKey string

const claimsKey ctxKey = "claims"

const authCookie = "access_token"

// Authenticate accepts a Bearer token OR the httpOnly "access_token" cookie.
// authorize is asked on every request, so that removing a user ends the session.
// It does not import the handler package, to avoid an import cycle.
func Authenticate(m *jwt.Maker, authorize func(userID uint) error) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := ""
			if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
				token = strings.TrimPrefix(h, "Bearer ")
			} else if c, err := r.Cookie(authCookie); err == nil {
				token = c.Value
			}
			if token == "" {
				writeAuthError(w, http.StatusUnauthorized, domain.ErrUnauthorized.Error())
				return
			}
			claims, err := m.Verify(token)
			if err != nil {
				writeAuthError(w, http.StatusUnauthorized, domain.ErrUnauthorized.Error())
				return
			}
			switch err := authorize(claims.UserID); {
			case errors.Is(err, domain.ErrUnauthorized):
				writeAuthError(w, http.StatusUnauthorized, domain.ErrUnauthorized.Error())
				return
			case err != nil:
				log.Printf("authorize user %d: %v", claims.UserID, err)
				writeAuthError(w, http.StatusInternalServerError, "internal server error")
				return
			}
			ctx := context.WithValue(r.Context(), claimsKey, claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func Claims(r *http.Request) (domain.AuthClaims, bool) {
	c, ok := r.Context().Value(claimsKey).(domain.AuthClaims)
	return c, ok
}

func writeAuthError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
}
