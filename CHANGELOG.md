# Changelog

All notable changes to OpenRMM are documented here. Format loosely follows
[Keep a Changelog](https://keepachangelog.com/); versions track the agent/release
tag.

## [Unreleased]

### Added

- **End-user remote access approval, active session indicator, and chat branding.**
  - Added a dedicated `devices.remote.approval` permission (granted only to the built-in `admin` role by default) and hierarchical tri-state remote desktop approval (`agent → department → site → client → false`, off by default), configurable from Clients & Sites (Client, Site, and Department 3-dots menus, plus bulk checkbox selection via `POST /api/devices/bulk/remote-approval`) and Device Detail (`PUT /api/{clients|sites|groups|devices}/{id}/remote-approval`). Setting a lower level (`site`, `department`, or `device`) to **Not required** explicitly disables approval for it even when a parent requires it. A restricted user cannot lift a requirement set above their scope, directly or by moving devices, and the console says how many devices stay exempt when a higher level is set to **Required**.
  - Added human-reviewed AI/MCP proposals (`propose_remote_approval`, migration `053_remote_approval_proposals.sql`) that store pending changes (`GET/POST /api/remote-approval-proposals/{id}/{approve|reject}`) reviewed in **Clients & Sites** and **Devices** — never auto-approved and never covered by AI/MCP autonomy.
  - Approval-gated native desktop sessions fail closed when no interactive user is signed in (`no_user`) or when the endpoint runs an agent `< 0.15.0` or sidecar `< 0.20.0`, block all capture/clipboard/file/input traffic until the local user clicks **Allow** (10-minute countdown with automatic denial and English timeout message when unanswered), prevent guests from joining while approval is pending, and record tamper-proof `remote.consent` entries from `/ws/agent` (migration `052_remote_approval_and_branding.sql`).
  - Added a subtle, click-through top-center dark pill (`Remote session active`) on Windows, macOS, and Linux during active native technician desktop sessions, visible both locally and in the technician's stream.
  - An approval lasts while the person who gave it has the screen. On Windows, macOS, and Linux, the session ends when they sign out, lock the screen, or another user takes it, and the next person is asked for their own approval.
  - In sessions that required approval, the pill has an **End session** button. It ends the technician's session and those of the guests they let in, the console says the user ended it and does not reconnect by itself, and the audit log records `remote.ended_by_user`. **Lock input** is not available in these sessions, so the technician cannot keep the person from pressing it. **Ctrl+Alt+Delete** is not available in them on Windows.
  - Added global Admin settings under **Configuration → Remote access → Native** to display the technician's account username in the remote session chat (`remote.show_technician_name`) and upload a custom company PNG/JPEG logo (`PUT/GET/DELETE /api/config/remote-logo`, normalized to a PNG up to 400×96, twice the 200×48 it is shown at, so it stays sharp on high-DPI screens, and cached by SHA-256 outside the macOS `.app` bundle, falling back to OpenRMM default). An optional company name (`remote.company_name`) appears next to the logo.
  - The chat and approval windows on Windows, macOS, and Linux show the company logo, and the company name when set, on a light background. When neither is configured, both show the OpenRMM mark and name. The approval window shows the request, a countdown, and **Allow** and **Deny** buttons. Escape denies the request. Enter never approves it.
  - Chat opens at the bottom right without taking focus. Messages show the sender and time, and session notices appear separately. The chat says when a guest joins the session, once the server reports the guest connected. Windows follows display scaling. Linux uses anti-aliased text on TrueColor displays and wraps messages to fit the window.
- **Each device has a History tab: what it has done, newest first.** OS
  patch installs and failures (with the error the agent reported), failed
  patch scans, scripts and scheduled task runs, alerts raised and resolved,
  restarts, agent updates, remote sessions and the changes people made to the
  device, with online/offline on request. Restarts inferred from uptime on
  devices without a boot ID are marked as estimates. Category buttons and "Problems only"
  filter it, and failed entries expand to the error or the end of the job
  output. Before, a failed OS update appeared nowhere: patch installs are not
  jobs, and each result overwrote the last. Migration 055 adds
  `device_events` for what is otherwise overwritten; the rest is read from
  jobs, alert events and the audit log. `GET /api/devices/{id}/history`
  serves it, each entry behind the permission that guards its source: those
  from the audit log, remote sessions included, need `audit.view`. What
  `device_events` holds is kept for `RMM_DEVICE_HISTORY_RETENTION_DAYS` (365).
  See [docs/29-device-history.md](docs/29-device-history.md)
  ([#381](https://github.com/openrmm-project/openrmm/pull/381)).
- **The macOS agents are signed as `io.openrmm.agent`, so an MDM can grant them
  Full Disk Access.** Go's linker left the Intel agent unsigned and signed the
  Apple Silicon one ad hoc as `a.out`, an identifier every Go binary shares.
  macOS applies an MDM privacy grant only to signed code, named by a requirement
  the code must still meet after it updates. The release now builds both macOS
  agents on the macOS runner and signs them under `io.openrmm.agent`, with the
  repository's signing identity when it has one
  (`scripts/sign-macos-agent.sh`, `make agent-dist-darwin`). A profile can
  then grant `SystemPolicyAllFiles` to `/usr/local/libexec/openrmm/rmm-agent`
  with `identifier "io.openrmm.agent"`; see "Full Disk Access on macOS (MDM)"
  in `docs/02-getting-started.md`. Thanks to ryantgrimes for the contribution
  in [#386](https://github.com/openrmm-project/openrmm/pull/386).
- **The macOS agent comes signed or ad hoc, like the remote-desktop bundle.**
  Each release also publishes `rmm-agent-darwin-<arch>.adhoc`, the same agent
  signed ad hoc under `io.openrmm.agent`. A Mac installed with
  `install.sh --macos-bundle adhoc` now takes that agent too, at install and at
  every self-update, so nothing on it depends on the project's certificate; the
  choice is the one already recorded in `/etc/rmm-agent/remote-bundle`, and the
  default stays the signed agent under its earlier name. A Mac that chose
  `adhoc` before this release runs the signed agent until its first update
  check after upgrading, then switches. The console's install command calls the
  choice "Code signature (agent and remote desktop)". `make agent-dist`, which
  has no `codesign`, publishes the `.adhoc` name as a copy, so a build without a
  Mac still serves every Mac its update
  ([#402](https://github.com/openrmm-project/openrmm/pull/402)).
- **Pin, rename or delete assistant conversations from the ⋮ menu.**
  Chat opens the most recently pinned conversation, or the newest one if
  none are pinned. A renamed conversation keeps its title. Creating and
  renaming both accept titles of up to 120 characters. Owners can also
  rename and pin conversations with `PATCH /api/chat/sessions/{id}`.
  Migration 054 adds `chat_sessions.pinned_at` and `chat_sessions.title_custom`
  ([#408](https://github.com/openrmm-project/openrmm/pull/408)).
- **Open a device from a console link.** `/?device=<device-id>` opens the
  Devices detail panel after password, two-factor or single sign-on. Invalid
  non-UUID values are ignored. Missing and out-of-scope devices show the same
  generic load failure, and opening the panel does not start a remote session
  ([#415](https://github.com/openrmm-project/openrmm/pull/415)).

### Changed

- **The console image is built on nginx 1.30.9 (Alpine 3.24).** Its previous
  base, `nginx:1.29-alpine`, is no longer rebuilt upstream; 1.30 is the
  current stable line. Builds from source (`deploy/docker-compose.prod.yml`),
  `deploy/.env.example` and the configuration checks in CI had stayed on
  nginx 1.27.5 and now use the same image as the release, and CI checks that
  each image is pinned the same way everywhere
  ([#403](https://github.com/openrmm-project/openrmm/pull/403)).
- **Images built from `main` carry Alpine's current packages.** The image
  workflow still takes the Go and console builds from its layer cache, but now
  rebuilds the stage each image ships, so its `apk upgrade` runs every time;
  release images were already built without the cache. The production upgrade
  runbook now builds without the cache for the same reason. Each image also
  keeps a cache of its own: the two shared one, and the image built last
  replaced the other's, which then rebuilt everything. The workflow policy
  check requires both of any cached image build
  ([#404](https://github.com/openrmm-project/openrmm/pull/404),
  [#405](https://github.com/openrmm-project/openrmm/pull/405)).

### Fixed

- **The Windows remote chat opens after the user approves the session.** On some
  sessions Windows refused to register its window, because it reused a brush
  that Windows had deleted along with the approval window. The chat also opens
  again when its window is lost, and a new message brings it over other
  always-on-top windows, without taking the keyboard focus. The remote session
  log says why when it cannot open.
- **The Windows remote chat shows every message exactly as it was typed.** A
  message or a guest name written as RTF could show as formatted text.
- **Notifications have a solid background.** They asked for a translucent fill
  that the build leaves out, so a notification was see-through over the page
  behind it. They now use the solid fill of menus and tooltips
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Danger buttons respond to the pointer.** The red buttons that delete, remove
  or revoke asked for a stronger red fill on hover that the build leaves out, so
  nothing changed under the pointer. Their border now turns red
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Rows and lists highlight under the pointer.** Table rows, the sidebar's
  links, the assistant's conversations and other clickable lists asked for a
  translucent grey on hover that the build left out. That hover is now
  generated, in both themes. On the dark theme script and policy cards, which
  have a fill of their own, take the solid grey. In Patches ▸ Compliance a device
  no longer takes the colour of its site's row on the light theme
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Focused controls show one blue outline.** The build leaves the ring's own
  colour out, so a focused field showed its blue border inside a fainter 2px ring
  in the default blue, and a focused button that ring round its own border.
  Fields, buttons, the code editor, the assistant's prompt box and a job card
  opened from a link now show a single, stronger 2px blue ring
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **The top bar and the assistant's prompt bar use the panel colour.** Both
  asked for a translucent panel fill that the build left out, so they showed the
  page colour instead. The theme button also gets a name that screen readers
  announce ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Creating a user says what is wrong.** The form only greyed out its button,
  with a faint hint. It now lists the password rules with a tick or a cross on
  each, says when a username or email address is already taken or an address is
  malformed, marks those fields in red and keeps the server's error in the
  dialog when creating fails
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Menus open toward the side with room.** On a narrow window the Columns menu
  of Devices and Reports could open under the sidebar and be cut off. It and the
  other drop-down menus now open toward the side that has room
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Deploy to many devices and New check fit their contents.** The deploy dialog
  cut the labels of its company, site and department filters, and the
  reliability fields of a new check were cramped. Both dialogs are wider and the
  filters show their labels whole
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Changing or resetting a password lists the rules.** Change password and the
  reset screen only checked the length, so a password the server refuses failed
  on submit with an error in English. They now list the rules with a tick or a
  cross, as the create-user form does. Editing a user's email address also
  checks a new address before saving it
  ([#407](https://github.com/openrmm-project/openrmm/pull/407)).
- **Deleting a script or a patch policy asks first.** Both went at the first
  click, while policies, tasks and checks ask. They now open the same dialog,
  with the name of what is being deleted. For a script it also says that the
  scheduled tasks using it will have nothing to run, and a delete the server
  refuses shows why instead of doing nothing
  ([#416](https://github.com/openrmm-project/openrmm/pull/416)).
- **Fewer unnecessary restarts after macOS updates.** Every successful install,
  even a Safari update, used to mark the Mac as needing a restart. The agent
  now checks the update list and installer messages. If the list command fails,
  the agent still requests a restart after a successful install. Updates run
  separately so a failure leaves earlier results intact. Updates that need
  a shutdown appear as **Failed** with instructions to finish them manually
  ([#401](https://github.com/openrmm-project/openrmm/issues/401)).
- **Inventory reports only export rows from the selected report and filters.**
  Switching tabs or changing the client, site or department could put the
  previous rows under new CSV headers, even after a request failed. The
  download now waits for a successful response. Hiding every column disables
  search and CSV export and shows a button to restore all columns for that
  report. The selection is remembered across reloads
  ([#414](https://github.com/openrmm-project/openrmm/pull/414)).

## [0.14.2] - 2026-12-16

### Changed

- **Dependencies updated.** Go modules: `golang.org/x/crypto` 0.61.0 and
  `golang.org/x/text` 0.45.0; none of the code OpenRMM runs from them changed
  ([#392](https://github.com/openrmm-project/openrmm/pull/392)). Console: the
  Inter font 5.3.2, `postcss` 8.5.35, which builds it, and `ws` 8.23.2, used
  only by its tests
  ([#395](https://github.com/openrmm-project/openrmm/pull/395)). Documentation
  site: Starlight 0.43.3, Astro 7.5.1 and the links validator 0.27.2, and
  `semver` 7.8.6 in its lockfile, which fixes a regular expression denial of
  service in range parsing (GHSA-rfgr-cjwv-66j6) that only the documentation
  build reached ([#394](https://github.com/openrmm-project/openrmm/pull/394)).

### Fixed

- **A page turned on Devices before the sites and groups loaded no longer
  jumps back to page 1.** When sites and groups answer after the devices, the
  list becomes the organization tree a moment later, and that switch started
  the list again at page 1, as if the viewer had picked another view. Only a
  view the viewer picks does that now. The console smoke test answers sites
  and groups late to cover it; this was also why its list paging step failed
  now and then in CI ([#397](https://github.com/openrmm-project/openrmm/pull/397)).
- **The dark theme no longer draws near-white borders.** Palette border colours
  with an opacity, such as `border-ok/25`, are left out of the build on purpose
  and fell back to Tailwind's gray-200: a near-white line on the dark theme
  around summary cards, status pills, badges and the assistant's prompt, and
  between table rows. On the dark theme they now draw the theme's line colour,
  or no border where the element's soft fill already shows its edge. The light
  theme looks as before. Thanks to H4yuk for the contribution in
  [#388](https://github.com/openrmm-project/openrmm/pull/388).
- **Code blocks keep a dark line under their header on the light theme.** Code
  blocks, the script editor and command output are dark in both themes, but the
  line under their header followed the theme and drew a near-white stroke
  across them on the light theme, as did the border of the dry-run badge
  ([#388](https://github.com/openrmm-project/openrmm/pull/388)).
- **Native controls follow the dark theme.** The console declared no
  `color-scheme`, so on the dark theme the browser drew checkboxes and radio
  buttons as bright white squares, date and time pickers with a black icon on a
  dark field, and number spinners, open select lists and Firefox's scrollbars in
  their light look ([#388](https://github.com/openrmm-project/openrmm/pull/388)).
- **Grey fills show on the light theme.** Cards and the elevated fill were the
  same white there, so the active item of the sidebar and of the assistant's
  list, loading skeletons, the disk usage track, pills without a border and the
  hover of ghost buttons and clickable cards could not be seen. That fill is now
  a light grey on the light theme, while buttons, menus, tooltips and anything
  with a border of its own stay white; the scrollbar no longer turns charcoal
  under the pointer. The dark theme looks as before. Thanks to H4yuk for the
  contribution in [#390](https://github.com/openrmm-project/openrmm/pull/390).
- **Status colours are readable on the light theme.** Green, amber, blue and
  red status text fell short of the 4.5:1 contrast WCAG AA asks of small text,
  down to 2.6:1 for amber inside its own pill. Each is darkened just enough to
  reach it on cards, on the page and inside its pill. The success button's text
  turns white on the light theme to stay readable on the darker green, and
  status text inside code blocks keeps the dark palette's bright colours
  ([#390](https://github.com/openrmm-project/openrmm/pull/390)).
- **Table rows, menu items and select options highlight under the pointer on
  the light theme.** The compliance, catalog and report rows hovered with a 2%
  white overlay, and menu items and select options with the card or page
  colour, all white, or nearly, on the light theme's white cards and menus.
  There they now take the grey fill
  ([#390](https://github.com/openrmm-project/openrmm/pull/390)).
- **Sticky table headers in Reports and Patches stay solid with a bottom line.**
  Their `bg-elevated/95` class is left out of the build on purpose, so the
  header had no background and blurred scrolling rows behind it in both themes,
  and its bottom border scrolled away under `border-collapse`. The sticky
  headers now paint the solid card colour with an inset divider line underneath
  ([#390](https://github.com/openrmm-project/openrmm/pull/390)).

### Upgrade notes

- No database migration.
- Update the agents to `0.14.2` (they self-update from `/dl/`). The agent
  changes only in its version number and the `golang.org/x/text` update above,
  and the native remote component is unchanged.

## [0.14.1] - 2026-12-14

### Added

- **Pagination and search across Devices, Clients & Sites, Jobs, Checks,
  Policies, Scripts, Scheduled tasks, and Patches > Policies.** Each screen now
  renders one bounded page at a time (50, 100 default, 250, or 500 items per
  page, remembered per screen in `localStorage`, matching Reports and Patches)
  alongside a search field with a clear action and explicit
  empty/no-match/error states. List pagination bars (including Patches >
  Compliance, Catalog, and Policies) stay hidden on a single page of 50 or
  fewer items ([#380](https://github.com/openrmm-project/openrmm/pull/380)).
- **Server-side list search and paging query parameters.** `GET /api/jobs` now
  supports `status`, `q`, `limit` (`1`–`500`), `offset` (`0`–`1000000`),
  `group_batches`, and `counts=0`, returning `{jobs, total, limit, offset,
  next_offset?, counts?}` with a 2000-row expansion budget for grouped bulk
  batches so multi-batch pages stay bounded while every returned batch stays
  intact. `GET /api/checks`, `GET /api/tasks`, `GET /api/policies`,
  `GET /api/scripts` (also `category`), and `GET /api/patch-policies` accept
  optional `q`, `limit`, and `offset` parameters while remaining backward
  compatible when omitted ([#380](https://github.com/openrmm-project/openrmm/pull/380)).
- **A failed-update alert says what failed and opens the device.** The
  `patch_failure` alert used to read only "N update(s) failed to install on
  HOST". It now names the updates (title and KB, up to three, then "and N
  more"), so notifications do too, and the alert detail lists each failed
  update with the error the agent reported. Alert detail has an **Open device
  details** button for any alert about a device (`devices.view`): a failed
  update opens the device on its Patches tab, a failed job on its Jobs tab.
  The device Patches tab shows a failed update's error under it. The titles
  and errors a device reported are kept to one line each in the alert, without
  control or invisible characters, and cut to a bounded length. A different
  set of failed updates now counts as a new occurrence; the same ones seen
  again do not, so alerts already open count one more occurrence once after
  the upgrade, without a notification. Thanks to ryantgrimes for the
  contribution in [#383](https://github.com/openrmm-project/openrmm/pull/383).

### Fixed

- **macOS updates are named by their title.** The macOS scanner stored the
  whole detail line `softwareupdate -l` prints under each update as its name,
  so Patches and alerts read "Title: macOS 27.2.1, Version: 27.2.1, Size:
  6069131KiB, Recommended: YES, Action: restart,". The agent now reads the
  title and version from that line ("macOS 27.2.1", "Safari 18.1") and reports
  the version as well. The server tidies titles from agents that still send
  the whole line, and replaces a title already stored that way at the next
  scan. Thanks to ryantgrimes for the contribution in
  [#385](https://github.com/openrmm-project/openrmm/pull/385).
- **Patches > Compliance keeps every cell on one line.** When the table was
  short of room, the browser narrowed the columns that could wrap: hostnames
  broke at their hyphens (`AT-` / `REC-` / `01`), and OS names, status and
  reboot badges split over two lines, even on wide screens. Every cell now
  stays on one line. A long OS name is cut short with the full name in a
  tooltip, and a Mac reads macOS, as in Devices. The Patches page uses the
  full window width, as Devices does, and each row's Scan is an icon button
  (with a tooltip and a screen-reader name). So the table fits in a 1920 px
  window in English and Portuguese, and scrolls sideways in narrower ones
  ([#379](https://github.com/openrmm-project/openrmm/pull/379),
  [#384](https://github.com/openrmm-project/openrmm/pull/384)).
- **Scoped job visibility and approval-queue paging.** `GET /api/jobs` now
  enforces device access scope in SQL before `LIMIT`/`OFFSET`, so restricted
  users no longer lose older in-scope jobs behind newer activity on other
  tenants, and older `awaiting_approval` jobs stay reachable past 100 entries.
  `JobsScreen` debounces search input, pauses live polling while searching or
  on later pages, returns to page 1 when the approval queue drains to zero so
  live updates resume, and surfaces API load errors instead of showing an empty
  queue ([#380](https://github.com/openrmm-project/openrmm/pull/380)).
- **Redacted search filtering on shared checks and tasks.** Searching checks or
  scheduled tasks via `?q=` runs strictly after attachment redaction so
  restricted principals cannot infer out-of-scope policy or device attachments
  ([#380](https://github.com/openrmm-project/openrmm/pull/380)).
- **Invalid search input validation.** List endpoints reject non-UTF-8 and
  embedded NUL bytes in `q` and `category` with HTTP 400 instead of reaching
  PostgreSQL ([#380](https://github.com/openrmm-project/openrmm/pull/380)).

### Upgrade notes

- No database migration.
- Update the agents to `0.14.1` (they self-update from `/dl/`): a Mac then
  reads each update's name and version itself. The server already tidies the
  names older Mac agents send, so Macs read clean names before they update.
  Nothing else in the agent changed, and the native remote component is
  unchanged.
- `GET /api/jobs` now answers `400` to a `limit` outside `1`–`500` or an
  `offset` outside `0`–`1000000`, where it used to fall back to 100 jobs. Its
  response keeps the `jobs` array and adds paging fields. The other list
  endpoints answer as before when called without `q`, `limit` or `offset`.

## [0.14.0] - 2026-12-12

### Added

- **Devices report whether the operating system needs a restart.** Updated
  agents add a reboot observation to their 20-second heartbeat: `required`,
  `not_required` or `unknown`, with a reason. Debian and Ubuntu read
  `/var/run/reboot-required`; Windows reads the Component Based Servicing and
  Windows Update restart markers; other systems, macOS included, report
  `unknown`. Devices has a sortable restart-status column with filters,
  Patches > Compliance shows the same status, and the device detail shows the
  reason, first detection, last check, the last reboot request and an observed
  boot change (Linux and macOS report a boot identity; Windows does not). An
  observation older than two minutes, or from an offline device, is never shown
  as healthy, and a retained requirement shows as last known. Sending a reboot
  records a request and does not clear the requirement; repeated manual
  requests are refused for 15 minutes (HTTP 409). Automatic policy reboots need
  a fresh positive observation or a patch installation that requires one, and
  run once per pending episode. Migration 048 adds the reboot state. Thanks to
  Kevin-Nexio for the contribution in
  [#328](https://github.com/openrmm-project/openrmm/pull/328).
- **Configurable execution timeout for scheduled tasks and jobs.** Scheduled
  tasks, ad-hoc script runs, library script runs, and bulk deployments now
  accept an optional `timeout_sec` (`5`–`86400` seconds, default `600`s / 10m),
  exposed in the console UI (including approval and policy activation reviews),
  REST API, and AI/MCP tools (`propose_script`, `propose_bulk_deploy`,
  `propose_task`, `propose_policy`, `propose_task_edit`, and
  `run_preapproved_action`). In `run_preapproved_action`, timeouts up to 600s
  (10m) may run automatically when AI autonomy allows; any timeout above 600s
  requires human approval. Scheduled tasks copy
  their timeout onto every scheduled and manual **Run now** job. Updated agents
  enforce the per-job timeout and append `[timed out after <duration>]` to
  `stderr` when exceeded, while older agents ignore the new `timeout_sec` wire
  field and degrade gracefully to the historical 10-minute limit. Migration 047
  adds `timeout_sec` to `tasks` and `jobs`.
  - An explicit `null`, a fraction, a string or a value outside the range is
    refused with **400** everywhere, never turned into the default. The console
    marks such a value and keeps the form's submit button off.
  - Time limits show exactly in the console (`1m 29s`, `23h 59m 59s`), not
    rounded to whole minutes, including where a job or task is approved.
  - **Run now** on a task is audited as `task.start`, with who ran it and the
    timeout. `task.approve` and `job.autonomous` record the timeout too
    ([#336](https://github.com/openrmm-project/openrmm/pull/336)).
- **Patch scans report their freshness, and APT can refresh its catalog in
  isolation.** Each scan request is tracked per device (pending, succeeded,
  failed, timed out or offline) separately from the last good inventory, so a
  failed or cached scan no longer erases known findings or approvals; a failed
  attempt keeps the scan source of the findings it retains. The compliance
  table and device patches show the last attempt, last success, scan source
  (cached, refreshed, native or legacy) and whether the result is verified.
  Freshness is informational: a clean device stays `compliant`.
  **Refresh package metadata** runs `apt-get update` into a private catalog
  with APT hooks cleared, without touching the host's catalog. **Scan all**
  uses the new `POST /api/patches/scan`, which reports how many scans were
  dispatched, busy, offline or failed. Failed scans retry with backoff, from
  15 minutes up to six hours. Agents older than this release keep reporting as
  before, as legacy scans. `patch.scan` audit entries record
  `refresh_metadata`. Migration 049 adds `agent_patch_scan_state`. Thanks to
  Kevin-Nexio for the contribution in
  [#327](https://github.com/openrmm-project/openrmm/pull/327).
- **Patches > Compliance downloads a patch status report and keeps scan
  details folded.** **Download report** saves a CSV with each device's patch
  counts, reboot status and scan freshness, built by the server from the
  caller's own access (`GET /api/reports/compliance/csv`, `reports.view` or
  `patches.view`, 10 downloads a minute per account). The last-scan column
  shows one line per device; a row, or **Expand details** for all rows, opens
  the full scan provenance. The assistant's `list_patches` now returns the
  device's reboot status, marked as last known when the device is not reporting.
- **Patches > Catalog and Compliance are paged.** Thousands of updates or
  devices are drawn a page at a time (50, 100, 250 or 500 rows, remembered per
  browser and per table), as Reports is. Each Catalog list (All, Pending,
  Approved, Declined) and each search starts at its first page. In the
  Compliance tree a page still holds that many devices, under repeated Client,
  Site and Department rows; **Scan all** and **Download report** still cover
  every device, not only the page.
- **Patches opens devices and filters the Catalog by system.** A hostname in
  Patches > Compliance opens the device's full panel, as in Devices and Clients
  & Sites (with `devices.view`). Patches > Catalog has an operating-system
  filter (Windows, macOS, Linux) that combines with the lists and the search;
  the list counts follow the chosen system.
- **Client/Site alert email recipient routing.** Configure alert email
  recipients per Client or Site with explicit inheritance or replacement,
  scoped existing-account selection and conflict-safe audited saves. Account
  email addresses are shown only to editors who also hold `users.manage`. A
  restricted editor's save keeps the selected accounts outside its access scope,
  which the editor sees counted apart from selections that can no longer receive
  alerts. New incidents capture their route for consistent recovery
  notifications; current recipient rights are still enforced before delivery.
  Migration 050 preserves automatic behavior for existing incidents. Upgrade all
  server/worker instances together before configuring routes. Thanks to
  Kevin-Nexio for the contribution in
  [#324](https://github.com/openrmm-project/openrmm/pull/324).
- **Tasks that run on check failure (#350).** A scheduled task can now use
  the trigger **On check failure** (`schedule_kind` `on_check_failure`)
  instead of a schedule. It is linked to one or more checks that run on the
  device. When one of them fails on a device, the task runs on that device,
  wherever the check applies, with no targets of its own.
  - It runs once per alert, when the alert opens after the check's failure
    count. An option on the task, off by default, also runs it on warning.
  - It does not run for check timeouts, during maintenance windows or alert
    suppressions, or while a previous run may still be going.
  - It has its own limits: a cooldown (default 15 minutes) and a maximum
    number of runs per check and device in 24 hours (default 3). These are
    separate from the AI autonomy pause switch and circuit breaker.
  - Server alert rules cannot be linked, and a policy cannot include such a
    task. **Run now** and targets are refused.
  - The script gets `RMM_CHECK_ID`, `RMM_CHECK_NAME`, `RMM_CHECK_TYPE`,
    `RMM_CHECK_STATUS`, a one-line `RMM_CHECK_OUTPUT` (at most 1024
    characters) and `RMM_ALERT_ID`. CMD scripts and agents before 0.14.0 do
    not get them.
  - Each run, a run over the limit and a failure to start appear on the
    alert's timeline, with a link to the job. They are also audited as
    `task.check_failure_run` by `scheduler`.
  - Access follows the linked checks. A restricted user sees the task when one
    of its checks reaches their scope, and changes it only when every check
    is theirs to change. Linking needs `checks.view`.
  - `propose_task` (AI Chat and MCP) can propose one; like every proposal, it
    stays disabled until a person reviews it. `GET /api/tasks?agent_id=` lists
    such a task with the devices its checks are on.
  - Migration 051 adds `task_check_triggers`, `task_check_runs` and the
    `trigger_*` columns on `tasks`
    ([#352](https://github.com/openrmm-project/openrmm/pull/352)).

### Changed

- **A scheduled task no longer starts again over its previous run.** On a
  device where the task's last run is unfinished and may still be running (it
  was queued or sent less than its timeout, at least 10 minutes, plus 5 minutes
  ago), the scheduler waits for that run to finish. A task whose timeout is
  longer than its interval no longer stacks up runs
  ([#336](https://github.com/openrmm-project/openrmm/pull/336)).
- **A running job holds back the agent's self-update,** for up to 24 hours, so
  an update no longer cuts a long job short. Needs the agent update
  ([#336](https://github.com/openrmm-project/openrmm/pull/336)).
- **The agent holds at most 4 MiB of a running script's output in memory** per
  stream; it still reports up to 1 MiB of each. A job that may now run for hours
  can no longer exhaust the agent's memory with output. Needs the agent update
  ([#336](https://github.com/openrmm-project/openrmm/pull/336)).
- **The console runs on React 19** (19.3.1, from 18.3.1). Screens behave as
  before, except that a job opened from AI Chat, the dashboard or a device's
  Jobs tab now scrolls into view on the Jobs page, as it was meant to; React 18
  dropped the reference that scrolled it
  ([#366](https://github.com/openrmm-project/openrmm/pull/366)).
- **Dependencies updated.** Go modules: `golang.org/x/crypto` 0.60.0
  ([#353](https://github.com/openrmm-project/openrmm/pull/353)),
  `golang.org/x/sys` 0.51.0
  ([#362](https://github.com/openrmm-project/openrmm/pull/362)),
  `coreos/go-oidc` 3.22.0, which verifies single sign-on ID tokens
  ([#355](https://github.com/openrmm-project/openrmm/pull/355)), and the MCP
  Go SDK 1.9.1 ([#361](https://github.com/openrmm-project/openrmm/pull/361)).
  Console: the Inter and JetBrains Mono fonts 5.3.1, `esbuild` 0.28.2 and
  `postcss` 8.5.34, which build it, and `ws` 8.23.1, used only by its tests
  ([#364](https://github.com/openrmm-project/openrmm/pull/364)).

### Fixed

- **A script parameter's list of values can be typed.** The field rebuilt its
  text from the parsed list on every keystroke, so a comma or a space vanished
  as soon as it was typed and a second value could only be pasted. It now keeps
  what was typed and tidies the list when the field loses focus. Thanks to
  ryantgrimes for the contribution in
  [#371](https://github.com/openrmm-project/openrmm/pull/371).
- **Checks run at their configured interval.** The interval was measured from
  the arrival of the previous result instead of its dispatch, and the
  scheduler looks for due checks every 30 seconds, so every check ran about
  30 seconds late: a 60-second check every 90 seconds, a 5-minute check every
  5 minutes 30. The interval now runs from one dispatch to the next; an
  interval that is not a multiple of 30 seconds runs on the first scheduler
  pass after it ([#374](https://github.com/openrmm-project/openrmm/pull/374)).
- **Every configuration change is audited.** Creating, editing and deleting
  checks, scheduled tasks, library scripts, clients and sites, creating and
  deleting policies, creating departments and changing a device's description
  or note left no audit entry. Each now records who did it and what it
  touched: `check.create`, `task.update`, `script.delete`, `client.update`,
  `policy.create`, `group.create`, `device.update` and so on. An edit lists the
  fields that changed, never their content. Proposals from AI Chat and MCP
  (checks, tasks, library scripts, policies, patch policies, script variables,
  edit proposals and device moves or deletions) are recorded when they are
  made, as `job.propose` already was for jobs
  ([#375](https://github.com/openrmm-project/openrmm/pull/375)).
- **Creating and deleting a user account is audited.** `user.create` records
  who created the account, its role, how many access scopes it starts with and
  whether it starts with full fleet access (no scopes). `user.delete` records
  who removed an account and its username. Role, scope, status, address and
  two-factor changes were already recorded. The audit log now names account
  entries by the account name they recorded, so entries about a deleted
  account no longer show only its ID
  ([#372](https://github.com/openrmm-project/openrmm/pull/372)).
- **MCP consumers behind one gateway no longer drain a shared rate limit.** The
  MCP endpoint allowed a hard-coded 60 requests a minute per client address,
  applied before authentication. Every consumer behind an aggregating gateway
  (for example LiteLLM) arrives from the same address, and one proxied tool call
  costs about three requests (`initialize`, `notifications/initialized`,
  `tools/call`), so roughly 20 calls a minute across the whole fleet answered
  `429` and the gateway reported a dropped MCP session. The budget now belongs to
  the bearer token (`RMM_MCP_RATE_LIMIT`, default 300 a minute), applied after
  authentication, with a per-address flood net in front of it
  (`RMM_MCP_IP_RATE_LIMIT`, default 600 a minute). A gateway that carries many
  consumers can raise the per-address net, ideally with `RMM_MCP_ALLOWED_IPS`
  set to the gateway's address. Thanks to ryantgrimes for the contribution in
  [#347](https://github.com/openrmm-project/openrmm/pull/347).
- **Editing a task that carries its own script no longer empties it.** Saving
  such a task in the console (an AI proposal, or one created through the API)
  sent no script and reset its shell to bash. The editor now keeps both and
  shows the script. An AI-proposed task can no longer be switched on from the
  editor; that goes through its review, which shows the script in full
  ([#336](https://github.com/openrmm-project/openrmm/pull/336)).
- **AI Chat and MCP see the error output of a job the agent stopped.** Output
  beginning with `[t`, `[f` or `[n`, such as `[timed out after 10m0s]` or
  `[the agent stopped while this job was running…]`, was taken for cut-off JSON
  and hidden from the assistant as "incomplete structured data"
  ([#336](https://github.com/openrmm-project/openrmm/pull/336)).
- **The theme button's label no longer widens the page on a phone.** The hidden
  "Light mode"/"Dark mode" label sat centred above the button at the top right,
  8 pixels past a 375-pixel screen, so the page could scroll sideways; on a
  desktop it opened above the window and was cut off. It now opens below the
  button, aligned to its right edge. The phone check in the browser tests now
  measures the screen's layout width, so an overflow fails it every time instead
  of only when the page rendered late
  ([#368](https://github.com/openrmm-project/openrmm/pull/368)).

### Security

- **CI scans images with a Trivy image pinned by digest.** The container scans
  in CI and in the image workflow ran `aquasec/trivy:0.58.1` by tag, which
  Dependabot did not track. They now run Trivy 0.77.0, named by tag and digest
  in `.github/trivy/Dockerfile`, which Dependabot keeps current, and the CI
  scan reads each image from a saved archive instead of through the Docker
  socket. The workflow policy check now requires a digest on every image a
  workflow starts with `docker run`
  ([#360](https://github.com/openrmm-project/openrmm/pull/360)).
- **The console's runtime npm packages are audited in CI and release gates.**
  Their code ships inside the console bundle, which the image scan cannot see
  into. CI and the release gates now run `npm audit --omit=dev
  --audit-level=high` on the console and install its packages without running
  install scripts, as the frontend image build now does too. Dependabot now
  proposes npm updates for the console and the docs site. `ws`, used only by
  the console's tests, is updated to 8.23.0
  ([#360](https://github.com/openrmm-project/openrmm/pull/360)).
- **Built with Go 1.26.12.** Server, agents, the remote sidecar and the images
  move from Go 1.26.11. It fixes five issues in `net/http` and
  `mime/multipart` that govulncheck traced to the server's HTTP handlers and to
  the agent's and AI client's outbound requests:
  [GO-2026-7037](https://pkg.go.dev/vuln/GO-2026-7037),
  [GO-2026-7039](https://pkg.go.dev/vuln/GO-2026-7039),
  [GO-2026-7049](https://pkg.go.dev/vuln/GO-2026-7049),
  [GO-2026-7051](https://pkg.go.dev/vuln/GO-2026-7051) and
  [GO-2026-7052](https://pkg.go.dev/vuln/GO-2026-7052).
  `golang.org/x/net`, which the agent reaches through `gorilla/websocket`'s
  proxy support, moves to 0.64.0 with the matching fixes
  ([#367](https://github.com/openrmm-project/openrmm/pull/367)).

### Upgrade notes

- Database migrations `047` (`job_task_timeout`) to `051`
  (`check_failure_tasks`) apply automatically when the server starts. `047`
  checks every row of `jobs` once and builds an index over its unfinished
  jobs; job writes wait while it runs, as with `045` in 0.13.2.
- Upgrade every server and worker instance together before configuring alert
  email routes for a client or site (migration `050`).
- Update the agents to `0.14.0` (they self-update from `/dl/`). Restart status,
  patch scan freshness and the isolated APT refresh, the per-job timeout, the
  check variables of tasks that run on check failure, the self-update hold
  while a job runs and the output cap need it. Older agents keep working: they
  report legacy scans, keep the 10-minute job limit and get no check
  variables. The native remote component's code is unchanged; it is rebuilt
  with Go 1.26.12.
- The MCP rate limit is now 300 requests a minute per token
  (`RMM_MCP_RATE_LIMIT`) behind a net of 600 a minute per address
  (`RMM_MCP_IP_RATE_LIMIT`), instead of 60 a minute per address. Set them only
  to change the defaults.

## [0.13.2] - 2026-12-03

### Added

- **Choose how Macs are named.** On some networks a Mac's hostname is a name
  the network gives it (reported: `imac.localdomain` on a UniFi network), not
  the name set on the Mac. A new setting, **Users & Settings → Configuration
  → Devices → macOS device name**, names Macs by the hostname their OS reports
  (the default, as before) or by the **Computer Name** set on the Mac.
  Changing it renames every Mac at once. The console keeps one Hostname
  column, and device search finds a Mac by either name. Opening a Mac in
  MeshCentral by hostname keeps using the hostname its OS reports. Thanks to
  ryantgrimes for raising it in
  [#335](https://github.com/openrmm-project/openrmm/pull/335)
  ([#340](https://github.com/openrmm-project/openrmm/pull/340)).
  - Needs the agent update: an older agent does not report the Computer Name,
    and its Mac keeps its hostname. Migration 046 adds the reported names.

### Security

- **The release's SBOM is made away from the signing keys.** Syft, which
  writes the SBOM, is a program the release workflow downloads when it runs.
  It ran in the job that signs the release, where a compromised Syft release
  could have read the signing keys and requested the job's OIDC token. It now
  runs in a job of its own, with no secrets and a read-only token. The signing
  job takes from it only a size-bounded file named `SBOM.spdx.json` that parses
  as SPDX, takes the binaries by the IDs they were uploaded under (so an
  artifact replaced under the same name is refused), and publishes via the
  runner's `gh` CLI instead of a third-party release action. The workflow
  policy check now keeps all third-party actions out of jobs that hold signing
  keys ([#344](https://github.com/openrmm-project/openrmm/pull/344)).
- **MCP server library updated to 1.9.0.** The MCP endpoint is built on the
  official Go SDK, `modelcontextprotocol/go-sdk`, now 1.9.0: it bounds more
  peer-controlled input and follows the MCP specification more strictly
  (standard JSON-RPC error codes). The tools and their answers are unchanged
  ([#343](https://github.com/openrmm-project/openrmm/pull/343)).
- **Release workflow: `anchore/sbom-action/download-syft` 0.24.4** (Syft
  1.57.2), which builds the release's SBOM. The pinned commit matches the
  upstream `v0.24.4` tag. It runs only in CI
  ([#342](https://github.com/openrmm-project/openrmm/pull/342)).

### Changed

- **Consistent Hostname headers and device Description in Reports.** The
  reports and patch compliance tables now label the hostname column the same
  way as the device list ("Hostname" instead of "Host") in every console
  language. The software, hardware and agents reports also add a Description
  column right after the hostname: the text an operator gives a device in its
  Notes tab, already shown in the device list. Report search and the console's
  CSV download include it, and the streamed CSV export (`export_inventory`)
  adds `description` as its last column
  ([#339](https://github.com/openrmm-project/openrmm/pull/339)).

### Fixed

- **The device inventory's Storage card shows disks, inside its box.** macOS
  reports every mount, and the card listed them all: the long path of an
  internal asset volume pushed the text out of the card, device and automount
  file systems (`devfs`, `autofs`) showed 0 GB with an empty bar, and the
  system's own APFS volumes (`/System/Volumes/Preboot`, `VM`, `Update`, `Data`)
  repeated the startup disk's numbers. On a Mac the card now shows the startup
  disk once, as `/`, and external volumes under `/Volumes`, as Finder does.
  On Linux, the read-only `squashfs` image of every installed snap
  (`/snap/<name>/<revision>`) no longer shows as a full disk. With an older
  agent, the raw JSON view keeps every mount. On every OS, a long mount path
  ends in an ellipsis (whole on hover), and a volume under 10 GB shows one
  decimal (`0.5 GB`) instead of `0 GB`. The console filter works with every
  agent version.
  - The updated agent no longer reports these mounts at all, in the inventory
    and in the `disk` device query (AI chat and MCP `query_device`): on a Mac
    it skips volumes flagged hidden from Finder (`nobrowse`) and under
    `/System/`, keeping `/`; everywhere it skips `devfs`, `autofs` and
    `squashfs`, and a mount with no size. It no longer reads the usage of an
    automount point, which could make the system mount it
    ([#341](https://github.com/openrmm-project/openrmm/pull/341)).
- **The scheduler no longer slows down as job history grows.** Every 30
  seconds it looks up, for each task on each connected device, when the task
  last ran there. That lookup read every job the task had ever created, on
  every device, and jobs are kept. Migration 045 adds an index that answers it
  from one entry (`idx_jobs_task_agent_created`) and drops `idx_jobs_task`,
  which it replaces. A device's task list uses the same lookup.
  - Measured on a 3-vCPU lab VM with 6 million jobs: a lookup went from about
    70 ms to 0.3 ms, and 200 of them from about 10 s to under 20 ms.
  - Upgrade: the migration builds the index over the `jobs` table once, when
    the server starts; job writes wait while it runs. It took 5 seconds for 6
    million jobs (2.2 GB) on that VM. The index takes about 40 bytes per task
    run ([#337](https://github.com/openrmm-project/openrmm/pull/337)).
- **The quick start's first-admin step works with the console allow-list.**
  Step 4 of `deploy/QUICKSTART.md` sent the bootstrap request to the console's
  name, through Caddy. With `CONSOLE_ALLOWED_RANGES` set to an office range, as
  step 2 recommends, Caddy refused it with 403. The request comes from the
  server itself, and Caddy sees the server's own address over IPv4, or the
  Docker network's gateway over IPv6 and loopback. Step 4 now goes to the
  console's local port, `127.0.0.1:9443`, which also answers before the
  certificates are ready. Troubleshooting covers both 403 answers, and step 2
  asks for the office's IPv6 prefix too
  ([#338](https://github.com/openrmm-project/openrmm/pull/338)).

### Upgrade notes

- Database migrations `045` (`task_last_run_index`) and `046`
  (`macos_device_name`) apply automatically when the server starts. `045`
  builds an index over the `jobs` table once, and job writes wait while it
  runs: 5 seconds for 6 million jobs on a 3-vCPU VM.
- Update the agents to `0.13.2` (they self-update from `/dl/`). The Computer
  Name option and the agent's storage filter need it; the console's Storage
  fix works with every agent. The native remote component is unchanged.

## [0.13.1] - 2026-11-28

### Added

- **Group devices and patch compliance by client, site, and department.** Both
  tables offer expandable organization groups (showing departments under sites
  that use them) and remember the chosen view. Search and filters open matching
  branches, and bulk scans include every matching device in collapsed groups.
  The compliance report adds `client_id`, `site_id`, and `group_id` without
  changing access scope. Thanks to Kevin-Nexio for the contribution in
  [#320](https://github.com/openrmm-project/openrmm/pull/320).

### Security

- **Recheck queued alert recipients before delivery.** Before each SMTP attempt,
  verify the current account, address, access, and subscriptions against the
  device scope and rule recorded when the message was queued. Queue all
  recipients and consume the pending incident transition in one transaction.
  Migration 044 adds optional delivery context and keeps old outbox rows.
  Thanks to Kevin-Nexio for the contribution in
  [#322](https://github.com/openrmm-project/openrmm/pull/322).

### Fixed

- **Audit log: aligned filters and a two-line detail.**
  - **Filter bar:**
    - The Target ID field now lines up with the other filters. Its hint, which
      sat under the box and lifted it, is now the field's tooltip.
    - Export CSV stays to the right of Target ID. On a narrow window they move
      to the next line together, rather than the button dropping under the
      dates.
  - **Detail column:** shows two lines. A longer detail gets an "Expand details"
    button that shows the rest in place. The CSV export still carries every
    detail in full ([#332](https://github.com/openrmm-project/openrmm/pull/332)).
- **Console OS labels show the product name instead of Go GOOS.** Devices and
  reports now display `macOS`, `Windows`, and `Linux` rather than raw `darwin`
  or lowercase identifiers. Thanks to ryantgrimes for the contribution in
  [#329](https://github.com/openrmm-project/openrmm/pull/329).
- **English placeholder and button in the macOS native chat window.** The
  in-session chat window on macOS now uses `"Type a message…"` and `"Send"`,
  matching Windows and Linux. Thanks to ryantgrimes for the contribution in
  [#331](https://github.com/openrmm-project/openrmm/pull/331).
- **A refused database password now says what usually causes it.** When
  PostgreSQL refuses the server's password (SQLSTATE 28P01), the server log
  adds that the bundled postgres container sets the password only when it
  creates its data volume, so a volume left by an earlier install keeps that
  install's password. `deploy/QUICKSTART.md` has a new Troubleshooting section
  for it: how to confirm it, and how to start again on a new installation. It
  also covers the first administrator's call failing on port 443 while Caddy
  has not started ([#319](https://github.com/openrmm-project/openrmm/pull/319)).

### Changed

- **The development Compose stack has its own project name, `openrmm-dev`.**
  It took the checkout folder's name, so a checkout cloned into a folder named
  `openrmm` shared the production install's project: its containers and its
  `rmm_pgdata` volume, created with the development password. A development
  stack started before this keeps running under the folder's name: stop it with
  `docker compose -p <folder> down` before starting the new one, which begins
  with an empty database; the old one stays in `<folder>_rmm_pgdata`
  ([#319](https://github.com/openrmm-project/openrmm/pull/319)).

## [0.13.0] - 2026-11-26

### Added

- **End-to-end encryption for native remote sessions.** Native desktop,
  elevated terminal, file transfer and multi-party guest chat now encrypt
  between the browser and the endpoint once an agent pins its P-256 identity
  key, binding every relay handshake to the broker-authorized viewer key and
  showing a lock indicator after verification. Configure **Prefer encryption**
  (default, with a per-device anti-downgrade ratchet once pinned) or **Require
  encryption** in **Settings ▸ Remote access ▸ Native** (or
  `RMM_REMOTE_E2E_POLICY`). Encrypted guest invitations pin the device
  fingerprint in the link fragment and seal a rotating room key for group chat
  ([#313](https://github.com/openrmm-project/openrmm/pull/313)).
- **Non-disruptive review when a device's encryption key changes.** A device
  that presents a different key, cannot read its key, reconnects with an older
  agent, or shares its identity across cloned machines stays online for jobs,
  monitoring and updates while native desktop, terminal, file transfer and new
  guest invitations pause. The server audits the change, sends a default-on
  `device_key_issue` alert, lets operators compare the fingerprint locally with
  `rmm-agent -fingerprint`, and requires an unrestricted administrator with a
  recorded reason to approve the exact presented key or dismiss the warning;
  browsers that remembered the previous key ask for confirmation before using
  the new one ([#313](https://github.com/openrmm-project/openrmm/pull/313)).
- **Explicit per-server-rule replacements for Client/Site policies.** Off by
  default. Site replacements win over Client replacements while ordinary
  precedence, targeting filters, exclusions, AI review and cumulative patch
  policies remain unchanged. Only unrestricted managers can change exception
  policies; scoped viewers can inspect the effective rule. All nine console
  locales are included. Thanks to Kevin-Nexio for the contribution in
  [#299](https://github.com/openrmm-project/openrmm/pull/299).

### Security

- **A release builds only from what it fetches itself.** Release jobs no
  longer restore the GitHub Actions cache, and tag image builds skip the
  Docker layer cache: both are written by branch runs, whose code the release
  and its signing keys need not trust. The Apple signing certificate now
  reaches only the step that imports it, as a non-exportable key, instead of
  every step of the macOS jobs. The Third-party notices job installs npm
  packages without running their install scripts. A new CI check
  (`.github/scripts/check-workflow-policy.py`) keeps these rules and the
  commit-SHA pinning of every action from being undone. No secret is known to
  have been exposed
  ([#314](https://github.com/openrmm-project/openrmm/pull/314)).

### Changed

- **Trademark and logo policy clarified.** The policy applies only to the
  OpenRMM logo, drops the commercial licence offer, and permits keeping the
  logo on in-house, hosted and lightly patched builds
  ([#309](https://github.com/openrmm-project/openrmm/pull/309),
  [#315](https://github.com/openrmm-project/openrmm/pull/315)).

### Upgrade notes

- Database migrations `042` (`remote_e2e`) and `043` (`remote_e2e_key_review`)
  apply automatically when the server starts.
- Update the agents (`0.13.0`) and native remote component (`0.19.0`) as well
  (agents self-update from `/dl/`). Under the default **Prefer encryption**
  policy, older agents without a pinned key continue working until updated;
  once an agent pins its key, subsequent native sessions require encryption.
- Reissue any guest invitation links created before a device pinned its
  encryption key.

## [0.12.3] - 2026-11-24

### Fixed

- **An alert email template that cannot be used no longer stops alert mail.**
  A saved template this version cannot load or render, such as one using a
  variable from a newer version after a rollback, made every alert fail to
  queue, so no alert or recovery email went out. The alert now goes out with
  the default template, the same message a new installation sends, and the
  server log says why. This affected 0.12.1 and 0.12.2
  ([#306](https://github.com/openrmm-project/openrmm/pull/306)).
- **Password reset and address confirmation links open the console on a
  split-ingress deployment.** They were built from `RMM_PUBLIC_URL`, the agents
  origin, which answers 404 for the console, so the link in the mail did not
  open the reset or confirmation page. They now use `RMM_CONSOLE_PUBLIC_URL`, as
  alert links do since 0.12.0, and so do the CSV download links the AI hands
  out on the chat and over MCP. A single-origin installation, without
  `RMM_CONSOLE_PUBLIC_URL`, keeps `RMM_PUBLIC_URL`
  ([#307](https://github.com/openrmm-project/openrmm/pull/307)).
- **The default single sign-on callback is on the console origin.** Without
  `RMM_OIDC_REDIRECT_URL` it was `RMM_PUBLIC_URL` + `/api/auth/oidc/callback`,
  which the agents origin of a split ingress answers with 404. It now uses the
  origin of `RMM_CONSOLE_PUBLIC_URL` when that is set, as the sign-on guide
  already told you to register. Links to `/api` routes, this callback and the
  AI's download links, use that origin even when the console has a base path,
  because nginx serves the API at the origin root; console page links keep
  the base path ([#307](https://github.com/openrmm-project/openrmm/pull/307)).

### Upgrade notes

- No database migration. Only the server changes: the agent's code differs
  only in its version number, and the remote component is unchanged.
- With `RMM_CONSOLE_PUBLIC_URL` set, single sign-on and no
  `RMM_OIDC_REDIRECT_URL`, register `https://<console>/api/auth/oidc/callback`
  with your identity provider, or set `RMM_OIDC_REDIRECT_URL` to the callback
  you registered.
- The server refuses to start when `RMM_CONSOLE_PUBLIC_URL` is not an absolute
  `http(s)` URL with a host, or carries user info, a query, a fragment, an
  invalid port, or an empty, `.` or `..` path segment. Such a value produced
  broken links before.

## [0.12.2] - 2026-11-24

### Security

- **WebSocket library updated for GO-2026-6278.** The Gorilla WebSocket
  library chose the mask key of the frames a client sends with a weak random
  number generator. The server, the agent and the remote component now use the
  fixed revision ([#302](https://github.com/openrmm-project/openrmm/pull/302)).

### Added

- **Patches ▸ Compliance shows device descriptions.** The search covers both
  hostname and description, and every data column sorts in either direction,
  with numeric counts, chronological scan dates and missing values last. Thanks
  to Kevin-Nexio for the contribution in
  [#298](https://github.com/openrmm-project/openrmm/pull/298).

### Fixed

- **A patch scan on an offline device says the device is offline.** The
  console showed a generic server error instead. It now shows "Device offline"
  in the user's language, and a busy agent connection is reported apart from a
  disconnected device ([#301](https://github.com/openrmm-project/openrmm/pull/301)).
- **The logged-in user is found on Linux systems without utmp.** The Linux
  agent read the logged-in user only from utmp, which recent distributions
  (Ubuntu 26.04, with systemd 259) no longer keep, so Devices ▸ Logged-in user
  and the last logged-in user stayed empty there. The agent now asks
  systemd-logind: the active session at the console or the graphical login
  comes first, then another local session, then SSH. The login screen does not
  count. Without logind it reads utmp as before
  ([#303](https://github.com/openrmm-project/openrmm/pull/303)).

### Upgrade notes

- No database migration. Update the agents too: the WebSocket fix and the Linux
  logged-in user are in the agent and the remote component.

## [0.12.1] - 2026-11-22

### Added

- **Customize alert emails.** In **Users & Settings → Alert email**, edit the
  subject and plain-text body for alerts and recoveries. Choose the hostname,
  device description, or both. Preview the draft with sample data and send
  yourself an example after saving. Thanks to Kevin-Nexio for the contribution
  in [#284](https://github.com/openrmm-project/openrmm/pull/284).

### Security

- Alert emails use a device description only when the device is still in the
  incident's original monitoring scope. Test emails on the shared SMTP service
  use a separate hourly quota and include the instance footer.

### Upgrade notes

- Hostname remains the default. Existing recipient permissions and queued
  messages are preserved. The server applies database migration 041 on upgrade.

## [0.12.0] - 2026-11-21

### Added

- **The AI can propose edits to existing objects.** AI Chat and MCP can propose
  an edit to a library script, check, scheduled task, policy or patch policy:
  its fields, where a check or task applies, and a policy's assignments and
  excluded devices.
  - **Nothing changes until a person applies it** in the object's screen. The
    review shows each changed field before and after.
  - **Applying makes the edit as that person**, through the same checks as an
    edit by hand. Those checks also run when the edit is proposed, so an
    invalid value is refused at once and the assistant can correct it.
  - **A proposal is stale if its reviewed state changed.** A reviewer must
    have authority over the whole object. The edit, decision and audit commit
    together. A newer proposal can replace an open one before a decision starts.
  - **No autonomy setting applies an edit**, and a policy is switched on only
    through its activation review.
  - **An object still awaiting review cannot be edited this way.** It is
    reviewed whole on its own screen.
  - New tools: `list_scripts`, `get_editable_object` and `propose_*_edit`.
    New endpoints: `/api/edit-proposals`. Migration 038.
- **Checks and scheduled tasks in any number of policies and devices.** A check
  or task is no longer owned by one policy or device: it is attached to as many
  as needed, and a device gets it once whichever of them reach it. Policies
  organised by function ("File server", "Backup server") can share a check and
  edit it once.
  - The editors take several policies and devices as chips.
  - A policy's drawer has **Add an existing check** and **Add an existing task**.
  - Inside a policy, a shared item offers **Make a copy for this policy** and
    **Remove from this policy**.
  - The lists show where each item applies, or **Not in use**, and the device
    page lists every source.
  - Migration 037 attaches every existing check and task to its policy or device.
  - A restricted user changes a shared item only when every attachment is a
    device in their scope, and sees only those attachments.
  - An AI proposal awaiting review stays on its one attachment, and a check
    silence never widens to where the check is attached later.
  - API: `attachments` on checks and tasks, and `/attachments` and `/copy`
    endpoints. `agent_id` and `policy_id` keep working for one target.
- **Devices ▸ Last boot.** An optional column shows when each device last
  booted, with the exact time on hover, and sorts the devices that have run
  longest first. It starts hidden: turn it on from **Columns**. The server works
  it out from the uptime the agent already reports in its inventory, so agents
  do not need an update. Devices that reported an inventory before the upgrade
  get it at once (migration 036).
- **Deploy to many runs saved library scripts.** Devices ▸ Deploy to many has
  a **From the library** option: pick a saved script, fill in its parameters,
  and it runs by id on every selected device, with its script variables. Each
  device gets the value set for it, its department, site or client, resolved
  when its company's batch is approved. Before, a deployment sent typed text
  only, without variables or parameters. Every device is checked first; if
  any could not run the script (no value for a variable, an agent too old),
  the deployment is refused and names them. `POST /api/jobs/bulk` takes
  `script_id` and `params`.
- **A device's Jobs tab shows each job's output.** A row expands in place to
  show the output and exit code, or why there is none yet; **Open in Jobs** still
  leads to the full job.

### Security

- **pgx 5.13.0** (`github.com/jackc/pgx/v5`, #278). It fixes GHSA-w9rp-vfrh-q8vv:
  a malformed server response could panic `Rows.Values`. OpenRMM does not
  call `Rows.Values`; it reads rows with `Scan`, which already checked the
  count. The release also stops retrying a query after the connection closed
  mid-response. Its change to client certificates does not apply: OpenRMM
  configures none (`sslcert`, `sslkey` or `TLSConfig`).
- **Alert mail treats a lone carriage return as a line break.** Text an
  endpoint reports (a hostname, check output) goes into the body of alert
  mail. A bare CR in it reached the mail relay, so `\r.\r\n` could end the
  message early on a server that splits lines on CR ("SMTP smuggling"). The
  body now has no CR outside a CRLF, and a dot after one is stuffed like any
  other line. Headers were already safe.
- **The agent uses only its own server's relay for remote sessions.** During
  a rolling upgrade, a pre-ticket server names the relay URL for the screen
  and the elevated shell. The agent now uses that URL only when it has the
  scheme, host and port of the server the agent connects to. Any other is
  replaced by the relay derived from that server. Needs the agent update.

### Changed

- **Run script ▸ From library is searchable.** The picker on a device's Run
  script tab filters as you type and groups scripts by category, instead of one
  long list.

### Fixed

- Notification links can use `RMM_CONSOLE_PUBLIC_URL` on split-ingress deployments,
  instead of sending operators to the agents origin. An unset value retains the
  existing `RMM_PUBLIC_URL` fallback.

- **Ping and Windows service checks keep accented characters.** On Windows,
  `ping` and `sc query` write in the console's OEM code page. The agent sent
  those bytes undecoded, so accented characters showed as "?". The agent now
  decodes them as it already did for cmd and PowerShell scripts. Linux and
  macOS output, already UTF-8, is unchanged. Needs the agent update; results
  stored before it keep the "?".
- **A check timeout counts as one failure.** The server deadline was exactly
  `timeout_sec`, while the agent starts its own timer only when the order
  arrives. The server recorded the timeout, then counted the agent's late
  result for the same run again, so "Failures to alert" of 2 fired on a single
  timeout. The server now waits 30 seconds past the agent's timeout. A late
  result replaces that timeout instead of adding another failure, and a late
  success still clears the streak. A check can set Timeouts to "Count as a
  failure" (the default) or "Ignore". The choice also covers a run the agent
  stops at the timeout itself, with the device awake: agent 0.12.0 reports it as
  a timeout, and an older agent as an ordinary failure. The review that approves
  a check, including a policy activation, shows that choice (migration 040).
- **A script that starts something in the background no longer keeps a job
  or check running.** On Linux and macOS, a job or script check whose script
  started a process in the background (`service &` without redirecting its
  output) ran until that process exited, past its timeout. At the timeout the
  agent killed only the shell, and the process it left kept the output open.
  - At a timeout or a cancel, the agent now stops the script's whole process
    group, as it already stopped the process tree on Windows.
  - A script that exits while something it started still holds its output
    finishes 5 seconds later, with its own exit status and a note that output
    after it exited is not included.
  - Needs the agent update.
- **Restoring a backup works with the published images.** The ops scripts read
  only `docker-compose.prod.yml` and ignored the `COMPOSE_FILE` that
  `deploy/QUICKSTART.md` sets in `deploy/.env`.
  - The cause: they gave it a default before reading `deploy/.env`, and passed
    a list of files as a single one.
  - The effect on `restore.sh` and `restore-pitr.sh`: after restoring the
    database, they tried to build the server from source instead of starting
    the published images. That failed, the automatic rollback failed the same
    way, and the application was left stopped.
  - The scripts now take `COMPOSE_FILE` from the environment or `deploy/.env`
    and pass one `-f` per file, relative to `deploy/`.
  - `scripts/test-ops-compose-files.sh` runs in CI.
- **Point-in-time recovery no longer replaces the database before it knows the
  recovery will work.**
  - **What went wrong:** `restore-pitr.sh` deleted the data volume first, then
    replayed. If PostgreSQL could not reach the target, the database was down
    and the old data was gone. That happened, for example, when a recovery to
    the same instant was repeated with nothing written since.
  - **Rehearsal:** the script now stops the writers and archives the WAL
    segment in progress, so the last writes are replayable. It then rehearses
    the recovery on a throwaway copy. Only if the target is reached does it
    replace the data volume. Otherwise the writers start again, nothing has
    changed, and the error explains why, with the timelines in the archive.
  - **Leftover settings:** a recovery's settings stayed in
    `postgresql.auto.conf`, so every later base backup carried them, and a
    recovery with no target stopped at the old target instead. They are now
    removed after the cluster is promoted, and dropped from older base backups
    before replaying.
  - **New:** `PITR_TARGET_TIMELINE` (`latest`, `current` or a number) chooses
    the branch of history to replay.
  - **Tests:** `scripts/test-pitr.sh` runs these cases against a real
    PostgreSQL in CI. The production guide (section 7.1) explains timelines.

## [0.11.4] - 2026-11-17

### Fixed

- **Alerts ▸ Silences & maintenance lists again for administrators.** For any
  principal without a scope restriction, such as an administrator or the admin
  token, `GET /api/alert-suppressions` answered 500 (`invalid input syntax for
  type uuid: ""`), so the dialog showed no silences or maintenance windows. The
  list sent the empty scope user where PostgreSQL expects a uuid. Creating and
  enforcing suppressions was not affected, and restricted users never saw the
  error. Affected since 0.6.0.

### Changed

- **The console's stylesheet is built with Tailwind CSS 4** (4.3.5, through
  `@tailwindcss/postcss`; autoprefixer is gone). Nothing in the console should
  look different. The theme moved from `tailwind.config.cjs` into
  `src/styles.css`, together with the Tailwind 3 behaviour the console relies on:
  - the grey default border;
  - the placeholder colour and the pointer cursor on buttons;
  - rings without a colour, which stay blue;
  - the table cell padding and disabled select opacity;
  - Tailwind 3's spacing and divider rules for stacks.

  Every screen of the demo was compared against the Tailwind 3 build, pixel by
  pixel and by computed style, in both themes and at phone width.
- **Browser floor.** The console now needs Safari 16.4+, Chrome or Edge 111+, or
  Firefox 128+. It relies on cascade layers, `@property` and `color-mix()`.
- **Each release page carries its own `docker-compose.images.yml`.** A
  release's tag, and the "Source code" archives GitHub makes from it, are cut
  before that release's images are built, so their compose file pins the
  previous release. The release workflow now checks that the server, console
  and artifacts images were built from the tag by this repository's workflows,
  attaches the compose file pinned to them to the release, and pushes the
  branch that moves the pins on `main`. The release notes and
  `deploy/QUICKSTART.md` say which file to use.
- The artifacts image now has a build-provenance attestation, like the server
  and console images, so `gh attestation verify` can check all three.

### Security

- **The console's build no longer pulls the Tailwind 3 dependency chain.**
  `npm audit` in `openrmm/` reported seven alerts through it:
  - `braces` (GHSA-vfj7-8cjw-p6xm), which has no fixed release;
  - `postcss-selector-parser` (GHSA-rj75-hqrm-r3gf), which Tailwind 3 pins below
    the fix.

  Both were build-time only and never reached the browser. It now reports none
  (#195).
- **Release workflow actions updated:** `softprops/action-gh-release` 3.0.4 and
  `docker/login-action` 4.8.0. Both releases are dependency updates. They were
  reviewed before the pins moved: the tags match the pinned commits, and the
  bundles reach no new hosts and read no new variables. They run only in CI.
- **The documentation site's Astro is 7.4.7** (GHSA-r3h5-4585-7x3w,
  GHSA-mh32-jxcr-mh9f). The site is static and is not part of the release.

### Upgrade notes

- **Check the browsers your team uses.** The console now needs Safari 16.4+,
  Chrome or Edge 111+, or Firefox 128+. On anything older the console's styles
  do not apply.
- Only the server and the console change. Agents report 0.11.4, but their code is
  the same as 0.11.3. There are no database migrations.

## [0.11.3] - 2026-11-16

### Fixed

- **MeshCentral opens signed in.** The login token OpenRMM mints for MeshCentral
  carried `{userid, domainid}`. MeshCentral decrypted it but matched it to no
  user, so the MeshCentral tab stayed on its sign-in page. The token now carries
  what MeshCentral's own `--logintoken` mints (`{u, a: 3}`), and it works once
  and for 5 minutes. Account names follow MeshCentral's rules. They are lower
  case, except an account that signs in through a provider (`~oidc:…`,
  `~saml:…` and the like), which keeps its case. The remote session and its
  audit entry record the account as MeshCentral holds it. Reported and fixed by
  sdm216 (#270). It was validated against a real MeshCentral 1.3.1 server, with
  a desktop session opened from the console.

### Security

- **Go dependencies updated.**
  - go-jose 4.1.9, golang.org/x/oauth2 0.38.0 and golang.org/x/sys 0.50.0.
  - golang.org/x/crypto 0.59.0, with the x/text 0.44.0 and x/sync 0.25.0 it
    requires. This clears GO-2026-5932. OpenRMM does not call the affected
    code, but image scanners still report the module.
  - The third-party notices are regenerated to match.

### Upgrade notes

- **Check your shared MeshCentral account before you upgrade.** This applies
  when a login token key is set and the shared account is on (the default).
  Users with access to every device now really open MeshCentral signed in as
  that account. Make it a MeshCentral user with only the device groups that
  technicians need, not MeshCentral's administrator. Otherwise, turn the shared
  account off and give each user their own account.
- MeshCentral must allow login tokens (`"AllowLoginToken": true`). Keep the
  OpenRMM and MeshCentral clocks in sync (NTP), because a token expires
  5 minutes after it is minted.
  Both were already part of the setup in the remote access guide
  (`docs/08-remote-access.md`).
- The server and agents change: the MeshCentral fix and the updated
  dependencies. The console is unchanged apart from the version. 0.11.x agents
  keep working, and there are no database migrations.

## [0.11.2] - 2026-11-15

### Fixed

- **Backups no longer fill the disk** (self-hosted Docker Compose installs).
  `deploy/ops/basebackup.sh` never deleted old base backups, and `ship-wal.sh`
  prunes WAL only up to the oldest one still on disk, so the WAL archive
  (`rmm_pgwal`) grew until the disk filled and PostgreSQL stopped archiving and
  accepting connections. `backup.sh` likewise kept every nightly dump. Each now
  keeps the newest `BASEBACKUP_KEEP` base backups (default 2) and
  `BACKUP_KEEP` dumps (default 14), deleting older ones with their sidecars
  only after the new backup is written; `0` keeps every one. The production
  guide explains how to size the WAL volume for the recovery window. Remote
  rclone copies are left to a bucket lifecycle rule.

### Upgrade notes

- This release changes only the self-hosted backup scripts in `deploy/ops/`.
  The server, console and agents are unchanged apart from the version, and
  OpenRMM Cloud is not affected. There are no database migrations.
- Self-hosted installs get the fix by updating `deploy/ops/` (checkout the
  `v0.11.2` tag, or `git pull` on `main`). Nothing else is needed: the next
  `basebackup.sh` run keeps the newest `BASEBACKUP_KEEP` base backups (default
  2) and deletes the older ones, and the next `ship-wal.sh` run then frees the
  WAL they held. Likewise the next `backup.sh` run keeps `BACKUP_KEEP` dumps
  (default 14). Set either to `0` to keep everything, as before.
- An archive that never had a base backup is not pruned at all: if
  `deploy/ops/basebackup.sh` is not scheduled, run it once, then
  `deploy/ops/ship-wal.sh`. To see whether the archive is struggling, check
  `failed_count` in `pg_stat_archiver` and the size of the `rmm_pgwal` volume
  (`docker system df -v`).

## [0.11.1] - 2026-11-14

### Added

- **Script variables on one-off jobs, for those who may bind them.** A device's
  **Run script** tab shows a **Script variables** picker to anyone with
  **Manage scripts** and **Manage script variables** on an unrestricted user
  (what binding a variable to a saved script takes): an edited copy of a library
  script keeps its variables, and a script typed from scratch takes the ones
  picked. Job cards now show which script variables a job receives (never
  their values) and mark a one-off script as such, whatever its description
  says. `POST /api/jobs` takes
  the same `variables` list; anyone without those permissions is refused, and
  AI Chat and MCP cannot ask for variables.

### Changed

- **Runs with script variables or parameters follow the instance's approval
  setting.** They used to wait for approval even where the instance allows jobs
  without it (Settings ▸ Configuration ▸ Jobs). Now a person holding **Manage jobs** and **Manage
  configuration** may choose **Run immediately** for them too, on a device's Run
  script tab, as for any job. Off by default; AI Chat, MCP and bulk deployments
  still always wait for approval.

### Fixed

- **Script variables no longer drop silently when a saved script runs from a
  device.** The device page's **Run script ▸ From library** copied the script's
  text into a one-off job, so its script variables and parameters never reached
  the device and only the built-in `RMM_*` context arrived. A saved script with
  variables or parameters picked there now runs as itself, by id, asking for its
  parameters; once its text is edited, the form says what goes with the copy and
  offers to undo the edits. In Scripts, **Run on device** waits until
  unsaved changes are saved, since a run uses the saved script, and
  **Deploy to many devices** says that only its text is sent.
- **Jobs name who created and approved them.** Job cards, batch cards, the AI
  chat's job cards and a device's job list showed a user id ("by 26141e80-…")
  instead of the username. The job API now sends `created_by_name` and
  `approved_by_name` with every job, including the user who released a script
  in an autonomous run's "pre-approved by …"; the console shows them and keeps
  the stored id on hover. The bootstrap admin, API tokens and the scheduler
  still show as before.

### Upgrade notes

- No database migrations. Agents update to 0.11.1 as usual; the variable and
  job changes are on the server and console, so older 0.11.0 agents keep
  working.
- Runs with script variables or parameters now skip approval only where the
  instance already allows jobs without approval and the person holds
  **Manage jobs** and **Manage configuration**; with the setting off (the
  default) they wait for approval as before.

## [0.11.0] - 2026-11-13

### Added

- **Scoped script variables and encrypted secrets** ([guide](docs/25-script-variables.md)):
  manage reusable values in Scripts with a separate permission, inherit overrides
  from client/site/department/device scopes, and bind names to saved scripts.
  Agent 0.11.0+ receives built-in RMM context and variable values as environment
  data. Secrets are write-only in the API and masked before agent result storage
  and server job history; variable declarations are bound to AI release hashes.
  Scheduled library tasks receive them too; CMD scripts never do, since CMD's
  percent expansion would turn a value into command syntax. Names preserve the
  user's letter case, names and values have no field-specific length cap, and
  short secrets are accepted and masked. Scope overrides are optional. Names an
  interpreter or loader reads (`PSModulePath`, `COR_*`, `DOTNET_*`, `PYTHON*`,
  `LD_*` and similar) are reserved, and the agent refuses a variable that would
  replace one the device already defines. The Variables tab and the script
  editor search, filter and scroll, so hundreds of variables stay manageable.
- **Policies switch on and off, and AI Chat and MCP propose them whole**
  ([guide](docs/10-monitoring-policies.md#switching-a-policy-on-and-off)): a
  switched-off policy applies none of its tasks, checks or alert rules anywhere,
  and closes the alerts of its checks. `propose_policy` creates a policy with its
  scopes, tasks and checks in one call, all switched off; `propose_patch_policy`
  and `list_patch_policies` do the same for patch policies. A person reviews
  everything in one dialog and activates it with one confirmation; the server
  refuses an activation whose review went stale (the proposal changed after it
  was opened) and one that would approve tasks or checks the caller may not
  approve. AI-proposed tasks, checks, library scripts and script variables are
  approved through the same kind of review. Migration 032 keeps assigned AI
  policies applying. Activations, switch-offs and task and check approvals are
  audited, with labels in all nine languages.
- **Target policies by OS and device role, with exceptions**
  ([RFC #258](https://github.com/openrmm-project/openrmm/issues/258),
  [guide](docs/10-monitoring-policies.md#targeting-by-os-and-device-role-and-exceptions)):
  an assignment can be narrowed to Windows, macOS or Linux and to workstations
  or servers, or cover every device; a policy or patch policy can leave chosen
  devices out. Policies still add up. Roles are detected (Windows product type
  or edition, Macs as workstations, Linux unset) and can be corrected on any
  device. One shared definition of reach now drives every resolution query.
  AI proposals, the activation review and its fingerprint carry the filters and
  exceptions. Migration 033; agent 0.11 reports the Windows product type.
  A device cannot retarget itself: the server keeps the OS it enrolled with
  (a different OS at registration is logged, not applied), and its detected
  role is set once and changed only by an administrator.
  The patch policy editor's **Assigned to** and exception pickers are
  searchable, as the policy drawer's are, and also offer single devices; a
  device assignment shows the device's name instead of its id.
- **Logged-in user on Devices:** the device list has an optional, sortable
  **Logged-in user** column showing who is logged in interactively
  (`DOMAIN\user`, `AzureAD\user` for Entra ID, the computer name for a local
  account; "No user logged in" otherwise), with a filter and hostname-style
  search. Columns can be shown or hidden (remembered per browser), and every
  column sorts. The device page, the machines report, its CSV export, the
  device API (`logged_in_user`, `logged_in_user_since`) and AI `list_devices`
  carry it too. Agent 0.11 reports it with each heartbeat: the Windows console
  session, else an active remote desktop session; the macOS console owner; a
  local Linux seat before SSH. Older agents leave it empty. Migration 034.
- **Last logged-in user on Hardware & System:** the hardware report, its CSV
  export and the device API add the last user seen logged in
  (`last_logged_in_user`, `last_logged_in_user_at`), kept after they log off,
  so the report says who uses each machine. Migration 035.
- **AI proposals of script variables and library scripts:** AI Chat and MCP can
  list variable names (`list_script_variables`), propose a variable definition
  (`propose_script_variable`) and propose a library script
  (`propose_library_script`). Both proposals wait for an unrestricted operator
  to approve them in Scripts: a proposed variable takes no value and binds to
  nothing, a proposed script cannot run, be scheduled or be released for AI
  autonomy. The model never sees or sets a variable value.
- **Approved and declined patch lists:** the Patches ▸ Catalog tab lists All,
  Pending, Approved or Declined patches, with each patch's approval and where
  its devices are (waiting, installing, failed, installed, declined).
  `GET /api/patches` returns the same counts and accepts
  `?approval=pending|approved|declined`.
- **Department column** in the Devices list, one of its optional, sortable
  columns.
- **Manage policies / Manage checks** now say what they include: activating and
  deactivating policies, and switching checks on and off (approving AI-proposed
  ones). Checks and tasks created through the API no longer accept
  client-supplied `proposed_by` / `approved_by`.

### Changed

- **Remote access settings open on Default provider**, now the first tab, before
  Native, MeshCentral and RustDesk.

### Fixed

- **An approved patch showed as unapproved again.** The catalog counted only
  devices still waiting to install, so a patch read as unapproved as soon as an
  install was claimed or failed. Devices that reported the patch after the
  decision, or again after an install, went back to pending instead of taking
  the decision. Approving again did nothing to failed installs; it now retries
  them. A newer decision replaces narrower ones in its scope, so later scans
  keep what the screen showed.
- **Audit log columns.** One long value, such as a bare UUID or a JSON detail,
  widened its column until the table spilled out of the card and cut off the
  columns on the right. Cells sat at different heights in the same row. The
  columns now have fixed widths, long values wrap inside their column, rows are
  vertically centred, and a narrow window scrolls the table. The Detail column
  no longer repeats what the Target column shows; the CSV export is unchanged.
- **Patch approvals and declines name the patch** in the audit log instead of
  showing its id.
- **Untranslated audit actions:** patch declines, alert silencing and every
  guest-access action now have labels in all nine languages.

### Security

- **Go 1.26.11** (server, agent and sidecar builds, and the Docker build image):
  fixes [GO-2026-6859](https://pkg.go.dev/vuln/GO-2026-6859) in `net/http` of
  Go 1.26.10.
- **A device cannot retarget itself.** Policy filters use the OS a device
  enrolled with and a role only an administrator changes, so a compromised
  agent reporting another OS or edition does not move itself into or out of a
  policy (see Target policies above).

### Upgrade notes

- This release adds database migrations 029 to 035: script variables (029–031),
  policy activation (032), policy targeting (033), and the logged-in and last
  logged-in user (034, 035).
- Script variables need agent **0.11.0**: a job whose script binds variables is
  refused for an older agent, which keeps running ordinary scripts. Only the
  built-in **administrator** role holds the new `scripts.variables` permission;
  add it to custom roles that should manage variables. CMD scripts never
  receive variables; use PowerShell.
- Existing policies stay switched on (migration 032). An AI-proposed policy
  that already had an assignment counts as reviewed; an unassigned one waits,
  switched off, for a person to review and activate it.
- Existing assignments keep reaching every device of their scope: an empty OS
  and role filter means any (migration 033). Roles are detected from the
  inventory the devices already reported; Linux devices have no role until an
  administrator sets one, so a role-filtered assignment skips them until then.
  Changing a device's role takes an unrestricted principal.
- The logged-in user and the Windows product type need agent **0.11.0**; older
  agents leave the user empty and Windows roles fall back to the edition name.
  Migration 035 fills in the last logged-in user from who was logged in at the
  upgrade.
- Checks and tasks created through the API no longer accept client-supplied
  `proposed_by` / `approved_by`.


## [0.10.0] - 2026-11-10

### Added

- **Linux and macOS service checks:** monitor systemd units and launchd jobs
  from Checks, with platform-specific policy coverage. Requires agent 0.10.0
  or later. macOS can require a job to be running or merely loaded for
  on-demand services. Status queries use fixed arguments and return summaries
  without exposing launchd environment variables.
- **Configurable alert rules** ([guide](docs/24-alert-rules.md)): manage connectivity, failed jobs and patches, pending reboots and outdated agents in Checks, with policy inheritance, fleet defaults and per-rule email preferences. AI chat and MCP can propose rules for human review; server rules never execute on endpoints. Existing alert defaults stay unchanged on upgrade.
- **Risk-based autonomy for the AI assistant** ([#184](https://github.com/openrmm-project/openrmm/issues/184),
  [docs/23-ai-autonomy.md](docs/23-ai-autonomy.md)). Two kinds of action can now
  run without a person approving at the time, and only for roles granted them:
  the built-in administrator holds them, technician and read-only do not:
  - **device queries** (`query_device`): the agent's built-in, read-only reports
    on processes, services, events, disk, network, the system and installed
    software. No code is sent; parameters come from closed sets;
  - **pre-approved actions** (`run_preapproved_action`): library scripts an
    administrator released, bound to the hash of their content, with typed
    parameters passed as environment variables.

  The built-in chat (`ai.autonomy.query`, `ai.autonomy.run`) and MCP
  (`mcp.autonomy.query`, `mcp.autonomy.run`) have separate permissions; without
  them the same calls create requests for approval. Releasing needs
  `ai.autonomy.manage` (held by the built-in administrator). A server-enforced
  deny list keeps reboots, installs, deletions, accounts, firewall, agent removal,
  patches, persistence, registry and security settings, downloads and dynamic
  code from ever being released. One device at a time; per-user, per-device and
  daily limits; a circuit breaker that withdraws a release after 3 failures in a
  row (with an email); output bounded and secret-redacted before the model sees
  it; a global **pause** in Settings ▸ AI. Every autonomous run is an audited job
  labelled **Ran automatically**, whose approver line states its basis.
- **Script parameters.** Library scripts can declare up to eight parameters, each
  with a list of values or a pattern. They reach the script as
  `OPENRMM_PARAM_<NAME>` environment variables, never as script text; running such
  a script asks for the values and always waits for approval. cmd scripts take
  none.
- **AI release withdrawn** email notification (on by default).

### Changed

- Notification rule selection now has name/type search and a scroll area for
  five visible rules. Filtering preserves selections outside the visible list.
- Remote-access settings now have separate Native, MeshCentral, RustDesk and
  Default provider tabs. Unsaved edits are preserved across tabs and saved
  together; stored credentials remain write-only.
- The console asks in its own dialogs, never in the browser's prompt or confirm
  over the tab: silencing an alert (minutes and reason in one dialog),
  resolving one or many, a device's remote id, the remote file browser's new
  folder, rename and delete (inside the viewer, full screen too), and deleting a
  check or a scheduled task.
- The agent runs device queries and passes script parameters from **0.10.0**;
  the server refuses both for older agents.
- The run-script panel no longer calls a job waiting for approval "a dry-run
  preview": it says the job waits, and nothing runs on the device until someone
  with job management permission approves it.

### Fixed

- The default remote provider list no longer offers Terminal, which the
  server always refused as a default (saving failed with "invalid remote
  provider"), and offers RustDesk, which can be the default again while it is
  enabled. GET and PUT `/api/config` share one list; a save that would leave
  RustDesk as the default while it is off is refused.
- Alert acknowledgement, resolution and silencing now snapshot a readable
  target in the audit trail. Older alert actions resolve their target label
  when the alert still exists, without rewriting immutable audit records.
  The original target UUID remains available on hover and in CSV exports.
- **An acknowledged alert that kept firing could not be silenced or
  resolved.** Each new occurrence of the same condition, an offline device every
  30 seconds or a check on every result, bumped the alert's version, so the
  action the console sent with the version it had read failed with "alert
  version changed", nearly always when a note or a duration had to be typed
  first. The version now moves only when something an operator decides on
  changes: the status, the severity, the acknowledgement or the silence. An
  escalation still refuses an action based on the old state.
- **Accented text from Windows** reached the console garbled on non-English
  installs: "Instalação" showed as "Instala‡Æo" in script output and Windows
  Update titles, and the software and hardware inventory read it undecoded.
  Running as a service, the agent read cmd and PowerShell output in the ANSI page
  (1252) while they write in their console's OEM page (850 on a pt-BR install).
  The agent now reads it in the OEM page, the Russian, Japanese, Chinese and
  Korean pages included, and its own PowerShell (inventory, patches, device
  queries) writes UTF-8, which loses nothing in any language.

### Security

- **CSV exports could carry spreadsheet formulas from device-reported text.**
  A hostname or software name an endpoint reports, such as `=1+1`, or `x;=1+1`
  (which Excel splits into its own cell where the list separator is `;`, as in
  pt-BR, de-DE or es-ES), reached the inventory and audit exports and the
  console's Reports and Audit downloads as a cell a spreadsheet would
  calculate. Exports now put an apostrophe before formula-like text wherever a
  cell can begin: at the start of a value and after every comma, semicolon,
  tab or line break, also behind invisible characters and in full-width forms.
  Stored values, alert UUIDs and audit records are unchanged; only the
  exported text differs.

### Dependencies

- `github.com/jackc/pgx/v5` 5.12.0 (GHSA-j38q-h3ph-jjpq, GHSA-95fj-3fxw-g62g)
  and `github.com/go-jose/go-jose/v4` 4.1.7 (GHSA-r39w-98wm-9pp6,
  GHSA-27pc-rm86-68pq, GHSA-p9j4-2j95-j4rv, GHSA-v6h2-qj3f-2h6v,
  GHSA-c67m-wr4h-2ccg). OpenRMM does not reach the pgx flaws: it sends no
  simple-protocol batches and sets neither `require_auth` nor
  `channel_binding`. It uses go-jose only through go-oidc, to verify the
  single sign-on provider's ID tokens. `govulncheck` reports nothing before or
  after.

### Upgrade notes

- This release adds database migrations 026 to 028 (AI autonomy, the built-in
  administrator's autonomy permissions, alert rules).
- The built-in **administrator** role holds the four autonomy permissions, so
  an administrator's AI chat and MCP can run read-only device queries without
  approval right after the upgrade. Scripts run on their own only once an
  administrator releases them. To keep the previous behavior, pause autonomy in
  Settings ▸ AI, or give people a custom role without these permissions.
- Device queries, script parameters and the Linux/macOS service checks need
  agent **0.10.0**; older agents are refused them until they update.
- Silences set directly on a device before the upgrade carry no scope record:
  review and recreate them ([alert rules guide](docs/24-alert-rules.md)).
  Global administrators can still see and cancel the old entries. Jobs queued
  before the upgrade raise no failed-job rule alerts. The new server rules other
  than connectivity stay off until enabled, and connectivity keeps its 3-minute
  `error` default.
- CSV exports show an apostrophe before formula-like text, also after a
  separator inside a value (`x;'=1+1`). Import text columns as text, or use the
  JSON APIs when the exact source text is needed.

## [0.9.5] - 2026-11-09

### Fixed

- **Scheduled tasks and patch windows ran at the wrong time** outside UTC. A
  daily or weekly task ran at its time of day in UTC, and a patch maintenance
  window opened by the server process's clock (UTC in the published images),
  while the console showed the time with no zone: a task set for 11:40 in New
  York ran at 06:40 there, and a window set for the evening opened in the
  afternoon. Setting `TZ` on the containers changed nothing.
  - Each task and patch policy now carries an IANA time zone, daylight saving
    included. The console starts a new one in the browser's zone, offers a
    zone picker and shows the zone next to every time. The AI's `propose_task`
    takes a `timezone` too.
  - **Upgrading:** existing tasks and policies are marked UTC, so nothing
    moves by itself. Open each daily or weekly task and each patch policy, set
    its zone and check its times.
  - Weekly schedules now use the first occurrence of a repeated daylight-saving
    time and wait for the clock jump when a scheduled time does not exist.
  - The server now carries the time zone database, so it no longer depends on
    the image or host having one.

### Security

- Disabled operator accounts can no longer authenticate or renew access through
  MCP OAuth. Existing access tokens, refresh tokens and pending authorization
  codes are rejected while the account is disabled.

## [0.9.4] - 2026-11-09

### Added

- **MeshCentral: open unlinked devices by hostname** (#226). An administrator
  can turn it on under Settings ▸ Remote access, or start an instance with
  `RMM_MESHCENTRAL_MATCH_HOSTNAME=true`. It is off by default. A device with no
  linked MeshCentral node then opens with `gotodevicername=<hostname>`, so
  devices whose names are unique in MeshCentral no longer need their node
  linked by hand. A linked node always wins.
  - The console says when a session was opened by hostname, and the
    `remote.start` audit entry records `"matched_by": "hostname"`. MeshCentral
    opens one of several computers sharing a name without warning.
  - Users restricted to some clients need a linked node, unless a login token
    signs them in as their own MeshCentral account (below). Signed in as the
    shared account, MeshCentral searches every computer it knows, so a name
    could otherwise reach a computer outside their scope.
  - A hostname with characters a MeshCentral link cannot carry (anything other
    than letters, digits, dots, hyphens and underscores), or one that
    MeshCentral would read as a number, is refused, not sent.
- **MeshCentral: each user's own account.** With a login token key set, an
  administrator with access to every device and `settings.manage` can give each
  user a MeshCentral account (Users ▸ ⋯ ▸ MeshCentral account), and that user's
  sessions sign in as it, so MeshCentral's own permissions decide what they
  reach there. Users with access to every device and no account of their own
  keep signing in as the shared account (`RMM_MESHCENTRAL_USER`); "Shared
  account for unrestricted users" in Settings ▸ Remote access, or
  `RMM_MESHCENTRAL_SHARED_ACCOUNT=false`, turns that off. Setting an account is
  audited as `user.meshcentral_account`, and `remote.start` records
  `mesh_account` and `mesh_user`.

### Security

- **Restricted users no longer sign in to MeshCentral as the shared account.**
  A MeshCentral login token is a full sign-in to its account, not tied to the
  device it was opened from, and OpenRMM's client scopes do not reach inside
  MeshCentral. A user restricted to some clients who could open one linked
  device in MeshCentral got the shared account's session, usually `admin`'s,
  and could reach every computer it sees. A restricted user now needs a
  MeshCentral account of their own, set by an administrator, and cannot open
  MeshCentral from the console until one is set. Deep-link mode (no login
  token key) is unchanged: there MeshCentral asks for its own sign-in.
  - **Upgrading:** before or right after updating, set a MeshCentral account
    for each restricted technician who uses MeshCentral, limited in MeshCentral
    to their clients' device groups.

### Changed

- Each GitHub release now carries its CHANGELOG section as its notes, and the
  release workflow posts an announcement to the project's Discord: what
  changed, how to upgrade, and the link. Until now the release page had no
  notes, and Discord got only GitHub's bare notice, or nothing at all when
  Discord rate-limited the notice.

### Fixed

- `deploy/docker-compose.images.yml` pins the 0.9.3 server, frontend and
  artifacts images. It still pinned 0.6.2, so a self-hosted install from the
  published images started on 0.6.2 unless `OPENRMM_*_IMAGE` was set.

## [0.9.3] - 2026-11-08

### Fixed

- Inventory no longer discards an entire snapshot when a disk or memory usage
  percentage is non-finite; that reading is reported as unknown (`null`). The
  agent now rejects frames it cannot encode instead of silently sending an
  empty payload.
- The server removes embedded NUL characters from inventory text before JSONB
  storage, including snapshots sent by existing agents. Literal `\\u0000` text
  and integer precision are preserved. Inventory collection, queueing and
  persistence now have diagnostics without logging snapshot contents.
- Inventory normalization checks byte, nesting and token budgets before
  building its in-memory representation, limiting allocation amplification
  from a compromised agent's deeply nested or excessively broad snapshots.

## [0.9.2] - 2026-11-04

### Changed

- **Running a script without approval is now a per-instance setting.** An
  administrator turns it on under **Users & Settings ▸ Configuration ▸ Jobs ▸
  Run without approval**. It is off by default and each change is audited as
  `config.unapproved_jobs` with the new value. Until now only the deployer could
  allow it, with `RMM_ALLOW_UNAPPROVED_JOBS`, so a Cloud tenant could not. That
  variable now only sets the value a new instance starts with; once the setting
  is saved, the saved value wins. `PUT /api/config` takes
  `jobs.allow_unapproved`, and `GET /api/config` returns it (also still as
  `server.allow_unapproved_jobs`).
- Skipping approval now needs `settings.manage` as well as `jobs.manage`, the
  people the console already offered the option to. Before, with the variable
  on, the API accepted `require_approval:false` from anyone with `jobs.manage`.
  Bulk deployments and everything the AI or MCP proposes still always wait for
  approval.

### Fixed

- A device's **Remote** menu no longer labels native remote access as
  beta.
- A device's **Run script** editor opens empty, with the sample shown only as
  a placeholder, so a new script no longer starts with deleting the sample. A
  **Clear** button empties the script and the description and puts the shell
  back to the device's default, after loading a library script too.
- Korean, Malay and Russian: the run-script form and the bulk deployment
  subtitle were machine-translated with the wrong sense of "job" (employment),
  "library" (a public library) and "dry run"; they now read correctly.

## [0.9.1] - 2026-11-03

### Added

- **Mass deployment tokens.** An install token can now enrol up to 10,000
  computers and stay valid for up to 90 days, chosen in the console under
  **Enroll a new agent ▸ Many computers**. Each site lists its active tokens,
  with uses and expiry, and any of them can be revoked. `GET` and
  `DELETE /api/enroll-tokens` back the list and the revocation. Each device
  records the token that admitted it (`enroll_token_id`), and every enrolment
  is audited as `device.enrolled`.

### Changed

- Install tokens are stored as SHA-256 hashes; migration 023 hashes the ones
  already issued. The API now refuses `uses` above 10,000 and `ttl_hours` above
  2160, and a token without `ttl_hours` lasts 24 hours instead of never
  expiring. Existing tokens are brought within those bounds.
- The installers refuse to install over an agent enrolled with another console
  and say how to remove it, instead of rolling back without a reason. When the
  agent does not connect, they print its last log lines, and a failed enrolment
  says that the token may be used up or expired. A reinstall that kept an
  enrolment the console no longer knows points to the identity reset.

### Fixed

- `/uninstall.sh`, the removal command in the docs, answered with the console's
  web page, so `curl | sudo bash` ran HTML. It is now served like `/install.sh`.

## [0.9.0] - 2026-10-28

### Added

- **Support link for self-hosted consoles.** With an OpenRMM support key from
  the portal (Settings ▸ Support), a self-hosted console reports every 6 hours
  how many devices it manages, its version and a random console id. Nothing else
  is sent, and nothing at all without a key. The key is checked with the portal
  before it is kept, stored encrypted, and never shown back. The plan never
  limits the console: administrators see the plan, the usage, and a banner when
  the fleet outgrows it. `RMM_SUPPORT_ENDPOINT` points the reports at another
  portal. See docs/22-selfhost-support.md.

### Security

- **Agent: patch identifiers are checked before any package manager runs.**
  The server only sends identifiers the agent itself reported and an operator
  approved; the agent now also refuses any that could act as an option or a
  script fragment (a KB number or update GUID on Windows, a package name on
  Linux, a label not starting with "-" on macOS), and reports them as failed.

- Update the build-only `postcss-selector-parser` dependency to 6.1.5 for
  GHSA-rj75-hqrm-r3gf. The parser processes the project's trusted stylesheets
  during the console build; it is not shipped in the browser bundle.

### Tests

- The agent's connection session, message dispatch, job cancellation, patch
  scan parsing and inventory helpers are covered (cmd/agent 36% → 53%).
- CI measures coverage with the database tests in, for every package, and
  shows it per package in the job summary (Database migrations workflow).

## [0.8.0] - 2026-10-26

### Added

- **Device limit for OpenRMM Cloud consoles.** A console whose identity
  provider names an entitlement endpoint (`openrmm_entitlement_endpoint` in its
  discovery document — the OpenRMM Cloud portal) asks it every 15 minutes how
  many devices its plan covers, reporting how many it holds. Enrolments past the
  limit are refused in the same transaction that would create the agent, without
  spending a use of the enrollment token, and the installer prints why. Devices
  already enrolled keep working. Administrators see the count against the plan,
  a banner from 80% with a link to increase the plan, and an alert at 80% and at
  the limit. The last answer is kept in the database, so a portal outage neither
  lifts nor tightens the limit. Self-hosted consoles have no limit.

## [0.7.3] - 2026-10-25

### Added

- Russian, Korean and Malay console translations, including browser-language
  detection and a persistent language choice. Russian counts use the appropriate
  one, few, many and fractional plural forms. The new translations await review
  by native speakers.

## [0.7.2] - 2026-10-24

### Security

- **A managed console's owner can no longer step around single sign-on before
  first using it.** An account only became single sign-on only once its first
  single sign-on linked it. Until then it kept a password sign-in and "Forgot
  password", which no provider second factor guards: the first OpenRMM Cloud
  customer set a password through "Forgot password" and signed in without the
  portal or its two-factor authentication.
  - An account can now be marked single sign-on only before its first sign-in
    (`PUT /api/users/{id}/sso`, `users.manage`, audited as `user.sso_required`;
    migration 022). A marked account is treated exactly like a linked one:
    password sign-in is refused with `sso_required` and password reset sends
    nothing, and marking ends the account's sessions. OpenRMM Cloud's
    provisioning marks the owner's account as soon as it creates it.
    `RMM_OIDC_ENABLED=false` is still the break-glass.
  - The login screen asks who, then how: `POST /api/auth/method` answers `sso`
    for an account that signs in through single sign-on, and the screen sends
    it to the provider by itself. Everyone else, an unknown name included, gets
    the password field. The separate button stays by default, for a local
    account's first single sign-on; `RMM_OIDC_SHOW_BUTTON=false` hides it (Cloud
    consoles), and automatic accounts always show it.

## [0.7.1] - 2026-10-24

### Fixed

- **Guest access to a Mac no longer loops.** Every remote session on a Mac
  went through one LaunchAgent job, restarted for each new session, which
  killed the session already running. A guest's session therefore ended the
  technician's session it depends on, which ended the guest's, and the two
  kept replacing each other; two technicians on one Mac did the same. Each
  session now runs as a launchd job of its own, and jobs of ended sessions are
  removed when the next one starts. Privacy grants are unaffected.

## [0.7.0] - 2026-10-24

### Security

- **`rmm-sign` no longer prints the private keys.** The `-key` and `-key-p256`
  flags took their defaults from `RMM_SIGNING_KEY` and `RMM_SIGNING_KEY_P256`,
  and the flag package prints defaults in `-h` and in every usage error. With
  a key loaded for signing, a mistyped flag put it on the terminal or in a
  build log. The keys are now read from the environment after parsing, only by
  the operation that signs; a test runs help, bad flags and bad keys with
  stand-in keys in the environment and fails if one shows up.
- **The installer and the uninstaller no longer run a planted `rmm-agent` or
  planted tools as root.** On a Mac, `/usr/local/bin` usually belongs to the
  account that owns Homebrew, and `sudo` keeps the caller's PATH, which puts
  it first.
  - `install.sh` ran `/usr/local/bin/rmm-agent -print-version` whenever no agent
    was at the new location, even on a fresh install. It now treats that file
    as an install to migrate only when the LaunchDaemon in
    `/Library/LaunchDaemons` runs it, and otherwise leaves it alone.
  - `uninstall.sh` ran `-action stop` and `-action uninstall` on both agent
    locations. It now stops the service with `launchctl` or `systemctl` and
    never runs the agent.
  - `uninstall.sh` takes its tools only from the system's directories, as
    `install.sh` now does.
  - Found by an independent review; no exploitation is known.

- **Built with Go 1.26.10.** Server, agents, the remote sidecar on Linux and
  Windows, and the images move from Go 1.26.9. It distrusts compromised
  intermediate certificates in `crypto/x509` (GO-2026-6809), which govulncheck
  traced to the alert-mail client's TLS connection to its SMTP relay.
- **`github.com/go-jose/go-jose/v4` 4.1.6** (GHSA-mgcc-cww5-fp2q). The single
  sign-on verifier reads the provider's signing keys through it, and it now
  refuses RSA keys larger than 4096 bits.

### Fixed

- **Agents install on a stock macOS and on Linux with OpenSSL 1.1.**
  `install.sh` checked the Ed25519 signatures with `openssl pkeyutl -rawin`,
  which only OpenSSL 3 has, so a production install was refused on every Mac
  without Homebrew's OpenSSL (macOS ships LibreSSL) and on Ubuntu 20.04 and
  RHEL 8. CI never saw it, because its macOS job installs OpenSSL 3 first.
  - Each release now signs `SHA256SUMS` a second time with ECDSA P-256
    (`SHA256SUMS.p256.sig`), which any `openssl dgst -verify` can check.
  - Without OpenSSL 3, `install.sh` checks that signature with the key in the
    new `--manifest-public-key` flag, then the agent's SHA-256 in the manifest.
    The agent, now proven to be the published one, then checks its own Ed25519
    signature under the pinned update key (`-verify-own-signature`).
  - `install.sh` now takes its tools only from the system's directories
    (`/usr/sbin:/usr/bin:/sbin:/bin`). `sudo` on macOS keeps the caller's
    PATH, where Homebrew's directories, owned by an ordinary account, usually
    come first, so root could run an `openssl` or `curl` planted there. As a
    result every Mac installs through the P-256 signature, Homebrew's OpenSSL 3
    included: **a server that enrols Macs needs `RMM_MANIFEST_PUBLIC_KEY`**,
    which deploy/QUICKSTART.md gives for the published release.
  - The server publishes `RMM_MANIFEST_PUBLIC_KEY` and the console adds the
    flag to the Linux and macOS install commands. Updates are unchanged: the
    agent still pins only the Ed25519 keys and checks every update in Go.
  - CI now runs signed installs on macOS with the system's LibreSSL and
    `/bin/bash`, and on Linux with a stand-in for OpenSSL 1.1.
  - Releases need a new key pair, `RMM_SIGNING_KEY_P256` and
    `RMM_MANIFEST_PUBLIC_KEY` (docs/18-update-signing-runbook.md).
- **macOS: the remote module now appears in Privacy & Security ▸
  Accessibility.** It asked through `CGRequestPostEventAccess`. On macOS 15.8
  that puts a consent sheet on screen, but the app never shows up in the list
  the sheet sends the person to, so it had to be added by hand. It now asks
  through `AXIsProcessTrustedWithOptions`, which adds it to the list. Either
  grant enables mouse and keyboard. Sidecar 0.17.2.
- **WAL archiving works under `deploy/docker-compose.prod.yml`.** The
  `rmm_pgwal` volume was created by Docker as root, and postgres runs as uid
  70, so `archive_command` failed on every segment with `Permission denied`.
  Nothing was archived, so point-in-time recovery had nothing to replay, and
  PostgreSQL kept every unarchived segment in `pg_wal`, which grew until the
  disk filled. A one-shot `postgres-wal-init` service now hands the volume to
  postgres before it starts. It runs as root with only `CHOWN`, no network and
  a read-only filesystem. On an existing install, the next `up -d` fixes the
  volume, and postgres then archives the backlog from `pg_wal` and frees it.
  Each segment is copied to the archive before a checkpoint frees it in
  `pg_wal`, so on a nearly full disk make room first. `ship-wal.sh` prunes
  the archive as before. CI now checks that segments
  reach the archive and none fails. Self-hosted Compose installs only;
  OpenRMM Cloud does not use this file.
- **The restore helpers run the stack's pinned postgres.** `restore-pitr.sh`,
  `standby-bootstrap.sh` and `drill-restore.sh` looked up the postgres image
  with a pattern that never matched `docker compose config`, or did not look
  it up at all, so they pulled an unpinned `postgres:16-alpine`. They now take
  the image Compose resolves, digest included, and stop if it cannot be
  resolved.
- **Notices at the top of a remote session are readable again.** Their
  background used an opacity on a palette colour, which Tailwind leaves out
  when the colour is a CSS variable. They were see-through over the black
  viewer, and with the light theme their dark text disappeared in the black
  band of *Fit to window*. They now have a solid background.

### Added

- **Guest access to a remote session.** A technician can invite someone without
  an account to see a device's screen, or control it, for 15 minutes to 24
  hours (Device ▸ Remote ▸ Share access…). The invitation is a link and a
  six-digit code sent separately; the first correct code burns the link, and
  five wrong ones revoke it. By default a guest who closed the page may use the
  same link and code again until the invitation expires; each time issues a new
  credential, ends the previous one and waits for the technician again. "Allow
  only one use" makes the link single-use. The guest then waits until the technician who
  invited them accepts them from the top of their own open session on the
  device, and leaves when that session ends. The guest gets a session of their
  own, and the relay filters every frame of it: screen and monitor choice, plus
  mouse and keyboard in control mode, and never files, clipboard or the
  shortcuts. The technician, the guests and the person at the machine share one
  chat: the server carries lines between the technician's session and the
  guests'. Sidecar 0.18 opens no second chat window for a guest's session, and
  shows a guest's lines under their name in a colour of their own. Off
  by default (Settings ▸ Remote access ▸ Guest access); the new
  `devices.remote.share` permission is held only by the administrator role
  until a custom role opts in. Migrations 020 and 021 add `remote_shares`. See
  docs/08-remote-access.md.
- **The chat names the person at the machine by their account** (sidecar
  0.18): in the device's chat window instead of "You", and in the console
  instead of the machine's name.
- **Self-hosting from the published images.** `deploy/docker-compose.images.yml`
  runs the release images from `ghcr.io/openrmm-project`, pinned by version and
  digest, on top of the production Compose file. It fills the agents door's
  `/dl` from the `openrmm-artifacts` image, whose agents are signed with the
  release key. `deploy/docker-compose.caddy.yml` and `deploy/Caddyfile` add
  Caddy as an optional TLS edge with Let's Encrypt certificates, with
  source-range limits for the console and MCP. `deploy/QUICKSTART.md` walks
  through it. CI brings the stack up from the published images on every
  deployment change and checks all three doors, down to a first-admin bootstrap.
- **docs.openrmm.io.** The guides in `docs/`, the self-hosting and production
  guides, `SECURITY.md`, `CONTRIBUTING.md` and this changelog are published as
  a documentation site with search, a sidebar by topic, and an edit link to
  each page's source file. The files stay the source. `website/` holds only
  the site's configuration and the script that copies the files in. A merge
  to `main` that touches a guide republishes the site. A pull request builds it
  and fails on a broken link.

### Dependencies

- `github.com/go-chi/chi/v5` 5.5.0.

## [0.6.2] - 2026-10-15

### Added

- **Checks and Tasks tabs on a device.** The device drawer had no way to see
  what monitors or runs on the machine: the Checks and Scheduled tasks screens
  list definitions, and a policy check shows its policy rather than the devices
  it reaches. Two tabs next to Jobs now list the enabled checks and tasks that
  apply to the device — assigned to it or inherited from a policy on its
  department, site or client, the set the scheduler runs — with each check's
  state on this machine and each task's last run here. Backed by
  `GET /api/devices/{id}/checks` and `/tasks` (`checks.view` / `tasks.view`,
  scoped like every device route).
- **Assign a policy to a department from the console.** The API and the
  scheduler always accepted a department (`scope_type: group`), but the policy
  drawer offered clients, sites and devices only, and listed a department
  assignment made through the API by its bare id. The picker now has a
  Departments group, and a department reads as its name with its site — two
  sites may each have a "Finance".

### Changed

- **The Email settings tab says it is for alerts.** It configures only the
  alert-mail relay — password resets are the operator's — but its headings
  ("Email", "Mail server", "Sender & credentials") read like the instance's
  mail settings. It is now *Alert email*, with *Alert mail server*, *Alert
  sender and SMTP login* and *Test an alert*, in all six languages.

### Fixed

- **The assistant can propose disk and CPU checks.** `propose_check` offered the
  types `disk_space` and `cpu_load`, but the server accepts only `diskspace` and
  `cpuload`, so every disk or CPU check the AI or an MCP client proposed was
  refused as an unsupported type. The tool now offers the server's names, still
  accepts the old ones, and a test fails if it offers a type the server refuses.
- **Settings ▸ Configuration shows the real server version.** It read "0.2.1"
  on every release since that number was typed into the handler. The version is
  now stamped into the binary at build time (`-X main.version`): the image
  workflow passes the tag's version as the Dockerfile's `VERSION` build arg,
  `make server` uses `VERSION`, and an unstamped build says `dev`.
  `rmm-server -version` prints it.
- **One screen failing no longer blanks the console.** A screen that threw
  while rendering unmounted the whole application, leaving a white page and no
  navigation. Each screen, and each Settings tab, now fails on its own with a
  message and a Retry, and the rest of the console keeps working.
- **The assistant can hand over the complete inventory.** `inventory_report`
  told the model to call `export_inventory` for the full data, and the server
  could run it, but the tool was never declared in the catalog — so neither the
  chat nor an MCP client could call it, and a large report ended in a tool the
  model did not have. It is now offered to every caller with `reports.view`, and a
  test fails if `Execute` handles a tool the catalog does not declare.

### Dependencies

- `golang.org/x/crypto` 0.58.0, `golang.org/x/sys` 0.49.0, `golang.org/x/text`
  0.43.0 and `github.com/go-chi/httprate` 0.16.1.
- The macOS remote module is the 0.6.1 build, unchanged (sidecar 0.17.1): its
  source did not change, and keeping the same signed bundle keeps the Screen
  Recording and Accessibility grants on every Mac.

## [0.6.1] - 2026-10-13

### Security

- **Built with Go 1.26.9.** Server, agents, the remote sidecar on Linux and
  Windows, and the images move from Go 1.26.6, clearing eleven
  standard-library advisories reported by govulncheck (net/http, net/textproto,
  crypto/tls, html/template). None was found reachable from outside — the
  server speaks plain HTTP/1.1 behind its proxy — but every binary carried them.
- **A single sign-on link only signs in the browser that started it.** The
  provider callback used to hand the console a bearer token in the address
  fragment, so a copied or phished callback link signed in whoever opened it.
  It now carries a single-use code, valid 60 seconds, that is exchanged only by
  the browser holding the HttpOnly binding cookie set when sign-in started
  (migration 019). Deploy the API and the console together.
- **Standard users on a Windows endpoint can no longer read the agent's
  token.** The installer gave `BUILTIN\Users` read access to
  `C:\ProgramData\rmm-agent`, and `state.json` — the agent's bearer token — and
  the result outboxes inherited it, so any local user could impersonate the
  device to the server. The directory now grants SYSTEM and Administrators
  only. The agent re-applies that ACL on every start, so endpoints that update
  themselves are repaired without running the installer again.
- **A custom role with `users.manage` can no longer act on stronger accounts.**
  An unscoped caller skipped the permission comparison entirely and could change
  an administrator's email, reset their second factor and take the account
  over. Nobody manages an account that holds a permission they lack. Requesting
  another user's email confirmation now goes through the same check.
- **Single sign-on no longer claims a local account through a fallback claim.**
  When the configured username claim was missing, the username came from
  `preferred_username` or `sub`, which a user may choose at the provider, and a
  match adopted the local account of that name — `admin` included. A fallback
  username can still name a new account, never an existing one.
- **A two-factor code works once.** A code was valid for its whole ~90-second
  window, so one seen over a shoulder or relayed by a phishing page signed in
  again. The last accepted time step is stored per user (migration 018).
- **Approve and reject racing on one job have a single winner.** Both used to
  succeed, leaving the job recorded as rejected and sent to the device anyway.
- **CSV exports neutralise spreadsheet formulas** in cells that endpoints
  report (hostnames, software names), which otherwise ran when a technician
  opened the export in Excel.
- **The production compose takes the client address from the edge only.**
  nginx recorded the edge's address for every client, so a few failed sign-ins
  anywhere locked everyone out and `RMM_MCP_ALLOWED_IPS` saw only the edge. It
  now trusts `X-Forwarded-For` from the pinned edge network (`EDGE_SUBNET`) or
  `OPENRMM_TRUSTED_PROXY`. Pinning the network recreates it: run
  `docker compose down` before `up -d` when upgrading.

### Fixed

- **Alert mail is delivered again.** Monitoring alerts queued no mail since
  0.6.0: the recipient query returned three columns and read two.
- **A job runs at most once on the device.** The server re-sends a job still
  marked sent on every reconnect; the agent now recognises one it already ran
  or is running, and a job interrupted by an agent restart is reported as
  failed instead of being repeated.
- **Two-factor QR codes scan in every authenticator.** The console drew them
  without a quiet zone, and some apps (Aegis among them) could not read them;
  the QR library was replaced as well.

## [0.6.0] - 2026-09-29

### Security

- **Revoking an MCP application now kills its tokens at once.** OAuth tokens
  carried no link to their application, so removing one would have left its
  tokens working until they expired — and there was no way to remove one at
  all. Revocation deletes the application's tokens, codes and SSO grants in one
  transaction, and authentication joins the application, so a token of a
  removed or unapproved application stops working immediately.
- **The consent page warns about unknown applications.** Anyone can register an
  application under any name; when it returns to a host that is neither a
  known MCP client nor on the administrator's list, the page says so before the
  user authorizes it.

- **The MCP OAuth consent page can no longer be framed** (`X-Frame-Options:
  DENY`, `frame-ancestors 'none'`), so its Authorize button cannot be hidden
  under another page and clicked by deception. It also names the host the
  client redirects to.

- **Accounts linked to single sign-on have no password path while SSO is on.**
  Password reset worked for them — by design — so whoever could read the
  mailbox could set a password and sign in around the provider's MFA,
  conditional access and offboarding. With `RMM_OIDC_ENABLED=true`, a linked
  account is now refused password sign-in (console and MCP OAuth form) with
  `sso_required`, gets no reset mail, and cannot redeem a link issued earlier.
  `RMM_OIDC_ENABLED=false` is the break-glass. Keep a local admin that is never
  used to sign in through the provider: the first SSO sign-in links it.
- **Reset mail is throttled per account** (one per five minutes, five a day).
  The per-IP limit alone let anyone flood one mailbox from many addresses
  through the operator's relay. Extra requests get the same 202 and send nothing.
- **The console's alerts relay must be a public address.** The server dialled
  whatever a settings administrator typed and showed back the answer, a way to
  probe its own network. Private, loopback, link-local and reserved addresses
  are refused on save and on the address actually dialled;
  `RMM_SMTP_ALERTS_ALLOW_PRIVATE=true` allows an internal relay.

- **Alert mail no longer rides the account (password-reset) transport.** With
  no alerts server of its own, the alerts profile used the account relay — and
  honoured a sender of the tenant's choosing. On a hosted instance that relay
  signs for the operator's domain, so any tenant administrator could set
  `billing@<operator domain>` and mail anyone as the operator. Alerts now leave
  only through a server set in Settings ▸ Email: with none, alert mail is off
  and nothing is queued; a sender or login without a host is refused on save
  (`alerts_need_own_server`); a sender stored that way before is ignored. The
  account transport's test button now mails only the caller's own address.
  **Upgrading:** an instance that relied on alerts sharing the account relay
  must enter that server in Settings ▸ Email, or alert mail stops.

- **The console's sign-in no longer accepts a pasted token.** Its "API token"
  tab took `RMM_ADMIN_TOKEN` or any API token, skipping the second factor and
  the SSO policy, recording the work as `admin` rather than as a person, and
  turning a leaked automation token into a console login. People now sign in
  with a password (and second factor) or SSO; tokens remain for the API and
  automation, which accept them exactly as before.

- **The first admin needs the operator's admin token.** `POST
  /api/auth/bootstrap` now requires `Authorization: Bearer $RMM_ADMIN_TOKEN`.
  Before, an empty instance belonged to whoever called it first — and a hosted
  instance is reachable before its owner knows the URL (Certificate
  Transparency logs, the load balancer answering by Host header). Scripts that
  created the first user anonymously must add the header.

### Fixed

- **The dashboard counted only what it had downloaded.** "Awaiting approval"
  and "Recent failures" were counted over the latest 100 jobs, so a job
  waiting longer than that dropped out of the count, and "recent" had no
  window. The console also downloaded every device and those jobs, with
  their scripts and output, every few seconds just to count them. A new
  `GET /api/dashboard` counts in the database over what the caller may see
  — every waiting job, failures in the last 24 hours — and lists the newest
  waiting jobs without their content.
- **The dashboard's recent activity listed 200 entries.** It asked for 8 in a
  way the API client ignored; it now shows the latest 8, and the client
  refuses a malformed filter instead of dropping it.
- **Ten audit actions showed as raw identifiers in the console** (two-factor
  changes, reboot requests, remote sessions moved between tabs, MCP
  application approvals and revocations). They now read in every language,
  and a test ties every action the server records to a label.

- **A rejected password no longer burns the reset link.** The confirm step
  redeemed the token before checking the password, then said "the link is still
  valid, try again" — it was not. The password is now checked first.
- **Screens now see the server's error codes**, so "alert mail needs your own
  server" and "this account signs in with single sign-on" appear translated
  instead of as the server's English sentence.

- **Enrollment commands from the console work on HTTPS servers.** The install
  commands the console shows had no `--update-public-key` / `-UpdatePublicKey`,
  and both installers refuse a production install without one, so every
  enrollment copied from the console failed. The server now reads
  `RMM_UPDATE_PUBLIC_KEY` (base64; comma-separated during a rotation), refuses
  to start on a malformed one, and publishes it in `/api/config`; the console
  adds it to both commands and warns when an HTTPS server has none.
  `docker-compose.prod.yml` now requires it.

- **A root service no longer runs from a directory another account can own.**
  On Windows a standard user may create folders under `C:\ProgramData` and owns
  what they create, so pre-creating `C:\ProgramData\rmm-agent` left the
  directory of a SYSTEM service — and of the script an administrator runs to
  uninstall it — under their control. The installer now breaks ACL inheritance
  and writes the entries explicitly (SYSTEM and Administrators full control,
  Users read and execute), on every run, which also repairs endpoints installed
  earlier. On macOS the agent moved to `/usr/local/libexec/openrmm/`, because
  Homebrew gives `/usr/local` to the logged-in administrator; existing installs
  are migrated on the next run and the installer refuses a target directory that
  is not root-owned. The update signature is checked at download and says
  nothing about a binary swapped afterwards, which is what these directories
  allowed. The macOS remote-desktop bundle's parent directory is taken over the
  same way: it lives under `/Library/Application Support`, which is
  group-writable by administrators, and the bundle holds Screen Recording and
  Accessibility.

- **Linux and macOS can be uninstalled.** `deploy/public/uninstall.sh` (served at
  `/uninstall.sh`) stops and removes the service, the binaries, the enrolment
  state and, on macOS, the remote-desktop bundle, its LaunchAgent and the privacy
  grants. `-action uninstall` only ever removed the service definition, so a
  decommissioned endpoint kept credentials that still authenticated to the
  server. `--keep-state` preserves the enrolment. Removal is local and revokes
  nothing: the device still has to be deleted in the console.

- **macOS remote access stopped claiming a permission it did not have.** A
  privacy grant includes the bundle's code identity: after an ad-hoc-signed
  sidecar update the Privacy panes could still list OpenRMM as allowed while
  macOS denied capture and input to the new build. The archive now carries the
  sealed designated requirement when a persistent signing identity is used. The
  agent keeps grants only when that marker matches and otherwise clears the stale
  rows after a successful replacement, so System Settings can ask for the new
  build instead of showing a switch that no longer authorizes it.

- **macOS remote keyboard shortcuts use the endpoint's conventions.** Control is
  translated to Command for a Mac endpoint, so Ctrl+C from a Windows or Linux
  technician reaches the Mac as ⌘C. Paste releases locally-held modifiers,
  writes the Mac pasteboard synchronously and queues ⌘V with the rest of the
  input stream. The Force Quit button (the Mac equivalent of Ctrl+Alt+Delete)
  continues to send ⌘⌥Esc and reports stale Accessibility grants explicitly.
  Permission requests now run on AppKit's main thread, and a host-side alert
  links directly to Screen Recording and Accessibility when macOS suppresses
  its own consent sheet. The Force Quit button can retry after Accessibility is
  granted during an open session instead of staying disabled until reconnect.

- **The macOS sidecar's bundle identifier is `io.openrmm.remote`.** Reverse-DNS
  should name a domain the project controls, and `com.openrmm.remote` did not.
  Endpoints installed under the old name are migrated: the old LaunchAgent is
  booted out, its plist removed and its privacy rows reset. The agent also
  rewrites its LaunchAgent plist whenever it drifts, because agents update
  themselves and installers do not re-run. Sidecar 0.13.1.

- **A refused or failed macOS sidecar update no longer takes remote access with
  it.** When an update cannot be installed and a working module is present, the
  session uses the installed one and the update is retried later.

- **The Windows enrollment command had to be scrolled to be read.** It is a
  single line carrying the server URL and the token, and the code block scrolls
  long lines sideways rather than wrapping them — right for a script, wrong for a
  command an operator has to check before pasting it into an elevated PowerShell.
  The block now soft-wraps where it is used for install commands; what the Copy
  button puts on the clipboard is unchanged, because it copies the command rather
  than the rendering.

- **One remote desktop session per operator per device.** The same operator
  could open the same device's desktop in several tabs, each fighting the others
  for mouse and keyboard while the endpoint captured the screen once per tab.
  The server now refuses the second one (409 `remote_session_active`, and close
  code 4409 at the relay, so simultaneous tabs cannot both get in); the console
  offers **Continue here**, which moves the session and tells the old tab
  instead of letting it reconnect and take it back (4410, audited as
  `remote.replace`). Other operators on the same device, the same operator on
  other devices, and terminal or file-transfer sessions are unaffected.

- **The console smoke test no longer depends on the machine's language.**
  Headless Chrome took the language from the environment, so on a non-English
  machine every English assertion failed.

- **The OpenRMM logo shows on Windows and Linux.** The executables carried no
  icon, so Explorer, Task Manager and Programs and Features (whose entry points
  at the agent's icon) all showed Windows' blank one, and the chat window a host
  user sees had none either. `rmm-agent.exe` and `rmm-remote.exe` now embed the
  logo (`rsrc_windows_*.syso`), the Windows chat window uses it, and the Linux
  chat window sets `_NET_WM_ICON` from icons built into the sidecar.
  `make icons` regenerates all of them from the logo.

- **A leftover Windows service no longer blocks installing the agent.** An
  `rmm-agent` service whose program was gone — left by `sc.exe delete` while the
  Services console held it open — made every later `install.ps1` stop with
  "Service exists but its executable is missing", after a misleading "rolling
  back". The installer now removes an orphan only when it points at the expected
  agent path, refuses a service from another folder, and deletes a service
  created by a failed fresh install instead of leaving another orphan.

### Added

- **Alerts through the operator's shared service, to confirmed addresses
  only.** A hosted operator can deliver alert mail for instances that set no
  relay of their own (`RMM_ALERTS_SMTP_*`), with a fixed sender the console
  cannot change. Because a tenant administrator types the recipients in, an
  address receives nothing through the service until its owner confirms it by
  a single-use link (48 h; a changed address needs a new confirmation;
  throttled per address and per instance). Each instance also has an hourly
  budget (`RMM_ALERTS_HOURLY_LIMIT`), and every alert carries a footer naming
  the instance it came from. The console shows confirmation status on the
  users screen and in each user's notification settings, with a way to send
  the link again, and the email screen shows the shared service when the
  instance has no relay of its own. Migration `017_email_verification`.

- **MCP applications screen.** Settings ▸ API tokens lists every registered
  MCP application (hosts it returns to, status, active tokens, last use) with
  Approve and Revoke, and sets the policy: any application, or only those on
  allowed hosts, and optionally approval for new ones. The default stays open,
  without approval. New migration `016_oauth_app_controls`. Registrations,
  consent refused for lack of `mcp.use`, and rejected SSO grants (with the
  reason: replayed, carried to another client, expired) are audited;
  refusals before sign-in go to the server log.

- **Single sign-on on the MCP OAuth consent page.** Accounts linked to SSO
  have no password path while SSO is on, so they could not authorize MCP
  clients. The consent page now offers the provider: the sign-in goes through
  it with the same MFA and account rules as the console, and comes back with a
  five-minute, single-use grant bound to that client, redirect URI and PKCE
  challenge. New migration `015_oauth_sso`. Consent is now refused, with a
  message, to a role without `mcp.use` (either sign-in path) instead of issuing
  a token `/mcp` would refuse. The server warns at startup when SSO requires no
  MFA from the provider, since SSO accounts skip the console's own 2FA.

- **OIDC authentication-context policy.** `RMM_OIDC_ACR_VALUES` requests and
  validates acceptable signed `acr` values; `RMM_OIDC_REQUIRED_AMR` requires
  every configured authentication method before SSO account resolution. Includes
  downgrade/recovery-code tests and optional OIDC interoperability tests.
  Existing local sign-in and role assignment are unchanged.
  First-time linking of an email-shaped username now also requires the provider's
  matching, signed `email_verified=true` claim.

- **Security toolchain patch level.** Local builds, CI, releases and production
  images now converge on Go 1.26.6, including its standard-library security fixes.

- **An agent can enrol straight into a department.** The enrolment token has
  always carried where the agent lands — `enroll_tokens.site_id` is read at
  registration and written to the agent — but departments were never part of it,
  so every machine arrived at the site and someone moved it by hand afterwards.
  The token now carries the department too, and the site detail lets you choose
  it before minting the token.

  The installers are untouched. The command an operator copies does not describe
  the placement, the token does; `install.sh` has always accepted and discarded
  its `--site` argument for that reason.

  A department belongs to exactly one site, and an agent's must be its own
  site's — the rule `SetAgentSite` already applies when a device moves. A token
  naming an inconsistent pair is refused where it is written (migration `010`),
  and enrolment ignores a department outside the site it is placing the agent in,
  so the state that rule prevents cannot be created by either route.

- **A department can be renamed.** It could be created and deleted and nothing
  in between, so fixing a typo meant deleting it — which unfiles every device
  under it — and building it again. `PATCH /api/groups/{id}` moves only the
  label; the devices and the site it belongs to are untouched. Audited as
  `group.rename`.

- **Monitoring and alerts survive the things that used to lose them.** The old
  loop dispatched a check, waited for a result, and raised an alert the moment
  one threshold reading crossed the line. A dropped agent left a check that had
  been sent and would never be answered; a value oscillating around its
  threshold produced an alert per reading; an alert nobody could silence kept
  mailing; and a crash between "picked a notification off the queue" and "sent
  it" lost the message.

  Migration `008` adds the state each of those needs, leaving the existing check
  and alert rows intact.

  **Checks now have a dispatch record.** `check_executions` tracks each one sent
  to an agent with a deadline, and a partial unique index allows only one pending
  execution per (check, agent) — so a slow agent is never sent the same check
  twice. Passing the deadline marks it `timed_out` rather than leaving it pending
  forever, and `rmm_check_timeouts_total` counts it. `check_states` carries the
  per-agent streak, so a decision is made from a run of readings rather than the
  latest one.

  **Alerts stop flapping.** A check declares how many consecutive failures raise
  it (`failure_count`), how many consecutive successes clear it
  (`recovery_count`), a `hysteresis` band a recovering value must clear by, and a
  `cooldown_sec` before the same condition may raise again. The defaults (2, 2,
  2, 300s) turn a value oscillating on the threshold into one alert instead of
  one per reading.

  **An alert is a lifecycle, not a row that appears and disappears.** It carries
  a `condition_key` so the same condition deduplicates into one alert with an
  occurrence count and first/last-seen times, the observed and threshold values
  that raised it, who acknowledged or resolved it and how, and a `version` for
  optimistic concurrency so two operators acting at once cannot silently
  overwrite each other. `alert_events` keeps the timeline. An alert that returns
  after being resolved records what it reopened from.

  **Alerts can be silenced.** `alert_suppressions` holds a `silence` or
  `maintenance` window with a reason and an author, so a known-noisy condition or
  a planned maintenance window stops mailing without anyone deleting the alert or
  disabling the check. The console gained acknowledge, suppress, silence and bulk
  actions, and an alert timeline.

  **Queued mail is leased, not just claimed.** A worker takes a notification with
  a lease token and a 5-minute expiry; a crash mid-send returns the message to the
  queue when the lease lapses instead of losing it, and a `dedupe_key` unique
  index stops the same alert being mailed twice. `rmm_notifications_processing`
  joins the queue gauges.

  **Denormalized scope on the alert** (`agent_hostname`, `site_id`, `client_id`,
  `group_id`) so the alert list can be filtered and paginated by scope without a
  join per row — and so an alert still names its device after the device is gone.

  New endpoints: `GET /api/alerts/{id}`, `GET /api/alerts/{id}/events`,
  `POST /api/alerts/{id}/suppress`, `POST /api/alerts/bulk`,
  `GET|POST /api/alert-suppressions`, `DELETE /api/alert-suppressions/{id}`, and
  `GET /api/checks/{id}/instances`.

  **Retention.** Monitoring history is pruned daily with 90-day defaults, tunable
  per install with `RMM_ALERT_RETENTION_DAYS`, `RMM_CHECK_RESULT_RETENTION_DAYS`
  and `RMM_NOTIFICATION_RETENTION_DAYS`. The purge never age-deletes an active
  alert, a pending check execution, or queued mail — retention trims history, it
  does not drop work still in flight.

  **An observation carries its own identity.** Deduplicating a retried
  observation was inferred: one whose timestamp and content matched the alert's
  current state was read as a repeat and added no occurrence. That cannot tell
  "the same observation delivered twice" from "two distinct observations that
  happen to agree" — and under concurrency the second is real. Twelve
  simultaneous observations of one condition recorded eleven occurrences,
  because two landed in the same microsecond. A caller that can be retried now
  supplies a stable key (the scheduler uses the check state it is applying) and
  the alert remembers the last one applied; a caller that supplies none always
  counts, which is the honest answer when there is nothing to deduplicate
  against.

- **macOS asks for the permissions it needs, and keeps the answers.** The sidecar
  never requested Screen Recording or Accessibility — it only checked them, and
  macOS neither prompts nor lists an app that does not ask, so every Mac needed
  someone to add it by hand. It now requests both, and the viewer explains what
  is missing instead of showing a black screen or a session that ignores clicks.
  The agent preserves privacy grants while the bundle keeps the same sealed code
  identity and clears stale rows when that identity changes. Docs cover what
  signing the sidecar yourself changes for a self-hosted install, and why
  official builds are not self-signed.

- **Paste into a remote session.** The technician's clipboard follows their own
  paste keystroke: the viewer catches the browser's `paste` event, which carries
  the text, so no clipboard-read permission is involved, and the sidecar applies
  the paste shortcut the endpoint's platform uses — ⌘V on macOS, Ctrl+V
  elsewhere. Forwarding a raw Ctrl+V pasted nothing on a Mac. Text only, 256 KB
  cap, and strictly one direction: the endpoint's clipboard is never read back.
  Sidecar 0.14.0.

- **`openrmm-artifacts` image on every release.** The release workflow packages
  the signed files it just published into `ghcr.io/<owner>/openrmm-artifacts`
  (`X.Y.Z`, `X.Y`, `latest`), which Kubernetes tenants serve at `/dl/`.

## [0.5.0] - 2026-08-11

### Changed

- **User row actions moved into a three-dot menu.** Email, Scope, Reset 2FA,
  Disable and Remove sat side by side on every row, so the widest row drove the
  column and **Remove** was one slip away from **Disable**. They are now one
  kebab per user, with the two irreversible actions below a separator, using the
  same `Dropdown`/`MenuItem` the device, site and client rows already use.

### Fixed

- **Windows patch titles preserve accented characters.** The Windows Update
  scanner handed PowerShell's code-page bytes directly to the JSON decoder, so
  localized titles such as `Atualização de Segurança` were stored as
  `Atualiza��o de Seguran�a`. The agent now decodes redirected PowerShell output
  at capture time, before JSON can replace the original bytes irreversibly.
  Existing corrupted titles are refreshed by the next patch scan.

- **Dropdown menus were clipped by the card they opened from.** Every card that
  holds a table sets `overflow-hidden` to keep the corners rounded, and the menu
  was positioned absolutely inside it — so the last row's menu was cut off (150px
  of a 161px menu, in the users table). Menus are now positioned `fixed` against
  their trigger, which no ancestor's overflow can clip, and open upward when the
  trigger sits near the bottom of the window. This affected the device, site and
  client menus too, not just the new one.

- **Disabling a user did nothing, and opening API tokens blanked the console.**
  The "Disable this user?" confirmation was pasted into `APITokensPanel` instead
  of `UsersPanel`. The button set state nobody rendered, so clicking Disable was
  silently inert — no dialog, no request, nothing in the audit log; and the
  panel that did render it referenced three identifiers it does not declare, so
  opening the **API tokens** tab threw `ReferenceError: confirmDisable is not
  defined` and React unmounted the whole console to a white page.

  The build gives each source file its own block scope, so this compiled and
  shipped. A test now walks every screen and fails on any component that reads
  another component's `useState` bindings, which is the general form of the
  mistake rather than this one instance of it.

- **Emptying a user's scope silently granted them the whole fleet.** Unchecking
  the last box while still in "Restricted to…" left the picker showing
  `0 selected`, and saving reported *"Scope updated · full access"* — because a
  restricted selection of nothing serializes to the same empty list as full
  access, and the API cannot tell the two apart. An operator narrowing someone's
  access could widen it to everything by unchecking one box.

  The picker's mode now belongs to the form, which refuses to save
  restricted-but-empty: granting the fleet has to go through the **Full access**
  radio. A failed scope load closes the editor instead of presenting an empty
  selection that saves as full access.

- **A user scoped to a deleted device could never have their scope changed
  again.** `user_scopes.scope_id` is polymorphic — client, site, department or
  device depending on `scope_type` — so no foreign key covered it, and deleting a
  device left the rows naming it behind. The console loads the stored scopes into
  the editor and sends them back on save, so every save for that account failed
  with `scope not found` — including the save that would have removed the stale
  row. The entry could not be seen either: the tree counted it (*"1 selected"*)
  but had no device to draw, so it looked like nothing was selected.

  Migration `006` purges stranded rows and adds triggers on `clients`, `sites`,
  `device_groups` and `agents` so a scope row dies with its target. Triggers
  rather than cleanup in the delete handlers, because deleting a company cascades
  to its sites and departments and a cascade never reaches application code.

  An account left with **no** rows at all is disabled rather than promoted —
  an empty scope set means unrestricted, so deleting the last thing a restricted
  technician could see would otherwise hand them the whole fleet. Deliberately
  granting full access is unaffected; the rule lives in the pruning path only.

- **`scope not found` now names the scope that was not found.** A request carries
  several, and the one that fails is usually a stale reference the console sent
  back without the operator knowing it was there.

### Security

- **Scope changes are audited.** `user.scopes.update` records the actor, the
  target, how many scopes there were before and after, and whether the result is
  full fleet access. Role changes, disables and address changes were all
  audited; the one mutation that could hand over the entire fleet left no trace
  of who did it.

- **Accented characters were destroyed in script output.** `Olá, café!`
  reached the database as `Ol<?>, caf<?>!`. A redirected child on Windows
  writes the system code page, not UTF-8 — Python uses cp1252 on a pt-BR
  install — so each accented byte was invalid UTF-8 on its own, and marshalling
  it replaced the byte with U+FFFD. That substitution is **lossy**: nothing
  downstream could recover the character, and rows already stored stay corrupted.

  Python is now asked for UTF-8 stdio (`PYTHONIOENCODING`, honoured since 2.6 —
  not `-X utf8`, whose Python 3.7 requirement would fail the whole script on an
  older interpreter). Output that still fails the UTF-8 check is decoded from the
  code page the OS reports rather than discarded, which covers cmd, Windows
  PowerShell and anything else that ignores the request.

- **Truncation split characters in half.** The output cap sliced bytes, so a
  limit landing inside a multi-byte character produced an invalid tail — which
  the JSON layer then replaced. This corrupted UTF-8 output from Linux and macOS
  agents too, not only Windows. Truncation is now rune-aware, and the byte-slicing
  helper is gone so the next call site cannot reintroduce it.

- **Run script: the library picker looked like it bound the job to a saved
  script.** It only ever copied the script's body into the editor — nothing
  about the job references the library, and the editor was always free to type
  in — but the picker kept displaying the chosen name afterwards, so an operator
  writing something ad-hoc went looking for a way to deselect it. It now springs
  back to "Start from a saved script…" once the copy is made, and says what it
  does.

- **Auto-update could never complete without signature verification.** With
  `-update-verify off` — what `install.ps1 -LabMode` sets when no update key is
  pinned — the agent downloaded each new build and threw it away. The mode makes
  the signature step return nothing by design, and the next step demanded the
  very proof it had just skipped: *"a verified Ed25519 candidate signature is
  required"*. Every interval, forever, visible only to whoever read the agent's
  own log.

  Signature proofs are now required only when signatures are being verified.
  Under `off` the rollback transaction is recorded with hashes alone, which is
  strictly more than it had before — an agent in that mode already installs
  whatever `/dl/` serves without checking who signed it. `strict` and `warn` are
  untouched, and a transaction *recorded* with signatures is always validated
  with them, so flipping an agent to `off` cannot turn a signed record into an
  unchecked one.

  The Windows and Unix swap paths also renamed the `.sig` sidecars
  unconditionally and failed the whole update when a file the mode guarantees
  will not exist was missing.

### Added

- **A script's category is picked, not retyped.** The field was free text with no
  list behind it, so nothing offered what already existed and one category became
  two that differed by a keystroke — with no way to put them back together short
  of opening every affected script and retyping the name identically.

  Migration `007` gives categories a registry of their own, seeded with the ones
  already in use, so a category can be **named before any script is filed under
  it** — the Categories window has **Add**. `scripts.category` still holds the
  name rather than a foreign key: the table is a catalogue, not the owner of the
  relationship, so a script written straight through the API can still carry a
  name nobody registered and listing unions both.

  The editor's Category field became a picker over that list that can also name a
  new one, and the library gained a category filter.

  `PUT /api/script-categories/{name}` rewrites every script filed under the old
  name, and a **Categories** window lists them for renaming. Renaming onto a name
  already in use **merges** the two — the repair for a category a typo split in
  half — and the console says so before doing it, because afterwards they are not
  separable. Emptying a category returns its scripts to uncategorized and keeps
  the scripts. Both are audited.

- **Policies can be edited.** A policy's name and description were write-once:
  the console could create one and delete it, and nothing in between. Fixing a
  typo in a policy assigned across the fleet meant rebuilding it and losing its
  checks, tasks and assignments on the way. `PUT /api/policies/{id}` and an
  **Edit** button in the policy drawer now rename and re-describe in place;
  everything hanging off the policy is untouched, and the change is audited as
  `policy.update`.

  The create form also gained the **Description** field. The API had accepted one
  since the beginning and the form never sent it, so every policy read "No
  description" permanently — there was no later opportunity to set it.

- **A policy's checks and tasks can be changed from the policy.** The drawer
  listed them as plain rows, with the enabled toggle wired to an empty handler
  and rendered `disabled`, so the only way to change anything a policy contained
  was to leave, find it again on the Checks or Scheduled tasks screen, and edit
  it there. Each row now has **Edit**, tasks can be enabled and disabled in place
  (behind the same confirmation the tasks screen uses), and each tab can add a
  new one with the policy pre-selected as its target.

  The forms are the ones those screens already use, reached through `window`
  because the build gives each source file its own block scope — a second copy
  would have drifted from the first.

- **Users can be disabled instead of deleted.** Deletion cascades — sessions,
  scopes, API tokens, notification subscriptions all go with it — which is right
  for an account created by mistake and wrong for a person who left, where the
  account must stop working while the record of what it did survives.

  Disabling ends live sessions immediately (a disable that leaves an open tab
  working is not a disable), stops API tokens bound to that user, stops alert
  mail, and refuses a password reset — otherwise a way back in. Unbound API
  tokens are unaffected. It records **when** access was withdrawn and re-disabling
  keeps the original timestamp, because that is the value an incident review
  reads. You cannot disable your own account or the built-in admin, the same two
  guards the role and delete paths already carry.

- **Software reports include Manufacturer.** Agents now collect the Windows
  Publisher, Linux package Maintainer/Vendor, or macOS signing identity/source;
  Reports → Software exposes it in the table, search, column picker, CSV, REST,
  and AI inventory output. Existing inventory remains compatible and shows a
  blank value until the next agent inventory refresh.

- **Scripts can be written in Python.** `python` joins bash, sh, powershell and
  cmd everywhere a shell is chosen — the script library, the run-on-device form,
  bulk deployment, scheduled tasks, script checks and the AI tools — and the
  console highlights it as its own language.

  The agent stages the script as an `openrmm-script-*.py` file (mode 0600,
  removed when the run ends, including on timeout or cancel) rather than passing
  it with `-c`: a traceback then names a file and a line instead of `<string>`,
  Windows' ~32k command-line cap stops mattering, and a script full of quotes
  and newlines stops being a quoting problem. The interpreter is resolved at run
  time — `python3`, then `python`, then `py -3` on Windows — with `python3`
  first because on a machine with both, `python` may still be Python 2, under
  which a Python 3 script fails in ways that read like a syntax error in the
  operator's code. A device with no interpreter exits **127** and names what was
  tried, which is deliberately distinguishable from a script that failed.

  Python needs agent **0.4.9 or later**. Older agents answer "unsupported shell"
  only after dispatch, so the server refuses the job up front and names the
  version to install. A bulk deployment naming any outdated device is refused
  whole, listing the devices, rather than creating jobs for part of a selection
  behind an approval granted for all of it.

  The audit trail records which interpreter ran, on the way out
  (`job.propose`, `job.automated`, `job.batch.propose`) and on the way back
  (`job.result`, alongside the exit code) — so "which devices have no Python"
  is answerable from the log alone rather than by joining back to the job row.

- **Alerts can leave through their own SMTP transport.** There used to be one
  mail configuration, so monitoring mail and password resets left the same
  server under the same sender. **Users & Settings → Email** now has a tab per
  transport: the account one carries resets, the alerts one carries
  notifications. Fill in only a From address and alerts go out as `alerts@`
  through the same relay; fill in a host and they move to a separate relay
  entirely. Leave it empty and nothing changes, which is what an upgrade does.

  When the alerts profile names its own host, **nothing is inherited** — the
  account profile's username and password are not carried to a server the
  operator named separately, and an alerts profile with no host stores no
  password at all. If the alerts relay fails, alerts retry there and are never
  rerouted through the account transport: a silent fallback would send mail by a
  path the operator chose not to use, and hide that the relay is broken. Each
  tab's **Send test** exercises its own transport.

### Changed

- **Passwords now require an uppercase letter and a symbol**, alongside the
  existing 12-character minimum. A symbol is anything that is not a letter, a
  digit or a space — defined by exclusion so accented and non-Latin keyboards are
  accepted rather than rejected by an ASCII allowlist.

  The error names the specific failure ("needs an uppercase letter") instead of
  restating the whole policy and leaving the operator to guess which part they
  missed, and the create-user form says what is still missing rather than showing
  a greyed-out button with no explanation — which is what prompted this.

- The agent capability gates share one version comparison
  (`models.AgentVersionAtLeast`), so credential rotation and the Python floor
  cannot drift on what a missing or malformed version means — it means "too
  old", which is the only safe reading of a string the endpoint reports about
  itself.

### Observability

- **The notification outbox is now visible.** `/metrics` gained
  `rmm_notifications_pending`, `rmm_notifications_failed` and
  `rmm_notifications_oldest_pending_seconds`. Alert delivery failing is the
  failure that hides every other failure — it is noticed by not being told about
  anything — and until now nothing exposed it. A healthy outbox drains within a
  worker tick, so alert on the age gauge.
- **The worker speaks when delivery breaks.** The *first* failed send is logged
  with the transport host, attempt number and retry delay, instead of only the
  fifth — which meant ~30 minutes of backoff with nothing in the log. Repeats of
  the same error stay quiet so an outage does not flood it. A transport that
  cannot deliver at all now logs once, with a reason that distinguishes "nothing
  configured" from a half-filled profile (a host with no sender, say) that would
  previously have stopped every alert in complete silence; recovery is logged
  too. Log lines name the relay, which matters now that there are two.

### Tests / CI

- **DB-backed tests in `internal/settings` and `internal/api` were never running
  in CI.** The "Database migrations" workflow is the only job with a Postgres
  service, and both its path filter and its package list named `internal/store`
  alone — so an integration test added anywhere else passed locally and ran
  nowhere. Both now include `internal/settings` and `internal/api`. The
  workflow's own comment warned against an allowlist of test *names* for exactly
  this reason; the package list had the same flaw.
- **The worker's log decisions are now tested, and one was wrong.** `drain` keyed
  its "first failure" line on the message's attempt count, so a single outage —
  which hits every queued message at once — would have logged one line per
  message, the flood the suppression exists to prevent. It is keyed on the error
  instead, and reset after a successful send so a later identical outage still
  speaks. Found by the test, not by review.
- `internal/notify` joined the DB-backed CI job; `drain` went from 0% to 70.8%,
  the package from 25.5% to 45.5%.
- A test pins the console's copy of the default role permissions against the Go
  catalog. That copy had already drifted once — `users.email.manage` was added to
  the backend and not the mirror, hiding the address editor from administrators
  who held the permission.
- The SMTP endpoints gained end-to-end coverage through the real router with
  real session tokens: each route writes its own profile and leaves the other
  untouched, `settings.manage` guards all six, a scoped principal cannot edit
  instance-wide mail config, passwords never appear in a response or an audit
  detail, and `users.email.manage` is genuinely required by the address route.
  Both key assertions were verified by mutation — breaking the route binding and
  removing the permission middleware each make them fail.

### Security

- **A user's email address is now administrator-only to change.** It is where a
  password reset link is delivered, so it is an authentication factor, not a
  contact detail — and it used to be self-service, which meant a user could
  redirect their own reset, and anyone with `users.manage` could redirect
  someone else's and take over an account that had no second factor.

  Setting it now requires the new **`users.email.manage`** permission, granted
  to `admin` and deliberately not implied by `users.manage`, so a delegated user
  manager can still create and scope technicians. `PUT /api/me/notifications` no
  longer accepts an address and rejects an attempt to change one; choosing
  *which* events you receive stays self-service. `POST /api/users` requires the
  permission when an address is supplied.

## [0.4.8] - 2026-07-24

### Changed
- **Windows installer no longer depends on OpenSSL.** `install.ps1` now verifies
  Ed25519 signatures with a small managed verifier embedded in the script and
  compiled in-process via `Add-Type` (SHA-256 uses .NET directly). This removes
  the per-endpoint OpenSSL dependency introduced in 0.4.7 — nothing extra to
  install or keep patched on the fleet — while preserving the security property
  that verification is done by code independent of the untrusted download (the
  agent binary never self-verifies). The `-OpenSslMsiUrl`/`-OpenSslMsiSha256`
  parameters and the OpenSSL auto-provisioning are removed. Linux/macOS keep
  using the system `openssl`, which is always present there.

### Security / Tests
- The embedded verifier is cross-checked against Go's `crypto/ed25519` in CI on
  both PowerShell editions (7 and Windows PowerShell 5.1) — genuine signatures
  must verify, tampered ones (bad signature, message, key, or non-canonical `S`)
  must be rejected (`scripts/test-installer-verifier.ps1`). A fail-closed startup
  self-test using an RFC 8032 vector aborts the install if the verifier ever
  misbehaves.

## [0.4.7] - 2026-07-24

### Changed
- **Windows installer auto-provisions OpenSSL.** `install.ps1` needs OpenSSL 3.x
  for Ed25519 signature verification (a verifier independent of the untrusted
  download — the agent binary must not self-verify). Instead of failing when it
  is absent, the installer now provisions it automatically: it probes `PATH` and
  common locations (including Git for Windows' bundled `openssl`), then tries
  Chocolatey, then winget, then an MSI via `msiexec` (the only path that also
  works under `SYSTEM`). The MSI source prefers, in order, `-OpenSslMsiUrl`, then
  the server's own `<server>/dl/openssl3-win64.msi` (drop an OpenSSL 3 MSI there
  for a durable, same-origin source that works offline/under SYSTEM), then a
  best-effort public URL. `-OpenSslMsiSha256` integrity-checks the download
  (via `Get-FileHash`) before `msiexec` runs.

## [0.4.6] - 2026-07-23

First published signed release. v0.4.5 was tagged but never published: the
release workflow's Intel macOS sidecar job queued on a retiring `macos-13`
runner for ~24h and was cancelled, so the `publish` job never ran and `/dl/`
kept serving unsigned binaries. This release ships the signed artifacts.

### Security / Fixed
- **Zero fixable HIGH/CRITICAL CVEs in the images.** Bumped the Go build image
  to `golang:1.26.5-alpine` (clears 14 stdlib CVEs in the server image) and the
  frontend base to `nginx:1.29-alpine`, and run `apk upgrade --no-cache` in both
  the server and frontend stages to pull Alpine's latest patched packages
  (OpenSSL, libexpat, libpng, c-ares, curl, nghttp2, libxml2 — 37 fixable CVEs,
  2 CRITICAL). Trivy now reports 0 HIGH/CRITICAL on both images.
- **govulncheck clean.** Bumped `golang.org/x/text` 0.38.0 → 0.39.0 to fix
  GO-2026-5970 (infinite loop on invalid input).

### Changed
- **Release pipeline unblocked.** Dropped the Intel (amd64) macOS sidecar from
  the release matrix so `publish` no longer blocks on a retiring `macos-13`
  runner, and added a 30m job timeout. The release ships Linux, Windows and
  mac-arm64 artifacts. **Intel Macs receive no updated native sidecar** until the
  darwin capture path is migrated to ScreenCaptureKit (so amd64 can build on
  `macos-14`) — tracked in docs/19 Phase 2.

## [0.4.5] - 2026-07-21

### Security / Added
- **Rotatable update key set (keyring).** The agent now trusts a *set* of Ed25519
  update keys and accepts an update signed by any of them. This enables staged
  signing-key rotation (pin new alongside old → switch signing → drop old) with
  **no fleet reinstall**. Installers accept several `--update-public-key` values
  and verify the download under any pinned key.
- **Release signing behind a protected GitHub Environment.** The `publish` job now
  declares `environment: release`.

### Added
- **Observability:** `/readyz` readiness probe (DB ping, 503 when down; the prod
  container healthcheck now targets it) and a token-gated `/metrics` endpoint
  (disabled unless `RMM_METRICS_TOKEN` is set) exposing DB-pool, online-agent and
  goroutine gauges — no new dependency.
- **CI container scan:** a blocking `container-scan` job (Trivy) that fails on
  fixable HIGH/CRITICAL CVEs in the server and frontend images.
- **License:** GNU AGPL-3.0 (`LICENSE`), stated in the README and `package.json`.
- **Docs:** signed-update runbook + staged key rotation (`docs/18`), production
  readiness plan (`docs/19`).

### Fixed
- Console showed disconnected devices as **online**: the scheduler sweep now
  reconciles stale `online` rows to `offline` (`MarkAgentOffline`).
- **Blank Audit log** screen: export `ACTION_META` through the global and guard a
  null actor before `startsWith`.
- Release/installers rejected **OpenSSL 4**; accept "OpenSSL 3 or newer" (Ed25519
  works in both). Cleared a shellcheck SC2015 finding in `install.sh`.
- macOS sidecar build under Go 1.25 cgo: wrapped the variadic
  `CGEventCreateScrollWheelEvent` and moved NULL handling for opaque
  CoreGraphics/CoreFoundation types into C shims.
- Intel macOS sidecar: the macOS 15 SDK removed `CGDisplayCreateImage`, so the
  amd64 build is pinned to the `macos-13` runner (the symbol still ships at
  runtime). Long-term fix: migrate the darwin capture path to ScreenCaptureKit.

### Notes
- The reported remote-access / terminal / file-transfer failure was **not a code
  bug**: `/dl/` served unsigned binaries (no `.sig`), so strict-mode agents
  rejected the sidecar download. Publishing signed artifacts to `/dl/` resolves it.
