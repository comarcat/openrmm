-- RMM-AI database schema (PostgreSQL)
-- Current canonical schema snapshot. Versioned migrations live in internal/store/migrations.

-- ===================== Identity / RBAC =====================

CREATE TABLE IF NOT EXISTS users (
    id            UUID PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'tech', -- role key: admin | tech | readonly | custom
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS roles (
    role_key    TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    system      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS role_permissions (
    role_key   TEXT NOT NULL REFERENCES roles(role_key) ON DELETE CASCADE,
    permission TEXT NOT NULL,
    PRIMARY KEY (role_key, permission)
);

INSERT INTO roles (role_key, name, description, system) VALUES
    ('readonly', 'Read-only', 'View devices, clients, sites, and start remote desktop sessions.', TRUE),
    ('tech', 'Technician', 'Operate the fleet: jobs, alerts, scripts, patches, reports, and remote tools.', TRUE),
    ('admin', 'Administrator', 'Full access to every module and administrative setting.', TRUE)
ON CONFLICT (role_key) DO UPDATE SET
    name = EXCLUDED.name,
    description = EXCLUDED.description,
    system = TRUE;

INSERT INTO role_permissions (role_key, permission)
SELECT 'readonly', permission FROM (VALUES
    ('devices.view'), ('devices.remote'), ('clients.view')
) AS p(permission)
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_key, permission)
SELECT 'tech', permission FROM (VALUES
    ('ai_chat.use'), ('mcp.use'),
    ('alerts.view'), ('alerts.manage'),
    ('jobs.view'), ('jobs.create'), ('jobs.manage'),
    ('checks.view'),
    ('tasks.view'),
    ('policies.view'),
    ('scripts.view'),
    ('patches.view'), ('patches.manage'),
    ('devices.view'), ('devices.manage'), ('devices.remote'), ('devices.files'), ('devices.terminal'),
    ('clients.view'),
    ('reports.view')
) AS p(permission)
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_key, permission)
SELECT 'admin', permission FROM (VALUES
    ('ai_chat.use'), ('mcp.use'),
    ('alerts.view'), ('alerts.manage'),
    ('jobs.view'), ('jobs.create'), ('jobs.manage'),
    ('checks.view'), ('checks.manage'),
    ('tasks.view'), ('tasks.manage'),
    ('policies.view'), ('policies.manage'),
    ('scripts.view'), ('scripts.manage'),
    ('patches.view'), ('patches.manage'), ('patches.policies.manage'),
    ('devices.view'), ('devices.manage'), ('devices.delete'), ('devices.remote'), ('devices.files'), ('devices.terminal'), ('devices.remote.share'), ('devices.remote.approval'),
    ('clients.view'), ('clients.manage'),
    ('reports.view'), ('audit.view'),
    ('settings.manage'), ('enrollment.manage'), ('api_tokens.manage'), ('users.manage'), ('users.email.manage'), ('roles.manage'),
    ('ai.autonomy.query'), ('ai.autonomy.run'), ('mcp.autonomy.query'), ('mcp.autonomy.run'),
    ('ai.autonomy.manage')
) AS p(permission)
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (role_key, permission)
SELECT role_key, 'jobs.create'
FROM role_permissions
WHERE permission='jobs.manage'
ON CONFLICT DO NOTHING;

-- Per-user TOTP two-factor. Secret is AES-GCM encrypted at rest (enc:v1:…).
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_secret  TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_enabled BOOLEAN NOT NULL DEFAULT false;
-- A replacement secret remains pending until it is confirmed. The active
-- secret and enabled flag are never weakened during rotation.
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_pending_secret TEXT;

-- The user's address: where their alerts are delivered, and where a password
-- reset link is sent. Optional, so console-only accounts keep working.
--
-- Because a reset resolves an account through it, this is an authentication
-- factor and not merely a contact detail: it is unique, and only
-- users.email.manage may change it (see migration 004).
ALTER TABLE users ADD COLUMN IF NOT EXISTS email TEXT;

-- Case-insensitive uniqueness, but only for users that actually have an address.
CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_key
    ON users (lower(email)) WHERE email IS NOT NULL AND email <> '';

-- Disabling a user, as an alternative to deleting one: access stops, the record
-- of what the account did survives. A timestamp rather than a boolean, because
-- "when was access withdrawn" is the question an incident review asks.
ALTER TABLE users ADD COLUMN IF NOT EXISTS disabled_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_users_disabled
    ON users (disabled_at) WHERE disabled_at IS NOT NULL;

