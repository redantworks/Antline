package csrf

import (
	"crypto/rand"
	"encoding/base64"
)

const (
	// CookieName menyimpan token CSRF (bisa dibaca JS untukSPA).
	CookieName = "csrf_token"
	// HeaderName yang wajib dikirim frontend tiap request unsafe.
	HeaderName = "X-CSRF-Token"
	// FieldName alternatif via form.
	FieldName = "csrf_token"
)

// GenerateToken membuat token acak 32 byte (base64url, 43 char).
func GenerateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
