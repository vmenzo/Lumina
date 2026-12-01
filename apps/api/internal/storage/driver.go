package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/secretbox"
)

type PresignedUpload struct {
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Engine  string            `json:"engine"`
}

// PutOption customizes a Put. Only R2 uses CacheControl today (local files
// are served by the API, which sets its own headers); the default preserves
// the previous behavior for callers that don't know the visibility.
type PutOption func(*putOptions)

type putOptions struct {
	cacheControl string
}

// WithCacheControl overrides the Cache-Control stored with the object.
func WithCacheControl(value string) PutOption {
	return func(o *putOptions) { o.cacheControl = value }
}

type Driver interface {
	Name() string
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string, opts ...PutOption) error
	Get(ctx context.Context, key string) (io.ReadCloser, int64, string, error)
	Delete(ctx context.Context, key string) error
	Exists(ctx context.Context, key string) (bool, int64, error)
	PresignPut(ctx context.Context, key string, contentType string, size int64, ttl time.Duration) (*PresignedUpload, error)
	PublicURL(key string) string
	HealthCheck(ctx context.Context) error
}

type Router struct {
	mu             sync.RWMutex
	cfg            *config.Config
	localDriver    *LocalDriver
	r2Driver       *R2Driver
	profiles       map[string]*R2Driver
	activeProfiles map[string]bool
	defaultProfile string
	thresholdMB    int64
}

func NewRouter(ctx context.Context, cfg *config.Config) (*Router, error) {
	r := &Router{
		cfg:            cfg,
		profiles:       map[string]*R2Driver{},
		activeProfiles: map[string]bool{},
		thresholdMB:    cfg.SmartRouteThresholdMB,
	}
	if cfg.LocalEnabled {
		ld, err := NewLocalDriver(cfg)
		if err != nil {
			return nil, fmt.Errorf("init local driver: %w", err)
		}
		r.localDriver = ld
	}
	if cfg.R2Enabled && cfg.R2Endpoint != "" && cfg.R2Bucket != "" && cfg.R2AccessKeyID != "" {
		r2d, err := NewR2Driver(ctx, cfg)
		if err != nil {
			return nil, fmt.Errorf("init r2 driver: %w", err)
		}
		r.r2Driver = r2d
	}
	if r.localDriver == nil && r.r2Driver == nil {
		return nil, errors.New("at least one storage driver (local or r2) must be enabled")
	}
	return r, nil
}

// ReloadProfiles keeps disabled profiles readable while excluding them from new uploads.
func (r *Router) ReloadProfiles(ctx context.Context, pool *pgxpool.Pool) {
	if pool == nil {
		return
	}
	r.reloadProfiles(ctx, pool)
}

func (r *Router) reloadProfiles(ctx context.Context, source interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) {
	rows, err := source.Query(ctx, `
		SELECT name, endpoint, region, bucket, access_key_id, secret_access_key, public_url, is_default, is_active
		FROM storage_profiles
		WHERE bucket <> '' AND access_key_id <> ''
		ORDER BY name
	`)
	if err != nil {
		return
	}
	defer rows.Close()

	loaded := map[string]*R2Driver{}
	active := map[string]bool{}
	var defName string
	var keyring *secretbox.Keyring
	if r.cfg != nil {
		keyring = r.cfg.Secrets
	}
	for rows.Next() {
		var name, endpoint, region, bucket, ak, sk, pub string
		var isDef, isActive bool
		if rows.Scan(&name, &endpoint, &region, &bucket, &ak, &sk, &pub, &isDef, &isActive) != nil {
			continue
		}
		// secret_access_key is encrypted at rest. A profile whose key cannot
		// be decrypted is treated as misconfigured and left unloaded.
		secret, err := keyring.Decrypt(sk)
		if err != nil {
			log.Printf("[warn] storage profile %s: cannot decrypt secret_access_key (check DATA_ENCRYPTION_KEY / DATA_ENCRYPTION_KEYS_OLD): %v", name, err)
			continue
		}
		drv, err := NewS3DriverFromProfile(ctx, name, endpoint, region, bucket, ak, secret, pub)
		if err != nil {
			log.Printf("[warn] failed initializing storage profile %s: %v", name, err)
			continue
		}
		loaded[name] = drv
		active[name] = isActive
		if isDef && isActive {
			defName = name
		}
	}
	if rows.Err() != nil {
		return
	}

	r.mu.Lock()
	r.profiles = loaded
	r.defaultProfile = defName
	r.activeProfiles = active
	r.mu.Unlock()
}

