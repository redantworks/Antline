package config

import (
	"fmt"
	"os"
	"strconv"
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

	// CookieSecure=true di production agar cookie httpOnly hanya lewat HTTPS.
	CookieSecure bool
	CookieDomain string

	// OIDC: auth ditangani provider luar (Google atau SSO generik).
	OIDCIssuer       string
	OIDCClientID     string
	OIDCClientSecret string
	OIDCRedirectURL  string
	FrontendURL      string
	// AdminEmails: sumber kebenaran peran admin (lowercase).
	AdminEmails map[string]struct{}

	// Storage aset: driver "local" atau "s3".
	StorageDriver string
	UploadsDir    string
	S3Endpoint    string
	S3Region      string
	S3Bucket      string
	S3AccessKey   string
	S3SecretKey   string
	S3PublicURL   string
	S3PathStyle   bool
}

func Load() (*Config, error) {
	_ = godotenv.Load()
	_ = godotenv.Load(".env")

	cfg := &Config{
		AppName:     getEnv("APP_NAME", "redantworks-api"),
		Env:         getEnv("APP_ENV", "development"),
		Port:        getEnv("PORT", "8080"),
		DatabaseURL: getEnv("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/redantworks?sslmode=disable"),
		JWTSecret:   getEnv("JWT_SECRET", "ganti-di-production-min-32-karakter"),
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
		AdminEmails:      ParseAdminEmails(os.Getenv("ADMIN_EMAILS")),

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
		return nil, fmt.Errorf("JWT_SECRET wajib diisi")
	}
	if cfg.OIDCClientID == "" || cfg.OIDCClientSecret == "" || cfg.OIDCRedirectURL == "" {
		return nil, fmt.Errorf("OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URL wajib diisi")
	}
	switch cfg.StorageDriver {
	case "local":
		if cfg.UploadsDir == "" {
			return nil, fmt.Errorf("UPLOADS_DIR wajib diisi untuk STORAGE_DRIVER=local")
		}
	case "s3":
		if cfg.S3Endpoint == "" || cfg.S3Bucket == "" || cfg.S3AccessKey == "" ||
			cfg.S3SecretKey == "" || cfg.S3PublicURL == "" {
			return nil, fmt.Errorf("S3_ENDPOINT, S3_BUCKET, S3_ACCESS_KEY, S3_SECRET_KEY, S3_PUBLIC_URL wajib diisi untuk STORAGE_DRIVER=s3")
		}
	default:
		return nil, fmt.Errorf("STORAGE_DRIVER tidak dikenal: %s (local|s3)", cfg.StorageDriver)
	}
	return cfg, nil
}

// ParseAdminEmails mengubah "a@x.id, b@x.id" jadi set lowercase.
func ParseAdminEmails(s string) map[string]struct{} {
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

func GetIntEnv(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
