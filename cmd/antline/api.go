package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/redantworks/antline/internal/config"
	delivery "github.com/redantworks/antline/internal/delivery/http"
	"github.com/redantworks/antline/internal/orchestrator"
	"github.com/redantworks/antline/internal/pkg/jwt"
	"github.com/redantworks/antline/internal/repository"
	"github.com/redantworks/antline/internal/runner"
	"github.com/redantworks/antline/internal/storage"
	"github.com/redantworks/antline/internal/usecase"
)

// runAPI serves the web app and HTTP API until ctx is canceled.
func runAPI(ctx context.Context) error {
	cfg, err := config.LoadAPI()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	db, err := repository.NewDB(cfg.DatabaseURL, cfg.Env == "development")
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}

	tokens, err := jwt.New(cfg.JWTSecret, cfg.JWTExpiry)
	if err != nil {
		return fmt.Errorf("jwt: %w", err)
	}

	octx, ocancel := context.WithTimeout(ctx, 15*time.Second)
	defer ocancel()
	provider, err := oidc.NewProvider(octx, cfg.OIDCIssuer)
	if err != nil {
		return fmt.Errorf("oidc discovery %s: %w", cfg.OIDCIssuer, err)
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
	sctx, scancel := context.WithTimeout(ctx, 15*time.Second)
	defer scancel()
	switch cfg.StorageDriver {
	case "s3":
		s3store, err := storage.NewS3(sctx, storage.S3Config{
			Endpoint: cfg.S3Endpoint, Region: cfg.S3Region, Bucket: cfg.S3Bucket,
			AccessKey: cfg.S3AccessKey, SecretKey: cfg.S3SecretKey,
			PublicURL: cfg.S3PublicURL, PathStyle: cfg.S3PathStyle,
		})
		if err != nil {
			return fmt.Errorf("storage s3: %w", err)
		}
		if err := s3store.EnsureBucket(sctx); err != nil {
			return fmt.Errorf("storage bucket: %w", err)
		}
		store = s3store
	default:
		store = storage.NewLocal(cfg.UploadsDir, "/uploads")
	}

	app, err := newApp(cfg, repository.NewStore(db))
	if err != nil {
		return err
	}
	users := repository.NewUserRepository(db)
	oidcUC := usecase.NewOIDCUsecase(users, cfg.AllowedEmails)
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
		App: app, Done: ctx.Done(),
	})

	if len(cfg.AllowedEmails) == 0 {
		log.Print("warning: ALLOWED_EMAILS is empty, every sign-in will be rejected")
	}

	warnIsolation(cfg.RunDir)

	addr := fmt.Sprintf(":%s", cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	log.Printf("%s listening on %s (%s)", cfg.AppName, addr, cfg.Env)
	if err := serve(ctx, newServer(r), ln, shutdownTimeout); err != nil {
		return fmt.Errorf("server: %w", err)
	}
	return nil
}

// warnIsolation logs when a runner socket is not protected from its jobs.
func warnIsolation(runDir string) {
	for _, socket := range []string{config.AgentSocket(runDir), config.VerifySocket(runDir)} {
		if !runner.SocketIsolated(socket) {
			log.Printf("warning: runner isolation is off for %s: jobs can reach the runner and forge results (development only)", socket)
		}
	}
}

func newApp(cfg *config.Config, store repository.Store) (*usecase.App, error) {
	s, err := newServices(cfg, store)
	if err != nil {
		return nil, err
	}
	return &usecase.App{
		Store: s.store, GitHub: s.github, Agents: s.agents, Box: s.box,
		Notifier:     usecase.NewNotifier(s.store, s.box, cfg.FrontendURL),
		Installer:    runner.NewInstallerClient(config.InstallSocket(cfg.RunDir)),
		Orchestrator: orchestrator.New(s.deps), Mirrors: s.deps.Mirrors, FrontendURL: cfg.FrontendURL,
	}, nil
}
