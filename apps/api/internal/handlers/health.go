package handlers

import (
	"context"
	"net/http"
	"time"
)

// Readiness verifies dependencies without exposing credentials or internal errors.
func (s *Server) Readiness(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if s.Pool == nil || s.Redis == nil || s.Pool.Ping(ctx) != nil || s.Redis.Ping(ctx).Err() != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
