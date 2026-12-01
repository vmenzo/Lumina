-- Email verification for password-registered accounts.
--
-- This is a new project with no pre-existing users, so there is nothing
-- to backfill: the column simply defaults to unverified, and every new
-- registration starts unverified until its email is confirmed. OAuth
-- accounts are verified at creation instead, because the upstream
-- provider already verified their email.
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified BOOLEAN NOT NULL DEFAULT FALSE;

-- Verification codes mirror password_reset_tokens: the 6-digit code is
-- stored only as an HMAC (see security.HashResetCode), so a database leak
-- alone cannot recover outstanding codes. `delivered` is FALSE until the
-- mail is actually sent, so a failed send never activates a code.
CREATE TABLE IF NOT EXISTS email_verification_codes (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email       VARCHAR(255) NOT NULL,
    code_hash   CHAR(64) NOT NULL,
    used        BOOLEAN NOT NULL DEFAULT FALSE,
    expires_at  TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    attempts    INT NOT NULL DEFAULT 0,
    delivered   BOOLEAN NOT NULL DEFAULT TRUE
);
CREATE INDEX IF NOT EXISTS idx_email_verify_user_latest ON email_verification_codes(user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_email_verify_email ON email_verification_codes(email, created_at DESC);
