package worker

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"lumina-imagehost/internal/security"
)

// Telegram binding replaces the old chat-ID whitelist: a user generates a
// one-time bind code in their own profile page and sends "/bind <code>" to
// the bot. The bot then links that Telegram chat to the user's account, so
// pictures sent to the bot are stored under the user's own account
// (private) instead of the admin account.
//
// Bind codes use the same security level as email verification codes:
// 8 characters from the short-code alphabet (~47 bits, not enumerable),
// HMAC-stored with the server secret (see security.HashResetCode), 30
// minutes to live, and a 60-second cooldown between generations. No
// per-code guess budget is needed: unlike 6-digit codes, an 8-character
// code cannot be enumerated.
const (
	telegramBindCodeLength         = 8
	telegramBindCodeTTLMinutes     = 30
	telegramBindCodeCooldownSecond = 60
)

var (
	// ErrTelegramBindCooldown is returned when a code was generated too
	// recently; the caller can read the remaining seconds from the
	// resend-after value.
	ErrTelegramBindCooldown = errors.New("绑定码刚生成过，请稍后再试")
	// ErrTelegramBindInvalidCode covers missing, expired and already-used codes.
	ErrTelegramBindInvalidCode = errors.New("绑定码无效或已过期，请在个人设置里重新生成")
	// ErrTelegramBindChatTaken means the Telegram account is already
	// bound to a different image-host account.
	ErrTelegramBindChatTaken = errors.New("这个 Telegram 账号已经绑定了其他账号，请先解绑")
)

// TelegramBinding is one linked Telegram chat.
type TelegramBinding struct {
	ChatID           int64     `json:"chat_id"`
	UserID           int64     `json:"user_id"`
	Username         string    `json:"username"`
	TelegramUsername string    `json:"telegram_username"`
	CreatedAt        time.Time `json:"created_at"`
}

// TelegramBindOutcome reports what ConsumeTelegramBindCode did.
type TelegramBindOutcome int

const (
	// TelegramBindOK is a fresh binding.
	TelegramBindOK TelegramBindOutcome = iota
	// TelegramBindAlreadyBound means the chat was already bound to this
	// same user; the code is still consumed.
	TelegramBindAlreadyBound
)

// GenerateTelegramBindCode creates a fresh one-time bind code for a user.
// Older unused codes for the user are invalidated, so only the latest
// code works. During the 60-second cooldown it returns
// ErrTelegramBindCooldown with the remaining seconds and no code.
func GenerateTelegramBindCode(ctx context.Context, pool *pgxpool.Pool, secret string, userID int64) (code string, expiresAt time.Time, resendAfter int, err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return "", time.Time{}, 0, err
	}
	defer tx.Rollback(ctx)
	var lastCreated time.Time
	err = tx.QueryRow(ctx, `SELECT created_at FROM telegram_bind_codes
		WHERE user_id = $1 AND used = FALSE AND expires_at > NOW()
		ORDER BY id DESC LIMIT 1 FOR UPDATE`, userID).Scan(&lastCreated)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, 0, err
	}
	if err == nil {
		if remain := telegramBindCodeCooldownSecond - int(time.Since(lastCreated).Seconds()); remain > 0 {
			return "", time.Time{}, remain, ErrTelegramBindCooldown
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE telegram_bind_codes SET used = TRUE WHERE user_id = $1 AND used = FALSE`, userID); err != nil {
		return "", time.Time{}, 0, err
	}
	code = tgRandomCode(telegramBindCodeLength)
	expiresAt = time.Now().Add(telegramBindCodeTTLMinutes * time.Minute)
	hash := security.HashResetCode(secret, code)
	if err := tx.QueryRow(ctx, `INSERT INTO telegram_bind_codes(user_id, code_hash, expires_at)
		VALUES($1, $2, $3) RETURNING expires_at`, userID, hash, expiresAt).Scan(&expiresAt); err != nil {
		return "", time.Time{}, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", time.Time{}, 0, err
	}
	return code, expiresAt, 0, nil
}

// ConsumeTelegramBindCode validates a code presented to the bot and links
// the chat to the code owner's account. Binding a new chat replaces the
// user's old binding; a chat already bound to someone else is rejected
// and the code stays usable.
func ConsumeTelegramBindCode(ctx context.Context, pool *pgxpool.Pool, secret, code string, chatID int64, telegramUsername string) (userID int64, outcome TelegramBindOutcome, err error) {
	hash := security.HashResetCode(secret, code)
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, TelegramBindOK, err
	}
	defer tx.Rollback(ctx)
	var codeID int64
	var ownerID int64
	err = tx.QueryRow(ctx, `SELECT id, user_id FROM telegram_bind_codes
		WHERE code_hash = $1 AND used = FALSE AND expires_at > NOW()
		ORDER BY id DESC LIMIT 1 FOR UPDATE`, hash).Scan(&codeID, &ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, TelegramBindOK, ErrTelegramBindInvalidCode
	}
	if err != nil {
		return 0, TelegramBindOK, err
	}
	var boundUser int64
	alreadyBound := false
	err = tx.QueryRow(ctx, `SELECT user_id FROM telegram_bindings WHERE chat_id = $1 FOR UPDATE`, chatID).Scan(&boundUser)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, TelegramBindOK, err
	}
	if err == nil {
		if boundUser != ownerID {
			return 0, TelegramBindOK, ErrTelegramBindChatTaken
		}
		alreadyBound = true
	}
	if _, err := tx.Exec(ctx, `UPDATE telegram_bind_codes SET used = TRUE WHERE id = $1`, codeID); err != nil {
		return 0, TelegramBindOK, err
	}
	if alreadyBound {
		return ownerID, TelegramBindAlreadyBound, tx.Commit(ctx)
	}
	// Replace any old binding of this user, then link the new chat.
	if _, err := tx.Exec(ctx, `DELETE FROM telegram_bindings WHERE user_id = $1`, ownerID); err != nil {
		return 0, TelegramBindOK, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO telegram_bindings(chat_id, user_id, telegram_username)
		VALUES($1, $2, $3)`, chatID, ownerID, telegramUsername); err != nil {
		return 0, TelegramBindOK, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, TelegramBindOK, err
	}
	return ownerID, TelegramBindOK, nil
}

