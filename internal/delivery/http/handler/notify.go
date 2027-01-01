package handler

import (
	"net/http"

	"github.com/redantworks/antline/internal/usecase"
)

func (h *AppHandler) notifications(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.Notifier.List(r.Context(), userID(r))
	reply(w, v, err)
}

func (h *AppHandler) readNotifications(w http.ResponseWriter, r *http.Request) {
	replyEmpty(w, h.app.Notifier.MarkRead(r.Context(), userID(r)))
}

func (h *AppHandler) notifyConfig(w http.ResponseWriter, r *http.Request) {
	v, err := h.app.Notifier.Config(r.Context(), userID(r))
	reply(w, v, err)
}

func (h *AppHandler) saveNotifyConfig(w http.ResponseWriter, r *http.Request) {
	var in usecase.NotifyConfig
	if decodeStrict(w, r, &in) {
		v, err := h.app.Notifier.Save(r.Context(), userID(r), in)
		reply(w, v, err)
	}
}

func (h *AppHandler) testNotify(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Channel string `json:"channel"`
	}
	if decodeStrict(w, r, &in) {
		replyEmpty(w, h.app.Notifier.Test(r.Context(), userID(r), in.Channel))
	}
}
