package handlers

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/testutil"
)

func TestUploadFinalizationAtomicAndRetryable(t *testing.T) {
	for _, chunked := range []bool{false, true} {
		t.Run(fmt.Sprintf("chunked=%v", chunked), func(t *testing.T) {
			s, p := securityServer(t)
			ctx := context.Background()
			s.Cfg.LocalEnabled = true
			s.Cfg.LocalStoragePath = t.TempDir()
			var err error
			s.Router, err = storage.NewRouter(ctx, s.Cfg)
			if err != nil {
				t.Fatal(err)
			}
			sha := strings.Repeat("c", 64)
			var objectID int64
			if err := s.Pool.QueryRow(ctx, `INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes) VALUES($1,'local','file.png','image/png',4) RETURNING id`, sha).Scan(&objectID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.createAssetLinkWithAlias(ctx, &p.UserID, objectID, nil, "file.png", "public", "", nil, 4, "taken"); err != nil {
				t.Fatal(err)
			}
			session := &uploadFinalization{id: uuid.NewString(), chunked: chunked}
			query := `INSERT INTO upload_intents(id,user_id,sha256,object_key,storage_engine,original_name,mime_type,size_bytes,intent_expires_at) VALUES($1,$2,$3,'file.png','local','file.png','image/png',4,NOW()+INTERVAL '1 hour')`
			if chunked {
				query = `INSERT INTO multipart_uploads(id,user_id,sha256,filename,mime_type,total_size,chunk_size,total_parts,expires_at) VALUES($1,$2,$3,'file.png','image/png',4,4,1,NOW()+INTERVAL '1 hour')`
			}
			if _, err := s.Pool.Exec(ctx, query, session.id, p.UserID, sha); err != nil {
				t.Fatal(err)
			}
			if _, err := s.createAssetLinkWithSession(ctx, &p.UserID, objectID, nil, "file.png", "public", "", nil, 4, "taken", session); err == nil {
				t.Fatal("duplicate alias unexpectedly succeeded")
			}
			var success atomic.Int32
			var wg sync.WaitGroup
			for i := 0; i < 8; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if _, err := s.createAssetLinkWithSession(ctx, &p.UserID, objectID, nil, "file.png", "public", "", nil, 4, "", session); err == nil {
						success.Add(1)
					}
				}()
			}
			wg.Wait()
			if success.Load() != 1 {
				t.Fatalf("upload finalized %d times; failed attempt must roll back and exactly one retry may commit", success.Load())
			}
			var count, refs, used int
			if err := s.Pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM user_assets),(SELECT ref_count FROM storage_objects WHERE id=$1),(SELECT storage_used_bytes FROM users WHERE id=$2)`, objectID, p.UserID).Scan(&count, &refs, &used); err != nil || count != 2 || refs != 2 || used != 8 {
				t.Fatalf("finalization bookkeeping diverged: assets=%d refs=%d used=%d err=%v", count, refs, used, err)
			}
		})
	}
}

func TestAssetLinkChargesActualSizeAndSerializesQuota(t *testing.T) {
	s, p := securityServer(t)
	s.Cfg.LocalEnabled = true
	s.Cfg.LocalStoragePath = t.TempDir()
	var err error
	s.Router, err = storage.NewRouter(context.Background(), s.Cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.Pool.Exec(ctx, `UPDATE users SET storage_quota_override=10 WHERE id=$1`, p.UserID); err != nil {
		t.Fatal(err)
	}
	var objectID int64
	if err := s.Pool.QueryRow(ctx, `INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes) VALUES($1,'local','test.png','image/png',4) RETURNING id`, strings.Repeat("a", 64)).Scan(&objectID); err != nil {
		t.Fatal(err)
	}
	var success atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A forged size of 1 must still consume the stored object's 4 bytes.
			if _, err := s.createAssetLink(ctx, &p.UserID, objectID, nil, "test.png", "public", "", nil, 1); err == nil {
				success.Add(1)
			}
		}()
	}
	wg.Wait()
	var used, refs, count int
	if err := s.Pool.QueryRow(ctx, `SELECT (SELECT storage_used_bytes FROM users WHERE id=$1),(SELECT ref_count FROM storage_objects WHERE id=$2),(SELECT COUNT(*) FROM user_assets WHERE user_id=$1)`, p.UserID, objectID).Scan(&used, &refs, &count); err != nil {
		t.Fatal(err)
	}
	if success.Load() != 2 || used != 8 || refs != 2 || count != 2 {
		t.Fatalf("quota or references diverged: successes=%d used=%d refs=%d assets=%d", success.Load(), used, refs, count)
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE users SET storage_quota_override=100 WHERE id=$1`, p.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAssetLinkWithAlias(ctx, &p.UserID, objectID, nil, "test.png", "public", "", nil, 1, "test-alias"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createAssetLinkWithAlias(ctx, &p.UserID, objectID, nil, "test.png", "public", "", nil, 1, "test-alias"); err == nil {
		t.Fatal("duplicate alias was accepted")
	}
	if err := s.Pool.QueryRow(ctx, `SELECT (SELECT storage_used_bytes FROM users WHERE id=$1),(SELECT ref_count FROM storage_objects WHERE id=$2)`, p.UserID, objectID).Scan(&used, &refs); err != nil || used != 12 || refs != 3 {
		t.Fatalf("failed insertion wasn't rolled back: used=%d refs=%d err=%v", used, refs, err)
	}
}

func TestInstantDedupHashDoesNotGrantAccessToAnotherUsersFile(t *testing.T) {
	s, p := securityServer(t)
	ctx := context.Background()
	sha := strings.Repeat("b", 64)
	var objectID int64
	if err := s.Pool.QueryRow(ctx, `INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes) VALUES($1,'local','private.png','image/png',4) RETURNING id`, sha).Scan(&objectID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO user_assets(short_code,user_id,object_id,original_name,visibility) VALUES('private-file',$1,$2,'private.png','private')`, p.UserID, objectID); err != nil {
		t.Fatal(err)
	}
	for _, caller := range []*middleware.AuthPrincipal{nil, {UserID: p.UserID + 1}} {
		if _, _, err := s.lookupInstantObject(ctx, caller, sha); err == nil {
			t.Fatal("hash alone granted access to a private file")
		}
	}
	if id, _, err := s.lookupInstantObject(ctx, p, sha); err != nil || id != objectID {
		t.Fatal("owner lost instant dedup access")
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE user_assets SET deleted_at=NOW() WHERE short_code='private-file'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.lookupInstantObject(ctx, p, sha); err == nil {
		t.Fatal("trashed asset granted an instant link")
	}
}

func securityServer(t *testing.T) (*Server, *middleware.AuthPrincipal) {
	t.Helper()
	pool := testutil.Database(t, true)
	var uid int64
	if err := pool.QueryRow(context.Background(), `INSERT INTO users(username,email,password_hash) VALUES('tester','test@example.test','test-password-hash') RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	return &Server{Pool: pool, Cfg: &config.Config{AppPublicURL: "https://img.example.test"}}, &middleware.AuthPrincipal{UserID: uid, Username: "tester", SessionID: "test-session"}
}

func authRequest(p *middleware.AuthPrincipal, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	return r.WithContext(context.WithValue(r.Context(), middleware.UserCtxKey, p))
}

func testTOTP(secret string) string {
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	mac := hmac.New(sha1.New, key)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(time.Now().Unix()/30))
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	n := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", n%1000000)
}

func TestTwoFactorRejectsActiveSecretReplacementAndPasswordBypass(t *testing.T) {
	s, p := securityServer(t)
	const secret = "JBSWY3DPEHPK3PXP"
	if _, err := s.Pool.Exec(context.Background(), `UPDATE users SET totp_enabled=TRUE,totp_secret=$1 WHERE id=$2`, secret, p.UserID); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		handler http.HandlerFunc
		body    string
		status  int
	}{
		{s.Setup2FA, "", http.StatusConflict},
		{s.Verify2FA, `{"enable":true,"code":"` + testTOTP(secret) + `"}`, http.StatusConflict},
		{s.Verify2FA, `{"enable":false,"password":"test-password-hash"}`, http.StatusUnauthorized},
	} {
		rr := httptest.NewRecorder()
		tt.handler(rr, authRequest(p, tt.body))
		if rr.Code != tt.status {
			t.Fatalf("status %d, want %d: %s", rr.Code, tt.status, rr.Body.String())
		}
	}
	var saved string
	if err := s.Pool.QueryRow(context.Background(), `SELECT totp_secret FROM users WHERE id=$1`, p.UserID).Scan(&saved); err != nil || saved != secret {
		t.Fatal("active TOTP secret changed without verification")
	}
	rr := httptest.NewRecorder()
	s.Verify2FA(rr, authRequest(p, `{"enable":false,"code":"`+testTOTP(secret)+`"}`))
	if rr.Code != http.StatusOK {
		t.Fatalf("valid second factor could not disable: %s", rr.Body.String())
	}
}

