-- +goose Up
-- users.session_version: the generation of a user's sessions. Every token
-- carries the generation it was issued under (JWT claim "sv"), and the auth
-- middleware accepts a token only while its generation is the row's current
-- one. A password set or change, a role change, a rename, a disable and an
-- OIDC back-channel logout raise it in the same statement or transaction as
-- the change, so a rolled-back change revokes nothing and a token issued
-- under the old generation stays refused however login and change
-- interleave (internal/auth/session_version.go). The Redis cutoff
-- (auth.Blacklist) stays the cross-process fast path; it no longer decides
-- alone, so its eviction cannot revive a revoked session.
--
-- Existing rows start at 0, the generation a token issued before this
-- migration (no "sv" claim) is held to. ADD COLUMN with a constant default
-- is a catalog-only change; no index — every read is by primary key.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS session_version bigint NOT NULL DEFAULT 0;

-- The same rule for every writer, not only this version's Go code: a server
-- of the previous version during a rolling upgrade, ad-hoc SQL. An UPDATE
-- that changes what a token stands for — the password hash, the role, the
-- username, or disables the account (disabled_at NULL → set) — raises the
-- generation by one, unless the statement set session_version itself (the
-- application's own bumps, which stay explicit; the trigger is a no-op for
-- them, so nothing is raised twice). Profile fields, an enable, external_id
-- and auth_method (the OIDC link) leave it.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION users_bump_session_version() RETURNS trigger AS $$
BEGIN
    IF NEW.session_version = OLD.session_version AND (
           NEW.password_hash IS DISTINCT FROM OLD.password_hash
        OR NEW.role IS DISTINCT FROM OLD.role
        OR NEW.username IS DISTINCT FROM OLD.username
        OR (OLD.disabled_at IS NULL AND NEW.disabled_at IS NOT NULL)) THEN
        NEW.session_version := OLD.session_version + 1;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

DROP TRIGGER IF EXISTS users_bump_session_version_trg ON users;
CREATE TRIGGER users_bump_session_version_trg
    BEFORE UPDATE ON users
    FOR EACH ROW
    EXECUTE FUNCTION users_bump_session_version();

-- +goose Down
DROP TRIGGER IF EXISTS users_bump_session_version_trg ON users;
DROP FUNCTION IF EXISTS users_bump_session_version();
ALTER TABLE users DROP COLUMN IF EXISTS session_version;
