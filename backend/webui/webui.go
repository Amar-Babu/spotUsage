// Package webui embeds and serves SpotUsage's browser-based dashboard —
// a static HTML/CSS/JS app (no build step, no dependencies) that talks to
// the same REST API the Electron tray app and CLI already use. Embedding
// via go:embed means the backend binary is self-contained; no separate
// asset deployment step.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var staticFS embed.FS

// Handler returns an http.Handler serving the embedded static/ directory
// at the root path. Callers must mount this AFTER all /api/* routes are
// registered on the same mux.Router — gorilla/mux matches routes in
// registration order, and this handler's PathPrefix("/") would otherwise
// shadow every API route registered after it.
func Handler() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		// static/ is embedded at compile time via the go:embed directive
		// above — this can only fail if that directive itself is broken,
		// which build would already have caught. Not a runtime condition.
		panic("webui: embedded static/ directory missing: " + err.Error())
	}
	return http.FileServer(http.FS(sub))
}
