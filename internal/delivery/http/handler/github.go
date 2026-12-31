package handler

import (
	"crypto/subtle"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/csrf"
)

const (
	appStateCookie = "gh_app_state"
	stateCookieGH  = "gh_state"
	cookiePath     = "/api/v1/github"
	// flowSeconds is how long a GitHub round trip may take.
	flowSeconds = 900
)

func (h *AppHandler) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: cookiePath, Domain: h.cookies.Domain, MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: h.cookies.Secure,
	})
}

// newState issues the anti-forgery value GitHub echoes back.
func (h *AppHandler) newState(w http.ResponseWriter, cookie string) (string, error) {
	state, err := csrf.GenerateToken()
	if err == nil {
		h.setCookie(w, cookie, state, flowSeconds)
	}
	return state, err
}

func checkState(r *http.Request, cookie string) bool {
	c, err := r.Cookie(cookie)
	got := r.URL.Query().Get("state")
	return err == nil && got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(c.Value)) == 1
}

func (h *AppHandler) githubApp(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.GitHubApp(r.Context())
	reply(w, v, err)
}

func (h *AppHandler) manifest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Organization string `json:"organization"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	state, err := h.newState(w, appStateCookie)
	if err != nil {
		Fail(w, err)
		return
	}
	v, err := h.app.Manifest(r.Context(), in.Organization, state)
	reply(w, v, err)
}

func (h *AppHandler) appCallback(w http.ResponseWriter, r *http.Request) {
	if !checkState(r, appStateCookie) {
		Fail(w, domain.ErrForbidden)
		return
	}
	h.setCookie(w, appStateCookie, "", -1)
	if err := h.app.SaveApp(r.Context(), userID(r), r.URL.Query().Get("code")); err != nil {
		Fail(w, err)
		return
	}
	http.Redirect(w, r, h.frontend+"/settings", http.StatusFound)
}

func (h *AppHandler) connect(w http.ResponseWriter, r *http.Request) {
	state, err := h.newState(w, stateCookieGH)
	if err != nil {
		Fail(w, err)
		return
	}
	url, err := h.app.AuthorizeURL(r.Context(), state)
	if err != nil {
		Fail(w, err)
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}

func (h *AppHandler) connectCallback(w http.ResponseWriter, r *http.Request) {
	if !checkState(r, stateCookieGH) {
		Fail(w, domain.ErrForbidden)
		return
	}
	if err := h.app.Connect(r.Context(), userID(r), r.URL.Query().Get("code")); err != nil {
		Fail(w, err)
		return
	}
	h.setCookie(w, stateCookieGH, "", -1)
	http.Redirect(w, r, h.frontend+"/onboarding", http.StatusFound)
}

func (h *AppHandler) install(w http.ResponseWriter, r *http.Request) {
	url, err := h.app.InstallURL(r.Context())
	if err != nil {
		Fail(w, err)
		return
	}
	http.Redirect(w, r, url, http.StatusFound)
}

// Setup is where GitHub returns after an install or an install request. It
// needs no session (an organization owner approving a request may have none)
// and does nothing with what GitHub sends: the query can be forged.
func (h *AppHandler) Setup(w http.ResponseWriter, r *http.Request) {
	to := h.frontend + "/onboarding"
	if r.URL.Query().Get("setup_action") == "request" {
		to += "?install=requested"
	}
	http.Redirect(w, r, to, http.StatusFound)
}

func (h *AppHandler) connection(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.Connection(r.Context(), userID(r))
	reply(w, v, err)
}

func (h *AppHandler) disconnect(w http.ResponseWriter, r *http.Request) {
	replyEmpty(w, h.app.Disconnect(r.Context(), userID(r)))
}

func (h *AppHandler) installations(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.Accounts(r.Context(), userID(r))
	reply(w, v, err)
}

func (h *AppHandler) repos(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		Fail(w, domain.ErrNotFound)
		return
	}
	v, err := h.app.Repos(r.Context(), userID(r), id)
	reply(w, v, err)
}
