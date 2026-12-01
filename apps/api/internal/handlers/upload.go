package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/worker"
)

// A file hash is not proof of possession. Only reuse the caller's own live
// asset before receiving and verifying bytes; physical CAS remains global.
func (s *Server) lookupInstantObject(ctx context.Context, p *middleware.AuthPrincipal, sha string) (int64, string, error) {
	if p == nil {
		return 0, "", pgx.ErrNoRows
	}
	var id int64
	var moderation string
	err := s.Pool.QueryRow(ctx, `
		SELECT so.id,so.moderation_status FROM storage_objects so
		WHERE so.sha256=$1 AND so.blob_deleted=FALSE
		AND EXISTS(SELECT 1 FROM user_assets ua WHERE ua.object_id=so.id AND ua.user_id=$2
		  AND ua.deleted_at IS NULL AND (ua.expires_at IS NULL OR ua.expires_at>NOW()))
	`, sha, p.UserID).Scan(&id, &moderation)
	return id, moderation, err
}

func (s *Server) resolveUploadRoleAndQuota(ctx context.Context, p *middleware.AuthPrincipal) (role string, policy *models.RolePolicy, quota int64, used int64, err error) {
	if p == nil {
		general := s.getSiteSetting(ctx, "general")
		allowGuest, _ := general["allow_guest_upload"].(bool)
		if !allowGuest {
			return "", nil, 0, 0, errors.New("未登录用户不允许上传，请先登录或联系管理员开启游客上传")
		}
		pol, err := s.getRolePolicy(ctx, "guest")
		if err != nil {
			return "", nil, 0, 0, err
		}
		return "guest", pol, pol.StorageQuotaBytes, 0, nil
	}
	if !p.HasScope("upload") {
		return "", nil, 0, 0, errors.New("API Token 缺少 upload 权限作用域")
	}
	pol, err := s.getRolePolicy(ctx, p.Role)
	if err != nil {
		return "", nil, 0, 0, err
	}
	var override *int64
	err = s.Pool.QueryRow(ctx, `SELECT storage_quota_override, storage_used_bytes FROM users WHERE id = $1`, p.UserID).Scan(&override, &used)
	if err != nil {
		return "", nil, 0, 0, err
	}
	quota = pol.StorageQuotaBytes
	if override != nil {
		quota = *override
	}
	var monthlyLimit int
	_ = s.Pool.QueryRow(ctx, `SELECT monthly_upload_limit FROM role_policies WHERE role = $1`, p.Role).Scan(&monthlyLimit)
	if monthlyLimit > 0 {
		var monthlyCount int
		_ = s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM user_assets WHERE user_id = $1 AND created_at >= date_trunc('month', NOW())`, p.UserID).Scan(&monthlyCount)
		if monthlyCount >= monthlyLimit {
			return "", nil, 0, 0, fmt.Errorf("已达到当前角色本月上传次数上限 (%d 次)", monthlyLimit)
		}
	}
	return p.Role, pol, quota, used, nil
}

// UploadPrecheck handles SHA-256 instant dedup ("秒传") OR issues a Presigned Direct Upload URL (R2 or Local NVMe).
func (s *Server) UploadPrecheck(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	_, policy, quota, used, err := s.resolveUploadRoleAndQuota(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}

	var req struct {
		SHA256      string `json:"sha256"`
		Filename    string `json:"filename"`
		MimeType    string `json:"mime_type"`
		SizeBytes   int64  `json:"size_bytes"`
		Engine      string `json:"engine"` // smart, local, r2, or custom profile name
		AlbumID     *int64 `json:"album_id"`
		Visibility  string `json:"visibility"`
		Password    string `json:"password"`
		ExpireHours int    `json:"expire_hours"`
		StripGPS    bool   `json:"strip_gps"`
		CustomAlias string `json:"custom_alias"`
		SkipIntent  bool   `json:"skip_intent"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json payload")
		return
	}
	req.SHA256 = strings.ToLower(strings.TrimSpace(req.SHA256))
	if !validSHA256Hex(req.SHA256) || req.SizeBytes <= 0 {
		writeErr(w, http.StatusBadRequest, "无效的 SHA-256 哈希或文件体积")
		return
	}
	if req.SizeBytes > policy.MaxFileSizeBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("单文件超过当前角色组上限 (%d MB)", policy.MaxFileSizeBytes/1024/1024))
		return
	}
	if !containsStr(policy.AllowedMimes, req.MimeType) {
		writeErr(w, http.StatusUnsupportedMediaType, "不允许的文件格式: "+req.MimeType)
		return
	}
	if p != nil && used+req.SizeBytes > quota {
		writeErr(w, http.StatusInsufficientStorage, "存储配额不足，请清理回收站或联系管理员扩容")
		return
	}
	if p == nil && !s.checkGuestBudget(w, r, policy, req.SizeBytes) {
		return
	}
	if err := s.verifyAlbumOwnership(r.Context(), req.AlbumID, p); err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	if alias := strings.TrimSpace(req.CustomAlias); alias != "" {
		if !aliasRe.MatchString(alias) {
			writeErr(w, http.StatusBadRequest, "自定义短链别名仅支持 3~16 位字母、数字、下划线或连字符")
			return
		}
		var exists int
		if s.Pool.QueryRow(r.Context(), `SELECT 1 FROM user_assets WHERE short_code = $1`, alias).Scan(&exists) == nil {
			writeErr(w, http.StatusConflict, "该自定义短链别名已被占用，请更换")
			return
		}
	}

	if req.Visibility == "" {
		req.Visibility = "public"
	}
	if !validVisibility(req.Visibility) {
		writeErr(w, http.StatusBadRequest, "visibility 仅支持 public、unlisted、private、password")
		return
	}
	var passHash string
	if req.Visibility == "password" && req.Password != "" {
		h, _ := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		passHash = string(h)
	}
	expiresAt, err := s.uploadExpiry(r.Context(), p == nil, req.ExpireHours)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !s.checkUploadRate(w, r, p, policy) {
		return
	}

	// 1. Check global Content-Addressable Storage (CAS) for SHA-256 hit!
	objID, modStatus, err := s.lookupInstantObject(r.Context(), p, req.SHA256)
	if err == nil {
		if modStatus == "blocked" {
			writeErr(w, http.StatusForbidden, "该图片内容命中全站合规黑名单，禁止上传")
			return
		}
		var uidPtr *int64
		if p != nil {
			uid := p.UserID
			uidPtr = &uid
		}
		asset, err := s.createAssetLinkWithAlias(r.Context(), uidPtr, objID, req.AlbumID, req.Filename, req.Visibility, passHash, expiresAt, req.SizeBytes, req.CustomAlias)
		if err != nil {
			if strings.Contains(err.Error(), "duplicate key") {
				writeErr(w, http.StatusConflict, "该自定义短链别名已被占用")
				return
			}
			writeErr(w, http.StatusInternalServerError, "创建秒传资产记录失败")
			return
		}
		if p == nil {
			// Instant dedup stores no new bytes, but it still creates an
			// asset, so it counts toward the monthly upload count only.
			s.recordGuestUpload(r.Context(), middleware.ClientIP(r), 0)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"instant": true,
			"asset":   asset,
		})
		return
	}

	// If caller only wanted instant-dedup check before chunked upload, avoid creating an unused upload_intent row
	if req.SkipIntent {
		writeJSON(w, http.StatusOK, map[string]any{"instant": false})
		return
	}

	// 2. Miss -> Select storage engine (Local NVMe vs Cloudflare R2 / S3 profile) & issue Presigned PUT URL
	requestedEngine := req.Engine
	if requestedEngine == "" || requestedEngine == "auto" {
		requestedEngine = policy.DefaultEngine
	}
	drv, err := s.Router.ResolveEngine(requestedEngine, policy.AllowedEngines, req.SizeBytes)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	intentID := uuid.New()
	// The presigned PUT writes to a staging key, never to the final
	// content-addressed key: UploadComplete verifies the bytes and moves
	// them, so replaying the presigned URL cannot overwrite a moderated
	// image afterwards.
	objectKey := storage.BuildTempObjectKey(intentID.String(), req.SHA256, req.Filename, req.MimeType)
	presigned, err := drv.PresignPut(r.Context(), objectKey, req.MimeType, req.SizeBytes, 15*time.Minute)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "签发直传凭证失败: "+err.Error())
		return
	}

	var uidPtr *int64
	if p != nil {
		uid := p.UserID
		uidPtr = &uid
	}
	_, err = s.Pool.Exec(r.Context(), `
		INSERT INTO upload_intents (id, user_id, sha256, object_key, storage_engine, original_name, mime_type, size_bytes, album_id, visibility, access_password_hash, expires_at, strip_gps, custom_alias, intent_expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14, NOW() + INTERVAL '20 minutes')
	`, intentID, uidPtr, req.SHA256, objectKey, drv.Name(), req.Filename, req.MimeType, req.SizeBytes, req.AlbumID, req.Visibility, passHash, expiresAt, req.StripGPS, req.CustomAlias)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建上传意图失败")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"instant":   false,
		"intent_id": intentID.String(),
		"upload":    presigned,
	})
}

