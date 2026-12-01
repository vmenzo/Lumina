package lifecycle_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/internal/lifecycle"
	"lumina-imagehost/internal/testutil"
)

type fixture struct {
	pool          *pgxpool.Pool
	alice, bob    int64
	shared, solo  int64
	aliceAssetIDs []int64
}

// setup: object "shared" (100 B) is referenced by two alice assets and one
// bob asset; object "solo" (40 B) by one alice asset. Usage matches.
func setup(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	f := &fixture{pool: testutil.Database(t, true)}
	q := func(sql string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := f.pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	f.alice = q(`INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('alice','a@example.test','x',240) RETURNING id`)
	f.bob = q(`INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('bob','b@example.test','x',100) RETURNING id`)
	f.shared = q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','s.png','image/png',100,3) RETURNING id`, strings.Repeat("a", 64))
	f.solo = q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','o.png','image/png',40,1) RETURNING id`, strings.Repeat("b", 64))
	for i, obj := range []int64{f.shared, f.shared, f.solo} {
		f.aliceAssetIDs = append(f.aliceAssetIDs, q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name,deleted_at) VALUES($1,$2,$3,'x.png',NOW()) RETURNING id`, fmt.Sprintf("alice%d", i), f.alice, obj))
	}
	q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('bob0',$1,$2,'x.png') RETURNING id`, f.bob, f.shared)
	return f
}

func (f *fixture) state(t *testing.T) (aliceUsed, bobUsed int64, sharedRefs, soloRefs, assets int) {
	t.Helper()
	err := f.pool.QueryRow(context.Background(), `
		SELECT (SELECT storage_used_bytes FROM users WHERE id=$1),
		       (SELECT storage_used_bytes FROM users WHERE id=$2),
		       (SELECT ref_count FROM storage_objects WHERE id=$3),
		       (SELECT ref_count FROM storage_objects WHERE id=$4),
		       (SELECT COUNT(*) FROM user_assets)`, f.alice, f.bob, f.shared, f.solo).
		Scan(&aliceUsed, &bobUsed, &sharedRefs, &soloRefs, &assets)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func TestPurgeAssetsKeepsCountersConsistent(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	// A restored asset no longer matches the predicate and must survive.
	if _, err := f.pool.Exec(ctx, `UPDATE user_assets SET deleted_at=NULL WHERE id=$1`, f.aliceAssetIDs[0]); err != nil {
		t.Fatal(err)
	}
	purged, err := lifecycle.PurgeAssets(ctx, f.pool, `ua.user_id = $1 AND ua.deleted_at IS NOT NULL`, f.alice)
	if err != nil {
		t.Fatal(err)
	}
	if len(purged) != 2 {
		t.Fatalf("purged %d assets, want 2", len(purged))
	}
	aliceUsed, bobUsed, sharedRefs, soloRefs, assets := f.state(t)
	if aliceUsed != 100 || bobUsed != 100 || sharedRefs != 2 || soloRefs != 0 || assets != 2 {
		t.Fatalf("got alice=%d bob=%d shared=%d solo=%d assets=%d", aliceUsed, bobUsed, sharedRefs, soloRefs, assets)
	}
	again, err := lifecycle.PurgeAssets(ctx, f.pool, `ua.user_id = $1 AND ua.deleted_at IS NOT NULL`, f.alice)
	if err != nil || len(again) != 0 {
		t.Fatalf("second purge: %v %v", again, err)
	}
}

func TestPurgeAssetsRollsBackOnFailure(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, `
		CREATE FUNCTION fail_usage() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'simulated failure'; END $$;
		CREATE TRIGGER fail_usage BEFORE UPDATE OF storage_used_bytes ON users
		FOR EACH ROW EXECUTE FUNCTION fail_usage();`); err != nil {
		t.Fatal(err)
	}
	if _, err := lifecycle.PurgeAssets(ctx, f.pool, `ua.user_id = $1 AND ua.deleted_at IS NOT NULL`, f.alice); err == nil {
		t.Fatal("purge succeeded despite failing usage update")
	}
	aliceUsed, bobUsed, sharedRefs, soloRefs, assets := f.state(t)
	if aliceUsed != 240 || bobUsed != 100 || sharedRefs != 3 || soloRefs != 1 || assets != 4 {
		t.Fatalf("partial purge survived: alice=%d bob=%d shared=%d solo=%d assets=%d", aliceUsed, bobUsed, sharedRefs, soloRefs, assets)
	}
}

func TestConcurrentPurgesDoNotDoubleCount(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var purged []lifecycle.Purged
			var err error
			if i%2 == 0 {
				purged, err = lifecycle.PurgeAssets(ctx, f.pool, `ua.user_id = $1 AND ua.deleted_at IS NOT NULL`, f.alice)
			} else {
				purged, err = lifecycle.PurgeAssets(ctx, f.pool, `ua.id = ANY($1)`, f.aliceAssetIDs)
			}
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			total += len(purged)
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	aliceUsed, bobUsed, sharedRefs, soloRefs, assets := f.state(t)
	if total != 3 || aliceUsed != 0 || bobUsed != 100 || sharedRefs != 1 || soloRefs != 0 || assets != 1 {
		t.Fatalf("total=%d alice=%d bob=%d shared=%d solo=%d assets=%d", total, aliceUsed, bobUsed, sharedRefs, soloRefs, assets)
	}
}
