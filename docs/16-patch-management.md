# 16 — Patch Management

> **Status: implemented.** Backend, agent, scheduler, REST API, scope/RBAC,
> audit, compliance report and console screens exist. Agent 0.4.2+ is required.

## Implemented flow

1. The scheduler requests scans roughly every six hours for online agents, or an
   operator requests one with `POST /api/devices/{id}/patches/scan`.
2. The agent shells out to the native OS update mechanism and sends a
   `patch_report` of currently missing updates.
3. The server upserts the global `(os, identifier)` catalog and per-device state.
4. An operator creates an approval/decline decision at global, client, site or
   device scope, or a policy auto-approves matching classifications after the
   configured age. A device that reports the patch later, or reports it again
   after an install, takes the most specific decision that covers it (device,
   then site, then client, then global); without one it is pending. The newest
   decision replaces the narrower ones inside its scope, so a fleet-wide
   approval is not undone by a site's older decline on that site's next scan.
   Approving again moves failed installs back to approved, which retries them.
5. Manual or in-window policy installation claims only identifiers currently
   approved for that device, marks them installing, and sends an explicit
   `patch_install` list. An empty list never means "install everything".
6. `patch_result` records each outcome and sets `reboot_pending` when needed.
7. A manual reboot is delayed 60 seconds. It refuses an active native/files/
   terminal session unless `force:true`; automatic policy reboot always waits
   until no such session is active.

Patch installation is a dedicated protocol operation, not a `jobs.kind=patch`
job and not the normal 10-minute script-job lifecycle. There is no streaming
install progress; status changes when the result frame arrives.

## Scan attempts, freshness and compatibility

A scan request is reserved in `agent_patch_scan_state` before it is sent. The
server assigns its request ID, attempt time and six-minute deadline. A device
can have one pending scan. A second request returns HTTP 409; a device that
cannot receive the request returns HTTP 503 and its reservation is released.
The fleet endpoint returns actual `dispatched`, `busy`, `offline` and `failed`
counts, after checking all selected devices against the caller's scope. A 202
response means the command was queued for the agent, not that scanning started
or that the catalog was refreshed. Each dispatched scan is audited as
`patch.scan` with the device's hostname and `refresh_metadata`, since a refresh
runs `apt-get update` as root on the endpoint. Disconnecting the current transport releases
its pending request; a replaced transport cannot release newer work.

The regular six-hour scheduler uses cached APT metadata by default. Failed,
timed-out and offline attempts retry based on the last attempt, initially after
15 minutes, doubling up to six hours. Polling and scheduling expire abandoned
requests. Manual requests may retry sooner, but cannot replace a pending scan.
An agent declines overlapping scans with the safe `busy` category instead of
queuing them behind a potentially long installation or reboot operation.

Device patch responses and compliance rows include `scan_state`. It contains
`request_id`, `refresh_metadata`, `status`, `last_attempt`, `deadline`,
`last_success`, `last_metadata_refresh`, `scan_mode`, `error_code`,
`consecutive_failures` and `freshness`. All times come from the database
clock, and deadlines and freshness are judged against that same clock. The
historical `last_metadata_refresh` records the last successful explicitly
refreshed catalog; it does not certify a later cached scan. No file modification
time is treated as proof of freshness. `agents.last_patch_scan` remains the last
successful scan for existing consumers.

The console distinguishes cached, explicitly refreshed, native OS and legacy
sources. Freshness is shown beside the compliance status and never changes it.
A device whose last successful scan found no missing patches, with no failed
install and no pending reboot, is `compliant` whatever the scan source, so
scheduled cached scans, older agents and offline devices do not turn `unknown`.
Only a device that has never reported a successful scan is `unknown`. Only a
successful refreshed or native scan within the last 24 hours is shown as
verified; pending, failed, stale, cached and legacy results are shown as
unverified, so an operator can request a refreshed scan before relying on a
clean result. The scan covers OS packages, not Docker image releases or locally installed
application updates. A native OS scan is labelled native, not represented as a
verified APT catalog refresh.

