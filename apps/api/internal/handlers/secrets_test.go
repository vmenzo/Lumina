package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/internal/config"
	"lumina-imagehost/internal/db/sqlc"
	"lumina-imagehost/internal/middleware"
	"lumina-imagehost/internal/secretbox"
	"lumina-imagehost/internal/storage"
	"lumina-imagehost/internal/testutil"
)

func testKeyring(t *testing.T, b byte) *secretbox.Keyring {
	t.Helper()
	kr, err := secretbox.NewKeyring(bytes.Repeat([]byte{b}, secretbox.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

var secretsAdmin = &middleware.AuthPrincipal{Username: "admin", Role: "admin"}

func secretsServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
	pool := testutil.Database(t, true)
	// A real user so audit rows (checked for leaked secrets) are inserted.
	if err := pool.QueryRow(context.Background(), `INSERT INTO users(username,email,password_hash,role) VALUES('admin','admin@example.test','x','admin') RETURNING id`).Scan(&secretsAdmin.UserID); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{AppPublicURL: "https://img.example.test", AIAPIBase: "https://api.example.test/v1", AIModel: "vision", SMTPPort: 587, Secrets: testKeyring(t, 1)}
	return &Server{Pool: pool, Queries: sqlc.New(pool), Cfg: cfg}, pool
}

func adminCall(t *testing.T, h http.HandlerFunc, body string, params ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(body))
	rctx := chi.NewRouteContext()
	for i := 0; i+1 < len(params); i += 2 {
		rctx.URLParams.Add(params[i], params[i+1])
	}
	ctx := context.WithValue(r.Context(), chi.RouteCtxKey, rctx)
	ctx = context.WithValue(ctx, middleware.UserCtxKey, secretsAdmin)
	w := httptest.NewRecorder()
	h(w, r.WithContext(ctx))
	return w
}

func storedSetting(t *testing.T, pool *pgxpool.Pool, key string) map[string]any {
	t.Helper()
	var raw []byte
	if err := pool.QueryRow(context.Background(), `SELECT value FROM site_settings WHERE key=$1`, key).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func assertNoPlaintextAtRest(t *testing.T, pool *pgxpool.Pool, secret string) {
	t.Helper()
	var audits int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs`).Scan(&audits); err != nil || audits == 0 {
		t.Fatalf("expected audit rows to inspect (count=%d, err=%v)", audits, err)
	}
	var n int
	err := pool.QueryRow(context.Background(), `SELECT
		(SELECT COUNT(*) FROM site_settings WHERE value::text LIKE '%'||$1||'%') +
		(SELECT COUNT(*) FROM storage_profiles WHERE secret_access_key LIKE '%'||$1||'%') +
		(SELECT COUNT(*) FROM audit_logs WHERE detail::text LIKE '%'||$1||'%')`, secret).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("plaintext %q found at rest in %d rows", secret, n)
	}
}

func TestAISettingsEncryptedAtRest(t *testing.T) {
	s, pool := secretsServer(t)
	if w := adminCall(t, s.AdminSaveAISettings, `{"enabled":true,"api_key":"sk-plain-ai-key"}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	stored, _ := storedSetting(t, pool, "ai")["api_key"].(string)
	if !strings.HasPrefix(stored, secretbox.Prefix) {
		t.Fatalf("api_key stored unencrypted: %q", stored)
	}
	assertNoPlaintextAtRest(t, pool, "sk-plain-ai-key")

	// A blank key keeps the stored one.
	if w := adminCall(t, s.AdminSaveAISettings, `{"model":"other","api_key":""}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	settings, err := s.loadAISettings(context.Background())
	if err != nil || settings.APIKey != "sk-plain-ai-key" || settings.Model != "other" {
		t.Fatalf("loaded %+v, %v", settings, err)
	}
	w := adminCall(t, s.AdminGetAISettings, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"api_key_set":true`) || strings.Contains(w.Body.String(), "sk-plain") {
		t.Fatalf("get: %d %s", w.Code, w.Body)
	}

	// With the wrong key, reads fail clearly, but the key can be replaced.
	s.Cfg.Secrets = testKeyring(t, 2)
	if w := adminCall(t, s.AdminGetAISettings, ""); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "DATA_ENCRYPTION_KEY") {
		t.Fatalf("get with wrong key: %d %s", w.Code, w.Body)
	}
	if w := adminCall(t, s.AdminSaveAISettings, `{"model":"third"}`); w.Code != http.StatusInternalServerError {
		t.Fatalf("save reusing undecryptable key: %d %s", w.Code, w.Body)
	}
	if w := adminCall(t, s.AdminSaveAISettings, `{"api_key":"sk-replacement"}`); w.Code != http.StatusOK {
		t.Fatalf("replace key: %d %s", w.Code, w.Body)
	}
	if settings, err := s.loadAISettings(context.Background()); err != nil || settings.APIKey != "sk-replacement" || settings.Model != "other" {
		t.Fatalf("after replace: %+v, %v", settings, err)
	}
}

func TestMailSettingsEncryptedAtRest(t *testing.T) {
	s, pool := secretsServer(t)
	body := `{"enabled":true,"host":"smtp.example.test","port":465,"encryption":"tls","username":"bot@example.test","password":"smtp-plain-pass"}`
	if w := adminCall(t, s.AdminSaveMailSettings, body); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	stored, _ := storedSetting(t, pool, "smtp")["password"].(string)
	if !strings.HasPrefix(stored, secretbox.Prefix) {
		t.Fatalf("password stored unencrypted: %q", stored)
	}
	assertNoPlaintextAtRest(t, pool, "smtp-plain-pass")
	if w := adminCall(t, s.AdminSaveMailSettings, `{"from":"noreply@example.test"}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	settings, err := s.loadMailSettings(context.Background())
	if err != nil || settings.Password != "smtp-plain-pass" || settings.From != "noreply@example.test" {
		t.Fatalf("loaded %+v, %v", settings, err)
	}
	if w := adminCall(t, s.AdminSaveMailSettings, `{"clear_password":true}`); w.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	if v := storedSetting(t, pool, "smtp")["password"]; v != "" {
		t.Fatalf("cleared password stored as %q", v)
	}
}

func TestTelegramBotSettingsEncryptedAtRest(t *testing.T) {
	s, pool := secretsServer(t)
	token := "123456:plain-bot-token"
	body := `{"enabled":true,"bot_token":"` + token + `","chat_ids":"42, -10099"}`
	if w := adminCall(t, s.AdminSaveSetting, body, "key", "telegram_bot"); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	stored := storedSetting(t, pool, "telegram_bot")
	if v, _ := stored["bot_token"].(string); !strings.HasPrefix(v, secretbox.Prefix) {
		t.Fatalf("bot_token stored unencrypted: %q", v)
	}
	if stored["chat_ids"] != "42, -10099" || stored["enabled"] != true {
		t.Fatalf("plain fields changed: %v", stored)
	}
	assertNoPlaintextAtRest(t, pool, "plain-bot-token")

	pub := s.publicTelegramBotSettings(context.Background())
	if pub["bot_token"] != telegramBotTokenMask || pub["bot_token_set"] != true || pub["chat_ids"] != "42, -10099" || pub["enabled"] != true {
		t.Fatalf("public view: %v", pub)
	}

	// Echoing the mask back keeps the token; an empty value clears it.
	echo := `{"enabled":true,"bot_token":"` + telegramBotTokenMask + `","chat_ids":"43"}`
	if w := adminCall(t, s.AdminSaveSetting, echo, "key", "telegram_bot"); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	n, err := s.loadTelegramBotSettings(context.Background())
	if err != nil || n.BotToken != token || n.ChatIDs != "43" || !n.Enabled {
		t.Fatalf("after mask echo: %+v, %v", n, err)
	}
	if w := adminCall(t, s.AdminSaveSetting, `{"enabled":false,"bot_token":"","chat_ids":"43"}`, "key", "telegram_bot"); w.Code != http.StatusOK {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
	if n, err := s.loadTelegramBotSettings(context.Background()); err != nil || n.BotToken != "" {
		t.Fatalf("after clear: %+v, %v", n, err)
	}
	if w := adminCall(t, s.AdminSaveSetting, `{"enabled":true,"bot_token":"not-a-token","chat_ids":"43"}`, "key", "telegram_bot"); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid token accepted: %d", w.Code)
	}
	if w := adminCall(t, s.AdminSaveSetting, `{"enabled":true,"bot_token":"123456:ok","chat_ids":"abc"}`, "key", "telegram_bot"); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid chat ids accepted: %d", w.Code)
	}
	if w := adminCall(t, s.AdminSaveSetting, `{"enabled":true,"chat_ids":"43"}`, "key", "telegram_bot"); w.Code != http.StatusBadRequest {
		t.Fatalf("enabling without a token accepted: %d", w.Code)
	}

	// Wrong key: the admin view reports it instead of failing the whole page.
	// Re-save a token first: after the clear above there is no encrypted
	// value left to fail decryption on, so the wrong-key path would be a no-op.
	if w := adminCall(t, s.AdminSaveSetting, `{"enabled":true,"bot_token":"`+token+`","chat_ids":"43"}`, "key", "telegram_bot"); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	s.Cfg.Secrets = testKeyring(t, 2)
	pub = s.publicTelegramBotSettings(context.Background())
	if pub["bot_token"] != "" || pub["error"] == nil {
		t.Fatalf("wrong-key public view: %v", pub)
	}
}

func TestStorageProfileSecretEncryptedAtRest(t *testing.T) {
	s, pool := secretsServer(t)
	ctx := context.Background()
	s.Cfg.LocalEnabled = true
	s.Cfg.LocalStoragePath = t.TempDir()
	var err error
	if s.Router, err = storage.NewRouter(ctx, s.Cfg); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"minio-main","provider":"minio","endpoint":"http://minio.example.test:9000","region":"us-east-1","bucket":"images","access_key_id":"AKIDEXAMPLE","secret_access_key":"s3-plain-secret","is_active":true}`
	w := adminCall(t, s.AdminSaveStorageProfile, body)
	if w.Code != http.StatusCreated || strings.Contains(w.Body.String(), "s3-plain-secret") {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT secret_access_key FROM storage_profiles WHERE name='minio-main'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, secretbox.Prefix) {
		t.Fatalf("secret_access_key stored unencrypted: %q", stored)
	}
	assertNoPlaintextAtRest(t, pool, "s3-plain-secret")
	if _, err := s.Router.GetDriver("minio-main"); err != nil {
		t.Fatalf("router did not load the encrypted profile: %v", err)
	}

	// A blank secret keeps (and re-encrypts) the stored one.
	if w := adminCall(t, s.AdminSaveStorageProfile, strings.Replace(body, `"s3-plain-secret"`, `""`, 1)); w.Code != http.StatusCreated {
		t.Fatalf("resave: %d %s", w.Code, w.Body)
	}
	var restored string
	if err := pool.QueryRow(ctx, `SELECT secret_access_key FROM storage_profiles WHERE name='minio-main'`).Scan(&restored); err != nil {
		t.Fatal(err)
	}
	if plain, err := s.Cfg.Secrets.Decrypt(restored); err != nil || plain != "s3-plain-secret" {
		t.Fatalf("kept secret = %q, %v", plain, err)
	}

	// With the wrong key the profile is treated as misconfigured, not loaded.
	s.Cfg.Secrets = testKeyring(t, 2)
	s.Router.ReloadProfiles(ctx, pool)
	if _, err := s.Router.GetDriver("minio-main"); err == nil {
		t.Fatal("profile with undecryptable secret was loaded")
	}
	if w := adminCall(t, s.AdminSaveStorageProfile, strings.Replace(body, `"s3-plain-secret"`, `""`, 1)); w.Code != http.StatusInternalServerError {
		t.Fatalf("resave with undecryptable secret: %d %s", w.Code, w.Body)
	}
}
