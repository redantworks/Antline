package handler

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/redantworks/redantworks-go-boilerplate/internal/delivery/http/middleware"
	"github.com/redantworks/redantworks-go-boilerplate/internal/domain"
	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/csrf"
	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/jwt"
	"github.com/redantworks/redantworks-go-boilerplate/internal/usecase"
)

// CookieOptions mengontrol atribut cookie auth. Secure=true wajib di production.
type CookieOptions struct {
	Secure bool
	Domain string
}

// stateCookie menyimpan state anti-CSRF untuk dansa OAuth.
const stateCookie = "oauth_state"

type AuthHandler struct {
	oidc     *usecase.OIDCUsecase
	tokens   *jwt.Maker
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
	cookies  CookieOptions
	frontend string
}

func NewAuthHandler(oidcUC *usecase.OIDCUsecase, tokens *jwt.Maker, oauth *oauth2.Config, verifier *oidc.IDTokenVerifier, cookies CookieOptions, frontend string) *AuthHandler {
	return &AuthHandler{
		oidc: oidcUC, tokens: tokens, oauth: oauth, verifier: verifier,
		cookies: cookies, frontend: strings.TrimSuffix(frontend, "/"),
	}
}

// OIDCLogin memulai login via provider luar.
func (h *AuthHandler) OIDCLogin(w http.ResponseWriter, r *http.Request) {
	state, err := csrf.GenerateToken()
	if err != nil {
		Fail(w, err)
		return
	}
	h.setCookie(w, &http.Cookie{
		Name:     stateCookie,
		Value:    state,
		Path:     "/",
		MaxAge:   300,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cookies.Secure,
	})
	http.Redirect(w, r, h.oauth.AuthCodeURL(state), http.StatusFound)
}

// Callback menerima code dari provider, menautkan user, lalu mengarahkan
// ke frontend: admin ke /users, sisanya ke /.
func (h *AuthHandler) Callback(w http.ResponseWriter, r *http.Request) {
	want, err := r.Cookie(stateCookie)
	if err != nil || want.Value == "" {
		Fail(w, domain.ErrForbidden)
		return
	}
	h.clearCookie(w, stateCookie, true)
	got := r.URL.Query().Get("state")
	if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(want.Value)) != 1 {
		Fail(w, domain.ErrForbidden)
		return
	}
	if r.URL.Query().Get("error") != "" {
		Fail(w, domain.ErrUnauthorized)
		return
	}

	oauthTok, err := h.oauth.Exchange(r.Context(), r.URL.Query().Get("code"))
	if err != nil {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	rawID, ok := oauthTok.Extra("id_token").(string)
	if !ok || rawID == "" {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	idTok, err := h.verifier.Verify(r.Context(), rawID)
	if err != nil {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified *bool  `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := idTok.Claims(&claims); err != nil || claims.Email == "" {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	if claims.EmailVerified != nil && !*claims.EmailVerified {
		Fail(w, domain.ErrUnauthorized)
		return
	}

	user, err := h.oidc.EnsureUser(claims.Email, claims.Name, claims.Picture)
	if err != nil {
		Fail(w, err)
		return
	}
	signed, err := h.tokens.Sign(user.ID, user.Role)
	if err != nil {
		Fail(w, err)
		return
	}
	if _, err := h.setSessionCookies(w, signed); err != nil {
		Fail(w, err)
		return
	}

	target := h.frontend + "/"
	if user.IsAdmin() {
		target = h.frontend + "/users"
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// Logout menghapus cookie sesi di sisi browser.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	h.clearCookie(w, "access_token", true)
	h.clearCookie(w, csrf.CookieName, false)
	w.WriteHeader(http.StatusNoContent)
}

// Me mengembalikan klaim sesi aktif (dipakai guard frontend).
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	c, ok := middleware.Claims(r)
	if !ok {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	OK(w, c)
}

// IssueCSRF memberi token CSRF untuk SPA sebelum request unsafe pertama.
func (h *AuthHandler) IssueCSRF(w http.ResponseWriter, r *http.Request) {
	tok, err := csrf.GenerateToken()
	if err != nil {
		Fail(w, err)
		return
	}
	h.setCookie(w, &http.Cookie{
		Name:     csrf.CookieName,
		Value:    tok,
		Path:     "/",
		MaxAge:   h.tokens.MaxAgeSeconds(),
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cookies.Secure,
		// Sengaja TIDAK httpOnly: dibaca JS lalu dikirim sebagai header.
	})
	OK(w, map[string]any{"csrf_token": tok})
}

// setSessionCookies menyimpan JWT di cookie httpOnly dan menerbitkan
// token CSRF pasangannya. Mengembalikan token CSRF untuk disimpan SPA.
func (h *AuthHandler) setSessionCookies(w http.ResponseWriter, jwtToken string) (string, error) {
	csrfToken, err := csrf.GenerateToken()
	if err != nil {
		return "", err
	}
	maxAge := h.tokens.MaxAgeSeconds()
	h.setCookie(w, &http.Cookie{
		Name:     "access_token",
		Value:    jwtToken,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cookies.Secure,
	})
	h.setCookie(w, &http.Cookie{
		Name:     csrf.CookieName,
		Value:    csrfToken,
		Path:     "/",
		MaxAge:   maxAge,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cookies.Secure,
	})
	return csrfToken, nil
}

func (h *AuthHandler) setCookie(w http.ResponseWriter, c *http.Cookie) {
	if h.cookies.Domain != "" {
		c.Domain = h.cookies.Domain
	}
	http.SetCookie(w, c)
}

func (h *AuthHandler) clearCookie(w http.ResponseWriter, name string, httpOnly bool) {
	h.setCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: httpOnly,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.cookies.Secure,
	})
}
