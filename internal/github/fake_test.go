package github

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const instToken = "ghs_fake_installation_token"

var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

func testApp() AppConfig {
	der := x509.MarshalPKCS1PrivateKey(testKey())
	return AppConfig{
		AppID: 7, Slug: "antline-test", ClientID: "Iv1.test", ClientSecret: "s3cret-value",
		PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: der})),
	}
}

type reply struct {
	status int
	body   string
	header map[string]string
}

func ok(body string) reply { return reply{status: 200, body: body} }

type seen struct {
	key, query, body, auth string
	header                 http.Header
}

// fake serves queued replies per "METHOD /path"; the last one repeats.
type fake struct {
	t      *testing.T
	mu     sync.Mutex
	routes map[string][]reply
	log    []seen
	sleeps []time.Duration
	now    time.Time
	c      *client
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{t: t, routes: map[string][]reply{}, now: time.Unix(1_800_000_000, 0).UTC()}
	f.on("POST /app/installations/1/access_tokens", reply{status: 201,
		body: `{"token":"` + instToken + `","expires_at":"` + f.now.Add(time.Hour).Format(time.RFC3339) + `"}`})
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	app := testApp()
	src := func(context.Context) (AppConfig, error) { return app, nil }
	f.c = NewClient(src, srv.Client(), srv.URL+"/").(*client)
	f.c.now = func() time.Time { return f.now }
	f.c.sleep = func(_ context.Context, d time.Duration) error {
		f.sleeps = append(f.sleeps, d)
		return nil
	}
	return f
}

func (f *fake) on(key string, r ...reply) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[key] = r
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	key := r.Method + " " + r.URL.EscapedPath()
	f.mu.Lock()
	f.log = append(f.log, seen{key, r.URL.RawQuery, string(body), r.Header.Get("Authorization"), r.Header.Clone()})
	q := f.routes[key]
	if len(q) > 1 {
		f.routes[key] = q[1:]
	}
	f.mu.Unlock()
	if len(q) == 0 {
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		return
	}
	for k, v := range q[0].header {
		w.Header().Set(k, v)
	}
	w.WriteHeader(q[0].status)
	_, _ = io.WriteString(w, q[0].body)
}

func (f *fake) calls(prefix string) []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []seen
	for _, s := range f.log {
		if strings.HasPrefix(s.key, prefix) {
			out = append(out, s)
		}
	}
	return out
}

var ref = Ref{InstallationID: 1, FullName: "acme/app"}
