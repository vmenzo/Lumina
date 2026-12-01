package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"lumina-imagehost/internal/middleware"
)

type davMultistatus struct {
	XMLName   xml.Name      `xml:"D:multistatus"`
	Xmlns     string        `xml:"xmlns:D,attr"`
	Responses []davResponse `xml:"D:response"`
}

type davResponse struct {
	Href     string      `xml:"D:href"`
	Propstat davPropstat `xml:"D:propstat"`
}

type davPropstat struct {
	Prop   davProp `xml:"D:prop"`
	Status string  `xml:"D:status"`
}

type davProp struct {
	DisplayName   string           `xml:"D:displayname,omitempty"`
	ResourceType  *davResourceType `xml:"D:resourcetype"`
	ContentLength int64            `xml:"D:getcontentlength,omitempty"`
	ContentType   string           `xml:"D:getcontenttype,omitempty"`
	LastModified  string           `xml:"D:getlastmodified,omitempty"`
}

type davResourceType struct {
	Collection *struct{} `xml:"D:collection,omitempty"`
}

// authenticateWebDAV validates HTTP Basic Auth using username + (API token lum_... OR account password if 2FA is not enabled).
func (s *Server) authenticateWebDAV(r *http.Request) *middleware.AuthPrincipal {
	user, pass, ok := r.BasicAuth()
	if !ok || user == "" || pass == "" {
		return nil
	}
	// 1. Support API Token as Basic Auth password
	if strings.HasPrefix(pass, "lum_") {
		sum := sha256.Sum256([]byte(pass))
		hashHex := hex.EncodeToString(sum[:])
		var p middleware.AuthPrincipal
		var status string
		err := s.Pool.QueryRow(r.Context(), `
			SELECT t.user_id, u.username, u.role, u.status, t.scopes
			FROM api_tokens t JOIN users u ON u.id = t.user_id
			WHERE t.token_hash = $1 AND (t.expires_at IS NULL OR t.expires_at > NOW())
		`, hashHex).Scan(&p.UserID, &p.Username, &p.Role, &status, &p.Scopes)
		if err == nil && status == "active" {
			p.IsToken = true
			return &p
		}
		return nil
	}
	// 2. Support username/email + password (blocked when 2FA is enabled; require API Token instead)
	var uid int64
	var uname, role, passHash, status string
	var totpEnabled bool
	err := s.Pool.QueryRow(r.Context(), `
		SELECT id, username, role, password_hash, status, totp_enabled
		FROM users WHERE LOWER(username) = LOWER($1) OR LOWER(email) = LOWER($1)
	`, user).Scan(&uid, &uname, &role, &passHash, &status, &totpEnabled)
	if err != nil || status != "active" || totpEnabled || passHash == "" {
		return nil
	}
	if bcrypt.CompareHashAndPassword([]byte(passHash), []byte(pass)) != nil {
		return nil
	}
	return &middleware.AuthPrincipal{UserID: uid, Username: uname, Role: role}
}

const (
	// webdavAuthFailLimit caps consecutive failed Basic Auth attempts per
	// client IP. /webdav authenticates on every request, so without a cap
	// it would allow unlimited password guessing around the login
	// endpoint's 20/min limit. Only failures are counted, so
	// legitimate bulk WebDAV use (which authenticates successfully) is
	// unaffected. Redis is used for the counter; if Redis is unreachable
	// the limiter fails open so WebDAV does not go down with Redis.
	webdavAuthFailLimit = 10
	webdavAuthFailTTL   = 10 * time.Minute
)

// webdavAuthBlocked reports whether this client IP has exhausted its failed
// WebDAV authentication budget.
func (s *Server) webdavAuthBlocked(r *http.Request) bool {
	if s.Redis == nil {
		return false
	}
	n, err := s.Redis.Get(r.Context(), "webdav_auth_fail:"+middleware.ClientIP(r)).Int()
	return err == nil && n >= webdavAuthFailLimit
}

// recordWebDAVAuthFailure counts one failed WebDAV authentication for the
// client IP. The shared Lua limiter increments and sets the TTL atomically
// (also repairing keys left without one), so the window always expires
// 10 minutes after its first failure and never needs an explicit reset.
// A successful login deliberately does not clear the counter: otherwise an
// attacker holding any valid account could interleave one good login every
// few guesses and brute-force other accounts from the same IP indefinitely.
func (s *Server) recordWebDAVAuthFailure(r *http.Request) {
	if s.Redis == nil {
		return
	}
	_, _ = middleware.CheckRateLimit(r.Context(), s.Redis, "webdav_auth_fail:"+middleware.ClientIP(r), webdavAuthFailLimit, webdavAuthFailTTL)
}

