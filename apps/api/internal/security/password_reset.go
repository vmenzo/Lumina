package security

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const PasswordResetCooldownSeconds = 60
const PasswordResetMaxAttempts = 5

var ErrInvalidPasswordReset = errors.New("验证码无效、已过期或尝试次数已用完，请重新发送")

type PendingPasswordReset struct {
	ID       int64
	UserID   int64
	Username string
}

func ValidPassword(password string) bool {
	if len(password) < 8 || len(password) > 72 {
		return false
	}
	var hasLetter, hasDigit bool
	for _, c := range password {
		switch {
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			hasLetter = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	return hasLetter && hasDigit
}

// HashResetCode key-hashes a 6-digit reset code with a server-side secret.
// A plain SHA-256(code) would let anyone with a DB or backup leak recover
// every outstanding code by hashing all 1,000,000 possibilities; with an
// HMAC key the database alone is useless.
func HashResetCode(secret, code string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

func ValidResetCode(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ReservePasswordReset serializes requests across IPs and API instances. A
// pending code does not invalidate the last delivered code until mail succeeds.
// Unknown accounts and cooldown requests both return nil without revealing which.
func ReservePasswordReset(ctx context.Context, pool *pgxpool.Pool, email, codeHash string) (*PendingPasswordReset, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var pending PendingPasswordReset
	err = tx.QueryRow(ctx, `SELECT id, username FROM users WHERE LOWER(email) = $1 AND status = 'active' FOR UPDATE`, email).Scan(&pending.UserID, &pending.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cooling bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM password_reset_tokens WHERE user_id=$1 AND created_at > NOW()-INTERVAL '60 seconds')`, pending.UserID).Scan(&cooling)
	if err != nil {
		return nil, err
	}
	if cooling {
		return nil, nil
	}
	err = tx.QueryRow(ctx, `INSERT INTO password_reset_tokens(user_id,email,code_hash,expires_at,delivered)
		VALUES($1,$2,$3,NOW()+INTERVAL '30 minutes',FALSE) RETURNING id`, pending.UserID, email, codeHash).Scan(&pending.ID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &pending, nil
}

func ActivatePasswordReset(ctx context.Context, pool *pgxpool.Pool, pending *PendingPasswordReset) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var activeUser int64
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 AND status='active' FOR UPDATE`, pending.UserID).Scan(&activeUser); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE password_reset_tokens SET delivered=TRUE WHERE id=$1 AND user_id=$2 AND delivered=FALSE AND used=FALSE AND expires_at>NOW()`, pending.ID, pending.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidPasswordReset
	}
	if _, err := tx.Exec(ctx, `UPDATE password_reset_tokens SET used=TRUE WHERE user_id=$1 AND id<$2`, pending.UserID, pending.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ConsumePasswordReset locks the account before validating the latest delivered
// code. Guesses, consumption, password changes and revocations share one transaction.
func ConsumePasswordReset(ctx context.Context, pool *pgxpool.Pool, email, codeHash, newPassword string) (int64, error) {
	if !ValidPassword(newPassword) {
		return 0, errors.New("新密码需为 8–72 字节，且包含字母和数字")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var uid int64
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE LOWER(email)=$1 AND status='active' FOR UPDATE`, email).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidPasswordReset
	}
	if err != nil {
		return 0, err
	}
	// The guessing budget is per account, not per code: counting only the
	// latest code's attempts would let a new request (60s cooldown) reset
	// the 5-attempt budget. Count failed attempts across all codes issued
	// in the last 24 hours.
	var totalAttempts int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(attempts), 0) FROM password_reset_tokens WHERE user_id = $1 AND delivered = TRUE AND created_at > NOW() - INTERVAL '24 hours'`, uid).Scan(&totalAttempts); err != nil {
		return 0, err
	}
	if totalAttempts >= PasswordResetMaxAttempts {
		return 0, ErrInvalidPasswordReset
	}
	var id int64
	var storedHash string
	var attempts int
	var used bool
	var expires time.Time
	err = tx.QueryRow(ctx, `SELECT id,code_hash,attempts,used,expires_at FROM password_reset_tokens
		WHERE user_id=$1 AND delivered=TRUE ORDER BY id DESC LIMIT 1 FOR UPDATE`, uid).Scan(&id, &storedHash, &attempts, &used, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidPasswordReset
	}
	if err != nil {
		return 0, err
	}
	if used || attempts >= PasswordResetMaxAttempts || !expires.After(time.Now()) {
		return 0, ErrInvalidPasswordReset
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(codeHash)) != 1 {
		if _, err := tx.Exec(ctx, `UPDATE password_reset_tokens SET attempts=attempts+1,used=(attempts+1 >= $2) WHERE id=$1`, id, PasswordResetMaxAttempts); err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return 0, ErrInvalidPasswordReset
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET password_hash=$1,updated_at=NOW() WHERE id=$2`, string(hash), uid); err != nil {
		return 0, err
	}
	if err := RevokePasswordCredentials(ctx, tx, uid, ""); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return uid, nil
}

// An empty keepSession revokes all sessions; normal password changes preserve
// only the caller. Pending recovery deliveries must not activate after a reset.
func RevokePasswordCredentials(ctx context.Context, tx pgx.Tx, userID int64, keepSession string) error {
	if _, err := tx.Exec(ctx, `UPDATE password_reset_tokens SET used=TRUE WHERE user_id=$1`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE user_sessions SET revoked=TRUE WHERE user_id=$1 AND ($2='' OR id::text<>$2)`, userID, keepSession); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM api_tokens WHERE user_id=$1`, userID)
	return err
}
