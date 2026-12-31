package storage

import (
	"context"
	"os"
	"testing"
)

// TestS3MinIO uses a local MinIO as the S3-compatible service.
// It runs only when TEST_MINIO=1, e.g.:
// TEST_MINIO=1 MINIO_ENDPOINT=http://localhost:9000 go test ./internal/storage/ -run TestS3MinIO -v
func TestS3MinIO(t *testing.T) {
	if os.Getenv("TEST_MINIO") == "" {
		t.Skip("TEST_MINIO=1 not set")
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
	data := []byte("RIFFxxxxWEBP-fake")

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
		t.Fatal("must be false after Delete")
	}
}
