package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redantworks/antline/internal/domain"
)

func setEnv(t *testing.T, issuer, dsn string) {
	t.Helper()
	t.Chdir(t.TempDir())
	for k, v := range map[string]string{
		"DATABASE_URL":       dsn,
		"JWT_SECRET":         strings.Repeat("s", 32),
		"ANTLINE_MASTER_KEY": base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"ANTLINE_RUN_DIR":    t.TempDir(),
		"OIDC_ISSUER":        issuer,
		"OIDC_CLIENT_ID":     "id",
		"OIDC_CLIENT_SECRET": "x",
		"OIDC_REDIRECT_URL":  "http://localhost/cb",
		"STORAGE_DRIVER":     "local",
		"ALLOWED_EMAILS":     "",
		"APP_ENV":            "test",
	} {
		t.Setenv(k, v)
	}
}

func issuer(t *testing.T) string {
	t.Helper()
	var url string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer": url, "authorization_endpoint": url + "/a",
			"token_endpoint": url + "/t", "jwks_uri": url + "/k",
		})
	}))
	url = srv.URL
	t.Cleanup(srv.Close)
	return url
}

func TestRunUsage(t *testing.T) {
	for _, args := range [][]string{
		nil, {"nope"}, {"api", "x"}, {"worker", "x"}, {"runner", "--bad"}, {"runner", "--role=agent", "x"},
	} {
		if err := run(context.Background(), args); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestSubcommandsFailWithoutConfig(t *testing.T) {
	setEnv(t, "", "")
	for _, args := range [][]string{{"api"}, {"worker"}, {"runner"}, {"runner", "--role=root"}} {
		if err := run(context.Background(), args); err == nil || !strings.HasPrefix(err.Error(), "config: ") {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// Config that loads but cannot be served must fail, not exit cleanly.
func TestWorkerAndRunnerStartupErrors(t *testing.T) {
	setEnv(t, "", "host=127.0.0.1 port=1 connect_timeout=2")
	if err := run(context.Background(), []string{"worker"}); err == nil || !strings.HasPrefix(err.Error(), "database: ") {
		t.Fatalf("worker: %v", err)
	}
	// The socket directory does not exist: systemd creates it in production.
	for _, role := range []string{"agent", "verify"} {
		if err := run(context.Background(), []string{"runner", "--role", role}); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("%s: %v", role, err)
		}
	}
}

func TestAPIStartupErrors(t *testing.T) {
	setEnv(t, "", "host=127.0.0.1 port=1 connect_timeout=2")
	if err := run(context.Background(), []string{"api"}); err == nil || !strings.HasPrefix(err.Error(), "database: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestAPIServesUntilCanceled(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ln := listen(t)
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	setEnv(t, issuer(t)+"/missing-issuer", dsn)
	if err := run(context.Background(), []string{"api"}); err == nil || !strings.HasPrefix(err.Error(), "oidc") {
		t.Fatalf("err = %v", err)
	}
	setEnv(t, issuer(t), dsn)
	for k, v := range map[string]string{
		"STORAGE_DRIVER": "s3", "S3_ENDPOINT": "http://127.0.0.1:1", "S3_BUCKET": "b",
		"S3_ACCESS_KEY": "a", "S3_SECRET_KEY": "x", "S3_PUBLIC_URL": "http://127.0.0.1:1/b",
	} {
		t.Setenv(k, v)
	}
	if err := run(context.Background(), []string{"api"}); err == nil || !strings.HasPrefix(err.Error(), "storage") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("STORAGE_DRIVER", "local")
	t.Setenv("PORT", fmt.Sprint(port))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"api"}) }()

	client := http.Client{Timeout: time.Second}
	url := fmt.Sprintf("http://127.0.0.1:%d/health", port)
	var status int
	for deadline := time.Now().Add(20 * time.Second); status == 0 && time.Now().Before(deadline); {
		if res, err := client.Get(url); err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			status = res.StatusCode
		} else {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if status != http.StatusOK {
		t.Fatalf("health status %d", status)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("run: %v", err)
	}
}