-- One-time 2FA recovery codes. Stored hashed (SHA-256); single-use (used_at set
-- on consumption). Used to log in when the authenticator is lost.
CREATE TABLE IF NOT EXISTS user_recovery_codes (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_recovery_user ON user_recovery_codes(user_id);

CREATE TABLE IF NOT EXISTS sessions (
    id          UUID PRIMARY KEY,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash  TEXT NOT NULL UNIQUE,
    expires_at  TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS api_tokens (
    id          UUID PRIMARY KEY,
    token_hash  TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL DEFAULT '',
    role        TEXT NOT NULL DEFAULT 'admin',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Bind an API token (e.g. an MCP connector) to a user so it inherits that
-- user's access scope. NULL = unscoped (full, current behavior).
ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS user_id UUID REFERENCES users(id) ON DELETE CASCADE;
-- Optional expiry: an expired token stops authenticating (checked in APITokenRole).
-- NULL = never expires (current behavior). Short-lived tokens shrink the blast
-- radius of a leaked MCP connector secret (esp. for public/cloud exposure).
ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;

-- Per-user access scope. A user with NO rows has full access (all clients);
-- any rows restrict the user to the union of those client/site/group/agent subtrees.
-- Scopes apply to every non-admin role; admins always have full access.
CREATE TABLE IF NOT EXISTS user_scopes (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope_type TEXT NOT NULL, -- client | site | group | agent
    scope_id   UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (user_id, scope_type, scope_id)
);
CREATE INDEX IF NOT EXISTS idx_user_scopes_user ON user_scopes(user_id);
-- scope_id is polymorphic, so no foreign key can cover it. Triggers on each
-- referenced table stand in for one — see migration 006. Without them a deleted
-- device leaves a row that the scope editor cannot draw and that makes every
-- subsequent save for that user fail validation. Accounts left with no rows at
-- all are disabled rather than promoted to full fleet access.

-- Editable instance configuration. Secret values are encrypted by the server
-- before storage and are never returned by the API.
CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '',
    is_secret  BOOLEAN NOT NULL DEFAULT false,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- ===================== Org hierarchy (Client -> Site -> Agent) =====================

CREATE TABLE IF NOT EXISTS clients (
    id          UUID PRIMARY KEY,
    name        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sites (
    id          UUID PRIMARY KEY,
    client_id   UUID NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_sites_client ON sites(client_id);

-- A device group is a DEPARTMENT under a site (Empresa > Site > Departamento).
-- site_id binds it to the hierarchy so a group never spans companies/sites.
CREATE TABLE IF NOT EXISTS device_groups (
    id          UUID PRIMARY KEY,
    name        TEXT NOT NULL,
    site_id     UUID REFERENCES sites(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE device_groups ADD COLUMN IF NOT EXISTS site_id UUID REFERENCES sites(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS idx_device_groups_site ON device_groups(site_id);

CREATE TABLE IF NOT EXISTS agents (
    id           UUID PRIMARY KEY,
    hostname     TEXT NOT NULL DEFAULT '',
    description  TEXT NOT NULL DEFAULT '',
    os           TEXT NOT NULL DEFAULT '',
    arch         TEXT NOT NULL DEFAULT '',
    version      TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'offline',
    token_hash   TEXT NOT NULL,
    site_id      UUID REFERENCES sites(id) ON DELETE SET NULL,
    group_id     UUID REFERENCES device_groups(id) ON DELETE SET NULL,
    tags         TEXT[] NOT NULL DEFAULT '{}',
    mesh_id      TEXT,
    token_rotation_canceling BOOLEAN NOT NULL DEFAULT FALSE,
    last_seen    TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- For pre-existing installs:
ALTER TABLE agents ADD COLUMN IF NOT EXISTS site_id UUID REFERENCES sites(id) ON DELETE SET NULL;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS note        TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN IF NOT EXISTS pending_token_hash TEXT;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS token_rotation_id TEXT;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS pending_token_expires_at TIMESTAMPTZ;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS token_rotation_canceling BOOLEAN NOT NULL DEFAULT FALSE;
CREATE TABLE IF NOT EXISTS enroll_tokens (
    id          UUID PRIMARY KEY,
    token       TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    site_id     UUID REFERENCES sites(id) ON DELETE SET NULL,
    uses_left   INTEGER NOT NULL DEFAULT 1,
    expires_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE enroll_tokens ADD COLUMN IF NOT EXISTS site_id UUID REFERENCES sites(id) ON DELETE SET NULL;

-- The token also carries the department, so an agent enrols straight into one
-- instead of landing on the site and being moved by hand. A department belongs
-- to exactly one site and an agent's must be its own site's, so the pair has to
-- be consistent; a trigger refuses it otherwise (migration 010).
ALTER TABLE enroll_tokens ADD COLUMN IF NOT EXISTS group_id UUID
    REFERENCES device_groups(id) ON DELETE SET NULL;

-- ===================== Scripts & Jobs =====================

CREATE TABLE IF NOT EXISTS scripts (
    id           UUID PRIMARY KEY,
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    category     TEXT NOT NULL DEFAULT '',
    shell        TEXT NOT NULL DEFAULT 'bash',
    body         TEXT NOT NULL DEFAULT '',
    default_args TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The catalogue of script categories. scripts.category keeps the name rather
-- than a foreign key: this table exists so a category can be named before any
-- script is filed under it, not to own the relationship. Listing unions both, so
-- a name only a script carries is still visible. See migration 007.
CREATE TABLE IF NOT EXISTS script_categories (
    id         UUID PRIMARY KEY,
    name       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Case-insensitive: "Networking" and "networking" are the same category to
-- everyone except a byte comparison.
CREATE UNIQUE INDEX IF NOT EXISTS script_categories_name_key
    ON script_categories (lower(name));

CREATE TABLE IF NOT EXISTS jobs (
    id                UUID PRIMARY KEY,
    agent_id          UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    type              TEXT NOT NULL DEFAULT 'run_script',
    description       TEXT NOT NULL DEFAULT '',
    shell             TEXT NOT NULL DEFAULT 'bash',
    script            TEXT NOT NULL DEFAULT '',
    status            TEXT NOT NULL DEFAULT 'awaiting_approval',
    requires_approval BOOLEAN NOT NULL DEFAULT true,
    created_by        TEXT NOT NULL DEFAULT '',
    approved_by       TEXT,
    task_id           UUID,
    batch_id          UUID,
    exit_code         INTEGER,
    stdout            TEXT NOT NULL DEFAULT '',
    stderr            TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_jobs_agent ON jobs(agent_id);
CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status);
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS task_id UUID;
CREATE INDEX IF NOT EXISTS idx_jobs_task ON jobs(task_id);
-- Bulk/mass-deployment grouping: jobs created together share a batch_id.
-- (ADD COLUMN before the index so it works on pre-existing jobs tables too.)
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS batch_id UUID;
CREATE INDEX IF NOT EXISTS idx_jobs_batch ON jobs(batch_id);

-- ===================== Inventory =====================

CREATE TABLE IF NOT EXISTS inventory (
    agent_id     UUID PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
    data         JSONB NOT NULL DEFAULT '{}',
    collected_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Speeds up the inventory reports' JSONB lookups (software/hardware aggregation).
CREATE INDEX IF NOT EXISTS idx_inventory_data ON inventory USING gin (data);

-- ===================== Policies =====================

CREATE TABLE IF NOT EXISTS policies (
    id          UUID PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- AI provenance. proposed_by is permanent ('' = a person authored it);
    -- approved_by names whoever reviewed it. See migration 010.
    proposed_by TEXT NOT NULL DEFAULT '',
    approved_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_policies_awaiting_review ON policies (created_at DESC)
    WHERE proposed_by <> '' AND approved_by = '';

-- A policy is attached to a scope: an agent, a site, or a client. Agents inherit
-- every policy whose scope covers them.
CREATE TABLE IF NOT EXISTS policy_assignments (
    id          UUID PRIMARY KEY,
    policy_id   UUID NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    scope_type  TEXT NOT NULL, -- client | site | agent
    scope_id    UUID NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_policy_assign_scope ON policy_assignments(scope_type, scope_id);

-- ===================== Checks (monitoring) =====================
-- A check is owned either directly by an agent (agent_id) or by a policy
-- (policy_id). Exactly one of the two is set.

CREATE TABLE IF NOT EXISTS checks (
    id              UUID PRIMARY KEY,
    agent_id        UUID REFERENCES agents(id) ON DELETE CASCADE,
    policy_id       UUID REFERENCES policies(id) ON DELETE CASCADE,
    type            TEXT NOT NULL, -- diskspace | memory | cpuload | ping | winservice | script
    name            TEXT NOT NULL DEFAULT '',
    config          JSONB NOT NULL DEFAULT '{}',
    warn_threshold  DOUBLE PRECISION,
    err_threshold   DOUBLE PRECISION,
    interval_sec    INTEGER NOT NULL DEFAULT 300,
    enabled         BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    failure_count   INTEGER NOT NULL DEFAULT 2
                        CONSTRAINT checks_failure_count_valid CHECK (failure_count BETWEEN 1 AND 100),
    recovery_count  INTEGER NOT NULL DEFAULT 2
                        CONSTRAINT checks_recovery_count_valid CHECK (recovery_count BETWEEN 1 AND 100),
    hysteresis      DOUBLE PRECISION NOT NULL DEFAULT 2
                        CONSTRAINT checks_hysteresis_valid CHECK (hysteresis BETWEEN 0 AND 100),
    cooldown_sec    INTEGER NOT NULL DEFAULT 300
                        CONSTRAINT checks_cooldown_valid CHECK (cooldown_sec BETWEEN 0 AND 604800),
    timeout_sec     INTEGER NOT NULL DEFAULT 180
                        CONSTRAINT checks_timeout_valid CHECK (timeout_sec BETWEEN 5 AND 86400),
    proposed_by     TEXT NOT NULL DEFAULT '',
    approved_by     TEXT NOT NULL DEFAULT '',
    -- Added by migration 040, so it stays last: ADD COLUMN appends.
    timeout_policy  TEXT NOT NULL DEFAULT 'count'
                        CONSTRAINT checks_timeout_policy_valid CHECK (timeout_policy IN ('count', 'ignore')),
    -- An AI proposal nobody has reviewed must not be enabled: the scheduler
    -- selects WHERE enabled, so this keeps it from ever running unseen.
    CONSTRAINT checks_unreviewed_proposal_disabled
        CHECK (proposed_by = '' OR approved_by <> '' OR NOT enabled)
);
CREATE INDEX IF NOT EXISTS idx_checks_agent ON checks(agent_id);
CREATE INDEX IF NOT EXISTS idx_checks_awaiting_review ON checks (created_at DESC)
    WHERE proposed_by <> '' AND approved_by = '';
CREATE INDEX IF NOT EXISTS idx_checks_policy ON checks(policy_id);

CREATE TABLE IF NOT EXISTS check_executions (
    id            UUID PRIMARY KEY,
    check_id      UUID NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    agent_id      UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    status        TEXT NOT NULL DEFAULT 'pending'
                      CONSTRAINT check_executions_status_valid
                      CHECK (status IN ('pending', 'completed', 'timed_out', 'canceled')),
    dispatched_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deadline_at   TIMESTAMPTZ NOT NULL,
    completed_at  TIMESTAMPTZ,
    timeout_effect TEXT NOT NULL DEFAULT ''
                      CONSTRAINT check_executions_timeout_effect_valid
                      CHECK (timeout_effect IN ('', 'counted', 'ignored')),
    CONSTRAINT check_executions_deadline_valid CHECK (deadline_at >= dispatched_at)
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_check_execution_pending
    ON check_executions(check_id, agent_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_check_executions_deadline
    ON check_executions(deadline_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_check_executions_history
    ON check_executions(check_id, agent_id, dispatched_at DESC);

-- Per-(check, agent) latest status + history.
CREATE TABLE IF NOT EXISTS check_results (
    id          UUID PRIMARY KEY,
    check_id    UUID NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    agent_id    UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    status      TEXT NOT NULL, -- passing | warning | failing
    value       DOUBLE PRECISION,
    output      TEXT NOT NULL DEFAULT '',
    ran_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    execution_id UUID REFERENCES check_executions(id) ON DELETE SET NULL
);
CREATE INDEX IF NOT EXISTS idx_check_results_lookup ON check_results(check_id, agent_id, ran_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS uq_check_results_execution
    ON check_results(execution_id) WHERE execution_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS check_states (
    check_id              UUID NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    agent_id              UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    status                TEXT NOT NULL DEFAULT 'unknown'
                               CONSTRAINT check_states_status_valid
                               CHECK (status IN ('unknown', 'passing', 'warning', 'failing')),
    consecutive_failures  INTEGER NOT NULL DEFAULT 0,
    consecutive_successes INTEGER NOT NULL DEFAULT 0,
    last_value            DOUBLE PRECISION,
    last_output           TEXT NOT NULL DEFAULT '',
    last_result_at        TIMESTAMPTZ,
    last_dispatch_at      TIMESTAMPTZ,
    reconciled_at         TIMESTAMPTZ,
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (check_id, agent_id),
    CONSTRAINT check_states_counts_valid
        CHECK (consecutive_failures >= 0 AND consecutive_successes >= 0)
);
CREATE INDEX IF NOT EXISTS idx_check_states_agent ON check_states(agent_id, status);

-- ===================== Tasks (scheduled automation) =====================
-- Like checks, a task is owned by an agent or a policy.

CREATE TABLE IF NOT EXISTS tasks (
    id            UUID PRIMARY KEY,
    agent_id      UUID REFERENCES agents(id) ON DELETE CASCADE,
    policy_id     UUID REFERENCES policies(id) ON DELETE CASCADE,
    name          TEXT NOT NULL DEFAULT '',
    script_id     UUID REFERENCES scripts(id) ON DELETE SET NULL,
    shell         TEXT NOT NULL DEFAULT 'bash',
    script        TEXT NOT NULL DEFAULT '',     -- inline fallback if no script_id
    schedule_kind TEXT NOT NULL DEFAULT 'interval', -- interval | daily | weekly
    interval_sec  INTEGER NOT NULL DEFAULT 3600,
    run_at_minute INTEGER NOT NULL DEFAULT 0,    -- for daily: minutes since midnight (UTC)
    days_of_week  SMALLINT NOT NULL DEFAULT 0,   -- for weekly: bitmask, bit N = time.Weekday N (0=Sun)
    run_at_minutes INTEGER[] NOT NULL DEFAULT '{}', -- for weekly: times of day (minutes since midnight, UTC)
    enabled       BOOLEAN NOT NULL DEFAULT true,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    proposed_by   TEXT NOT NULL DEFAULT '',
    approved_by   TEXT NOT NULL DEFAULT '',
    -- A task is a script with a schedule, run pre-approved by the scheduler. An
    -- unreviewed AI proposal must never reach it.
    CONSTRAINT tasks_unreviewed_proposal_disabled
        CHECK (proposed_by = '' OR approved_by <> '' OR NOT enabled)
);
CREATE INDEX IF NOT EXISTS idx_tasks_agent ON tasks(agent_id);
CREATE INDEX IF NOT EXISTS idx_tasks_awaiting_review ON tasks (created_at DESC)
    WHERE proposed_by <> '' AND approved_by = '';
-- Weekly schedule (days-of-week bitmask + multiple times per day). Added after
-- the original interval/daily kinds; back-fills empty on existing rows.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS days_of_week SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS run_at_minutes INTEGER[] NOT NULL DEFAULT '{}';
CREATE INDEX IF NOT EXISTS idx_tasks_policy ON tasks(policy_id);

-- ===================== Device operations =====================
-- Bulk moves and deletions proposed by the AI or an MCP client; inert until a
-- person approves them. See migration 014.
CREATE TABLE IF NOT EXISTS device_operations (
    id          UUID PRIMARY KEY,
    kind        TEXT NOT NULL CHECK (kind IN ('move', 'delete')),
    agent_ids   UUID[] NOT NULL CHECK (cardinality(agent_ids) BETWEEN 1 AND 500),
    -- The destination of a move. A proposal whose destination is deleted
    -- before anyone reviews it has nothing left to approve, so it goes with it.
    site_id     UUID REFERENCES sites(id) ON DELETE CASCADE,
    group_id    UUID REFERENCES device_groups(id) ON DELETE CASCADE,
    description TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'awaiting_approval'
                CHECK (status IN ('awaiting_approval', 'approved', 'completed', 'failed', 'rejected')),
    proposed_by TEXT NOT NULL CHECK (proposed_by <> ''),
    decided_by  TEXT NOT NULL DEFAULT '',
    result      JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at  TIMESTAMPTZ,
    CHECK (kind <> 'move' OR site_id IS NOT NULL),
    CHECK (kind <> 'delete' OR (site_id IS NULL AND group_id IS NULL)),
    -- Anything past review names who reviewed it.
    CHECK (status = 'awaiting_approval' OR decided_by <> '')
);

CREATE INDEX IF NOT EXISTS idx_device_operations_awaiting
    ON device_operations (created_at DESC) WHERE status = 'awaiting_approval';
CREATE INDEX IF NOT EXISTS idx_device_operations_created
    ON device_operations (created_at DESC);

-- ===================== Alerts =====================

CREATE TABLE IF NOT EXISTS alerts (
    id              UUID PRIMARY KEY,
    agent_id        UUID REFERENCES agents(id) ON DELETE SET NULL,
    source_type     TEXT NOT NULL CONSTRAINT alerts_source_type_valid CHECK (source_type IN
                        ('check', 'task', 'agent', 'system', 'job', 'patch', 'update', 'backup', 'security')),
    source_id       UUID,
    severity        TEXT NOT NULL DEFAULT 'warning'
                            CONSTRAINT alerts_severity_valid CHECK (severity IN ('info', 'warning', 'error')),
    message         TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'new'
                            CONSTRAINT alerts_status_valid CHECK (status IN ('new', 'acked', 'suppressed', 'resolved')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at     TIMESTAMPTZ,
    condition_key   TEXT NOT NULL DEFAULT '',
    agent_snapshot_id UUID,
    agent_hostname  TEXT NOT NULL DEFAULT '',
    site_id         UUID,
    client_id       UUID,
    group_id        UUID,
    first_seen_at   TIMESTAMPTZ NOT NULL,
    last_seen_at    TIMESTAMPTZ NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL,
    occurrence_count BIGINT NOT NULL DEFAULT 1
                              CONSTRAINT alerts_occurrence_count_valid CHECK (occurrence_count > 0),
    observed_value  DOUBLE PRECISION,
    threshold_value DOUBLE PRECISION,
    output          TEXT NOT NULL DEFAULT '',
    version         BIGINT NOT NULL DEFAULT 1
                            CONSTRAINT alerts_version_valid CHECK (version > 0),
    acked_at        TIMESTAMPTZ,
    acked_by        TEXT NOT NULL DEFAULT '',
    resolved_by     TEXT NOT NULL DEFAULT '',
    resolution_kind TEXT NOT NULL DEFAULT '',
    resolution_note TEXT NOT NULL DEFAULT '',
    reopened_from   UUID REFERENCES alerts(id) ON DELETE SET NULL,
    last_notified_at TIMESTAMPTZ,
    notification_pending BOOLEAN NOT NULL DEFAULT false,
    notification_kind TEXT NOT NULL DEFAULT '',
    notification_seq BIGINT NOT NULL DEFAULT 0,
    silenced_until  TIMESTAMPTZ,
    silenced_by     TEXT NOT NULL DEFAULT '',
    silence_reason  TEXT NOT NULL DEFAULT '',
    -- Identity of the observation that last changed this alert. A caller that
    -- can be retried supplies a stable key and the repeat is recognised; one
    -- that supplies none is always a new occurrence. Inferring the repeat from
    -- timestamp and content collapsed distinct simultaneous observations, which
    -- is what migration 009 replaced.
    last_observation_id TEXT NOT NULL DEFAULT '',
    CONSTRAINT alerts_resolution_consistent
        CHECK ((status = 'resolved') = (resolved_at IS NOT NULL)),
    CONSTRAINT alerts_notification_valid
        CHECK (notification_seq >= 0 AND notification_kind IN ('', 'opened', 'resolved'))
);
CREATE INDEX IF NOT EXISTS idx_alerts_status ON alerts(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alerts_created ON alerts(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_alerts_agent_open
    ON alerts(agent_id, created_at DESC) WHERE status <> 'resolved';
CREATE INDEX IF NOT EXISTS idx_alerts_agent_snapshot
    ON alerts(agent_snapshot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alerts_scope
    ON alerts(client_id, site_id, group_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alerts_source_history
    ON alerts(source_type, source_id, agent_id, condition_key, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_alerts_silenced_until
    ON alerts(silenced_until) WHERE status = 'suppressed';
CREATE INDEX IF NOT EXISTS idx_alerts_notification_pending
    ON alerts(updated_at, id) WHERE notification_pending;
-- At most one open alert per null-safe source identity.
CREATE UNIQUE INDEX IF NOT EXISTS uq_alert_open
    ON alerts(
        source_type,
        COALESCE(source_id, '00000000-0000-0000-0000-000000000000'::uuid),
        COALESCE(agent_id, '00000000-0000-0000-0000-000000000000'::uuid),
        condition_key
    )
    WHERE status <> 'resolved';

CREATE TABLE IF NOT EXISTS alert_events (
    id             UUID PRIMARY KEY,
    alert_id       UUID NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
    event_type     TEXT NOT NULL CONSTRAINT alert_events_type_valid CHECK (event_type IN
                       ('opened', 'occurrence', 'escalated', 'acknowledged',
                        'resolved', 'reopened', 'suppressed', 'unsuppressed')),
    actor          TEXT NOT NULL DEFAULT 'system',
    severity       TEXT CONSTRAINT alert_events_severity_valid
                        CHECK (severity IS NULL OR severity IN ('info', 'warning', 'error')),
    message        TEXT NOT NULL DEFAULT '',
    observed_value DOUBLE PRECISION,
    metadata       JSONB NOT NULL DEFAULT '{}',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_alert_events_alert
    ON alert_events(alert_id, created_at, id);

CREATE TABLE IF NOT EXISTS alert_suppressions (
    id          UUID PRIMARY KEY,
    kind        TEXT NOT NULL CONSTRAINT alert_suppressions_kind_valid
                         CHECK (kind IN ('silence', 'maintenance')),
    scope_type  TEXT NOT NULL CONSTRAINT alert_suppressions_scope_valid
                         CHECK (scope_type IN ('agent', 'check', 'policy', 'site', 'client', 'group')),
    scope_id    UUID NOT NULL,
    starts_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    ends_at     TIMESTAMPTZ NOT NULL,
    reason      TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    canceled_at TIMESTAMPTZ,
    canceled_by TEXT NOT NULL DEFAULT '',
    CONSTRAINT alert_suppressions_window_valid CHECK (ends_at > starts_at)
);
CREATE INDEX IF NOT EXISTS idx_alert_suppressions_active
    ON alert_suppressions(scope_type, scope_id, starts_at, ends_at)
    WHERE canceled_at IS NULL;

-- ===================== Remote sessions =====================

CREATE TABLE IF NOT EXISTS remote_sessions (
    id          UUID PRIMARY KEY,
    agent_id    UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    provider    TEXT NOT NULL DEFAULT 'native',
    status      TEXT NOT NULL DEFAULT 'pending',
    token       TEXT NOT NULL,
    connect_url TEXT NOT NULL DEFAULT '',
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL
);

-- Native relay tickets are separate per peer, hashed at rest, and consumed once.
ALTER TABLE remote_sessions ADD COLUMN IF NOT EXISTS viewer_ticket_hash TEXT;
ALTER TABLE remote_sessions ADD COLUMN IF NOT EXISTS agent_ticket_hash TEXT;
ALTER TABLE remote_sessions ADD COLUMN IF NOT EXISTS viewer_used_at TIMESTAMPTZ;
ALTER TABLE remote_sessions ADD COLUMN IF NOT EXISTS agent_used_at TIMESTAMPTZ;

-- A revoked device loses its control credential immediately. Keep the timestamp
-- rather than deleting the row so the audit and inventory history remain intact.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ;

-- ===================== Audit =====================

CREATE TABLE IF NOT EXISTS audit_log (
    id          UUID PRIMARY KEY,
    actor       TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL DEFAULT '',
    target      TEXT NOT NULL DEFAULT '',
    detail      JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Tamper-evidence over the human record. Machine-written entries
    -- (job.automated, job.result) carry empty hashes because retention deletes
    -- them, and a chain that a routine purge severs is an alarm nobody keeps.
    -- See migration 012.
    prev_hash   TEXT NOT NULL DEFAULT '',
    entry_hash  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_log(created_at DESC);

-- ===================== Chat (AI) =====================

CREATE TABLE IF NOT EXISTS chat_sessions (
    id          UUID PRIMARY KEY,
    title       TEXT NOT NULL DEFAULT 'New chat',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Owner (actor) of a chat session, so users only see their own AI conversations.
ALTER TABLE chat_sessions ADD COLUMN IF NOT EXISTS created_by TEXT;

CREATE TABLE IF NOT EXISTS chat_messages (
    id           UUID PRIMARY KEY,
    session_id   UUID NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
    role         TEXT NOT NULL,
    content      TEXT NOT NULL DEFAULT '',
    tool_calls   JSONB,
    tool_call_id TEXT NOT NULL DEFAULT '',
    name         TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_chat_messages_session ON chat_messages(session_id, created_at);

-- ===================== Patch management =====================
ALTER TABLE agents ADD COLUMN IF NOT EXISTS reboot_pending  BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE agents ADD COLUMN IF NOT EXISTS last_patch_scan TIMESTAMPTZ;

-- Catalog of distinct patches seen across the fleet, deduped per (os, identifier).
CREATE TABLE IF NOT EXISTS patches (
    id              UUID PRIMARY KEY,
    os              TEXT NOT NULL,
    identifier      TEXT NOT NULL,                  -- KB id / package name / advisory id
    title           TEXT NOT NULL DEFAULT '',
    classification  TEXT NOT NULL DEFAULT 'other',  -- security|critical|important|moderate|optional|other
    kb              TEXT NOT NULL DEFAULT '',
    cves            TEXT[] NOT NULL DEFAULT '{}',
    reboot_required BOOLEAN NOT NULL DEFAULT FALSE,
    first_seen      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (os, identifier)
);

-- Per-device missing/available patch state.
CREATE TABLE IF NOT EXISTS agent_patches (
    agent_id          UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    patch_id          UUID NOT NULL REFERENCES patches(id) ON DELETE CASCADE,
    status            TEXT NOT NULL DEFAULT 'missing', -- missing|approved|installing|installed|failed|excluded
    available_version TEXT NOT NULL DEFAULT '',
    detected_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    installed_at      TIMESTAMPTZ,
    error             TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (agent_id, patch_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_patches_agent  ON agent_patches(agent_id);
CREATE INDEX IF NOT EXISTS idx_agent_patches_status ON agent_patches(status);

-- Approval decisions, scoped (global when scope_type/scope_id are empty).
CREATE TABLE IF NOT EXISTS patch_approvals (
    id          UUID PRIMARY KEY,
    patch_id    UUID NOT NULL REFERENCES patches(id) ON DELETE CASCADE,
    scope_type  TEXT NOT NULL DEFAULT '',  -- ''=global | client|site|agent
    scope_id    TEXT NOT NULL DEFAULT '',
    decision    TEXT NOT NULL DEFAULT 'approve', -- approve|decline
    source      TEXT NOT NULL DEFAULT 'manual',  -- manual|policy
    actor       TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (patch_id, scope_type, scope_id)
);

-- Patch policies (maintenance window, auto-approval, exclusions, reboot).
CREATE TABLE IF NOT EXISTS patch_policies (
    id                    UUID PRIMARY KEY,
    name                  TEXT NOT NULL,
    enabled               BOOLEAN NOT NULL DEFAULT TRUE,
    auto_approve          TEXT[] NOT NULL DEFAULT '{}', -- classifications to auto-approve
    auto_approve_age_days INT NOT NULL DEFAULT 7,
    exclusions            TEXT[] NOT NULL DEFAULT '{}', -- identifiers or classifications to never install
    window_days           INT[] NOT NULL DEFAULT '{}',  -- 0=Sun..6=Sat; empty = any day
    window_start_min      INT NOT NULL DEFAULT 0,       -- minutes from midnight (server time)
    window_end_min        INT NOT NULL DEFAULT 1439,
    reboot                TEXT NOT NULL DEFAULT 'if_required', -- never|if_required|always
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS patch_policy_assignments (
    id          UUID PRIMARY KEY,
    policy_id   UUID NOT NULL REFERENCES patch_policies(id) ON DELETE CASCADE,
    scope_type  TEXT NOT NULL,  -- client|site|agent
    scope_id    UUID NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_patch_policy_assign ON patch_policy_assignments(policy_id);

-- ===================== MCP OAuth 2.1 (Authorization Server) =====================
-- The RMM acts as its own OAuth AS + Resource Server so cloud MCP clients (Claude
-- web, ChatGPT) can connect via the standard connector flow. Codes and tokens are
-- stored HASHED (SHA-256), never in the clear — same pattern as api_tokens/sessions.

-- Registered OAuth clients (via Dynamic Client Registration, RFC 7591).
CREATE TABLE IF NOT EXISTS oauth_clients (
    client_id     TEXT PRIMARY KEY,
    name          TEXT NOT NULL DEFAULT '',
    redirect_uris TEXT[] NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Short-lived authorization codes (PKCE S256). Deleted on exchange.
CREATE TABLE IF NOT EXISTS oauth_codes (
    code_hash      TEXT PRIMARY KEY,      -- SHA-256 of the authorization code
    client_id      TEXT NOT NULL,
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    redirect_uri   TEXT NOT NULL,
    code_challenge TEXT NOT NULL,         -- PKCE code_challenge (S256)
    scope          TEXT NOT NULL DEFAULT '',
    expires_at     TIMESTAMPTZ NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Access + refresh tokens issued to a connector, bound to a user (inherits that
-- user's role + access scope). An expired/absent access token stops authenticating.
CREATE TABLE IF NOT EXISTS oauth_tokens (
    token_hash         TEXT PRIMARY KEY,        -- SHA-256 of the access token
    refresh_hash       TEXT UNIQUE,             -- SHA-256 of the refresh token (nullable)
    client_id          TEXT NOT NULL,
    user_id            UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope              TEXT NOT NULL DEFAULT '',
    expires_at         TIMESTAMPTZ NOT NULL,    -- access-token expiry (short)
    refresh_expires_at TIMESTAMPTZ,             -- refresh-token expiry (longer; NULL = no refresh)
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_oauth_tokens_user ON oauth_tokens(user_id);
-- Bounded refresh-token lifetime (added after the initial oauth_tokens table).
ALTER TABLE oauth_tokens ADD COLUMN IF NOT EXISTS refresh_expires_at TIMESTAMPTZ;

-- ===================== Email notifications =====================
-- Recipients are users, never free-text address lists: an address list would let
-- a misconfiguration leak one client's hostnames to another client's contact,
-- while a user carries a scope the delivery query can enforce (users.email above).

-- One row per user per event type. Absence means "use the default", so a new
-- event type added later does not silently start mailing everyone.
CREATE TABLE IF NOT EXISTS notification_subscriptions (
    user_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    event_type TEXT        NOT NULL, -- check_failed | check_recovered | agent_offline | job_failed
    enabled    BOOLEAN     NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, event_type)
);

-- Outbox. Delivery never happens inline with the scheduler tick: an SMTP server
-- that hangs would stall check evaluation for the whole fleet. Rows survive a
-- restart, which matters because restarts and outages correlate.
CREATE TABLE IF NOT EXISTS shared_alert_test_budget (
    singleton BOOLEAN PRIMARY KEY CHECK (singleton),
    hour_start TIMESTAMPTZ NOT NULL,
    attempts INTEGER NOT NULL CHECK (attempts > 0)
);

CREATE TABLE IF NOT EXISTS notifications (
    id              UUID PRIMARY KEY,
    event_type      TEXT        NOT NULL,
    alert_id        UUID        REFERENCES alerts(id) ON DELETE SET NULL,
    agent_id        UUID        REFERENCES agents(id) ON DELETE SET NULL,
    user_id         UUID        REFERENCES users(id) ON DELETE CASCADE,
    recipient       TEXT        NOT NULL,
    subject         TEXT        NOT NULL,
    body            TEXT        NOT NULL,
    status          TEXT        NOT NULL DEFAULT 'pending'
                                CONSTRAINT notifications_status_valid
                                CHECK (status IN ('pending', 'processing', 'sent', 'failed')),
    attempts        INT         NOT NULL DEFAULT 0,
    last_error      TEXT        NOT NULL DEFAULT '',
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at         TIMESTAMPTZ,
    dedupe_key      TEXT        NOT NULL DEFAULT '',
    lease_token     UUID,
    lease_until     TIMESTAMPTZ,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivery_context JSONB CONSTRAINT notifications_delivery_context_object
        CHECK (delivery_context IS NULL OR jsonb_typeof(delivery_context) = 'object')
);

-- Drives the worker's claim query; partial so it stays small as sent rows pile up.
CREATE INDEX IF NOT EXISTS idx_notifications_pending
    ON notifications (next_attempt_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_notifications_created ON notifications (created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS uq_notifications_dedupe
    ON notifications(dedupe_key) WHERE dedupe_key <> '';
CREATE INDEX IF NOT EXISTS idx_notifications_processing_lease
    ON notifications(lease_until) WHERE status = 'processing';

-- Password reset. Only the hash is stored: a database leak must not hand out
-- working reset links, exactly like the agent enrollment tokens.
CREATE TABLE IF NOT EXISTS password_resets (
    id         UUID        PRIMARY KEY,
    user_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash TEXT        NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_password_resets_user
    ON password_resets (user_id) WHERE used_at IS NULL;

-- An in-flight single sign-on. state, nonce and the PKCE verifier each defend a
-- different step of the redirect, and all three are stored rather than held in
-- memory so a sign-in survives a restart. Single use: the callback deletes the
-- row as it reads it.
CREATE TABLE IF NOT EXISTS oidc_login_states (
    state_hash    TEXT PRIMARY KEY,
    nonce         TEXT NOT NULL,
    code_verifier TEXT NOT NULL,
    redirect_to   TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at    TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_oidc_states_expiry ON oidc_login_states (expires_at);

-- Which identity provider vouched for an account, and its stable id there.
-- Empty for a local account. The pair identifies the user, never the email:
-- addresses get reassigned when people leave, `sub` does not.
--
-- Added here rather than inside CREATE TABLE users because this file has to
-- produce the same column order the migrations do, and these arrive last.
ALTER TABLE users ADD COLUMN IF NOT EXISTS oidc_issuer  TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS oidc_subject TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_users_oidc_identity
    ON users (oidc_issuer, oidc_subject)
    WHERE oidc_subject <> '';

-- Authorizing an MCP client through single sign-on.
--
-- The OAuth consent form only took a password, and an account linked to single
-- sign-on has no password path while SSO is on. So the form can now send the
-- user through the identity provider instead, and two things carry that trip:
--
--   oidc_login_states.oauth_request  the MCP authorization request a sign-in
--                                    was started for; NULL for a console
--                                    sign-in, which is every row before this.
--   oauth_sso_grants                 what the callback hands back to the consent
--                                    form: proof that this user just signed in
--                                    through the provider, for this one request.
--
-- A grant is bound to the client, the redirect URI and the PKCE challenge of
-- the request it was minted for, lives five minutes, is stored as a hash, and
-- is deleted on first use, whatever that use is — so it cannot be carried to
-- another client, replayed, or read out of a dump.
ALTER TABLE oidc_login_states ADD COLUMN IF NOT EXISTS oauth_request JSONB;

CREATE TABLE IF NOT EXISTS oauth_sso_grants (
    ticket_hash    TEXT PRIMARY KEY,
    user_id        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id      TEXT NOT NULL,
    redirect_uri   TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at     TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_oauth_sso_grants_expiry ON oauth_sso_grants (expires_at);

-- An administrator's say over which MCP applications may connect.
--
-- Applications register themselves (Dynamic Client Registration), which is how
-- Claude and ChatGPT connect without setup — and also how anyone can register
-- an application named "Claude" that sends users back to their own site.
-- These columns let an administrator see, approve and revoke them:
--
--   status        'approved' may authorize; 'pending' waits for an
--                 administrator when the instance requires approval. Existing
--                 applications stay approved.
--   approved_by   who approved it ('' for one approved by policy at
--                 registration).
--   last_used_at  when it last obtained a token, so a forgotten one is visible.
--
-- Tokens carry client_id without a foreign key; revoking an application
-- deletes its tokens, codes and SSO grants explicitly, and authentication
-- joins the application, so a token of a removed or unapproved application
-- stops working at once.
ALTER TABLE oauth_clients ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'approved'
    CHECK (status IN ('approved', 'pending'));
ALTER TABLE oauth_clients ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '';
ALTER TABLE oauth_clients ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;
ALTER TABLE oauth_clients ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_oauth_tokens_client ON oauth_tokens (client_id);

-- Confirmed alert recipients.
--
-- An instance may send alert mail through the operator's shared alert service
-- (RMM_ALERTS_SMTP_*) rather than a relay of its own. Recipients are the users'
-- addresses, and a tenant administrator types those in: without a check, they
-- could point alerts — whose text carries hostnames and check names the tenant
-- chose — at anyone, signed with the operator's domain. So, through the shared
-- service, mail goes only to an address its owner confirmed by clicking a link.
--
--   users.email_verified_at   when the current address was confirmed; cleared
--                             whenever the address changes.
--   email_verifications       outstanding confirmation links: stored as a hash,
--                             bound to the address they were sent to, single
--                             use, expiring.
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified_at TIMESTAMPTZ;

CREATE TABLE IF NOT EXISTS email_verifications (
    token_hash TEXT        PRIMARY KEY,
    user_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    email      TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_email_verifications_user ON email_verifications (user_id, created_at);
-- The throttles count per address, whichever account asked.
CREATE INDEX IF NOT EXISTS idx_email_verifications_email ON email_verifications (email, created_at);

-- One use per two-factor code.
--
-- A TOTP code stays valid for about ninety seconds (the current step and one
-- either side, for clock drift). Without a record of what was used, a code
-- seen once — over a shoulder, or relayed by a phishing page — signs in again
-- within that window. The highest time step accepted for each user is kept,
-- and a code is only accepted for a later step.
--
--   users.totp_last_step   the last accepted step (unix time / 30); NULL when
--                          no code has been accepted for the current secret.
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_last_step BIGINT;

CREATE TABLE IF NOT EXISTS oidc_console_handoffs (
    ticket_hash TEXT PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    browser_hash TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oidc_console_handoff_expiry ON oidc_console_handoffs(expires_at);

-- One-time guest access to a remote session (migration 020).
CREATE TABLE IF NOT EXISTS remote_shares (
    id                UUID PRIMARY KEY,
    agent_id          UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    created_by        UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    mode              TEXT NOT NULL CHECK (mode IN ('view', 'control')),
    token_hash        TEXT NOT NULL UNIQUE,
    code_hash         TEXT NOT NULL,
    guest_secret_hash TEXT UNIQUE,
    status            TEXT NOT NULL DEFAULT 'open'
                      CHECK (status IN ('open', 'pending', 'accepted', 'rejected', 'revoked', 'ended')),
    failed_attempts   INTEGER NOT NULL DEFAULT 0,
    guest_name        TEXT NOT NULL DEFAULT '',
    guest_ip          TEXT NOT NULL DEFAULT '',
    guest_user_agent  TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at        TIMESTAMPTZ NOT NULL,
    requested_at      TIMESTAMPTZ,
    decided_at        TIMESTAMPTZ,
    ended_at          TIMESTAMPTZ,
    reusable          BOOLEAN NOT NULL DEFAULT false,
    redeem_count      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_remote_shares_agent_creator ON remote_shares(agent_id, created_by);

-- Migration 022: an account that must sign in through single sign-on even
-- before its first sign-in links it (a managed service's owner account).
ALTER TABLE users ADD COLUMN IF NOT EXISTS sso_required BOOLEAN NOT NULL DEFAULT false;

-- Migration 023: install tokens for mass deployment. token holds the hex
-- SHA-256 of the token; uses_total is what it was issued with; a revoked token
-- has uses_left 0 and says who revoked it.
ALTER TABLE enroll_tokens ADD COLUMN IF NOT EXISTS uses_total INTEGER NOT NULL DEFAULT 1;
ALTER TABLE enroll_tokens ADD COLUMN IF NOT EXISTS created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE enroll_tokens ADD COLUMN IF NOT EXISTS revoked_at TIMESTAMPTZ;
ALTER TABLE enroll_tokens ADD COLUMN IF NOT EXISTS revoked_by TEXT;
-- The token that admitted each device, to find what a leaked token enrolled.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS enroll_token_id UUID REFERENCES enroll_tokens(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_agents_enroll_token ON agents(enroll_token_id) WHERE enroll_token_id IS NOT NULL;

-- Migration 024: the MeshCentral account a user's remote sessions sign in as
-- when the server mints login tokens; empty means none.
ALTER TABLE users ADD COLUMN IF NOT EXISTS meshcentral_user TEXT NOT NULL DEFAULT '';

-- Migration 025: the IANA zone a scheduled task's and a patch window's times of
-- day are in. Existing rows keep UTC.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS timezone TEXT NOT NULL DEFAULT 'UTC';
ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS timezone TEXT NOT NULL DEFAULT 'UTC';

-- Migration 026: risk-based autonomy for the AI assistant. A script released
-- for the AI is bound to the hash of its content; jobs record why they ran
-- without approval at the time, and the parameters they carried.
ALTER TABLE scripts ADD COLUMN IF NOT EXISTS params JSONB NOT NULL DEFAULT '[]';
ALTER TABLE scripts ADD COLUMN IF NOT EXISTS ai_released_by TEXT;
ALTER TABLE scripts ADD COLUMN IF NOT EXISTS ai_released_at TIMESTAMPTZ;
ALTER TABLE scripts ADD COLUMN IF NOT EXISTS ai_released_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE scripts ADD COLUMN IF NOT EXISTS ai_failure_streak INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS autonomy TEXT NOT NULL DEFAULT ''
    CHECK (autonomy IN ('', 'query', 'preapproved'));
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS script_id UUID REFERENCES scripts(id) ON DELETE SET NULL;
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS params JSONB NOT NULL DEFAULT '{}';
CREATE INDEX IF NOT EXISTS idx_jobs_autonomy ON jobs (created_at) WHERE autonomy <> '';

-- Migration 028: alert rules (docs/24-alert-rules.md).
CREATE TABLE IF NOT EXISTS alert_rule_defaults (
    type        TEXT PRIMARY KEY
                CONSTRAINT alert_rule_defaults_type_valid
                CHECK (type IN ('connectivity', 'job_failure', 'patch_failure', 'reboot_pending', 'agent_outdated')),
    config      JSONB NOT NULL,
    updated_by  TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- Connectivity keeps what every device did before (an error after 3 minutes);
-- the new types start off, so upgrading changes nothing by itself.
INSERT INTO alert_rule_defaults (type, config) VALUES
    ('connectivity',   '{"mode": "alert", "severity": "error", "after_min": 3}'),
    ('job_failure',    '{"mode": "ignore", "severity": "warning", "scope": "tasks"}'),
    ('patch_failure',  '{"mode": "ignore", "severity": "warning"}'),
    ('reboot_pending', '{"mode": "ignore", "severity": "warning", "after_days": 3}'),
    ('agent_outdated', '{"mode": "ignore", "severity": "info", "behind": "minor"}')
ON CONFLICT (type) DO NOTHING;

-- The rule that raised an alert; NULL for a fleet default. The alert's
-- identity stays the device and the condition, so a rule taking over from
-- another keeps the same open alert.
-- Keep the historical rule id after deletion: it must never be mistaken for
-- a fleet default by notification filters while the incident is reconciled.
ALTER TABLE alerts ADD COLUMN IF NOT EXISTS rule_id UUID;
-- Older incidents have no proven monitoring scope revision.
ALTER TABLE alerts ADD COLUMN IF NOT EXISTS agent_monitoring_scope_since TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_alerts_rule ON alerts(rule_id) WHERE rule_id IS NOT NULL;
UPDATE alerts al SET rule_id=al.source_id
WHERE al.source_type='check' AND al.rule_id IS NULL
  AND EXISTS (SELECT 1 FROM checks c WHERE c.id=al.source_id);
ALTER TABLE alerts DROP CONSTRAINT IF EXISTS alerts_source_type_valid;
ALTER TABLE alerts ADD CONSTRAINT alerts_source_type_valid CHECK (source_type IN
    ('check','task','agent','system','job','patch','update','backup','security','rule'));

-- When a pending reboot started, for reboot_pending's delay.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS reboot_pending_since TIMESTAMPTZ;
UPDATE agents SET reboot_pending_since = now() WHERE reboot_pending AND reboot_pending_since IS NULL;

-- Which rules reach a user's inbox. No row: all rules, as before.
CREATE TABLE IF NOT EXISTS notification_rule_filters (
    user_id          UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    mode             TEXT NOT NULL DEFAULT 'all'
                     CONSTRAINT notification_rule_filters_mode_valid CHECK (mode IN ('all', 'selected')),
    include_defaults BOOLEAN NOT NULL DEFAULT true,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS notification_rule_selections (
    user_id  UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    check_id UUID NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, check_id)
);
CREATE INDEX IF NOT EXISTS idx_notification_rule_selections_check ON notification_rule_selections(check_id);

-- Tie server-rule observations and job history to the device's current scope.
-- A move, including a move away and back, invalidates prefetched metadata.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS monitoring_scope_since TIMESTAMPTZ NOT NULL DEFAULT now();
CREATE OR REPLACE FUNCTION advance_agent_monitoring_scope() RETURNS trigger AS $$
BEGIN
    IF OLD.site_id IS DISTINCT FROM NEW.site_id OR OLD.group_id IS DISTINCT FROM NEW.group_id THEN
        NEW.monitoring_scope_since = GREATEST(clock_timestamp(), OLD.monitoring_scope_since + interval '1 microsecond');
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS agents_monitoring_scope ON agents;
CREATE TRIGGER agents_monitoring_scope BEFORE UPDATE OF site_id, group_id ON agents
FOR EACH ROW EXECUTE FUNCTION advance_agent_monitoring_scope();

-- Capture scope at queue time, using the database clock/revision rather than
-- application timestamps. Pre-upgrade jobs have no proven scope and stay out.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS agent_monitoring_scope_since TIMESTAMPTZ;
CREATE OR REPLACE FUNCTION capture_job_monitoring_scope() RETURNS trigger AS $$
BEGIN
    SELECT monitoring_scope_since INTO NEW.agent_monitoring_scope_since
    FROM agents WHERE id=NEW.agent_id FOR SHARE;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS jobs_monitoring_scope ON jobs;
CREATE TRIGGER jobs_monitoring_scope BEFORE INSERT ON jobs
FOR EACH ROW EXECUTE FUNCTION capture_job_monitoring_scope();

-- Device-owned silences carry the same scope provenance as their incidents.
-- Legacy silences with unknown provenance remain visible to global admins but
-- must be recreated before applying to a device in its current scope.
ALTER TABLE alert_suppressions ADD COLUMN IF NOT EXISTS agent_monitoring_scope_since TIMESTAMPTZ;
-- Script variables (a name a library script may read at runtime).
--
-- The value is not part of the script. One script is reused across clients,
-- and each client, site, department or device can hold its own value; the
-- most specific scope wins. secret values are encrypted with the instance
-- settings key and are never written back to an API response, an audit row,
-- or a job's stored output.
--
-- scripts.variables is the list of names that script is allowed to receive.
-- A script that does not list a name does not receive it, so a technician
-- who can run or edit an unrelated script cannot read a customer's key.
-- jobs.variables snapshots that list at creation, so a later edit does not
-- change a job already approved. jobs.secret_redactions is the ciphertext
-- of the secret values actually sent, used only to redact the result.
CREATE TABLE IF NOT EXISTS script_variables (
    id          UUID PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    secret      BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT script_variables_name_valid CHECK (
        name ~ '^[A-Z][A-Z0-9_]{0,40}$' AND name !~ '^(RMM_|OPENRMM_)'
    )
);

CREATE TABLE IF NOT EXISTS script_variable_values (
    variable_id UUID NOT NULL REFERENCES script_variables(id) ON DELETE CASCADE,
    scope_type  TEXT NOT NULL,
    scope_id    TEXT NOT NULL DEFAULT '',
    value       TEXT NOT NULL,
    PRIMARY KEY (variable_id, scope_type, scope_id),
    CONSTRAINT script_variable_values_scope_valid CHECK (
        scope_type IN ('global', 'client', 'site', 'group', 'agent')
        AND ((scope_type = 'global' AND scope_id = '') OR (scope_type <> 'global' AND scope_id <> ''))
    )
);

ALTER TABLE scripts ADD COLUMN IF NOT EXISTS variables JSONB NOT NULL DEFAULT '[]';

ALTER TABLE jobs ADD COLUMN IF NOT EXISTS variables JSONB NOT NULL DEFAULT '[]';
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS secret_redactions TEXT NOT NULL DEFAULT '';

INSERT INTO role_permissions (role_key, permission)
VALUES ('admin', 'scripts.variables')
ON CONFLICT DO NOTHING;

-- Preserve the user-chosen case and remove the business name length limit.
ALTER TABLE script_variables DROP CONSTRAINT script_variables_name_valid;
ALTER TABLE script_variables ADD CONSTRAINT script_variables_name_valid CHECK (
    name ~ '^[A-Za-z_][A-Za-z0-9_]*$' AND upper(name) !~ '^(RMM_|OPENRMM_)'
);

-- Windows environment names are case-insensitive. Keep one spelling per name,
-- preserving it verbatim for Unix. Hash the ASCII-folded identifier so long
-- names do not hit PostgreSQL's B-tree key-size limit. SHA-256 is built in.
-- translate makes ASCII folding independent of database locale.
ALTER TABLE script_variables DROP CONSTRAINT script_variables_name_key;
CREATE UNIQUE INDEX script_variables_name_casefold_unique ON script_variables (
    sha256(translate(name, 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz')::bytea)
);

-- AI Chat and MCP may propose a script variable definition (docs/25). A
-- proposal carries who proposed it and stays inert until a person approves
-- it: no value can be set, no script can bind it, and a run never resolves it.
ALTER TABLE script_variables
    ADD COLUMN IF NOT EXISTS proposed_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;

-- The same for library scripts: AI Chat and MCP propose one, a person approves
-- it before it can run, be scheduled or be released for AI autonomy.
ALTER TABLE scripts
    ADD COLUMN IF NOT EXISTS proposed_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;

-- A policy gains an on/off switch (docs/10). Switched off, it applies nothing:
-- none of its tasks, checks or server alert rules reach a device, whatever
-- each one's own flag says. AI Chat and MCP propose a policy switched off,
-- complete with its scopes, tasks and checks, and a person switches it on
-- after reviewing all of it in one screen.
ALTER TABLE policies
    ADD COLUMN IF NOT EXISTS enabled BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;

-- Until now a policy had no review of its own: a person reviewed what it does
-- by assigning it (no AI tool assigns) and by enabling each task and check.
-- An AI policy someone assigned was reviewed in practice, so it keeps applying.
UPDATE policies p SET approved_by = 'migration:032', approved_at = now()
 WHERE p.proposed_by <> '' AND p.approved_by = ''
   AND EXISTS (SELECT 1 FROM policy_assignments pa WHERE pa.policy_id = p.id);
-- An unassigned AI policy applied to nothing; it now waits switched off.
UPDATE policies SET enabled = FALSE WHERE proposed_by <> '' AND approved_by = '';

-- Added plainly, as in every other migration: a migration runs once, and a
-- name lookup in pg_constraint would match a table of another schema in the
-- same database and silently skip the guard here.
ALTER TABLE policies ADD CONSTRAINT policies_proposal_needs_review
    CHECK (proposed_by = '' OR approved_by <> '' OR NOT enabled);

-- Patch policies already had the switch. They gain provenance so AI Chat and
-- MCP can propose one switched off, under the same rule: the database refuses
-- to switch on an AI proposal nobody reviewed.
ALTER TABLE patch_policies
    ADD COLUMN IF NOT EXISTS proposed_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS approved_at TIMESTAMPTZ;

ALTER TABLE patch_policies ADD CONSTRAINT patch_policies_proposal_needs_review
    CHECK (proposed_by = '' OR approved_by <> '' OR NOT enabled);

CREATE INDEX IF NOT EXISTS idx_patch_policies_awaiting_review ON patch_policies (created_at DESC)
    WHERE proposed_by <> '' AND approved_by = '';

-- Policies and patch policies can target devices by OS and role, and leave out
-- chosen devices (docs/10, RFC #258). Every existing assignment keeps empty
-- filters (any OS, any role) and no policy excludes anything, so what applies
-- today keeps applying.

-- A device's role: detected from its inventory, or set by an administrator.
ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS os_role TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS role_override TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD CONSTRAINT agents_role_valid
    CHECK (os_role IN ('', 'workstation', 'server') AND role_override IN ('', 'workstation', 'server'));

-- Detect it from the inventory already collected: Windows names its product
-- type (newer agents) or its edition; a Mac is a workstation; Linux has none.
UPDATE agents a SET os_role = CASE
    WHEN a.os = 'darwin' THEN 'workstation'
    WHEN a.os = 'windows' THEN COALESCE((
        SELECT CASE
            WHEN lower(COALESCE(i.data->>'platform_family', '')) LIKE 'server%' THEN 'server'
            WHEN lower(COALESCE(i.data->>'platform_family', '')) LIKE '%workstation%' THEN 'workstation'
            WHEN lower(COALESCE(i.data->>'platform', '')) LIKE '%windows server%'
              OR lower(COALESCE(i.data->>'platform', '')) LIKE '%server 20%' THEN 'server'
            WHEN btrim(COALESCE(i.data->>'platform', '')) <> '' THEN 'workstation'
            ELSE '' END
        FROM inventory i WHERE i.agent_id = a.id), '')
    ELSE '' END;

-- Assignment filters, and the global scope (every device, through the filters).
ALTER TABLE policy_assignments
    ADD COLUMN IF NOT EXISTS os TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT '';
ALTER TABLE policy_assignments ADD CONSTRAINT policy_assignments_target_valid
    CHECK (os IN ('', 'windows', 'macos', 'linux') AND role IN ('', 'workstation', 'server'));
ALTER TABLE patch_policy_assignments
    ADD COLUMN IF NOT EXISTS os TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT '';
ALTER TABLE patch_policy_assignments ADD CONSTRAINT patch_policy_assignments_target_valid
    CHECK (os IN ('', 'windows', 'macos', 'linux') AND role IN ('', 'workstation', 'server'));

-- Exceptions: devices a policy leaves out whichever assignment reaches them.
CREATE TABLE IF NOT EXISTS policy_exclusions (
    policy_id  UUID NOT NULL REFERENCES policies(id) ON DELETE CASCADE,
    agent_id   UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (policy_id, agent_id)
);
CREATE INDEX IF NOT EXISTS idx_policy_exclusions_agent ON policy_exclusions (agent_id);
CREATE TABLE IF NOT EXISTS patch_policy_exclusions (
    policy_id  UUID NOT NULL REFERENCES patch_policies(id) ON DELETE CASCADE,
    agent_id   UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (policy_id, agent_id)
);
CREATE INDEX IF NOT EXISTS idx_patch_policy_exclusions_agent ON patch_policy_exclusions (agent_id);

-- The user of a device's active interactive session, as its agent last
-- reported it with a heartbeat (Devices ▸ Logged-in user). Empty when no one is
-- logged in, or when the agent is older than 0.11 and does not report it.
ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS logged_in_user TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS logged_in_user_since TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_agents_logged_in_user ON agents (lower(logged_in_user)) WHERE logged_in_user <> '';

-- The last user seen in a device's interactive session, kept after they log
-- off (Reports ▸ Hardware & System ▸ Last logged-in user), and when the agent
-- last reported them. logged_in_user is who is logged in now.
ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS last_logged_in_user TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS last_logged_in_user_at TIMESTAMPTZ;

-- When a device last booted (Devices ▸ Last boot): the time the server stored
-- an inventory snapshot minus the uptime the agent reported in it. NULL until
-- the first inventory.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS last_boot_at TIMESTAMPTZ;

-- Checks and scheduled tasks are attached to any number of policies and
-- devices, instead of belonging to exactly one of them. A device gets a check or
-- task when one of its attachments reaches it: the device itself, or a
-- switched-on policy whose assignment reaches the device and does not exclude
-- it. Every existing check and task keeps its reach: its policy or device
-- becomes its attachment, dated when it was made.
CREATE TABLE IF NOT EXISTS check_attachments (
    check_id  UUID NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    policy_id UUID REFERENCES policies(id) ON DELETE CASCADE,
    agent_id  UUID REFERENCES agents(id) ON DELETE CASCADE,
    added_by  TEXT NOT NULL DEFAULT '',
    added_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT check_attachments_one_target CHECK ((policy_id IS NULL) <> (agent_id IS NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_check_attachments_policy ON check_attachments (check_id, policy_id) WHERE policy_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_check_attachments_agent ON check_attachments (check_id, agent_id) WHERE agent_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_check_attachments_policy ON check_attachments (policy_id) WHERE policy_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_check_attachments_agent ON check_attachments (agent_id) WHERE agent_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS task_attachments (
    task_id   UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    policy_id UUID REFERENCES policies(id) ON DELETE CASCADE,
    agent_id  UUID REFERENCES agents(id) ON DELETE CASCADE,
    added_by  TEXT NOT NULL DEFAULT '',
    added_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT task_attachments_one_target CHECK ((policy_id IS NULL) <> (agent_id IS NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_task_attachments_policy ON task_attachments (task_id, policy_id) WHERE policy_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_task_attachments_agent ON task_attachments (task_id, agent_id) WHERE agent_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_task_attachments_policy ON task_attachments (policy_id) WHERE policy_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_task_attachments_agent ON task_attachments (agent_id) WHERE agent_id IS NOT NULL;

INSERT INTO check_attachments (check_id, policy_id, added_at)
     SELECT id, policy_id, created_at FROM checks WHERE policy_id IS NOT NULL
ON CONFLICT DO NOTHING;
INSERT INTO check_attachments (check_id, agent_id, added_at)
     SELECT id, agent_id, created_at FROM checks WHERE agent_id IS NOT NULL
ON CONFLICT DO NOTHING;
INSERT INTO task_attachments (task_id, policy_id, added_at)
     SELECT id, policy_id, created_at FROM tasks WHERE policy_id IS NOT NULL
ON CONFLICT DO NOTHING;
INSERT INTO task_attachments (task_id, agent_id, added_at)
     SELECT id, agent_id, created_at FROM tasks WHERE agent_id IS NOT NULL
ON CONFLICT DO NOTHING;

-- A check-scoped silence or maintenance window records what it covered when it
-- was made, so attaching the check somewhere later never widens it:
--   covers_policy_reach: the check had a policy attachment, which only an
--     unrestricted principal could silence; the silence follows the check
--     everywhere it reaches, as a policy check's silence always did;
--   alert_suppression_agents: each device the check was attached to directly,
--     with its monitoring scope then; the silence holds there only while the
--     device keeps that scope, as a device check's silence always did.
ALTER TABLE alert_suppressions ADD COLUMN IF NOT EXISTS covers_policy_reach BOOLEAN NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS alert_suppression_agents (
    suppression_id         UUID NOT NULL REFERENCES alert_suppressions(id) ON DELETE CASCADE,
    agent_id               UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    monitoring_scope_since TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (suppression_id, agent_id)
);
CREATE INDEX IF NOT EXISTS idx_alert_suppression_agents_agent ON alert_suppression_agents (agent_id);

UPDATE alert_suppressions s SET covers_policy_reach = true
  FROM checks c
 WHERE s.scope_type = 'check' AND c.id = s.scope_id AND c.policy_id IS NOT NULL;
INSERT INTO alert_suppression_agents (suppression_id, agent_id, monitoring_scope_since)
     SELECT s.id, c.agent_id, s.agent_monitoring_scope_since
       FROM alert_suppressions s
       JOIN checks c ON c.id = s.scope_id
      WHERE s.scope_type = 'check' AND c.agent_id IS NOT NULL AND s.agent_monitoring_scope_since IS NOT NULL
ON CONFLICT DO NOTHING;

ALTER TABLE checks DROP COLUMN IF EXISTS agent_id, DROP COLUMN IF EXISTS policy_id;
ALTER TABLE tasks DROP COLUMN IF EXISTS agent_id, DROP COLUMN IF EXISTS policy_id;

-- Edits the AI assistant proposes to existing library scripts, checks, tasks,
-- policies and patch policies. A proposal changes nothing: a person reviews it
-- and applies it, which makes the same edit through the same checks as an edit
-- by hand. base_hash is the object as the proposal saw it; if the object has
-- changed since, the proposal is stale and cannot be applied. One proposal per
-- object is open at a time: a newer one supersedes it.
CREATE TABLE IF NOT EXISTS edit_proposals (
    id          UUID PRIMARY KEY,
    kind        TEXT NOT NULL CONSTRAINT edit_proposals_kind_valid
                    CHECK (kind IN ('script', 'check', 'task', 'policy', 'patch_policy')),
    target_id   UUID NOT NULL,
    base_hash   TEXT NOT NULL,
    changes     JSONB NOT NULL,
    reason      TEXT NOT NULL DEFAULT '',
    proposed_by TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending' CONSTRAINT edit_proposals_status_valid
                    CHECK (status IN ('pending', 'applied', 'rejected', 'stale', 'superseded', 'failed')),
    decided_by  TEXT NOT NULL DEFAULT '',
    -- Set while someone applies it; a claim older than 15 minutes (a crash
    -- mid-apply) no longer blocks anyone.
    claimed_at  TIMESTAMPTZ,
    outcome     TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at  TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_edit_proposals_open ON edit_proposals (kind, target_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_edit_proposals_status ON edit_proposals (status, created_at DESC);

-- Migration 042: end-to-end encryption for native remote sessions and guest chat.
ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS device_public_key TEXT NOT NULL DEFAULT '';

ALTER TABLE remote_sessions
    ADD COLUMN IF NOT EXISTS e2e BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE remote_shares
    ADD COLUMN IF NOT EXISTS guest_public_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS guest_sign_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS wrapped_chat_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS chat_key_id TEXT NOT NULL DEFAULT '';

-- Migration 043: review of a device E2E identity key that changed or went missing.
ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS device_key_issue TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS pending_device_public_key TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS device_key_issue_since TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS device_key_issue_seen_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS device_key_issue_ip TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS device_key_issue_version TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS device_key_issue_count INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS device_key_changed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS device_key_changed_by TEXT NOT NULL DEFAULT '';

-- Migration 045: the last run of a task on a device comes from one index entry.
CREATE INDEX IF NOT EXISTS idx_jobs_task_agent_created
    ON jobs (task_id, agent_id, created_at DESC)
    WHERE task_id IS NOT NULL;
DROP INDEX IF EXISTS idx_jobs_task;

-- Migration 046: the names a device reports, from which its hostname is chosen.
ALTER TABLE agents
    ADD COLUMN IF NOT EXISTS reported_hostname TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS computer_name TEXT NOT NULL DEFAULT '';

-- Migration 047: configurable execution timeout for scheduled tasks and jobs.
ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS timeout_sec INTEGER NOT NULL DEFAULT 600;
ALTER TABLE tasks
    DROP CONSTRAINT IF EXISTS tasks_timeout_valid;
ALTER TABLE tasks
    ADD CONSTRAINT tasks_timeout_valid
    CHECK (timeout_sec BETWEEN 5 AND 86400);

ALTER TABLE jobs
    ADD COLUMN IF NOT EXISTS timeout_sec INTEGER NOT NULL DEFAULT 600;
ALTER TABLE jobs
    DROP CONSTRAINT IF EXISTS jobs_timeout_valid;
ALTER TABLE jobs
    ADD CONSTRAINT jobs_timeout_valid
    CHECK (timeout_sec BETWEEN 5 AND 86400);

-- The scheduler asks, every tick and for each task on each online device,
-- whether the task's previous run there is unfinished. Jobs are kept, so the
-- index of a task's runs on a device (045) holds every run ever made; this one
-- holds only the unfinished few.
CREATE INDEX IF NOT EXISTS idx_jobs_task_unfinished ON jobs (task_id, agent_id)
    WHERE status IN ('pending', 'sent', 'running');

-- Migration 048: OS reboot observations separated from reboot requests.
-- Legacy agents retain an unknown observation status.
ALTER TABLE agents ADD COLUMN reboot_status TEXT NOT NULL DEFAULT 'unknown'
 CHECK (reboot_status IN ('unknown','required','not_required'));
ALTER TABLE agents ADD COLUMN reboot_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN reboot_checked_at TIMESTAMPTZ;
ALTER TABLE agents ADD COLUMN reboot_boot_id TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN reboot_requested_at TIMESTAMPTZ;
ALTER TABLE agents ADD COLUMN reboot_observed_at TIMESTAMPTZ;
ALTER TABLE agents ADD COLUMN reboot_request_id TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN reboot_request_previous_at TIMESTAMPTZ;

-- Before OS observations, pending flags came from patch installation results.
ALTER TABLE agents ADD COLUMN reboot_patch_required BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE agents ADD COLUMN reboot_patch_required_at TIMESTAMPTZ;
UPDATE agents SET reboot_patch_required=TRUE,
 reboot_patch_required_at=COALESCE(reboot_pending_since, now()) WHERE reboot_pending;

-- Track server-dispatched install request IDs and consumed reboot results:
-- unsolicited agent IDs cannot grow the table or forge reboot generations, and
-- delayed A-B-A replays cannot resurrect a cleared flag. Empty IDs share one
-- conservative lifetime slot per agent.
CREATE TABLE agent_reboot_patch_results (
 agent_id UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
 request_id TEXT NOT NULL CHECK (octet_length(request_id)<=128),
 dispatched_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 recorded_at TIMESTAMPTZ,
 PRIMARY KEY (agent_id, request_id)
);
CREATE INDEX idx_agent_reboot_patch_results_retention
 ON agent_reboot_patch_results (COALESCE(recorded_at, dispatched_at))
 WHERE request_id <> '';
INSERT INTO agent_reboot_patch_results (agent_id,request_id,recorded_at)
 SELECT id,'',now() FROM agents WHERE reboot_pending;

-- Migration 049: patch scan attempts and catalog freshness.
-- Each attempt is reserved before delivery. Server timestamps only.
CREATE TABLE agent_patch_scan_state (
 agent_id UUID PRIMARY KEY REFERENCES agents(id) ON DELETE CASCADE,
 request_id TEXT NOT NULL DEFAULT '',
 refresh_metadata BOOLEAN NOT NULL DEFAULT FALSE,
 status TEXT NOT NULL DEFAULT 'unknown',
 last_attempt TIMESTAMPTZ,
 deadline TIMESTAMPTZ,
 last_success TIMESTAMPTZ,
 last_metadata_refresh TIMESTAMPTZ,
 scan_mode TEXT NOT NULL DEFAULT 'legacy',
 error_code TEXT NOT NULL DEFAULT '',
 consecutive_failures INTEGER NOT NULL DEFAULT 0
);
INSERT INTO agent_patch_scan_state (agent_id, last_success)
SELECT id, last_patch_scan FROM agents WHERE last_patch_scan IS NOT NULL;

-- An inventory observation predating an install claim must not reopen it.
ALTER TABLE agent_patches ADD COLUMN install_claimed_at TIMESTAMPTZ;
ALTER TABLE agent_patches ADD COLUMN install_result_at TIMESTAMPTZ;

-- Migration 050: Client and Site alert email recipient routing.
CREATE TABLE IF NOT EXISTS notification_routes (
    id UUID PRIMARY KEY,
    client_id UUID UNIQUE REFERENCES clients(id) ON DELETE CASCADE,
    site_id UUID UNIQUE REFERENCES sites(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK (mode IN ('inherit','selected')),
    version BIGINT NOT NULL CHECK (version > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    updated_by TEXT NOT NULL,
    CHECK ((client_id IS NOT NULL)::int + (site_id IS NOT NULL)::int = 1)
);
CREATE TABLE IF NOT EXISTS notification_route_users (
    route_id UUID NOT NULL REFERENCES notification_routes(id) ON DELETE CASCADE,
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (route_id,user_id)
);
CREATE INDEX IF NOT EXISTS idx_notification_route_users_user ON notification_route_users (user_id);
CREATE INDEX IF NOT EXISTS idx_user_scopes_type_id ON user_scopes (scope_type, scope_id);
ALTER TABLE alerts ADD COLUMN IF NOT EXISTS notification_route_snapshot JSONB NOT NULL DEFAULT '{"mode":"automatic"}'
    CHECK (jsonb_typeof(notification_route_snapshot) = 'object');

-- Migration 051: tasks that run when a check fails (#350).
ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS trigger_on_warning BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS trigger_cooldown_sec INTEGER NOT NULL DEFAULT 900,
    ADD COLUMN IF NOT EXISTS trigger_max_runs INTEGER NOT NULL DEFAULT 3;
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_trigger_limits_valid;
ALTER TABLE tasks ADD CONSTRAINT tasks_trigger_limits_valid CHECK (
    trigger_cooldown_sec BETWEEN 60 AND 86400 AND trigger_max_runs BETWEEN 1 AND 100);

CREATE TABLE IF NOT EXISTS task_check_triggers (
    task_id  UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    check_id UUID NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    PRIMARY KEY (task_id, check_id)
);
CREATE INDEX IF NOT EXISTS idx_task_check_triggers_check ON task_check_triggers (check_id);

-- One decision per task and alert. The unique key is what makes a retried
-- check state start the task once: the retry finds the row and stops. The
-- check's name, type, status and output are kept as they were when the task
-- started, for the job's RMM_CHECK_* variables and the alert timeline.
CREATE TABLE IF NOT EXISTS task_check_runs (
    id           UUID PRIMARY KEY,
    task_id      UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    check_id     UUID NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
    agent_id     UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    alert_id     UUID NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
    job_id       UUID REFERENCES jobs(id) ON DELETE SET NULL,
    outcome      TEXT NOT NULL,
    detail       TEXT NOT NULL DEFAULT '',
    check_name   TEXT NOT NULL,
    check_type   TEXT NOT NULL,
    check_status TEXT NOT NULL,
    check_output TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT task_check_runs_outcome_valid CHECK (outcome IN ('started', 'limit', 'failed')),
    CONSTRAINT task_check_runs_once_per_alert UNIQUE (task_id, alert_id)
);
CREATE INDEX IF NOT EXISTS idx_task_check_runs_recent
    ON task_check_runs (task_id, check_id, agent_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_task_check_runs_job ON task_check_runs (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_task_check_runs_alert ON task_check_runs (alert_id);

ALTER TABLE jobs
    ADD COLUMN IF NOT EXISTS requires_check_vars BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE check_states
    ADD COLUMN IF NOT EXISTS last_timed_out BOOLEAN NOT NULL DEFAULT false;

CREATE OR REPLACE FUNCTION task_check_trigger_guard() RETURNS TRIGGER AS $$
DECLARE
    kind TEXT;
BEGIN
    SELECT schedule_kind INTO kind FROM tasks WHERE id = NEW.task_id;
    IF kind IS DISTINCT FROM 'on_check_failure' THEN
        RAISE EXCEPTION 'only on_check_failure tasks may have check triggers' USING ERRCODE = '23514';
    END IF;
    IF EXISTS (SELECT 1 FROM task_attachments WHERE task_id = NEW.task_id) THEN
        RAISE EXCEPTION 'an on_check_failure task may not have targets of its own' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS task_check_triggers_guard ON task_check_triggers;
CREATE TRIGGER task_check_triggers_guard
    BEFORE INSERT OR UPDATE ON task_check_triggers
    FOR EACH ROW EXECUTE FUNCTION task_check_trigger_guard();

CREATE OR REPLACE FUNCTION task_attachment_trigger_guard() RETURNS TRIGGER AS $$
DECLARE
    kind TEXT;
BEGIN
    SELECT schedule_kind INTO kind FROM tasks WHERE id = NEW.task_id;
    IF kind = 'on_check_failure' OR EXISTS (SELECT 1 FROM task_check_triggers WHERE task_id = NEW.task_id) THEN
        RAISE EXCEPTION 'an on_check_failure task may not have targets of its own' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS task_attachments_trigger_guard ON task_attachments;
CREATE TRIGGER task_attachments_trigger_guard
    BEFORE INSERT OR UPDATE ON task_attachments
    FOR EACH ROW EXECUTE FUNCTION task_attachment_trigger_guard();

CREATE OR REPLACE FUNCTION audit_is_machine_written(action TEXT) RETURNS BOOLEAN AS $$
    SELECT action IN ('job.automated', 'job.result', 'task.check_failure_run');
$$ LANGUAGE sql IMMUTABLE;

-- The alert timeline records each decision.
ALTER TABLE alert_events DROP CONSTRAINT IF EXISTS alert_events_type_valid;
ALTER TABLE alert_events ADD CONSTRAINT alert_events_type_valid CHECK (
    event_type IN ('opened', 'occurrence', 'escalated', 'acknowledged',
                   'resolved', 'reopened', 'suppressed', 'unsuppressed', 'task_run'));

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

-- Migration 053: AI/MCP proposals for remote access approval policy changes (#370).
CREATE TABLE IF NOT EXISTS remote_approval_proposals (
    id          UUID PRIMARY KEY,
    scope_type  TEXT NOT NULL CHECK (scope_type IN ('client', 'site', 'group', 'agent')),
    target_id   UUID,
    agent_ids   UUID[] NOT NULL DEFAULT '{}',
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

-- Migration 054: pin AI chat conversations to the top of the sidebar, and mark
-- the titles their owner typed so automatic naming leaves them alone.
ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS pinned_at TIMESTAMPTZ;
ALTER TABLE chat_sessions
    ADD COLUMN IF NOT EXISTS title_custom BOOLEAN NOT NULL DEFAULT false;

-- ===================== Device history (migration 055) =====================

CREATE TABLE IF NOT EXISTS device_events (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id    UUID NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CONSTRAINT device_events_kind_valid CHECK (kind IN
                    ('patch_installed', 'patch_failed', 'patch_scan_failed',
                     'restarted', 'agent_updated', 'online', 'offline')),
    title       TEXT NOT NULL DEFAULT '',   -- the patch's title, when there is one
    detail      JSONB NOT NULL DEFAULT '{}',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_device_events_agent ON device_events (agent_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_device_events_created ON device_events (created_at);

-- The History tab reads the audit entries about one device by target.
CREATE INDEX IF NOT EXISTS idx_audit_target ON audit_log (target, created_at DESC);
-- … and the alerts raised on it, open or resolved.
CREATE INDEX IF NOT EXISTS idx_alerts_agent_created ON alerts (agent_id, created_at DESC);
-- … and its newest jobs. Jobs are never purged, so without the date a page read
-- every job the device ever had. It also serves whatever read by agent alone.
CREATE INDEX IF NOT EXISTS idx_jobs_agent_created ON jobs (agent_id, created_at DESC);
DROP INDEX IF EXISTS idx_jobs_agent;

-- Connection, agent version and restart changes are recorded from the agents
-- row itself, so every code path that changes them is covered: the socket
-- attach and detach, the offline sweep, heartbeats, re-registration and the
-- inventory's boot time.
CREATE OR REPLACE FUNCTION record_device_event() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.revoked_at IS NOT NULL THEN
        RETURN NULL;
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status AND NEW.status IN ('online', 'offline') THEN
        INSERT INTO device_events (agent_id, kind) VALUES (NEW.id, NEW.status);
    END IF;
    -- The version is whatever the agent says it is, so only its start is kept.
    IF OLD.version <> '' AND NEW.version <> '' AND NEW.version IS DISTINCT FROM OLD.version THEN
        INSERT INTO device_events (agent_id, kind, detail)
        VALUES (NEW.id, 'agent_updated', jsonb_build_object('from', left(OLD.version, 100), 'to', left(NEW.version, 100)));
    END IF;
    -- A delayed inventory can move last_boot_at even on the same boot.
    -- With a boot ID, only a change from a known ID confirms a restart.
    IF OLD.reboot_boot_id <> '' AND NEW.reboot_boot_id <> ''
       AND NEW.reboot_boot_id <> OLD.reboot_boot_id THEN
        INSERT INTO device_events (agent_id, kind) VALUES (NEW.id, 'restarted');
    ELSIF OLD.reboot_boot_id = '' AND NEW.reboot_boot_id = ''
          AND OLD.last_boot_at IS NOT NULL AND NEW.last_boot_at > OLD.last_boot_at THEN
        INSERT INTO device_events (agent_id, kind, detail, created_at)
        VALUES (NEW.id, 'restarted', '{"estimated": true}', NEW.last_boot_at);
    END IF;
    -- A device causes these by itself, for as long as it keeps reconnecting, so
    -- only the newest 1,000 of each kind are kept. Counting each kind on its own
    -- keeps a bad connection from pushing out the restarts.
    DELETE FROM device_events WHERE id IN (
        SELECT id FROM (
            SELECT id, row_number() OVER (PARTITION BY kind ORDER BY created_at DESC, id DESC) AS place
            FROM device_events
            WHERE agent_id = NEW.id AND kind IN ('online', 'offline', 'agent_updated', 'restarted')
        ) ranked WHERE place > 1000);
    RETURN NULL;
END
$$;

DROP TRIGGER IF EXISTS agents_device_events ON agents;
-- Heartbeats write these columns without changing them; those are left alone.
CREATE TRIGGER agents_device_events
    AFTER UPDATE OF status, version, reboot_boot_id, last_boot_at ON agents
    FOR EACH ROW
    WHEN (OLD.status IS DISTINCT FROM NEW.status
          OR OLD.version IS DISTINCT FROM NEW.version
          OR OLD.reboot_boot_id IS DISTINCT FROM NEW.reboot_boot_id
          OR (NEW.reboot_boot_id = '' AND OLD.last_boot_at IS DISTINCT FROM NEW.last_boot_at))
    EXECUTE FUNCTION record_device_event();

-- Associate each approved patch with its outstanding install attempt.
-- Older claims have no request ID and can still receive a legacy reply.
ALTER TABLE agent_patches ADD COLUMN install_request_id TEXT;
