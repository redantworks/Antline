package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	AppName string
	Env     string
	Port    string

	DatabaseURL string

	JWTSecret string
	JWTExpiry string

	CORSOrigins []string

	// CookieSecure=true in production so httpOnly cookies travel over HTTPS only.
	CookieSecure bool
	CookieDomain string

	// OIDC: auth is handled by an external provider (Google or generic SSO).
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	OIDCRedirectURL  string
	FrontendURL      string
	// AllowedEmails: who may sign in, as lowercase emails or "@domain" entries.
	// Empty means nobody.
	AllowedEmails map[string]struct{}

	// Asset storage: driver "local" or "s3".
	StorageDriver string
	UploadsDir    string
	S3Endpoint    string
	S3Region      string
	S3Bucket      string
	S3AccessKey   string
	S3SecretKey   string
	S3PublicURL   string
	S3PathStyle   bool

	// MasterKey encrypts stored secrets (32 bytes).
	MasterKey []byte
	DataDir   string
	RunDir    string
}

// RunnerConfig deliberately has no database or key settings.
type RunnerConfig struct {
	Role       string // "agent", "verify" or "install"
	SocketPath string
	HomeDir    string
	CLIDir     string
	// AllowUnisolatedInstall is for development only.
	AllowUnisolatedInstall bool
}

// LoadWorker reads what the worker needs: database, master key, directories.
func LoadWorker() (*Config, error) {
	_ = godotenv.Load() // a missing .env file is normal

	cfg := &Config{
		AppName:     getEnv("APP_NAME", "antline"),
		Env:         getEnv("APP_ENV", "development"),
		DatabaseURL: os.Getenv("DATABASE_URL"),
		DataDir:     getEnv("ANTLINE_DATA_DIR", "/var/lib/antline"),
		RunDir:      runDir(),
	}
	if cfg.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	key, err := base64.StdEncoding.DecodeString(os.Getenv("ANTLINE_MASTER_KEY"))
	if err != nil || len(key) != 32 {
		return nil, errors.New("ANTLINE_MASTER_KEY must be 32 bytes, base64 encoded")
	}
	cfg.MasterKey = key
	return cfg, nil
}

// LoadRunner does not read .env: that file may hold database and key values.
func LoadRunner(role string) (*RunnerConfig, error) {
	cfg := &RunnerConfig{
		Role: role, CLIDir: getEnv("ANTLINE_CLI_DIR", "/opt/antline/cli"),
		AllowUnisolatedInstall: os.Getenv("ANTLINE_ALLOW_INSECURE_INSTALL") == "1",
	}
	if !filepath.IsAbs(cfg.CLIDir) {
		return nil, errors.New("ANTLINE_CLI_DIR must be an absolute path")
	}
	switch role {
	case "agent":
		cfg.SocketPath = AgentSocket(runDir())
	case "verify":
		cfg.SocketPath = VerifySocket(runDir())
	case "install":
		cfg.SocketPath = InstallSocket(runDir())
	default:
		return nil, fmt.Errorf("unknown runner role %q (agent|verify|install)", role)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("home directory: %w", err)
	}
	cfg.HomeDir = home
	return cfg, nil
}

func AgentSocket(runDir string) string { return filepath.Join(runDir, "agent", "runner.sock") }

func VerifySocket(runDir string) string { return filepath.Join(runDir, "verify", "runner.sock") }

func InstallSocket(runDir string) string {
	return filepath.Join(runDir, "install", "installer.sock")
}

func runDir() string { return getEnv("ANTLINE_RUN_DIR", "/run/antline") }

// LoadAPI reads the worker settings plus everything the web server needs.
func LoadAPI() (*Config, error) {
	base, err := LoadWorker()
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		AppName:     base.AppName,
		Env:         base.Env,
		Port:        getEnv("PORT", "8080"),
		DatabaseURL: base.DatabaseURL,
		MasterKey:   base.MasterKey,
		DataDir:     base.DataDir,
		RunDir:      base.RunDir,
		JWTSecret:   os.Getenv("JWT_SECRET"),
		JWTExpiry:   getEnv("JWT_EXPIRY", "24h"),
		CORSOrigins: []string{getEnv("CORS_ORIGIN", "http://localhost:5173")},
		CookieSecure: os.Getenv("APP_ENV") == "production" ||
			os.Getenv("COOKIE_SECURE") == "true",
		CookieDomain: os.Getenv("COOKIE_DOMAIN"),

		OIDCIssuer:       getEnv("OIDC_ISSUER", "https://accounts.google.com"),
		OIDCClientID:     os.Getenv("OIDC_CLIENT_ID"),
		OIDCClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
		OIDCRedirectURL:  os.Getenv("OIDC_REDIRECT_URL"),
		FrontendURL:      getEnv("FRONTEND_URL", "http://localhost:5173"),
		AllowedEmails:    ParseAllowedEmails(os.Getenv("ALLOWED_EMAILS")),

		StorageDriver: getEnv("STORAGE_DRIVER", "local"),
		UploadsDir:    getEnv("UPLOADS_DIR", "./uploads"),
		S3Endpoint:    os.Getenv("S3_ENDPOINT"),
		S3Region:      getEnv("S3_REGION", "us-east-1"),
		S3Bucket:      os.Getenv("S3_BUCKET"),
		S3AccessKey:   os.Getenv("S3_ACCESS_KEY"),
		S3SecretKey:   os.Getenv("S3_SECRET_KEY"),
		S3PublicURL:   os.Getenv("S3_PUBLIC_URL"),
		S3PathStyle:   os.Getenv("S3_PATH_STYLE") != "false",
	}

	if cfg.JWTSecret == "" {
		return nil, fmt.Errorf("JWT_SECRET is required")
	}
	if cfg.OIDCClientID == "" || cfg.OIDCClientSecret == "" || cfg.OIDCRedirectURL == "" {
		return nil, fmt.Errorf("OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URL are required")
	}
	switch cfg.StorageDriver {
	case "local":
		if cfg.UploadsDir == "" {
			return nil, fmt.Errorf("UPLOADS_DIR is required for STORAGE_DRIVER=local")
		}
	case "s3":
		if cfg.S3Endpoint == "" || cfg.S3Bucket == "" || cfg.S3AccessKey == "" ||
			cfg.S3SecretKey == "" || cfg.S3PublicURL == "" {
			return nil, fmt.Errorf("S3_ENDPOINT, S3_BUCKET, S3_ACCESS_KEY, S3_SECRET_KEY, S3_PUBLIC_URL are required for STORAGE_DRIVER=s3")
		}
	default:
		return nil, fmt.Errorf("unknown STORAGE_DRIVER: %s (local|s3)", cfg.StorageDriver)
	}
	return cfg, nil
}

// ParseAllowedEmails turns "a@x.io, @y.io" into a lowercase set.
func ParseAllowedEmails(s string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, e := range strings.Split(s, ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			out[e] = struct{}{}
		}
	}
	return out
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
