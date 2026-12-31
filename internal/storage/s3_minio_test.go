package storage

import (
	"context"
	"os"
	"testing"
)

// TestS3MinIO memakai MinIO lokal sebagai S3-compatible.
// Jalan hanya bila TEST_MINIO=1, mis:
// TEST_MINIO=1 MINIO_ENDPOINT=http://localhost:9000 go test ./internal/storage/ -run TestS3MinIO -v
func TestS3MinIO(t *testing.T) {
	if os.Getenv("TEST_MINIO") == "" {
		t.Skip("tanpa TEST_MINIO=1")
	}
	endpoint := os.Getenv("MINIO_ENDPOINT")
	if endpoint == "" {
		endpoint = "http://localhost:9000"
	}
	ctx := context.Background()
	s, err := NewS3(ctx, S3Config{
		Endpoint:  endpoint,
		Region:    "us-east-1",
		Bucket:    "test-assets",
		AccessKey: "minioadmin",
		SecretKey: "minioadmin",
		PublicURL: endpoint + "/test-assets",
		PathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureBucket(ctx); err != nil {
		t.Fatal(err)
	}
	key := "avatar/123e4567-e89b-12d3-a456-426614174000.webp"
	data := []byte("RIFFxxxxWEBP-palsu")

	if err := s.Put(ctx, key, data, "image/webp"); err != nil {
		t.Fatal(err)
	}
	ok, err := s.Exists(ctx, key)
	if err != nil || !ok {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
	if got := s.URL(key); got != endpoint+"/test-assets/"+key {
		t.Fatalf("URL = %q", got)
	}
	if err := s.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	ok, _ = s.Exists(ctx, key)
	if ok {
		t.Fatal("setelah Delete harus false")
	}
}
