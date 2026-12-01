// Package docs serves the Lumina OpenAPI specification and its offline
// Swagger UI viewer.
//
// The specification (openapi.json) is written from the real route table in
// apps/api/cmd/server/main.go and the handler implementations: it only
// documents routes that actually exist, with request/response shapes taken
// from the handler code.
//
// Swagger UI 5.17.14 (Apache-2.0, https://github.com/swagger-api/swagger-ui)
// is vendored under swagger-ui/ — no CDN is involved, so the viewer works
// without internet access. Only the files the viewer needs are included:
// the bundle, the standalone preset, the stylesheet and the favicons.
package docs

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed openapi.json swagger-ui
var assets embed.FS

// ServeOpenAPI serves the OpenAPI 3.0 specification as JSON.
//
// Public, like /api/health and /api/v1/site/info: the specification
// describes the API surface (which the web frontend already reveals) but
// contains no secrets or credentials.
func ServeOpenAPI(w http.ResponseWriter, r *http.Request) {
	data, err := assets.ReadFile("openapi.json")
	if err != nil {
		http.Error(w, "openapi spec unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}

// ServeDocs serves the vendored Swagger UI viewer.
//
// It is mounted at both /docs and /api/docs (plus their /* subpaths):
// /docs works when talking to the API directly, /api/docs works through
// the Caddy reverse proxy, which only forwards /api/* to the API. A bare
// /docs or /api/docs redirects to the trailing-slash form so the viewer's
// relative asset URLs and its "../openapi.json" spec reference resolve
// against the matching mount point.
func ServeDocs(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	var rest string
	switch {
	case path == "/docs" || path == "/api/docs":
		http.Redirect(w, r, path+"/", http.StatusFound)
		return
	case strings.HasPrefix(path, "/docs/"):
		rest = strings.TrimPrefix(path, "/docs/")
	case strings.HasPrefix(path, "/api/docs/"):
		rest = strings.TrimPrefix(path, "/api/docs/")
	default:
		http.NotFound(w, r)
		return
	}
	// An empty rest means the directory root: leave the path as "/" so
	// http.FileServer serves swagger-ui/index.html itself. Rewriting it
	// to "/index.html" would make FileServer redirect to "./" instead.
	ui, err := fs.Sub(assets, "swagger-ui")
	if err != nil {
		http.Error(w, "docs unavailable", http.StatusInternalServerError)
		return
	}
	u := *r.URL
	u.Path = "/" + rest
	r2 := r.Clone(r.Context())
	r2.URL = &u
	http.FileServer(http.FS(ui)).ServeHTTP(w, r2)
}
