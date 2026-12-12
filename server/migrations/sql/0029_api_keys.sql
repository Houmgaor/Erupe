-- Scoped API keys for the operator surface (#53 phase 2.1).
--
-- Until now a CLI or a daemon had to reuse a player session token from
-- /v2/login, which puts a game credential in a shell history or a config file
-- and cannot be revoked without logging the player out. An API key is a
-- separate credential, named, scope-restricted, audited and revocable.
--
--   token_hash  SHA-256, hex, of the plaintext token. The plaintext is shown
--               once at creation and never stored, never logged and never
--               returned again. A random 256-bit token needs no slow hash:
--               there is nothing to brute-force, unlike a user password.
--   prefix      the first characters of the plaintext token, kept so an
--               operator can tell two keys apart in the list without being
--               able to reconstruct either.
--   scopes      comma-separated list from a fixed vocabulary (see
--               scopes.go); empty means "no scope", which is useless on
--               purpose so a mistake cannot grant everything.
--   last_used_at  best effort, updated at most once a minute per key so a
--               polling dashboard does not write to the database on every
--               request.
--
-- user_id references users(id) with ON DELETE CASCADE: deleting the account
-- revokes its keys. An admin scope still requires users.op at request time,
-- so demoting a user disables their keys without deleting them.

CREATE TABLE IF NOT EXISTS public.api_keys (
    id           SERIAL PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES public.users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    prefix       TEXT NOT NULL,
    scopes       TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    expires_at   TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS api_keys_user_id_idx ON public.api_keys (user_id);
