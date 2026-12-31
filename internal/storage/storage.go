package storage

import (
	"context"
	"regexp"
)

// Storage menyembunyikan beda backend lokal vs S3-compatible.
// Key selalu "<type>/<uuid>.webp" (tanpa prefix /uploads).
type Storage interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Exists(ctx context.Context, key string) (bool, error)
	Delete(ctx context.Context, key string) error
	// URL mengubah key jadi URL publik yang bisa dipasang di <img>.
	URL(key string) string
}

// keyPattern menolak traversal: hanya "<type>/<uuid>.webp".
var keyPattern = regexp.MustCompile(`^[a-z]{1,16}/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.webp$`)

// ValidKey memastikan key bentukan server (aman dari traversal).
func ValidKey(key string) bool {
	return keyPattern.MatchString(key)
}
