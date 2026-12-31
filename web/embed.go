// Package webui menyediakan hasil build frontend (web/dist) yang
// dibenamkan ke binary Go. Folder dist wajib ada saat go build —
// jalankan `make web-build` bila belum ada.
package webui

import "embed"

// Dist berisi output `npm run build` di web/.
//
//go:embed dist
var Dist embed.FS
