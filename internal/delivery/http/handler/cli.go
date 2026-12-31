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

func (h *AppHandler) testCLI(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model string `json:"model"`
	}
	if decodeStrict(w, r, &in) {
		v, err := h.app.Test(r.Context(), userID(r), cliName(r), in.Model)
		reply(w, v, err)
	}
}
