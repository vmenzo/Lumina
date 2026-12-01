package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func requestWithPrincipal(p *AuthPrincipal) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	return r.WithContext(context.WithValue(r.Context(), UserCtxKey, p))
}

func TestRequireScope(t *testing.T) {
	endpoint := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	auth := &Authenticator{}

	tests := []struct {
		name   string
		p      *AuthPrincipal
		scope  string
		status int
	}{
		{name: "read token cannot upload", p: &AuthPrincipal{IsToken: true, Scopes: []string{"read"}}, scope: "upload", status: http.StatusForbidden},
		{name: "upload token cannot read", p: &AuthPrincipal{IsToken: true, Scopes: []string{"upload"}}, scope: "read", status: http.StatusForbidden},
		{name: "matching scope allowed", p: &AuthPrincipal{IsToken: true, Scopes: []string{"read"}}, scope: "read", status: http.StatusNoContent},
		{name: "admin scope allowed", p: &AuthPrincipal{IsToken: true, Scopes: []string{"admin"}}, scope: "upload", status: http.StatusNoContent},
		{name: "browser session is not scope limited", p: &AuthPrincipal{UserID: 1}, scope: "upload", status: http.StatusNoContent},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			auth.RequireScope(tt.scope)(endpoint).ServeHTTP(rr, requestWithPrincipal(tt.p))
			if rr.Code != tt.status {
				t.Fatalf("status = %d, want %d", rr.Code, tt.status)
			}
		})
	}
}

func TestRequireBrowserSessionRejectsAPIToken(t *testing.T) {
	endpoint := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	auth := &Authenticator{}

	for _, tt := range []struct {
		name   string
		p      *AuthPrincipal
		status int
	}{
		{name: "API token rejected", p: &AuthPrincipal{IsToken: true, Scopes: []string{"admin"}}, status: http.StatusForbidden},
		{name: "browser session allowed", p: &AuthPrincipal{UserID: 1}, status: http.StatusNoContent},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			auth.RequireBrowserSession(endpoint).ServeHTTP(rr, requestWithPrincipal(tt.p))
			if rr.Code != tt.status {
				t.Fatalf("status = %d, want %d", rr.Code, tt.status)
			}
		})
	}
}

func TestClientIPDoesNotTrustVisitorHeaders(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/upload", nil)
	r.RemoteAddr = "203.0.113.10:12345"
	r.Header.Set("X-Forwarded-For", "198.51.100.99")
	r.Header.Set("CF-Connecting-IP", "198.51.100.98")
	if got := ClientIP(r); got != "203.0.113.10" {
		t.Fatalf("untrusted headers bypass identity: %s", got)
	}
	r.RemoteAddr = "172.18.0.2:12345"
	r.Header.Set("X-Forwarded-For", "198.51.100.99, 203.0.113.10")
	if got := ClientIP(r); got != "203.0.113.10" {
		t.Fatalf("proxy's actual client should win over spoofed CF header: %s", got)
	}
}
