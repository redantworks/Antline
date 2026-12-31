package storage

import (
	"context"
	"testing"
)

func TestLocalRoundTrip(t *testing.T) {
	dir := t.TempDir()
	l := NewLocal(dir, "/uploads")
	ctx := context.Background()
	key := "avatar/123e4567-e89b-12d3-a456-426614174000.webp"
	data := []byte("webp-palsu")

	if err := l.Put(ctx, key, data, "image/webp"); err != nil {
		t.Fatal(err)
	}
	ok, err := l.Exists(ctx, key)
	if err != nil || !ok {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
	if got := l.URL(key); got != "/uploads/"+key {
		t.Fatalf("URL = %q", got)
	}
	ok, _ = l.Exists(ctx, "avatar/123e4567-e89b-12d3-a456-426614174001.webp")
	if ok {
		t.Fatal("file yang tidak ada harus false")
	}
	if err := l.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	ok, _ = l.Exists(ctx, key)
	if ok {
		t.Fatal("setelah Delete harus false")
	}
}

func TestLocalRejectsTraversal(t *testing.T) {
	l := NewLocal(t.TempDir(), "/uploads")
	ctx := context.Background()
	for _, key := range []string{
		"../evil.webp",
		"avatar/../../etc/passwd",
		"avatar/x.png",
		"avatar/bukan-uuid.webp",
		"",
	} {
		if ValidKey(key) {
			t.Fatalf("%q lolos ValidKey", key)
		}
		if err := l.Put(ctx, key, []byte("x"), "image/webp"); err == nil {
			t.Fatalf("Put %q harus gagal", key)
		}
		if ok, _ := l.Exists(ctx, key); ok {
			t.Fatalf("Exists %q harus false", key)
		}
	}
}
