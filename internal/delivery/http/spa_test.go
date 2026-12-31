package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func testDist() fstest.MapFS {
	return fstest.MapFS{
		"dist/index.html":           {Data: []byte("<html>spa</html>")},
		"dist/assets/app-abc123.js": {Data: []byte("console.log(1)")},
		"dist/favicon.svg":          {Data: []byte("<svg/>")},
		"dist/favicon.ico":          {Data: []byte{0, 0, 1, 0}},
		"dist/apple-touch-icon.png": {Data: []byte("\x89PNG\r\n\x1a\n")},
	}
}

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSPAHandler(t *testing.T) {
	h := spaHandler(testDist())

	// Root serves index.html with the document CSP (not the strict API CSP).
	rec := get(t, h, "/")
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), "spa") {
		t.Fatalf("GET / must be index.html, got %q", body)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("wrong document CSP: %q", csp)
	}
	// The GitHub App manifest form post and Google profile images.
	for _, want := range []string{"form-action 'self' https://github.com", "img-src 'self' data: https://*.googleusercontent.com"} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP lacks %q: %q", want, csp)
		}
	}
	if cc := rec.Header().Get("Cache-Control"); cc == "public, max-age=31536000, immutable" {
		t.Fatal("index.html must not be cached for long")
	}

	// Client-side paths fall back to index.html (SPA fallback).
	rec = get(t, h, "/users")
	body, _ = io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), "spa") {
		t.Fatalf("GET /users must fall back to index.html, got %q", body)
	}

	// Hashed assets are served directly and cached for long.
	rec = get(t, h, "/assets/app-abc123.js")
	body, _ = io.ReadAll(rec.Result().Body)
	if string(body) != "console.log(1)" {
		t.Fatalf("wrong asset: %q", body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("asset must be immutable, got %q", cc)
	}
}

func TestSPAHandlerIcons(t *testing.T) {
	h := spaHandler(testDist())
	for path, want := range map[string][]string{
		"/favicon.svg":          {"image/svg+xml"},
		"/favicon.ico":          {"image/x-icon", "image/vnd.microsoft.icon"},
		"/apple-touch-icon.png": {"image/png"},
	} {
		if got := get(t, h, path).Header().Get("Content-Type"); !slices.Contains(want, got) {
			t.Errorf("GET %s: Content-Type %q, want one of %v", path, got, want)
		}
	}
}
