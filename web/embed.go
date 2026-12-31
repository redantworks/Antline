// Package webui provides the frontend build output (web/dist) embedded in the
// Go binary. The dist folder must exist at go build time; run
// `make web-build` if it does not.
package webui

import "embed"

// Dist holds the output of `bun run build` in web/.
//
//go:embed dist
var Dist embed.FS
