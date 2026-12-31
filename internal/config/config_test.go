package config

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseAllowedEmails(t *testing.T) {
	got := ParseAllowedEmails(" Ann@X.io ,,@Team.dev,")
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2: %v", len(got), got)
	}
	for _, e := range []string{"ann@x.io", "@team.dev"} {
		if _, ok := got[e]; !ok {
			t.Fatalf("%s missing (must be lowercase): %v", e, got)
		}
	}
	if len(ParseAllowedEmails("")) != 0 {
		t.Fatal("empty string must give an empty set")
	}
}

var masterKey = bytes.Repeat([]byte{7}, 32)

// setRequired also moves to an empty directory so no local .env leaks in.
func setRequired(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for k, v := range map[string]string{
		"DATABASE_URL":       "host=db.test dbname=x",
		"JWT_SECRET":         "test-secret-at-least-16-chars",
		"OIDC_CLIENT_ID":     "id",
		"OIDC_CLIENT_SECRET": "secret",
		"OIDC_REDIRECT_URL":  "http://localhost/cb",
		"ANTLINE_MASTER_KEY": base64.StdEncoding.EncodeToString(masterKey),
		"ANTLINE_DATA_DIR":   "",
		"ANTLINE_RUN_DIR":    "",
		"STORAGE_DRIVER":     "local",
		"ALLOWED_EMAILS":     "",
	} {
		t.Setenv(k, v)
	}
}

func TestLoadAPIRequired(t *testing.T) {
	for name, value := range map[string]string{
		"DATABASE_URL": "", "JWT_SECRET": "", "OIDC_CLIENT_ID": "",
		"ANTLINE_MASTER_KEY": "", "STORAGE_DRIVER": "ftp",
	} {
		setRequired(t)
		t.Setenv(name, value)
		if _, err := LoadAPI(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%q: err = %v", name, value, err)
		}
	}
}

func TestLoadAPI(t *testing.T) {
	setRequired(t)
	cfg, err := LoadAPI()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.AllowedEmails) != 0 {
		t.Fatalf("unset ALLOWED_EMAILS must allow nobody: %v", cfg.AllowedEmails)
	}
	if !bytes.Equal(cfg.MasterKey, masterKey) || cfg.DataDir != "/var/lib/antline" || cfg.RunDir != "/run/antline" {
		t.Fatalf("got %v %q %q", cfg.MasterKey, cfg.DataDir, cfg.RunDir)
	}
	t.Setenv("ALLOWED_EMAILS", "@team.dev")
	t.Setenv("STORAGE_DRIVER", "s3")
	if _, err := LoadAPI(); err == nil {
		t.Fatal("s3 without its settings must fail")
	}
	for _, k := range []string{"S3_ENDPOINT", "S3_BUCKET", "S3_ACCESS_KEY", "S3_SECRET_KEY", "S3_PUBLIC_URL"} {
		t.Setenv(k, "x")
	}
	if cfg, err = LoadAPI(); err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.AllowedEmails["@team.dev"]; !ok {
		t.Fatalf("entry missing: %v", cfg.AllowedEmails)
	}
}

func TestMasterKeyFormat(t *testing.T) {
	for _, bad := range []string{"not base64!", base64.StdEncoding.EncodeToString(masterKey[:31])} {
		setRequired(t)
		t.Setenv("ANTLINE_MASTER_KEY", bad)
		_, err := LoadWorker()
		if err == nil || strings.Contains(err.Error(), bad) {
			t.Fatalf("%q must fail without echoing the value: %v", bad, err)
		}
	}
}

func TestLoadWorkerNeedsNoWebSettings(t *testing.T) {
	setRequired(t)
	t.Setenv("JWT_SECRET", "")
	t.Setenv("OIDC_CLIENT_ID", "")
	t.Setenv("ANTLINE_DATA_DIR", "/srv/a")
	cfg, err := LoadWorker()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != "/srv/a" || cfg.DatabaseURL == "" || len(cfg.MasterKey) != 32 {
		t.Fatalf("got %+v", cfg)
	}
	t.Setenv("DATABASE_URL", "")
	if _, err := LoadWorker(); err == nil {
		t.Fatal("worker needs DATABASE_URL")
	}
}

func TestLoadRunnerNeedsNoDatabaseOrKey(t *testing.T) {
	setRequired(t)
	t.Setenv("DATABASE_URL", "")
	t.Setenv("ANTLINE_MASTER_KEY", "")
	t.Setenv("ANTLINE_RUN_DIR", "/tmp/r")
	t.Setenv("HOME", "/home/agent")
	for role, socket := range map[string]string{"agent": AgentSocket("/tmp/r"), "verify": VerifySocket("/tmp/r")} {
		cfg, err := LoadRunner(role)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Role != role || cfg.SocketPath != socket || cfg.HomeDir != "/home/agent" {
			t.Fatalf("got %+v", cfg)
		}
	}
	if AgentSocket("/r") != "/r/agent/runner.sock" || VerifySocket("/r") != "/r/verify/runner.sock" {
		t.Fatal("socket paths")
	}
	if _, err := LoadRunner("root"); err == nil {
		t.Fatal("unknown role accepted")
	}
	t.Setenv("HOME", "")
	if _, err := LoadRunner("agent"); err == nil {
		t.Fatal("missing HOME accepted")
	}
}
