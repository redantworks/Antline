package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testDist() fstest.MapFS {
	return fstest.MapFS{
		"dist/index.html":           {Data: []byte("<html>spa</html>")},
		"dist/assets/app-abc123.js": {Data: []byte("console.log(1)")},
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

	// Root menyajikan index.html dengan CSP dokumen (bukan CSP ketat API).
	rec := get(t, h, "/")
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), "spa") {
		t.Fatalf("GET / harus index.html, dapat %q", body)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("CSP dokumen salah: %q", csp)
	}
	if cc := rec.Header().Get("Cache-Control"); cc == "public, max-age=31536000, immutable" {
		t.Fatal("index.html tidak boleh di-cache lama")
	}

	// Path client-side jatuh ke index.html (SPA fallback).
	rec = get(t, h, "/users")
	body, _ = io.ReadAll(rec.Result().Body)
	if !strings.Contains(string(body), "spa") {
		t.Fatalf("GET /users harus fallback index.html, dapat %q", body)
	}

	// Aset hash disajikan langsung + cache lama.
	rec = get(t, h, "/assets/app-abc123.js")
	body, _ = io.ReadAll(rec.Result().Body)
	if string(body) != "console.log(1)" {
		t.Fatalf("aset salah: %q", body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("aset harus immutable, dapat %q", cc)
	}
}
