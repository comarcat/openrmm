# 04 — API Reference

Base URL: the console/API origin (the same origin as the SPA in the bundled
deployment). In a split-ingress deployment, agents use `RMM_PUBLIC_URL` while MCP
OAuth metadata uses `RMM_MCP_PUBLIC_URL`; see
[`deploy/README-production.md`](../deploy/README-production.md).

## Authentication

All `/api/*` routes require a bearer token:

```
Authorization: Bearer <token>
```

Valid tokens: a **session token** from `POST /api/auth/login` (or from
`POST /api/auth/oidc/exchange` after single sign-on), an **API token**
(`api_tokens`), or the bootstrap `RMM_ADMIN_TOKEN`. The console itself signs in
only with a password (plus second factor) or SSO; it does not accept a pasted
token. Each carries a role key
(`admin`/`tech`/`readonly` or custom), which resolves to granular permissions —
see the Permission column below and [10-monitoring-policies](10-monitoring-policies.md).
WebSocket endpoints authenticate via their own handshake/token and do not use this
header.

Errors are JSON: `{"error":"message"}` with an appropriate HTTP status.

**Access scope.** When the caller's token is bound to a user with a restricted
access scope, all list endpoints (devices, jobs, alerts, checks, tasks,
check-results, clients, sites) are **filtered to in-scope devices**, and
per-resource actions return `403` for out-of-scope targets. Role and scope are
orthogonal: even a powerful custom role remains scoped when bound to a restricted
user. The bootstrap admin token and users/tokens without scope rows see the whole
fleet. See
[07-guardrails-security](07-guardrails-security.md).

## Roles & permissions

Built-in roles are seeded on startup:

| Role | Default permissions |
|------|---------------------|
| `readonly` | `devices.view`, `devices.remote`, `clients.view` (remote desktop only; no file transfer/terminal; not purely observational) |
| `tech` | AI chat, MCP, jobs view/create/manage, alerts, scripts view, patch operations, reports, device metadata/remote/files/terminal, clients view, checks/tasks/policies view |
| `admin` | every permission, including users, roles, config, enrollment, API tokens, audit, clients/sites management, delete devices |

Custom roles are managed with:

The UI generates the technical role `key` from the display `name` when creating a
role. Direct API clients still send the `key` explicitly because users and API
tokens store that stable identifier.

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/roles` | `roles.manage` or `users.manage` or `api_tokens.manage` | List roles with permission keys |
| GET | `/api/permissions` | `roles.manage` | List the permission catalog |
| POST | `/api/roles` | `roles.manage` | Create a custom role `{key,name,description,permissions}` |
| PUT | `/api/roles/{key}` | `roles.manage` | Update a custom role |
| DELETE | `/api/roles/{key}` | `roles.manage` | Delete a custom role not assigned to users/tokens |

## Health

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| GET | `/healthz` | none | Liveness probe → `ok` |
| GET | `/readyz` | none | Readiness probe: pings the database (2 s timeout) → `ready`, or **503** while it is unreachable |
| GET | `/metrics` | `Authorization: Bearer $RMM_METRICS_TOKEN` | Prometheus text format. **404** unless `RMM_METRICS_TOKEN` is set |

`/healthz` checks only that the HTTP process can answer; `/readyz` adds the
database and nothing else. Neither tests the scheduler, agent hub, AI provider,
relay, backup, or edge.

`/metrics` exposes online agents, goroutines, database pool connections,
monitoring errors (`rmm_alert_processing_errors_total`,
`rmm_check_dispatch_failures_total`, `rmm_check_timeouts_total`),
`rmm_audit_write_failures_total` (any value above zero means the audit trail has
gaps) and the alert outbox (`rmm_notifications_pending`, `_processing`,
`_failed`, `_oldest_pending_seconds`). See
[20-email-notifications](20-email-notifications.md) for what to alert on.

## Enrollment

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| POST | `/api/enroll-tokens` | `enrollment.manage` | Create an enroll token |
| GET | `/api/enroll-tokens` | `enrollment.manage` | Tokens that can still enrol (`?site_id=` for one site) |
| DELETE | `/api/enroll-tokens/{id}` | `enrollment.manage` | Revoke a token; what it enrolled stays |

Body: `{ "description": "lab", "uses": 1, "ttl_hours": 24, "site_id": "…",
"group_id": "…" }` (all optional). `uses` is 1 to 10,000 and defaults to 1;
`ttl_hours` is 1 to 2160 (90 days) and defaults to 24. A value outside those
bounds is refused with 400, not clamped. Prefer one-use tokens for individual
endpoints; a multi-use token is for a mass deployment (a GPO, Intune or a
script) and an intentionally broader enrollment capability, so revoke it when
the rollout is done. Returns the token object — **the token value is only shown
here**: the server keeps its SHA-256, so the listing returns everything else
(uses left and total, expiry, who created it) but never the token.

Creating and revoking are audited as `enroll_token.create` and
`enroll_token.revoke`. Each enrolment is audited as `device.enrolled`, and a
device carries `enroll_token_id`, the token that admitted it: after a leaked
token is revoked, those are the devices to review or remove.

`site_id` and `group_id` decide where the agent lands: give `group_id` to enrol
straight into a department. The department must belong to the given site — an
inconsistent pair is rejected, by the handler and again by a database trigger.
The installer's `--site` flag does not affect this; it is accepted and discarded,
because the destination is a property of the token, not of the command line.

A caller restricted by access scope must bind the token to a site directly in its
site/client scope, and lists or revokes only tokens bound to such a site. Unbound tokens, or tokens for a site reached only through a
single agent/group scope, are rejected because they could enroll devices outside
the caller's authority.

## Devices

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/devices` | `devices.view` | List all agents → `{ "devices": [...] }`. Each device has `logged_in_user` (the interactive user its agent last reported, `""` when no one is logged in) and `logged_in_user_since`, plus `last_logged_in_user` (the last user seen, kept after they log off) and `last_logged_in_user_at`, and `last_boot_at` (when the device last booted, from the uptime in its latest inventory; absent until the first one) |
| GET | `/api/devices/{id}` | `devices.view` | One agent |
| GET | `/api/devices/{id}/inventory` | `devices.view` | Latest inventory snapshot |
| GET | `/api/devices/{id}/history` | `devices.view` | `?categories=&problems=1&limit=&cursor=`. One page of what the device has done, newest first; each category also needs the permission guarding its source ([29-device-history](29-device-history.md)) |
| GET | `/api/devices/{id}/remote-capabilities` | `devices.view` | On-demand conservative native-desktop capability preflight |
| GET | `/api/devices/{id}/checks` | `checks.view` | The enabled checks that run on this device — assigned to it or inherited from a policy on its department, site or client (what the scheduler runs) — each with `policy_name` and this device's `status`, `value`, `output`, `last_result_at`. Direct ones first |
| GET | `/api/devices/{id}/tasks` | `tasks.view` | The enabled scheduled tasks that run on this device, direct or inherited, each with `policy_name` and `last_run_at` here |
| POST | `/api/devices/{id}/remote` | `devices.remote` / `devices.files` / `devices.terminal` | Start a remote session |
| PATCH | `/api/devices/{id}` | `devices.manage` | Set `{description, note}` (identification fields, scope-checked) |
| PATCH | `/api/devices/{id}/remote-ids` | `devices.manage` | Set external provider identifiers such as `mesh_id` |
| PUT | `/api/devices/{id}/role` | `devices.manage`, unrestricted | `{role}`: `workstation`, `server`, or `""` to follow detection. Devices report `os_role` (detected), `role_override` and `role` (in effect). Audited as `device.role` |
| GET | `/api/remote/presence?agent_id=` | `devices.view` | Live remote attachments (who is connected to which device, with `user_name`), for the fleet or one device; scope-filtered. Informational: sessions are never refused because someone else is connected |
| POST | `/api/devices/{id}/revoke` | `devices.delete` | Revoke device identity, close live control/relay connections, and require fresh enrollment |
| POST | `/api/devices/{id}/device-key/approve` | `devices.delete`, unrestricted | Pin the device's pending E2E identity key after comparing its fingerprint on the device: `{pending_device_public_key, reason}`. **409** (`device_key_not_pending`) if the presented key changed; audited as `device.e2e_key_approved` |
| POST | `/api/devices/{id}/device-key/dismiss` | `devices.delete`, unrestricted | Clear an active device key warning and keep the pinned key: `{reason}`. **409** (`device_key_no_issue`) when no issue is active; audited as `device.e2e_key_issue_dismissed` |
| POST | `/api/devices/{id}/rotate-credential` | `devices.delete` | Rotate an online trusted device's credential over its authenticated control channel |
| POST | `/api/devices/{id}/cancel-credential-rotation` | `devices.delete` | Request cancellation of a staged replacement; completes only after the live agent confirms restoration |

