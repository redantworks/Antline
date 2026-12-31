package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/redantworks/antline/internal/domain"
	"github.com/redantworks/antline/internal/github"
	"github.com/redantworks/antline/internal/pkg/secretbox"
	"github.com/redantworks/antline/internal/repository"
)

var orgName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)

// tokenMargin refreshes a user token before it runs out mid-request.
const tokenMargin = time.Minute

// AppSource reads the GitHub App configuration from the encrypted secrets.
func AppSource(store repository.Store, box *secretbox.Box) github.AppSource {
	return func(ctx context.Context) (github.AppConfig, error) {
		var cfg github.AppConfig
		s, err := store.Secret(ctx, github.AppSecretName)
		if errors.Is(err, domain.ErrNotFound) {
			return cfg, domain.ErrNotConnected
		}
		if err != nil {
			return cfg, fmt.Errorf("read app secret: %w", err)
		}
		plain, err := box.Open(s.Ciphertext, s.Nonce)
		if err != nil {
			return cfg, fmt.Errorf("decrypt app secret: %w", err)
		}
		if err := json.Unmarshal(plain, &cfg); err != nil {
			return cfg, fmt.Errorf("decode app secret: %w", err)
		}
		return cfg, nil
	}
}

type AppStatus struct {
	Configured bool   `json:"configured"`
	Slug       string `json:"slug"`
}

func (a *App) GitHubApp(ctx context.Context) (AppStatus, error) {
	cfg, err := AppSource(a.Store, a.Box)(ctx)
	if errors.Is(err, domain.ErrNotConnected) {
		return AppStatus{}, nil
	}
	if err != nil {
		return AppStatus{}, err
	}
	return AppStatus{Configured: true, Slug: cfg.Slug}, nil
}

type Manifest struct {
	ActionURL string `json:"action_url"`
	Manifest  string `json:"manifest"`
}

// Manifest builds the form the browser posts to GitHub to create the App.
func (a *App) Manifest(ctx context.Context, organization, state string) (Manifest, error) {
	if organization != "" && !orgName.MatchString(organization) {
		return Manifest{}, invalid("invalid organization name")
	}
	status, err := a.GitHubApp(ctx)
	if err != nil {
		return Manifest{}, err
	}
	if status.Configured {
		return Manifest{}, domain.ErrConflict
	}
	base := strings.TrimSuffix(a.FrontendURL, "/")
	body, err := json.Marshal(map[string]any{
		"name":          "Antline-" + uuid.NewString()[:8], // App names are global
		"url":           base,
		"redirect_url":  base + "/api/v1/github/app/callback",
		"callback_urls": []string{base + "/api/v1/github/callback"},
		// Where GitHub returns after an install or an install request. Nothing
		// in that redirect is trusted: installations are listed per user.
		"setup_url":       base + "/api/v1/github/setup",
		"setup_on_update": true,
		// Installable on the user's own account and on organizations.
		"public":          true,
		"hook_attributes": map[string]any{"url": base, "active": false},
		"default_permissions": map[string]string{
			"contents": "write", "issues": "write", "pull_requests": "write",
			"checks": "read", "statuses": "read", "metadata": "read",
		},
	})
	if err != nil {
		return Manifest{}, err
	}
	action := "https://github.com/settings/apps/new"
	if organization != "" {
		action = "https://github.com/organizations/" + organization + "/settings/apps/new"
	}
	return Manifest{ActionURL: action + "?state=" + url.QueryEscape(state), Manifest: string(body)}, nil
}

// SaveApp exchanges the manifest code and stores the App, once.
func (a *App) SaveApp(ctx context.Context, userID uint, code string) error {
	status, err := a.GitHubApp(ctx)
	if err != nil {
		return err
	}
	if status.Configured {
		return domain.ErrConflict
	}
	if code == "" {
		return invalid("missing code")
	}
	cfg, err := a.GitHub.ConvertManifest(ctx, code)
	if err != nil {
		return fmt.Errorf("convert manifest: %w", err)
	}
	plain, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	ct, nonce, err := a.Box.Seal(plain)
	if err != nil {
		return err
	}
	if err := a.Store.PutSecret(ctx, &domain.Secret{Name: github.AppSecretName, Ciphertext: ct, Nonce: nonce}); err != nil {
		return err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "github.app_created", Target: cfg.Slug})
	return nil
}

