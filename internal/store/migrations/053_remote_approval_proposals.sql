-- Migration 053: AI/MCP proposals for remote access approval policy changes (#370).
--
-- The AI / MCP assistant can propose changing remote access approval on a
-- client, site, department (group), or one or more devices (up to 500), but
-- never applies or approves the change itself. A human holding the
-- devices.remote.approval permission must review and approve it in the console;
-- at approval time the server re-checks the approver's permissions, scope, and
-- target existence before writing the policy change.
CREATE TABLE IF NOT EXISTS remote_approval_proposals (
    id          UUID PRIMARY KEY,
    scope_type  TEXT NOT NULL CHECK (scope_type IN ('client', 'site', 'group', 'agent')),
    -- For client, site, or group: target_id names the container and agent_ids is empty.
    -- For agent (single or bulk): target_id is NULL and agent_ids holds 1..500 device IDs.
    target_id   UUID,
    agent_ids   UUID[] NOT NULL DEFAULT '{}',
    -- TRUE = require approval, FALSE = explicit off override (site/group/agent only),
    -- NULL = inherit from parent (or off/default on client).
    required    BOOLEAN,
    reason      TEXT NOT NULL DEFAULT '' CHECK (char_length(reason) <= 500),
    status      TEXT NOT NULL DEFAULT 'awaiting_approval'
                CHECK (status IN ('awaiting_approval', 'approved', 'completed', 'failed', 'rejected')),
    proposed_by TEXT NOT NULL CHECK (proposed_by <> ''),
    decided_by  TEXT NOT NULL DEFAULT '',
    result      JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL DEFAULT now() + interval '7 days',
    decided_at  TIMESTAMPTZ,
    CHECK (
        (scope_type IN ('client', 'site', 'group') AND target_id IS NOT NULL AND cardinality(agent_ids) = 0)
        OR
        (scope_type = 'agent' AND target_id IS NULL AND cardinality(agent_ids) BETWEEN 1 AND 500)
    ),
    CHECK (scope_type <> 'client' OR required IS DISTINCT FROM FALSE),
    CHECK (status = 'awaiting_approval' OR decided_by <> '')
);

CREATE INDEX IF NOT EXISTS idx_remote_approval_proposals_awaiting
    ON remote_approval_proposals (created_at DESC) WHERE status = 'awaiting_approval';
CREATE INDEX IF NOT EXISTS idx_remote_approval_proposals_proposer_awaiting
    ON remote_approval_proposals (proposed_by, created_at DESC) WHERE status = 'awaiting_approval';
CREATE INDEX IF NOT EXISTS idx_remote_approval_proposals_created
    ON remote_approval_proposals (created_at DESC);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'openrmm_app') THEN
        GRANT SELECT, INSERT, UPDATE ON remote_approval_proposals TO openrmm_app;
    END IF;
END $$;