// LocalDirectPut receives direct binary PUT uploads for the Local NVMe driver using HMAC-signed tokens.
func (s *Server) LocalDirectPut(w http.ResponseWriter, r *http.Request) {
	ld := s.Router.LocalDriver()
	if ld == nil {
		writeErr(w, http.StatusServiceUnavailable, "local storage is disabled")
		return
	}
	signed := chi.URLParam(r, "token")
	tok, err := ld.VerifyToken(signed)
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	limited := io.LimitReader(r.Body, tok.MaxSize+1024)
	if err := ld.Put(r.Context(), tok.Key, limited, tok.MaxSize, tok.ContentType); err != nil {
		writeErr(w, http.StatusInternalServerError, "write local object failed: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// UploadComplete verifies ownership, actual SHA-256, real MIME type, strips GPS if requested, and commits DB records.
func (s *Server) UploadComplete(w http.ResponseWriter, r *http.Request) {
	if !requireUploadScope(w, r) {
		return
	}
	var req struct {
		IntentID  string `json:"intent_id"`
		ThumbHash string `json:"thumbhash"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	var (
		uidPtr      *int64
		shaHex      string
		objectKey   string
		engine      string
		origName    string
		mimeType    string
		sizeBytes   int64
		albumID     *int64
		visibility  string
		passHash    string
		expiresAt   *time.Time
		stripGPS    bool
		customAlias string
		completed   bool
	)
	err := s.Pool.QueryRow(r.Context(), `
		SELECT user_id, sha256, object_key, storage_engine, original_name, mime_type, size_bytes,
		       album_id, visibility, access_password_hash, expires_at, strip_gps, custom_alias, completed
		FROM upload_intents WHERE id = $1 AND intent_expires_at > NOW()
	`, req.IntentID).Scan(&uidPtr, &shaHex, &objectKey, &engine, &origName, &mimeType, &sizeBytes, &albumID, &visibility, &passHash, &expiresAt, &stripGPS, &customAlias, &completed)
	if err != nil {
		writeErr(w, http.StatusNotFound, "上传会话不存在或已过期")
		return
	}
	if completed {
		writeErr(w, http.StatusConflict, "该上传会话已完成")
		return
	}

	// Enforce ownership check when intent was created by an authenticated user
	p := middleware.PrincipalFromCtx(r.Context())
	if uidPtr != nil {
		if p == nil || (p.UserID != *uidPtr && p.Role != "admin") {
			writeErr(w, http.StatusForbidden, "无权提交他人的上传会话")
			return
		}
	}

	// Resolve role policy to validate real file size & MIME
	role := "guest"
	if uidPtr != nil {
		_ = s.Pool.QueryRow(r.Context(), `SELECT role FROM users WHERE id = $1`, *uidPtr).Scan(&role)
	}
	policy, err := s.getRolePolicy(r.Context(), role)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取角色策略失败")
		return
	}

	drv, err := s.Router.GetDriver(engine)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	exists, actualSize, err := drv.Exists(r.Context(), objectKey)
	if err != nil || !exists {
		writeErr(w, http.StatusBadRequest, "对象存储中未检测到已上传文件，请重试")
		return
	}
	if actualSize <= 0 || actualSize > policy.MaxFileSizeBytes {
		_ = drv.Delete(r.Context(), objectKey)
		writeErr(w, http.StatusRequestEntityTooLarge, "实际上传文件体积超出角色限制")
		return
	}

	// Read uploaded blob to verify real MIME type, real SHA-256, and strip GPS EXIF if requested
	rc, _, _, err := drv.Get(r.Context(), objectKey)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取已上传对象失败")
		return
	}
	rawBytes, readErr := io.ReadAll(io.LimitReader(rc, policy.MaxFileSizeBytes+1))
	rc.Close()
	if readErr != nil || int64(len(rawBytes)) > policy.MaxFileSizeBytes {
		_ = drv.Delete(r.Context(), objectKey)
		writeErr(w, http.StatusRequestEntityTooLarge, "文件体积超出限制")
		return
	}

	realMime := detectImageMime(rawBytes, origName)
	if !containsStr(policy.AllowedMimes, realMime) {
		_ = drv.Delete(r.Context(), objectKey)
		writeErr(w, http.StatusUnsupportedMediaType, "实际文件内容不是允许的图片格式: "+realMime)
		return
	}

	// Verify actual SHA-256 against precheck hash to prevent forged CAS entries
	actualSum := sha256.Sum256(rawBytes)
	actualSha := hex.EncodeToString(actualSum[:])
	if actualSha != shaHex {
		_ = drv.Delete(r.Context(), objectKey)
		writeErr(w, http.StatusBadRequest, "文件完整性校验失败（SHA-256 不匹配）")
		return
	}

	// Check moderation blacklist on verified SHA-256
	var existingMod string
	if s.Pool.QueryRow(r.Context(), `SELECT moderation_status FROM storage_objects WHERE sha256 = $1`, actualSha).Scan(&existingMod) == nil && existingMod == "blocked" {
		_ = drv.Delete(r.Context(), objectKey)
		writeErr(w, http.StatusForbidden, "该图片命中全站违规黑名单")
		return
	}

	// Inspect metadata before stripping EXIF (so camera shooting params are still extracted without GPS)
	// Busy decode limiter: fail with 503 before anything is stored; the
	// staging blob stays so the client can retry this session.
	meta, err := imaging.Inspect(r.Context(), rawBytes)
	if isDecodeBusy(err) {
		writeDecodeBusy(w)
		return
	}

	// Physically strip GPS/EXIF metadata when strip_gps is enabled
	if stripGPS {
		stripped := imaging.StripMetadata(rawBytes, realMime)
		if len(stripped) > 0 && len(stripped) != len(rawBytes) {
			rawBytes = stripped
			newSum := sha256.Sum256(rawBytes)
			actualSha = hex.EncodeToString(newSum[:])
		}
	}
	sizeBytes = int64(len(rawBytes))

	// Move the verified bytes from the staging key to the final
	// content-addressed key. The presigned URL only ever addressed the
	// staging key, so replaying it afterwards can only recreate an
	// unreferenced orphan, never overwrite this asset's bytes.
	uname := "guest"
	if uidPtr != nil {
		_ = s.Pool.QueryRow(r.Context(), `SELECT username FROM users WHERE id = $1`, *uidPtr).Scan(&uname)
	}
	finalKey := storage.BuildObjectKeyForUser(uname, actualSha, origName, realMime)
	// The staging blob is only removed after the asset commits: a failed
	// alias/quota check leaves the session retryable, which requires the
	// uploaded bytes to still be there on the next attempt.
	stagingKey := objectKey
	var existingObjID int64
	haveExisting := s.Pool.QueryRow(r.Context(), `SELECT id FROM storage_objects WHERE sha256 = $1`, actualSha).Scan(&existingObjID) == nil
	if !haveExisting {
		if err := drv.Put(r.Context(), finalKey, bytes.NewReader(rawBytes), sizeBytes, realMime, storage.WithCacheControl(cacheControlForVisibility(visibility))); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存已验证文件失败")
			return
		}
		objectKey = finalKey
	}

	modStatus := "passed"
	if uidPtr == nil || policy.RequireModeration {
		modStatus = "pending"
	}

	paletteJSON, _ := json.Marshal(meta.ColorPalette)
	exifJSON, _ := json.Marshal(meta.ExifData)
	var objID int64
	if haveExisting {
		objID = existingObjID
	} else {
		err = s.Pool.QueryRow(r.Context(), `
			INSERT INTO storage_objects (sha256, storage_engine, object_key, mime_type, size_bytes, width, height, dominant_color, color_palette, thumbhash, exif_data, moderation_status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			ON CONFLICT (sha256) DO UPDATE SET thumbhash = COALESCE(NULLIF(EXCLUDED.thumbhash, ''), storage_objects.thumbhash), moderation_status = CASE WHEN EXCLUDED.moderation_status = 'pending' THEN 'pending' ELSE storage_objects.moderation_status END, updated_at = NOW()
			RETURNING id
		`, actualSha, engine, objectKey, realMime, sizeBytes, meta.Width, meta.Height, meta.DominantColor, paletteJSON, req.ThumbHash, exifJSON, modStatus).Scan(&objID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "写入物理对象表失败")
			return
		}
	}

	asset, err := s.createAssetLinkWithSession(r.Context(), uidPtr, objID, albumID, origName, visibility, passHash, expiresAt, sizeBytes, customAlias, &uploadFinalization{id: req.IntentID})
	if err != nil {
		if errors.Is(err, errUploadFinalized) {
			writeErr(w, http.StatusConflict, "该上传会话已完成或已过期")
			return
		}
		if strings.Contains(err.Error(), "duplicate key") {
			writeErr(w, http.StatusConflict, "该自定义短链别名已被占用")
			return
		}
		writeErr(w, http.StatusInternalServerError, "创建资产记录失败")
		return
	}
	_ = drv.Delete(r.Context(), stagingKey)
	if uidPtr == nil {
		s.recordGuestUpload(r.Context(), middleware.ClientIP(r), sizeBytes)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"asset": asset})
}

// MultipartUpload provides 1-step standard multipart/form-data upload compatible with PicGo, PicList, ShareX, and Typora.
func (s *Server) MultipartUpload(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	_, policy, quota, used, err := s.resolveUploadRoleAndQuota(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	if !s.checkUploadRate(w, r, p, policy) {
		return
	}

	if err := r.ParseMultipartForm(policy.MaxFileSizeBytes + 1024*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "解析表单失败或文件超出上限")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		file, header, err = r.FormFile("image")
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少文件字段 (file 或 image)")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, policy.MaxFileSizeBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "读取文件失败")
		return
	}
	if int64(len(data)) > policy.MaxFileSizeBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "文件体积超出当前角色限制")
		return
	}
	if p != nil && used+int64(len(data)) > quota {
		writeErr(w, http.StatusInsufficientStorage, "用户存储配额已满")
		return
	}
	if p == nil && !s.checkGuestBudget(w, r, policy, int64(len(data))) {
		return
	}

	mimeType := detectImageMime(data, header.Filename)
	if !containsStr(policy.AllowedMimes, mimeType) {
		writeErr(w, http.StatusUnsupportedMediaType, "不支持的文件类型: "+mimeType)
		return
	}

	engineReq := r.FormValue("engine")
	asset, instant, err := s.storeRawBytes(r.Context(), p, policy, data, header.Filename, mimeType, engineReq, nil, "public", "", nil)
	if isDecodeBusy(err) {
		writeDecodeBusy(w)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p == nil {
		// Instant dedup stores no new bytes: count the upload, not the bytes.
		size := int64(len(data))
		if instant {
			size = 0
		}
		s.recordGuestUpload(r.Context(), middleware.ClientIP(r), size)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  true,
		"instant": instant,
		"url":     asset.DirectURL,
		"data": map[string]any{
			"url":      asset.DirectURL,
			"webp_url": asset.WebPURL,
			"markdown": fmt.Sprintf("![%s](%s)", asset.OriginalName, asset.DirectURL),
			"asset":    asset,
		},
	})
}

// RemoteFetchUpload downloads an image from a remote URL (with redirect-safe SSRF guard) and stores it.
func (s *Server) RemoteFetchUpload(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	_, policy, quota, used, err := s.resolveUploadRoleAndQuota(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	if !s.checkUploadRate(w, r, p, policy) {
		return
	}

	var req struct {
		URL        string `json:"url"`
		Engine     string `json:"engine"`
		AlbumID    *int64 `json:"album_id"`
		Visibility string `json:"visibility"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.verifyAlbumOwnership(r.Context(), req.AlbumID, p); err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	parsed, err := url.Parse(strings.TrimSpace(req.URL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		writeErr(w, http.StatusBadRequest, "仅支持 http/https 远程图片链接")
		return
	}
	if isPrivateHost(parsed.Hostname()) {
		writeErr(w, http.StatusForbidden, "出于安全限制，禁止抓取内网地址")
		return
	}

	client := SafeHTTPClient(20 * time.Second)
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, parsed.String(), nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "无效的远程链接")
		return
	}
	httpReq.Header.Set("User-Agent", "Lumina/1.0")
	resp, err := client.Do(httpReq)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			resp.Body.Close()
		}
		writeErr(w, http.StatusBadGateway, "远程图片下载失败")
		return
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, policy.MaxFileSizeBytes+1))
	if err != nil || int64(len(data)) > policy.MaxFileSizeBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "远程图片超过大小限制")
		return
	}
	if p != nil && used+int64(len(data)) > quota {
		writeErr(w, http.StatusInsufficientStorage, "用户存储配额已满")
		return
	}
	if p == nil && !s.checkGuestBudget(w, r, policy, int64(len(data))) {
		return
	}

	mimeType := detectImageMime(data, parsed.Path)
	if !containsStr(policy.AllowedMimes, mimeType) {
		writeErr(w, http.StatusUnsupportedMediaType, "远程资源不是允许的图片格式: "+mimeType)
		return
	}
	filename := path.Base(parsed.Path)
	if filename == "" || filename == "/" || filename == "." {
		filename = "remote_" + randomCode(6) + ".jpg"
	}
	if req.Visibility == "" {
		req.Visibility = "public"
	}
	if !validVisibility(req.Visibility) {
		writeErr(w, http.StatusBadRequest, "visibility 仅支持 public、unlisted、private、password")
		return
	}

	asset, instant, err := s.storeRawBytes(r.Context(), p, policy, data, filename, mimeType, req.Engine, req.AlbumID, req.Visibility, "", nil)
	if isDecodeBusy(err) {
		writeDecodeBusy(w)
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if p == nil {
		// Instant dedup stores no new bytes: count the upload, not the bytes.
		size := int64(len(data))
		if instant {
			size = 0
		}
		s.recordGuestUpload(r.Context(), middleware.ClientIP(r), size)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"instant": instant, "asset": asset})
}

