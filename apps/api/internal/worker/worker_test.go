package worker

import (
	"context"
	"strings"
	"testing"

	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/testutil"
)

func TestGarbageCollectorRechecksReferencesAndMissingStorage(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	router, err := storage.NewRouter(ctx, &config.Config{LocalEnabled: true, LocalStoragePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	w := &BackgroundWorker{pool: pool, router: router}
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,updated_at) VALUES($1,'local','gc.png','image/png',4,NOW()-INTERVAL '2 minutes') RETURNING id`, strings.Repeat("a", 64)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	driver, _ := router.GetDriver("local")
	if err := driver.Put(ctx, "gc.png", strings.NewReader("data"), 4, "image/png"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO user_assets(short_code,object_id,original_name) VALUES('live-image',$1,'gc.png')`, id); err != nil {
		t.Fatal(err)
	}
	if w.collectGarbageObject(ctx, id) {
		t.Fatal("stale ref_count deleted a referenced object")
	}
	if exists, _, err := driver.Exists(ctx, "gc.png"); err != nil || !exists {
		t.Fatal("live blob disappeared")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM user_assets WHERE object_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, -id); err != nil {
		t.Fatal(err)
	}
	if w.collectGarbageObject(ctx, id) {
		t.Fatal("GC raced an object migration")
	}
	_ = tx.Rollback(ctx)
	if _, err := pool.Exec(ctx, `UPDATE storage_objects SET storage_engine='missing-profile' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if w.collectGarbageObject(ctx, id) {
		t.Fatal("unavailable driver discarded object metadata")
	}
	if _, err := pool.Exec(ctx, `UPDATE storage_objects SET storage_engine='local' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if !w.collectGarbageObject(ctx, id) {
		t.Fatal("unreferenced blob wasn't collected")
	}
	if exists, _, err := driver.Exists(ctx, "gc.png"); err != nil || exists {
		t.Fatal("orphan blob survived collection")
	}
}

func TestRunOncePurgesExpiredAndOldTrashAtomically(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	router, err := storage.NewRouter(ctx, &config.Config{LocalEnabled: true, LocalStoragePath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	w := &BackgroundWorker{pool: pool, router: router, cfg: &config.Config{}}
	var uid, obj int64
	if err := pool.QueryRow(ctx, `INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('u','u@example.test','x',30) RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','e.png','image/png',10,3) RETURNING id`, strings.Repeat("e", 64)).Scan(&obj); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO user_assets(short_code,user_id,object_id,original_name,expires_at,deleted_at) VALUES
			('expired',$1,$2,'a.png',NOW()-INTERVAL '1 minute',NULL),
			('oldtrash',$1,$2,'b.png',NULL,NOW()-INTERVAL '31 days'),
			('live',$1,$2,'c.png',NOW()+INTERVAL '1 hour',NOW()-INTERVAL '1 day')`, uid, obj); err != nil {
		t.Fatal(err)
	}
	stats := w.RunOnce(ctx)
	if stats["expired_assets"] != 1 || stats["purged_trash"] != 1 {
		t.Fatalf("stats %+v", stats)
	}
	var used int64
	var refs, assets int
	if err := pool.QueryRow(ctx, `SELECT (SELECT storage_used_bytes FROM users WHERE id=$1),(SELECT ref_count FROM storage_objects WHERE id=$2),(SELECT COUNT(*) FROM user_assets)`, uid, obj).Scan(&used, &refs, &assets); err != nil {
		t.Fatal(err)
	}
	if used != 10 || refs != 1 || assets != 1 {
		t.Fatalf("used=%d refs=%d assets=%d", used, refs, assets)
	}
}

func TestPublicURLsCoverRawBucketAndImgproxy(t *testing.T) {
	cfg := &config.Config{
		CDNPublicURL: "https://cdn.example.test",
		R2PublicURL:  "https://bucket.example.test",
		ImgproxyKey:  strings.Repeat("ab", 16),
		ImgproxySalt: strings.Repeat("cd", 16),
	}
	w := &BackgroundWorker{cfg: cfg}
	urls := w.PublicURLs(AssetRef{ShortCode: "abc123", Engine: "r2", ObjectKey: "blobs/x.png"})
	want := map[string]bool{
		"https://cdn.example.test/raw/abc123":           false,
		"https://cdn.example.test/raw/abc123/watermark": false,
		"https://bucket.example.test/blobs/x.png":       false,
	}
	imgproxy := 0
	for _, u := range urls {
		if _, ok := want[u]; ok {
			want[u] = true
		} else if strings.HasPrefix(u, "https://cdn.example.test/img/") {
			imgproxy++
		}
	}
	for u, seen := range want {
		if !seen {
			t.Errorf("missing %s in %v", u, urls)
		}
	}
	if imgproxy != 3 {
		t.Errorf("want 3 imgproxy variants, got %d: %v", imgproxy, urls)
	}
	// Without a configured purger nothing is enqueued (and nothing panics).
	w.RevokeAssets(AssetRef{ShortCode: "abc123"})
	var nilWorker *BackgroundWorker
	nilWorker.RevokeAssets(AssetRef{ShortCode: "abc123"})
}
