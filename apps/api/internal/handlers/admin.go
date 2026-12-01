package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/lifecycle"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
	"lumina-imagehost/internal/worker"
)

func (s *Server) AdminDashboard(w http.ResponseWriter, r *http.Request) {
	var totalUsers, totalAssets, totalObjects, pendingMod, totalViews int64
	var localBytes, r2Bytes, logicalBytes int64

	_ = s.Pool.QueryRow(r.Context(), `SELECT COUNT(*) FROM users`).Scan(&totalUsers)
	_ = s.Pool.QueryRow(r.Context(), `SELECT COUNT(*), COALESCE(SUM(view_count),0) FROM user_assets WHERE deleted_at IS NULL`).Scan(&totalAssets, &totalViews)
	_ = s.Pool.QueryRow(r.Context(), `
		SELECT COUNT(*),
		       COALESCE(SUM(size_bytes) FILTER (WHERE storage_engine = 'local'), 0),
		       COALESCE(SUM(size_bytes) FILTER (WHERE storage_engine <> 'local'), 0),
		       COALESCE(SUM(size_bytes * GREATEST(ref_count, 1)), 0),
		       COUNT(*) FILTER (WHERE moderation_status = 'pending')
		FROM storage_objects
		WHERE blob_deleted = FALSE
	`).Scan(&totalObjects, &localBytes, &r2Bytes, &logicalBytes, &pendingMod)

	physicalBytes := localBytes + r2Bytes
	savedBytes := logicalBytes - physicalBytes
	if savedBytes < 0 {
		savedBytes = 0
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"stats": map[string]any{
			"total_users":    totalUsers,
			"total_assets":   totalAssets,
			"total_objects":  totalObjects,
			"pending_mod":    pendingMod,
			"total_views":    totalViews,
			"local_bytes":    localBytes,
			"r2_bytes":       r2Bytes,
			"physical_bytes": physicalBytes,
			"saved_bytes":    savedBytes,
		},
		"storage": s.Router.Status(r.Context()),
		"queue":   s.Worker.QueueStats(),
	})
}

