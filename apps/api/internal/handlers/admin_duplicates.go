// Duplicate-image cleanup (admin): find user_assets rows that share one
// storage_objects row (SHA-256 is UNIQUE on storage_objects, so a duplicate
// group is one object referenced by several assets, possibly across users)
// and purge every copy except the earliest live one.
//
// Deletion reuses lifecycle.PurgeAssetsTx exactly like AdminDeleteUser and
// DeleteAsset?permanent=true: the asset rows go away, storage_objects
// ref_count drops by one per purged row and each owner's
// users.storage_used_bytes is released. Physical blobs are never deleted
// here; after commit, deleteOrphanObjects mirrors the worker GC's
// collectGarbageObject (recheck under the object row lock, blocked objects
// keep their row with blob_deleted set so the SHA-256 stays banned, other
// objects lose the row). Leftovers are retried by the worker's GC sweep.
//
// Group rules (see findDuplicateGroups):
//   - a group exists when an object has >= 2 live assets
//     (deleted_at IS NULL); trashed copies alone never form a group.
//   - keep = earliest live asset (created_at ASC, id ASC as tiebreak).
//   - every other asset of the object is a delete candidate, including
//     trashed copies: permanent delete already purges trashed assets
//     (EmptyTrash / DeleteAsset?permanent=true), so they are removed
//     here the same way instead of lingering in the trash.
//   - blocked objects are included like any other group: purging the
//     extras only lowers ref_count, the kept copy keeps ref_count >= 1,
//     so the blob (already deleted when blocked) is untouched and the
//     kept copy stays blocked/unservable. Banning the whole SHA is the
//     moderation queue's job, not this cleanup's.
//   - scan and purge run in one transaction for the real cleanup, so a
//     concurrent delete/restore cannot change which asset is kept
//     between the scan and the purge.
package handlers

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"lumina-imagehost/internal/db"
	"lumina-imagehost/internal/lifecycle"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/models"
)

// maxDuplicateGroups bounds one scan/cleanup pass; re-scan to continue.
const maxDuplicateGroups = 200

type duplicateAssetItem struct {
	AssetID      int64     `json:"asset_id"`
	ShortCode    string    `json:"short_code"`
	UserID       *int64    `json:"user_id"`
	Username     string    `json:"username"`
	OriginalName string    `json:"original_name"`
	Visibility   string    `json:"visibility"`
	CreatedAt    time.Time `json:"created_at"`
	InTrash      bool      `json:"in_trash"`
	Keep         bool      `json:"keep"`
	ThumbURL     string    `json:"thumb_url"`
	DirectURL    string    `json:"direct_url"`
}

type duplicateGroupItem struct {
	ObjectID         int64                `json:"object_id"`
	SHA256           string               `json:"sha256"`
	SizeBytes        int64                `json:"size_bytes"`
	MimeType         string               `json:"mime_type"`
	ModerationStatus string               `json:"moderation_status"`
	RefCount         int                  `json:"ref_count"`
	KeepAssetID      int64                `json:"keep_asset_id"`
	Assets           []duplicateAssetItem `json:"assets"`
	DeleteCount      int                  `json:"delete_count"`
	ReclaimableBytes int64                `json:"reclaimable_bytes"`
}

type duplicateScanResult struct {
	Groups                []duplicateGroupItem `json:"groups"`
	TotalGroups           int                  `json:"total_groups"`
	TotalExtraAssets      int                  `json:"total_extra_assets"`
	TotalReclaimableBytes int64                `json:"total_reclaimable_bytes"`
}

