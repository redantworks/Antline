package csrf

import (
	"crypto/rand"
	"encoding/base64"
)

const (
	// CookieName holds the CSRF token (readable by the SPA's JS).
	CookieName = "csrf_token"
	// HeaderName must be sent by the frontend on every unsafe request.
	HeaderName = "X-CSRF-Token"
	// FieldName is the form alternative.
	FieldName = "csrf_token"
)

// GenerateToken creates a random 32-byte token (base64url, 43 chars).
func GenerateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
