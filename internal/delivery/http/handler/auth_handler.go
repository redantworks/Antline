package handler

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/redantworks/antline/internal/delivery/http/middleware"
	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/pkg/csrf"
	"github.com/redantworks/antline/internal/pkg/jwt"
	"github.com/redantworks/antline/internal/usecase"
)

// CookieOptions controls auth cookie attributes. Secure must be true in production.
type CookieOptions struct {
	Secure bool
	Domain string
}

const providerTimeout = 15 * time.Second

// stateCookie holds the anti-CSRF state of the OAuth flow.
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

// OIDCLogin starts a login with the external provider.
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

// Callback receives the provider's code, signs the user in, and redirects
// to the frontend.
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

	// The exchange and the key fetch call the provider; the code works once, so
	// neither is retried.
	ctx, cancel := context.WithTimeout(r.Context(), providerTimeout)
	defer cancel()
	oauthTok, err := h.oauth.Exchange(ctx, r.URL.Query().Get("code"))
	if err != nil {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	rawID, ok := oauthTok.Extra("id_token").(string)
	if !ok || rawID == "" {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	idTok, err := h.verifier.Verify(ctx, rawID)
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
	if err := idTok.Claims(&claims); err != nil {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	user, err := h.oidc.SignIn(domain.Identity{
		Subject:       idTok.Subject,
		Email:         claims.Email,
		EmailVerified: claims.EmailVerified != nil && *claims.EmailVerified,
		Name:          claims.Name,
		AvatarURL:     claims.Picture,
	})
	if err != nil {
		Fail(w, err)
		return
	}
	signed, err := h.tokens.Sign(user.ID)
	if err != nil {
		Fail(w, err)
		return
	}
	if _, err := h.setSessionCookies(w, signed); err != nil {
		Fail(w, err)
		return
	}

	http.Redirect(w, r, h.frontend+"/", http.StatusFound)
}

// Logout clears the session cookies in the browser.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	h.clearCookie(w, "access_token", true)
	h.clearCookie(w, csrf.CookieName, false)
	w.WriteHeader(http.StatusNoContent)
}

// Me returns the signed-in user (used by the frontend route guard).
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	c, ok := middleware.Claims(r)
	if !ok {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	u, err := h.oidc.User(c.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		Fail(w, domain.ErrUnauthorized)
		return
	}
	if err != nil {
		Fail(w, err)
		return
	}
	OK(w, u)
}

// IssueCSRF gives the SPA a CSRF token before its first unsafe request.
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
		// Deliberately NOT httpOnly: JS reads it and sends it back as a header.
	})
	OK(w, map[string]any{"csrf_token": tok})
}

// setSessionCookies stores the JWT in an httpOnly cookie and issues the
// matching CSRF token, which it returns for the SPA to keep.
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
