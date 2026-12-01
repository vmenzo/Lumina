package db_test

import (
	"context"
	"errors"
	"testing"

	"lumina-imagehost/internal/security"
	"lumina-imagehost/internal/testutil"
)

// TestEmailVerificationMigrationAndFlow runs the embedded migrations (which
// include 0002_email_verification.sql) and exercises the reserve / activate /
// consume cycle for a fresh account: new users start unverified, a wrong
// code does not verify, and a correct code flips the flag exactly once.
func TestEmailVerificationMigrationAndFlow(t *testing.T) {
	pool := testutil.Database(t, true)
	ctx := context.Background()
	var uid int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, email, password_hash, role) VALUES ('verifytest', 'verifytest@example.com', 'x', 'user') RETURNING id`).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	var verified bool
	if err := pool.QueryRow(ctx, `SELECT email_verified FROM users WHERE id=$1`, uid).Scan(&verified); err != nil || verified {
		t.Fatalf("new user email_verified=%v, err=%v; want false", verified, err)
	}
	hash := security.HashResetCode("test-secret", "123456")
	pending, err := security.ReserveEmailVerification(ctx, pool, uid, "verifytest@example.com", hash)
	if err != nil || pending == nil {
		t.Fatalf("reserve: pending=%v err=%v", pending, err)
	}
	if err := security.ActivateEmailVerification(ctx, pool, pending); err != nil {
		t.Fatalf("activate: %v", err)
	}
	if _, err := security.ConsumeEmailVerification(ctx, pool, "verifytest@example.com", security.HashResetCode("test-secret", "000000")); !errors.Is(err, security.ErrInvalidEmailVerification) {
		t.Fatalf("wrong code: got %v", err)
	}
	got, err := security.ConsumeEmailVerification(ctx, pool, "verifytest@example.com", hash)
	if err != nil || got != uid {
		t.Fatalf("consume: uid=%d err=%v", got, err)
	}
	if err := pool.QueryRow(ctx, `SELECT email_verified FROM users WHERE id=$1`, uid).Scan(&verified); err != nil || !verified {
		t.Fatalf("after consume email_verified=%v, err=%v; want true", verified, err)
	}
	if _, err := security.ConsumeEmailVerification(ctx, pool, "verifytest@example.com", hash); !errors.Is(err, security.ErrEmailAlreadyVerified) {
		t.Fatalf("second consume: got %v", err)
	}
}
