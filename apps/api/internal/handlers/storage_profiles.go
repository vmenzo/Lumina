package handlers

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/storage"
)

type StorageProfile struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	Provider        string    `json:"provider"`
	Endpoint        string    `json:"endpoint"`
	Region          string    `json:"region"`
	Bucket          string    `json:"bucket"`
	AccessKeyID     string    `json:"access_key_id"`
	SecretAccessKey string    `json:"secret_access_key,omitempty"`
	SecretKeySet    bool      `json:"secret_key_set"`
	PublicURL       string    `json:"public_url"`
	IsActive        bool      `json:"is_active"`
	IsDefault       bool      `json:"is_default"`
	CreatedAt       time.Time `json:"created_at"`
}

const profileColumns = `id, name, provider, endpoint, region, bucket, access_key_id, secret_access_key, public_url, is_active, is_default, created_at`

// scanStorageProfile leaves SecretAccessKey as stored, i.e. encrypted
// (secretbox); use openSecret before handing it to a driver.
func scanStorageProfile(row interface{ Scan(...any) error }) (StorageProfile, error) {
	var sp StorageProfile
	err := row.Scan(&sp.ID, &sp.Name, &sp.Provider, &sp.Endpoint, &sp.Region, &sp.Bucket, &sp.AccessKeyID, &sp.SecretAccessKey, &sp.PublicURL, &sp.IsActive, &sp.IsDefault, &sp.CreatedAt)
	return sp, err
}
func (sp StorageProfile) public() StorageProfile {
	sp.SecretKeySet = sp.SecretAccessKey != ""
	sp.SecretAccessKey = ""
	return sp
}

func (s *Server) AdminListStorageProfiles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	rows, err := s.Pool.Query(r.Context(), `SELECT `+profileColumns+` FROM storage_profiles ORDER BY is_default DESC, name`)
	if err != nil {
		writeErr(w, 500, "查询存储策略失败")
		return
	}
	defer rows.Close()
	list := []StorageProfile{}
	for rows.Next() {
		sp, err := scanStorageProfile(rows)
		if err != nil {
			writeErr(w, 500, "读取存储策略失败")
			return
		}
		list = append(list, sp.public())
	}
	if rows.Err() != nil {
		writeErr(w, 500, "读取存储策略失败")
		return
	}
	writeJSON(w, 200, map[string]any{"profiles": list})
}

var storageNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,15}$`)

func validateStorageProfile(sp *StorageProfile) error {
	sp.Name = strings.TrimSpace(sp.Name)
	sp.Endpoint = strings.TrimRight(strings.TrimSpace(sp.Endpoint), "/")
	sp.PublicURL = strings.TrimRight(strings.TrimSpace(sp.PublicURL), "/")
	sp.Bucket = strings.TrimSpace(sp.Bucket)
	sp.Region = strings.TrimSpace(sp.Region)
	sp.AccessKeyID = strings.TrimSpace(sp.AccessKeyID)
	if sp.Provider == "" {
		sp.Provider = "s3"
	}
	if sp.Region == "" {
		sp.Region = "auto"
	}
	if !storageNamePattern.MatchString(sp.Name) || sp.Name == "local" || sp.Name == "r2" || sp.Name == "smart" || sp.Name == "auto" {
		return errors.New("策略标识需为 1–16 位小写字母、数字、下划线或短横线，以字母开头；不能使用 local/r2/smart/auto")
	}
	switch sp.Provider {
	case "s3", "r2", "oss", "cos", "minio", "b2":
	default:
		return errors.New("不支持的存储类型")
	}
	if sp.Bucket == "" || len(sp.Bucket) > 128 || strings.ContainsAny(sp.Bucket, "/\\\r\n\t ") {
		return errors.New("请填写有效的 Bucket 名称")
	}
	if len(sp.Region) > 64 || strings.ContainsAny(sp.Region, "\r\n ") {
		return errors.New("Region 格式不正确")
	}
	if sp.AccessKeyID == "" || sp.SecretAccessKey == "" || len(sp.AccessKeyID) > 4096 || len(sp.SecretAccessKey) > 4096 || strings.ContainsAny(sp.AccessKeyID+sp.SecretAccessKey, "\r\n") {
		return errors.New("请填写 Access Key ID 和 Secret Access Key")
	}
	for _, addr := range []string{sp.Endpoint, sp.PublicURL} {
		if addr == "" {
			continue
		}
		u, err := url.Parse(addr)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(addr) > 2048 {
			return errors.New("Endpoint 和公开地址必须是有效 HTTP/HTTPS 地址，不能包含账号、查询参数或片段")
		}
	}
	if sp.IsDefault && !sp.IsActive {
		return errors.New("默认策略必须保持启用，请先切换默认策略")
	}
	return nil
}

// Includes pending uploads and tombstones, not only current user assets.
func storageProfileInUse(ctx context.Context, tx pgx.Tx, name string) (bool, error) {
	var used bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM storage_objects WHERE storage_engine=$1)
 OR EXISTS(SELECT 1 FROM upload_intents WHERE storage_engine=$1 AND completed=FALSE AND intent_expires_at>NOW())
 OR EXISTS(SELECT 1 FROM multipart_uploads WHERE storage_engine=$1 AND expires_at>NOW())
 OR EXISTS(SELECT 1 FROM role_policies WHERE default_engine=$1)`, name).Scan(&used)
	return used, err
}

