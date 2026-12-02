-- +goose Up
-- Local accounts managed in the app (admin users panel).
--
-- users.disabled_at: set when an admin disables an account. A disabled user
-- cannot log in (local, LDAP or OIDC) and their API keys stop working; the
-- row and everything it owns stay. NULL for an active account. ADD COLUMN
-- without a default is a catalog-only change.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS disabled_at timestamptz;

-- user_password_tokens: one-time links an admin hands a local user to set the
-- first password (purpose 'setup') or a new one ('reset'). Only the SHA-256 of
-- the token is stored; the link itself is shown to the admin once. A token is
-- spent by setting used_at; issuing a new link, disabling the account or
-- setting a password spends every open token of that user. Expiry is decided
-- in Go (internal/localauth.TokenTTL) and written into expires_at.
CREATE TABLE IF NOT EXISTS user_password_tokens (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash  text NOT NULL UNIQUE,
    purpose     varchar(10) NOT NULL CHECK (purpose IN ('setup', 'reset')),
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz,
    created_by  uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- The admin list shows each user's open link; issuing a new one spends the
-- open ones. Both look up a user's unspent tokens.
CREATE INDEX IF NOT EXISTS user_password_tokens_open_idx
    ON user_password_tokens (user_id)
    WHERE used_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS user_password_tokens;
ALTER TABLE users DROP COLUMN IF EXISTS disabled_at;
