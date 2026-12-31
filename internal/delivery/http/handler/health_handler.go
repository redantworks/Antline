package handler

import "net/http"

type HealthHandler struct{}

func (h *HealthHandler) Check(w http.ResponseWriter, r *http.Request) {
	OK(w, map[string]string{"status": "ok", "service": "redantworks-api"})
}