A matching successful report reconciles inventory and attempt state in one
transaction. Failed scans preserve every prior missing, approved, excluded,
installing and failed row, including installation diagnostics and approvals,
and the scan source shown stays that of the retained findings. A scan
requested while an installation runs on the device is refused as busy
without scanning.
Cached and legacy reports merge findings conservatively: omission alone cannot
remove a known missing package or downgrade a known security classification.
Only successful explicitly refreshed/native reports reconcile absent findings;
confirmed installation results can separately mark a package installed.
Non-authoritative reports preserve known versions, titles, KBs and CVE lists
(filling only a list that is still empty, so one endpoint cannot grow the CVEs
every device shows) and retain reboot requirements, including catalog entries
shared by other devices. They cannot reopen installed patches or interrupt installing claims.
An authoritative report predating a later install claim or install result (success or failure)
also cannot reopen or delete that work. The server dates claims and results separately for
this comparison. This is observation ordering, not an execution-order guarantee:
a claim predating a scan reservation can still be delivered to the agent later.
The agent's mutex continues to prevent simultaneous native operations.

The protocol adds optional `request_id` and `refresh_metadata` fields to
`patch_scan`, and optional `request_id`, `scan_mode` and `error_code` fields to
`patch_report`. Empty requests and older reports still decode. Old, duplicate
and expired IDs cannot replace inventory or clear a newer request. An agent
older than request IDs scans only when asked and never echoes the ID, so a
report without an ID that arrives while a request is pending is the answer to
that request: it completes it as a `legacy` scan (or fails it, keeping the
attempt time for backoff), merges findings conservatively and never claims
freshness, even when a refresh was asked for. Older agents therefore keep their
inventory current and do not fall into timeout backoff. Current agents always
echo the ID. Unsolicited legacy reports outside pending work are merged the same
way. Upgrade agents to get cached, refreshed and native provenance. The console
handles older APIs with missing state fields as unknown freshness.

## Explicit APT metadata refresh

The console's **Refresh package metadata** option, or
`{ "refresh_metadata": true }`, enables a private APT catalog for that scan.
The agent creates a temporary parent and `lists` directory with mode 0755 so
APT's `_apt` sandbox can traverse them. An extra `-c scan.conf`, read after
normal configuration, clears `APT::Update::Pre-Invoke`,
`APT::Update::Post-Invoke` and `APT::Update::Post-Invoke-Success` hooks. APT uses
that private lists directory, disables binary package caches, sets retries to
zero, sets HTTP/HTTPS timeouts to 25 seconds, and sets
`APT::Update::Error-Mode=any` so a partial refresh is a failure.

Only a successful `apt-get update` is followed by `apt-get -s -o
Debug::NoLocking=true upgrade`, using the same configuration and catalog. This
never invokes install, dist-upgrade, remove or reboot, and never changes host
catalogs, caches, sources, keys or trust configuration. A failed refresh has no
cached fallback. Commands use fixed Go argument arrays without a shell. The
whole scan has a four-minute deadline; each command's stdout and stderr are
bounded to 4 MiB. Linux cancellation kills the process group, including acquire
children, and command/pipeline waiting is bounded before temporary cleanup.

Scan errors are fixed categories (`busy`, `timeout`, `permission`, `output_limit`,
`refresh_failed`, `scan_failed`, `unsupported`, `offline`,
`refresh_unverified`). Raw repository output, URLs, credentials and runner errors
are not stored in scan state or sent in scan reports. Package installation stays
separate and follows existing human/policy approval rules. Windows, macOS and
DNF retain their native scan mechanisms. No CVE matching engine or application
feed is added.

## Agent implementations

The agent remains CGO-free and invokes native tools:

- Windows: PowerShell/WUA;
- Debian/Ubuntu: apt tooling;
- Fedora/RHEL family: dnf update metadata;
- macOS: Before installing, the agent runs `/usr/sbin/softwareupdate -l`
  again with the C locale. It installs each approved label separately,
  starting with listed updates that need no action. One failure leaves
  earlier results intact. All calls share the 45-minute install deadline.
  The list command gets at most five of those minutes.

A successful install requests a restart when the list says `Action: restart`
or the installer asks for one. If the list command fails, a successful
install requests a restart as a precaution. If the command succeeds but a
label has disappeared, only an explicit installer request sets that flag.

