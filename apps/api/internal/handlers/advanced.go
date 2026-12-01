package handlers

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/ai"
	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/imaging"
	"lumina-imagehost/internal/mail"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
	"lumina-imagehost/internal/security"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/worker"
)

// AnalyzeAssetAI runs Vision LLM (or local heuristic fallback) to generate caption & semantic tags for an image.
func (s *Server) AnalyzeAssetAI(w http.ResponseWriter, r *http.Request) {
	var request struct {
		RequireVision bool `json:"require_vision"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := decodeJSON(r, &request); err != nil && err != io.EOF {
		writeErr(w, http.StatusBadRequest, "无效的分析请求")
		return
	}
	p := middleware.PrincipalFromCtx(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	asset, err := s.fetchAssetByID(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "图片不存在")
		return
	}
	if (asset.UserID == nil || *asset.UserID != p.UserID) && p.Role != "admin" {
		writeErr(w, http.StatusForbidden, "无权分析他人图片")
		return
	}
	if asset.DeletedAt != nil {
		writeErr(w, http.StatusNotFound, "图片已在回收站，不能分析")
		return
	}

	settings, err := s.loadAISettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取 AI 配置失败")
		return
	}
	if request.RequireVision && !settings.Enabled {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "AI 视觉分析尚未启用，请联系管理员配置", "code": "ai_disabled"})
		return
	}
	var imgBytes []byte
	if settings.Enabled {
		if asset.SizeBytes > 12*1024*1024 {
			writeErr(w, http.StatusRequestEntityTooLarge, "AI 分析的单张图片不能超过 12 MB")
			return
		}
		drv, err := s.Router.GetDriver(asset.StorageEngine)
		if err != nil {
			writeErr(w, http.StatusBadGateway, "图片存储暂时不可用")
			return
		}
		rc, _, _, err := drv.Get(r.Context(), asset.ObjectKey)
		if err != nil {
			writeErr(w, http.StatusBadGateway, "读取待分析图片失败")
			return
		}
		imgBytes, err = io.ReadAll(io.LimitReader(rc, 12*1024*1024+1))
		rc.Close()
		if err != nil {
			writeErr(w, http.StatusBadGateway, "读取待分析图片失败")
			return
		}
	}

	res, err := ai.AnalyzeImage(r.Context(), settings, imgBytes, asset.MimeType, asset.OriginalName, asset.DominantColor, asset.Width, asset.Height)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}

	if res.Tags == nil {
		res.Tags = []string{}
	}
	// Merge against the current row, preserving tags edited while the model
	// was running. Do not write stale results after replacement or deletion.
	changed, err := s.Pool.Exec(r.Context(), `
		UPDATE user_assets
		SET ai_caption = $1, ai_tags = $2, tags = ARRAY(
			SELECT btrim(tag) FROM unnest(user_assets.tags || $2::text[]) WITH ORDINALITY AS t(tag, position)
			WHERE btrim(tag) <> '' GROUP BY btrim(tag) ORDER BY min(position)
		), updated_at = NOW()
		WHERE id = $3 AND object_id = $4 AND deleted_at IS NULL
	`, res.Caption, res.Tags, id, asset.ObjectID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存分析结果失败，原有描述和标签未被更改")
		return
	}
	if changed.RowsAffected() == 0 {
		writeErr(w, http.StatusConflict, "图片在分析期间已被替换或删除，请刷新后重试")
		return
	}

	updated, err := s.fetchAssetByID(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "分析结果已保存，但刷新图片信息失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"asset":    updated,
		"caption":  res.Caption,
		"ai_tags":  res.Tags,
		"provider": res.Provider,
	})
}

// FindSimilarAssets finds visually & semantically similar images using color distance + shared tags + aspect ratio.
func (s *Server) FindSimilarAssets(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	target, err := s.fetchAssetByID(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "图片不存在")
		return
	}
	if target.Visibility != "public" && (target.UserID == nil || *target.UserID != p.UserID) && p.Role != "admin" {
		writeErr(w, http.StatusForbidden, "无权基于他人非公开图片检索相似图")
		return
	}

	rows, err := s.Pool.Query(r.Context(), assetSelectSQL+`
		WHERE ua.user_id = $1 AND ua.id <> $2 AND ua.deleted_at IS NULL
		ORDER BY ua.created_at DESC LIMIT 300
	`, p.UserID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "查询相似图失败")
		return
	}
	defer rows.Close()

	targetTags := map[string]bool{}
	for _, t := range target.Tags {
		targetTags[strings.ToLower(t)] = true
	}
	targetRatio := 1.0
	if target.Height > 0 {
		targetRatio = float64(target.Width) / float64(target.Height)
	}

	type scored struct {
		asset *models.AssetView
		score float64 // lower is more similar
	}
	var candidates []scored
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			continue
		}
		colorDist := ai.ColorDistanceHex(target.DominantColor, a.DominantColor) / 195075.0
		ratio := 1.0
		if a.Height > 0 {
			ratio = float64(a.Width) / float64(a.Height)
		}
		ratioDiff := targetRatio - ratio
		if ratioDiff < 0 {
			ratioDiff = -ratioDiff
		}
		shared := 0
		for _, t := range a.Tags {
			if targetTags[strings.ToLower(t)] {
				shared++
			}
		}
		dist := colorDist*1.2 + ratioDiff*0.25 - float64(shared)*0.22
		candidates = append(candidates, scored{asset: a, score: dist})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].score < candidates[j].score })

	limit := 12
	if len(candidates) < limit {
		limit = len(candidates)
	}
	wp := s.getUserDefaultWatermark(r.Context(), &p.UserID)
	out := make([]*models.AssetView, 0, limit)
	for i := 0; i < limit; i++ {
		s.populateAssetURLsWithWatermark(candidates[i].asset, wp)
		out = append(out, candidates[i].asset)
	}
	writeJSON(w, http.StatusOK, map[string]any{"similar": out})
}

func randomDigits(n int) string {
	b := make([]byte, n)
	ten := big.NewInt(10)
	for i := range b {
		v, _ := rand.Int(rand.Reader, ten)
		b[i] = byte('0' + v.Int64())
	}
	return string(b)
}

// ForgotPassword issues a 6-digit reset code and emails it via SMTP.
func (s *Server) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := decodeJSON(r, &req); err != nil || mail.ValidateAddress(strings.ToLower(strings.TrimSpace(req.Email))) != nil {
		writeErr(w, http.StatusBadRequest, "请输入有效的注册邮箱")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))

	settings, err := s.loadMailSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "邮件服务暂时不可用，请联系管理员")
		return
	}

	code := randomDigits(6)
	hashHex := security.HashResetCode(s.Cfg.LocalSignSecret, code)

	pending, err := security.ReservePasswordReset(r.Context(), s.Pool, email, hashHex)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建重置验证码失败，请稍后重试")
		return
	}
	if pending == nil {
		writeRecoverySent(w)
		return
	}

	htmlBody := fmt.Sprintf(`
		<div style="font-family:sans-serif;max-width:480px;margin:0 auto;padding:24px;">
			<h2 style="margin:0 0 12px;">Lumina 光匣 · 密码重置验证码</h2>
			<p>你好 <strong>%s</strong>，你正在申请重置账号密码，验证码为：</p>
			<div style="font-size:28px;font-weight:bold;letter-spacing:6px;padding:16px;background:#f4f4f5;border-radius:12px;text-align:center;margin:16px 0;">%s</div>
			<p style="color:#71717a;font-size:12px;">验证码 30 分钟内有效，如非本人操作请忽略此邮件。</p>
		</div>
	`, html.EscapeString(pending.Username), code)

	if err := mail.SendHTML(r.Context(), settings, email, "Lumina 光匣 - 密码重置验证码", htmlBody); err != nil {
		_, _ = s.Pool.Exec(r.Context(), `DELETE FROM password_reset_tokens WHERE id = $1 AND delivered=FALSE`, pending.ID)
		writeErr(w, http.StatusServiceUnavailable, "邮件发送失败，请稍后重试或联系管理员")
		return
	}
	if err := security.ActivatePasswordReset(r.Context(), s.Pool, pending); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "验证码未能激活，请稍后重新发送")
		return
	}
	writeRecoverySent(w)
}

func writeRecoverySent(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "如果邮箱已注册，请查收验证码；60 秒后可重发", "resend_after_seconds": security.PasswordResetCooldownSeconds})
}

// ResetPassword validates the 6-digit email code and updates the user's password.
func (s *Server) ResetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"new_password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := decodeJSON(r, &req); err != nil || !security.ValidPassword(req.NewPassword) || !security.ValidResetCode(strings.TrimSpace(req.Code)) || mail.ValidateAddress(strings.ToLower(strings.TrimSpace(req.Email))) != nil {
		writeErr(w, http.StatusBadRequest, "请填写有效邮箱、6 位数字验证码与 8–72 字节的新密码（需包含字母和数字）")
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	hashHex := security.HashResetCode(s.Cfg.LocalSignSecret, strings.TrimSpace(req.Code))

	uid, err := security.ConsumePasswordReset(r.Context(), s.Pool, email, hashHex, req.NewPassword)
	if errors.Is(err, security.ErrInvalidPasswordReset) {
		writeErr(w, http.StatusBadRequest, security.ErrInvalidPasswordReset.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "密码重置失败，请稍后重试")
		return
	}
	db.WriteAudit(r.Context(), s.Pool, &uid, "", "user.password.reset", "user", fmt.Sprint(uid), map[string]any{"sessions_revoked": true, "api_tokens_revoked": true}, middleware.ClientIP(r))
	w.Header().Set("Cache-Control", "no-store")
	http.SetCookie(w, &http.Cookie{Name: "lumina_refresh_token", Value: "", Path: "/api/v1/auth", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.Cfg.AppPublicURL, "https://"), MaxAge: -1})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "密码已重置，旧会话及令牌已撤销，请重新登录"})
}

// ReplaceAssetFile replaces the underlying image blob in-place while keeping the exact short_code & URL intact!
func (s *Server) ReplaceAssetFile(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid asset id")
		return
	}
	existing, err := s.fetchAssetByID(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "图片不存在")
		return
	}
	if (existing.UserID == nil || *existing.UserID != p.UserID) && p.Role != "admin" {
		writeErr(w, http.StatusForbidden, "无权替换他人图片")
		return
	}
	_, policy, quota, used, err := s.resolveUploadRoleAndQuota(r.Context(), p)
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	if !s.checkUploadRate(w, r, p, policy) {
		return
	}

	if err := r.ParseMultipartForm(policy.MaxFileSizeBytes + 1024*1024); err != nil {
		writeErr(w, http.StatusBadRequest, "解析表单失败或文件过大")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少 file 字段")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, policy.MaxFileSizeBytes+1))
	if err != nil || int64(len(data)) == 0 || int64(len(data)) > policy.MaxFileSizeBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "文件体积超出限制")
		return
	}
	mimeType := detectImageMime(data, header.Filename)
	if !containsStr(policy.AllowedMimes, mimeType) {
		writeErr(w, http.StatusUnsupportedMediaType, "不支持的格式: "+mimeType)
		return
	}
	meta, err := imaging.Inspect(r.Context(), data)
	if isDecodeBusy(err) {
		writeDecodeBusy(w)
		return
	}
	data = imaging.StripMetadata(data, mimeType)
	newSize := int64(len(data))
	delta := newSize - existing.SizeBytes
	if delta > 0 && used+delta > quota {
		writeErr(w, http.StatusInsufficientStorage, "存储配额不足，无法替换为更大文件")
		return
	}

	sum := sha256.Sum256(data)
	shaHex := hex.EncodeToString(sum[:])

	var newObjID int64
	var existingMod string
	modStatus := "passed"
	if policy.RequireModeration {
		modStatus = "pending"
	}
	if err := s.Pool.QueryRow(r.Context(), `SELECT id, moderation_status FROM storage_objects WHERE sha256 = $1`, shaHex).Scan(&newObjID, &existingMod); err == nil {
		if existingMod == "blocked" {
			writeErr(w, http.StatusForbidden, "新图片命中全站违规黑名单，禁止替换")
			return
		}
	} else {
		drv, err := s.Router.ResolveEngine(existing.StorageEngine, policy.AllowedEngines, newSize)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		objectKey := storage.BuildObjectKeyForUser(p.Username, shaHex, header.Filename, mimeType)
		if err := drv.Put(r.Context(), objectKey, bytes.NewReader(data), newSize, mimeType, storage.WithCacheControl(cacheControlForVisibility(existing.Visibility))); err != nil {
			writeErr(w, http.StatusInternalServerError, "写入存储失败: "+err.Error())
			return
		}
		palJSON, _ := json.Marshal(meta.ColorPalette)
		exifJSON, _ := json.Marshal(meta.ExifData)
		if err := s.Pool.QueryRow(r.Context(), `
			INSERT INTO storage_objects (sha256, storage_engine, object_key, mime_type, size_bytes, width, height, dominant_color, color_palette, exif_data, moderation_status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (sha256) DO UPDATE SET moderation_status = CASE WHEN EXCLUDED.moderation_status = 'pending' THEN 'pending' ELSE storage_objects.moderation_status END, updated_at = NOW()
			RETURNING id
		`, shaHex, drv.Name(), objectKey, mimeType, newSize, meta.Width, meta.Height, meta.DominantColor, palJSON, exifJSON, modStatus).Scan(&newObjID); err != nil {
			writeErr(w, http.StatusInternalServerError, "写入对象记录失败")
			return
		}
	}

	// Swapping the object commits together with the reference counts and
	// the owner's usage; on failure the new object keeps ref_count 0 and the
	// GC sweep removes its blob. Lock order matches the upload path.
	swapped, status, err := s.swapAssetObject(r.Context(), id, existing.UserID, newObjID)
	if err != nil {
		writeErr(w, status, err.Error())
		return
	}
	if swapped && s.Worker != nil {
		s.revoke(worker.AssetRef{ShortCode: existing.ShortCode, Engine: existing.StorageEngine, ObjectKey: existing.ObjectKey})
		// A replaced file is new content: it must go through moderation
		// like any fresh upload.
		if modStatus == "pending" || policy.RequireModeration {
			if replaced, err := s.fetchAssetByID(r.Context(), id); err == nil {
				if err := s.Worker.EnqueueModeration(worker.ModerationPayload{
					ObjectID:  replaced.ObjectID,
					ImageURL:  replaced.DirectURL,
					SHA256:    replaced.SHA256,
					Engine:    replaced.StorageEngine,
					ObjectKey: replaced.ObjectKey,
				}); err != nil {
					log.Printf("[replace] moderation enqueue failed for asset %d: %v", id, err)
				}
			}
		}
	}
	updated, _ := s.fetchAssetByID(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"asset": updated, "replaced": true})
}

var (
	errReplaceQuota       = errors.New("存储配额不足，无法替换为更大文件")
	errReplaceUnavailable = errors.New("新图片对象不可用，请重新上传")
)

// swapAssetObject points asset id at newObjID in one transaction, moving
// one reference from the old object to the new one and charging the size
// difference to the owner. Locks: users -> user_assets -> storage_objects
// (ascending id). Reports whether the object actually changed.
func (s *Server) swapAssetObject(ctx context.Context, id int64, ownerID *int64, newObjID int64) (bool, int, error) {
	fail := func(err error) (bool, int, error) {
		switch err {
		case errReplaceQuota:
			return false, http.StatusInsufficientStorage, err
		case errReplaceUnavailable:
			return false, http.StatusConflict, err
		case pgx.ErrNoRows:
			return false, http.StatusNotFound, errors.New("图片不存在")
		}
		log.Printf("[replace] asset %d: %v", id, err)
		return false, http.StatusInternalServerError, errors.New("替换失败")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return fail(err)
	}
	defer tx.Rollback(ctx)

	var used, quota int64
	if ownerID != nil {
		if err := tx.QueryRow(ctx, `
			SELECT u.storage_used_bytes, COALESCE(u.storage_quota_override, rp.storage_quota_bytes)
			FROM users u JOIN role_policies rp ON rp.role = u.role
			WHERE u.id = $1 FOR UPDATE OF u`, *ownerID).Scan(&used, &quota); err != nil {
			return fail(err)
		}
	}
	var oldObjID int64
	var lockedOwner *int64
	if err := tx.QueryRow(ctx, `SELECT object_id, user_id FROM user_assets WHERE id = $1 FOR UPDATE`, id).Scan(&oldObjID, &lockedOwner); err != nil {
		return fail(err)
	}
	if (ownerID == nil) != (lockedOwner == nil) || (ownerID != nil && *ownerID != *lockedOwner) {
		return fail(pgx.ErrNoRows)
	}
	if oldObjID == newObjID {
		return false, http.StatusOK, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id, size_bytes, blob_deleted, moderation_status FROM storage_objects
		WHERE id = ANY($1) ORDER BY id FOR UPDATE`, []int64{oldObjID, newObjID})
	if err != nil {
		return fail(err)
	}
	var oldSize, newSize int64
	newUsable := false
	for rows.Next() {
		var oid, size int64
		var blobDeleted bool
		var mod string
		if err := rows.Scan(&oid, &size, &blobDeleted, &mod); err != nil {
			rows.Close()
			return fail(err)
		}
		if oid == oldObjID {
			oldSize = size
		} else {
			newSize = size
			newUsable = !blobDeleted && mod != "blocked"
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	if !newUsable {
		return fail(errReplaceUnavailable)
	}
	delta := newSize - oldSize
	if ownerID != nil && delta > 0 && used+delta > quota {
		return fail(errReplaceQuota)
	}
	if _, err := tx.Exec(ctx, `UPDATE user_assets SET object_id = $1, ai_caption = '', ai_tags = '{}', updated_at = NOW() WHERE id = $2`, newObjID, id); err != nil {
		return fail(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE storage_objects SET ref_count = ref_count + 1, updated_at = NOW() WHERE id = $1`, newObjID); err != nil {
		return fail(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE storage_objects SET ref_count = GREATEST(ref_count - 1, 0), updated_at = NOW() WHERE id = $1`, oldObjID); err != nil {
		return fail(err)
	}
	if ownerID != nil && delta != 0 {
		if _, err := tx.Exec(ctx, `UPDATE users SET storage_used_bytes = GREATEST(storage_used_bytes + $1, 0) WHERE id = $2`, delta, *ownerID); err != nil {
			return fail(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fail(err)
	}
	return true, http.StatusOK, nil
}

func (s *Server) ToggleFavorite(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	var fav bool
	err = s.Pool.QueryRow(r.Context(), `
		UPDATE user_assets SET is_favorite = NOT is_favorite, updated_at = NOW()
		WHERE id = $1 AND user_id = $2 RETURNING is_favorite
	`, id, p.UserID).Scan(&fav)
	if err != nil {
		writeErr(w, http.StatusNotFound, "asset not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"is_favorite": fav})
}

func (s *Server) LikeShareImage(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	// Liking is a public action on a public image: private, password,
	// pending, blocked or expired images must not accept likes (that would
	// leak that they exist and inflate their counter).
	var likes int64
	err := s.Pool.QueryRow(r.Context(), `
		UPDATE user_assets ua SET like_count = like_count + 1
		FROM storage_objects so
		WHERE ua.object_id = so.id AND ua.short_code = $1 AND ua.deleted_at IS NULL
		  AND ua.visibility = 'public' AND so.moderation_status = 'passed'
		  AND (ua.expires_at IS NULL OR ua.expires_at > NOW())
		RETURNING ua.like_count
	`, code).Scan(&likes)
	if err != nil {
		writeErr(w, http.StatusNotFound, "图片不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"like_count": likes})
}

func (s *Server) PublicSiteInfo(w http.ResponseWriter, r *http.Request) {
	general := s.getSiteSetting(r.Context(), "general")
	writeJSON(w, http.StatusOK, map[string]any{"site": general})
}
