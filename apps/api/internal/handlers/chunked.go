package handlers

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/storage"
)

// ChunkedInit initializes a resumable chunked upload session for large files.
func (s *Server) ChunkedInit(w http.ResponseWriter, r *http.Request) {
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
		TotalSize   int64  `json:"total_size"`
		ChunkSize   int64  `json:"chunk_size"`
		TotalParts  int    `json:"total_parts"`
		Engine      string `json:"engine"`
		AlbumID     *int64 `json:"album_id"`
		Visibility  string `json:"visibility"`
		Password    string `json:"password"`
		ExpireHours int    `json:"expire_hours"`
		StripGPS    *bool  `json:"strip_gps"`
		CustomAlias string `json:"custom_alias"`
	}
	if err := decodeJSON(r, &req); err != nil || req.TotalSize <= 0 || req.TotalParts <= 0 || req.TotalParts > 200 {
		writeErr(w, http.StatusBadRequest, "无效的分片初始化参数")
		return
	}
	// chunk_size was never validated: a client could declare 200 parts of
	// 32 MB for a tiny file and reserve ~6.4 GB of chunk disk per session.
	// Parts must be consistent with the declared total, and each part is
	// capped at 32 MB by ChunkedPart.
	if req.ChunkSize <= 0 || req.ChunkSize > 32*1024*1024 {
		writeErr(w, http.StatusBadRequest, "分片大小需为 1 字节–32 MB")
		return
	}
	if int64(req.TotalParts) != (req.TotalSize+req.ChunkSize-1)/req.ChunkSize {
		writeErr(w, http.StatusBadRequest, "分片数量与文件总大小不一致")
		return
	}
	if req.TotalSize > policy.MaxFileSizeBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "文件超出当前角色上限")
		return
	}
	if !containsStr(policy.AllowedMimes, req.MimeType) {
		writeErr(w, http.StatusUnsupportedMediaType, "不允许的文件格式: "+req.MimeType)
		return
	}
	if p != nil && used+req.TotalSize > quota {
		writeErr(w, http.StatusInsufficientStorage, "存储配额不足")
		return
	}
	if p == nil && !s.checkGuestBudget(w, r, policy, req.TotalSize) {
		return
	}
	if err := s.verifyAlbumOwnership(r.Context(), req.AlbumID, p); err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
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
	assetExpiresAt, err := s.uploadExpiry(r.Context(), p == nil, req.ExpireHours)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if !validSHA256Hex(strings.ToLower(strings.TrimSpace(req.SHA256))) {
		writeErr(w, 400, "无效的 SHA-256 哈希")
		return
	}
	if alias := strings.TrimSpace(req.CustomAlias); alias != "" && !aliasRe.MatchString(alias) {
		writeErr(w, 400, "无效的自定义短链别名")
		return
	}
	if !s.checkUploadRate(w, r, p, policy) {
		return
	}
	// Large browser uploads start here directly. Preserve instant dedup without
	// charging both a precheck and a multipart-session initiation.
	if objID, moderation, err := s.lookupInstantObject(r.Context(), p, strings.ToLower(strings.TrimSpace(req.SHA256))); err == nil {
		if moderation == "blocked" {
			writeErr(w, 403, "该图片命中全站违规黑名单")
			return
		}
		var uidPtr *int64
		if p != nil {
			uidPtr = &p.UserID
		}
		asset, err := s.createAssetLinkWithAlias(r.Context(), uidPtr, objID, req.AlbumID, req.Filename, req.Visibility, passHash, assetExpiresAt, req.TotalSize, req.CustomAlias)
		if err != nil {
			writeErr(w, 409, "创建秒传资产失败，请检查短链别名是否占用")
			return
		}
		if p == nil {
			// Instant dedup stores no new bytes, but it still creates an
			// asset, so it counts toward the monthly upload count only.
			s.recordGuestUpload(r.Context(), middleware.ClientIP(r), 0)
		}
		writeJSON(w, 200, map[string]any{"instant": true, "asset": asset})
		return
	}

	stripGPS := true
	if req.StripGPS != nil {
		stripGPS = *req.StripGPS
	}

	reqEngine := req.Engine
	if reqEngine == "" || reqEngine == "auto" {
		reqEngine = policy.DefaultEngine
	}
	drv, err := s.Router.ResolveEngine(reqEngine, policy.AllowedEngines, req.TotalSize)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	id := uuid.New()
	var uidPtr *int64
	if p != nil {
		uid := p.UserID
		uidPtr = &uid
	}
	_, err = s.Pool.Exec(r.Context(), `
		INSERT INTO multipart_uploads (id, user_id, sha256, filename, mime_type, total_size, chunk_size, total_parts, storage_engine, album_id, visibility, access_password_hash, asset_expires_at, strip_gps, custom_alias, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15, NOW() + INTERVAL '2 hours')
	`, id, uidPtr, strings.ToLower(strings.TrimSpace(req.SHA256)), req.Filename, req.MimeType, req.TotalSize, req.ChunkSize, req.TotalParts, drv.Name(), req.AlbumID, req.Visibility, passHash, assetExpiresAt, stripGPS, req.CustomAlias)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建分片会话失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"upload_id": id.String(), "engine": drv.Name()})
}

