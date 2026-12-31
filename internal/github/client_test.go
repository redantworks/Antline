package github

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/redantworks/antline/internal/domain"
)

var ctx = context.Background()

const comment = "POST /repos/acme/app/issues/3/comments"

func TestTokenUsesAppJWTAndIsCached(t *testing.T) {
	f := newFake(t)
	for range 2 {
		tok, err := f.c.Token(ctx, 1)
		if err != nil || tok != instToken {
			t.Fatalf("Token = %q, %v", tok, err)
		}
	}
	mints := f.calls("POST /app/installations/")
	if len(mints) != 1 {
		t.Fatalf("mints = %d, want 1", len(mints))
	}
	claims := jwt.RegisteredClaims{}
	_, err := jwt.ParseWithClaims(strings.TrimPrefix(mints[0].auth, "Bearer "), &claims,
		func(*jwt.Token) (any, error) { return &testKey().PublicKey, nil },
		jwt.WithValidMethods([]string{"RS256"}), jwt.WithTimeFunc(func() time.Time { return f.now }))
	if err != nil {
		t.Fatal(err)
	}
	if claims.Issuer != "Iv1.test" || claims.ExpiresAt.Sub(f.now) > 10*time.Minute || !claims.IssuedAt.Before(f.now) {
		t.Fatalf("claims = %+v", claims)
	}
	f.now = f.now.Add(56 * time.Minute)
	if _, err := f.c.Token(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if n := len(f.calls("POST /app/installations/")); n != 2 {
		t.Fatalf("mints near expiry = %d, want 2", n)
	}
}

func TestTokenErrors(t *testing.T) {
	for status, revoked := range map[int]bool{403: true, 404: true, 401: false, 422: false} {
		f := newFake(t)
		f.on("POST /app/installations/1/access_tokens", reply{status: status, body: `{"message":"no"}`})
		_, err := f.c.Token(ctx, 1)
		if err == nil || errors.Is(err, ErrRevoked) != revoked {
			t.Errorf("status %d: err = %v", status, err)
		}
	}
	f := newFake(t)
	f.c.src = func(context.Context) (AppConfig, error) { return AppConfig{}, domain.ErrNotConnected }
	if _, err := f.c.Token(ctx, 1); !errors.Is(err, domain.ErrNotConnected) {
		t.Errorf("not connected: %v", err)
	}
	f.c.src = func(context.Context) (AppConfig, error) { return AppConfig{PrivateKeyPEM: "junk"}, nil }
	if _, err := f.c.Token(ctx, 1); err == nil {
		t.Error("bad key accepted")
	}
}

func TestExpiredTokenIsReminted(t *testing.T) {
	f := newFake(t)
	f.on(comment, reply{status: 401}, reply{status: 201, body: `{}`})
	if err := f.c.Comment(ctx, ref, 3, "hi"); err != nil {
		t.Fatal(err)
	}
	if len(f.calls("POST /app/")) != 2 || len(f.calls(comment)) != 2 {
		t.Fatal("want one remint and one replay")
	}
	f.on(comment, reply{status: 401})
	if err := f.c.Comment(ctx, ref, 3, "hi"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("err = %v, want ErrRevoked", err)
	}
}

func TestRetryOnlyWhenSafe(t *testing.T) {
	f := newFake(t)
	f.on("GET /repos/acme/app/pulls/3/files", reply{status: 502}, reply{status: 503}, ok(`[]`))
	if _, err := f.c.PullFiles(ctx, ref, 3); err != nil {
		t.Fatal(err)
	}
	if len(f.sleeps) != 2 || f.sleeps[1] <= f.sleeps[0] {
		t.Fatalf("backoff = %v", f.sleeps)
	}
	f.on("GET /repos/acme/app/pulls/4/files", reply{status: 500})
	if _, err := f.c.PullFiles(ctx, ref, 4); err == nil {
		t.Fatal("want error")
	}
	if n := len(f.calls("GET /repos/acme/app/pulls/4/")); n != maxAttempts {
		t.Fatalf("attempts = %d", n)
	}
	f.on(comment, reply{status: 502})
	if err := f.c.Comment(ctx, ref, 3, "x"); err == nil || len(f.calls(comment)) != 1 {
		t.Fatalf("comment must not repeat: %v", err)
	}
}

func TestRateLimits(t *testing.T) {
	base := time.Unix(1_800_000_000, 0)
	cases := map[string]struct {
		r     reply
		reset time.Time
	}{
		"primary": {reply{status: 403, header: map[string]string{
			"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(base.Add(time.Hour).Unix(), 10)}}, base.Add(time.Hour)},
		"retry-after": {reply{status: 403, header: map[string]string{"Retry-After": "30"}}, base.Add(30 * time.Second)},
		"secondary":   {reply{status: 403, body: `{"message":"You have exceeded a secondary rate limit"}`}, base.Add(time.Minute)},
		"429":         {reply{status: 429}, base.Add(time.Minute)},
	}
	for name, tc := range cases {
		f := newFake(t)
		f.on(comment, tc.r, reply{status: 201, body: `{}`})
		var rl *RateLimitError
		if err := f.c.Comment(ctx, ref, 3, "x"); !errors.As(err, &rl) || !rl.Reset.Equal(tc.reset) {
			t.Fatalf("%s: err = %v", name, err)
		}
		// Nothing is sent while limited.
		if err := f.c.Comment(ctx, ref, 3, "x"); !errors.As(err, &rl) || len(f.calls(comment)) != 1 {
			t.Fatalf("%s: sent while limited: %v", name, err)
		}
		f.now = tc.reset
		if err := f.c.Comment(ctx, ref, 3, "x"); err != nil {
			t.Fatalf("%s: after reset: %v", name, err)
		}
	}
	f := newFake(t)
	f.on(comment, reply{status: 403, body: `{"message":"Resource not accessible"}`})
	var rl *RateLimitError
	if err := f.c.Comment(ctx, ref, 3, "x"); err == nil || errors.As(err, &rl) {
		t.Fatalf("plain 403: %v", err)
	}
}

func TestTransportErrorsHideSecrets(t *testing.T) {
	f := newFake(t)
	f.c.hc = &http.Client{Transport: failing{}}
	for name, call := range map[string]func() error{
		"identify": func() error { _, err := f.c.Identify(ctx, "one-time-code"); return err },
		"manifest": func() error { _, err := f.c.ConvertManifest(ctx, "one-time-code"); return err },
	} {
		err := call()
		if err == nil || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "one-time-code") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.sleeps) != 0 {
		t.Errorf("one-time codes were retried: %v", f.sleeps)
	}
}

type failing struct{}

func (failing) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("dial failed")
}

func TestCanceledAndTimedOut(t *testing.T) {
	f := newFake(t)
	f.c.timeout = time.Nanosecond
	if _, err := f.c.Token(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("timeout: %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	f.c.sleep = sleep
	if _, err := f.c.Token(canceled, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if err := sleep(ctx, time.Nanosecond); err != nil {
		t.Error(err)
	}
}

func TestMutationRedirectIsNotFollowed(t *testing.T) {
	f := newFake(t)
	f.on("PUT /repos/acme/app/pulls/3/merge", reply{status: 301, header: map[string]string{"Location": "/elsewhere"}})
	f.on("GET /elsewhere", ok(`{}`))
	if err := f.c.Merge(ctx, ref, 3, "abc"); err == nil || len(f.calls("GET /elsewhere")) != 0 {
		t.Fatalf("redirected merge reported %v", err)
	}
}

func TestOAuthAndManifest(t *testing.T) {
	f := newFake(t)
	u, err := f.c.AuthorizeURL(ctx, "st&te")
	if err != nil {
		t.Fatal(err)
	}
	p, err := url.Parse(u)
	if err != nil || p.Path != "/login/oauth/authorize" || p.Query().Get("state") != "st&te" || p.Query().Get("client_id") != "Iv1.test" {
		t.Fatalf("authorize = %s", u)
	}
	u, err = f.c.InstallURL(ctx)
	if err != nil || !strings.HasSuffix(u, "/apps/antline-test/installations/new") {
		t.Fatalf("install = %s, %v", u, err)
	}

	f.on("POST /login/oauth/access_token", ok(`{"access_token":"ghu_user"}`))
	f.on("GET /user", ok(`{"id":99,"login":"octo"}`))
	id, err := f.c.Identify(ctx, "code1")
	if err != nil || id != (Identity{UserID: 99, Login: "octo", Token: UserToken{Access: "ghu_user"}}) {
		t.Fatalf("identity = %+v, %v", id, err)
	}
	if q := f.calls("POST /login/")[0].query; !strings.Contains(q, "code=code1") {
		t.Fatalf("query = %s", q)
	}
	f.on("POST /login/oauth/access_token", ok(`{"error":"bad_verification_code"}`))
	if _, err := f.c.Identify(ctx, "old"); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("bad code: %v", err)
	}

	f.on("POST /app-manifests/abc/conversions", reply{status: 201,
		body: `{"id":5,"slug":"s","client_id":"c","client_secret":"x","pem":"k"}`})
	cfg, err := f.c.ConvertManifest(ctx, "abc")
	if err != nil || cfg != (AppConfig{AppID: 5, Slug: "s", ClientID: "c", ClientSecret: "x", PrivateKeyPEM: "k"}) {
		t.Fatalf("cfg = %+v, %v", cfg, err)
	}
	f.on("POST /app-manifests/abc/conversions", reply{status: 201, body: `{}`})
	if _, err := f.c.ConvertManifest(ctx, "abc"); err == nil {
		t.Fatal("empty app accepted")
	}
	for _, bad := range []string{"", "..", "a/b"} {
		if _, err := f.c.ConvertManifest(ctx, bad); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("code %q: %v", bad, err)
		}
	}
}

func TestDefaultBaseURLs(t *testing.T) {
	c := NewClient(nil, nil, "").(*client)
	if c.api != "https://api.github.com" || c.web != "https://github.com" {
		t.Fatal(c.api, c.web)
	}
}

func TestUserTokenExpiryAndRefresh(t *testing.T) {
	f := newFake(t)
	f.on("POST /login/oauth/access_token", ok(`{"access_token":"ghu_2","refresh_token":"ghr_2","expires_in":28800}`))
	got, err := f.c.Refresh(ctx, "ghr_1")
	if err != nil || got != (UserToken{Access: "ghu_2", Refresh: "ghr_2", Expires: f.now.Add(8 * time.Hour)}) {
		t.Fatalf("token = %+v, %v", got, err)
	}
	q := f.calls("POST /login/")[0].query
	if !strings.Contains(q, "grant_type=refresh_token") || !strings.Contains(q, "refresh_token=ghr_1") {
		t.Fatalf("query = %s", q)
	}
	f.on("POST /login/oauth/access_token", ok(`{"error":"bad_refresh_token"}`))
	if _, err := f.c.Refresh(ctx, "ghr_1"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("spent token: %v", err)
	}
	f.on("POST /login/oauth/access_token", ok(`{"error":"server_error"}`))
	if _, err := f.c.Refresh(ctx, "ghr_1"); err == nil || errors.Is(err, ErrRevoked) {
		t.Fatalf("other error: %v", err)
	}
}

func TestInstallationsAreThoseOfTheUser(t *testing.T) {
	f := newFake(t)
	f.on("GET /user/installations", ok(`{"installations":[
		{"id":1,"account":{"login":"ann","type":"User"},"suspended_at":null},
		{"id":2,"account":{"login":"acme","type":"Organization"},"suspended_at":"2026-01-01T00:00:00Z"}]}`))
	got, err := f.c.Installations(ctx, "ghu_user")
	want := []Installation{{ID: 1, Account: "ann"}, {ID: 2, Account: "acme", Organization: true, Suspended: true}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("installations = %+v, %v", got, err)
	}
	// The App's JWT would list strangers' installations: only the user token is used.
	if c := f.calls("GET /user/installations")[0]; c.auth != "Bearer ghu_user" || len(f.calls("GET /app/")) != 0 {
		t.Fatalf("auth = %s", c.auth)
	}
	f.on("GET /user/installations", reply{status: 401})
	if _, err := f.c.Installations(ctx, "ghu_user"); !errors.Is(err, ErrRevoked) {
		t.Fatalf("revoked user: %v", err)
	}
}

func TestUserReposKeepsOnlyWritable(t *testing.T) {
	f := newFake(t)
	f.on("GET /user/installations/1/repositories", ok(`{"repositories":[
		{"id":1,"full_name":"acme/a","clone_url":"c","permissions":{"pull":true}},
		{"id":2,"full_name":"acme/b","permissions":{"pull":true,"triage":true}},
		{"id":3,"full_name":"acme/c","default_branch":"main","clone_url":"u","permissions":{"push":true}},
		{"id":4,"full_name":"acme/d","permissions":{"maintain":true}},
		{"id":5,"full_name":"acme/e","permissions":{"admin":true}},
		{"id":6,"full_name":"acme/f"}]}`))
	got, err := f.c.UserRepos(ctx, "ghu_user", 1)
	if err != nil || len(got) != 3 || got[0] != (Repo{ID: 3, FullName: "acme/c", DefaultBranch: "main", CloneURL: "u"}) {
		t.Fatalf("repos = %+v, %v", got, err)
	}
	if _, err := f.c.UserRepos(ctx, "ghu_user", 9); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("inaccessible installation: %v", err)
	}
}

// A removed installation must not look like a missing collaborator or issue.
func TestRemovedInstallationIsRevokedNotMissing(t *testing.T) {
	f := newFake(t)
	f.on("POST /app/installations/1/access_tokens", reply{status: 404, body: `{"message":"Not Found"}`})
	if ok, err := f.c.CanWrite(ctx, ref, "ann"); ok || !errors.Is(err, ErrRevoked) || errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("CanWrite = %v, %v", ok, err)
	}
}
