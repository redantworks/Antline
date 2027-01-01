package handler

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/redantworks/antline/internal/delivery/http/middleware"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/usecase"
)

// AppHandler serves the Antline API. All routes need a session.
type AppHandler struct {
	app      *usecase.App
	cookies  CookieOptions
	frontend string
	done     <-chan struct{}

	// Stream timing; tests shorten it.
	Poll, Ping time.Duration
}

func NewAppHandler(app *usecase.App, cookies CookieOptions, frontend string, done <-chan struct{}) *AppHandler {
	return &AppHandler{
		app: app, cookies: cookies, frontend: strings.TrimSuffix(frontend, "/"), done: done,
		Poll: time.Second, Ping: 25 * time.Second,
	}
}

// Routes registers under /api/v1, behind authentication and CSRF.
func (h *AppHandler) Routes(r chi.Router) {
	r.Get("/github/app", h.githubApp)
	r.Post("/github/app/manifest", h.manifest)
	r.Get("/github/app/callback", h.appCallback)
	r.Get("/github/connect", h.connect)
	r.Get("/github/callback", h.connectCallback)
	r.Get("/github/connection", h.connection)
	r.Delete("/github/connection", h.disconnect)
	r.Get("/github/install", h.install)
	r.Get("/github/installations", h.installations)
	r.Get("/github/installations/{id}/repos", h.repos)

	r.Get("/projects", h.projects)
	r.Post("/projects", h.createProject)
	r.Get("/projects/{id}", h.project)
	r.Patch("/projects/{id}", h.updateProject)
	r.Delete("/projects/{id}", h.deleteProject)
	r.Get("/projects/{id}/columns", h.columns)
	r.Put("/projects/{id}/columns", h.replaceColumns)
	r.Get("/projects/{id}/agents", h.agents)
	r.Post("/projects/{id}/agents", h.createAgent)
	r.Patch("/agents/{id}", h.updateAgent)
	r.Delete("/agents/{id}", h.deleteAgent)

	r.Get("/items", h.items)
	r.Get("/items/{id}", h.item)
	r.Patch("/items/{id}", h.updateItem)
	for _, action := range []string{"process", "retry", "cancel"} {
		r.Post("/items/{id}/"+action, h.act(action))
	}
	r.Post("/items/{id}/approve", h.approve)
	r.Post("/items/{id}/send-back", h.sendBack)
	r.Get("/runs/{id}", h.run)
	r.Get("/runs/{id}/events", h.runEvents)
	r.Get("/events", h.boardEvents)

	r.Get("/clis", h.clis)
	r.Post("/clis/scan", h.scan)
	r.Get("/clis/installs", h.installs)
	r.Post("/clis/{name}/install", h.installCLI)
	r.Patch("/clis/{name}", h.setCLIPath)
	r.Post("/clis/{name}/login", h.login)
	r.Post("/clis/{name}/logout", h.logout)
	r.Post("/clis/{name}/oauth", h.startOAuth)
	r.Get("/clis/{name}/oauth/{id}", h.oauthStatus)
	r.Post("/clis/{name}/oauth/{id}/input", h.oauthInput)
	r.Delete("/clis/{name}/oauth/{id}", h.cancelOAuth)
	r.Post("/clis/{name}/test", h.testCLI)

	r.Get("/settings", h.settings)
	r.Patch("/settings", h.updateSettings)
	r.Post("/settings/pause", h.pause)
	r.Get("/activity", h.activity)
	r.Get("/notifications", h.notifications)
	r.Post("/notifications/read", h.readNotifications)
	r.Get("/settings/notifications", h.notifyConfig)
	r.Put("/settings/notifications", h.saveNotifyConfig)
	r.Post("/settings/notifications/test", h.testNotify)
}

// userID is the signed-in user; Authenticate guarantees the claims.
func userID(r *http.Request) uint {
	c, _ := middleware.Claims(r)
	return c.UserID
}

// parseID parses a positive database ID.
func parseID(s string) (uint, bool) {
	n, err := strconv.ParseUint(s, 10, 31)
	return uint(n), err == nil && n > 0
}

// pathID reads {id}; anything else cannot name a resource.
func pathID(w http.ResponseWriter, r *http.Request) (uint, bool) {
	id, ok := parseID(chi.URLParam(r, "id"))
	if !ok {
		Fail(w, domain.ErrNotFound)
	}
	return id, ok
}

// queryID reads an optional ID parameter; 0 when absent.
func queryID(w http.ResponseWriter, r *http.Request, name string) (uint, bool) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return 0, true
	}
	id, ok := parseID(s)
	if !ok {
		Fail(w, domain.ErrInvalidInput)
	}
	return id, ok
}

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		Fail(w, err)
		return
	}
	OK(w, v)
}

func replyCreated(w http.ResponseWriter, v any, err error) {
	if err != nil {
		Fail(w, err)
		return
	}
	Created(w, v)
}

func replyEmpty(w http.ResponseWriter, err error) {
	if err != nil {
		Fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
