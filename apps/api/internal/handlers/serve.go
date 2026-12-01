package handlers

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/crypto/bcrypt"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/middleware"
)

func matchRefererDomain(host, rule string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	rule = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(rule), "."))
	if rule == "" {
		return false
	}
	return host == rule || strings.HasSuffix(host, "."+rule)
}

func (s *Server) checkAccessPolicy(w http.ResponseWriter, r *http.Request) bool {
	sec := s.getSiteSetting(r.Context(), "security")

	// 1. IP Blacklist check
	clientIP := middleware.ClientIP(r)
	if ipList, ok := sec["ip_blacklist"].([]any); ok {
		for _, item := range ipList {
			if ipStr, ok := item.(string); ok && strings.TrimSpace(ipStr) != "" && strings.TrimSpace(ipStr) == clientIP {
				http.Error(w, "Access denied by Lumina IP policy", http.StatusForbidden)
				return false
			}
		}
	}

	// 2. Referer hotlink check (with exact/subdomain matching & optional block_empty_referer)
	refMode, _ := sec["referer_mode"].(string)
	blockEmpty, _ := sec["block_empty_referer"].(bool)
	if refMode == "whitelist" || refMode == "blacklist" {
		ref := strings.TrimSpace(r.Header.Get("Referer"))
		if ref == "" {
			if refMode == "whitelist" && blockEmpty {
				http.Error(w, "Empty referer blocked by Lumina policy", http.StatusForbidden)
				return false
			}
		} else if u, err := url.Parse(ref); err == nil {
			host := strings.ToLower(u.Hostname())
			matched := false
			if arr, ok := sec["referer_list"].([]any); ok {
				for _, item := range arr {
					if d, ok := item.(string); ok && matchRefererDomain(host, d) {
						matched = true
						break
					}
				}
			}
			if (refMode == "whitelist" && !matched) || (refMode == "blacklist" && matched) {
				http.Error(w, "Hotlink blocked by Lumina referer policy", http.StatusForbidden)
				return false
			}
		}
	}
	return true
}

