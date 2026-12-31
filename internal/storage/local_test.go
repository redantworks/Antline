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
	data := []byte("fake-webp")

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
		t.Fatal("missing file must be false")
	}
	if err := l.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	ok, _ = l.Exists(ctx, key)
	if ok {
		t.Fatal("must be false after Delete")
	}
}

func TestLocalRejectsTraversal(t *testing.T) {
	l := NewLocal(t.TempDir(), "/uploads")
	ctx := context.Background()
	for _, key := range []string{
		"../evil.webp",
		"avatar/../../etc/passwd",
		"avatar/x.png",
		"avatar/not-a-uuid.webp",
		"",
	} {
		if ValidKey(key) {
			t.Fatalf("%q passed ValidKey", key)
		}
		if err := l.Put(ctx, key, []byte("x"), "image/webp"); err == nil {
			t.Fatalf("Put %q must fail", key)
		}
		if ok, _ := l.Exists(ctx, key); ok {
			t.Fatalf("Exists %q must be false", key)
		}
	}
}
