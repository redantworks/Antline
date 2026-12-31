package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// Local stores files in a directory on disk and serves them under a URL
// prefix (e.g. /uploads).
type Local struct {
	root   string
	prefix string
}

func NewLocal(root, prefix string) *Local {
	return &Local{
		root:   root,
		prefix: "/" + strings.Trim(prefix, "/"),
	}
}

func (l *Local) path(key string) (string, bool) {
	if !ValidKey(key) {
		return "", false
	}
	// filepath.Join plus a prefix check closes remaining traversal gaps.
	p := filepath.Join(l.root, filepath.FromSlash(key))
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	rootAbs, err := filepath.Abs(l.root)
	if err != nil {
		return "", false
	}
	if abs != rootAbs && !strings.HasPrefix(abs, rootAbs+string(os.PathSeparator)) {
		return "", false
	}
	return abs, true
}

func (l *Local) Put(_ context.Context, key string, data []byte, _ string) error {
	p, ok := l.path(key)
	if !ok {
		return os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

func (l *Local) Exists(_ context.Context, key string) (bool, error) {
	p, ok := l.path(key)
	if !ok {
		return false, nil
	}
	st, err := os.Stat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return !st.IsDir(), nil
}

func (l *Local) Delete(_ context.Context, key string) error {
	p, ok := l.path(key)
	if !ok {
		return os.ErrInvalid
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (l *Local) URL(key string) string {
	return l.prefix + "/" + key
}