// ServeWebDAV exposes the user's Lumina gallery as a mountable WebDAV drive at /webdav/*.
func (s *Server) ServeWebDAV(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.Header().Set("DAV", "1")
		w.Header().Set("Allow", "OPTIONS, PROPFIND, GET, HEAD, PUT, DELETE")
		w.WriteHeader(http.StatusOK)
		return
	}

	if s.webdavAuthBlocked(r) {
		w.Header().Set("Retry-After", "600")
		http.Error(w, "Too many failed login attempts, please try again later", http.StatusTooManyRequests)
		return
	}
	p := s.authenticateWebDAV(r)
	if p == nil {
		s.recordWebDAVAuthFailure(r)
		w.Header().Set("WWW-Authenticate", `Basic realm="Lumina WebDAV"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	subPath := strings.TrimPrefix(r.URL.Path, "/webdav")
	subPath = strings.Trim(subPath, "/")

	switch r.Method {
	case "PROPFIND":
		if !p.HasScope("read") {
			http.Error(w, "Forbidden: token lacks read scope", http.StatusForbidden)
			return
		}
		s.webdavPropfind(w, r, p, subPath)
	case http.MethodGet, http.MethodHead:
		if !p.HasScope("read") {
			http.Error(w, "Forbidden: token lacks read scope", http.StatusForbidden)
			return
		}
		s.webdavGet(w, r, p, subPath)
	case http.MethodPut:
		if !p.HasScope("upload") {
			http.Error(w, "Forbidden: token lacks upload scope", http.StatusForbidden)
			return
		}
		s.webdavPut(w, r, p, subPath)
	case http.MethodDelete:
		if !p.HasScope("upload") {
			http.Error(w, "Forbidden: token lacks upload scope", http.StatusForbidden)
			return
		}
		s.webdavDelete(w, r, p, subPath)
	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

// resolveWebDAVShortCode handles both standard short_codes and custom aliases containing underscores.
func (s *Server) resolveWebDAVShortCode(ctx context.Context, userID int64, subPath string) string {
	base := path.Base(subPath)
	// First try exact match against "<short_code>_<original_name>" in DB so custom aliases with '_' never truncate
	var exactCode string
	if err := s.Pool.QueryRow(ctx, `
		SELECT short_code FROM user_assets
		WHERE user_id = $1 AND deleted_at IS NULL
		  AND (short_code || '_' || replace(original_name, '/', '_')) = $2
		LIMIT 1
	`, userID, base).Scan(&exactCode); err == nil && exactCode != "" {
		return exactCode
	}
	if idx := strings.IndexByte(base, '_'); idx > 0 {
		return base[:idx]
	}
	if dot := strings.IndexByte(base, '.'); dot > 0 {
		return base[:dot]
	}
	return base
}

func (s *Server) webdavPropfind(w http.ResponseWriter, r *http.Request, p *middleware.AuthPrincipal, subPath string) {
	depth := r.Header.Get("Depth")
	if depth == "" {
		depth = "1"
	}

	ms := davMultistatus{Xmlns: "DAV:"}
	if subPath != "" {
		code := s.resolveWebDAVShortCode(r.Context(), p.UserID, subPath)
		var name, mime, modStatus string
		var sz int64
		var created time.Time
		var expiresAt *time.Time
		err := s.Pool.QueryRow(r.Context(), `
			SELECT ua.original_name, so.size_bytes, so.mime_type, ua.created_at, so.moderation_status, ua.expires_at
			FROM user_assets ua JOIN storage_objects so ON so.id = ua.object_id
			WHERE ua.short_code = $1 AND ua.user_id = $2 AND ua.deleted_at IS NULL
		`, code, p.UserID).Scan(&name, &sz, &mime, &created, &modStatus, &expiresAt)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		// Hide blocked/expired entries from single-file PROPFIND, the
		// same way the listing below excludes them.
		if modStatus == "blocked" || (expiresAt != nil && time.Now().After(*expiresAt)) {
			http.NotFound(w, r)
			return
		}
		ms.Responses = append(ms.Responses, davResponse{
			Href: "/webdav/" + url.PathEscape(path.Base(subPath)),
			Propstat: davPropstat{
				Prop: davProp{
					DisplayName:   path.Base(subPath),
					ResourceType:  &davResourceType{},
					ContentLength: sz,
					ContentType:   mime,
					LastModified:  created.UTC().Format(http.TimeFormat),
				},
				Status: "HTTP/1.1 200 OK",
			},
		})
	} else {
		ms.Responses = append(ms.Responses, davResponse{
			Href: "/webdav/",
			Propstat: davPropstat{
				Prop: davProp{
					DisplayName:  "webdav",
					ResourceType: &davResourceType{Collection: &struct{}{}},
				},
				Status: "HTTP/1.1 200 OK",
			},
		})
	}

	if depth != "0" && subPath == "" {
		rows, err := s.Pool.Query(r.Context(), `
			SELECT ua.short_code, ua.original_name, so.size_bytes, so.mime_type, ua.created_at
			FROM user_assets ua
			JOIN storage_objects so ON so.id = ua.object_id
			WHERE ua.user_id = $1 AND ua.deleted_at IS NULL
			  AND so.moderation_status <> 'blocked'
			  AND (ua.expires_at IS NULL OR ua.expires_at > NOW())
			ORDER BY ua.created_at DESC LIMIT 300
		`, p.UserID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var code, name, mime string
				var sz int64
				var created time.Time
				if rows.Scan(&code, &name, &sz, &mime, &created) == nil {
					entryName := fmt.Sprintf("%s_%s", code, strings.ReplaceAll(name, "/", "_"))
					ms.Responses = append(ms.Responses, davResponse{
						Href: "/webdav/" + url.PathEscape(entryName),
						Propstat: davPropstat{
							Prop: davProp{
								DisplayName:   entryName,
								ResourceType:  &davResourceType{},
								ContentLength: sz,
								ContentType:   mime,
								LastModified:  created.UTC().Format(http.TimeFormat),
							},
							Status: "HTTP/1.1 200 OK",
						},
					})
				}
			}
		}
	}

	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(ms)
}

func (s *Server) webdavGet(w http.ResponseWriter, r *http.Request, p *middleware.AuthPrincipal, subPath string) {
	if subPath == "" {
		w.WriteHeader(http.StatusOK)
		return
	}
	code := s.resolveWebDAVShortCode(r.Context(), p.UserID, subPath)
	var engine, key, mime, modStatus string
	var expiresAt *time.Time
	err := s.Pool.QueryRow(r.Context(), `
		SELECT so.storage_engine, so.object_key, so.mime_type, so.moderation_status, ua.expires_at
		FROM user_assets ua
		JOIN storage_objects so ON so.id = ua.object_id
		WHERE ua.short_code = $1 AND ua.user_id = $2 AND ua.deleted_at IS NULL
	`, code, p.UserID).Scan(&engine, &key, &mime, &modStatus, &expiresAt)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// WebDAV is owner-only, so pending images stay downloadable here
	// (consistent with the /raw owner preview); blocked and expired
	// images are refused instead of served from storage.
	if modStatus == "blocked" {
		http.Error(w, "Image blocked", http.StatusUnavailableForLegalReasons)
		return
	}
	if expiresAt != nil && time.Now().After(*expiresAt) {
		http.Error(w, "Image expired", http.StatusGone)
		return
	}
	drv, err := s.Router.GetDriver(engine)
	if err != nil {
		http.Error(w, "storage unavailable", http.StatusServiceUnavailable)
		return
	}
	rc, sz, ct, err := drv.Get(r.Context(), key)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer rc.Close()
	if mime != "" {
		ct = mime
	}
	// An SVG is active content: served inline from this origin, a
	// malicious SVG uploaded by one user could script against the site
	// in another user's browser. Serve it sandboxed and never sniffed,
	// so it cannot execute as HTML/script.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if ct == "image/svg+xml" {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Content-Disposition", "attachment")
	}
	w.Header().Set("Content-Type", ct)
	if sz > 0 {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", sz))
	}
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = io.Copy(w, rc)
}

func (s *Server) webdavPut(w http.ResponseWriter, r *http.Request, p *middleware.AuthPrincipal, subPath string) {
	_, policy, quota, used, err := s.resolveUploadRoleAndQuota(r.Context(), p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	if !s.checkUploadRate(w, r, p, policy) {
		return
	}

	data, err := io.ReadAll(io.LimitReader(r.Body, policy.MaxFileSizeBytes+1))
	if err != nil || int64(len(data)) == 0 || int64(len(data)) > policy.MaxFileSizeBytes {
		http.Error(w, "invalid file size", http.StatusRequestEntityTooLarge)
		return
	}
	if used+int64(len(data)) > quota {
		http.Error(w, "quota exceeded", http.StatusInsufficientStorage)
		return
	}
	filename := path.Base(subPath)
	if filename == "" || filename == "." {
		filename = "webdav_" + randomCode(6) + ".jpg"
	}
	mimeType := detectImageMime(data, filename)
	if !containsStr(policy.AllowedMimes, mimeType) {
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	// WebDAV is a personal mounted drive, not a publishing endpoint:
	// uploads here default to private (the owner can publish them from
	// the gallery).
	if _, _, err := s.storeRawBytes(r.Context(), p, policy, data, filename, mimeType, "smart", nil, "private", "", nil); err != nil {
		if isDecodeBusy(err) {
			setDecodeBusyRetryAfter(w)
			http.Error(w, decodeBusyMessage, http.StatusServiceUnavailable)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) webdavDelete(w http.ResponseWriter, r *http.Request, p *middleware.AuthPrincipal, subPath string) {
	code := s.resolveWebDAVShortCode(r.Context(), p.UserID, subPath)
	refs, err := s.updateAssetsReturningRefs(r.Context(), `deleted_at = NOW()`, `ua.short_code = $1 AND ua.user_id = $2 AND ua.deleted_at IS NULL`, code, p.UserID)
	if err != nil || len(refs) == 0 {
		http.NotFound(w, r)
		return
	}
	s.revoke(refs...)
	w.WriteHeader(http.StatusNoContent)
}