// LookupTelegramBindingByChat returns the account bound to a chat, if any.
func LookupTelegramBindingByChat(ctx context.Context, pool *pgxpool.Pool, chatID int64) (userID int64, ok bool, err error) {
	err = pool.QueryRow(ctx, `SELECT user_id FROM telegram_bindings WHERE chat_id = $1`, chatID).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return userID, true, nil
}

// GetTelegramBindingByUser returns the chat bound to a user, if any.
func GetTelegramBindingByUser(ctx context.Context, pool *pgxpool.Pool, userID int64) (*TelegramBinding, error) {
	var b TelegramBinding
	b.UserID = userID
	err := pool.QueryRow(ctx, `SELECT chat_id, telegram_username, created_at
		FROM telegram_bindings WHERE user_id = $1`, userID).Scan(&b.ChatID, &b.TelegramUsername, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// UnbindTelegramByUser removes a user's binding and invalidates their
// outstanding bind codes, so a stale code cannot re-link someone else's
// chat to this account after unbinding. It reports whether a binding
// existed.
func UnbindTelegramByUser(ctx context.Context, pool *pgxpool.Pool, userID int64) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM telegram_bindings WHERE user_id = $1`, userID)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE telegram_bind_codes SET used = TRUE WHERE user_id = $1 AND used = FALSE`, userID); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// UnbindTelegramByChat removes the binding of one chat. It reports
// whether a binding existed.
func UnbindTelegramByChat(ctx context.Context, pool *pgxpool.Pool, chatID int64) (bool, error) {
	tag, err := pool.Exec(ctx, `DELETE FROM telegram_bindings WHERE chat_id = $1`, chatID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ListTelegramBindings returns every binding with the linked account's
// username, newest first, for the admin console.
func ListTelegramBindings(ctx context.Context, pool *pgxpool.Pool) ([]TelegramBinding, error) {
	rows, err := pool.Query(ctx, `
		SELECT b.chat_id, b.user_id, u.username, b.telegram_username, b.created_at
		FROM telegram_bindings b JOIN users u ON u.id = b.user_id
		ORDER BY b.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TelegramBinding{}
	for rows.Next() {
		var b TelegramBinding
		if err := rows.Scan(&b.ChatID, &b.UserID, &b.Username, &b.TelegramUsername, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