// ChunkedPart receives an individual chunk part after strictly verifying UUID, session existence, and ownership.
func (s *Server) ChunkedPart(w http.ResponseWriter, r *http.Request) {
	if !requireUploadScope(w, r) {
		return
	}
	idStr := chi.URLParam(r, "id")
	parsedID, err := uuid.Parse(idStr)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid upload id")
		return
	}
	partNum, err := strconv.Atoi(chi.URLParam(r, "partNum"))
	if err != nil || partNum < 1 {
		writeErr(w, http.StatusBadRequest, "invalid part number")
		return
	}

	var uidPtr *int64
	var totalParts int
	var chunkSize int64
	err = s.Pool.QueryRow(r.Context(), `
		SELECT user_id, total_parts, chunk_size
		FROM multipart_uploads WHERE id = $1 AND expires_at > NOW()
	`, parsedID).Scan(&uidPtr, &totalParts, &chunkSize)
	if err != nil {
		writeErr(w, http.StatusNotFound, "分片会话不存在或已过期")
		return
	}
	if partNum > totalParts {
		writeErr(w, http.StatusBadRequest, "分片编号超出范围")
		return
	}
	p := middleware.PrincipalFromCtx(r.Context())
	if uidPtr != nil {
		if p == nil || (p.UserID != *uidPtr && p.Role != "admin") {
			writeErr(w, http.StatusForbidden, "无权写入他人分片会话")
			return
		}
	}

	maxPartBytes := chunkSize + 1024*1024
	if maxPartBytes <= 0 || maxPartBytes > 32*1024*1024 {
		maxPartBytes = 32 * 1024 * 1024
	}

	tmpDir := filepath.Join(os.TempDir(), "lumina_chunks", parsedID.String())
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, "mkdir failed")
		return
	}
	partPath := filepath.Join(tmpDir, fmt.Sprintf("%06d.part", partNum))
	f, err := os.Create(partPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "create part failed")
		return
	}
	written, copyErr := io.Copy(f, io.LimitReader(r.Body, maxPartBytes+1))
	_ = f.Close()
	if copyErr != nil || written > maxPartBytes {
		_ = os.Remove(partPath)
		writeErr(w, http.StatusRequestEntityTooLarge, "分片大小超出限制或写入失败")
		return
	}

	_, _ = s.Pool.Exec(r.Context(), `
		UPDATE multipart_uploads
		SET uploaded_parts = array_append(uploaded_parts, $1)
		WHERE id = $2 AND NOT ($1 = ANY(uploaded_parts))
	`, partNum, parsedID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "part": partNum})
}

