package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/internal/testutil"
)

const telegramBindTestSecret = "test-local-sign-secret-for-bind-codes"

func telegramBindTestUser(t *testing.T, pool *pgxpool.Pool, username string) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO users(username, email, password_hash) VALUES($1, $2, 'x') RETURNING id`, username, username+"@example.test").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTelegramBindCodeGenerateConsume(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	uid := telegramBindTestUser(t, pool, "binduser")

	code, expires, resend, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, uid)
	if err != nil || len(code) != telegramBindCodeLength || resend != 0 {
		t.Fatalf("generate = %q, %v, resend %d, err %v", code, expires, resend, err)
	}
	if time.Until(expires) < 29*time.Minute || time.Until(expires) > 31*time.Minute {
		t.Fatalf("expires = %v, want ~30m", expires)
	}
	// The plaintext code must never be stored.
	var stored string
	if err := pool.QueryRow(ctx, `SELECT code_hash FROM telegram_bind_codes WHERE user_id = $1`, uid).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == code {
		t.Fatalf("bind code stored in plaintext")
	}

	// Immediate regeneration is cooling down.
	if _, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, uid); !errors.Is(err, ErrTelegramBindCooldown) {
		t.Fatalf("second generate = %v, want cooldown", err)
	}

	// A wrong code is rejected and does not consume the real one.
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, "ZZZZZZZZ", 42, "alice"); !errors.Is(err, ErrTelegramBindInvalidCode) {
		t.Fatalf("wrong code = %v, want invalid", err)
	}

	// Consume the real code: the chat is linked to the user.
	got, outcome, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, code, 42, "alice")
	if err != nil || got != uid || outcome != TelegramBindOK {
		t.Fatalf("consume = %d, %v, %v", got, outcome, err)
	}
	if boundUID, ok, err := LookupTelegramBindingByChat(ctx, pool, 42); err != nil || !ok || boundUID != uid {
		t.Fatalf("lookup by chat = %d, %v, %v", boundUID, ok, err)
	}
	b, err := GetTelegramBindingByUser(ctx, pool, uid)
	if err != nil || b == nil || b.ChatID != 42 || b.TelegramUsername != "alice" {
		t.Fatalf("lookup by user = %+v, %v", b, err)
	}
	if _, ok, _ := LookupTelegramBindingByChat(ctx, pool, 43); ok {
		t.Fatalf("unrelated chat reported bound")
	}

	// One-time: the same code cannot be used again.
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, code, 43, "alice"); !errors.Is(err, ErrTelegramBindInvalidCode) {
		t.Fatalf("reused code = %v, want invalid", err)
	}
}

func TestTelegramBindCodeExpiry(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	uid := telegramBindTestUser(t, pool, "expireuser")
	code, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, uid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE telegram_bind_codes SET expires_at = NOW() - INTERVAL '1 minute' WHERE user_id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, code, 42, "bob"); !errors.Is(err, ErrTelegramBindInvalidCode) {
		t.Fatalf("expired code = %v, want invalid", err)
	}
}

func TestTelegramBindChatTakenAndRebind(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	alice := telegramBindTestUser(t, pool, "alice")
	bob := telegramBindTestUser(t, pool, "bob")

	codeA, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, alice)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, codeA, 42, "alice"); err != nil {
		t.Fatal(err)
	}

	// Chat 42 is taken: bob cannot bind it, and his code stays usable.
	codeB, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, bob)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, codeB, 42, "bob"); !errors.Is(err, ErrTelegramBindChatTaken) {
		t.Fatalf("taken chat = %v, want chat taken", err)
	}
	if _, outcome, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, codeB, 43, "bob"); err != nil || outcome != TelegramBindOK {
		t.Fatalf("bob bind chat 43 = %v, %v", outcome, err)
	}

	// Alice rebinds to a new chat: the old chat is released.
	// (Cooldown: the first code was generated >60s ago in test time only
	// if we wait; instead expire the old code row directly.)
	if _, err := pool.Exec(ctx, `UPDATE telegram_bind_codes SET created_at = NOW() - INTERVAL '61 seconds' WHERE user_id = $1`, alice); err != nil {
		t.Fatal(err)
	}
	codeA2, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, alice)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, codeA2, 44, "alice2"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := LookupTelegramBindingByChat(ctx, pool, 42); ok {
		t.Fatalf("old chat still bound after rebind")
	}
	if uid, ok, _ := LookupTelegramBindingByChat(ctx, pool, 44); !ok || uid != alice {
		t.Fatalf("new chat = %d, %v", uid, ok)
	}

	// Consuming another code for the same chat+user reports already-bound.
	if _, err := pool.Exec(ctx, `UPDATE telegram_bind_codes SET created_at = NOW() - INTERVAL '61 seconds' WHERE user_id = $1`, alice); err != nil {
		t.Fatal(err)
	}
	codeA3, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, alice)
	if err != nil {
		t.Fatal(err)
	}
	if _, outcome, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, codeA3, 44, "alice2"); err != nil || outcome != TelegramBindAlreadyBound {
		t.Fatalf("already bound = %v, %v", outcome, err)
	}
}

func TestTelegramBindUnbind(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	uid := telegramBindTestUser(t, pool, "unbinduser")
	code, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, uid)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, code, 42, "carol"); err != nil {
		t.Fatal(err)
	}

	// Unbinding by chat frees the chat; unbinding again reports nothing.
	if ok, err := UnbindTelegramByChat(ctx, pool, 42); err != nil || !ok {
		t.Fatalf("unbind by chat = %v, %v", ok, err)
	}
	if ok, err := UnbindTelegramByChat(ctx, pool, 42); err != nil || ok {
		t.Fatalf("second unbind by chat = %v, %v", ok, err)
	}

	// Rebind, then unbind by user: the binding is gone and any
	// outstanding code is invalidated.
	if _, err := pool.Exec(ctx, `UPDATE telegram_bind_codes SET created_at = NOW() - INTERVAL '61 seconds' WHERE user_id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	code2, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, uid)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, code2, 42, "carol"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE telegram_bind_codes SET created_at = NOW() - INTERVAL '61 seconds' WHERE user_id = $1`, uid); err != nil {
		t.Fatal(err)
	}
	code3, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, uid)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := UnbindTelegramByUser(ctx, pool, uid); err != nil || !ok {
		t.Fatalf("unbind by user = %v, %v", ok, err)
	}
	if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, code3, 42, "carol"); !errors.Is(err, ErrTelegramBindInvalidCode) {
		t.Fatalf("code after unbind = %v, want invalid", err)
	}
	if b, _ := GetTelegramBindingByUser(ctx, pool, uid); b != nil {
		t.Fatalf("binding still present after unbind: %+v", b)
	}
}

func TestTelegramBindList(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	u1 := telegramBindTestUser(t, pool, "listone")
	u2 := telegramBindTestUser(t, pool, "listtwo")
	for _, tc := range []struct {
		uid  int64
		chat int64
		name string
	}{{u1, 11, "one"}, {u2, 22, "two"}} {
		code, _, _, err := GenerateTelegramBindCode(ctx, pool, telegramBindTestSecret, tc.uid)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := ConsumeTelegramBindCode(ctx, pool, telegramBindTestSecret, code, tc.chat, tc.name); err != nil {
			t.Fatal(err)
		}
	}
	list, err := ListTelegramBindings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("list = %d, want 2", len(list))
	}
	seen := map[int64]string{}
	for _, b := range list {
		seen[b.ChatID] = b.Username
	}
	if seen[11] != "listone" || seen[22] != "listtwo" {
		t.Fatalf("list usernames = %v", seen)
	}
}
