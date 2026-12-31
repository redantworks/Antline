package main

import (
	"context"
	"encoding/base64"
	"os"
	"testing"
	"time"
)

func TestRunWorkerStartsAndStops(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("ANTLINE_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("ANTLINE_DATA_DIR", t.TempDir())
	t.Setenv("ANTLINE_RUN_DIR", t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := runWorker(ctx); err != nil {
		t.Fatal(err)
	}
}
