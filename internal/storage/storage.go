package storage

import (
	"context"
	"regexp"
)

// Storage hides the difference between the local and S3-compatible backends.
// Keys are always "<type>/<uuid>.webp" (without the /uploads prefix).
type Storage interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Exists(ctx context.Context, key string) (bool, error)
	Delete(ctx context.Context, key string) error
	// URL turns a key into a public URL usable in <img>.
	URL(key string) string
}

// keyPattern rejects traversal: only "<type>/<uuid>.webp".
var keyPattern = regexp.MustCompile(`^[a-z]{1,16}/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.webp$`)

// ValidKey reports whether the key is server-generated (safe from traversal).
func ValidKey(key string) bool {
	return keyPattern.MatchString(key)
}
