package storage

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// MigrateObject serializes changes to a shared CAS object, commits its new
// location before removing the source, and checks the target's upload policy.
func (r *Router) MigrateObject(ctx context.Context, pool *pgxpool.Pool, objectID int64, target string, allowed []string) error {
	if target == "" || target == "auto" || target == "smart" {
		return errors.New("请选择明确的迁移目标")
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	// Hold a session lock through source cleanup, after the row transaction
	// commits, so a reverse migration cannot race with deletion of its target.
	if _, err = conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, -objectID); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(cleanup, `SELECT pg_advisory_unlock($1)`, -objectID); err != nil {
			_ = conn.Conn().Close(cleanup)
		}
	}()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Keep bucket identity stable during the copy. Administrative changes use
	// a conflicting table lock before checking references, so their checks see
	// the committed destination instead of an in-flight migration.
	if _, err = tx.Exec(ctx, `LOCK TABLE storage_profiles IN SHARE MODE`); err != nil {
		return err
	}
	r.reloadProfiles(ctx, tx)
	var source, key, mimeType string
	var size int64
	if err = tx.QueryRow(ctx, `SELECT storage_engine,object_key,mime_type,size_bytes FROM storage_objects WHERE id=$1 FOR UPDATE`, objectID).Scan(&source, &key, &mimeType, &size); err != nil {
		return err
	}
	dst, err := r.ResolveEngine(target, allowed, size)
	if err != nil {
		return err
	}
	if source == dst.Name() {
		return nil
	}
	src, err := r.GetDriver(source)
	if err != nil {
		return err
	}
	sameLocation := sameStorageLocation(src, dst)
	if !sameLocation {
		if err = r.Migrate(ctx, key, source, dst.Name(), mimeType); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE storage_objects SET storage_engine=$1,updated_at=NOW() WHERE id=$2`, dst.Name(), objectID); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if !sameLocation {
		_ = src.Delete(ctx, key)
	}
	return nil
}

// Two profiles can identify the same bucket with different credentials/names.
// Changing the logical profile must not delete the object they both reference.
func sameStorageLocation(source, target Driver) bool {
	src, srcOK := source.(*R2Driver)
	dst, dstOK := target.(*R2Driver)
	return srcOK && dstOK && src.bucket == dst.bucket && src.endpoint == dst.endpoint
}