func (s *Server) AdminSaveStorageProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var req StorageProfile
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "无效的存储配置")
		return
	}
	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeErr(w, 500, "保存存储策略失败")
		return
	}
	defer tx.Rollback(r.Context())
	// Serialize administration changes, including selection of a single default.
	if _, err = tx.Exec(r.Context(), `LOCK TABLE storage_profiles IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		writeErr(w, 500, "保存存储策略失败")
		return
	}
	var existing StorageProfile
	if req.ID > 0 {
		existing, err = scanStorageProfile(tx.QueryRow(r.Context(), `SELECT `+profileColumns+` FROM storage_profiles WHERE id=$1`, req.ID))
	} else {
		existing, err = scanStorageProfile(tx.QueryRow(r.Context(), `SELECT `+profileColumns+` FROM storage_profiles WHERE name=$1`, strings.TrimSpace(req.Name)))
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, 500, "读取存储策略失败")
		return
	}
	if req.ID > 0 && errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, 404, "存储策略不存在")
		return
	}
	if existing.ID > 0 {
		req.ID = existing.ID
		if strings.TrimSpace(req.Name) != existing.Name {
			writeErr(w, 400, "策略标识不可修改，请新建策略并迁移文件")
			return
		}
		if req.SecretAccessKey == "" {
			// Keep the stored key; it is encrypted at rest.
			if req.SecretAccessKey, err = s.openSecret("storage_profiles.secret_access_key", existing.SecretAccessKey); err != nil {
				writeErr(w, 500, storedSecretMessage)
				return
			}
		}
	}
	if err := validateStorageProfile(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	sealedSecret, err := s.sealSecret("storage_profiles.secret_access_key", req.SecretAccessKey)
	if err != nil {
		writeErr(w, 500, "保存存储策略失败：无法加密密钥")
		return
	}
	if existing.ID > 0 && (req.Bucket != existing.Bucket || req.Endpoint != existing.Endpoint || req.Region != existing.Region) {
		used, err := storageProfileInUse(r.Context(), tx, existing.Name)
		if err != nil {
			writeErr(w, 500, "检查存储引用失败")
			return
		}
		if used {
			writeErr(w, 409, "策略仍有图片、上传会话或角色默认配置引用，不能修改 Endpoint、Bucket 或 Region；请新建策略并迁移文件")
			return
		}
	}
	if req.IsDefault {
		if _, err = tx.Exec(r.Context(), `UPDATE storage_profiles SET is_default=FALSE`); err != nil {
			writeErr(w, 500, "更新默认策略失败")
			return
		}
	}
	if existing.ID > 0 {
		err = tx.QueryRow(r.Context(), `UPDATE storage_profiles SET provider=$1,endpoint=$2,region=$3,bucket=$4,access_key_id=$5,secret_access_key=$6,public_url=$7,is_active=$8,is_default=$9,updated_at=NOW() WHERE id=$10 RETURNING created_at`, req.Provider, req.Endpoint, req.Region, req.Bucket, req.AccessKeyID, sealedSecret, req.PublicURL, req.IsActive, req.IsDefault, req.ID).Scan(&req.CreatedAt)
	} else {
		err = tx.QueryRow(r.Context(), `INSERT INTO storage_profiles(name,provider,endpoint,region,bucket,access_key_id,secret_access_key,public_url,is_active,is_default) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id,created_at`, req.Name, req.Provider, req.Endpoint, req.Region, req.Bucket, req.AccessKeyID, sealedSecret, req.PublicURL, req.IsActive, req.IsDefault).Scan(&req.ID, &req.CreatedAt)
	}
	if err != nil {
		writeErr(w, 500, "保存存储策略失败")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeErr(w, 500, "保存存储策略失败")
		return
	}
	s.Router.ReloadProfiles(r.Context(), s.Pool)
	p := middleware.PrincipalFromCtx(r.Context())
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.storage_profile.save", "storage_profile", req.Name, req.public(), middleware.ClientIP(r))
	writeJSON(w, 201, map[string]any{"profile": req.public()})
}

func (s *Server) AdminDeleteStorageProfile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, 400, "无效的存储策略 ID")
		return
	}
	tx, err := s.Pool.Begin(r.Context())
	if err != nil {
		writeErr(w, 500, "删除存储策略失败")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `LOCK TABLE storage_profiles IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		writeErr(w, 500, "删除存储策略失败")
		return
	}
	sp, err := scanStorageProfile(tx.QueryRow(r.Context(), `SELECT `+profileColumns+` FROM storage_profiles WHERE id=$1`, id))
	if err != nil {
		writeErr(w, 404, "存储策略不存在")
		return
	}
	if sp.IsActive || sp.IsDefault {
		writeErr(w, 409, "请先移除默认状态并停用策略，再删除")
		return
	}
	used, err := storageProfileInUse(r.Context(), tx, sp.Name)
	if err != nil {
		writeErr(w, 500, "检查存储引用失败")
		return
	}
	if used {
		writeErr(w, 409, "策略仍被图片、上传会话或角色默认配置引用，无法删除")
		return
	}
	if _, err = tx.Exec(r.Context(), `DELETE FROM storage_profiles WHERE id=$1`, id); err != nil {
		writeErr(w, 500, "删除存储策略失败")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeErr(w, 500, "删除存储策略失败")
		return
	}
	s.Router.ReloadProfiles(r.Context(), s.Pool)
	p := middleware.PrincipalFromCtx(r.Context())
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.storage_profile.delete", "storage_profile", sp.Name, map[string]any{}, middleware.ClientIP(r))
	writeJSON(w, 200, map[string]any{"ok": true})
}

