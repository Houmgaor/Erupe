-- Persistent audit trail for operator mutations (#53 phase 3).
--
-- s.audit logged mutations through zap only, so answering "who kicked this
-- player yesterday?" meant grepping rotated logs, if they were kept at all.
-- Every operator mutation and every API key event now also lands here, and
-- GET /v2/admin/audit reads it back.
--
--   actor_id    the user ID whose credential performed the action; NULL when
--               it is not attributable (an internal action with no request).
--   key_id      the API key used, NULL when a session token was used. ON
--               DELETE SET NULL so revoking a key keeps its history.
--   detail      a short, already-summarised payload (never a secret, never a
--               password or a token).
--
-- No foreign key on actor_id: an audit row must outlive the account it names.

CREATE TABLE IF NOT EXISTS public.admin_audit (
    id         BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_id   INTEGER,
    key_id     INTEGER REFERENCES public.api_keys(id) ON DELETE SET NULL,
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '',
    remote     TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS admin_audit_created_at_idx ON public.admin_audit (created_at DESC);
CREATE INDEX IF NOT EXISTS admin_audit_actor_id_idx ON public.admin_audit (actor_id);
