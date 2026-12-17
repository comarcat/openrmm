# 10 — Org, RBAC, Monitoring, Tasks, Policies & Alerts

This document covers the "classic RMM" subsystems added on top of the MVP. All
verified end-to-end against PostgreSQL.

## Org hierarchy: Client → Site → Agent

- **Client** is a customer/organization; **Site** is a location under a client;
  an **Agent** belongs to a site.
- An **enrollment token can be bound to a site** (`site_id`), so agents land in
  the right place automatically at enrollment.
- Reassign a device with `PATCH /api/devices/{id}/site`.

This hierarchy is also what **policies** target (see below).

## RBAC & authentication

Roles are named permission sets, not a fixed hierarchy. Built-in roles are seeded
on startup and custom roles can be added from **Settings → Roles**.

| Built-in role | Default access |
|---------------|----------------|
| `readonly` | Dashboard, Devices, Clients & Sites, Settings self-service; remote desktop only (`devices.remote`, no `devices.files`) |
| `tech` | Operational modules: AI Chat, MCP, Jobs, Alerts, Checks/Tasks/Policies view, Scripts view, Patches, Devices remote/files/terminal, Reports |
| `admin` | Every permission: users, roles, config, enrollment, API tokens, audit, clients/sites management, device deletion |

Permissions are module/action keys such as `ai_chat.use`, `mcp.use`,
`jobs.create`, `jobs.manage`, `alerts.manage`, `checks.view`, `devices.terminal`,
`settings.manage`, and `roles.manage`. The AI autonomy permissions
(`ai.autonomy.query`, `ai.autonomy.run`, `mcp.autonomy.query`,
`mcp.autonomy.run`, and `ai.autonomy.manage` to release scripts) are held by the
built-in `admin` only; give them to others through a custom role
([23-ai-autonomy](23-ai-autonomy.md)). The
backend enforces them on every route; the UI uses the same `permissions` list from
login and `/api/me` to hide navigation/actions.

Authentication accepts three credential types as `Authorization: Bearer <token>`:
1. **Session token** — from `POST /api/auth/login` (user + bcrypt password).
2. **API token** — issued rows in `api_tokens` with a role assignment, optionally
   bound to a user for access scope.
3. **Bootstrap admin token** — `RMM_ADMIN_TOKEN` (always admin; for first setup
   and automation).

First-run: `POST /api/auth/bootstrap` creates the first admin user. It needs
`Authorization: Bearer $RMM_ADMIN_TOKEN` and is refused once any user exists —
an empty instance is otherwise claimable by whoever reaches it first.

## Script library

Reusable scripts (`name`, `category`, `shell`, `body`, `default_args`). Run one
on a device with `POST /api/devices/{id}/run-script { script_id, require_approval }`
— this creates a job on the normal approval-gated path.

**Categories** are a catalogue of their own (`script_categories`), so one can be
named before any script is filed under it; `scripts.category` still stores the
name. The editor picks from what exists or names a new one, rather than accepting
free text — free text is how a category becomes two that differ by a keystroke.
Renaming a category rewrites every script filed under it, and renaming onto a
name already in use **merges** the two, which is the only repair for a split that
already happened. Removing one returns its scripts to uncategorized; the scripts
are kept. All three are audited (`script.category.create` / `.rename` /
`.delete`).

## Monitoring checks

