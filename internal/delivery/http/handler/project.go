package handler

import (
	"net/http"

	"github.com/redantworks/antline/internal/usecase"
)

func (h *AppHandler) projects(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.Projects(r.Context(), userID(r))
	reply(w, v, err)
}

func (h *AppHandler) createProject(w http.ResponseWriter, r *http.Request) {
	var in usecase.NewProject
	if decodeStrict(w, r, &in) {
		v, err := h.app.CreateProject(r.Context(), userID(r), in)
		replyCreated(w, v, err)
	}
}

func (h *AppHandler) project(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		v, err := h.app.Project(r.Context(), userID(r), id)
		reply(w, v, err)
	}
}

func (h *AppHandler) updateProject(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	var in usecase.ProjectPatch
	if ok && decodeStrict(w, r, &in) {
		v, err := h.app.UpdateProject(r.Context(), userID(r), id, in)
		reply(w, v, err)
	}
}

func (h *AppHandler) deleteProject(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		replyEmpty(w, h.app.DeleteProject(r.Context(), userID(r), id))
	}
}

func (h *AppHandler) columns(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		v, err := h.app.Columns(r.Context(), userID(r), id)
		reply(w, v, err)
	}
}

func (h *AppHandler) replaceColumns(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	var in struct {
		Columns []usecase.ColumnInput `json:"columns"`
	}
	if ok && decodeStrict(w, r, &in) {
		v, err := h.app.ReplaceColumns(r.Context(), userID(r), id, in.Columns)
		reply(w, v, err)
	}
}

func (h *AppHandler) agents(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		v, err := h.app.ListAgents(r.Context(), userID(r), id)
		reply(w, v, err)
	}
}

func (h *AppHandler) createAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	var in usecase.AgentInput
	if ok && decodeStrict(w, r, &in) {
		v, err := h.app.CreateAgent(r.Context(), userID(r), id, in)
		replyCreated(w, v, err)
	}
}

func (h *AppHandler) updateAgent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	var in usecase.AgentInput
	if ok && decodeStrict(w, r, &in) {
		v, err := h.app.UpdateAgent(r.Context(), userID(r), id, in)
		reply(w, v, err)
	}
}

func (h *AppHandler) deleteAgent(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		replyEmpty(w, h.app.DeleteAgent(r.Context(), userID(r), id))
	}
}
