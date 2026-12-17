-- Offline Ed25519 script signatures (issue #349 Phase 3).
--
-- Operators who configure endpoints with signed_elevated_only or
-- allow_adhoc_scripts=false sign library scripts offline with rmm-sign and
-- attach the signature here. Like an AI release, a signature is bound to the
-- script's content hash (shell, body, declared parameters, variables and
-- execution_mode): editing any of those revokes the signature in the same
-- UPDATE statement.
--
-- Jobs created from a signed library script snapshot the signature and the
-- signed parameter/variable declarations at creation time so the endpoint can
-- cryptographically verify both the script content and its runtime inputs
-- locally, even against a compromised server.
ALTER TABLE scripts
    ADD COLUMN IF NOT EXISTS signature   TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS signed_hash TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS signed_by   TEXT,
    ADD COLUMN IF NOT EXISTS signed_at   TIMESTAMPTZ;

ALTER TABLE jobs
    ADD COLUMN IF NOT EXISTS script_signature  TEXT  NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS script_param_defs JSONB NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS script_var_names  JSONB NOT NULL DEFAULT '[]';