// Probe the current draft without saving it. Never touch existing object keys.
func (s *Server) AdminTestStorageProfile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	var req StorageProfile
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, 400, "无效的存储配置")
		return
	}
	if req.SecretAccessKey == "" {
		var existing StorageProfile
		var err error
		if req.ID > 0 {
			existing, err = scanStorageProfile(s.Pool.QueryRow(r.Context(), `SELECT `+profileColumns+` FROM storage_profiles WHERE id=$1`, req.ID))
		} else {
			existing, err = scanStorageProfile(s.Pool.QueryRow(r.Context(), `SELECT `+profileColumns+` FROM storage_profiles WHERE name=$1`, req.Name))
		}
		if err == nil {
			// The stored key is encrypted at rest.
			if req.SecretAccessKey, err = s.openSecret("storage_profiles.secret_access_key", existing.SecretAccessKey); err != nil {
				writeErr(w, 500, storedSecretMessage)
				return
			}
		}
	}
	if err := validateStorageProfile(&req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	drv, err := storage.NewS3DriverFromProfile(ctx, req.Name, req.Endpoint, req.Region, req.Bucket, req.AccessKeyID, req.SecretAccessKey, req.PublicURL)
	if err != nil {
		writeErr(w, 400, "无法初始化存储配置")
		return
	}
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		writeErr(w, 500, "创建测试对象失败")
		return
	}
	key := ".lumina-probe/" + hex.EncodeToString(keyBytes) + ".txt"
	data := []byte("Lumina storage connection test\n")
	start := time.Now()
	results := map[string]bool{"upload": false, "read": false, "delete": false}
	defer func() {
		if !results["delete"] {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = drv.Delete(cleanup, key)
		}
	}()
	failure := func(stage string) {
		writeJSON(w, 502, map[string]any{"error": "存储" + stage + "测试失败，请检查 Endpoint、Region、Bucket、密钥及对象读写删除权限", "checks": results})
	}
	if err := drv.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "text/plain"); err != nil {
		failure("上传")
		return
	}
	results["upload"] = true
	rc, _, _, err := drv.Get(ctx, key)
	if err != nil {
		failure("读取")
		return
	}
	got, readErr := io.ReadAll(io.LimitReader(rc, int64(len(data))+1))
	rc.Close()
	if readErr != nil || !bytes.Equal(got, data) {
		failure("读取校验")
		return
	}
	results["read"] = true
	if err := drv.Delete(ctx, key); err != nil {
		failure("删除")
		return
	}
	exists, _, err := drv.Exists(ctx, key)
	if err != nil || exists {
		failure("删除确认")
		return
	}
	results["delete"] = true
	writeJSON(w, 200, map[string]any{"ok": true, "checks": results, "elapsed_ms": time.Since(start).Milliseconds()})
}

func (s *Server) StorageOptions(w http.ResponseWriter, r *http.Request) {
	role := "guest"
	if p := middleware.PrincipalFromCtx(r.Context()); p != nil {
		role = p.Role
	}
	policy, err := s.getRolePolicy(r.Context(), role)
	if err != nil {
		writeErr(w, 500, "读取存储权限失败")
		return
	}
	writeJSON(w, 200, map[string]any{"engines": s.Router.Options(policy.AllowedEngines)})
}

// storageRefreshInterval bounds how often each instance reloads storage
// profiles. Reloading rebuilds an AWS SDK client per profile (re-reading
// the default config chain and discarding pooled S3 connections), so doing
// it on every request, including /raw and health checks, is expensive.
// Admin saves still reload the local router immediately.
const storageRefreshInterval = 5 * time.Second

// All API and worker instances refresh their own router before using it.
func (s *Server) RefreshStorage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UnixNano()
		last := s.lastStorageRefresh.Load()
		if now-last >= int64(storageRefreshInterval) && s.lastStorageRefresh.CompareAndSwap(last, now) {
			s.Router.ReloadProfiles(r.Context(), s.Pool)
			s.Router.ApplySettings(s.getSiteSetting(r.Context(), "storage"))
		}
		next.ServeHTTP(w, r)
	})
}
