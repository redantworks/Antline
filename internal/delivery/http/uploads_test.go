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

	"github.com/redantworks/antline/internal/pkg/jwt"
	"github.com/redantworks/antline/internal/storage"
	"github.com/redantworks/antline/internal/usecase"
)

func testRouterUploads(t *testing.T) (http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	key := "avatar/123e4567-e89b-12d3-a456-426614174000.webp"
	body := []byte("RIFFxxxxWEBP-fake")
	if err := os.MkdirAll(filepath.Join(dir, "avatar"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(key)), body, 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := jwt.New("test-secret-at-least-16-chars", "1h")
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

	// Uploads are served directly, not through the SPA fallback.
	req := httptest.NewRequest(http.MethodGet, "/uploads/"+key, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET uploads = %d", rec.Code)
	}
	body, _ := io.ReadAll(rec.Result().Body)
	if !strings.HasPrefix(string(body), "RIFF") {
		t.Fatalf("not the uploaded file content: %q", body)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("wrong cache header: %q", cc)
	}

	// Traversal is rejected.
	req = httptest.NewRequest(http.MethodGet, "/uploads/../../go.mod", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("traversal must be rejected")
	}
}
