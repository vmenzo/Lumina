package docs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeOpenAPI(t *testing.T) {
	rec := httptest.NewRecorder()
	ServeOpenAPI(rec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var spec struct {
		OpenAPI string `json:"openapi"`
		Paths   map[string]any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("spec is not valid JSON: %v", err)
	}
	if spec.OpenAPI != "3.0.3" {
		t.Fatalf("openapi = %q, want 3.0.3", spec.OpenAPI)
	}
	if len(spec.Paths) < 80 {
		t.Fatalf("spec has %d paths, want at least 80", len(spec.Paths))
	}
	for _, want := range []string{"/api/v1/auth/login", "/api/v1/upload", "/api/v1/admin/users", "/raw/{code}", "/webdav/{path}", "/docs", "/openapi.json"} {
		if _, ok := spec.Paths[want]; !ok {
			t.Errorf("spec is missing path %s", want)
		}
	}
}

func TestServeDocs(t *testing.T) {
	cases := []struct {
		path       string
		wantCode   int
		wantSubstr string
	}{
		{"/docs", http.StatusFound, ""},
		{"/api/docs", http.StatusFound, ""},
		{"/docs/", http.StatusOK, "swagger-ui-bundle.js"},
		{"/api/docs/", http.StatusOK, "swagger-ui-bundle.js"},
		{"/docs/swagger-ui-bundle.js", http.StatusOK, "SwaggerUIBundle"},
		{"/api/docs/swagger-ui.css", http.StatusOK, ".swagger-ui"},
		{"/docs/favicon-32x32.png", http.StatusOK, ""},
		{"/docs/nonexistent.js", http.StatusNotFound, ""},
		{"/docs/../openapi.json", http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		ServeDocs(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.wantCode {
			t.Errorf("GET %s: status = %d, want %d", tc.path, rec.Code, tc.wantCode)
			continue
		}
		if tc.wantSubstr != "" && !strings.Contains(rec.Body.String(), tc.wantSubstr) {
			t.Errorf("GET %s: body does not contain %q", tc.path, tc.wantSubstr)
		}
	}

	// Bare /docs redirects to the trailing-slash form (relative asset URLs
	// only resolve correctly from there).
	rec := httptest.NewRecorder()
	ServeDocs(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if loc := rec.Header().Get("Location"); loc != "/docs/" {
		t.Errorf("GET /docs: Location = %q, want /docs/", loc)
	}
	rec = httptest.NewRecorder()
	ServeDocs(rec, httptest.NewRequest(http.MethodGet, "/api/docs", nil))
	if loc := rec.Header().Get("Location"); loc != "/api/docs/" {
		t.Errorf("GET /api/docs: Location = %q, want /api/docs/", loc)
	}
}