func TestSetupTwoFactorDoesNotPersistSecretWhenRedisUnavailable(t *testing.T) {
	s, p := securityServer(t)
	rr := httptest.NewRecorder()
	s.Setup2FA(rr, authRequest(p, ""))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable enrollment succeeded: %s", rr.Body.String())
	}
	var secret string
	if err := s.Pool.QueryRow(context.Background(), `SELECT totp_secret FROM users WHERE id=$1`, p.UserID).Scan(&secret); err != nil || secret != "" {
		t.Fatal("Redis failure persisted a pending secret without expiry")
	}
}

func TestRawImageCacheRevalidatesVisibilityChanges(t *testing.T) {
	s, p := securityServer(t)
	s.Cfg.LocalEnabled = true
	s.Cfg.LocalStoragePath = t.TempDir()
	ctx := context.Background()
	var err error
	s.Router, err = storage.NewRouter(ctx, s.Cfg)
	if err != nil {
		t.Fatal(err)
	}
	driver, err := s.Router.GetDriver("local")
	if err != nil {
		t.Fatal(err)
	}
	if err := driver.Put(ctx, "cache.png", strings.NewReader("image"), 5, "image/png"); err != nil {
		t.Fatal(err)
	}
	var objectID int64
	sha := strings.Repeat("a", 64)
	if err := s.Pool.QueryRow(ctx, `INSERT INTO storage_objects(sha256,storage_engine,object_key,mime_type,size_bytes) VALUES($1,'local','cache.png','image/png',5) RETURNING id`, sha).Scan(&objectID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool.Exec(ctx, `INSERT INTO user_assets(short_code,user_id,object_id,original_name) VALUES('cachetest',$1,$2,'cache.png')`, p.UserID, objectID); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/raw/{code}", s.ServeRawImage)
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest("GET", "/raw/cachetest", nil))
	if rr.Code != http.StatusOK || rr.Header().Get("Cache-Control") != "public, no-cache" {
		t.Fatalf("public raw cache policy: %d %v", rr.Code, rr.Header())
	}
	etag := rr.Header().Get("ETag")
	r := httptest.NewRequest("GET", "/raw/cachetest", nil)
	r.Header.Set("If-None-Match", etag)
	rr = httptest.NewRecorder()
	router.ServeHTTP(rr, r)
	if rr.Code != http.StatusNotModified || rr.Header().Get("ETag") != etag || rr.Header().Get("Cache-Control") != "public, no-cache" {
		t.Fatal("conditional response lost revalidation headers")
	}
	if _, err := s.Pool.Exec(ctx, `UPDATE user_assets SET visibility='private' WHERE short_code='cachetest'`); err != nil {
		t.Fatal(err)
	}
	rr = httptest.NewRecorder()
	router.ServeHTTP(rr, r)
	if rr.Code != http.StatusForbidden || rr.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("cached public ETag bypassed new private visibility")
	}

	// Non-public states that the owner (or a signed link) can still fetch
	// must never be marked publicly cacheable.
	ownerReq := func() *http.Request {
		req := httptest.NewRequest("GET", "/raw/cachetest", nil)
		return req.WithContext(context.WithValue(req.Context(), middleware.UserCtxKey, p))
	}
	for _, state := range []string{
		`visibility='private', expires_at=NULL`,
		`visibility='public', expires_at=NOW()+INTERVAL '1 hour'`,
		`visibility='public', expires_at=NULL`, // combined with pending moderation below
	} {
		if _, err := s.Pool.Exec(ctx, `UPDATE user_assets SET `+state+` WHERE short_code='cachetest'`); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(state, "expires_at=NULL") && strings.Contains(state, "public") {
			if _, err := s.Pool.Exec(ctx, `UPDATE storage_objects SET moderation_status='pending' WHERE id=$1`, objectID); err != nil {
				t.Fatal(err)
			}
		}
		rr = httptest.NewRecorder()
		router.ServeHTTP(rr, ownerReq())
		if rr.Code != http.StatusOK || rr.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: owner response %d must be private, no-store, got %q", state, rr.Code, rr.Header().Get("Cache-Control"))
		}
	}
}

