package handler

import (
	"net/http"

	"github.com/redantworks/antline/internal/delivery/http/middleware"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/usecase"
)

type UserHandler struct {
	users *usecase.UserUsecase
}

func NewUserHandler(users *usecase.UserUsecase) *UserHandler {
	return &UserHandler{users: users}
}

// UpdateProfile changes the signed-in user's own name or avatar.
func (h *UserHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	var in domain.UpdateProfileInput
	if !decode(w, r, &in) {
		return
	}
	claims, _ := middleware.Claims(r)
	u, err := h.users.UpdateProfile(r.Context(), claims.UserID, in)
	if err != nil {
		Fail(w, err)
		return
	}
	OK(w, u)
}
