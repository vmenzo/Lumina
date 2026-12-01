package security

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

func resetTestHash(code string) string {
	return HashResetCode("test-secret", code)
}

func TestRecoveryInputValidation(t *testing.T) {
	for _, code := range []string{"", "12345", "1234567", "12345a", "１２３４５６", "12345\n"} {
		if ValidResetCode(code) {
			t.Errorf("accepted code %q", code)
		}
	}
	if !ValidResetCode("012345") {
		t.Fatal("leading zero is valid")
	}
	for _, password := range []string{"short", "abcdefgh", strings.Repeat("a", 73), strings.Repeat("密", 25)} {
		if ValidPassword(password) {
			t.Error("accepted invalid password length")
		}
	}
	if !ValidPassword(strings.Repeat("a", 71) + "1") {
		t.Fatal("bcrypt maximum should be accepted")
	}
}

// Set LUMINA_TEST_DATABASE_URL to run against PostgreSQL. Each test uses an
// isolated schema and drops only that schema when finished.
func recoveryTestDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("LUMINA_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("LUMINA_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("recovery_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close(); _, _ = admin.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`); admin.Close() })
	_, err = pool.Exec(ctx, `
		CREATE TABLE users(id BIGSERIAL PRIMARY KEY,username TEXT,email TEXT,status TEXT DEFAULT 'active',password_hash TEXT DEFAULT 'old',updated_at TIMESTAMPTZ DEFAULT NOW());
		CREATE TABLE password_reset_tokens(id BIGSERIAL PRIMARY KEY,user_id BIGINT,email TEXT,code_hash TEXT,used BOOLEAN DEFAULT FALSE,attempts INT DEFAULT 0,delivered BOOLEAN DEFAULT TRUE,expires_at TIMESTAMPTZ,created_at TIMESTAMPTZ DEFAULT NOW());
		CREATE TABLE user_sessions(id UUID PRIMARY KEY,user_id BIGINT,revoked BOOLEAN DEFAULT FALSE);
		CREATE TABLE api_tokens(id BIGSERIAL PRIMARY KEY,user_id BIGINT);
		INSERT INTO users(username,email) VALUES('person','person@example.test');
		INSERT INTO user_sessions(id,user_id) VALUES('00000000-0000-0000-0000-000000000001',1),('00000000-0000-0000-0000-000000000002',1);
		INSERT INTO api_tokens(user_id) VALUES(1);
	`)
	if err != nil {
		t.Fatal(err)
	}
	return pool
}

func readyCode(t *testing.T, pool *pgxpool.Pool, code string) *PendingPasswordReset {
	t.Helper()
	_, err := pool.Exec(context.Background(), `UPDATE password_reset_tokens SET created_at=NOW()-INTERVAL '61 seconds'`)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := ReservePasswordReset(context.Background(), pool, "person@example.test", resetTestHash(code))
	if err != nil || pending == nil {
		t.Fatalf("reserve: %v", err)
	}
	if err := ActivatePasswordReset(context.Background(), pool, pending); err != nil {
		t.Fatal(err)
	}
	return pending
}

func TestRecoveryConcurrentSendCooldown(t *testing.T) {
	pool := recoveryTestDB(t)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pending, err := ReservePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("123456"))
			if err != nil {
				t.Error(err)
			}
			if pending != nil {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatalf("sent %d codes during cooldown", accepted.Load())
	}
	if pending, err := ReservePasswordReset(context.Background(), pool, "missing@example.test", resetTestHash("123456")); err != nil || pending != nil {
		t.Fatal("unknown email should be an indistinguishable no-op")
	}
}

func TestRecoveryAttemptLimitAcrossRequests(t *testing.T) {
	pool := recoveryTestDB(t)
	pending := readyCode(t, pool, "123456")
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("000000"), "new-password1")
			if !errors.Is(err, ErrInvalidPasswordReset) {
				t.Errorf("unexpected guess outcome: %v", err)
			}
		}()
	}
	wg.Wait()
	var attempts int
	if err := pool.QueryRow(context.Background(), `SELECT attempts FROM password_reset_tokens WHERE id=$1`, pending.ID).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != PasswordResetMaxAttempts {
		t.Fatalf("attempt counter exceeded bound: %d", attempts)
	}
	if _, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("123456"), "new-password1"); !errors.Is(err, ErrInvalidPasswordReset) {
		t.Fatal("locked code remained usable")
	}
}

