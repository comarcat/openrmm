# Device history

Each device's drawer has a **History** tab: one timeline, newest first, of what
the device has done. It answers "what happened to this machine?" without
piecing together the Jobs screen, the Patches tab, Alerts and the audit log, and
it keeps what those screens cannot. Before it, an OS patch install never
appeared in Jobs (it reaches the agent as a `patch_install` message, not a job),
and each result overwrote the device's single row in `agent_patches`. The error
was stored but not shown, and the next attempt erased it.

## What it shows

| Category | Entries | Read from | Permission |
|---|---|---|---|
| Updates | OS patch installed or failed (with the error the agent reported), failed patch scans, patch install and scan requests | `device_events`, `audit_log` | `patches.view`; the requests also need `audit.view` |
| Scripts | Scripts and device queries run on the device, with the end of the output when one failed | `jobs` | `jobs.view` |
| Scheduled tasks | Task runs | `jobs` with a `task_id` | `jobs.view` |
| Alerts | Alerts raised, reopened and resolved | `alert_events` | `alerts.view` |
| Remote | Remote sessions started | `audit_log` | `audit.view` |
| Device | Restarts (observed or estimated), agent updates (from → to), restart requests, enrolment, edits, moves, role changes, revocation, credential rotation | `device_events`, `audit_log` | `devices.view` for restarts and agent updates; `audit.view` for the rest |
| Online/offline | Connection changes. Off by default because they are frequent | `device_events` | `devices.view` |

The tab needs `devices.view`, and the device must be in the person's access
scope. The server omits categories the reader cannot access. Alerts also
require access to the scope recorded when the incident opened. Moving a
device does not grant the destination access to the previous site's alerts.
Audit entries require both `audit.view` and unrestricted access. They show
the time, actor and action. The full details stay in the audit log.

Category buttons choose what is shown, and **Problems only** narrows it to
failed patches, scans and jobs, and alerts raised. Entries are grouped by day.
A failed entry expands to the error or the end of the job output, and a job
links to the Jobs screen.

## What is recorded

Most of the timeline is read from records that already keep their past. The
`device_events` table (migration 055) keeps the rest:

- **Patch results.** `ApplyPatchResult` writes one event per result in the
  same transaction that updates `agent_patches`, and only for an install the
  server asked for and has no result for yet, so an agent cannot fill its own
  history by repeating results. The request ID must match the patch's current
  claim (migration 056). Older agents without an ID can answer an outstanding
  claim once. Duplicate identifiers share one outcome, with failure taking
  precedence. Error text is limited to 4,000 bytes.
- **Failed patch scans.** The error category of each scan the server asked for
  that failed: the request could not be sent (`FailPatchScan`), the agent
  answered with an error (`UpsertPatchReport`) or no answer came in time
  (`ExpirePatchScans`). A scan cut short because the device went offline is not
  recorded, since the timeline already shows the device going offline.
- **Online/offline, agent version changes and restarts.** A trigger on `agents`
  (`AFTER UPDATE OF status, version, reboot_boot_id, last_boot_at`) records them, so every code
  path that changes those columns is covered: the socket attach and detach, the
  offline sweep, heartbeats, re-registration and the inventory's boot time. A
  revoked device records nothing. A device causes these by itself, so only the
  newest 1,000 of each kind are kept for it, and 100 characters of a version.

A restart appears when the server observes a change between two known boot
IDs. The timestamp is when the server observed the change. The first ID sets
the baseline. Once a device reports an ID, a delayed inventory cannot add a
restart. On devices without a boot ID, a later boot time calculated from
uptime appears as **Estimated restart**. Inventory delays longer than two
minutes can affect that estimate.

Events are kept for 365 days (`RMM_DEVICE_HISTORY_RETENTION_DAYS`) and removed
by the daily retention sweep, or with the device. The other sources follow their
own retention, so an alert purged there leaves the timeline too.

History in `device_events` starts when the server is upgraded. Jobs, alerts
and audit entries from before then appear straight away.

## API

`GET /api/devices/{id}/history` (`devices.view`)

| Parameter | Meaning |
|---|---|
| `categories` | Comma-separated subset of `updates,scripts,tasks,alerts,remote,device,connection`. Default: every allowed category except `connection` |
| `problems` | `1` for failures and alerts raised only |
| `limit` | Page size, 1–200 (default 50) |
| `cursor` | The previous page's `next_cursor` |

The response carries `items` (each with `id`, `at`, `category`, `kind`,
`outcome` of `ok`/`failed`/`warning`/`pending`/`info`, `title`, `actor` and a
`detail` object where applicable, plus `actor_name` for known job authors), `has_more`, `next_cursor` and `categories`, the categories
this caller may read. Entries are ordered by time and then id, so entries
written in one transaction, which share a timestamp, page without loss or
repetition.
