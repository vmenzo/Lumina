package handlers

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestSwapAssetObjectIsAtomic(t *testing.T) {
	s, p := securityServer(t)
	ctx := context.Background()
	q := func(sql string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := s.Pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE users SET storage_used_bytes=100, storage_quota_override=1000 WHERE id=$1`, p.UserID); err != nil {
		t.Fatal(err)
	}
	oldObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','old.png','image/png',100,1) RETURNING id`, strings.Repeat("1", 64))
	newObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes) VALUES($1,'local','new.png','image/png',300) RETURNING id`, strings.Repeat("2", 64))
	huge := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes) VALUES($1,'local','huge.png','image/png',5000) RETURNING id`, strings.Repeat("3", 64))
	blocked := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,moderation_status) VALUES($1,'local','bad.png','image/png',10,'blocked') RETURNING id`, strings.Repeat("4", 64))
	asset := q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('swap1',$1,$2,'a.png') RETURNING id`, p.UserID, oldObj)

	check := func(wantObj int64, used int64, oldRefs, newRefs int) {
		t.Helper()
		var obj, gotUsed int64
		var o, n int
		if err := s.Pool.QueryRow(ctx, `SELECT (SELECT object_id FROM user_assets WHERE id=$1),(SELECT storage_used_bytes FROM users WHERE id=$2),(SELECT ref_count FROM storage_objects WHERE id=$3),(SELECT ref_count FROM storage_objects WHERE id=$4)`, asset, p.UserID, oldObj, newObj).Scan(&obj, &gotUsed, &o, &n); err != nil {
			t.Fatal(err)
		}
		if obj != wantObj || gotUsed != used || o != oldRefs || n != newRefs {
			t.Fatalf("object=%d used=%d old=%d new=%d", obj, gotUsed, o, n)
		}
	}

	if _, status, err := s.swapAssetObject(ctx, asset, &p.UserID, huge); err == nil || status != http.StatusInsufficientStorage {
		t.Fatalf("over-quota swap: %d %v", status, err)
	}
	if _, status, err := s.swapAssetObject(ctx, asset, &p.UserID, blocked); err == nil || status != http.StatusConflict {
		t.Fatalf("blocked swap: %d %v", status, err)
	}
	check(oldObj, 100, 1, 0)

	swapped, _, err := s.swapAssetObject(ctx, asset, &p.UserID, newObj)
	if err != nil || !swapped {
		t.Fatalf("swap: %v %v", swapped, err)
	}
	check(newObj, 300, 0, 1)

	swapped, _, err = s.swapAssetObject(ctx, asset, &p.UserID, newObj)
	if err != nil || swapped {
		t.Fatalf("no-op swap changed state: %v %v", swapped, err)
	}
	check(newObj, 300, 0, 1)
}
