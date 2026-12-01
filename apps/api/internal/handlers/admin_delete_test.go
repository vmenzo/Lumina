package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/testutil"
)

func deleteUserCall(t *testing.T, s *Server, p *middleware.AuthPrincipal, targetID int64) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/users/%d", targetID), nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", fmt.Sprint(targetID))
	ctx := context.WithValue(r.Context(), chi.RouteCtxKey, rctx)
	ctx = context.WithValue(ctx, middleware.UserCtxKey, p)
	w := httptest.NewRecorder()
	s.AdminDeleteUser(w, r.WithContext(ctx))
	return w
}

func TestAdminDeleteUserRemovesUserAndOwnedData(t *testing.T) {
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

	adminID := q(`INSERT INTO users(username,email,password_hash,role) VALUES('boss','boss@example.test','x','admin') RETURNING id`)
	victimID := q(`INSERT INTO users(username,email,password_hash,storage_used_bytes) VALUES('victim','victim@example.test','x',150) RETURNING id`)
	otherID := q(`INSERT INTO users(username,email,password_hash) VALUES('other','other@example.test','x') RETURNING id`)

	// Solo blob owned only by the victim: its row and file must go away.
	soloObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','blobs/so/lo.png','image/png',100,1) RETURNING id`, strings.Repeat("5", 64))
	// Shared blob: victim + other user. ref_count must drop to 1 and the
	// blob must survive.
	sharedObj := q(`INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes,ref_count) VALUES($1,'local','blobs/sh/ared.png','image/png',50,2) RETURNING id`, strings.Repeat("6", 64))
	exec(`INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('vic1',$1,$2,'solo.png')`, victimID, soloObj)
	exec(`INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('vic2',$1,$2,'shared.png')`, victimID, sharedObj)
	exec(`INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('oth1',$1,$2,'shared.png')`, otherID, sharedObj)
	exec(`INSERT INTO albums(user_id,slug,title) VALUES($1,'vic-album','Victim album')`, victimID)
	exec(`INSERT INTO api_tokens(user_id,name,token_prefix,token_hash) VALUES($1,'t','pre', $2)`, victimID, strings.Repeat("7", 64))
	exec(`INSERT INTO user_sessions(id,user_id,expires_at,refresh_token_hash) VALUES($1,$2,NOW()+INTERVAL '1 day','')`, uuid.NewString(), victimID)
	exec(`INSERT INTO daily_stats(stat_date,user_id,uploads,views,bytes_uploaded) VALUES(CURRENT_DATE,$1,3,9,150)`, victimID)
	exec(`INSERT INTO password_reset_tokens(user_id,email,code_hash,expires_at) VALUES($1,'victim@example.test',$2,NOW()+INTERVAL '1 hour')`, victimID, strings.Repeat("8", 64))
	exec(`INSERT INTO invite_codes(code,created_by) VALUES('LUM-VICTIM',$1)`, victimID)
	mpID := uuid.NewString()
	exec(`INSERT INTO multipart_uploads(id,user_id,sha256,filename,mime_type,total_size,chunk_size,total_parts,expires_at) VALUES($1,$2,$3,'big.png','image/png',10,10,1,NOW()+INTERVAL '1 hour')`, mpID, victimID, strings.Repeat("9", 64))

	cfg := &config.Config{AppPublicURL: "https://img.example.test", LocalEnabled: true, LocalStoragePath: t.TempDir()}
	router, err := storage.NewRouter(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Real files for the solo blob and the chunk dir: both must be gone.
	soloPath := filepath.Join(cfg.LocalStoragePath, "blobs", "so", "lo.png")
	if err := os.MkdirAll(filepath.Dir(soloPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(soloPath, []byte("solo"), 0o644); err != nil {
		t.Fatal(err)
	}
	chunkDir := filepath.Join(os.TempDir(), "lumina_chunks", mpID)
	if err := os.MkdirAll(chunkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chunkDir, "0"), []byte("chunk"), 0o644); err != nil {
		t.Fatal(err)
	}

	s := &Server{Pool: pool, Cfg: cfg, Router: router}
	admin := &middleware.AuthPrincipal{UserID: adminID, Username: "boss", Role: "admin"}
	w := deleteUserCall(t, s, admin, victimID)
	if w.Code != http.StatusOK {
		t.Fatalf("delete user: %d %s", w.Code, w.Body.String())
	}
	var res struct {
		DeletedAssets        int   `json:"deleted_assets"`
		FreedBytes           int64 `json:"freed_bytes"`
		OrphanObjectsDeleted int   `json:"orphan_objects_deleted"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.DeletedAssets != 2 || res.FreedBytes != 150 || res.OrphanObjectsDeleted != 1 {
		t.Fatalf("unexpected delete summary: %+v", res)
	}

	var n int
	check := func(sql string, args ...any) int {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := check(`SELECT COUNT(*) FROM users WHERE id=$1`, victimID); got != 0 {
		t.Fatalf("victim user row survived")
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE user_id=$1`, victimID); got != 0 {
		t.Fatalf("victim assets survived: %d", got)
	}
	if got := check(`SELECT COUNT(*) FROM user_assets WHERE short_code='oth1'`); got != 1 {
		t.Fatalf("other user's asset was touched")
	}
	if got := check(`SELECT COUNT(*) FROM storage_objects WHERE id=$1`, soloObj); got != 0 {
		t.Fatalf("orphaned solo object row survived")
	}
	if got := check(`SELECT ref_count FROM storage_objects WHERE id=$1`, sharedObj); got != 1 {
		t.Fatalf("shared object ref_count=%d, want 1", got)
	}
	for _, table := range []string{"albums", "api_tokens", "user_sessions", "daily_stats", "password_reset_tokens", "multipart_uploads"} {
		if got := check(fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE user_id=$1`, table), victimID); got != 0 {
			t.Fatalf("%s rows survived: %d", table, got)
		}
	}
	// Invite codes created by the victim survive with a NULL creator.
	if got := check(`SELECT COUNT(*) FROM invite_codes WHERE code='LUM-VICTIM' AND created_by IS NULL`); got != 1 {
		t.Fatalf("victim invite code handling wrong")
	}
	if _, err := os.Stat(soloPath); !os.IsNotExist(err) {
		t.Fatalf("solo blob file survived")
	}
	if _, err := os.Stat(chunkDir); !os.IsNotExist(err) {
		t.Fatalf("multipart chunk dir survived")
	}
	// The delete itself is audited under the acting admin.
	if got := check(`SELECT COUNT(*) FROM audit_logs WHERE action='admin.user.delete' AND target_id=$1 AND user_id=$2`, fmt.Sprint(victimID), adminID); got != 1 {
		t.Fatalf("audit row missing")
	}
}

func TestAdminDeleteUserGuards(t *testing.T) {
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
	adminID := q(`INSERT INTO users(username,email,password_hash,role) VALUES('boss','boss@example.test','x','admin') RETURNING id`)
	plainID := q(`INSERT INTO users(username,email,password_hash) VALUES('plain','plain@example.test','x') RETURNING id`)
	s := &Server{Pool: pool, Cfg: &config.Config{AppPublicURL: "https://img.example.test"}}
	admin := &middleware.AuthPrincipal{UserID: adminID, Username: "boss", Role: "admin"}

	// Cannot delete yourself.
	if w := deleteUserCall(t, s, admin, adminID); w.Code != http.StatusBadRequest {
		t.Fatalf("self delete: %d %s", w.Code, w.Body.String())
	}
	// Unknown user.
	if w := deleteUserCall(t, s, admin, 999999); w.Code != http.StatusNotFound {
		t.Fatalf("missing user: %d %s", w.Code, w.Body.String())
	}
	// Cannot delete the last admin: the acting principal here carries an
	// admin role but no user row, so the target is the only admin row.
	ghost := &middleware.AuthPrincipal{UserID: 999998, Username: "ghost", Role: "admin"}
	if w := deleteUserCall(t, s, ghost, adminID); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "最后一个管理员") {
		t.Fatalf("last admin: %d %s", w.Code, w.Body.String())
	}
	// A second admin makes deleting the first one legal.
	secondID := q(`INSERT INTO users(username,email,password_hash,role) VALUES('boss2','boss2@example.test','x','admin') RETURNING id`)
	second := &middleware.AuthPrincipal{UserID: secondID, Username: "boss2", Role: "admin"}
	if w := deleteUserCall(t, s, second, adminID); w.Code != http.StatusOK {
		t.Fatalf("delete non-last admin: %d %s", w.Code, w.Body.String())
	}
	// Plain user delete works and is covered by the main test; here the
	// guard order matters: deleting a plain user as admin is allowed.
	if w := deleteUserCall(t, s, second, plainID); w.Code != http.StatusOK {
		t.Fatalf("delete plain user: %d %s", w.Code, w.Body.String())
	}
}