**Manual shutdown on macOS.** When the list says `Action: shut down`, the
agent leaves that update for an operator to install on the Mac. If only
the installer reports that the Mac must shut down, shut it down to finish
the update and scan again. In both cases the update appears as **Failed**
with instructions. The agent never powers off the Mac. A shutdown requested
during installation suppresses the automatic restart request for that run.
A restart already pending from an earlier run remains pending.

On a Mac with Apple silicon, `softwareupdate` installs a macOS update only with
the password of a user who owns the volume (its `--user` and `--stdinpass`
options). The agent has no such password, so that install fails and the update
shows as failed: install it on the Mac, or through an MDM. The agent tries the other approved updates independently within the time limit.

Metadata quality differs by OS: CVEs and classification are as complete as
what each update mechanism reports.

## Data model

- `patches`: catalog deduplicated by `(os, identifier)`, with title,
  classification, KB, CVEs, reboot flag and first/last seen.
- `agent_patches`: device state (`missing`, `approved`, `installing`, `installed`,
  `failed`, `excluded`), available version, timestamps and error.
- `patch_approvals`: latest manual/policy `approve` or `decline` decision at
  global, client, site or agent scope.
- `patch_policies`: enabled flag, auto-approve classifications/age, exclusions,
  maintenance window in the policy's time zone, and reboot mode.
- `patch_policy_assignments`: policy to client/site/agent.
- `agents.last_patch_scan` and `agents.reboot_pending`.
- `agent_patch_scan_state`: the current attempt and separate successful scan /
  verified catalog timestamps (migration 049).

## API and permissions

Read state with `patches.view`; scan, approve, install and reboot require
`patches.manage`; policy CRUD requires `patches.policies.manage`. Compliance can
be read with `reports.view` or `patches.view`.

Relevant routes:

```text
GET  /api/devices/{id}/patches
POST /api/devices/{id}/patches/scan      { refresh_metadata?: false }
POST /api/patches/scan                   { agent_ids?: [...], refresh_metadata?: false }
POST /api/devices/{id}/patches/install   { identifiers: [...] }
POST /api/devices/{id}/reboot            { force?: false }
GET  /api/patches[?approval=pending|approved|declined]
POST /api/patches/{id}/approve           { scope_type, scope_id, decision }
GET  /api/reports/compliance
GET  /api/reports/compliance/csv[?scope=client|site|group&id=]
GET/POST/PUT/DELETE /api/patch-policies...
GET  /api/patch-policies/{id}/review
POST /api/patch-policies/{id}/activate   { fingerprint }
```

Each catalog row counts the in-scope devices in every state (`pending_count`,
`approved_count` waiting to install, `installing_count`, `failed_count`,
`installed_count`, `declined_count`) and sums them up as `approval`:

- `pending`: no device has a decision;
- `approved`: approved on every device that reports it, whatever the install
  did since (waiting, installing, failed or installed);
- `declined`: declined on every device that reports it;
- `partial`: a mix, such as approved for one client and declined for another,
  or undecided on some devices.

`?approval=` lists the patches with at least one device in that state, so a
partial patch appears in each list it has devices in. The console's Catalog tab
shows the same lists (All, Pending, Approved, Declined), a page at a time as
Reports does: 50, 100 (default), 250 or 500 rows per page, remembered in the
browser. An operating-system filter (All systems, Windows, macOS, Linux, the
same families as Devices) narrows the rows; it combines with the list and the
search. Each list, each new search and each system starts at its first page.
The counts on the list buttons cover the whole catalog for the chosen system.

All device operations are access-scope checked. A restricted principal cannot
approve globally. Patch policy definitions are global: restricted principals can
see intersecting assignments but cannot create/update/delete global definitions.
Audit events include scans, approvals/declines, installs, policy changes and
reboots.

The AI/MCP catalog provides `list_patches` (read) and `install_patches`.
`list_patches` retains its `patches` array and also returns `scan_state`, so a
read-only consumer can distinguish findings from unverified or failed scans, and
`reboot` (`status`, `reason`, `checked_at`, `observation_fresh`, `pending`,
`pending_since`, `requested_at`, `observed_at`): the device's reboot status,
where `observation_fresh: false` marks the last known state of a device that is
not reporting. The
second one acts, and is bounded by the approval step rather than by the tool:
`DispatchInstall` claims through `ClaimApprovedPatches`, so it can only install
identifiers a person **already approved**, and an unapproved one installs nothing.
It must name identifiers explicitly — an empty list is rejected rather than
treated as "install everything".

