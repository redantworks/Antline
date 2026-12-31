package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/oauth2"

	"github.com/redantworks/redantworks-go-boilerplate/internal/pkg/jwt"
	"github.com/redantworks/redantworks-go-boilerplate/internal/storage"
	"github.com/redantworks/redantworks-go-boilerplate/internal/usecase"
)

func testRouterUploads(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	key := "avatar/123e4567-e89b-12d3-a456-426614174000.webp"
	body := []byte("RIFFxxxxWEBP-palsu")
	if err := os.MkdirAll(filepath.Join(dir, "avatar"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(key)), body, 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := jwt.New("rahasia-untuk-tes-min-16-karakter", "1h")
	if err != nil {
		t.Fatal(err)
	}
	store := storage.NewLocal(dir, "/uploads")
	r := NewRouter(Deps{
		OIDC:       usecase.NewOIDCUsecase(nil, nil),
		OAuth:      &oauth2.Config{},
		Users:      usecase.NewUserUsecase(nil, store),
		Assets:     usecase.NewAssetUsecase(store),
		JWT:        m,
		Frontend:   "http://localhost:5173",
		UploadsDir: dir,
	})
	return r, key
}

func TestUploadsServing(t *testing.T) {
	r, key := testRouterUploads(t)

	// File upload disajikan langsung, bukan fallback SPA.
	req := httptest.NewRequest(http.MethodGet, "/uploads/"+key, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET uploads = %d", rec.Code)
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.HasPrefix(string(body), "RIFF") {
		t.Fatalf("bukan isi file upload: %q", body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("cache salah: %q", cc)
	}

	// Traversal ditolak.
	req = httptest.NewRequest(http.MethodGet, "/uploads/../../go.mod", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("traversal harus ditolak")
	}
}
