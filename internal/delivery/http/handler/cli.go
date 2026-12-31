package handler

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/redantworks/antline/internal/agentcli"
	"github.com/redantworks/antline/internal/domain"
)

func cliName(r *http.Request) domain.CLIName { return domain.CLIName(chi.URLParam(r, "name")) }

func (h *AppHandler) clis(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.CLIs(r.Context())
	reply(w, v, err)
}

func (h *AppHandler) scan(w http.ResponseWriter, r *http.Request) {
	if decodeStrict(w, r, &struct{}{}) {
		v, err := h.app.Scan(r.Context())
		reply(w, v, err)
	}
}

func (h *AppHandler) setCLIPath(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ManualPath *string `json:"manual_path"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	if in.ManualPath == nil {
		Fail(w, domain.ErrInvalidInput)
		return
	}
	v, err := h.app.SetCLIPath(r.Context(), userID(r), cliName(r), *in.ManualPath)
	reply(w, v, err)
}

// login passes the credential through; it is never logged.
func (h *AppHandler) login(w http.ResponseWriter, r *http.Request) {
	var in agentcli.Credential
	if decodeStrict(w, r, &in) {
		v, err := h.app.Login(r.Context(), userID(r), cliName(r), in)
		reply(w, v, err)
	}
}

func (h *AppHandler) logout(w http.ResponseWriter, r *http.Request) {
	if decodeStrict(w, r, &struct{}{}) {
		v, err := h.app.Logout(r.Context(), userID(r), cliName(r))
		reply(w, v, err)
	}
}

func (h *AppHandler) startOAuth(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Provider string `json:"provider"`
	}
	if decodeStrict(w, r, &in) {
		v, err := h.app.StartOAuth(r.Context(), userID(r), cliName(r), in.Provider)
		reply(w, v, err)
	}
}

func (h *AppHandler) oauthStatus(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.OAuthStatus(r.Context(), cliName(r), chi.URLParam(r, "id"))
	w.Header().Set("Cache-Control", "no-store") // holds a device code
	reply(w, v, err)
}

// oauthInput passes the pasted code through; it is never logged.
func (h *AppHandler) oauthInput(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Input string `json:"input"`
	}
	if decodeStrict(w, r, &in) {
		replyEmpty(w, h.app.OAuthInput(r.Context(), cliName(r), chi.URLParam(r, "id"), in.Input))
	}
}

func (h *AppHandler) cancelOAuth(w http.ResponseWriter, r *http.Request) {
	if decodeStrict(w, r, &struct{}{}) {
		replyEmpty(w, h.app.CancelOAuth(r.Context(), cliName(r), chi.URLParam(r, "id")))
	}
}

func (h *AppHandler) installs(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.Installs(r.Context())
	reply(w, v, err)
}

// install takes only the CLI name in the path; any field in the body is refused.
func (h *AppHandler) installCLI(w http.ResponseWriter, r *http.Request) {
	if decodeStrict(w, r, &struct{}{}) {
		v, err := h.app.Install(r.Context(), userID(r), cliName(r))
		reply(w, v, err)
	}
}

func (h *AppHandler) testCLI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model string `json:"model"`
	}
	if decodeStrict(w, r, &in) {
		v, err := h.app.Test(r.Context(), userID(r), cliName(r), in.Model)
		reply(w, v, err)
	}
}
