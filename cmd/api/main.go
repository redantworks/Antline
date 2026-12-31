package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/redantworks/redantworks-go-boilerplate/internal/config"
	delivery "github.com/redantworks/redantworks-go-boilerplate/internal/delivery/http"
	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/jwt"
	"github.com/redantworks/redantworks-go-boilerplate/internal/repository"
	"github.com/redantworks/redantworks-go-boilerplate/internal/storage"
	"github.com/redantworks/redantworks-go-boilerplate/internal/usecase"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	db, err := repository.NewDB(cfg.DatabaseURL, cfg.Env == "development")
	if err != nil {
		log.Fatalf("database: %v", err)
	}

	tokens, err := jwt.New(cfg.JWTSecret, cfg.JWTExpiry)
	if err != nil {
		log.Fatalf("jwt: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	provider, err := oidc.NewProvider(ctx, cfg.OIDCIssuer)
	if err != nil {
		log.Fatalf("oidc discovery %s: %v", cfg.OIDCIssuer, err)
	}
	oauthCfg := &oauth2.Config{
		ClientID:     cfg.OIDCClientID,
		ClientSecret: cfg.OIDCClientSecret,
		RedirectURL:  cfg.OIDCRedirectURL,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.OIDCClientID})

	var store storage.Storage
	sctx, scancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer scancel()
	switch cfg.StorageDriver {
	case "s3":
		s3store, err := storage.NewS3(sctx, storage.S3Config{
			Endpoint: cfg.S3Endpoint, Region: cfg.S3Region, Bucket: cfg.S3Bucket,
			AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey,
			PublicURL: cfg.S3PublicURL, PathStyle: cfg.S3PathStyle,
		})
		if err != nil {
			log.Fatalf("storage s3: %v", err)
		}
		if err := s3store.EnsureBucket(sctx); err != nil {
			log.Fatalf("storage bucket: %v", err)
		}
		store = s3store
	default:
		store = storage.NewLocal(cfg.UploadsDir, "/uploads")
	}

	users := repository.NewUserRepository(db)
	oidcUC := usecase.NewOIDCUsecase(users, cfg.AdminEmails)
	userUC := usecase.NewUserUsecase(users, store)
	assetUC := usecase.NewAssetUsecase(store)

	uploadsDir := ""
	if cfg.StorageDriver == "local" {
		uploadsDir = cfg.UploadsDir
	}
	r := delivery.NewRouter(delivery.Deps{
		OIDC: oidcUC, OAuth: oauthCfg, Verify: verifier,
		Users: userUC, Assets: assetUC, JWT: tokens, CORS: cfg.CORSOrigins,
		Frontend: cfg.FrontendURL, UploadsDir: uploadsDir,
		CookieSecure: cfg.CookieSecure, CookieDomain: cfg.CookieDomain,
	})

	addr := fmt.Sprintf(":%s", cfg.Port)
	log.Printf("%s listening on %s (%s)", cfg.AppName, addr, cfg.Env)
	log.Fatal(http.ListenAndServe(addr, r))
}
