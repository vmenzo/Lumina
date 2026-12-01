package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/testutil"
)

func duplicatesCall(t *testing.T, s *Server, p *middleware.AuthPrincipal, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	ctx := context.WithValue(r.Context(), middleware.UserCtxKey, p)
	w := httptest.NewRecorder()
	switch method {
	case http.MethodGet:
		s.AdminListDuplicates(w, r.WithContext(ctx))
	case http.MethodPost:
		s.AdminCleanupDuplicates(w, r.WithContext(ctx))
	default:
		t.Fatalf("unsupported method %s", method)
	}
	return w
}

func TestAdminDuplicatesScanAndCleanup(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	q := func(sql string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	check := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	adminID := q(`INSERT INTO users(username,email,password_hash,role) VALUES('boss','boss@example.test','x','admin') RETURNING id`)
	u1 := q(`INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('u1','u1@example.test','x',200) RETURNING id`)
	u2 := q(`INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('u2','u2@example.test','x',100) RETURNING id`)

	// Shared blob: 2 live assets (u1 earliest, u2 later) + 1 trashed u1 copy.
	sharedObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','blobs/sh/ared.png','image/png',100,3) RETURNING id`, strings.Repeat("6", 64))
	keepID := q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name,created_at) VALUES('keep1',$1,$2,'shared.png',NOW()-INTERVAL '2 days') RETURNING id`, u1, sharedObj)
	dupID := q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name,created_at) VALUES('dup1',$1,$2,'shared.png',NOW()-INTERVAL '1 day') RETURNING id`, u2, sharedObj)
	trashID := q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name,created_at,deleted_at) VALUES('tr1',$1,$2,'shared.png',NOW(),NOW()) RETURNING id`, u1, sharedObj)
	// Solo blob: never a group.
	soloObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','blobs/so/lo.png','image/png',100,1) RETURNING id`, strings.Repeat("5", 64))
	exec(`INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('solo1',$1,$2,'solo.png')`, u1, soloObj)
	// One live + one trashed copy: no group (groups need >= 2 live assets).
	halfObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','blobs/ha/lf.png','image/png',100,2) RETURNING id`, strings.Repeat("4", 64))
	exec(`INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('half1',$1,$2,'half.png')`, u1, halfObj)
	exec(`INSERT INTO user_assets(short_code,user_id,object_id,original_name,deleted_at) VALUES('half2',$1,$2,'half.png',NOW())`, u2, halfObj)

	cfg := &config.Config{AppPublicURL: "https://img.example.test", LocalEnabled: true, LocalStoragePath: t.TempDir()}
	router, err := storage.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Pool: pool, Cfg: cfg, Router: router}
	admin := &middleware.AuthPrincipal{UserID: adminID, Username: "boss", Role: "admin"}

	var scan struct {
		Groups []struct {
			ObjectID         int64  `json:"object_id"`
			SHA256           string `json:"sha256"`
			KeepAssetID      int64  `json:"keep_asset_id"`
			DeleteCount      int    `json:"delete_count"`
			ReclaimableBytes int64  `json:"reclaimable_bytes"`
			Assets           []struct {
				AssetID  int64  `json:"asset_id"`
				Keep     bool   `json:"keep"`
				InTrash  bool   `json:"in_trash"`
				Username string `json:"username"`
			} `json:"assets"`
		} `json:"groups"`
		TotalGroups           int   `json:"total_groups"`
		TotalExtraAssets      int   `json:"total_extra_assets"`
		TotalReclaimableBytes int64 `json:"total_reclaimable_bytes"`
	}
	w := duplicatesCall(t, s, admin, http.MethodGet, "/duplicates", "")
	if w.Code != http.StatusOK {
		t.Fatalf("scan: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &scan); err != nil {
		t.Fatal(err)
	}
	if scan.TotalGroups != 1 || len(scan.Groups) != 1 {
		t.Fatalf("scan groups: %+v", scan)
	}
	g := scan.Groups[0]
	if g.ObjectID != sharedObj || g.KeepAssetID != keepID || g.DeleteCount != 2 || g.ReclaimableBytes != 200 {
		t.Fatalf("unexpected group: %+v (keep %d)", g, keepID)
	}
	if len(g.Assets) != 3 {
		t.Fatalf("group assets: %d, want 3 (live + trashed)", len(g.Assets))
	}
	kept := 0
	for _, a := range g.Assets {
		if a.Keep {
			kept++
			if a.AssetID != keepID {
				t.Fatalf("kept asset %d, want earliest %d", a.AssetID, keepID)
			}
		}
		if a.AssetID == trashID && !a.InTrash {
			t.Fatalf("trashed copy not flagged in_trash")
		}
	}
	if kept != 1 {
		t.Fatalf("kept count %d, want 1", kept)
	}
	if scan.TotalExtraAssets != 2 || scan.TotalReclaimableBytes != 200 {
		t.Fatalf("scan totals: %+v", scan)
	}

	// Dry-run must not delete anything.
	w = duplicatesCall(t, s, admin, http.MethodPost, "/duplicates/cleanup", `{"dry_run":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("dry-run: %d %s", w.Code, w.Body.String())
	}
	var dry struct {
		DryRun        bool `json:"dry_run"`
		DeletedAssets int  `json:"deleted_assets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || dry.DeletedAssets != 0 {
		t.Fatalf("dry-run result: %+v", dry)
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE object_id=$1`, sharedObj); got != 3 {
		t.Fatalf("dry-run deleted rows: %d left", got)
	}

	// Real cleanup: earliest live copy survives, the other live copy and
	// the trashed copy are purged, ref_count and quotas drop accordingly.
	w = duplicatesCall(t, s, admin, http.MethodPost, "/duplicates/cleanup", `{"dry_run":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("cleanup: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		DryRun               bool  `json:"dry_run"`
		DeletedAssets        int   `json:"deleted_assets"`
		FreedBytes           int64 `json:"freed_bytes"`
		OrphanObjectsDeleted int   `json:"orphan_objects_deleted"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.DryRun || res.DeletedAssets != 2 || res.FreedBytes != 200 {
		t.Fatalf("cleanup result: %+v", res)
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE id=$1`, keepID); got != 1 {
		t.Fatalf("kept asset was deleted")
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE id IN ($1,$2)`, dupID, trashID); got != 0 {
		t.Fatalf("duplicate copies survived: %d", got)
	}
	if got := check(`SELECT ref_count FROM storage_objects WHERE id=$1`, sharedObj); got != 1 {
		t.Fatalf("shared object ref_count=%d, want 1", got)
	}
	if got := check(`SELECT storage_used_bytes FROM users WHERE id=$1`, u1); got != 100 {
		t.Fatalf("u1 storage_used_bytes=%d, want 100 (kept copy only)", got)
	}
	if got := check(`SELECT storage_used_bytes FROM users WHERE id=$1`, u2); got != 0 {
		t.Fatalf("u2 storage_used_bytes=%d, want 0", got)
	}
	// Untouched assets: solo and half groups are intact.
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE object_id=$1`, soloObj); got != 1 {
		t.Fatalf("solo asset touched")
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE object_id=$1`, halfObj); got != 2 {
		t.Fatalf("half-duplicate group touched: %d", got)
	}
	// The cleanup is audited.
	if got := check(`SELECT COUNT(*) FROM audit_logs WHERE action='admin.duplicates.cleanup' AND user_id=$1`, adminID); got != 1 {
		t.Fatalf("audit row missing")
	}

	// Second run is a no-op.
	w = duplicatesCall(t, s, admin, http.MethodPost, "/duplicates/cleanup", `{"dry_run":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("second cleanup: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.DeletedAssets != 0 {
		t.Fatalf("second cleanup deleted %d", res.DeletedAssets)
	}
}

func TestAdminDuplicatesBlockedGroup(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	q := func(sql string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	check := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	adminID := q(`INSERT INTO users(username,email,password_hash,role) VALUES('boss','boss@example.test','x','admin') RETURNING id`)
	u1 := q(`INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('u1','u1@example.test','x',100) RETURNING id`)
	u2 := q(`INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('u2','u2@example.test','x',100) RETURNING id`)

	// Blocked object whose blob is already deleted: the duplicate extra
	// is purged like any other, the kept copy stays blocked and the
	// object row (with its SHA ban) survives.
	blockedObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count,moderation_status,blob_deleted) VALUES($1,'local','blobs/bl/ocked.png','image/png',100,2,'blocked',TRUE) RETURNING id`, strings.Repeat("3", 64))
	keepID := q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name,created_at) VALUES('bkeep',$1,$2,'blocked.png',NOW()-INTERVAL '1 day') RETURNING id`, u1, blockedObj)
	dupID := q(`INSERT INTO user_assets(short_code,user_id,object_id,original_name,created_at) VALUES('bdup',$1,$2,'blocked.png',NOW()) RETURNING id`, u2, blockedObj)

	cfg := &config.Config{AppPublicURL: "https://img.example.test", LocalEnabled: true, LocalStoragePath: t.TempDir()}
	router, err := storage.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Pool: pool, Cfg: cfg, Router: router}
	admin := &middleware.AuthPrincipal{UserID: adminID, Username: "boss", Role: "admin"}

	w := duplicatesCall(t, s, admin, http.MethodPost, "/duplicates/cleanup", `{"dry_run":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("cleanup: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		DeletedAssets int `json:"deleted_assets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.DeletedAssets != 1 {
		t.Fatalf("cleanup deleted %d, want 1", res.DeletedAssets)
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE id=$1`, keepID); got != 1 {
		t.Fatalf("kept blocked asset was deleted")
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE id=$1`, dupID); got != 0 {
		t.Fatalf("blocked duplicate survived")
	}
	var status string
	var blobDeleted bool
	if err := pool.QueryRow(ctx, `SELECT moderation_status, blob_deleted FROM storage_objects WHERE id=$1`, blockedObj).Scan(&status, &blobDeleted); err != nil {
		t.Fatal(err)
	}
	if status != "blocked" || !blobDeleted {
		t.Fatalf("blocked object row changed: status=%s blob_deleted=%v", status, blobDeleted)
	}
	if got := check(`SELECT ref_count FROM storage_objects WHERE id=$1`, blockedObj); got != 1 {
		t.Fatalf("blocked object ref_count=%d, want 1", got)
	}
}