`POST /devices/{id}/remote` body: `{ "provider": "native", "viewer_key": "…" }` — remote desktop
requires `devices.remote`; in-band file transfer inside the native viewer is
disabled unless the caller also has `devices.files`. Also supports `files`
(file transfer only, no screen capture; requires `devices.files`), `terminal`
(an elevated shell; requires `devices.terminal`), `meshcentral`, or `rustdesk`
(optional, off by default; reads the device's RustDesk id on demand and returns a
`rustdesk://<id>` deep link — see [08-remote-access](08-remote-access.md)); omitted
 → `RMM_REMOTE_PROVIDER`. Native/files/terminal returns a one-time
`viewer_ticket`, session id, `e2e` flag and (when encrypted) the device's pinned
`device_public_key`; external providers return their `connect_url`. Once a device
pins its identity key, `viewer_key` (ephemeral P-256 public key) is required
(**400** `remote_e2e_required` without it). Under `e2e_policy: "required"`, an
older unpinned agent is refused with **409** `remote_agent_update_required`. On a
device that requires the user's approval, `meshcentral` and `rustdesk` are refused
with **409** `remote_approval_native_only`, and an agent older than 0.15.0 with
**409** `remote_approval_agent_update_required` (see
[Remote access approval](#remote-access-approval)). A
device whose key is under review is refused with **409** `remote_device_key_issue`
(also on `POST /api/devices/{id}/remote-shares`) — see
[08-remote-access](08-remote-access.md#end-to-end-encryption-for-native-sessions).
Only one credential rotation may be pending for a device. After the agent
durably stores a replacement credential it acknowledges and reconnects with it;
the reconnect commits the replacement. Rotation and cancellation require agent
version `0.4.5` or later. A cancellation first fences replacement-token promotion, then remains
pending until the agent durably restores its prior credential and the server
acknowledges that confirmation.

## Jobs

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/jobs?agent_id=&status=&q=&limit=&offset=&group_batches=&counts=` | `jobs.view` | List jobs (newest first, scope-filtered in SQL before paging) → `{jobs, total, limit, offset, next_offset?, counts?: {all, awaiting}}`. `limit` is `1`–`500` (default `100`), `offset` is `0`–`1000000`, `q` is up to 200 characters (escaped literal search across description, shell, status, device names/description, actor usernames, job/batch IDs). `group_batches=1` paginates by logical batch or standalone job, returns each selected batch intact, and caps multi-batch expansion at 2000 rows per page (`next_offset` advances by exact returned groups). `counts=0` omits the unfiltered `counts` summary. Invalid parameters return **400** |
| POST | `/api/jobs` | `jobs.create` | Create/propose an approval-gated job: `{agent_id, shell, script, description, timeout_sec?, require_approval}`. `timeout_sec` is optional (5–86400, default 600). An optional `variables` list of script variable names gives the job their values for the device at dispatch, as a library run gets them; it takes `scripts.manage` and `scripts.variables` on an unrestricted principal (what binding them to a saved script takes), refuses CMD and unknown names, and, like any job, waits for approval unless `require_approval: false` comes from a caller who may skip it ([25](25-script-variables.md#api)) |
| POST | `/api/jobs/bulk` | `jobs.create` | Mass deployment — one script to many devices, approval-gated |
| GET | `/api/jobs/{id}` | `jobs.view` | One job (with result) |
| POST | `/api/jobs/{id}/approve` | `jobs.manage` | Approve → dispatch |
| POST | `/api/jobs/{id}/reject` | `jobs.manage` | Reject a proposal |
| POST | `/api/jobs/{id}/cancel` | `jobs.manage` | Reject if pending, or request cancel of a running job |
| POST | `/api/jobs/{id}/complete` | `jobs.manage` | Force-finalize an in-flight job as completed (or failed with `{"success":false}`) when the agent's result never arrived — audited as `job.complete_manual` |
| GET | `/api/jobs/batch/{batch_id}` | `jobs.view` | The jobs in a bulk batch (scope-filtered) |
| POST | `/api/jobs/batch/{batch_id}/approve` | `jobs.manage` | Approve every awaiting job in the batch |
| POST | `/api/jobs/batch/{batch_id}/reject` | `jobs.manage` | Reject every awaiting job in the batch |

`created_by` and `approved_by` hold the stored, audited actor: a user id (or
`ai:<id>` / `mcp:<id>` for the person the assistant acted for, or an autonomous
run's `autonomy: <permission>` / `pre-approved by <id> (hash …)`), else `admin`,
`api` or `scheduler`. Every job read also carries `created_by_name` and
`approved_by_name`, the username behind the user id in each (for
`pre-approved by …`, the user who released the script), omitted when there is
none.

`POST /jobs` body:
```json
{ "agent_id": "...", "shell": "bash", "script": "...",
  "description": "...", "timeout_sec": 600, "require_approval": true }
```
`timeout_sec` is optional (`5`–`86400` whole seconds, default `600`). An explicit `null`, a fraction, a string or an out-of-range value returns **400** rather than the default. `require_approval` defaults to `true`. `false` is honored only when the instance
allows it (`jobs.allow_unapproved` in `PUT /api/config`, off by default) **and**
the caller holds both `jobs.manage` and `settings.manage`; otherwise the request
remains approval-gated. AI proposal tools never use this bypass.

### Bulk deployment (`POST /jobs/bulk`)

```json
{ "agent_ids": ["..."], "site_id": "...", "group_id": "...",
  "shell": "bash", "script": "...", "description": "...", "timeout_sec": 600 }
```
or, to deploy a saved library script:
```json
{ "agent_ids": ["..."], "script_id": "...", "params": { "site": "hq" }, "description": "...", "timeout_sec": 600 }
```
A library script runs **by id** on every device, as **Run script ▸ From
library** does on one: `params` take values only from the script's declared
parameters, and its script variables go with it, resolved for each device (its
own value, its department's, site's, client's or the global one) when its batch
is approved and sent. `description` defaults to `library: <name>`. Send either
`script` or `script_id`, not both; `params` need a `script_id`. A proposal
awaiting review answers 409. Every device is checked first, and the whole
request is refused (400), naming the devices, if any of them could not run it: a
variable with no value for that device, or an agent too old for the shell, the
parameters or the variables.

Targets are the **union** of `agent_ids` + a `site_id` + a `group_id`
(department), intersected with the caller's access scope. The targets are then
**split by company** — a deployment never spans companies — into **one
approval-gated batch per company**. So a "deploy to all companies" request fans
out into several batches, each approved/run within its own company. Approval
stays mandatory. Response:
```json
{ "batches": [{ "client_id": "...", "batch_id": "...", "count": 3 }],
  "companies": 1, "count": 3 }
```
`jobs.create` can create jobs only; approving, rejecting, canceling, or bypassing
approval requires `jobs.manage`.

Review/approve a batch as one unit via `/api/jobs/batch/{batch_id}` (jobs share a
`batch_id`). Same engine backs the AI `propose_bulk_deploy` tool — see
[06-ai-chat](06-ai-chat.md).

## Dashboard

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/dashboard` | any signed-in principal | Counts over what the caller may see: `devices` `{total, online}` (with `devices.view`) and `jobs` `{awaiting, failed, failed_window, awaiting_items}` (with `jobs.view`). `failed` covers the last `failed_window` hours; `awaiting_items` are the 5 newest jobs waiting for approval, without script or output |

## Audit

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/audit` | `audit.view`, unscoped | Audit entries, newest first → `{entries, total, limit, offset, next_cursor?}` |
| GET | `/api/audit/facets` | `audit.view`, unscoped | Distinct actors and action families present, for building filters → `{actors, actions}` |
| GET | `/api/exports/csv?token=` | the account the link was minted for | Stream a CSV export (audit or inventory) described by a signed, expiring token |

`/api/audit` filters: `actor`, `action`, `target`, `since` and `until` (RFC 3339;
a malformed time is **400**, never silently ignored), `limit`, and either
`offset` or the opaque `cursor` from the previous page's `next_cursor`. Prefer the
cursor: the trail is append-only and newest-first, so an offset drifts while
others work. `next_cursor` is present only when there is more to read. A caller
with a restricted access scope gets **403** — the trail is global.

Configuration changes are recorded as `<object>.create`, `<object>.update`
and `<object>.delete` for checks (`check`), scheduled tasks (`task`), library
scripts (`script`), clients (`client`) and sites (`site`); `policy.create` and
`policy.delete` join the existing policy entries, `group.create` the
department ones, and `device.update` records a change to a device's
description or note. An update entry lists the fields that changed in
`changed`, never their values: script bodies, check settings and notes can hold
credentials and stay on the object. Server alert rules keep their
`alert_rule.*` entries. Each proposal from AI Chat or MCP is recorded when it
is created, with the assistant as the actor (`ai:` and the user it acted for;
over MCP, `ai:mcp:` and the credential's actor, as `job.propose` records it): `check`,
`task`, `script`, `policy`, `patch.policy` and `script_variable` with
`.propose`, `<kind>.edit.propose` for an edit proposal, and
`device_operation.propose` for a proposed move or deletion of devices.

Export links are minted by the console and by the AI's report tools. Nothing is
stored: fetching the link re-runs its query against the caller's **current**
access, so a link fails with **403** for another account or after the caller's
scope changed. Cells that start like a spreadsheet formula are prefixed with an
apostrophe.

## Chat (AI)

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/chat/sessions` | `ai_chat.use` | List conversations, most recently pinned first, then newest unpinned |
| POST | `/api/chat/sessions` | `ai_chat.use` | Create a conversation `{ "title"?: "..." }`. An omitted or blank title lets the first message name it. Titles allow up to 120 Unicode code points after trimming. |
| PATCH | `/api/chat/sessions/{id}` | `ai_chat.use` | Rename or pin/unpin a conversation owned by the caller `{ "title"?: "...", "pinned"?: bool }`. A new title must contain 1 to 120 Unicode code points after trimming. |
| GET | `/api/chat/sessions/{id}/messages` | `ai_chat.use` | Full message history |
| DELETE | `/api/chat/sessions/{id}` | `ai_chat.use` | Delete a conversation owned by the caller |
| POST | `/api/chat/sessions/{id}/messages` | `ai_chat.use` | Send a user message; runs the tool-calling loop |

`POST .../messages` body: `{ "content": "..." }`. Response:
```json
{ "content": "assistant reply text", "created_job_ids": ["..."] }
```
`created_job_ids` are jobs the AI proposed during this turn — surface them for
approval in the UI. Chat sessions are **private to their creator** (owned via
`created_by`). When the assistant returns a Markdown table or ` ```csv ` block,
the UI offers an in-chat **CSV download** (client-side; nothing is written to any
endpoint) — see [06-ai-chat](06-ai-chat.md).

## Auth & users

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| POST | `/api/auth/bootstrap` | admin token | Create the first admin only when no users exist; `Authorization: Bearer $RMM_ADMIN_TOKEN` is required so an empty instance cannot be claimed by whoever reaches it first; password must meet the current 12-character policy |
| POST | `/api/auth/login` | none | `{username,password,code?}` → seven-day session `{token, role, permissions, user}`. `code` is a TOTP **or** a one-time recovery code. If 2FA is on and `code` is missing/invalid → `401 {totp_required:true}` |
| POST | `/api/auth/logout` | any | Revoke the session token |
| POST | `/api/auth/password-reset` | none, rate limited | `{email}` → always **202**, answered before any lookup so neither the reply nor its timing says whether the account exists; mails a single-use link to a matching account. Throttled per account (one per five minutes, five a day). No mail for an SSO-linked account while SSO is on. See [20-email-notifications](20-email-notifications.md) |
| POST | `/api/auth/password-reset/confirm` | none, rate limited | `{token, password}`; the password is checked against the policy **before** the link is spent |
| POST | `/api/auth/verify-email` | none, rate limited | `{token}` — confirm an address from its link. Unknown, used, expired and outdated links get one answer |
| GET | `/api/me` | any | Current user/principal with `role` and `permissions` |
| GET | `/api/users` | `users.manage` | List users |
| POST | `/api/users` | `users.manage` | `{username,password,role,scopes?}` (`scopes`: array of `{scope_type,scope_id}`; `scope_type` = `client`/`site`/`group`/`agent`). An optional `email` additionally requires `users.email.manage`. Audited as `user.create` (role, scope count, `full_access`) |
| PUT | `/api/users/{id}/email` | `users.manage` + `users.email.manage` | `{email}` — where their alerts go, and where a password reset link is sent (unique; blank clears) |
| POST | `/api/users/{id}/email/verify` | `users.manage` + `users.email.manage` | Send that user a new confirmation link → **202** `{status:"sent"}`, or `{status:"already_confirmed"}` |
| PATCH | `/api/users/{id}` | `users.manage` | `{role}` update a user's role |
| POST | `/api/users/{id}/disable` | `users.manage` | Withdraw access without deleting: sessions end immediately, bound API tokens stop, alert mail stops, no password reset is issued. Cannot target yourself or the built-in admin |
| POST | `/api/users/{id}/enable` | `users.manage` | Restore access |
| DELETE | `/api/users/{id}` | `users.manage` | Remove a user (cascades; prefer disable for a person who left). Audited as `user.delete` with the username |
| GET | `/api/users/{id}/scopes` | `users.manage` | List a user's access-scope assignments |
| PUT | `/api/users/{id}/meshcentral` | `users.manage` + `settings.manage`, unrestricted principals only | `{user}` — the MeshCentral account this user's sessions sign in as when the server mints login tokens (`""` clears; stored lowercase; letters, digits and `. _ @ ~ : + -`, up to 128). Audited as `user.meshcentral_account`. `GET /api/users` lists it as `meshcentral_user` |
| PUT | `/api/users/{id}/scopes` | `users.manage` | Replace scope assignments (`[]` = unrestricted; supports `client`/`site`/`group`/`agent`). Audited as `user.scopes.update`, flagging the `[]` case as `full_access` — it is the widest grant this endpoint makes |

### Account

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| POST | `/api/me/password` | any | `{current_password, new_password}` — change your own password (verifies current; min 12 chars and rejects a small common-password set; revokes your other sessions; audited `user.password.change`) |
| GET | `/api/me/notifications` | a user session | Your alert subscriptions, your address (read-only here), whether alert delivery is configured, and whether your address must be / is confirmed. Also your rule filter, `rules: {mode: "all"\|"selected", include_defaults, check_ids}`, and the rules you can pick from, `available_rules: [{id, name, type}]` (empty without `alerts.view`). See [24-alert-rules](24-alert-rules.md#email) |
| PUT | `/api/me/notifications` | a user session | `{subscriptions: {event: bool}, rules?: {mode, include_defaults, check_ids}}`. `check_ids` keeps only rules you can see. Changing the address here is refused (**403**): that needs `users.email.manage` |
| POST | `/api/me/email/verify` | a user session | Send yourself a new confirmation link |

### Two-factor (TOTP)

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| POST | `/api/me/2fa/setup` | any real user | `{current_password, code?}` generates/stages a candidate → `{secret, uri}`; `code` is the active TOTP when rotating |
| POST | `/api/me/2fa/enable` | any real user | `{code}` confirms and atomically promotes the pending secret → `{totp_enabled, recovery_codes}` |
| POST | `/api/me/2fa/disable` | any real user | `{current_password, code}` disables 2FA and clears pending/active secrets and recovery codes |
| POST | `/api/me/2fa/recovery-codes` | any | `{code}` re-issues recovery codes → `{recovery_codes}` (invalidates the old set) |
| POST | `/api/users/{id}/2fa/reset` | `users.manage` | Disable a user's 2FA + clear recovery codes (unlock a locked-out user) |

The TOTP secret is encrypted at rest (AES-256-GCM). Setup writes
`totp_pending_secret`; it never changes an already-active secret. Rotation
requires current password + current TOTP at setup, then a code from the new
candidate at enable. Promotion and recovery-code replacement are atomic.
Enabling 2FA returns **10
one-time recovery codes** (shown once; stored hashed with SHA-256). At login, a
recovery code is accepted in the same `code` field as the TOTP code and is
consumed on use. A user manager can reset a locked-out user's 2FA; per-user 2FA
recovery does not require user management permission if the user kept their codes.

The console's two-factor card (Settings ▸ Users) asks for the current password
to start setup and for the password and a current code to disable.

A code is accepted once: the last accepted time step is stored per user, so a
code seen over a shoulder cannot sign in again within its window.

### Single sign-on (OIDC)

Present only when SSO is configured (`RMM_OIDC_*`); see
[21-single-sign-on](21-single-sign-on.md).

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| GET | `/api/auth/oidc` | none | `{enabled, label}` — whether the login screen offers the button |
| GET | `/api/auth/oidc/start?redirect_to=` | none | Start a sign-in: sets a host-only binding cookie and redirects to the provider. `redirect_to` accepts a path only |
| GET | `/api/auth/oidc/callback` | none (provider redirect) | Finish it. Every failure lands on the console with a generic message; the reason is logged and audited |
| POST | `/api/auth/oidc/exchange` | the binding cookie + console `Origin` | `{code}` — trade the single-use, 60-second code from the callback for a session `{token, user, role, permissions}` |
| GET | `/api/auth/oidc/begin?state=` | none | Used by the MCP consent page, which runs on another origin: sets the binding cookie on the console origin, then redirects to the provider |

## Remote access approval

Who must ask the person at the device before a remote desktop session starts:
see [08-remote-access](08-remote-access.md#hierarchical-remote-access-approval).
Every route here checks the caller's access scope.

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| PUT | `/api/clients/{id}/remote-approval` | `devices.remote.approval` | `{"required": true \| false \| null}` on a client. Nothing is above a client, so `false` is stored as `null` (off) |
| PUT | `/api/sites/{id}/remote-approval` | `devices.remote.approval` | The same on a site: `true` (required), `false` (not required) or `null` (inherit) |
| PUT | `/api/groups/{id}/remote-approval` | `devices.remote.approval` | The same on a department |
| PUT | `/api/devices/{id}/remote-approval` | `devices.remote.approval` | The same on a device. Returns the device |
| POST | `/api/devices/bulk/remote-approval` | `devices.remote.approval` | `{agent_ids, required}` for 1–500 devices, all or none. Returns `{updated, remote_approval_required}` |
| GET | `/api/remote-approval-proposals?status=` | `devices.view`, `clients.view` or `devices.remote.approval` | Changes proposed by AI Chat or MCP, the ones awaiting a decision first (at most 100). `status`: `awaiting_approval`, `approved`, `completed`, `failed`, `rejected`. A caller sees only what is fully in their scope |
| POST | `/api/remote-approval-proposals/{id}/approve` | `devices.remote.approval` | Apply it with the approver's permissions and scope, checked again now. **403** for an API token: a signed-in person decides. **409** once decided or expired (7 days) |
| POST | `/api/remote-approval-proposals/{id}/reject` | `devices.remote.approval` | Discard it; nothing changes. The same **403** and **409** |

On a client, site or department, the response is `{status,
remote_approval_required}`, plus `lower_level_off` when the change leaves
devices exempt: how many have **Not required** set at a lower level. A
restricted caller gets **403** when the change would lift a requirement set
above their scope.

Clients, sites and departments carry `remote_approval_required` (`true`,
`false` or `null`). Devices also carry `effective_remote_approval`, the value in
effect, and `remote_approval_source`, the level it comes from (`agent`, `group`,
`site`, `client` or `default`).

Moving a device, or deleting a client or department, in a way that stops
requiring approval also needs `devices.remote.approval` (**403** without it).

## Runtime configuration

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/config` | any | Effective non-secret config for UI display; `server.version` is the release the binary was built from (`dev` when unstamped) |
| PUT | `/api/config` | `settings.manage` | Update editable runtime settings (including `remote.show_technician_name` and `remote.company_name`; an omitted `company_name` is kept, an empty one clears it) |
| GET | `/api/config/remote-logo` | any | Fetch the normalized custom PNG logo for remote session chat (`404` when using the OpenRMM default) |
| PUT | `/api/config/remote-logo` | `settings.manage` | Upload a PNG or JPEG company logo (≤ 512 KB; resized to fit 400×96, smaller only when the PNG would exceed 32 KB, and re-encoded as pure PNG) |
| DELETE | `/api/config/remote-logo` | `settings.manage` | Reset the remote session chat logo to the default OpenRMM icon |

`PUT /api/config` body:

```json
{
  "ai": {
    "provider": "openai-compatible",
    "base_url": "https://api.openai.com/v1",
    "model": "gpt-4o-mini",
    "api_key": "sk-...",
    "autonomy_paused": false
  },
  "remote": {
    "default": "native",
    "e2e_policy": "preferred",
    "meshcentral_url": "https://mesh.example.com",
    "meshcentral_user": "admin",
    "meshcentral_token_key": "hex-login-token-key",
    "meshcentral_enabled": true,
    "meshcentral_match_hostname": false,
    "meshcentral_shared_account": true,
    "rustdesk_enabled": false,
    "show_technician_name": false,
    "company_name": ""
  },
  "jobs": {
    "allow_unapproved": false
  },
  "devices": {
    "macos_name": "hostname"
  }
}
```

`remote.default` accepts `native`, `meshcentral` or `rustdesk`, the list GET
`/api/config` returns as `remote.providers`. `rustdesk` is accepted only while
RustDesk is enabled: a save that would leave it the default with
`rustdesk_enabled` off (choosing it while turning RustDesk off, or turning
RustDesk off while it is the default) is refused with **400** and writes nothing.

`remote.e2e_policy` accepts `preferred` (default) or `required`; `RMM_REMOTE_E2E_POLICY`
only sets the starting value and a saved setting wins. `preferred` allows legacy
unencrypted relay sessions only on older agents that have not pinned a device
key; `required` refuses native sessions on those agents until they update. Once
a device pins its key, E2E is required regardless of policy.

`remote.meshcentral_match_hostname` opens a device with no linked MeshCentral
node by its hostname (MeshCentral's `gotodevicername`). It is off by default;
`RMM_MESHCENTRAL_MATCH_HOSTNAME=true` only sets the starting value. A linked
node always wins. A restricted (scoped) principal gets it only when a login
token signs them in as their own MeshCentral account; otherwise they need a
linked node. A hostname with characters a MeshCentral link cannot
carry, or one that reads as a number, is refused. `POST /api/devices/{id}/remote` with `"provider":"meshcentral"`
returns `matched_by` (`"node"` or `"hostname"`), also recorded in the
`remote.start` audit entry.

With a login token key set, a MeshCentral session signs in as the caller's own
MeshCentral account (`PUT /api/users/{id}/meshcentral`) when they have one.
Otherwise `remote.meshcentral_user` is the shared account, used only by
principals with access to every device, and only while
`remote.meshcentral_shared_account` is on (the default;
`RMM_MESHCENTRAL_SHARED_ACCOUNT=false` only sets the starting value). A
restricted principal with no account of their own, or whose own account has the
shared account's name, is refused. The response's `mesh_account` is
`"personal"` or `"shared"`; the `remote.start` audit entry records it with
`mesh_user`, the account's name.

`devices.macos_name` chooses how a Mac is named: `hostname` (the default, the
hostname its OS reports) or `computer_name` (the Computer Name set on the Mac).
On some networks a Mac's hostname is a name the network gives it rather than
the name set on the Mac. Agents report both names at registration; a device's `hostname` is
the one chosen, and `reported_hostname` and `computer_name` are returned beside
it. Saving a new value renames every Mac at once; a Mac whose agent predates the
option reported no Computer Name and keeps its hostname. Every save that
carries `devices.macos_name` applies it again, so saving the same value repairs
a rename that failed (that failure answers **500**). Only a device enrolled as a
Mac gets a Computer Name. Device search matches
either name. Opening a device in MeshCentral by hostname always uses the
reported hostname. Any other value is refused with **400**, and each change is
named in the `config.update` audit entry.

`ai.autonomy_paused` stops everything the AI and MCP do without approval, for
every role at once, the administrator included; roles keep their permissions for
when it resumes. Each change is named in the `config.update` audit entry. Jobs
that ran autonomously carry `autonomy` (`query` or `preapproved`), and a
pre-approved one its `script_id` and `params` ([23-ai-autonomy](23-ai-autonomy.md)).

`jobs.allow_unapproved` lets callers with both `jobs.manage` and
`settings.manage` create a single-device job that skips approval. It is off by
default; `RMM_ALLOW_UNAPPROVED_JOBS=true` only sets the starting value, and a
saved value wins. Each change is audited as `config.unapproved_jobs` with
`{"enabled": …}`. `GET /api/config` returns it as `jobs.allow_unapproved`, and
also as `server.allow_unapproved_jobs` for older clients.

Secret fields (`ai.api_key`, `remote.meshcentral_token_key`) are write-only:
omit them or send `""` to keep the existing value. They are encrypted in
`app_settings` and never returned by the API; `GET /api/config` only returns
boolean `*_set` flags.

### Email transports

Two profiles; details in [20-email-notifications](20-email-notifications.md).

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/config/smtp` | `settings.manage` | The account transport (password resets, confirmations). Read-only: it comes from the environment |
| POST | `/api/config/smtp/test` | `settings.manage` | Test it — mails the caller's own address only |
| GET | `/api/config/smtp/alerts` | `settings.manage` | The alerts transport; `enabled` says whether alert mail will leave |
| PUT | `/api/config/smtp/alerts` | `settings.manage` | Set it. A blank host turns alert mail off; a sender or login without a host is **400** (`alerts_need_own_server`); a private relay address is refused unless `RMM_SMTP_ALERTS_ALLOW_PRIVATE=true` |
| POST | `/api/config/smtp/alerts/test` | `settings.manage` | Test the alerts transport |

## Org hierarchy

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/clients` | `clients.view` | List clients |
| POST | `/api/clients` | `clients.manage` | `{name}` |
| PATCH | `/api/clients/{id}` | `clients.manage` | `{name}` rename a client |
| DELETE | `/api/clients/{id}` | `clients.manage` | Delete with its sites, departments and their enrollment tokens; its devices become unassigned |
| GET | `/api/sites?client_id=` | `clients.view` | List sites |
| POST | `/api/sites` | `clients.manage` | `{client_id,name}` |
| PATCH | `/api/sites/{id}` | `clients.manage` | `{name}` rename a site |
| DELETE | `/api/sites/{id}` | `clients.manage` | Delete a site with its departments and enrollment tokens. **409** while it still has devices, with the count in the message — move or delete them first |
| PATCH | `/api/devices/{id}/site` | `clients.manage` | `{site_id}` reassign a device |
| POST | `/api/devices/bulk/move` | `clients.manage` | `{agent_ids, site_id, group_id?}` — all or none; up to 500 devices; every device and the destination must be in the caller's scope; each device audited as `device.move` |
| POST | `/api/devices/bulk/delete` | `devices.delete` | `{agent_ids, confirm_count}` — `confirm_count` must equal the number of distinct devices; up to 500; each deleted and audited on its own, failures listed in `failed` |

## Script library

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/scripts?category=&q=&limit=&offset=` | `scripts.view` | List scripts → `{scripts, total, limit?, offset?}`. Optional `category` and `q` (up to 200 characters), plus optional `limit` (`1`–`500`) and `offset` (`0`–`1000000`); omitting `limit`/`offset` returns all matching scripts. Invalid parameters return **400** |
| GET | `/api/scripts/{id}` | `scripts.view` | One script |
| POST | `/api/scripts` | `scripts.manage` | Create (`name,shell,body,category,params,...`). `params`: up to 8 `{name, description, kind, values[] \| pattern}`; they reach the script as `OPENRMM_PARAM_<NAME>` environment variables, and cmd scripts take none |
| PUT | `/api/scripts/{id}` | `scripts.manage` | Update. Any change to the content withdraws an AI release (audited `script.ai_release.revoked`, reason `edited`) |
| POST | `/api/scripts/{id}/ai-release` | `scripts.manage` + `ai.autonomy.manage`, unrestricted principals only | `{release:true, content_hash}` releases the reviewed content for autonomous runs; `content_hash` is the one the script was read with, and a different current content is a **409**. `{release:false}` withdraws. A script the deny list refuses is a **422**, audited `script.ai_release.refused`. See [23-ai-autonomy](23-ai-autonomy.md) |
| DELETE | `/api/scripts/{id}` | `scripts.manage` | Delete; for a proposal from AI Chat or MCP this is rejecting it |
| POST | `/api/scripts/{id}/approve` | `scripts.manage`, unrestricted principals only | Approve a library script proposed by AI Chat or MCP (`pending: true`, `proposed_by`). Until then it cannot run or be released (**409**). Approving twice, or a script a person wrote, is a **409**. Audited `script.approve` |
| GET | `/api/script-categories` | `scripts.view` | Registered categories **and** those only a script carries, with script counts → `{categories:[{name,count}]}` |
| POST | `/api/script-categories` | `scripts.manage` | Register a category (`{name}`) so it exists before any script is filed under it. 409 when the name is taken, compared without case. Audited as `script.category.create` |
| PUT | `/api/script-categories/{name}` | `scripts.manage` | Rename the category and every script filed under it (`{name:"new"}`). Onto a name in use this **merges** the two. 404 when no such category. Audited as `script.category.rename` |
| DELETE | `/api/script-categories/{name}` | `scripts.manage` | Remove the category and return its scripts to uncategorized. The scripts are kept. Audited as `script.category.delete` |
| POST | `/api/devices/{id}/run-script` | `jobs.create` | `{script_id, require_approval, params, timeout_sec?}` → approval-gated job. `timeout_sec` is optional (5–86400, default 600). `require_approval:false` is honored only when the instance allows it (`jobs.allow_unapproved`) and the caller also has `jobs.manage` and `settings.manage`. A script with parameters needs `params` (checked against its declaration). A run with parameters or script variables follows the same approval rule as any run. |

## Checks & results

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/checks?agent_id=&policy_id=&q=&limit=&offset=` | `checks.view` | List checks attached directly to a device, attached to a policy, or all → `{checks, total, limit?, offset?}`. Each check has `attachments` (`[{policy_id or agent_id, name, added_by, added_at}]`, only those the caller may see); `agent_id` / `policy_id` are set when there is exactly one. Optional `q` (up to 200 characters, applied after attachment redaction), `limit` (`1`–`500`) and `offset` (`0`–`1000000`); invalid parameters return **400** |
| POST | `/api/checks` | `checks.manage` | Create (`type,name,config,warn_threshold,err_threshold,interval_sec`, and where it applies: `attachments: [{policy_id} or {agent_id}, …]`, or the one-target shorthand `agent_id` or `policy_id`; an empty list makes it Not in use and takes an unrestricted principal). Flap policy is optional: `failure_count` (1–100, default 2), `recovery_count` (1–100, default 2), `hysteresis` (0–100, default 2), `cooldown_sec` (0–604800, default 300), `timeout_sec` (5–86400, default 180), `timeout_policy` (`count` or `ignore`, default `count`). `type` also takes the Linux and macOS service checks (`linuxservice`, `macservice`; agent 0.10.0) and the server alert rules (`connectivity`, `job_failure`, `patch_failure`, `reboot_pending`, `agent_outdated`), which run on the server and take the `config` described in [24-alert-rules](24-alert-rules.md) |
| PUT | `/api/checks/{id}` | `checks.manage` | Update. Takes every attachment: each device in the caller's scope, and an unrestricted principal when one is a policy. A body naming other targets is a **400**: attachments change through the endpoints below |
| GET | `/api/checks/{id}/attachments` | `checks.view` | `{attachments, devices}`: where it applies and how many devices (in the caller's scope) it reaches |
| POST | `/api/checks/{id}/attachments` | `checks.manage` | Attach to one more `{policy_id}` or `{agent_id}`. **409** when it is already there, or when it is an AI proposal awaiting review (one attachment only) |
| DELETE | `/api/checks/{id}/attachments/{policy\|device}/{target}` | `checks.manage` | Detach; the check stays (Not in use after its last one) |
| POST | `/api/checks/{id}/copy` | `checks.manage` | `{policy_id}` or `{agent_id}`: a copy takes that attachment; the original keeps the rest |
| DELETE | `/api/checks/{id}` | `checks.manage` | Delete |
| GET | `/api/checks/{id}/results?agent_id=&limit=` | `checks.view` | Result history |
| GET | `/api/checks/{id}/instances` | `checks.view` | Per-agent state of this check: streaks, last value/output, pending execution and its deadline |
| GET | `/api/checks/{id}/overrides` | `checks.manage`, unrestricted | For a server rule: how many devices it covers and where another rule decides instead, `{covered, overrides: [{check_id, name, scope_type, devices}]}` (`scope_type` `fleet` = the fleet default). Other check types return no overrides |
| GET | `/api/alert-defaults` | `checks.view` | The fleet default of each server rule type, `{defaults: {type: {type, config, updated_by}}, can_manage}` |
| PUT | `/api/alert-defaults/{type}` | `checks.manage`, unrestricted | Replace one fleet default; the body is the rule `config`. Unknown type **404**, invalid config **400**. Audited `alert_default.update` |

## Tasks (scheduled automation)

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/tasks?agent_id=&policy_id=&q=&limit=&offset=` | `tasks.view` | List tasks → `{tasks, total, limit?, offset?}`, with `attachments`, redacted `q` search and optional `limit`/`offset` paging as for checks |
| GET | `/api/tasks/{id}/targets` | `tasks.view` | Count of agents a run would hit (in caller scope) |
| POST | `/api/tasks` | `tasks.manage` | Create (`name, script_id` or `shell+script`, `schedule_kind` + `interval_sec` / `run_at_minute` / `days_of_week`+`run_at_minutes`, `timezone`, optional `timeout_sec` 5–86400 default 600, and `attachments` or the `agent_id` / `policy_id` shorthand, as for checks). `timezone` is the IANA zone the times of day are in (default `UTC`); anything else, `Local` included, is a **400**. `schedule_kind` `on_check_failure` takes `trigger_check_ids` (1–50 checks that run on the device; each needs `checks.view` and the right to change it), optional `trigger_on_warning`, `trigger_cooldown_sec` (60–86400, default 900) and `trigger_max_runs` (1–100, default 3), and no targets |
| PUT | `/api/tasks/{id}` | `tasks.manage` | Update. Without `timezone`, the task keeps its zone; without `timeout_sec`, the task keeps its timeout; a task that stays `on_check_failure` keeps each `trigger_*` field left out. Turning a task with targets into `on_check_failure` is a **409** unless `clear_targets: true` is sent (which detaches its targets atomically) |
| POST | `/api/tasks/{id}/run` | `tasks.manage` | Run now on every device it reaches through any attachment, once each, in the caller's scope (returns `{queued}`). Audited as `task.start`. **409** for a task that runs on check failure |
| GET | `/api/edit-proposals?kind=&status=` | the object's view permission | Edits the AI proposed (`kind`: script, check, task, policy, patch_policy; `status`: pending, applied, rejected, stale, superseded, failed), only for objects the caller may see |
| GET | `/api/edit-proposals/{id}` | the object's view permission | `{proposal, current, proposed, stale, names}`: the object now and as the proposal would leave it |
| POST | `/api/edit-proposals/{id}/apply` | the permission an edit by hand takes | Apply it as the caller through the console's own handlers. **409** when it is stale (the object changed), no longer pending, or a step is refused (status `failed`, the outcome names the step) |
| POST | `/api/edit-proposals/{id}/reject` | the permission an edit by hand takes | Reject it |
| GET, POST | `/api/tasks/{id}/attachments` | `tasks.view` / `tasks.manage` | As for checks |
| DELETE | `/api/tasks/{id}/attachments/{policy\|device}/{target}` | `tasks.manage` | As for checks |
| POST | `/api/tasks/{id}/copy` | `tasks.manage` | As for checks |
| DELETE | `/api/tasks/{id}` | `tasks.manage` | Delete |

## Policies

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/policies?q=&limit=&offset=` | `policies.view` | List policies → `{policies, total, limit?, offset?}`. Optional `q` (up to 200 characters), `limit` (`1`–`500`) and `offset` (`0`–`1000000`); invalid parameters return **400** |
| POST | `/api/policies` | `policies.manage` | `{name,description}` |
| PUT | `/api/policies/{id}` | `policies.manage` | Rename a policy / rewrite its description (`{name,description}`). Relabels only — checks, tasks and assignments are untouched. Audited as `policy.update` |
| DELETE | `/api/policies/{id}` | `policies.manage` | Delete |
| GET | `/api/policies/{id}/assignments` | `policies.view` | List assignments |
| POST | `/api/policies/{id}/assignments` | `policies.manage` | `{scope_type: client\|site\|group\|agent, scope_id}` (`group` = department) |
| DELETE | `/api/policies/assignments/{aid}` | `policies.manage` | Remove assignment. Assignments take optional `os` (`windows`/`macos`/`linux`) and `role` (`workstation`/`server`) filters, and `scope_type: global` (unrestricted principals only). Audited as `policy.assign` / `policy.unassign` |
| GET/POST | `/api/policies/{id}/exclusions` | `policies.view` / `policies.manage` | List, or add `{agent_id}`: devices the policy leaves out whichever assignment reaches them. Audited as `policy.exclude` |
| DELETE | `/api/policies/{id}/exclusions/{agentID}` | `policies.manage` | Put the device back. Audited as `policy.include` |
| GET | `/api/policies/{id}/review` | `policies.view` | Everything switching the policy on puts into effect — scopes, tasks, checks, pending AI proposals — sealed with a `fingerprint`. Tasks need `tasks.view` and checks `checks.view`; a review missing either, or read by a restricted principal (who sees only its own scopes), has no fingerprint |
| POST | `/api/policies/{id}/activate` | `policies.manage`, `tasks.view`, `checks.view` (+ `tasks.manage` / `checks.manage` when it carries AI proposals of them) | `{fingerprint}` of the review read. Switches the policy on and approves its AI proposals in one transaction; **409** when the policy changed after the review. Unrestricted principals only. Audited as `policy.activate` |
| POST | `/api/policies/{id}/deactivate` | `policies.manage` | Switch the policy off: it applies nothing until activated again. Audited as `policy.deactivate` |

## Alerts

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/alerts?status=&limit=` | `alerts.view` | List alerts |
| GET | `/api/alerts/{id}` | `alerts.view` | One alert with its lifecycle fields (occurrence count, first/last seen, observed vs threshold value, ack/resolve attribution, `version`) |
| GET | `/api/alerts/{id}/events` | `alerts.view` | The alert's timeline from `alert_events` |
| POST | `/api/alerts/{id}/ack` | `alerts.manage` | Acknowledge |
| POST | `/api/alerts/{id}/resolve` | `alerts.manage` | Resolve |
| POST | `/api/alerts/{id}/suppress` | `alerts.manage` | Silence this alert (`{note, silence_until, expected_version}`) |
| POST | `/api/alerts/bulk` | `alerts.manage` | One action over many: `{ids[], action: ack\|resolve\|suppress, note, silence_until, expected_versions{}}` |
| GET | `/api/alert-suppressions` | `alerts.view` | Active silence / maintenance windows |
| POST | `/api/alert-suppressions` | `alerts.manage` | Open a window (`kind: silence\|maintenance`, `ends_at`, `reason`) |
| DELETE | `/api/alert-suppressions/{id}` | `alerts.manage` | Cancel a window early |

## Reports

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/reports/software?scope=&id=` | `reports.view` | Scope-filtered software inventory |
| GET | `/api/reports/hardware?scope=&id=` | `reports.view` | Scope-filtered hardware inventory; each row has `last_logged_in_user` and `last_logged_in_user_at` |
| GET | `/api/reports/machines?scope=&id=` | `reports.view` | Scope-filtered machine inventory |
| GET | `/api/reports/compliance` | `reports.view` or `patches.view` | Patch compliance rows in caller scope |
| GET | `/api/reports/compliance/csv?scope=&id=` | `reports.view` or `patches.view` | The same rows as a CSV download: patch counts, reboot status and scan freshness per device. 10 downloads a minute per account (429 beyond) |

Report `scope` is `client`, `site`, or `group`; an explicitly requested scope
must be visible to the caller.

## Patch management

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/devices/{id}/patches` | `patches.view` | Missing/current patch state for a device, with `scan_state` (last attempt, last success, scan source and `freshness`) |
| POST | `/api/devices/{id}/patches/scan` | `patches.manage` | `{refresh_metadata?:false}`. Ask an online agent to scan; returns `202` with `request_id`. A scan already pending returns `409`, offline `503`. Audited as `patch.scan` with `refresh_metadata` |
| POST | `/api/patches/scan` | `patches.manage` | `{agent_ids?:[...], refresh_metadata?:false}`. Scan the listed devices (all in caller scope when omitted); any device outside the caller's scope refuses the whole request (`403`). Returns `202` with `dispatched`, `busy`, `offline` and `failed` counts |
| POST | `/api/devices/{id}/patches/install` | `patches.manage` | `{identifiers:[...]}`; dispatch only explicitly approved identifiers |
| POST | `/api/devices/{id}/reboot` | `patches.manage` | `{force?:false}`; default rejects an active native relay session |
| GET | `/api/patches` | `patches.view` | Scope-filtered fleet catalog. Each patch carries per-state device counts and an `approval` of `pending`, `approved`, `declined` or `partial`; `?approval=pending\|approved\|declined` lists the patches with at least one device in that state |
| POST | `/api/patches/{id}/approve` | `patches.manage` | `{scope_type,scope_id,decision}`; decision is `approve` or `decline`. Returns `devices`, how many changed state now. Approving again retries failed installs |
| GET/POST | `/api/patch-policies` | `patches.policies.manage` | List (`?q=&limit=&offset=` → `{policies, total, limit?, offset?}`, bounds as for `/api/policies`) or create global patch policy definitions. `timezone` is the IANA zone the window's days and minutes are in (default `UTC`) |
| PUT/DELETE | `/api/patch-policies/{id}` | `patches.policies.manage` | Update/delete a global definition. Without `timezone`, the policy keeps its zone. **409** when an edit tries to switch on an AI proposal (use activate). Unknown classifications or reboot modes, weekdays outside 0–6 and minutes outside 0–1439 are refused (400); `proposed_by`/`approved_by` in a request are ignored |
| GET | `/api/patch-policies/{id}/review` | `patches.policies.manage` | The policy's settings and scopes, sealed with a `fingerprint`. A restricted principal sees only the scopes that intersect its own, without a fingerprint |
| POST | `/api/patch-policies/{id}/activate` | `patches.policies.manage` | `{fingerprint}`. Switches the patch policy on, approving it when it is an AI proposal; **409** for a stale review. Unrestricted principals only. Audited as `patch.policy.activate` |
| GET/POST | `/api/patch-policies/{id}/assignments` | `patches.policies.manage` | List/add client/site/agent/global assignment, with optional `os` and `role` filters |
| GET/POST/DELETE | `/api/patch-policies/{id}/exclusions[/{agentID}]` | `patches.policies.manage` | Devices the patch policy leaves out |
| DELETE | `/api/patch-policies/assignments/{aid}` | `patches.policies.manage` | Delete an assignment |

Patch policy definitions are global and cannot be mutated by a restricted
principal. Install is a dedicated agent protocol action, not a script job; there
is no streaming progress/cancel endpoint. See [16-patch-management](16-patch-management.md).

## API tokens (for MCP / integrations)

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/api-tokens` | `api_tokens.manage` | List tokens (no secrets) |
| POST | `/api/api-tokens` | `api_tokens.manage` | `{name, role, user_id?, expires_in_days?}` → token (shown once); binding inherits user scope, `0`/omitted expiry means no expiry |
| DELETE | `/api/api-tokens/{id}` | `api_tokens.manage` | Revoke a token |
| GET | `/api/oauth-apps` | `api_tokens.manage` | Registered MCP OAuth applications (hosts, status, active tokens, last use) and the registration policy |
| POST | `/api/oauth-apps/{id}/approve` | `api_tokens.manage`, unscoped | Approve a pending application |
| DELETE | `/api/oauth-apps/{id}` | `api_tokens.manage`, unscoped | Revoke an application: its tokens, codes and SSO grants go in one transaction |
| PUT | `/api/config/mcp-oauth` | `api_tokens.manage`, unscoped | Registration policy: any application or only allowed hosts, and whether new ones need approval |

## Delegation rules

A scoped principal with `users.manage` or `api_tokens.manage` cannot use those
permissions to escape its authority. User lists are filtered; the principal can
manage only users whose role permissions are a subset of its own and whose every
scope is inside its scope. It cannot create an unrestricted user, delegate the
global `admin` role, or assign a role with extra permissions. A scoped principal
may issue API tokens only for itself, with a non-admin role no broader than its
own; the token inherits that user's scope.

## Departments (device groups) & destructive actions

A **department** is a device group **under a site** (Company > Site >
Department); it never spans companies/sites. Optional.

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/groups` | `clients.view` | List departments (each carries its `site_id`) |
| POST | `/api/groups` | `clients.manage` | `{name, site_id}` — `site_id` is **required** |
| PATCH | `/api/groups/{id}` | `clients.manage` | `{name}` rename a department (audited as `group.rename`) |
| DELETE | `/api/groups/{id}` | `clients.manage` | Delete a department (audited) |
| PATCH | `/api/devices/{id}/group` | `clients.manage` | `{group_id}` assign/clear — the department must be in the device's own site |
| DELETE | `/api/devices/{id}` | `devices.delete` | Delete a device (audited). AI/MCP can only *propose* it — see below |

### Device operations proposed by the AI or MCP clients

`propose_move_devices` and `propose_delete_devices` store a proposal and change
nothing. A person decides it here; approving carries it out with **the
approver's** permissions and access scope, checked again at that moment, and
each device's audit entry records the proposal and who proposed it.

| Method | Path | Permission | Description |
|--------|------|------------|-------------|
| GET | `/api/device-operations` | `devices.view` | Waiting proposals first, then recent ones. A scoped caller sees only proposals whose devices are all in their scope |
| POST | `/api/device-operations/{id}/approve` | `clients.manage` for a move, `devices.delete` for a delete | A delete needs `{confirm_count}` equal to its device count. A refusal (permission, scope, count) leaves it waiting; **409** once someone else decided it |
| POST | `/api/device-operations/{id}/reject` | same | Discard it; nothing changes |

## MCP endpoint

| Path | Auth | Description |
|------|------|-------------|
| `/mcp` | bearer with `mcp.use` + optional IP allowlist | MCP server over Streamable HTTP for external AI clients. Tool catalog/results are filtered by the caller's permissions and access scope. See [11-mcp](11-mcp.md). |

## MCP OAuth (optional)

These routes exist only when `RMM_MCP_OAUTH_ENABLED=true`, which also requires an
HTTPS `RMM_MCP_PUBLIC_URL`:

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| GET | `/.well-known/oauth-authorization-server` | none | Authorization-server metadata |
| GET | `/.well-known/oauth-protected-resource` | none | MCP protected-resource metadata |
| POST | `/oauth/register` | none | Dynamic Client Registration |
| GET/POST | `/oauth/authorize` | user credentials + consent | PKCE authorization code |
| GET | `/oauth/authorize/sso` | none (starts a provider sign-in) | Single sign-on for the consent form; returns with a five-minute, single-use grant bound to the client, redirect URI and PKCE challenge |
| POST | `/oauth/token` | code verifier or refresh token | Issue/rotate opaque OAuth tokens |

OAuth access tokens authenticate `/mcp` only and are rejected on the REST API.
See [17-mcp-oauth](17-mcp-oauth.md).

## WebSocket endpoints

| Path | Description |
|------|-------------|
| `/ws/agent` | Agent connection (see [05-agent-protocol](05-agent-protocol.md)) |
| `/ws/remote?session=&role=agent\|viewer` | Native remote relay. Agent sends `Authorization: Remote-Agent <ticket>`; viewer sends its one-time ticket and bearer identity in `Sec-WebSocket-Protocol`. Tickets are never accepted in a viewer URL. In split ingress, the agent uses the agents origin and the browser uses the console origin. |

## Script variables

See [Script variables and secrets](25-script-variables.md#api) for the authenticated
variable definition/value endpoints, scope inheritance, write-only secrets, and
`scripts.variables` permission. Library scripts accept a `variables` array of names;
values are resolved at dispatch and are never returned on the script or job.
