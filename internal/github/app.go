package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/redantworks/antline/internal/domain"
)

type tokenKey struct{ app, installation int64 }

type cachedToken struct {
	value   string
	expires time.Time
}

// tokenMargin keeps a returned token usable for a following git push.
const tokenMargin = 5 * time.Minute

func (c *client) appJWT(cfg AppConfig) (string, error) {
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(cfg.PrivateKeyPEM))
	if err != nil {
		return "", fmt.Errorf("github: app private key: %w", err)
	}
	issuer := cfg.ClientID
	if issuer == "" {
		issuer = strconv.FormatInt(cfg.AppID, 10)
	}
	now := c.now()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer:    issuer,
		IssuedAt:  jwt.NewNumericDate(now.Add(-time.Minute)), // clock drift
		ExpiresAt: jwt.NewNumericDate(now.Add(9 * time.Minute)),
	}).SignedString(key)
	if err != nil {
		return "", fmt.Errorf("github: sign app token: %w", err)
	}
	return signed, nil
}

// Token returns an installation access token, minting one when needed.
func (c *client) Token(ctx context.Context, installationID int64) (string, error) {
	cfg, err := c.src(ctx)
	if err != nil {
		return "", fmt.Errorf("github: app config: %w", err)
	}
	key := tokenKey{cfg.AppID, installationID}
	c.mu.Lock()
	cached := c.tokens[key]
	c.mu.Unlock()
	if cached.expires.Sub(c.now()) > tokenMargin {
		return cached.value, nil
	}
	signed, err := c.appJWT(cfg)
	if err != nil {
		return "", err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	err = c.doJSON(ctx, request{
		op: "create installation token", method: http.MethodPost, token: signed, retry: true,
		url:          fmt.Sprintf("%s/app/installations/%d/access_tokens", c.api, installationID),
		installation: installationID,
	}, &out)
	// 403: suspended. 404: uninstalled. 401 is a bad key or clock, not a revocation.
	if s := statusOf(err); s == http.StatusForbidden || s == http.StatusNotFound {
		return "", fmt.Errorf("%w: %v", ErrRevoked, err) // %v: not a missing resource
	}
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.tokens[key] = cachedToken{out.Token, out.ExpiresAt}
	c.mu.Unlock()
	return out.Token, nil
}

func (c *client) forget(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.tokens {
		if v.value == token {
			delete(c.tokens, k)
		}
	}
}

// asInstallation sends r with an installation token. A 401 means GitHub did
// nothing, so it is safe to replay once with a fresh token.
func (c *client) asInstallation(ctx context.Context, id int64, r request) (response, error) {
	r.installation = id
	for attempt := 1; ; attempt++ {
		token, err := c.Token(ctx, id)
		if err != nil {
			return response{}, err
		}
		r.token = token
		res, err := c.do(ctx, r)
		if statusOf(err) != http.StatusUnauthorized {
			return res, err
		}
		c.forget(token)
		if attempt == 2 {
			return res, fmt.Errorf("%w: %w", ErrRevoked, err)
		}
	}
}

func (c *client) ConvertManifest(ctx context.Context, code string) (AppConfig, error) {
	if !segment.MatchString(code) || code == "." || code == ".." {
		return AppConfig{}, fmt.Errorf("github: manifest code: %w", domain.ErrInvalidInput)
	}
	var out struct {
		ID           int64  `json:"id"`
		Slug         string `json:"slug"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		PEM          string `json:"pem"`
	}
	err := c.doJSON(ctx, request{
		op: "convert app manifest", method: http.MethodPost,
		url: c.api + "/app-manifests/" + code + "/conversions",
	}, &out)
	if err != nil {
		return AppConfig{}, err
	}
	if out.ID == 0 || out.PEM == "" || out.ClientID == "" || out.ClientSecret == "" {
		return AppConfig{}, errors.New("github: convert app manifest: incomplete response")
	}
	return AppConfig{AppID: out.ID, Slug: out.Slug, ClientID: out.ClientID, ClientSecret: out.ClientSecret, PrivateKeyPEM: out.PEM}, nil
}

func (c *client) AuthorizeURL(ctx context.Context, state string) (string, error) {
	cfg, err := c.src(ctx)
	if err != nil {
		return "", fmt.Errorf("github: app config: %w", err)
	}
	q := url.Values{"client_id": {cfg.ClientID}, "state": {state}}
	return c.web + "/login/oauth/authorize?" + q.Encode(), nil
}

func (c *client) InstallURL(ctx context.Context) (string, error) {
	cfg, err := c.src(ctx)
	if err != nil {
		return "", fmt.Errorf("github: app config: %w", err)
	}
	return c.web + "/apps/" + url.PathEscape(cfg.Slug) + "/installations/new", nil
}

// oauthToken exchanges a one-time grant, so it is never retried. A refused
// grant is returned as GitHub's error code.
func (c *client) oauthToken(ctx context.Context, op string, q url.Values) (UserToken, string, error) {
	cfg, err := c.src(ctx)
	if err != nil {
		return UserToken{}, "", fmt.Errorf("github: app config: %w", err)
	}
	q.Set("client_id", cfg.ClientID)
	q.Set("client_secret", cfg.ClientSecret)
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Error        string `json:"error"`
	}
	err = c.doJSON(ctx, request{
		op: op, method: http.MethodPost, accept: "application/json",
		url: c.web + "/login/oauth/access_token?" + q.Encode(),
	}, &out)
	if err != nil || out.AccessToken == "" {
		return UserToken{}, out.Error, err
	}
	t := UserToken{Access: out.AccessToken, Refresh: out.RefreshToken}
	if out.ExpiresIn > 0 {
		t.Expires = c.now().Add(time.Duration(out.ExpiresIn) * time.Second)
	}
	return t, "", nil
}

func (c *client) Identify(ctx context.Context, code string) (Identity, error) {
	const op = "exchange OAuth code"
	t, reason, err := c.oauthToken(ctx, op, url.Values{"code": {code}})
	if err != nil {
		return Identity{}, err
	}
	if t.Access == "" {
		return Identity{}, fmt.Errorf("github: %s: %q: %w", op, reason, domain.ErrInvalidInput)
	}
	var u struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := c.asUser(ctx, t.Access, "get user", "/user", &u); err != nil {
		return Identity{}, err
	}
	return Identity{UserID: u.ID, Login: u.Login, Token: t}, nil
}

// Refresh spends the refresh token: GitHub returns a new pair.
func (c *client) Refresh(ctx context.Context, refreshToken string) (UserToken, error) {
	const op = "refresh user token"
	t, reason, err := c.oauthToken(ctx, op, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
	switch {
	case err != nil:
		return UserToken{}, err
	case reason == "bad_refresh_token":
		return UserToken{}, fmt.Errorf("github: %s: %w", op, ErrRevoked)
	case t.Access == "":
		return UserToken{}, fmt.Errorf("github: %s: %q", op, reason)
	}
	return t, nil
}

func (c *client) asUser(ctx context.Context, token, op, path string, out any) error {
	err := c.doJSON(ctx, request{op: op, method: http.MethodGet, url: c.api + path, token: token, retry: true}, out)
	if statusOf(err) == http.StatusUnauthorized {
		return fmt.Errorf("%w: %w", ErrRevoked, err)
	}
	return err
}

// Installations uses the user's token, so GitHub decides what the user may see.
// The App's own JWT would also list strangers who installed a public App.
func (c *client) Installations(ctx context.Context, userToken string) ([]Installation, error) {
	type installation struct {
		ID      int64 `json:"id"`
		Account struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"account"`
		SuspendedAt *time.Time `json:"suspended_at"`
	}
	all, err := pages(func(page int) ([]installation, error) {
		var out struct {
			Installations []installation `json:"installations"`
		}
		err := c.asUser(ctx, userToken, "list user installations",
			fmt.Sprintf("/user/installations?per_page=%d&page=%d", perPage, page), &out)
		return out.Installations, err
	})
	if err != nil {
		return nil, err
	}
	res := make([]Installation, len(all))
	for i, x := range all {
		res[i] = Installation{
			ID: x.ID, Account: x.Account.Login,
			Organization: x.Account.Type == "Organization", Suspended: x.SuspendedAt != nil,
		}
	}
	return res, nil
}

func (c *client) UserRepos(ctx context.Context, userToken string, installationID int64) ([]Repo, error) {
	type repo struct {
		Repo
		Clone       string `json:"clone_url"`
		Permissions struct {
			Admin    bool `json:"admin"`
			Maintain bool `json:"maintain"`
			Push     bool `json:"push"`
		} `json:"permissions"` // the user's, not the installation's
	}
	all, err := pages(func(page int) ([]repo, error) {
		var out struct {
			Repositories []repo `json:"repositories"`
		}
		err := c.asUser(ctx, userToken, "list user installation repositories",
			fmt.Sprintf("/user/installations/%d/repositories?per_page=%d&page=%d", installationID, perPage, page), &out)
		return out.Repositories, err
	})
	if err != nil {
		return nil, err
	}
	res := []Repo{}
	for _, r := range all {
		if p := r.Permissions; p.Admin || p.Maintain || p.Push {
			r.CloneURL = r.Clone
			res = append(res, r.Repo)
		}
	}
	return res, nil
}