There is deliberately **no tool to approve a patch**. Approval is the human
decision about what enters the fleet, and an assistant that could approve and then
install would make the bound above circular. Operators approve through the scoped
human API/UI or preconfigured policy automation.

### Targeting and exceptions

Patch policy assignments take the same `os` and `role` filters and the global
scope as policies (docs/10), and a patch policy can leave chosen devices out
(`GET/POST /api/patch-policies/{id}/exclusions`,
`DELETE /api/patch-policies/{id}/exclusions/{agentID}`, audited as
`patch.policy.exclude` / `patch.policy.include`). `PatchPoliciesForAgent`
resolves them with the same reach definition as policies.

### Patch policies proposed by AI Chat and MCP

`propose_patch_policy` (with `patches.policies.manage`, unrestricted principals
only) proposes a patch policy — the classifications to auto-approve and after how
many days, exclusions, the maintenance window in an IANA time zone, reboot
behaviour, and the clients, sites or devices it covers. It is written in one
transaction **switched off** and attributed (`proposed_by`); until a person
activates it, it approves, installs and reboots nothing (`PatchPoliciesForAgent`
selects `WHERE enabled`). `list_patch_policies` lets the model see what already
exists. The database refuses to switch on an AI proposal nobody reviewed
(`patch_policies_proposal_needs_review`), and `PUT /api/patch-policies/{id}`
answers 409 when an edit tries to: the console's Activate button shows the
settings and scopes in a review sealed with a fingerprint, and
`POST /api/patch-policies/{id}/activate` refuses (409) a review that no longer
matches. Audited as `patch.policy.activate`. The REST API ignores `proposed_by`
and `approved_by` in a request — provenance is recorded by the server — and
rejects an unknown classification or reboot mode, a weekday outside 0–6, a
window minute outside 0–1439 or an empty exclusion.

## Policy behavior

- `window_days` uses `0=Sunday` through `6=Saturday`.
- The window's days and start/end minutes are read in the policy's `timezone`
  (an IANA zone such as `America/New_York`, daylight saving included), never in
  the server process's zone. The console starts a new policy in the browser's
  zone. A policy created without a zone, and every policy from before zones
  existed, is UTC; an edit that sends no zone keeps the one it has.
- An empty day list permits any day.
- Exclusions match identifiers/classifications as implemented by the store.
- Within an open assigned policy window, the scheduler installs approved patches
  for online endpoints. It reboots only after no approved identifiers remain and
  at least one open policy allows reboot.
- Scheduler/hub state is process-local. Patch automation supports the documented
  single server replica only; multiple schedulers would not be a supported HA
  deployment.

## Remaining limitations

- No streamed percentage/progress or cancellation for a running package-manager
  operation.
- No durable dispatch queue equivalent to job-result outbox for patch requests;
  offline manual scan/install returns `503`, and policy work waits for a later
  scheduler tick.
- A maintenance window has one zone for all of a policy's endpoints, not each
  endpoint's own, and does not model holidays, blackout calendars or
  deadline/force-after-N-hours behavior.
- Reboot suppression detects active OpenRMM native relay sessions, not arbitrary
  local user activity or third-party remote sessions.
- Compliance is based on the latest reported data and can be stale; platform
  health/alert delivery remains an operator responsibility.
- Cached APT scans retain older findings conservatively. Request a fresh scan
  to reconcile findings resolved outside OpenRMM. OS-native classification and
  repository completeness still depend on their providers.

## Compliance table

Patches > Compliance includes the device description from Devices. The search
filters hostnames and descriptions. Click any data column heading to sort, then
click it again to reverse the order. Counts sort numerically and last scans
chronologically; empty values stay last in either direction. Row actions stay
attached to the displayed device. The report API adds `description` to each
row without changing existing fields or the caller’s access scope. Click a
hostname to open the device's full panel, the same one Devices and Clients &
Sites open; the link needs `devices.view`, because the panel reads the device.

