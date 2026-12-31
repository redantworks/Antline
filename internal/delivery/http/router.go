package http

import (
	"net/http"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-chi/chi/v5"
	chiMw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"golang.org/x/oauth2"

	"github.com/redantworks/redantworks-go-boilerplate/internal/delivery/http/handler"
	"github.com/redantworks/redantworks-go-boilerplate/internal/delivery/http/middleware"
	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/jwt"
	"github.com/redantworks/redantworks-go-boilerplate/internal/usecase"
	webui "github.com/redantworks/redantworks-go-boilerplate/web"
)

type Deps struct {
	OIDC     *usecase.OIDCUsecase
	OAuth    *oauth2.Config
	Verify   *oidc.IDTokenVerifier
	Users    *usecase.UserUsecase
	Assets   *usecase.AssetUsecase
	JWT      *jwt.Maker
	CORS     []string
	Frontend string
	// UploadsDir mengaktifkan serve /uploads/* dari disk (driver local).
	// Kosongkan bila driver s3 (URL publik milik S3).
	UploadsDir string

	CookieSecure bool
	CookieDomain string
}

func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(chiMw.RequestID, chiMw.RealIP, chiMw.Logger, chiMw.Recoverer)
	r.Use(middleware.SecurityHeaders)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins: d.CORS,
		AllowedMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders: []string{
			"Accept", "Authorization", "Content-Type", "X-CSRF-Token",
		},
		ExposedHeaders:   []string{"X-Request-Id"},
		AllowCredentials: true,
	}))

	health := &handler.HealthHandler{}
	authH := handler.NewAuthHandler(d.OIDC, d.JWT, d.OAuth, d.Verify, handler.CookieOptions{
		Secure: d.CookieSecure,
		Domain: d.CookieDomain,
	}, d.Frontend)
	userH := handler.NewUserHandler(d.Users)
	assetH := handler.NewAssetHandler(d.Assets)

	r.Get("/health", health.Check)
	if d.UploadsDir != "" {
		r.Handle("/uploads/*", uploadsHandler(d.UploadsDir))
	}
	r.Route("/api/v1", func(r chi.Router) {
		// Auth ditangani provider luar; login & callback memakai GET.
		r.Get("/auth/oidc/login", authH.OIDCLogin)
		r.Get("/auth/callback", authH.Callback)
		r.Get("/auth/csrf", authH.IssueCSRF)

		r.Group(func(r chi.Router) {
			r.Use(middleware.Authenticate(d.JWT))
			r.Use(middleware.CSRFProtect)
			r.Post("/auth/logout", authH.Logout)
			r.Get("/auth/me", authH.Me)
			r.Post("/assets", assetH.Upload)
			r.Patch("/users/me", userH.UpdateProfile)
			r.Get("/users", userH.List)
			r.Get("/users/{id}", userH.Get)

			r.Group(func(r chi.Router) {
				r.Use(middleware.RequireRole(domain.RoleAdmin))
				r.Post("/users", userH.Create)
				r.Patch("/users/{id}", userH.Update)
				r.Delete("/users/{id}", userH.Delete)
			})
		})
	})

	// Frontend ter-embed: rute API/health di atas selalu menang atas
	// wildcard ini, sisanya jatuh ke index.html (SPA fallback).
	// Handle (semua method) agar HEAD/OPTIONS ke aset juga terlayani.
	r.Handle("/*", spaHandler(webui.Dist))
	return r
}