func TestTwoFactorPendingSecretBoundToSession(t *testing.T) {
	s, p := securityServer(t)
	addr := os.Getenv("LUMINA_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("LUMINA_TEST_REDIS_ADDR is not set")
	}
	s.Redis = redis.NewClient(&redis.Options{Addr: addr})
	defer s.Redis.Close()
	defer s.Redis.Del(context.Background(), pendingTOTPKey(p))
	rr := httptest.NewRecorder()
	s.Setup2FA(rr, authRequest(p, ""))
	if rr.Code != http.StatusOK {
		t.Fatal(rr.Body.String())
	}
	secret, err := s.Redis.Get(context.Background(), pendingTOTPKey(p)).Result()
	if err != nil {
		t.Fatal(err)
	}
	other := *p
	other.SessionID = "other-session"
	body := `{"enable":true,"code":"` + testTOTP(secret) + `"}`
	rr = httptest.NewRecorder()
	s.Verify2FA(rr, authRequest(&other, body))
	if rr.Code != http.StatusBadRequest {
		t.Fatal("another session could enroll a pending secret")
	}
	rr = httptest.NewRecorder()
	s.Verify2FA(rr, authRequest(p, body))
	if rr.Code != http.StatusOK {
		t.Fatal(rr.Body.String())
	}
	if s.Redis.Exists(context.Background(), pendingTOTPKey(p)).Val() != 0 {
		t.Fatal("pending secret survived enrollment")
	}
}