The last-scan column shows one line per device: the short freshness (Verified,
Pending, Failed, Stale or Unverified) and the time of the last successful scan.
Click it to show that device's scan source, error, last attempt, last success
and last verified catalog refresh. **Expand details** opens every row and
**Collapse details** closes them; the choice is stored per signed-in user in
this browser. The device's own Patches tab always shows the full details.

The table is drawn a page of devices at a time, as Reports does: 50, 100
(default), 250 or 500 devices per page, remembered in the browser. In the tree
view a page still holds that many devices: each page repeats the Client, Site
and Department rows above its devices (their counts stay the whole branch's),
and a collapsed branch stays on the page where its devices would have been. A
new search, sort, view or page size starts at the first page; opening or
closing a branch keeps it. **Scan all** and **Download report** still cover
every device, not only the page on screen.

**Download report** saves `patch-status-YYYY-MM-DD.csv` from
`GET /api/reports/compliance/csv`: one row per device the caller may see, not
only the rows the search leaves on screen. The server builds it from the same
rows and access scope as the compliance report, and `?scope=&id=` narrows it to
one client, site or department the caller can see (403 otherwise). Columns, in
this order (new ones are only ever added at the end):

`hostname`, `description`, `os`, `client`, `site`, `department`,
`agent_status`, `compliance`, `missing_total`, `missing_security`, `approved`,
`failed`, `reboot_status`, `reboot_reason`, `reboot_observation_fresh`,
`reboot_checked_at`, `reboot_pending_since`, `last_scan`, `scan_status`,
`scan_freshness`, `scan_mode`, `scan_error`, `scan_last_attempt`,
`scan_last_success`, `scan_last_metadata_refresh`,
`scan_consecutive_failures`, `agent_id`.

Times are RFC 3339 in UTC, empty when unknown. A device that was never asked to
scan reads `unknown` / `unknown` / `legacy` in the scan columns. `scan_freshness`
is the server's value (`verified`, `native`, `unverified`, `stale`, `pending` or
`unknown`). Device-reported text such as hostnames and reboot reasons is
written as spreadsheet text, never as a formula. Each account can download the
report 10 times a minute; beyond that the server answers 429.

The Organization view groups devices by their existing Client, Site and
Department IDs. Sites show a Department level when at least one device in that
site belongs to a department; sites with no departments list their devices
directly under the site. The tree starts expanded when authorized organization
metadata is available. List view remains available; the choice is stored per
signed-in user and screen in this browser. No organization hierarchy or
department assignment is changed.

Column sorts apply within each branch in the tree; client, site and department
branches sort by name, then ID, with unassigned and unavailable groups last.
Counts reflect only authorized devices matching the current filters. Searching a
hostname, description, client, site or department temporarily opens matching
branches; clearing search restores manual expansion. Polling keeps the current
expansion and selected device. Scan all includes every filtered device, even
inside collapsed branches. The report adds `client_id`, `site_id` and `group_id`
without changing its access scope. Devices uses a neutral list when the viewer
lacks `clients.view` or organization metadata is unavailable.

## OS reboot observations

Building on the patch/reboot workflow in PR #35 and pending-reboot alerts in
PR #242, upgraded agents include an optional `reboot` observation in their
20-second heartbeat. It contains `status` (`required`, `not_required`, or
`unknown`), a bounded reason (2048 bytes), and an optional boot identity (128
bytes). The server timestamps receipt and preserves the first positive detection
until a conclusive negative observation. Omitted fields from older agents leave
state unchanged. An unknown observation records the failed check but retains
any previous positive flag and its first-detected time.

Linux checks `/var/run/reboot-required` (without following symlinks or blocking on special files). An absent marker is conclusive only on Debian/Ubuntu-family systems; other distributions and macOS report unknown. Windows checks Component Based Servicing (`RebootPending`) and Windows Update (`RebootRequired`) in the 64-bit registry view (`WOW64_64KEY`), deliberately excluding `PendingFileRenameOperations` because routine software and temp-file cleanup writes it continuously without requiring an OS restart. Registry access failures are unknown unless another check positively requires a restart. These are OS indicators, not a guarantee that every installed application has no outstanding restart requirement.