// ApplySettings dynamically updates runtime routing settings from site_settings['storage'].
func (r *Router) ApplySettings(settings map[string]any) {
	if settings == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if v, ok := settings["smart_route_threshold_mb"]; ok {
		switch n := v.(type) {
		case float64:
			if n > 0 {
				r.thresholdMB = int64(n)
			}
		case int64:
			if n > 0 {
				r.thresholdMB = n
			}
		case int:
			if n > 0 {
				r.thresholdMB = int64(n)
			}
		}
	}
}

func (r *Router) LocalDriver() *LocalDriver {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.localDriver
}

func (r *Router) GetDriver(engine string) (Driver, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	switch engine {
	case "local":
		if r.localDriver == nil {
			return nil, errors.New("local storage engine is disabled")
		}
		return r.localDriver, nil
	case "r2":
		if r.r2Driver != nil {
			return r.r2Driver, nil
		}
		return nil, errors.New("cloudflare r2 storage engine is not configured or disabled")
	default:
		if drv, ok := r.profiles[engine]; ok {
			return drv, nil
		}
		return nil, fmt.Errorf("unknown storage engine: %s", engine)
	}
}

// EngineOption contains no storage credentials or infrastructure details.
type EngineOption struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

func allowedEngine(name string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, entry := range allowed {
		// "r2" in a role policy means the remote-storage class, not only
		// the built-in R2 driver: custom S3 profiles are all remote
		// engines, and the policy model has no per-profile granularity.
		// (Verified against TestStorageRoutingAndDisabledReads, which
		// requires ResolveEngine("second", ["r2"]) to succeed.)
		if entry == name || (entry == "r2" && name != "local") {
			return true
		}
	}
	return false
}

// Options excludes disabled profiles, which remain readable for existing assets.
func (r *Router) Options(allowed []string) []EngineOption {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := []EngineOption{}
	if r.localDriver != nil && allowedEngine("local", allowed) {
		result = append(result, EngineOption{"local", "本地存储"})
	}
	if r.r2Driver != nil && allowedEngine("r2", allowed) {
		result = append(result, EngineOption{"r2", "Cloudflare R2"})
	}
	names := []string{}
	for name := range r.profiles {
		if r.activeProfiles[name] && allowedEngine(name, allowed) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		result = append(result, EngineOption{name, name})
	}
	return result
}

func (r *Router) ResolveEngine(requested string, allowed []string, sizeBytes int64) (Driver, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var remote Driver
	if r.defaultProfile != "" && r.activeProfiles[r.defaultProfile] && allowedEngine(r.defaultProfile, allowed) {
		remote = r.profiles[r.defaultProfile]
	} else if r.r2Driver != nil && allowedEngine("r2", allowed) {
		remote = r.r2Driver
	}
	if requested == "" || requested == "auto" || requested == "smart" {
		if remote != nil && sizeBytes >= r.thresholdMB*1024*1024 {
			return remote, nil
		}
		if r.localDriver != nil && allowedEngine("local", allowed) {
			return r.localDriver, nil
		}
		if remote != nil {
			return remote, nil
		}
		return nil, errors.New("没有可用且已授权的存储引擎，请设置默认外部策略或启用本地存储")
	}
	if !allowedEngine(requested, allowed) {
		return nil, errors.New("当前角色组未开放该存储策略权限")
	}
	switch requested {
	case "local":
		if r.localDriver != nil {
			return r.localDriver, nil
		}
	case "r2":
		if r.r2Driver != nil {
			return r.r2Driver, nil
		}
	default:
		if drv, ok := r.profiles[requested]; ok && r.activeProfiles[requested] {
			return drv, nil
		}
	}
	return nil, errors.New("存储策略不存在、已停用或未配置")
}

// Migrate copies and verifies the object. Callers update the database before deleting the source.
func (r *Router) Migrate(ctx context.Context, key, fromEngine, toEngine, contentType string) error {
	if fromEngine == toEngine {
		return nil
	}
	src, err := r.GetDriver(fromEngine)
	if err != nil {
		return err
	}
	dst, err := r.GetDriver(toEngine)
	if err != nil {
		return err
	}
	rc, size, ct, err := src.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("read source (%s): %w", fromEngine, err)
	}
	defer rc.Close()
	if contentType == "" {
		contentType = ct
	}
	if err := dst.Put(ctx, key, rc, size, contentType); err != nil {
		return fmt.Errorf("write target (%s): %w", toEngine, err)
	}
	exists, targetSize, err := dst.Exists(ctx, key)
	if err != nil || !exists || targetSize != size {
		return errors.New("target verification failed after migration")
	}
	return nil
}