func (s *Server) storeRawBytes(ctx context.Context, p *middleware.AuthPrincipal, policy *models.RolePolicy, data []byte, filename, mimeType, engineReq string, albumID *int64, visibility, passHash string, expiresAt *time.Time) (*models.AssetView, bool, error) {
	// Extract safe EXIF before stripping GPS/metadata bytes
	meta, err := imaging.Inspect(ctx, data)
	if err != nil {
		return nil, false, err
	}
	data = imaging.StripMetadata(data, mimeType)

	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])

	var uidPtr *int64
	if p != nil {
		uid := p.UserID
		uidPtr = &uid
	}

	var objID int64
	var modStatus string
	if err := s.Pool.QueryRow(ctx, `SELECT id, moderation_status FROM storage_objects WHERE sha256 = $1`, shaHex).Scan(&objID, &modStatus); err == nil {
		if modStatus == "blocked" {
			return nil, false, errors.New("该图片命中违规黑名单")
		}
		asset, err := s.createAssetLink(ctx, uidPtr, objID, albumID, filename, visibility, passHash, expiresAt, int64(len(data)))
		return asset, true, err
	}

	if engineReq == "" || engineReq == "auto" {
		engineReq = policy.DefaultEngine
	}
	drv, err := s.Router.ResolveEngine(engineReq, policy.AllowedEngines, int64(len(data)))
	if err != nil {
		return nil, false, err
	}
	uname := "guest"
	if p != nil && p.Username != "" {
		uname = p.Username
	}
	objectKey := storage.BuildObjectKeyForUser(uname, shaHex, filename, mimeType)
	if err := drv.Put(ctx, objectKey, bytes.NewReader(data), int64(len(data)), mimeType, storage.WithCacheControl(cacheControlForVisibility(visibility))); err != nil {
		return nil, false, err
	}

	paletteJSON, _ := json.Marshal(meta.ColorPalette)
	exifJSON, _ := json.Marshal(meta.ExifData)
	// Guest uploads are always reviewed, matching the direct and chunked
	// upload paths, regardless of the guest role's moderation flag.
	st := "passed"
	if p == nil || policy.RequireModeration {
		st = "pending"
	}
	err = s.Pool.QueryRow(ctx, `
		INSERT INTO storage_objects (sha256, storage_engine, object_key, mime_type, size_bytes, width, height, dominant_color, color_palette, exif_data, moderation_status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (sha256) DO UPDATE SET moderation_status = CASE WHEN EXCLUDED.moderation_status = 'pending' THEN 'pending' ELSE storage_objects.moderation_status END, updated_at = NOW()
		RETURNING id
	`, shaHex, drv.Name(), objectKey, mimeType, int64(len(data)), meta.Width, meta.Height, meta.DominantColor, paletteJSON, exifJSON, st).Scan(&objID)
	if err != nil {
		return nil, false, err
	}
	asset, err := s.createAssetLink(ctx, uidPtr, objID, albumID, filename, visibility, passHash, expiresAt, int64(len(data)))
	return asset, false, err
}

var aliasRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{3,16}$`)

func (s *Server) createAssetLink(ctx context.Context, uidPtr *int64, objID int64, albumID *int64, origName, visibility, passHash string, expiresAt *time.Time, sizeBytes int64) (*models.AssetView, error) {
	return s.createAssetLinkWithAlias(ctx, uidPtr, objID, albumID, origName, visibility, passHash, expiresAt, sizeBytes, "")
}

func (s *Server) createAssetLinkWithAlias(ctx context.Context, uidPtr *int64, objID int64, albumID *int64, origName, visibility, passHash string, expiresAt *time.Time, sizeBytes int64, customAlias string) (*models.AssetView, error) {
	return s.createAssetLinkWithSession(ctx, uidPtr, objID, albumID, origName, visibility, passHash, expiresAt, sizeBytes, customAlias, nil)
}

type uploadFinalization struct {
	id      string
	chunked bool
}

var errUploadFinalized = errors.New("upload session completed or expired")

func (s *Server) createAssetLinkWithSession(ctx context.Context, uidPtr *int64, objID int64, albumID *int64, origName, visibility, passHash string, expiresAt *time.Time, sizeBytes int64, customAlias string, session *uploadFinalization) (*models.AssetView, error) {
	// Defense in depth: every write path validates visibility at intake,
	// but a bad value reaching here must never be stored as public.
	if !validVisibility(visibility) {
		return nil, errors.New("invalid visibility: must be public, unlisted, private or password")
	}
	if uidPtr == nil && expiresAt == nil {
		var err error
		expiresAt, err = s.uploadExpiry(ctx, true, 0)
		if err != nil {
			return nil, err
		}
	}

	shortCode := randomCode(8)
	if alias := strings.TrimSpace(customAlias); alias != "" && aliasRe.MatchString(alias) {
		shortCode = alias
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// Finalization and the asset link commit together. A failed quota/alias
	// check leaves the session retryable; concurrent confirmations cannot
	// create two assets for one upload session.
	if session != nil {
		query := `UPDATE upload_intents SET completed=TRUE WHERE id=$1 AND completed=FALSE AND intent_expires_at>NOW()`
		if session.chunked {
			query = `DELETE FROM multipart_uploads WHERE id=$1 AND expires_at>NOW()`
		}
		tag, err := tx.Exec(ctx, query, session.id)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() != 1 {
			return nil, errUploadFinalized
		}
	}
	// Charge the actual object size, never a client-supplied dedup size.
	var actualSize int64
	if err := tx.QueryRow(ctx, `SELECT size_bytes FROM storage_objects WHERE id=$1 AND blob_deleted=FALSE AND moderation_status<>'blocked'`, objID).Scan(&actualSize); err != nil {
		return nil, errors.New("图片对象不存在或不可用")
	}
	sizeBytes = actualSize
	if uidPtr != nil {
		// Serializing the account row prevents concurrent uploads from both
		// passing an earlier quota check and exceeding the account's quota.
		var used, quota int64
		var monthlyLimit int
		if err := tx.QueryRow(ctx, `
			SELECT u.storage_used_bytes,COALESCE(u.storage_quota_override,rp.storage_quota_bytes),rp.monthly_upload_limit
			FROM users u JOIN role_policies rp ON rp.role=u.role
			WHERE u.id=$1 AND u.status='active' FOR UPDATE OF u
		`, *uidPtr).Scan(&used, &quota, &monthlyLimit); err != nil {
			return nil, err
		}
		if actualSize < 0 || used > quota || actualSize > quota-used {
			return nil, errors.New("存储配额不足")
		}
		if monthlyLimit > 0 {
			var count int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM user_assets WHERE user_id=$1 AND created_at>=date_trunc('month',NOW())`, *uidPtr).Scan(&count); err != nil {
				return nil, err
			}
			if count >= monthlyLimit {
				return nil, errors.New("已达到本月上传次数上限")
			}
		}
	}
	// Increment under a row lock before inserting the foreign key reference.
	// Concurrent uploads sharing an object then acquire locks in one order.
	tag, err := tx.Exec(ctx, `UPDATE storage_objects SET ref_count=ref_count+1,updated_at=NOW() WHERE id=$1 AND blob_deleted=FALSE AND moderation_status<>'blocked'`, objID)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, errors.New("图片对象不可用，请重新上传")
	}
	var assetID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO user_assets (short_code, user_id, object_id, album_id, original_name, visibility, access_password_hash, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING id
	`, shortCode, uidPtr, objID, albumID, origName, visibility, passHash, expiresAt).Scan(&assetID); err != nil {
		return nil, err
	}
	if uidPtr != nil {
		if _, err := tx.Exec(ctx, `UPDATE users SET storage_used_bytes=storage_used_bytes+$1 WHERE id=$2`, actualSize, *uidPtr); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	db.RecordDailyStat(ctx, s.Pool, uidPtr, 1, 0, sizeBytes)
	asset, err := s.fetchAssetByID(ctx, assetID)
	if err == nil && s.Worker != nil {
		s.Worker.EnqueueWebhook(worker.WebhookPayload{
			Event:     "asset.uploaded",
			ShortCode: asset.ShortCode,
			DirectURL: asset.DirectURL,
			Filename:  asset.OriginalName,
			SizeBytes: asset.SizeBytes,
		})
		// The upload itself cannot be failed retroactively, so a dropped
		// enqueue is logged loudly here; the worker's stale-pending
		// requeue sweep picks the image up within ~15 minutes.
		if err := s.Worker.EnqueueModeration(worker.ModerationPayload{
			ObjectID:  asset.ObjectID,
			ImageURL:  asset.DirectURL,
			SHA256:    asset.SHA256,
			Engine:    asset.StorageEngine,
			ObjectKey: asset.ObjectKey,
		}); err != nil {
			log.Printf("[upload] moderation enqueue failed for asset %d (object %d): %v; image stays pending until the requeue sweep picks it up", asset.ID, asset.ObjectID, err)
		}
	}
	return asset, err
}

func isPrivateHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return isBlockedIP(ip)
	}
	ips, err := net.LookupIP(host)
	if err != nil || len(ips) == 0 {
		return true
	}
	for _, ip := range ips {
		if isBlockedIP(ip) {
			return true
		}
	}
	return false
}
