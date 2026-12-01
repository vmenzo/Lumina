package handlers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"lumina-imagehost/internal/cdn"
	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/db/sqlc"
	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/worker"
)

type Server struct {
	Cfg     *config.Config
	Pool    *pgxpool.Pool
	Queries *sqlc.Queries
	Redis   *redis.Client
	Router  *storage.Router
	Auth    *middleware.Authenticator
	Purger  *cdn.Purger
	Worker  *worker.BackgroundWorker

	// lastStorageRefresh throttles RefreshStorage (UnixNano of last reload).
	lastStorageRefresh atomic.Int64

	// metricsOnce guards lazy construction of the Prometheus registry
	// (see metrics.go); metrics is nil until initMetrics runs.
	metricsOnce sync.Once
	metrics     *metricsState
}

func requireUploadScope(w http.ResponseWriter, r *http.Request) bool {
	if p := middleware.PrincipalFromCtx(r.Context()); p != nil && !p.HasScope("upload") {
		writeErr(w, http.StatusForbidden, "API Token 缺少 upload 权限作用域")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	const maxJSONBytes = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBytes+1))
	if err != nil {
		return err
	}
	if len(raw) > maxJSONBytes {
		return errors.New("JSON payload exceeds 2 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("request body must contain a single JSON value")
	}
	return nil
}

const shortAlphabet = "23456789abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ"

func randomCode(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(shortAlphabet)))
	for i := range b {
		v, _ := rand.Int(rand.Reader, max)
		b[i] = shortAlphabet[v.Int64()]
	}
	return string(b)
}

func (s *Server) getRolePolicy(ctx context.Context, role string) (*models.RolePolicy, error) {
	if s.Queries != nil {
		return s.Queries.GetRolePolicy(ctx, role)
	}
	var p models.RolePolicy
	err := s.Pool.QueryRow(ctx, `
		SELECT role, display_name, storage_quota_bytes, max_file_size_bytes, allowed_mimes,
		       rate_limit_per_min, monthly_upload_limit, allowed_engines, default_engine, require_moderation,
		       allow_api_token, allow_custom_watermark, updated_at
		FROM role_policies WHERE role = $1
	`, role).Scan(
		&p.Role, &p.DisplayName, &p.StorageQuotaBytes, &p.MaxFileSizeBytes, &p.AllowedMimes,
		&p.RateLimitPerMin, &p.MonthlyUploadLimit, &p.AllowedEngines, &p.DefaultEngine, &p.RequireModeration,
		&p.AllowAPIToken, &p.AllowCustomWatermark, &p.UpdatedAt,
	)
	return &p, err
}

func (s *Server) getSiteSetting(ctx context.Context, key string) map[string]any {
	res := map[string]any{}
	if s.Queries != nil {
		if raw, err := s.Queries.GetSiteSettingRaw(ctx, key); err == nil {
			_ = json.Unmarshal(raw, &res)
		}
	} else {
		var raw []byte
		if err := s.Pool.QueryRow(ctx, `SELECT value FROM site_settings WHERE key = $1`, key).Scan(&raw); err == nil {
			_ = json.Unmarshal(raw, &res)
		}
	}
	return res
}