func (s *Server) AdminListUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Pool.Query(r.Context(), `
		SELECT u.id, u.username, u.email, u.role, u.storage_quota_override, rp.storage_quota_bytes,
		       u.storage_used_bytes, u.status, u.totp_enabled, u.email_verified, u.last_login_at, u.created_at
		FROM users u
		JOIN role_policies rp ON rp.role = u.role
		ORDER BY u.created_at DESC LIMIT 200
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query users failed")
		return
	}
	defer rows.Close()
	users := []models.User{}
	for rows.Next() {
		var u models.User
		var override *int64
		var policyQuota int64
		if rows.Scan(&u.ID, &u.Username, &u.Email, &u.Role, &override, &policyQuota, &u.StorageUsedBytes, &u.Status, &u.TOTPEnabled, &u.EmailVerified, &u.LastLoginAt, &u.CreatedAt) == nil {
			if override != nil {
				u.StorageQuotaBytes = *override
			} else {
				u.StorageQuotaBytes = policyQuota
			}
			users = append(users, u)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) AdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	var rawBody map[string]json.RawMessage
	if err := decodeJSON(r, &rawBody); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	var role, status string
	if v, ok := rawBody["role"]; ok {
		_ = json.Unmarshal(v, &role)
	}
	if v, ok := rawBody["status"]; ok {
		_ = json.Unmarshal(v, &status)
	}
	if id == p.UserID {
		if status == "banned" || (role != "" && role != "admin") {
			writeErr(w, http.StatusBadRequest, "不能封禁或降级当前登录的管理员账号")
			return
		}
	}

	if quotaRaw, hasQuota := rawBody["storage_quota_override"]; hasQuota {
		var quotaPtr *int64
		_ = json.Unmarshal(quotaRaw, &quotaPtr)
		_, err = s.Pool.Exec(r.Context(), `
			UPDATE users SET role = COALESCE(NULLIF($1,''), role),
			                 status = COALESCE(NULLIF($2,''), status),
			                 storage_quota_override = $3,
			                 updated_at = NOW()
			WHERE id = $4
		`, role, status, quotaPtr, id)
	} else {
		_, err = s.Pool.Exec(r.Context(), `
			UPDATE users SET role = COALESCE(NULLIF($1,''), role),
			                 status = COALESCE(NULLIF($2,''), status),
			                 updated_at = NOW()
			WHERE id = $3
		`, role, status, id)
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "update user failed")
		return
	}
	if status == "banned" {
		_, _ = s.Pool.Exec(r.Context(), `UPDATE user_sessions SET revoked = TRUE WHERE user_id = $1`, id)
	}
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.user.update", "user", fmt.Sprint(id), rawBody, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// AdminDeleteUser permanently deletes a user and everything that belongs to
// them. The row delete itself is one transaction:
//
//   - user_assets go through lifecycle.PurgeAssetsTx first, so shared
//     storage_objects only lose one ref_count and the owner's quota is
//     released exactly like a permanent asset delete;
//   - albums, sessions, API tokens, watermark presets, upload intents,
//     multipart uploads, password-reset and email-verification codes all
//     disappear via ON DELETE CASCADE on users;
//   - invite_codes.created_by and audit_logs.user_id are ON DELETE SET NULL,
//     so codes the user created and audit rows about them survive;
//   - daily_stats has no FK to users, so its rows are deleted explicitly.
//
// Physical blobs are never deleted inside the transaction (same rule as
// lifecycle: a rolled-back transaction must never leave a deleted blob
// behind a live asset). After commit, objects whose ref_count reached 0
// are deleted from storage by deleteOrphanObjects, uncompleted upload
// staging blobs are removed, and multipart chunk dirs are wiped. Anything
// that fails at that stage stays ref_count 0 / expired and is picked up by
// the worker's regular GC sweep, so a storage hiccup never blocks the
// delete itself. CDN URLs of the purged assets are revoked after commit.
func (s *Server) AdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	if p == nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid user id")
		return
	}
	if id == p.UserID {
		writeErr(w, http.StatusBadRequest, "不能删除当前登录的管理员账号")
		return
	}
	ctx := r.Context()
	var username, role string
	if err := s.Pool.QueryRow(ctx, `SELECT username, role FROM users WHERE id = $1`, id).Scan(&username, &role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "query user failed")
		return
	}
	if role == "admin" {
		var adminCount int
		if err := s.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&adminCount); err != nil {
			writeErr(w, http.StatusInternalServerError, "query admins failed")
			return
		}
		if adminCount <= 1 {
			writeErr(w, http.StatusBadRequest, "不能删除最后一个管理员")
			return
		}
	}

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete user failed")
		return
	}
	defer tx.Rollback(ctx)

	purged, err := lifecycle.PurgeAssetsTx(ctx, tx, `ua.user_id = $1`, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "删除用户图片失败: "+err.Error())
		return
	}
	// Physical leftovers to clean up after commit: unfinished direct-upload
	// staging blobs (a completed intent's blob was already moved into its
	// asset) and chunked-upload temp dirs. The rows themselves cascade
	// away with the user row below.
	var stagingBlobs [][2]string
	if rows, err := tx.Query(ctx, `SELECT object_key, storage_engine FROM upload_intents WHERE user_id = $1 AND completed = FALSE`, id); err == nil {
		for rows.Next() {
			var key, engine string
			if rows.Scan(&key, &engine) == nil {
				stagingBlobs = append(stagingBlobs, [2]string{engine, key})
			}
		}
		rows.Close()
	}
	var chunkDirs []string
	if rows, err := tx.Query(ctx, `SELECT id::text FROM multipart_uploads WHERE user_id = $1`, id); err == nil {
		for rows.Next() {
			var mpID string
			if rows.Scan(&mpID) == nil && mpID != "" {
				chunkDirs = append(chunkDirs, mpID)
			}
		}
		rows.Close()
	}
	if _, err := tx.Exec(ctx, `DELETE FROM daily_stats WHERE user_id = $1`, id); err != nil {
		writeErr(w, http.StatusInternalServerError, "delete user failed")
		return
	}
	tag, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete user failed")
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		writeErr(w, http.StatusInternalServerError, "delete user failed")
		return
	}

	// Post-commit, best-effort only: CDN purge, orphan-blob removal,
	// staging-blob removal, chunk-dir removal. None of these can fail the
	// delete any more; leftovers are retried by the worker GC sweep.
	s.revoke(purgedRefs(purged)...)
	orphanDeleted := s.deleteOrphanObjects(ctx, purged)
	if s.Router != nil {
		for _, b := range stagingBlobs {
			if drv, err := s.Router.GetDriver(b[0]); err == nil {
				_ = drv.Delete(ctx, b[1])
			}
		}
	}
	for _, mpID := range chunkDirs {
		_ = os.RemoveAll(filepath.Join(os.TempDir(), "lumina_chunks", mpID))
	}
	var freedBytes int64
	for _, a := range purged {
		freedBytes += a.SizeBytes
	}
	db.WriteAudit(ctx, s.Pool, &p.UserID, p.Username, "admin.user.delete", "user", fmt.Sprint(id),
		map[string]any{"username": username, "deleted_assets": len(purged), "freed_bytes": freedBytes, "orphan_objects_deleted": orphanDeleted},
		middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "deleted_assets": len(purged), "freed_bytes": freedBytes,
		"orphan_objects_deleted": orphanDeleted,
	})
}

// deleteOrphanObjects deletes the physical blobs of storage objects that
// lost their last asset reference (ref_count 0, no surviving user_assets
// row), mirroring the worker GC's collectGarbageObject: the candidate is
// rechecked under the object row lock, blocked objects keep their row with
// blob_deleted set (their SHA-256 stays banned) while other objects lose
// the row entirely. s.Router == nil (unit tests) skips the physical delete
// and leaves the objects for the GC sweep.
func (s *Server) deleteOrphanObjects(ctx context.Context, purged []lifecycle.Purged) int {
	if s.Router == nil || len(purged) == 0 {
		return 0
	}
	seen := map[int64]struct{}{}
	deleted := 0
	for _, a := range purged {
		if _, ok := seen[a.ObjectID]; ok {
			continue
		}
		seen[a.ObjectID] = struct{}{}
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			continue
		}
		var engine, key, moderation string
		err = tx.QueryRow(ctx, `
			SELECT storage_engine, object_key, moderation_status FROM storage_objects so
			WHERE id = $1 AND ref_count <= 0 AND blob_deleted = FALSE
			AND NOT EXISTS (SELECT 1 FROM user_assets WHERE object_id = so.id)
			FOR UPDATE OF so
		`, a.ObjectID).Scan(&engine, &key, &moderation)
		if err != nil {
			_ = tx.Rollback(ctx)
			continue
		}
		drv, err := s.Router.GetDriver(engine)
		if err != nil {
			_ = tx.Rollback(ctx)
			continue
		}
		if err := drv.Delete(ctx, key); err != nil {
			_ = tx.Rollback(ctx)
			continue
		}
		if moderation == "blocked" {
			_, err = tx.Exec(ctx, `UPDATE storage_objects SET blob_deleted = TRUE, updated_at = NOW() WHERE id = $1`, a.ObjectID)
		} else {
			_, err = tx.Exec(ctx, `DELETE FROM storage_objects WHERE id = $1`, a.ObjectID)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			continue
		}
		if tx.Commit(ctx) == nil {
			deleted++
		}
	}
	return deleted
}

func (s *Server) AdminListPolicies(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Pool.Query(r.Context(), `
		SELECT role, display_name, storage_quota_bytes, max_file_size_bytes, allowed_mimes,
		       rate_limit_per_min, monthly_upload_limit, allowed_engines, default_engine, require_moderation,
		       allow_api_token, allow_custom_watermark, updated_at
		FROM role_policies ORDER BY storage_quota_bytes ASC
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query policies failed")
		return
	}
	defer rows.Close()
	list := []models.RolePolicy{}
	for rows.Next() {
		var rp models.RolePolicy
		if rows.Scan(&rp.Role, &rp.DisplayName, &rp.StorageQuotaBytes, &rp.MaxFileSizeBytes, &rp.AllowedMimes,
			&rp.RateLimitPerMin, &rp.MonthlyUploadLimit, &rp.AllowedEngines, &rp.DefaultEngine, &rp.RequireModeration,
			&rp.AllowAPIToken, &rp.AllowCustomWatermark, &rp.UpdatedAt) == nil {
			list = append(list, rp)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": list})
}

func (s *Server) AdminUpdatePolicy(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	role := chi.URLParam(r, "role")
	var req models.RolePolicy
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.RateLimitPerMin < 1 || req.RateLimitPerMin > 100000 {
		writeErr(w, http.StatusBadRequest, "每分钟上传上限需为 1–100000 的整数")
		return
	}
	_, err := s.Pool.Exec(r.Context(), `
		UPDATE role_policies
		SET display_name = $1, storage_quota_bytes = $2, max_file_size_bytes = $3,
		    allowed_mimes = $4, rate_limit_per_min = $5, monthly_upload_limit = $12, allowed_engines = $6,
		    default_engine = $7, require_moderation = $8, allow_api_token = $9,
		    allow_custom_watermark = $10, updated_at = NOW()
		WHERE role = $11
	`, req.DisplayName, req.StorageQuotaBytes, req.MaxFileSizeBytes, req.AllowedMimes,
		req.RateLimitPerMin, req.AllowedEngines, req.DefaultEngine, req.RequireModeration,
		req.AllowAPIToken, req.AllowCustomWatermark, role, req.MonthlyUploadLimit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "更新角色策略失败: "+err.Error())
		return
	}
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.policy.update", "role_policy", role, req, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) AdminModerationQueue(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	rows, err := s.Pool.Query(r.Context(), assetSelectSQL+`
		WHERE so.moderation_status = $1
		ORDER BY ua.created_at DESC LIMIT 100
	`, status)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query moderation queue failed")
		return
	}
	defer rows.Close()
	items := []*models.AssetView{}
	for rows.Next() {
		if a, err := scanAsset(rows); err == nil {
			s.populateAssetURLs(a)
			items = append(items, a)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// AdminModerationAction approves or blocks an object; blocking bans the SHA-256 globally, deletes the physical blob, and enqueues Cloudflare CDN purge via Asynq.
func (s *Server) AdminModerationAction(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	objID, _ := strconv.ParseInt(chi.URLParam(r, "objectId"), 10, 64)
	var req struct {
		Action string `json:"action"` // pass, block
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	var engine, key, shaHex string
	var blobDeleted bool
	var refCount int
	if err := s.Pool.QueryRow(r.Context(), `SELECT storage_engine, object_key, sha256, blob_deleted, ref_count FROM storage_objects WHERE id = $1`, objID).Scan(&engine, &key, &shaHex, &blobDeleted, &refCount); err != nil {
		writeErr(w, http.StatusNotFound, "object not found")
		return
	}

	// Only the two documented actions exist; anything else (typo, empty
	// string) must never fall through to the destructive block branch.
	if req.Action != "pass" && req.Action != "block" {
		writeErr(w, http.StatusBadRequest, "invalid action: must be pass or block")
		return
	}

	if req.Action == "pass" {
		// A blocked image's blob is already deleted: marking it "passed"
		// would resurrect a broken asset (/raw 404s forever) and the SHA
		// could never be re-uploaded. Refuse instead of lying.
		if blobDeleted {
			writeErr(w, http.StatusConflict, "该图片的原始文件已被删除，无法恢复为通过；请让用户重新上传")
			return
		}
		_, _ = s.Pool.Exec(r.Context(), `UPDATE storage_objects SET moderation_status = 'passed', moderation_reason = '', updated_at = NOW() WHERE id = $1`, objID)
	} else {
		// The blob is shared by every asset with this SHA-256. Deleting it
		// while ref_count > 1 destroys all of them; only delete the
		// physical blob when this is the last reference, and only then
		// mark blob_deleted (a surviving blob must stay re-servable if
		// another asset is later unblocked).
		blobDeletedNow := false
		if refCount <= 1 {
			if drv, err := s.Router.GetDriver(engine); err == nil {
				_ = drv.Delete(r.Context(), key)
				blobDeletedNow = true
			}
		}
		_, _ = s.Pool.Exec(r.Context(), `UPDATE storage_objects SET moderation_status = 'blocked', moderation_reason = $1, blob_deleted = $2, updated_at = NOW() WHERE id = $3`, req.Reason, blobDeletedNow, objID)
		if s.Worker != nil {
			s.Worker.RevokeObject(r.Context(), objID)
		}
	}

	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.moderation."+req.Action, "storage_object", fmt.Sprint(objID),
		map[string]any{"sha256": shaHex, "reason": req.Reason}, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) AdminListInvites(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Pool.Query(r.Context(), `
		SELECT id, code, role, max_uses, used_count, expires_at, created_at
		FROM invite_codes ORDER BY created_at DESC LIMIT 100
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query invites failed")
		return
	}
	defer rows.Close()
	list := []models.InviteCode{}
	for rows.Next() {
		var c models.InviteCode
		if rows.Scan(&c.ID, &c.Code, &c.Role, &c.MaxUses, &c.UsedCount, &c.ExpiresAt, &c.CreatedAt) == nil {
			list = append(list, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": list})
}

func (s *Server) AdminCreateInvites(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	var req struct {
		Count      int    `json:"count"`
		Role       string `json:"role"`
		MaxUses    int    `json:"max_uses"`
		ExpireDays int    `json:"expire_days"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Count <= 0 || req.Count > 50 {
		req.Count = 5
	}
	if req.MaxUses <= 0 {
		req.MaxUses = 1
	}
	if req.Role == "" {
		req.Role = "user"
	}
	// The role string is stored and later assigned verbatim at registration:
	// an unchecked value here (e.g. "admin" or a typo) mints invite codes
	// that create privileged or broken accounts.
	if req.Role != "user" && req.Role != "admin" {
		writeErr(w, http.StatusBadRequest, "role 仅支持 user 或 admin")
		return
	}
	var exp *time.Time
	if req.ExpireDays > 0 {
		t := time.Now().Add(time.Duration(req.ExpireDays) * 24 * time.Hour)
		exp = &t
	}
	created := []string{}
	for i := 0; i < req.Count; i++ {
		code := "LUM-" + strings.ToUpper(randomCode(8))
		if _, err := s.Pool.Exec(r.Context(), `
			INSERT INTO invite_codes (code, role, max_uses, created_by, expires_at)
			VALUES ($1,$2,$3,$4,$5)
		`, code, req.Role, req.MaxUses, p.UserID, exp); err == nil {
			created = append(created, code)
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"codes": created})
}

func (s *Server) AdminGetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"general":          s.getSiteSetting(r.Context(), "general"),
		"security":         s.getSiteSetting(r.Context(), "security"),
		"storage":          s.Router.Status(r.Context()),
		"storage_settings": s.getSiteSetting(r.Context(), "storage"),
		"notifications":    s.publicNotificationSettings(r.Context()),
	})
}

func (s *Server) AdminSaveSetting(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	key := chi.URLParam(r, "key")
	if key != "general" && key != "security" && key != "storage" && key != "notifications" {
		writeErr(w, http.StatusBadRequest, "unknown settings group")
		return
	}
	var body map[string]any
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if key == "notifications" {
		// Holds webhook credentials: stored encrypted, audited redacted.
		s.saveNotificationSettings(w, r, body)
		return
	}
	if key == "general" {
		if value, exists := body["guest_expire_hours"]; exists {
			hours, ok := value.(float64)
			if !ok || hours < 1 || hours > maxUploadExpireHours || hours != float64(int(hours)) {
				writeErr(w, http.StatusBadRequest, "游客图片有效期需为 1–8760 小时的整数")
				return
			}
		} else {
			body["guest_expire_hours"] = guestExpiryHours(s.getSiteSetting(r.Context(), "general"))
		}
	}
	if key == "storage" {
		threshold, ok := body["smart_route_threshold_mb"].(float64)
		if !ok || threshold < 1 || threshold > 102400 || threshold != float64(int64(threshold)) {
			writeErr(w, http.StatusBadRequest, "智能分流阈值需为 1–102400 MB 的整数")
			return
		}
		// Only expose settings the runtime router actually applies.
		body = s.getSiteSetting(r.Context(), "storage")
		body["smart_route_threshold_mb"] = threshold
	}
	raw, _ := json.Marshal(body)
	if err := s.Queries.UpsertSiteSetting(r.Context(), key, raw); err != nil {
		writeErr(w, http.StatusInternalServerError, "save setting failed")
		return
	}
	if key == "storage" {
		s.Router.ApplySettings(body)
	}
	db.WriteAudit(r.Context(), s.Pool, &p.UserID, p.Username, "admin.settings.update", "site_settings", key, body, middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) AdminAuditLogs(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Pool.Query(r.Context(), `
		SELECT id, user_id, username, action, target_type, target_id, detail, ip_address, created_at
		FROM audit_logs ORDER BY created_at DESC LIMIT 100
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query logs failed")
		return
	}
	defer rows.Close()
	logs := []models.AuditLog{}
	for rows.Next() {
		var l models.AuditLog
		if rows.Scan(&l.ID, &l.UserID, &l.Username, &l.Action, &l.TargetType, &l.TargetID, &l.Detail, &l.IPAddress, &l.CreatedAt) == nil {
			logs = append(logs, l)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) AdminRunGC(w http.ResponseWriter, r *http.Request) {
	res := s.Worker.RunOnce(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"gc_result": res})
}

func (s *Server) AdminTestWebhook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider       string `json:"provider"`
		WebhookURL     string `json:"webhook_url"`
		WebhookSecret  string `json:"webhook_secret"`
		TelegramChatID string `json:"telegram_chat_id"`
	}
	_ = decodeJSON(r, &req)
	targetURL := strings.TrimSpace(req.WebhookURL)
	if targetURL == "" {
		nm, err := s.loadNotificationSettings(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, loadErrMessage(err, "读取推送配置失败"))
			return
		}
		if nm.WebhookURL != "" {
			targetURL = nm.WebhookURL
		}
		if req.Provider == "" {
			req.Provider = nm.Provider
		}
		if req.TelegramChatID == "" {
			req.TelegramChatID = nm.TelegramChatID
		}
	}
	if targetURL == "" && s.Cfg != nil {
		targetURL = s.Cfg.UploadWebhookURL
	}
	if targetURL == "" {
		writeErr(w, http.StatusBadRequest, "请先填写推送 Webhook 地址")
		return
	}
	parsedURL, err := url.Parse(targetURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		writeErr(w, http.StatusBadRequest, "推送地址必须为有效的 http(s) URL")
		return
	}
	raw, _ := json.Marshal(worker.WebhookPayload{
		Event:     "test.ping",
		ShortCode: "demo",
		DirectURL: s.Cfg.AppPublicURL,
		Filename:  "lumina-test.webp",
		SizeBytes: 1024,
	})
	body := worker.FormatNotificationBody(targetURL, req.Provider, req.TelegramChatID, raw)
	httpReq, err := http.NewRequestWithContext(r.Context(), http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := SafeHTTPClient(10 * time.Second).Do(httpReq)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "推送失败: "+err.Error())
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("目标平台返回 HTTP %d", resp.StatusCode))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": resp.StatusCode})
}
