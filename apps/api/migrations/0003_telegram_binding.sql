-- Telegram binding: bind codes let a user link their Telegram account to
-- their image-host account from their own profile page, so pictures they
-- send to the bot are stored under their own account (private) instead of
-- the admin account. This replaces the old chat-ID whitelist.
--
-- Bind codes are one-time, 30 minutes to live, and stored only as an HMAC
-- (see security.HashResetCode), the same level as email verification
-- codes: a database leak alone cannot recover outstanding codes. A code is
-- looked up by its hash, so no plaintext is ever stored.
CREATE TABLE IF NOT EXISTS telegram_bind_codes (
    id          BIGSERIAL PRIMARY KEY,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash   CHAR(64) NOT NULL,
    used        BOOLEAN NOT NULL DEFAULT FALSE,
    expires_at  TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_tg_bind_codes_user ON telegram_bind_codes(user_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_tg_bind_codes_hash ON telegram_bind_codes(code_hash);

-- One Telegram chat binds to at most one account (chat_id is the key), and
-- one account binds to at most one chat (UNIQUE user_id); binding a new
-- chat replaces the old binding. telegram_username is a display aid only
-- and is never used for authorization.
CREATE TABLE IF NOT EXISTS telegram_bindings (
    chat_id           BIGINT PRIMARY KEY,
    user_id           BIGINT NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
    telegram_username TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
