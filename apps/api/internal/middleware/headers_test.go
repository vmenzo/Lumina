package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPIResponsesNeverCacheCredentialsOrErrors(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusInternalServerError} {
		rr := httptest.NewRecorder()
		SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })).ServeHTTP(rr, httptest.NewRequest("POST", "/api/v1/auth/login", nil))
		if rr.Header().Get("Cache-Control") != "no-store" || rr.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("unsafe headers on status %d: %v", status, rr.Header())
		}
	}
}