// signRawURL creates an expiring HMAC-SHA256 signature for private/password-protected direct image URLs.
func (s *Server) signRawURL(shortCode string, expUnix int64) string {
	mac := hmac.New(sha256.New, []byte(s.Cfg.JWTSecret))
	mac.Write([]byte(fmt.Sprintf("raw:%s:%d", shortCode, expUnix)))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func (s *Server) verifyRawSignature(shortCode, expStr, sig string) bool {
	if expStr == "" || sig == "" {
		return false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	expected := s.signRawURL(shortCode, exp)
	return hmac.Equal([]byte(expected), []byte(sig))
}

// buildWatermarkOpt turns a user's watermark preset into an imgproxy wm: processing directive.
func buildWatermarkOpt(wp *models.WatermarkPreset) string {
	if wp == nil {
		return "wm:0.5:soea:20:20:0.25"
	}
	pos := wp.Position
	if wp.Tiled {
		pos = "re"
	} else if pos == "" {
		pos = "soea"
	}
	opacity := wp.Opacity
	if opacity <= 0 || opacity > 1 {
		opacity = 0.5
	}
	scale := wp.Scale
	if scale <= 0 || scale > 1 {
		scale = 0.25
	}
	return fmt.Sprintf("wm:%.2f:%s:%d:%d:%.2f", opacity, pos, wp.OffsetX, wp.OffsetY, scale)
}

func (s *Server) getUserDefaultWatermark(ctx context.Context, userID *int64) *models.WatermarkPreset {
	if userID == nil || *userID <= 0 {
		return nil
	}
	var wp models.WatermarkPreset
	err := s.Pool.QueryRow(ctx, `
		SELECT id, user_id, name, mode, text_content, image_url, font_size, text_color,
		       opacity, position, offset_x, offset_y, scale, angle, tiled, is_default, created_at
		FROM watermark_presets
		WHERE user_id = $1 AND is_default = TRUE
		ORDER BY created_at DESC LIMIT 1
	`, *userID).Scan(
		&wp.ID, &wp.UserID, &wp.Name, &wp.Mode, &wp.TextContent, &wp.ImageURL, &wp.FontSize, &wp.TextColor,
		&wp.Opacity, &wp.Position, &wp.OffsetX, &wp.OffsetY, &wp.Scale, &wp.Angle, &wp.Tiled, &wp.IsDefault, &wp.CreatedAt,
	)
	if err != nil {
		return nil
	}
	return &wp
}

func (s *Server) populateAssetURLs(a *models.AssetView) {
	s.populateAssetURLsWithWatermark(a, nil)
}

func (s *Server) populateAssetURLsWithWatermark(a *models.AssetView, wp *models.WatermarkPreset) {
	// Non-"passed" images (pending review, or unknown status) are treated
	// like restricted ones: never hand out the permanent R2 public URL or
	// unsigned imgproxy thumb/WebP/AVIF URLs, which imgproxy would serve
	// with no moderation check. Only signed /raw URLs are emitted; /raw
	// itself 451s pending images for non-owners, so even a leaked link
	// stays useless to anonymous users while owner/admin preview keeps
	// working.
	restricted := a.Visibility == "private" || a.Visibility == "password" || a.ExpiresAt != nil || a.ModerationStatus != "passed"
	if restricted {
		exp := time.Now().Add(2 * time.Hour).Unix()
		sig := s.signRawURL(a.ShortCode, exp)
		signedRaw := fmt.Sprintf("%s/raw/%s?exp=%d&sig=%s", s.Cfg.CDNPublicURL, a.ShortCode, exp, sig)
		a.DirectURL = signedRaw
		// Never expose permanent unauthenticated imgproxy URLs for private, password-protected, or expiring assets
		a.ThumbURL = signedRaw
		a.WebPURL = signedRaw
		a.AVIFURL = signedRaw
		if wp != nil {
			a.WatermarkURL = fmt.Sprintf("%s/raw/%s/watermark?preset_id=%d&exp=%d&sig=%s", s.Cfg.CDNPublicURL, a.ShortCode, wp.ID, exp, sig)
		} else {
			a.WatermarkURL = fmt.Sprintf("%s/raw/%s/watermark?exp=%d&sig=%s", s.Cfg.CDNPublicURL, a.ShortCode, exp, sig)
		}
	} else {
		if drv, err := s.Router.GetDriver(a.StorageEngine); err == nil {
			if pub := drv.PublicURL(a.ObjectKey); pub != "" {
				a.DirectURL = pub
			}
		}
		if a.DirectURL == "" {
			if a.StorageEngine == "r2" && s.Cfg.R2PublicURL != "" {
				a.DirectURL = fmt.Sprintf("%s/%s", s.Cfg.R2PublicURL, a.ObjectKey)
			} else {
				a.DirectURL = fmt.Sprintf("%s/raw/%s", s.Cfg.CDNPublicURL, a.ShortCode)
			}
		}
		// Unsigned thumbnail URLs are never emitted: if signing fails the
		// thumbnail fields stay empty instead of falling back to an
		// "insecure" signature anyone could forge.
		if u, err := imaging.BuildImgproxyURL(s.Cfg, a.StorageEngine, a.ObjectKey, "rs:fit:720:0/q:82", "webp"); err == nil {
			a.ThumbURL = u
		}
		if u, err := imaging.BuildImgproxyURL(s.Cfg, a.StorageEngine, a.ObjectKey, "q:85", "webp"); err == nil {
			a.WebPURL = u
		}
		if u, err := imaging.BuildImgproxyURL(s.Cfg, a.StorageEngine, a.ObjectKey, "q:75", "avif"); err == nil {
			a.AVIFURL = u
		}
		// A separate imgproxy process has no credentials for database-managed
		// buckets. Serve their originals through the API instead of local:///.
		if a.StorageEngine != "local" && (a.StorageEngine != "r2" || s.Cfg.R2Bucket == "") {
			a.ThumbURL = a.DirectURL
			a.WebPURL = a.DirectURL
			a.AVIFURL = a.DirectURL
		}
		if wp != nil {
			a.WatermarkURL = fmt.Sprintf("%s/raw/%s/watermark?preset_id=%d", s.Cfg.CDNPublicURL, a.ShortCode, wp.ID)
		} else {
			a.WatermarkURL = fmt.Sprintf("%s/raw/%s/watermark", s.Cfg.CDNPublicURL, a.ShortCode)
		}
	}
	a.ShareURL = fmt.Sprintf("%s/i/%s", s.Cfg.AppPublicURL, a.ShortCode)
}

func (s *Server) verifyAlbumOwnership(ctx context.Context, albumID *int64, p *middleware.AuthPrincipal) error {
	if albumID == nil || *albumID <= 0 {
		return nil
	}
	if p == nil {
		return errors.New("游客上传不支持指定相册")
	}
	var ownerID int64
	if err := s.Pool.QueryRow(ctx, `SELECT user_id FROM albums WHERE id = $1`, *albumID).Scan(&ownerID); err != nil {
		return errors.New("目标相册不存在")
	}
	if ownerID != p.UserID && p.Role != "admin" {
		return errors.New("无权将图片归属至他人相册")
	}
	return nil
}

// SafeHTTPClient returns an http.Client hardened against SSRF via both DNS rebinding and HTTP redirects.
func SafeHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, errors.New("failed to resolve remote host")
			}
			for _, ipAddr := range ips {
				if isBlockedIP(ipAddr.IP) {
					return nil, errors.New("blocked private or internal ip address")
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("invalid redirect scheme")
			}
			if isPrivateHost(req.URL.Hostname()) {
				return errors.New("redirect to private host blocked")
			}
			return nil
		},
	}
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast()
}

