package handler

import (
	"net/http"
	"strconv"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/usecase"
)

func (h *AppHandler) settings(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.Settings(r.Context(), userID(r))
	reply(w, v, err)
}

func (h *AppHandler) updateSettings(w http.ResponseWriter, r *http.Request) {
	var in usecase.SettingsPatch
	if decodeStrict(w, r, &in) {
		v, err := h.app.UpdateSettings(r.Context(), userID(r), in)
		reply(w, v, err)
	}
}

func (h *AppHandler) pause(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paused *bool `json:"paused"`
	}
	if !decodeStrict(w, r, &in) {
		return
	}
	if in.Paused == nil {
		Fail(w, domain.ErrInvalidInput)
		return
	}
	v, err := h.app.Pause(r.Context(), userID(r), *in.Paused)
	reply(w, v, err)
}

func (h *AppHandler) activity(w http.ResponseWriter, r *http.Request) {
	project, ok := queryID(w, r, "project_id")
	if !ok {
		return
	}
	before, ok := queryID(w, r, "before")
	if !ok {
		return
	}
	limit := 0
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n == 0 {
			Fail(w, domain.ErrInvalidInput)
			return
		}
		limit = n
	}
	v, err := h.app.Activity(r.Context(), userID(r), project, before, limit)
	reply(w, v, err)
}