func (a *App) AuthorizeURL(ctx context.Context, state string) (string, error) {
	return a.GitHub.AuthorizeURL(ctx, state)
}

func (a *App) InstallURL(ctx context.Context) (string, error) {
	return a.GitHub.InstallURL(ctx)
}

// Connect binds the GitHub account to the user and keeps their token, which is
// what limits the accounts and repositories listed to them.
func (a *App) Connect(ctx context.Context, userID uint, code string) error {
	if code == "" {
		return invalid("missing code")
	}
	id, err := a.GitHub.Identify(ctx, code)
	if err != nil {
		return fmt.Errorf("identify: %w", err)
	}
	c, err := a.Store.Connection(ctx, userID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		c = &domain.GitHubConnection{UserID: userID}
	case err != nil:
		return err
	case c.GitHubUserID != id.UserID:
		return &PublicError{Kind: domain.ErrConflict, Msg: "disconnect the current GitHub account first"}
	}
	c.GitHubUserID, c.Login, c.Revoked = id.UserID, id.Login, false
	if err := a.sealToken(c, id.Token); err != nil {
		return err
	}
	if err := a.Store.SaveConnection(ctx, c); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return &PublicError{Kind: domain.ErrConflict, Msg: "this GitHub account is connected to another user"}
		}
		return err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "github.connected", Target: id.Login})
	return nil
}

func (a *App) sealToken(c *domain.GitHubConnection, t github.UserToken) error {
	plain, err := json.Marshal(t)
	if err != nil {
		return err
	}
	c.TokenCiphertext, c.TokenNonce, err = a.Box.Seal(plain)
	return err
}

func (a *App) openToken(c *domain.GitHubConnection) (github.UserToken, error) {
	var t github.UserToken
	plain, err := a.Box.Open(c.TokenCiphertext, c.TokenNonce)
	if err != nil {
		return t, fmt.Errorf("decrypt user token: %w", err)
	}
	if err := json.Unmarshal(plain, &t); err != nil {
		return t, fmt.Errorf("decode user token: %w", err)
	}
	return t, nil
}

func expiring(t github.UserToken) bool {
	return !t.Expires.IsZero() && time.Until(t.Expires) < tokenMargin
}

