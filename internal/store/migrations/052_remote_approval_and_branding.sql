-- Migration 052: hierarchical remote access approval policy and session consent tracking (#370).
ALTER TABLE clients
    ADD COLUMN IF NOT EXISTS remote_approval_required BOOLEAN DEFAULT NULL;
ALTER TABLE sites
    ADD COLUMN IF NOT EXISTS remote_approval_required BOOLEAN DEFAULT NULL;
ALTER TABLE device_groups
    ADD COLUMN IF NOT EXISTS remote_approval_required BOOLEAN DEFAULT NULL;
ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS remote_approval_required BOOLEAN DEFAULT NULL;

ALTER TABLE remote_sessions
    ADD COLUMN IF NOT EXISTS require_approval BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS consent_decision TEXT NOT NULL DEFAULT '';

-- Grant devices.remote.approval only to the built-in admin role by default.
-- Existing custom roles and tech/readonly never gain the ability to weaken
-- end-user approval automatically.
INSERT INTO role_permissions (role_key, permission)
VALUES ('admin', 'devices.remote.approval')
ON CONFLICT DO NOTHING;
