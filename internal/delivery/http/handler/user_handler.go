package handler

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/redantworks/redantworks-go-boilerplate/internal/delivery/http/middleware"
	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/usecase"
)

type HandlerDeps struct {
	Users *usecase.UserUsecase
}

type UserHandler struct {
	users *usecase.UserUsecase
}

func NewUserHandler(users *usecase.UserUsecase) *UserHandler {
	return &UserHandler{users: users}
}

func (h *UserHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	out, err := h.users.List(domain.UserFilter{
		Q: q.Get("q"), Role: q.Get("role"), Page: page, Limit: limit,
	})
	if err != nil {
		Fail(w, err)
		return
	}
	OK(w, out)
}

func (h *UserHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		Fail(w, domain.ErrInvalidInput)
		return
	}
	u, err := h.users.Get(uint(id))
	if err != nil {
		Fail(w, err)
		return
	}
	OK(w, u)
}

func (h *UserHandler) Create(w http.ResponseWriter, r *http.Request) {
	var in domain.CreateUserInput
	if !decode(w, r, &in) {
		return
	}
	u, err := h.users.Create(in)
	if err != nil {
		Fail(w, err)
		return
	}
	Created(w, u)
}

func (h *UserHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		Fail(w, domain.ErrInvalidInput)
		return
	}
	var in domain.UpdateUserInput
	if !decode(w, r, &in) {
		return
	}
	claims, _ := middleware.Claims(r)
	u, err := h.users.Update(r.Context(), uint(id), claims.UserID, in)
	if err != nil {
		Fail(w, err)
		return
	}
	OK(w, u)
}

// UpdateProfile mengubah nama/avatar milik sendiri.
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

func (h *UserHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		Fail(w, domain.ErrInvalidInput)
		return
	}
	claims, _ := middleware.Claims(r)
	if err := h.users.Delete(uint(id), claims.UserID); err != nil {
		Fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