// userToken returns the connection and a usable access token, refreshing it
// when needed.
func (a *App) userToken(ctx context.Context, userID uint) (*domain.GitHubConnection, string, error) {
	c, err := a.connection(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	t, err := a.openToken(c)
	if err != nil || !expiring(t) {
		return c, t.Access, err
	}
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	// Another request may have refreshed it while this one waited.
	if c, err = a.connection(ctx, userID); err != nil {
		return nil, "", err
	}
	if t, err = a.openToken(c); err != nil || !expiring(t) {
		return c, t.Access, err
	}
	// The old pair dies with this call, so a canceled request must not lose the
	// new one. The client bounds each request.
	ctx = context.WithoutCancel(ctx)
	if t, err = a.GitHub.Refresh(ctx, t.Refresh); err != nil {
		return nil, "", a.githubError(ctx, c, "refresh token", err)
	}
	if err := a.sealToken(c, t); err != nil {
		return nil, "", err
	}
	if err := a.Store.SaveConnection(ctx, c); err != nil {
		return nil, "", fmt.Errorf("save token: %w", err)
	}
	return c, t.Access, nil
}

type Connection struct {
	Connected bool    `json:"connected"`
	Login     *string `json:"login"`
	Revoked   bool    `json:"revoked"`
}

func (a *App) Connection(ctx context.Context, userID uint) (Connection, error) {
	c, err := a.Store.Connection(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return Connection{}, nil
	}
	if err != nil {
		return Connection{}, err
	}
	return Connection{Connected: !c.Revoked, Login: &c.Login, Revoked: c.Revoked}, nil
}

func (a *App) Disconnect(ctx context.Context, userID uint) error {
	if err := a.Store.DeleteConnection(ctx, userID); err != nil {
		return err
	}
	a.audit(ctx, domain.AuditLog{UserID: userID, Action: "github.disconnected"})
	return nil
}

// githubError is for calls made with the user's token: a rejected token ends
// the whole connection, unlike a removed installation.
func (a *App) githubError(ctx context.Context, c *domain.GitHubConnection, op string, err error) error {
	if errors.Is(err, github.ErrRevoked) {
		markRevoked(ctx, a.Store, c)
	}
	return fmt.Errorf("%s: %w", op, err)
}

// Account is one account the App is installed on that the user can access.
type Account struct {
	InstallationID int64  `json:"installation_id"`
	Login          string `json:"login"`
	Organization   bool   `json:"organization"`
	Suspended      bool   `json:"suspended"`
}

func (a *App) accounts(ctx context.Context, c *domain.GitHubConnection, token string) ([]Account, error) {
	list, err := a.GitHub.Installations(ctx, token)
	if err != nil {
		return nil, a.githubError(ctx, c, "list installations", err)
	}
	out := make([]Account, len(list))
	for i, x := range list {
		out[i] = Account{InstallationID: x.ID, Login: x.Account, Organization: x.Organization, Suspended: x.Suspended}
	}
	return out, nil
}

func (a *App) Accounts(ctx context.Context, userID uint) ([]Account, error) {
	c, token, err := a.userToken(ctx, userID)
	if err != nil {
		return nil, err
	}
	return a.accounts(ctx, c, token)
}

// Repos lists the repositories of one installation that the user has write
// access to. An installation the user cannot access is not found.
func (a *App) Repos(ctx context.Context, userID uint, installationID int64) ([]github.Repo, error) {
	c, token, err := a.userToken(ctx, userID)
	if err != nil {
		return nil, err
	}
	accounts, err := a.accounts(ctx, c, token)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(accounts, func(x Account) bool { return x.InstallationID == installationID })
	if i < 0 {
		return nil, domain.ErrNotFound
	}
	if accounts[i].Suspended {
		return nil, &PublicError{Kind: domain.ErrConflict, Msg: "the GitHub App is suspended on this account"}
	}
	repos, err := a.GitHub.UserRepos(ctx, token, installationID)
	if err != nil {
		return nil, a.githubError(ctx, c, "list repositories", err)
	}
	return repos, a.rebind(ctx, userID, installationID, repos)
}

// rebind reconnects projects after the App was reinstalled, which gives a new
// installation ID. repos has just been verified for this user.
func (a *App) rebind(ctx context.Context, userID uint, installationID int64, repos []github.Repo) error {
	projects, err := a.Store.Projects(ctx, userID)
	if err != nil {
		return err
	}
	for _, p := range projects {
		if p.InstallationID == installationID && p.AccessError == "" {
			continue
		}
		if !slices.ContainsFunc(repos, func(r github.Repo) bool { return r.ID == p.RepoID }) {
			continue
		}
		if err := a.Store.SetProjectInstallation(ctx, p.ID, installationID); err != nil {
			return fmt.Errorf("rebind project %d: %w", p.ID, err)
		}
		a.audit(ctx, domain.AuditLog{UserID: userID, ProjectID: p.ID, Action: "project.reconnected", Target: p.FullName})
	}
	return nil
}

// markRevoked stops further use of a connection GitHub no longer accepts.
func markRevoked(ctx context.Context, store repository.Store, c *domain.GitHubConnection) {
	c.Revoked = true
	if err := store.SaveConnection(ctx, c); err != nil {
		log.Printf("mark connection %d revoked: %v", c.ID, err)
		return
	}
	if err := store.Audit(ctx, &domain.AuditLog{UserID: c.UserID, Action: "github.revoked", Target: c.Login}); err != nil {
		log.Printf("audit github.revoked: %v", err)
	}
}