func (r *Router) Status(ctx context.Context) map[string]any {
	r.mu.RLock()
	thresholdMB := r.thresholdMB
	defaultProfile := r.defaultProfile
	active := make(map[string]bool, len(r.activeProfiles))
	for name, enabled := range r.activeProfiles {
		active[name] = enabled
	}
	localDrv := r.localDriver
	r2Drv := r.r2Driver
	profs := make(map[string]*R2Driver, len(r.profiles))
	for k, v := range r.profiles {
		profs[k] = v
	}
	r.mu.RUnlock()

	res := map[string]any{
		"smart_route_threshold_mb": thresholdMB,
		"default_profile":          defaultProfile,
		"local":                    map[string]any{"enabled": false, "healthy": false},
		"r2":                       map[string]any{"enabled": false, "healthy": false},
		"profiles":                 map[string]any{},
	}
	if localDrv != nil {
		err := localDrv.HealthCheck(ctx)
		msg := "ok"
		if err != nil {
			msg = err.Error()
		}
		res["local"] = map[string]any{
			"enabled": true,
			"healthy": err == nil,
			"path":    r.cfg.LocalStoragePath,
			"message": msg,
		}
	}
	if r2Drv != nil {
		err := r2Drv.HealthCheck(ctx)
		msg := "ok"
		if err != nil {
			msg = err.Error()
		}
		res["r2"] = map[string]any{
			"enabled":    true,
			"healthy":    err == nil,
			"bucket":     r2Drv.Bucket(),
			"endpoint":   r2Drv.Endpoint(),
			"public_url": r2Drv.PublicURL(""),
			"message":    msg,
		}
	}
	if len(profs) > 0 {
		pm := map[string]any{}
		for name, drv := range profs {
			err := drv.HealthCheck(ctx)
			msg := "ok"
			if err != nil {
				msg = err.Error()
			}
			pm[name] = map[string]any{
				"enabled":  active[name],
				"healthy":  err == nil,
				"bucket":   drv.Bucket(),
				"endpoint": drv.Endpoint(),
				"message":  msg,
			}
		}
		res["profiles"] = pm
	}
	return res
}

func sanitizePathSegment(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "guest"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		return "user"
	}
	if len(out) > 32 {
		out = out[:32]
	}
	return out
}

// BuildObjectKey organizes objects cleanly by Date (YYYY/MM/DD) and User: YYYY/MM/DD/<username>/<sha16><ext>.
func BuildObjectKey(sha256Hex, filename, mimeType string) string {
	return BuildObjectKeyForUser("guest", sha256Hex, filename, mimeType)
}

func BuildObjectKeyForUser(username, sha256Hex, filename, mimeType string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" || len(ext) > 8 {
		switch mimeType {
		case "image/jpeg":
			ext = ".jpg"
		case "image/png":
			ext = ".png"
		case "image/webp":
			ext = ".webp"
		case "image/gif":
			ext = ".gif"
		case "image/avif":
			ext = ".avif"
		case "image/svg+xml":
			ext = ".svg"
		default:
			ext = ".bin"
		}
	}
	userDir := sanitizePathSegment(username)
	datePath := time.Now().Format("2006/01/02")
	shortHash := sha256Hex
	if len(shortHash) > 16 {
		shortHash = shortHash[:16]
	}
	// A random suffix makes the key unguessable: the previous format
	// (date/username/sha-first-16.ext) could be reconstructed by anyone
	// from the asset's public created_at, username and SHA-256, letting
	// them fetch private/password images straight from the public R2
	// bucket. Content is still deduplicated by SHA-256 in the database.
	var randBytes [4]byte
	if _, err := rand.Read(randBytes[:]); err == nil {
		return fmt.Sprintf("%s/%s/%s-%x%s", datePath, userDir, shortHash, randBytes, ext)
	}
	return fmt.Sprintf("%s/%s/%s%s", datePath, userDir, shortHash, ext)
}

// BuildTempObjectKey returns the staging key a presigned direct upload
// writes to. It is never referenced by any asset: UploadComplete verifies
// the bytes and moves them to the content-addressed final key, so replaying
// the presigned PUT within its 15-minute window can only recreate an
// unreferenced orphan, never overwrite a moderated image's content.
func BuildTempObjectKey(intentID, sha256Hex, filename, mimeType string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	if ext == "" || len(ext) > 8 {
		switch mimeType {
		case "image/jpeg":
			ext = ".jpg"
		case "image/png":
			ext = ".png"
		case "image/webp":
			ext = ".webp"
		case "image/gif":
			ext = ".gif"
		case "image/avif":
			ext = ".avif"
		case "image/svg+xml":
			ext = ".svg"
		default:
			ext = ".bin"
		}
	}
	shortHash := sanitizePathSegment(sha256Hex)
	if len(shortHash) > 16 {
		shortHash = shortHash[:16]
	}
	return fmt.Sprintf("tmp/%s/%s%s", sanitizePathSegment(intentID), shortHash, ext)
}