The Devices list has a sortable restart-status column and filters; its detail shows the reason, first detection, last check, and request and observed boot-change times. Observation freshness (`reboot_observation_fresh`) is evaluated server-side against the database clock so browser clock skew cannot misclassify live state. An observation older than two minutes, an offline or revoked device, or an unknown check cannot display a healthy restart-status badge. A retained positive flag remains visible as last known required. Patch compliance status remains `compliant` when a scanned device has zero missing patches and no confirmed `reboot_pending` flag, while still exposing the device's reboot observation status and freshness.

Sending a reboot command records a request and never clears `reboot_pending`. Concurrent or repeated manual requests are rejected for 15 minutes (HTTP 409). A failed queue delivery restores the previous request state so it can be retried. The active native remote-session guard checks both the in-memory live relay viewer registry (protecting sessions for their full lifetime beyond the 2-minute pairing ticket TTL) and pending pairing tickets; manual `force:true` overrides are recorded in the audit log. Automatic policy reboots require either a positive OS observation received within the last two minutes or an explicit patch-installation result requiring reboot. This patch source preserves support for macOS, DNF and older agents without inventing an OS observation or freshness timestamp. Migration 048 preserves existing patch-derived pending flags; unknown observations retain that source until a conclusive `not_required` observation arrives or, for patch-only pending flags on platforms that cannot report OS `not_required` (such as non-Debian Linux and macOS), until a changed boot identity is observed.

Automatic delivery is limited to one request per OS pending episode or distinct server-dispatched patch-installation result, even after 15 minutes or a changed boot identity. A persistent marker cannot cause an endless automatic reboot cycle. An operator may explicitly retry after the 15-minute cooldown. A conclusive clear followed by a new requirement starts a new OS episode. A new server-dispatched patch-installation request ID also starts a new eligible generation, without resetting the original first-detected pending time. Server-dispatched request IDs are recorded before dispatch and consumed once when the install result arrives (even when `reboot_required` is false), preventing unsolicited agent IDs from growing storage or forging reboot generations and preventing delayed A-B-A replays from reopening eligibility or resurrecting a cleared flag. Expired non-empty request records are pruned with monitoring retention. Empty IDs from legacy agents share one conservative lifetime slot per agent; they never produce a new generation on each replay. The existing window, cooldown and active-session guards still apply. Reboot-pending alerts continue using the retained flag and first-detected time.

A changed reliable boot identity records a boot change observed by the server, independently of any reboot request. It does not confirm that a particular request caused the boot: a report can arrive after an unrelated restart. Linux supplies `/proc/sys/kernel/random/boot_id` and macOS supplies `kern.bootsessionuuid`; Windows does not report a boot identity. A new heartbeat or cleared reboot indicator alone is not proof that a boot occurred. An observed boot change can still leave an outstanding OS-detected restart requirement. API access remains device-scoped; boot identity, patch source and dispatch reservation metadata are not exposed to console users.

## Focused regression tests

The protocol, agent runner, PostgreSQL, API and console tests cover safe error
categories, isolated paths and cleared hooks, failed refresh without simulation,
bounded output, Linux acquire-child cancellation, concurrent reservations,
timeouts/backoff, stale and legacy reports, scope checks, conservative metadata
merging and approval preservation. `openrmm/scripts/smoke.mjs` exercises the real
Chrome console against HTTP fixtures, including conflict, pending, failed,
legacy and zero-dispatch fleet outcomes.

`TestIsolatedAptRealFixture` is an additional opt-in test for a disposable Debian
container with networking disabled. It creates a synthetic file repository and
installed-package status, runs real APT update plus simulation, checks all three
hook canaries, and verifies the synthetic host catalogs/caches/status are
unchanged. It never installs a package. With a Go/apt-capable test image and
Go modules already cached, run:

```sh
docker run --rm --network none --tmpfs /tmp:rw,exec,size=1g \
  -e OPENRMM_TEST_APT=1 -e GOTOOLCHAIN=local \
  -v "$PWD:/src" -v openrmm-go-modules:/go/pkg/mod \
  -w /src <go-and-apt-test-image> \
  go test -run '^TestIsolatedAptRealFixture$' -count=1 -v ./cmd/agent
```

Ordinary tests skip that real APT fixture unless explicitly enabled. No test
executes the workstation's package manager by default.