// ChunkedComplete merges uploaded parts, verifies real SHA-256/MIME/moderation, strips GPS if enabled, and commits asset record.
func (s *Server) ChunkedComplete(w http.ResponseWriter, r *http.Request) {
	if !requireUploadScope(w, r) {
		return
	}
	idStr := chi.URLParam(r, "id")
	parsedID, err := uuid.Parse(idStr)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid upload id")
		return
	}
	var req struct {
		ThumbHash string `json:"thumbhash"`
	}
	_ = decodeJSON(r, &req)

	var (
		uidPtr         *int64
		shaHex         string
		filename       string
		mimeType       string
		totalSize      int64
		totalParts     int
		engine         string
		albumID        *int64
		visibility     string
		passHash       string
		assetExpiresAt *time.Time
		stripGPS       bool
		customAlias    string
	)
	err = s.Pool.QueryRow(r.Context(), `
		SELECT user_id, sha256, filename, mime_type, total_size, total_parts, storage_engine, album_id, visibility,
		       access_password_hash, asset_expires_at, strip_gps, custom_alias
		FROM multipart_uploads WHERE id = $1 AND expires_at > NOW()
	`, parsedID).Scan(&uidPtr, &shaHex, &filename, &mimeType, &totalSize, &totalParts, &engine, &albumID, &visibility, &passHash, &assetExpiresAt, &stripGPS, &customAlias)
	if err != nil {
		writeErr(w, http.StatusNotFound, "分片会话不存在或已过期")
		return
	}

	p := middleware.PrincipalFromCtx(r.Context())
	if uidPtr != nil {
		if p == nil || (p.UserID != *uidPtr && p.Role != "admin") {
			writeErr(w, http.StatusForbidden, "无权提交他人分片会话")
			return
		}
	}

	role := "guest"
	if uidPtr != nil {
		_ = s.Pool.QueryRow(r.Context(), `SELECT role FROM users WHERE id = $1`, *uidPtr).Scan(&role)
	}
	policy, err := s.getRolePolicy(r.Context(), role)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取角色策略失败")
		return
	}

	tmpDir := filepath.Join(os.TempDir(), "lumina_chunks", parsedID.String())

	var buf bytes.Buffer
	for i := 1; i <= totalParts; i++ {
		b, err := os.ReadFile(filepath.Join(tmpDir, fmt.Sprintf("%06d.part", i)))
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("缺少第 %d 个分片，请断点续传", i))
			return
		}
		if int64(buf.Len()+len(b)) > policy.MaxFileSizeBytes {
			writeErr(w, http.StatusRequestEntityTooLarge, "合并后文件超出当前角色限制")
			return
		}
		buf.Write(b)
	}

	data := buf.Bytes()
	realMime := detectImageMime(data, filename)
	if !containsStr(policy.AllowedMimes, realMime) {
		writeErr(w, http.StatusUnsupportedMediaType, "合并后的文件不是允许的图片格式: "+realMime)
		return
	}

	// Compute real SHA-256 and enforce blacklist
	meta, err := imaging.Inspect(r.Context(), data)
	if isDecodeBusy(err) {
		writeDecodeBusy(w)
		return
	}
	if stripGPS {
		data = imaging.StripMetadata(data, realMime)
	}
	sum := sha256.Sum256(data)
	realSha := hex.EncodeToString(sum[:])

	var existingMod string
	if s.Pool.QueryRow(r.Context(), `SELECT moderation_status FROM storage_objects WHERE sha256 = $1`, realSha).Scan(&existingMod) == nil && existingMod == "blocked" {
		writeErr(w, http.StatusForbidden, "该图片命中全站违规黑名单")
		return
	}

	drv, err := s.Router.GetDriver(engine)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	uname := "guest"
	if p != nil && p.Username != "" {
		uname = p.Username
	}
	objectKey := storage.BuildObjectKeyForUser(uname, realSha, filename, realMime)
	// With randomized keys, re-uploading known content must not leave an
	// orphan blob behind: skip the write when the SHA-256 already exists.
	var existingObjID int64
	if s.Pool.QueryRow(r.Context(), `SELECT id FROM storage_objects WHERE sha256 = $1`, realSha).Scan(&existingObjID) != nil {
		if err := drv.Put(r.Context(), objectKey, bytes.NewReader(data), int64(len(data)), realMime, storage.WithCacheControl(cacheControlForVisibility(visibility))); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	modStatus := "passed"
	if uidPtr == nil || policy.RequireModeration {
		modStatus = "pending"
	}

	paletteJSON, _ := json.Marshal(meta.ColorPalette)
	exifJSON, _ := json.Marshal(meta.ExifData)
	var objID int64
	err = s.Pool.QueryRow(r.Context(), `
		INSERT INTO storage_objects (sha256, storage_engine, object_key, mime_type, size_bytes, width, height, dominant_color, color_palette, thumbhash, exif_data, moderation_status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		ON CONFLICT (sha256) DO UPDATE SET thumbhash = COALESCE(NULLIF(EXCLUDED.thumbhash, ''), storage_objects.thumbhash), moderation_status = CASE WHEN EXCLUDED.moderation_status = 'pending' THEN 'pending' ELSE storage_objects.moderation_status END, updated_at = NOW()
		RETURNING id
	`, realSha, engine, objectKey, realMime, int64(len(data)), meta.Width, meta.Height, meta.DominantColor, paletteJSON, req.ThumbHash, exifJSON, modStatus).Scan(&objID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "写入对象记录失败")
		return
	}
	asset, err := s.createAssetLinkWithSession(r.Context(), uidPtr, objID, albumID, filename, visibility, passHash, assetExpiresAt, int64(len(data)), customAlias, &uploadFinalization{id: parsedID.String(), chunked: true})
	if err != nil {
		if errors.Is(err, errUploadFinalized) {
			writeErr(w, http.StatusConflict, "该分片会话已完成或已过期")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if uidPtr == nil {
		s.recordGuestUpload(r.Context(), middleware.ClientIP(r), int64(len(data)))
	}
	_ = os.RemoveAll(tmpDir)
	writeJSON(w, http.StatusCreated, map[string]any{"asset": asset})
}

// BatchDownloadZip streams a ZIP archive of selected assets to the client.
func (s *Server) BatchDownloadZip(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := decodeJSON(r, &req); err != nil || len(req.IDs) == 0 {
		writeErr(w, http.StatusBadRequest, "请选择要打包的图片")
		return
	}
	// Unbounded before: any number of IDs streamed an unbounded ZIP
	// (disk/CPU/memory exhaustion from one request).
	if len(req.IDs) > 50 {
		writeErr(w, http.StatusBadRequest, "一次最多打包 50 张图片")
		return
	}

	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="lumina-gallery-export.zip"`)
	zw := zip.NewWriter(w)
	defer zw.Close()

	usedNames := map[string]int{}
	var totalBytes int64
	const maxZipBytes = 1024 * 1024 * 1024 // 1 GiB per archive
	for _, id := range req.IDs {
		if totalBytes >= maxZipBytes {
			break
		}
		asset, err := s.fetchAssetByID(r.Context(), id)
		if err != nil || asset.UserID == nil || (*asset.UserID != p.UserID && p.Role != "admin") {
			continue
		}
		// Trashed assets must not be downloadable through batch export.
		if asset.DeletedAt != nil {
			continue
		}
		drv, err := s.Router.GetDriver(asset.StorageEngine)
		if err != nil {
			continue
		}
		rc, _, _, err := drv.Get(r.Context(), asset.ObjectKey)
		if err != nil {
			continue
		}
		// Original names are user-supplied: strip directories so a name
		// like "../../etc/passwd" cannot traverse on extraction.
		name := filepath.Base(strings.ReplaceAll(asset.OriginalName, "\\", "/"))
		if name == "" || name == "." || name == "/" {
			name = asset.ShortCode
		}
		// Track the sanitized entry name actually written, and keep
		// probing until it is unique, so neither "a/x.png" vs "b/x.png"
		// nor a literal "x_1.png" can produce duplicate ZIP entries.
		if usedNames[name] > 0 {
			ext := filepath.Ext(name)
			base := strings.TrimSuffix(name, ext)
			for n := usedNames[name]; ; n++ {
				candidate := fmt.Sprintf("%s_%d%s", base, n, ext)
				if usedNames[candidate] == 0 {
					usedNames[name] = n + 1
					name = candidate
					break
				}
			}
		}
		usedNames[name]++
		zf, err := zw.Create(name)
		if err == nil {
			n, _ := io.Copy(zf, io.LimitReader(rc, maxZipBytes-totalBytes))
			totalBytes += n
		}
		rc.Close()
	}
}