func (s *Server) ServeRawImage(w http.ResponseWriter, r *http.Request) {
	// Access failures and protected images must never be reused from a cache.
	w.Header().Set("Cache-Control", "private, no-store")
	if !s.checkAccessPolicy(w, r) {
		return
	}

	code := chi.URLParam(r, "code")
	// Strip optional extension (e.g. /raw/abc12345.webp -> abc12345)
	if dot := strings.IndexByte(code, '.'); dot > 0 {
		code = code[:dot]
	}

	var (
		assetID    int64
		ownerID    *int64
		engine     string
		key        string
		mimeType   string
		shaHex     string
		modStatus  string
		visibility string
		passHash   string
		expiresAt  *time.Time
	)
	err := s.Pool.QueryRow(r.Context(), `
		SELECT ua.id, ua.user_id, so.storage_engine, so.object_key, so.mime_type, so.sha256,
		       so.moderation_status, ua.visibility, ua.access_password_hash, ua.expires_at
		FROM user_assets ua
		JOIN storage_objects so ON so.id = ua.object_id
		WHERE ua.short_code = $1 AND ua.deleted_at IS NULL
	`, code).Scan(&assetID, &ownerID, &engine, &key, &mimeType, &shaHex, &modStatus, &visibility, &passHash, &expiresAt)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if modStatus == "blocked" {
		http.Error(w, "Image blocked", http.StatusUnavailableForLegalReasons)
		return
	}
	if modStatus != "passed" {
		// Pending (or unknown-status) images must never be publicly
		// accessible: they are served from upload time until moderation
		// completes, and a dead webhook would leave them visible forever.
		// The owner and admins may still preview their own pending image.
		// Exception: a valid HMAC-signed /raw link is allowed through.
		// The moderation webhook receives exactly such a signed link as
		// the image URL, so blocking signed requests here deadlocks
		// moderation: the webhook can never fetch the image to judge it,
		// and local-engine / no-public-URL deployments never recover.
		// A signed link is only issued to the uploader / share creator,
		// so this does not make the image public.
		if s.verifyRawSignature(code, r.URL.Query().Get("exp"), r.URL.Query().Get("sig")) {
			// fall through: signed request may fetch a pending image
		} else if p := middleware.PrincipalFromCtx(r.Context()); p == nil || (p.Role != "admin" && (ownerID == nil || *ownerID != p.UserID)) {
			http.Error(w, "Image under review", http.StatusUnavailableForLegalReasons)
			return
		}
	}
	if expiresAt != nil && time.Now().After(*expiresAt) {
		http.Error(w, "Image expired", http.StatusGone)
		return
	}

	// 3. Enforce private / password visibility with HMAC signed link, owner auth, or password
	if visibility == "private" || visibility == "password" {
		allowed := false
		if s.verifyRawSignature(code, r.URL.Query().Get("exp"), r.URL.Query().Get("sig")) {
			allowed = true
		}
		if !allowed {
			if p := middleware.PrincipalFromCtx(r.Context()); p != nil {
				if p.Role == "admin" || (ownerID != nil && *ownerID == p.UserID) {
					allowed = true
				}
			}
		}
		if !allowed && visibility == "password" && passHash != "" {
			pwd := r.URL.Query().Get("password")
			if pwd == "" {
				pwd = r.Header.Get("X-Share-Password")
			}
			if pwd != "" && bcrypt.CompareHashAndPassword([]byte(passHash), []byte(pwd)) == nil {
				allowed = true
			}
		}
		if !allowed {
			http.Error(w, "Private or password-protected image requires a signed URL or authentication", http.StatusForbidden)
			return
		}
	}

	// Async view count & daily analytics update
	go func(aid int64, uid *int64) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.Pool.Exec(bgCtx, `UPDATE user_assets SET view_count = view_count + 1 WHERE id = $1`, aid)
		db.RecordDailyStat(bgCtx, s.Pool, uid, 0, 1, 0)
	}(assetID, ownerID)

	// Only a passed, public/unlisted, non-expiring image may be served from
	// shared caches or redirected to a permanent bucket URL. Everything
	// else (private, password, expiring, pending review via owner/signed
	// access) stays private, no-store, set at the top of this handler.
	publicCacheable := modStatus == "passed" && (visibility == "public" || visibility == "unlisted") && expiresAt == nil

	// If stored in external S3/R2 with a public URL (and not SVG), 302 redirect directly
	if publicCacheable && engine != "local" && mimeType != "image/svg+xml" {
		if drv, err := s.Router.GetDriver(engine); err == nil {
			if pub := drv.PublicURL(key); pub != "" {
				http.Redirect(w, r, pub, http.StatusFound)
				return
			}
		}
	}

	if publicCacheable {
		// Visibility, deletion and moderation may change while the short code
		// remains stable. Revalidate before serving a cached public image.
		w.Header().Set("Cache-Control", "public, no-cache")
	}
	etag := `"` + shaHex + `"`
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}

	drv, err := s.Router.GetDriver(engine)
	if err != nil {
		http.Error(w, "Storage engine unavailable", http.StatusServiceUnavailable)
		return
	}
	rc, size, ct, err := drv.Get(r.Context(), key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close()

	if mimeType != "" {
		ct = mimeType
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("ETag", etag)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Prevent Stored XSS when serving SVG files on the same origin
	if ct == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
		safeCode := strings.NewReplacer(`"`, "", "\\", "", "\r", "", "\n", "", "/", "_").Replace(code)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.svg"`, safeCode))
	} else if r.URL.Query().Get("download") == "1" {
		safeCode := strings.NewReplacer(`"`, "", "\\", "", "\r", "", "\n", "", "/", "_").Replace(code)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeCode))
	}
	if size > 0 {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
	}
	_, _ = io.Copy(w, rc)
}