// validSHA256Hex reports whether v is a 64-character lowercase hex digest.
// Client-declared hashes flow into storage keys, so arbitrary characters
// (for example "../") must never be accepted.
func validSHA256Hex(v string) bool {
	if len(v) != 64 {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil && strings.ToLower(v) == v
}

func containsStr(list []string, target string) bool {
	t := strings.ToLower(target)
	for _, s := range list {
		if strings.ToLower(s) == t {
			return true
		}
	}
	return false
}

// validVisibility reports whether a client-supplied visibility is one of
// the four values the serving code understands. Serving code treats any
// unknown value as public, so nothing else may ever be stored.
func validVisibility(v string) bool {
	switch v {
	case "public", "unlisted", "private", "password":
		return true
	default:
		return false
	}
}

// cacheControlForVisibility returns the Cache-Control stored with an R2
// object. Public and unlisted images are link-shareable immutable
// content-addressed blobs, safe for long CDN caching; anything else must
// never sit in a shared cache after it is revoked, blocked or made private.
func cacheControlForVisibility(visibility string) string {
	if visibility == "public" || visibility == "unlisted" {
		return "public, max-age=31536000, immutable"
	}
	return "private, max-age=0, no-store"
}

func detectImageMime(data []byte, filename string) string {
	lower := strings.ToLower(strings.TrimSpace(filename))
	if strings.HasSuffix(lower, ".svg") {
		trimmed := bytes.TrimSpace(data)
		if bytes.Contains(bytes.ToLower(trimmed[:minInt(len(trimmed), 512)]), []byte("<svg")) {
			return "image/svg+xml"
		}
	}
	if len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")) {
		brand := string(data[8:12])
		if brand == "avif" || brand == "avis" {
			return "image/avif"
		}
	}
	mt := http.DetectContentType(data)
	if mt == "application/octet-stream" && strings.HasSuffix(lower, ".webp") && len(data) >= 12 && bytes.Equal(data[0:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	return mt
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
