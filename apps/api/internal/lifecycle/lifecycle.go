// Package lifecycle holds the multi-row asset state transitions that must
// keep user_assets, storage_objects.ref_count and users.storage_used_bytes
// consistent with each other.
//
// Lock order, shared with the upload path (createAssetLinkWithSession):
//
//	users rows (by id) -> user_assets rows (by id) -> storage_objects rows (by id)
//
// Blobs are never deleted here. An object whose ref_count reaches 0 is
// removed by the worker's GC sweep, which rechecks references under the
// object row lock, so a rolled-back transaction can never leave a deleted
// blob behind a live asset.
package lifecycle

import (
	"context"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Purged describes one permanently deleted asset.
type Purged struct {
	AssetID    int64
	UserID     *int64
	ObjectID   int64
	ShortCode  string
	Visibility string
	SizeBytes  int64
	Engine     string
	ObjectKey  string
}

// PurgeAssets permanently deletes the user_assets rows matching where (a
// predicate over alias ua, with args as its parameters) in one transaction,
// releasing their object references and their owners' storage usage.
// where is evaluated again after the row locks are taken, so a row that a
// concurrent request restored or changed in the meantime is skipped.
// where must be a constant SQL fragment, never user input.
func PurgeAssets(ctx context.Context, pool *pgxpool.Pool, where string, args ...any) ([]Purged, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	purged, err := PurgeAssetsTx(ctx, tx, where, args...)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return purged, nil
}

// PurgeAssetsTx is PurgeAssets inside a caller-owned transaction.
func PurgeAssetsTx(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]Purged, error) {
	if _, err := tx.Exec(ctx, `
		SELECT 1 FROM users
		WHERE id IN (SELECT ua.user_id FROM user_assets ua WHERE `+where+`)
		ORDER BY id FOR UPDATE`, args...); err != nil {
		return nil, fmt.Errorf("lock asset owners: %w", err)
	}
	rows, err := tx.Query(ctx, `
		WITH victims AS (
			SELECT ua.id FROM user_assets ua WHERE `+where+` ORDER BY ua.id FOR UPDATE
		)
		DELETE FROM user_assets d
		USING victims v, storage_objects so
		WHERE d.id = v.id AND so.id = d.object_id
		RETURNING d.id, d.user_id, d.object_id, d.short_code, d.visibility,
		          so.size_bytes, so.storage_engine, so.object_key`, args...)
	if err != nil {
		return nil, fmt.Errorf("delete assets: %w", err)
	}
	var purged []Purged
	for rows.Next() {
		var p Purged
		if err := rows.Scan(&p.AssetID, &p.UserID, &p.ObjectID, &p.ShortCode, &p.Visibility, &p.SizeBytes, &p.Engine, &p.ObjectKey); err != nil {
			rows.Close()
			return nil, err
		}
		purged = append(purged, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("delete assets: %w", err)
	}
	if len(purged) == 0 {
		return nil, nil
	}

	refs := map[int64]int32{}
	freed := map[int64]int64{}
	for _, p := range purged {
		refs[p.ObjectID]++
		if p.UserID != nil {
			freed[*p.UserID] += p.SizeBytes
		}
	}
	objIDs := make([]int64, 0, len(refs))
	for id := range refs {
		objIDs = append(objIDs, id)
	}
	sort.Slice(objIDs, func(i, j int) bool { return objIDs[i] < objIDs[j] })
	counts := make([]int32, len(objIDs))
	for i, id := range objIDs {
		counts[i] = refs[id]
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM storage_objects WHERE id = ANY($1) ORDER BY id FOR UPDATE`, objIDs); err != nil {
		return nil, fmt.Errorf("lock storage objects: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE storage_objects so
		SET ref_count = GREATEST(so.ref_count - d.n, 0), updated_at = NOW()
		FROM unnest($1::bigint[], $2::int[]) AS d(id, n)
		WHERE so.id = d.id`, objIDs, counts); err != nil {
		return nil, fmt.Errorf("release object references: %w", err)
	}

	if len(freed) > 0 {
		userIDs := make([]int64, 0, len(freed))
		bytes := make([]int64, 0, len(freed))
		for id, b := range freed {
			userIDs = append(userIDs, id)
			bytes = append(bytes, b)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE users u
			SET storage_used_bytes = GREATEST(u.storage_used_bytes - d.b, 0)
			FROM unnest($1::bigint[], $2::bigint[]) AS d(id, b)
			WHERE u.id = d.id`, userIDs, bytes); err != nil {
			return nil, fmt.Errorf("release storage usage: %w", err)
		}
	}
	return purged, nil
}