A **check** is attached to any number of policies and devices (see
[Shared checks and tasks](#shared-checks-and-tasks)). Types:

| Type | Measures | Threshold semantics |
|------|----------|---------------------|
| `diskspace` | free %, on `config.path` | alert when **below** warn/err |
| `memory` | free % | alert when **below** warn/err |
| `cpuload` | CPU usage % | alert when **above** warn/err |
| `ping` | host reachable (`config.host`) | fail when unreachable |
| `winservice` | Windows service running (`config.service`) | fail when not running |
| `linuxservice` | Linux systemd service (`config.service`) | pass when loaded and active |
| `macservice` | macOS launchd service (`config.service`, `config.state`) | pass when running, or loaded if requested |
| `script` | exit code (`config.shell`, `config.script`) | 0=passing, 1=warning, else failing |

Linux and macOS service checks require **agent 0.10.0 or later**. Older
agents show an unknown check state with an upgrade message; no execution is
sent to them. In mixed-platform policies, these checks apply only to the
matching OS, including coverage and inbound results. Fleet alert defaults are
independent of these check types.

- Linux requires **systemd**. Enter one unit such as `sshd` (normalized to
  `sshd.service`), `nginx.service`, or `worker@blue.service`. Only literal
  service names are accepted, with no patterns, paths or commands. A loaded,
  active unit passes, including active/exited oneshot services.
- macOS uses **launchd**. A label such as `com.apple.notifyd` defaults to
  `system/com.apple.notifyd`. Explicit `system/label`, `gui/UID/label` and
  `user/UID/label` targets are supported. `config.state` defaults to `running`;
  choose `loaded` for on-demand jobs that need not run continuously. A missing
  service or inaccessible domain fails rather than being reported healthy.

The agent reads status with fixed argument lists, without a shell. Status
queries have a ten-second limit and a 64 KiB output budget. Only a status
summary is returned; launchd output can contain environment secrets and is
never forwarded to the server or model. These checks do not start, stop,
enable, or restart services.

What applies to one device — its own checks and tasks plus those its policies
bring — is listed in the device drawer's **Checks** and **Tasks** tabs, with each
check's state on that machine and each task's last run there
(`GET /api/devices/{id}/checks` and `/tasks`). Those tabs show only enabled rows,
the set the scheduler runs; disabled ones and unreviewed AI proposals are on the
Checks and Scheduled tasks screens.

The **server** owns scheduling and threshold evaluation: the scheduler sends a
`run_check` to the online agent when a check is due (per `interval_sec`); the
agent returns a raw value/output; the server computes `passing`/`warning`/
`failing`, stores a `check_result`, and raises or resolves the alert. Checks are
**enabled on creation** by default.

The interval runs from one dispatch to the next, not from the previous result:
an agent that takes a few seconds to answer does not push the next run back.
The scheduler looks for due checks every 30 seconds, so an interval that is a
multiple of 30 seconds runs exactly on time and any other interval runs on the
first pass after it (a 45-second check every 60 seconds), never earlier.

### A dispatch is tracked, not fired and forgotten

Each `run_check` becomes a row in `check_executions` with a deadline of
`timeout_sec` plus 30 seconds (default 180s on the agent, 210s on the server).
The extra 30 seconds is there so the agent's own result, which starts counting
only when the order arrives, can land before the server records a timeout.
A partial unique index allows only **one pending execution per (check, agent)**, so an agent that is slow or has dropped is never
sent the same check again while the first is still owed. Passing the deadline
marks the execution `timed_out` — counted by `rmm_check_timeouts_total` — rather
than leaving it pending forever.

### One alert per condition, not per reading

A single reading no longer decides anything. `check_states` keeps the per-agent
streak and the check declares its own flap policy:

| Field | Default | Meaning |
|-------|---------|---------|
| `failure_count` | 2 | consecutive failures before the alert is raised |
| `recovery_count` | 2 | consecutive successes before it clears |
| `hysteresis` | 2 | band a recovering value must clear the threshold by |
| `cooldown_sec` | 300 | quiet period before the same condition may raise again |
| `timeout_policy` | `count` | `count` records one failure when a run times out; `ignore` leaves the streak unchanged. A late result never adds a second failure for the same run. It covers both timeouts: the server's, when no result arrives, and a run the agent stopped at `timeout_sec` (agent 0.12.0 marks it `timed_out`; an older agent reports an ordinary failure) |

A value oscillating on its threshold therefore produces **one** alert instead of
one per reading. `GET /api/checks/{id}/instances` shows this state per agent.

## Scheduled tasks

A **task** runs a script (from the library via `script_id`, or inline) on a
schedule. The scheduler dispatches due tasks as **pre-approved** jobs
(`tasks.manage` automation — distinct from AI-proposed scripts, which always
require human approval). Each run is linked via `jobs.task_id`. Tasks may be
attached, like checks, to any number of policies and devices.

That pre-approved dispatch is exactly why a task the AI wrote does not simply
start running. `propose_task` and `propose_check` create the row **disabled** and
stamped with `proposed_by`; the scheduler selects `WHERE enabled`, so it stays
inert until a person enables it on this screen — and enabling it is the review,
recorded as `approved_by`. The database refuses to enable an unreviewed proposal.
Rows waiting for review are badged **AI proposal** in the console. See
[07-guardrails-security](07-guardrails-security.md#configuration-proposals-the-second-gate).

**Schedule kinds** (`schedule_kind`):

| Kind | Fields | Fires |
|------|--------|-------|
| `interval` | `interval_sec` | every N seconds |
| `daily` | `run_at_minute` (minutes since midnight in `timezone`) | once per day at that time |
| `weekly` | `days_of_week` (bitmask, bit N = `time.Weekday` N, 0=Sun) + `run_at_minutes[]` | on each selected weekday, at every listed time |
| `on_check_failure` | `trigger_check_ids[]` + limits (see [Run on check failure](#run-on-check-failure)) | on the device where one of its checks fails, once per alert |

**Time zone.** `timezone` is the IANA zone (`America/New_York`, `Europe/Lisbon`,
`UTC`) that `run_at_minute`, `run_at_minutes` and the weekdays are read in,
daylight saving included, whatever zone the server or its container runs in. The
console starts a new task in the browser's zone and shows the zone next to every
time. A time a spring-forward day skips runs when that day's clock reaches it; a
time a fall-back day repeats runs once. A task created without a zone, and every
task from before zones existed, is UTC; an edit that sends no zone keeps the one
the task has.

Weekly is due-computed in `scheduler.taskDue` by finding the most recent
`(active weekday × time)` occurrence at/before now (scanning back ≤8 days) and
comparing it to the last run — so every day/time slot fires once and a missed
slot still runs on the next tick.

**Execution timeout.** `timeout_sec` sets how long each job created by the task
may run on an agent (`5`–`86400` seconds, default `600` / 10 minutes), covering
both scheduled runs and manual **Run now** runs. Older agents ignore the new
wire field and keep their 10-minute default; updated agents enforce the task's
timeout and report `[timed out after <duration>]` on `stderr` if exceeded.

**Execution mode.** Every task and every script check has an `execution_mode`:
`sandboxed` (the default for anything new) or `elevated`
([26](26-script-privilege-separation.md)). A sandboxed task runs in an
unprivileged, resource-limited worker; an elevated one runs with the agent's own
rights and is highlighted wherever it is reviewed or approved. A task that runs a
library script uses the less privileged of the task's mode and the script's.
Tasks and checks that existed before agent 0.15.0 stay `elevated` until someone
changes them. On a device whose agent is older than 0.15.0 a sandboxed task run
waits (it is not failed) and a sandboxed script check shows `unknown` with a
message to update the agent.

**One run at a time per device.** The scheduler does not start a task on a
device while its previous run there may still be going: an unfinished run
queued or sent less than its timeout (at least the 10 minutes an older agent
keeps) plus 5 minutes ago. A task whose timeout is longer than its interval
therefore does not stack up runs; it runs again once the previous run
finishes. A run whose result never arrives, or one the agent's full queue
refused (re-sent only when it reconnects), stops holding the task after that
time. Tasks run only on connected devices, so nothing stacks up for an offline
one. **Run now** is not held back.

**Run on demand.** `POST /api/tasks/{id}/run` (`tasks.manage`) enqueues the task
immediately on all its current target agents, outside the schedule (offline
agents get it on reconnect), audited as `task.start` with the caller and the
task's timeout; `GET /api/tasks/{id}/targets` returns the agent
count so the UI can confirm before firing. Both resolve a policy task's agents
via `AgentIDsForPolicy` and are narrowed to the caller's access scope.

### Run on check failure

A task with `schedule_kind` `on_check_failure` is a fix that runs where a
problem is found. It is linked to one or more checks (`trigger_check_ids`, at
most 50) and has no schedule and **no targets of its own**: when one of those
checks fails on a device, the task runs on that device, wherever the check
applies (directly or through a policy). Targets are refused (`400` on create,
`409` on attach), and so is **Run now** (`409`).

It starts when the check's alert opens, after the check's `failure_count`, and
once per alert: the decision is stored per task and alert, so the same check
result processed again does not start it twice, and a check that stays failing
does not start it again until the alert resolves and a new one opens. It does
not start:

- while the check is only in **warning**, unless the task has
  `trigger_on_warning` (off by default);
- for a check run that **timed out**, even when the timeout counts towards the
  failure (a later real failure of the same alert does start it);
- during a **maintenance window** or **alert suppression** (the alert is
  suppressed);
- while a previous run of the task may still be going on the device (see *One
  run at a time per device*);
- within `trigger_cooldown_sec` (`60`–`86400`, default `900`) of its last run
  for the same check and device; a later result of the same alert decides;
- more than `trigger_max_runs` (`1`–`100`, default `3`) times for the same
  check and device in 24 hours. Over that limit the alert timeline records that
  the task did not start.

Checks run on the agent, so the device is connected when a failure arrives; if
it disconnects before the job is sent, the job waits for it like any other job.
The job is pre-approved, like a scheduled run, and these limits are the task's
own: the AI autonomy pause switch and circuit breaker do not apply to it.

Server alert rules (`connectivity`, `job_failure`, `patch_failure`,
`reboot_pending`, `agent_outdated`) cannot be linked; a task linked to the job
failure rule could start itself. A disabled task, and an AI proposal nobody has
accepted, never starts.

**What the script gets.** The check, its status and a one-line copy of its last
output reach the script as environment variables (`RMM_CHECK_ID`,
`RMM_CHECK_NAME`, `RMM_CHECK_TYPE`, `RMM_CHECK_STATUS`, `RMM_CHECK_OUTPUT`,
`RMM_ALERT_ID`), on agents 0.14.0 and later and
never in CMD; see [Script variables](25-script-variables.md).

**Where runs show.** Each start, refusal over the limit or failure to start is
an event on the alert's timeline (`task_run`, with a link to the job) and an
audit entry `task.check_failure_run` written by `scheduler`, marked
`"automatic": true`. Like the other machine-written entries it is removed after
`RMM_AUDIT_RETENTION_DAYS` (see [Retention](07-guardrails-security.md#retention)).
Run history is kept in `task_check_runs`.

**Access.** Who may see and change the task follows from its checks, as it
would from a task's own targets: a restricted user sees it when one of its
checks reaches a device in their scope, and changes it only when every one of
them does, directly. Linking a check needs `checks.view`, the right to
change that check, and an approved check (unreviewed AI check proposals cannot
be linked). Attaching a check that triggers an `on_check_failure` task also
requires `tasks.manage` and the right to manage every linked task, and policy
activation reviews list and seal every `on_check_failure` task linked to the
policy's checks. A policy cannot include such a task directly.

## Shared checks and tasks

A check or scheduled task is not owned by one policy or device: it is
**attached** to any number of them (`check_attachments`, `task_attachments`,
migration 037). A device gets it when one attachment reaches it: the device
itself, or a switched-on policy whose assignment reaches the device and does
not exclude it. It runs there **once**, however many attachments reach the
device, and its history stays with the check and the device. One "Disk D:"
check attached to both "File server" and "Backup server" is edited once and
watches every server either policy reaches.

- **Not in use.** A check or task with no attachment is kept, listed as Not in
  use, ready to attach again. Removing a policy or a device removes its
  attachments, never a check or task the attachment pointed at.
- **Make a copy for this policy.** For different thresholds or schedules in one
  policy, `POST /api/checks/{id}/copy` (or the editor's button inside a policy)
  moves that attachment to a new copy and leaves the original everywhere else.
- **Who may change it.** Seeing a shared item takes one attachment the caller
  may see. Changing, attaching, detaching, copying, deleting or silencing it
  takes every attachment: each device in the caller's scope and, for a
  restricted user, no policy at all. A restricted user sees only the
  attachments in their scope.
- **AI proposals.** A check or task the AI proposed, not yet approved, has one
  attachment only. A policy's activation approves only the proposals attached
  to it alone, so approving one policy never makes anything live through
  another. A policy's review lists every check and task attached to it; editing
  a shared one makes every open review of its policies stale.
- **Silences.** A check-scoped silence records what it covered when it was
  made: the devices the check was attached to directly, each with its scope,
  and whether it had a policy attachment, which only an unrestricted
  administrator may silence. Attaching the check somewhere later never widens a
  silence. A policy-scoped silence covers the policy's checks on the devices
  that policy reaches, not on devices only another policy reaches.

## Policies (inheritance)

A **policy** bundles checks and tasks and is **assigned to a scope**: a client, a
site, a department, or a specific agent (`policy_assignments`). An agent
inherits every policy whose scope covers it (its own id, its department, its
site, or its client). The console's policy drawer assigns to any of the four
(`POST /api/policies/{id}/assignments`, where a department is `scope_type:
group`) and shows a department with its site, since two sites may each have one
of the same name. Resolution happens
in the store (`ChecksForAgent` / `TasksForAgent`), so one policy can push a
baseline of checks/tasks to a whole client at once.

`PUT /api/policies/{id}` renames a policy and rewrites its description. It is a
relabel: the checks, tasks and assignments hanging off it are untouched, which
is the point — a typo in the name of a policy assigned across the fleet used to
be fixable only by rebuilding the policy, losing everything it contained.
Audited as `policy.update`.

The policy drawer manages what a policy **contains**, not only what it is
assigned to: each check and task can be edited in place, tasks can be enabled and
disabled there, and a new one can be added with the policy pre-selected as its
target. The forms are the ones the Checks and Scheduled tasks screens use.
Changing a policy's contents takes `checks.manage` / `tasks.manage`; renaming the
policy itself takes `policies.manage`.

### Targeting by OS and device role, and exceptions

An assignment can be narrowed to the devices of its scope that run one OS
(`os`: `windows`, `macos`, `linux`) and/or play one role (`role`:
`workstation`, `server`); empty means any, which is how every assignment
behaved before (migration 033). One policy can carry several assignments with
different filters — "Client A · Windows · servers" and "Client B · Linux" — and
a **global** assignment (`scope_type: global`) reaches every matching device of
the fleet. Making or removing a global assignment takes an unrestricted
principal. Policies **add up**: a Windows server in Client A that is reached by
the client-wide "Base" policy and by the "Servers" policy gets both.

A device's role is detected from its inventory: Windows from its product type
(agent 0.11+, `platform_family`) or, for older agents, its edition name
("Windows Server …"); a Mac is a workstation; Linux has no role until an
administrator sets one. Any device's role can be corrected on its page —
a Mac that serves, a Linux desktop — with `PUT /api/devices/{id}/role`
(`devices.manage` and an unrestricted principal, since the role decides which
fleet-wide policies reach the device; audited as `device.role`); the correction wins over
detection. The Devices list filters by role, including the devices with none.

**What a device can and cannot change.** The OS an assignment filters on is
the one the device enrolled with: a later registration naming another OS is
not believed (the server keeps the enrolled OS and logs `agent: kept the
enrolled OS`). The detected role is set once, from the enrolled OS and the
first inventory that implies one, and later inventories do not change it —
only the administrator's correction does. So a device already enrolled cannot
move itself into the policies meant for another OS or role, and with them
their scripts and the script variable values they carry. Enrollment itself is
still the device's word: whoever holds an enrollment token can enroll a
machine that claims any OS. Filters choose *which kind* of device gets a
policy; they are not an access boundary. Keep a secret for one kind of device
in the client, site, department or device scope of those devices rather than
in a global value, and correct the role of devices whose policies matter.

**Exceptions** leave chosen devices out of a policy whichever assignment
reaches them (`GET/POST /api/policies/{id}/exclusions`,
`DELETE /api/policies/{id}/exclusions/{agentID}`, `policies.manage`, audited as
`policy.exclude` / `policy.include`). The Exceptions tab of the policy drawer
lists them; patch policies have the same in their form.

Every query that decides what reaches a device — effective tasks and checks,
the check scheduler, "run now", check coverage, the governing server rule, the
inapplicable-alert sweep and patch policy resolution — uses one SQL definition
of reach (scope, switch, filters, exceptions), so they cannot disagree. Server
alert rules keep their precedence (the broadest scope decides; a global rule
holds for every device), and at the same level an assignment narrowed by OS or
role outranks one that is not. The activation review shows each assignment's
filters and the exceptions, and seals both in its fingerprint.

### Switching a policy on and off

A policy has its own switch (`policies.enabled`, migration 032). Switched off,
it applies **nothing**: none of its tasks, checks or server alert rules reach
any device, whatever each one's own flag says. Every query that decides what a
device gets honours the switch — effective tasks and checks, the check
scheduler, "run now" on a policy task, the devices a check covers, and the
server rule that governs a device — and the sweep that closes the alerts of
checks that stopped applying closes those of a switched-off policy too.
Switching it off is one step (`POST /api/policies/{id}/deactivate`, audited as
`policy.deactivate`); its tasks and checks keep their own flags, so switching
it on again restores exactly what applied before. A person's new policy starts
switched on, as policies always did.

Switching a policy off stops future application of its configuration. It does
not cancel a job that was already created from an approved task or an authorized
manual run; that job may still be delivered after the device reconnects.

Switching a policy on goes through a **review**. `GET /api/policies/{id}/review`
returns everything the click puts into effect — the scopes, every task with its
script and schedule, every check with its settings, and which of them are AI
proposals — sealed with a fingerprint. The console shows it in one dialog, and
`POST /api/policies/{id}/activate { "fingerprint": "…" }` switches the policy
on and approves, in the same transaction, every AI proposal it carries. The
server re-reads the policy with its rows locked and refuses the activation
(409) when it no longer matches the review — an assistant that proposed one
more task while the dialog was open, or a colleague who edited a script — and
the console reloads the review for a second reading. A task or check a person
switched off stays off. Activating takes `policies.manage` and an unrestricted
principal, as every policy mutation does, plus `tasks.view` and `checks.view`:
nobody switches on what they cannot read. Approving the AI tasks or checks
inside also takes `tasks.manage` or `checks.manage`, so the activation never
makes an approval its caller could not make alone. The review shows only what
its reader may see — without `tasks.view` or `checks.view` that section is left
out and the review carries no fingerprint, and a principal confined to some
clients sees only the scopes it controls, as the assignment listing does. Audited as `policy.activate`
with the policy name and the number of tasks and checks approved.

### Policies proposed by AI Chat and MCP

`propose_policy` creates a policy **in one piece**: its name, where it applies
(clients, sites, departments or devices), and the tasks and checks or server
alert rules it carries, with the same fields and validation as `propose_task`
and `propose_check` (at most 25 of each). All of it is written in one
transaction, **switched off** and attributed (`proposed_by`), and a refusal
anywhere in the request writes nothing. The database refuses to switch on an
AI policy nobody reviewed (`policies_proposal_needs_review`), as it already did
for tasks and checks. A person reads it in Policies and activates it as above;
to reject it, they delete it. No tool assigns or activates an existing policy,
so the model can never widen the reach of something already running.

Migration 032 keeps what applied applying: before it, a policy had no review of
its own and a person reviewed an AI policy by assigning it (no tool assigns), so
an AI policy that has an assignment is marked reviewed (`approved_by =
'migration:032'`); an unassigned one, which applied to nothing, now waits
switched off.

AI-proposed tasks and checks outside a policy are approved through the same
kind of review: switching one on in the console opens a dialog with its target,
schedule or settings and the script itself, and confirming it approves and
enables it (`task.approve` / `check.approve` in the audit log).

## Alerts

Raised automatically when a check is `failing`/`warning` or an agent goes offline
(no heartbeat for >3 min). A partial unique index guarantees **at most one open
alert per source**, so alerts don't spam. When the check recovers (or the agent
returns), the alert **auto-resolves**. Operators can `ack` or `resolve` manually.

Severities: `info` / `warning` / `error`. Statuses: `new` / `acked` / `resolved`.

An alert is a lifecycle rather than a row that appears and disappears. It
deduplicates on a `condition_key` and counts occurrences with first/last-seen
times; it records the observed and threshold values that raised it, who
acknowledged or resolved it and how, and what it reopened from when a resolved
condition returns. `alert_events` keeps the timeline
(`GET /api/alerts/{id}/events`).

Two operators acting at once cannot silently overwrite each other: the alert
carries a `version` and the mutating endpoints accept `expected_version`. Bulk
actions (`POST /api/alerts/bulk`) take a map of expected versions for the same
reason.

**Silencing.** A `silence` or `maintenance` window (`alert_suppressions`) stops a
known-noisy condition or a planned outage from mailing, with a reason and an
author, without deleting the alert or disabling the check. Silence one alert with
`POST /api/alerts/{id}/suppress`, or open a standing window with
`POST /api/alert-suppressions`.

**Retention.** Monitoring history is pruned daily, 90 days by default, tunable
with `RMM_ALERT_RETENTION_DAYS`, `RMM_CHECK_RESULT_RETENTION_DAYS` and
`RMM_NOTIFICATION_RETENTION_DAYS`. The purge never age-deletes an active alert, a
pending check execution, or queued mail — it trims history, it does not drop work
still in flight.

## Endpoint summary

See [04-api-reference](04-api-reference.md) for the full list. New groups:
`/api/auth/*`, `/api/users`, `/api/clients`, `/api/sites`, `/api/scripts`,
`/api/checks`, `/api/tasks`, `/api/policies`, `/api/alerts`.

## Server alert rules

Checks also manages connectivity, failed jobs and patches, pending reboots and outdated agents. These rules run on the server, use the broadest assigned scope first, and fall back to configurable fleet defaults. See [Alert rules](24-alert-rules.md) for precedence, configuration, API and email selection. Alerts remains the incident inbox.
