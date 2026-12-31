package http

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// uploadsHandler menyajikan file upload lokal di /uploads/*.
// Key bersifat content-addressed (uuid), jadi aman di-cache lama.
func uploadsHandler(dir string) http.Handler {
	files := http.StripPrefix("/uploads/", http.FileServer(http.Dir(dir)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
}

// spaCSP melonggarkan CSP ketat API khusus untuk dokumen HTML: bundle
// Vite dimuat dari origin yang sama, inline style (dipakai Tailwind dan
// React) diizinkan, tapi framing tetap ditolak.
const spaCSP = "default-src 'self'; script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; " +
	"frame-ancestors 'none'; base-uri 'self'; form-action 'self'"

// spaHandler menyajikan file statis frontend dengan fallback SPA:
// path yang bukan file (mis. /users) dikembalikan ke index.html agar
// react-router mengambil alih routing di sisi klien.
func spaHandler(dist fs.FS) http.Handler {
	root, err := fs.Sub(dist, "dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "frontend belum dibuild (jalankan make web-build)", http.StatusServiceUnavailable)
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
			// Timpa CSP ketat API: dokumen butuh script/style sendiri.
			w.Header().Set("Content-Security-Policy", spaCSP)
			w.Header().Set("Cache-Control", "no-cache")
		} else if strings.HasPrefix("/"+p, "/assets/") {
			// Aset Vite ber-hash: aman di-cache lama.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}