type oauthTransport func(*http.Request) (*http.Response, error)

func (f oauthTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOAuthCannotBypassTwoFactorOrAcceptUnverifiedEmail(t *testing.T) {
	s, p := securityServer(t)
	if _, err := s.Pool.Exec(context.Background(), `UPDATE users SET oauth_provider='google',oauth_subject='google-test',totp_enabled=TRUE WHERE id=$1`, p.UserID); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	for _, verified := range []bool{true, false} {
		http.DefaultTransport = oauthTransport(func(r *http.Request) (*http.Response, error) {
			body := `{"access_token":"test-token"}`
			if r.URL.Host == "www.googleapis.com" {
				body = fmt.Sprintf(`{"id":"google-test","email":"test@example.test","verified_email":%t}`, verified)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		})
		r := httptest.NewRequest("GET", "/?state=test-state&code=test-code", nil)
		r.AddCookie(&http.Cookie{Name: "lumina_oauth_state", Value: "test-state"})
		ctx := chi.NewRouteContext()
		ctx.URLParams.Add("provider", "google")
		r = r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, ctx))
		rr := httptest.NewRecorder()
		s.OAuthCallback(rr, r)
		want := "/login?error=two_factor_password_required"
		if !verified {
			want = "/login?error=google_invalid_profile"
		}
		if rr.Code != http.StatusFound || rr.Header().Get("Location") != want {
			t.Fatalf("OAuth security check failed: %d %s", rr.Code, rr.Header().Get("Location"))
		}
		for _, cookie := range rr.Result().Cookies() {
			if cookie.Name == "lumina_refresh_token" && cookie.Value != "" {
				t.Fatal("OAuth created authenticated session without second factor")
			}
		}
	}
}
