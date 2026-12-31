package handler

import (
	"net/http"
	"time"

	"github.com/redantworks/antline/internal/usecase"
)

func (h *AppHandler) items(w http.ResponseWriter, r *http.Request) {
	if project, ok := queryID(w, r, "project_id"); ok {
		v, err := h.app.Items(r.Context(), userID(r), project, time.Time{})
		reply(w, v, err)
	}
}

func (h *AppHandler) item(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		v, err := h.app.Item(r.Context(), userID(r), id)
		reply(w, v, err)
	}
}

func (h *AppHandler) updateItem(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	var in usecase.ItemPatch
	if ok && decodeStrict(w, r, &in) {
		v, err := h.app.UpdateItem(r.Context(), userID(r), id, in)
		reply(w, v, err)
	}
}

func (h *AppHandler) act(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(w, r)
		if ok && decodeStrict(w, r, &struct{}{}) {
			v, err := h.app.Act(r.Context(), userID(r), id, action)
			reply(w, v, err)
		}
	}
}

func (h *AppHandler) approve(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	var in struct {
		HeadSHA string `json:"head_sha"`
	}
	if ok && decodeStrict(w, r, &in) {
		v, err := h.app.Approve(r.Context(), userID(r), id, in.HeadSHA)
		reply(w, v, err)
	}
}

func (h *AppHandler) sendBack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	var in struct {
		Note string `json:"note"`
	}
	if ok && decodeStrict(w, r, &in) {
		v, err := h.app.SendBack(r.Context(), userID(r), id, in.Note)
		reply(w, v, err)
	}
}

func (h *AppHandler) run(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		v, err := h.app.Run(r.Context(), userID(r), id)
		reply(w, v, err)
	}
}
