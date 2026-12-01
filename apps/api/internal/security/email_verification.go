package security

import (
	"context"
	"crypto/subtle"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Email verification codes use the same security level as password reset
// codes: 6 digits, HMAC-stored (see HashResetCode), 30 minutes to live,
// 60 seconds between sends, and a 5-guess budget per account per 24 hours
// that a new code does not reset.
const EmailVerificationCooldownSeconds = 60
const EmailVerificationMaxAttempts = 5
const EmailVerificationTTLMinutes = 30

var ErrInvalidEmailVerification = errors.New("验证码无效、已过期或尝试次数已用完，请重新发送")
var ErrEmailAlreadyVerified = errors.New("该邮箱已完成验证，请直接登录")

type PendingEmailVerification struct {
	ID       int64
	UserID   int64
	Username string
}

// ReserveEmailVerification serializes requests across IPs and API instances.
// A pending code does not invalidate the last delivered code until mail
// succeeds. A nil pending with a nil error means "cooling down, try later".
func ReserveEmailVerification(ctx context.Context, pool *pgxpool.Pool, userID int64, email, codeHash string) (*PendingEmailVerification, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var pending PendingEmailVerification
	err = tx.QueryRow(ctx, `SELECT id, username FROM users WHERE id = $1 AND status = 'active' FOR UPDATE`, userID).Scan(&pending.UserID, &pending.Username)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var verified bool
	if err := tx.QueryRow(ctx, `SELECT email_verified FROM users WHERE id = $1`, userID).Scan(&verified); err != nil {
		return nil, err
	}
	if verified {
		return nil, ErrEmailAlreadyVerified
	}
	var cooling bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM email_verification_codes WHERE user_id=$1 AND created_at > NOW()-INTERVAL '60 seconds')`, userID).Scan(&cooling)
	if err != nil {
		return nil, err
	}
	if cooling {
		return nil, nil
	}
	err = tx.QueryRow(ctx, `INSERT INTO email_verification_codes(user_id,email,code_hash,expires_at,delivered)
		VALUES($1,$2,$3,NOW()+INTERVAL '30 minutes',FALSE) RETURNING id`, userID, email, codeHash).Scan(&pending.ID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &pending, nil
}

func ActivateEmailVerification(ctx context.Context, pool *pgxpool.Pool, pending *PendingEmailVerification) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var verified bool
	if err := tx.QueryRow(ctx, `SELECT email_verified FROM users WHERE id=$1 AND status='active' FOR UPDATE`, pending.UserID).Scan(&verified); err != nil {
		return err
	}
	if verified {
		return ErrEmailAlreadyVerified
	}
	tag, err := tx.Exec(ctx, `UPDATE email_verification_codes SET delivered=TRUE WHERE id=$1 AND user_id=$2 AND delivered=FALSE AND used=FALSE AND expires_at>NOW()`, pending.ID, pending.UserID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrInvalidEmailVerification
	}
	if _, err := tx.Exec(ctx, `UPDATE email_verification_codes SET used=TRUE WHERE user_id=$1 AND id<$2`, pending.UserID, pending.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ConsumeEmailVerification locks the account before validating the latest
// delivered code. On a match it marks the email verified and the code used
// in the same transaction; a wrong guess consumes one attempt from the
// per-account 24-hour budget.
func ConsumeEmailVerification(ctx context.Context, pool *pgxpool.Pool, email, codeHash string) (int64, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var uid int64
	var verified bool
	err = tx.QueryRow(ctx, `SELECT id, email_verified FROM users WHERE LOWER(email)=$1 AND status='active' FOR UPDATE`, email).Scan(&uid, &verified)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidEmailVerification
	}
	if err != nil {
		return 0, err
	}
	if verified {
		return 0, ErrEmailAlreadyVerified
	}
	// The guessing budget is per account, not per code: counting only the
	// latest code's attempts would let a new request (60s cooldown) reset
	// the 5-attempt budget.
	var totalAttempts int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(attempts), 0) FROM email_verification_codes WHERE user_id = $1 AND delivered = TRUE AND created_at > NOW() - INTERVAL '24 hours'`, uid).Scan(&totalAttempts); err != nil {
		return 0, err
	}
	if totalAttempts >= EmailVerificationMaxAttempts {
		return 0, ErrInvalidEmailVerification
	}
	var id int64
	var storedHash string
	var attempts int
	var used bool
	var expires time.Time
	err = tx.QueryRow(ctx, `SELECT id,code_hash,attempts,used,expires_at FROM email_verification_codes
		WHERE user_id=$1 AND delivered=TRUE ORDER BY id DESC LIMIT 1 FOR UPDATE`, uid).Scan(&id, &storedHash, &attempts, &used, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrInvalidEmailVerification
	}
	if err != nil {
		return 0, err
	}
	if used || attempts >= EmailVerificationMaxAttempts || !expires.After(time.Now()) {
		return 0, ErrInvalidEmailVerification
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(codeHash)) != 1 {
		if _, err := tx.Exec(ctx, `UPDATE email_verification_codes SET attempts=attempts+1,used=(attempts+1 >= $2) WHERE id=$1`, id, EmailVerificationMaxAttempts); err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		return 0, ErrInvalidEmailVerification
	}
	if _, err := tx.Exec(ctx, `UPDATE email_verification_codes SET used=TRUE WHERE id=$1`, id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET email_verified=TRUE, updated_at=NOW() WHERE id=$1`, uid); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return uid, nil
}
