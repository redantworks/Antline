package http

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// uploadsHandler serves local uploads at /uploads/*.
// Keys are unique per upload (uuid), so they are safe to cache for long.
func uploadsHandler(dir string) http.Handler {
	files := http.StripPrefix("/uploads/", http.FileServer(http.Dir(dir)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
}

// spaCSP relaxes the strict API CSP for HTML documents: the Vite bundle loads
// from the same origin and inline styles (used by Tailwind and React) are
// allowed, but framing is still rejected.
const spaCSP = "default-src 'self'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data: https://*.googleusercontent.com; " +
	"font-src 'self'; connect-src 'self'; " +
	"frame-ancestors 'none'; base-uri 'self'; " +
	// The GitHub App manifest is posted as a form to github.com.
	"form-action 'self' https://github.com"

// spaHandler serves the static frontend with an SPA fallback: paths that are
// not files (e.g. /login) get index.html so that react-router can route them
// on the client.
func spaHandler(dist fs.FS) http.Handler {
	root, err := fs.Sub(dist, "dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "frontend not built (run make web-build)", http.StatusServiceUnavailable)
		})
	}
	files := http.FileServer(http.FS(root))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if _, err := fs.Stat(root, p); err != nil {
			p = "index.html"
			r.URL.Path = "/"
		}
		if p == "index.html" || strings.HasSuffix(p, ".html") {
			// Override the strict API CSP: the document needs its own scripts and styles.
			w.Header().Set("Content-Security-Policy", spaCSP)
			w.Header().Set("Cache-Control", "no-cache")
		} else if strings.HasPrefix("/"+p, "/assets/") {
			// Hashed Vite assets: safe to cache for long.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}