func TestRecoveryCodeConsumedOnceAndRevokesCredentials(t *testing.T) {
	pool := recoveryTestDB(t)
	readyCode(t, pool, "123456")
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("123456"), "new-password1")
			if err == nil {
				accepted.Add(1)
			} else if !errors.Is(err, ErrInvalidPasswordReset) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 {
		t.Fatal("concurrent code replay succeeded")
	}
	var sessions, tokens, usable int
	err := pool.QueryRow(context.Background(), `SELECT (SELECT COUNT(*) FROM user_sessions WHERE revoked=FALSE),(SELECT COUNT(*) FROM api_tokens),(SELECT COUNT(*) FROM password_reset_tokens WHERE used=FALSE)`).Scan(&sessions, &tokens, &usable)
	if err != nil || sessions != 0 || tokens != 0 || usable != 0 {
		t.Fatalf("credentials survived recovery: %d %d %d: %v", sessions, tokens, usable, err)
	}
	var hash string
	_ = pool.QueryRow(context.Background(), `SELECT password_hash FROM users WHERE id=1`).Scan(&hash)
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("new-password1")) != nil {
		t.Fatal("new password not stored")
	}
}

func TestRecoveryResendAndPendingDelivery(t *testing.T) {
	pool := recoveryTestDB(t)
	readyCode(t, pool, "123456")
	_, _ = pool.Exec(context.Background(), `UPDATE password_reset_tokens SET created_at=NOW()-INTERVAL '61 seconds'`)
	pending, err := ReservePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("654321"))
	if err != nil || pending == nil {
		t.Fatal(err)
	}
	if _, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("654321"), "new-password1"); !errors.Is(err, ErrInvalidPasswordReset) {
		t.Fatal("unsent code accepted")
	}
	if err := ActivatePasswordReset(context.Background(), pool, pending); err != nil {
		t.Fatal(err)
	}
	if _, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("123456"), "new-password1"); !errors.Is(err, ErrInvalidPasswordReset) {
		t.Fatal("old code survived resend")
	}
	// Simulate a successful password change while a mail delivery is pending.
	_, _ = pool.Exec(context.Background(), `UPDATE password_reset_tokens SET created_at=NOW()-INTERVAL '61 seconds'`)
	late, _ := ReservePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("111111"))
	if _, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("654321"), "new-password1"); err != nil {
		t.Fatal(err)
	}
	if err := ActivatePasswordReset(context.Background(), pool, late); !errors.Is(err, ErrInvalidPasswordReset) {
		t.Fatal("pending code activated after password reset")
	}
}

func TestRecoveryRollsBackIfRevocationFails(t *testing.T) {
	pool := recoveryTestDB(t)
	readyCode(t, pool, "123456")
	_, err := pool.Exec(context.Background(), `CREATE FUNCTION reject_revoke() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test write failure'; END; $$; CREATE TRIGGER reject_revoke BEFORE DELETE ON api_tokens FOR EACH ROW EXECUTE FUNCTION reject_revoke();`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("123456"), "new-password1"); err == nil || errors.Is(err, ErrInvalidPasswordReset) {
		t.Fatal("write error was hidden")
	}
	var hash string
	var active int
	_ = pool.QueryRow(context.Background(), `SELECT password_hash FROM users WHERE id=1`).Scan(&hash)
	_ = pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM user_sessions WHERE revoked=FALSE`).Scan(&active)
	if hash != "old" || active != 2 {
		t.Fatal("partial recovery transaction committed")
	}
	_, _ = pool.Exec(context.Background(), `DROP TRIGGER reject_revoke ON api_tokens`)
	if _, err := ConsumePasswordReset(context.Background(), pool, "person@example.test", resetTestHash("123456"), "new-password1"); err != nil {
		t.Fatal("failed transaction consumed valid code")
	}
}
