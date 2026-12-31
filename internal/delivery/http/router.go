package http

import (
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-chi/chi/v5"
	chiMw "github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"golang.org/x/oauth2"

	"github.com/redantworks/antline/internal/delivery/http/handler"
	"github.com/redantworks/antline/internal/delivery/http/middleware"
	"github.com/redantworks/antline/internal/pkg/jwt"
	"github.com/redantworks/antline/internal/usecase"
	webui "github.com/redantworks/antline/web"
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
	// UploadsDir serves /uploads/* from disk (local driver).
	// Leave empty for the s3 driver, where S3 owns the public URL.
	UploadsDir string

	CookieSecure bool
	CookieDomain string

	App *usecase.App
	// Done is closed at shutdown, to end event streams.
	Done <-chan struct{}
	// StreamPoll and StreamPing override the event stream timing when set.
	StreamPoll, StreamPing time.Duration
}

func NewRouter(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(chiMw.RequestID, chiMw.RealIP, hideCallbackQuery, chiMw.Logger, chiMw.Recoverer)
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

	app := handler.NewAppHandler(d.App, handler.CookieOptions{Secure: d.CookieSecure, Domain: d.CookieDomain}, d.Frontend, d.Done)
	if d.StreamPoll > 0 {
		app.Poll, app.Ping = d.StreamPoll, d.StreamPing
	}

	r.Get("/health", health.Check)
	if d.UploadsDir != "" {
		r.Handle("/uploads/*", uploadsHandler(d.UploadsDir))
	}
	r.Route("/api/v1", func(r chi.Router) {
		// Auth is handled by an external provider; login and callback use GET.
		r.Get("/auth/oidc/login", authH.OIDCLogin)
		r.Get("/auth/callback", authH.Callback)
		r.Get("/auth/csrf", authH.IssueCSRF)
		r.Get("/github/setup", app.Setup)

		r.Group(func(r chi.Router) {
			r.Use(middleware.Authenticate(d.JWT, d.OIDC.Authorize))
			r.Use(middleware.CSRFProtect)
			r.Post("/auth/logout", authH.Logout)
			r.Get("/auth/me", authH.Me)
			r.Post("/assets", assetH.Upload)
			r.Patch("/users/me", userH.UpdateProfile)
			app.Routes(r)
		})
	})

	// Embedded frontend: the API and health routes above always win over this
	// wildcard; everything else falls back to index.html (SPA fallback).
	// Handle (all methods) so HEAD/OPTIONS on assets are served too.
	r.Handle("/*", spaHandler(webui.Dist))
	return r
}

// hideCallbackQuery keeps OAuth and manifest codes out of the request log,
// which prints RequestURI. Handlers read r.URL, which is unchanged.
func hideCallbackQuery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/callback") {
			r.RequestURI = r.URL.Path
		}
		next.ServeHTTP(w, r)
	})
}