// duplicateQuerier is satisfied by *pgxpool.Pool (scan) and pgx.Tx
// (cleanup, where scan + purge must be atomic).
type duplicateQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *Server) findDuplicateGroups(ctx context.Context, q duplicateQuerier) (*duplicateScanResult, error) {
	rows, err := q.Query(ctx, `
		SELECT so.id, so.sha256, so.size_bytes, so.mime_type, so.moderation_status, so.ref_count
		FROM storage_objects so
		JOIN user_assets ua ON ua.object_id = so.id AND ua.deleted_at IS NULL
		GROUP BY so.id
		HAVING COUNT(*) > 1
		ORDER BY COUNT(*) DESC, so.created_at ASC
		LIMIT $1
	`, maxDuplicateGroups)
	if err != nil {
		return nil, err
	}
	type groupRow struct {
		objectID, sizeBytes          int64
		sha256, mimeType, moderation string
		refCount                     int
	}
	var groupRows []groupRow
	for rows.Next() {
		var g groupRow
		if err := rows.Scan(&g.objectID, &g.sha256, &g.sizeBytes, &g.mimeType, &g.moderation, &g.refCount); err != nil {
			rows.Close()
			return nil, err
		}
		groupRows = append(groupRows, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	result := &duplicateScanResult{Groups: []duplicateGroupItem{}}
	for _, g := range groupRows {
		mrows, err := q.Query(ctx, `
			SELECT ua.id, ua.short_code, ua.user_id, COALESCE(u.username, '游客'),
			       ua.original_name, ua.visibility, ua.created_at, ua.deleted_at, ua.expires_at,
			       so.storage_engine, so.object_key, so.mime_type
			FROM user_assets ua
			JOIN storage_objects so ON so.id = ua.object_id
			LEFT JOIN users u ON u.id = ua.user_id
			WHERE ua.object_id = $1
			ORDER BY ua.created_at ASC, ua.id ASC
		`, g.objectID)
		if err != nil {
			return nil, err
		}
		group := duplicateGroupItem{
			ObjectID: g.objectID, SHA256: g.sha256, SizeBytes: g.sizeBytes,
			MimeType: g.mimeType, ModerationStatus: g.moderation, RefCount: g.refCount,
			Assets: []duplicateAssetItem{},
		}
		keepSet := false
		for mrows.Next() {
			var a duplicateAssetItem
			var deletedAt *time.Time
			var engine, objectKey, mimeType string
			var expiresAt *time.Time
			if err := mrows.Scan(&a.AssetID, &a.ShortCode, &a.UserID, &a.Username,
				&a.OriginalName, &a.Visibility, &a.CreatedAt, &deletedAt, &expiresAt,
				&engine, &objectKey, &mimeType); err != nil {
				mrows.Close()
				return nil, err
			}
			a.InTrash = deletedAt != nil
			// Keep the earliest live asset; a trashed copy is never kept,
			// even if it predates every live copy.
			if !a.InTrash && !keepSet {
				a.Keep = true
				keepSet = true
				group.KeepAssetID = a.AssetID
			}
			if s.Router != nil && s.Cfg != nil {
				view := &models.AssetView{
					ShortCode: a.ShortCode, Visibility: a.Visibility,
					ExpiresAt: expiresAt, ModerationStatus: g.moderation,
					StorageEngine: engine, ObjectKey: objectKey,
				}
				s.populateAssetURLs(view)
				a.ThumbURL = view.ThumbURL
				a.DirectURL = view.DirectURL
			}
			group.Assets = append(group.Assets, a)
		}
		mrows.Close()
		if err := mrows.Err(); err != nil {
			return nil, err
		}
		if !keepSet {
			// Cannot happen: the group exists because it has >= 2 live
			// assets, so a keep was always found. Skip defensively
			// rather than purging a group with no survivor.
			continue
		}
		group.DeleteCount = len(group.Assets) - 1
		group.ReclaimableBytes = int64(group.DeleteCount) * g.sizeBytes
		result.Groups = append(result.Groups, group)
		result.TotalExtraAssets += group.DeleteCount
		result.TotalReclaimableBytes += group.ReclaimableBytes
	}
	result.TotalGroups = len(result.Groups)
	return result, nil
}

func (s *Server) AdminListDuplicates(w http.ResponseWriter, r *http.Request) {
	result, err := s.findDuplicateGroups(r.Context(), s.Pool)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "扫描重复图片失败")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// AdminCleanupDuplicates previews (dry_run, the default) or executes the
// duplicate purge. The request body is only a dry_run flag: the groups
// are always recomputed from the database, never trusted from the client,
// so a run is idempotent and a second run finds nothing left to do.
func (s *Server) AdminCleanupDuplicates(w http.ResponseWriter, r *http.Request) {
	p := middleware.PrincipalFromCtx(r.Context())
	if p == nil {
		writeErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var req struct {
		DryRun *bool `json:"dry_run"`
	}
	_ = decodeJSON(r, &req)
	dryRun := true
	if req.DryRun != nil {
		dryRun = *req.DryRun
	}
	ctx := r.Context()

	if dryRun {
		result, err := s.findDuplicateGroups(ctx, s.Pool)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "扫描重复图片失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"dry_run": true, "groups": result.Groups,
			"total_groups": result.TotalGroups, "total_extra_assets": result.TotalExtraAssets,
			"total_reclaimable_bytes": result.TotalReclaimableBytes,
			"deleted_assets":          0, "freed_bytes": 0, "orphan_objects_deleted": 0,
		})
		return
	}

	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "清理重复图片失败")
		return
	}
	defer tx.Rollback(ctx)
	result, err := s.findDuplicateGroups(ctx, tx)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "扫描重复图片失败")
		return
	}
	var extraIDs []int64
	for _, g := range result.Groups {
		for _, a := range g.Assets {
			if !a.Keep {
				extraIDs = append(extraIDs, a.AssetID)
			}
		}
	}
	if len(extraIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"dry_run": false, "groups": result.Groups,
			"total_groups": result.TotalGroups, "total_extra_assets": result.TotalExtraAssets,
			"total_reclaimable_bytes": result.TotalReclaimableBytes,
			"deleted_assets":          0, "freed_bytes": 0, "orphan_objects_deleted": 0,
		})
		return
	}
	purged, err := lifecycle.PurgeAssetsTx(ctx, tx, `ua.id = ANY($1)`, extraIDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "清理重复图片失败: "+err.Error())
		return
	}
	if err := tx.Commit(ctx); err != nil {
		writeErr(w, http.StatusInternalServerError, "清理重复图片失败")
		return
	}

	// Post-commit, best-effort only (same as AdminDeleteUser): CDN purge
	// and orphan-blob removal. A kept copy keeps ref_count >= 1, so
	// orphan cleanup normally finds nothing; it only matters if
	// ref_count was already inconsistent, and then its NOT EXISTS
	// recheck keeps the surviving asset's blob safe.
	s.revoke(purgedRefs(purged)...)
	orphanDeleted := s.deleteOrphanObjects(ctx, purged)
	var freedBytes int64
	for _, a := range purged {
		freedBytes += a.SizeBytes
	}
	db.WriteAudit(ctx, s.Pool, &p.UserID, p.Username, "admin.duplicates.cleanup", "duplicate_group", "",
		map[string]any{"groups": result.TotalGroups, "deleted_assets": len(purged), "freed_bytes": freedBytes, "orphan_objects_deleted": orphanDeleted},
		middleware.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"dry_run": false, "groups": result.Groups,
		"total_groups": result.TotalGroups, "total_extra_assets": result.TotalExtraAssets,
		"total_reclaimable_bytes": result.TotalReclaimableBytes,
		"deleted_assets":          len(purged), "freed_bytes": freedBytes, "orphan_objects_deleted": orphanDeleted,
	})
}
