# 26 — Script Privilege Separation, Sandboxing, and Offline Signing

OpenRMM separates routine script execution from administrative changes across
three layers (RFC #349):

1. **Execution modes (`sandboxed` vs. `elevated`) and OS resource containment** —
   every library script, scheduled task, script check, and job declares whether
   it runs sandboxed or with full service-account privileges, and every run is
   bounded in processes, memory, and lifetime.
2. **OS-native sandboxed worker isolation** — `sandboxed` runs execute inside an
   unprivileged or restricted OS worker with isolated temporary storage,
   sanitized environment, agent state-directory denial, and orphan cleanup on
   exit.
3. **Endpoint-enforced local policy and offline Ed25519 script signing** —
   hardened endpoints can enforce a local `policy.json` (never writable by the
   server) that disables scripts entirely (`read_only`), blocks elevated scripts
   (`sandbox_only`), or requires an offline Ed25519 signature for elevated or
   all library scripts (`signed_elevated_only`, `allow_adhoc_scripts: false`).

## Execution modes

| Mode | Purpose | Default for |
|------|---------|-------------|
| `sandboxed` | Read-only checks, diagnostics, non-administrative automation | All newly created library scripts, tasks, script checks, and ad-hoc jobs |
| `elevated` | Administrative operations requiring `SYSTEM` (Windows) or `root` (Linux / macOS) | Pre-0.15 rows preserved on upgrade; explicit operator choice; high-level admin AI tools (`reboot_device`, `restart_service`, `install_patches`, etc.) |

### Key invariants

- **No silent privilege elevation on upgrade or omission:** migration `052`
  preserves pre-0.15 scripts, tasks, script checks, and script jobs as
  `elevated` so existing automation does not break. New creations omit or set
  `execution_mode: "sandboxed"` by default; running `elevated` is always an
  explicit choice shown prominently during approval and policy activation.
- **Least-privileged composition for tasks:** when a scheduled task references a
  library script, it runs with `LeastPrivileged(task.execution_mode,
  script.execution_mode)` — `elevated` only when both the task and the script
  are `elevated`.
- **AI edit proposals are lower-only:** `propose_script_edit`,
  `propose_task_edit`, and `propose_check_edit` may lower `execution_mode` from
  `elevated` to `sandboxed`, never raise `sandboxed` to `elevated`.
- **Held, not failed, on agents older than `0.15.0`:** an older agent would
  ignore `execution_mode` and run a `sandboxed` script with full rights, so the
  server never sends one. Nothing is refused and nothing fails: the job is
  created (or approved) as usual and stays `pending`, the job carries
  `requires_agent_version` (`"0.15.0"`) while it waits, and the console shows
  "Update the agent to 0.15.0 or later" on the job and on the batch. It is sent
  as soon as the device reports a version that enforces the mode, on the next
  connection, with no action on the job. A downgrade after approval is held the
  same way. This covers single runs, bulk batches (the devices that are up to
  date run, the others wait) and scheduled task runs. `elevated` workloads keep
  running on older agents during rollout. Two cases cannot wait and therefore do
  say no: an autonomous AI run (it runs now or never) is refused with the same
  message, and a sandboxed script check records an `unknown` result with the
  message instead of running.

## Resource containment

Every script run (`sandboxed` and `elevated`) is bounded by the agent:

- **Linux:** per-job cgroup v2 directory under `/sys/fs/cgroup/openrmm-scripts`
  (kernel 5.7 or later, started with `CLONE_INTO_CGROUP`) with `pids.max`
  (default `4096` tasks, a thread counts as one), `memory.max` (default 75% of
  the machine's memory, never below 512 MiB, and none on a smaller machine),
  `memory.oom.group=1` and `memory.swap.max=0`. Overridable per agent with
  `RMM_SCRIPT_MAX_PROCESSES` and `RMM_SCRIPT_MAX_MEMORY_MB` (`0` removes a
  limit; a value that is not a whole number is ignored and logged, so a typo
  never silently removes a protection). When cgroup v2 is unavailable (cgroup
  v1, an older kernel, a read-only `/sys/fs/cgroup` in a container) the agent
  logs once that the limits are not in force and falls back to process-group
  termination, plus `setrlimit` (`RLIMIT_AS` / `RLIMIT_NPROC`) for `sandboxed`
  runs. If cgroup v2 is present and creating a job cgroup fails, `sandboxed`
  fails closed while `elevated` logs a single warning and continues with
  process-group cancellation.
- **Windows:** per-job Windows Job Object with `ActiveProcessLimit` (default
  `1024`), `JobMemoryLimit` (same default and overrides as Linux),
  `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` and, for `sandboxed` runs,
  `JOB_OBJECT_UILIMIT_ALL`. The process is started suspended and resumed only
  once it is in the job. Failures fail closed for `sandboxed` runs.
- **macOS / BSD:** dedicated process group (`setpgid`) plus `RLIMIT_NPROC` in
  the sandboxed worker.
- **Orphan process handling:** `elevated` runs preserve intentional background
  helpers on normal exit (killing the whole tree on timeout, cancellation, or
  agent exit). `sandboxed` runs terminate all remaining processes in the cgroup,
  Job Object, or process group when the script exits.

## OS-native sandboxed worker isolation

### Linux

- Launches via an internal self-exec helper (`rmm-agent -sandbox-exec`) with
  configuration passed over an inherited pipe (never on the command line or
  environment).
- Drops root privileges to an identity of its own for each run: a UID/GID drawn
  at random from `0x70000000`-`0x7FFEFFFF`, a range no account uses, and
  checked against the local user and group databases. No account has to exist.
  Two runs on the same device therefore never share an identity, so one cannot
  read the other's environment (where a job's secret script variables are),
  open its temporary directory or signal it. Supplementary groups are cleared
  and UID/GID `0` is never used.
- `RMM_SANDBOX_USER` names one account instead, shared by every sandboxed run on
  the device. That is a deliberate choice and gives up the isolation between
  concurrent runs. An account that resolves to UID or GID `0`, or to an id above
  `2147483647` (macOS `nobody` is recorded as `-2`), is refused.
- Sets `PR_SET_NO_NEW_PRIVS` so setuid/setgid binaries and file capabilities
  cannot elevate the worker.
- Stages the script and sets `HOME` and `TMPDIR` inside an isolated `0700`
  per-job temporary directory owned by the worker account and removed on exit.
- Sanitizes the environment so agent credentials and internal `RMM_*` variables
  never leak (only declared `OPENRMM_PARAM_*`, approved script variables, and
  built-in `RMM_AGENT_*` / `RMM_CLIENT_*` / `RMM_SITE_*` / `RMM_CHECK_*` reach
  the script).
- Hardens `/etc/rmm-agent` to `0700` (`root:root`) with `0600` state files so
  the unprivileged worker cannot read `state.json` or agent tokens.
- **Opt-in network isolation (`network: "none"`):** creates an empty network
  namespace (`CLONE_NEWNET`, loopback only) when requested by a script check or
  local policy. Fails closed when the agent cannot unshare network namespaces.

### macOS and BSD

- Drops root privileges to a UID/GID of its own for each run, as on Linux (or to
  the one account `RMM_SANDBOX_USER` names), clearing supplementary groups and
  staging work in a per-job `0700` directory.
- Hardens `/etc/rmm-agent` to `0711` on macOS (traverse-only for non-root,
  preserving the per-user remote-desktop session handoff in `remote-sessions/`)
  while keeping `state.json` and outbox files `0600` root-owned.
- Fails closed if `network: "none"` is requested (no Linux network namespaces).

### Windows

- Spawns `sandboxed` scripts with `CreateProcessAsUserW` using a restricted
  token built via `CreateRestrictedToken`:
  - `DISABLE_MAX_PRIVILEGE` strips every privilege from the token.
  - Disables the administrative group SIDs (`BUILTIN\Administrators`,
    Power Users, Backup Operators, Account Operators, Server Operators and
    Enterprise Admins).
  - Sets `SidsToRestrict` to `[Everyone, BUILTIN\Users, Authenticated Users,
    RESTRICTED, <logon SID if present>, <per-job random SID>]` without
    `WRITE_RESTRICTED`, so dual `AccessCheck` denies both reads and writes to
    `SYSTEM`/`Administrators`-only paths such as `C:\ProgramData\rmm-agent`
    while permitting read/execute of system binaries and DLLs.
  - Lowers `TokenIntegrityLevel` to Low Integrity (`S-1-16-4096`) for OS-wide
    No-Write-Up protection.
  - Creates a per-job temporary directory with a protected DACL granting full
    control only to `SYSTEM`, `Administrators`, the agent's own account and the
    per-job random SID, plus a Low Integrity SACL (`S:(ML;OICI;NW;;;LW)`),
    isolating concurrent jobs from one another and wiping the directory on
    exit.
  - Creates that directory under `%ProgramData%\OpenRMM\sandbox`, not under the
    user's or `SYSTEM`'s temporary folder. A restricted token must be granted
    through one of its restricting SIDs as well, and the folders above a profile
    or system temp directory grant nothing to them. .NET lists each of those
    folders to expand a short name such as `RUNNER~1`, so PowerShell failed on
    its first command with "access denied" on its own working directory. The
    base directory grants `BUILTIN\Users` only read and list on itself, and
    each job directory below it keeps its own protected ACL. The agent refuses a
    base directory owned by anyone other than itself, `SYSTEM` or
    `Administrators`.
- **Opt-in PowerShell `ConstrainedLanguageMode` (`constrained_language: true`):**
  the agent puts `$ExecutionContext.SessionState.LanguageMode =
  'ConstrainedLanguage'` in front of the script, so the mode applies from its
  first statement and the script cannot leave it. (The `__PSLockdownPolicy`
  environment variable is not used: Windows PowerShell ignores it unless it is
  set for the whole machine. The name stays reserved so script variables cannot
  set it.) Treat the mode as defence in depth, not as the boundary: a script can
  still start another PowerShell process, which is not constrained. The boundary
  is the restricted token and Low Integrity level above.

## Local endpoint policy (`policy.json`)

An endpoint administrator can place a read-only `policy.json` beside
`state.json` (for example `/etc/rmm-agent/policy.json` on Linux/macOS or
`C:\ProgramData\rmm-agent\policy.json` on Windows), or point the agent at a
specific path via `-policy-file` / `RMM_POLICY_FILE`. Additional trusted script
signing public keys can also be passed via `-script-signing-public-key` /
`RMM_SCRIPT_SIGNING_PUBLIC_KEY`.

```json
{
  "execution_policy": "signed_elevated_only",
  "allow_adhoc_scripts": false,
  "script_signing_public_keys": [
    "<base64-or-hex-32-byte-ed25519-public-key>"
  ],
  "sandbox_network": "none",
  "sandbox_constrained_language": true
}
```

### Policy modes

| `execution_policy` | Built-in queries & checks | `sandboxed` scripts | `elevated` scripts | Interactive terminal |
|--------------------|---------------------------|---------------------|--------------------|----------------------|
| `full` *(default)* | Allowed | Allowed | Allowed | Allowed |
| `sandbox_only` | Allowed | Allowed | **Refused** | **Refused** |
| `signed_elevated_only` | Allowed | Allowed | **Valid Ed25519 signature required** | **Refused** |
| `read_only` | Allowed | **Refused** | **Refused** | **Refused** |

Additional fields:

- `allow_adhoc_scripts` (default `true`): when `false`, ad-hoc scripts, ad-hoc
  script checks, and unsigned library scripts are refused even in `sandboxed`
  mode; only signed library scripts carrying a `script_id` and valid Ed25519
  signature run.
- `sandbox_network`: set to `"none"` to force empty network namespaces on every
  sandboxed run on Linux even if the server did not request it.
- `sandbox_constrained_language`: set to `true` to force PowerShell
  `ConstrainedLanguageMode` on every sandboxed PowerShell run on Windows.

### Fail-closed integrity checks

The policy file is re-read on every evaluation so GPO/MDM updates apply without
restarting the agent. If an explicit `-policy-file` is missing, if the file is a
symlink/reparse point, if permissions/ownership allow modification by
non-privileged users (non-root on Unix; non-`SYSTEM`/non-`Administrators` write
ACE on Windows), if the JSON is malformed or contains unknown fields, or if any
public key is invalid, the agent fails closed to `read_only` with
`allow_adhoc_scripts: false` and refuses script execution and interactive
terminal sessions.

Active policy metadata (mode, `allow_adhoc_scripts`, public-key fingerprints,
and any fail-closed flag — never private keys) is reported in agent inventory
under `local_policy`.

## Offline Ed25519 script signing

Script signing uses an organization-owned Ed25519 keypair completely separate
from OpenRMM's release signing key (`RMM_UPDATE_PUBLIC_KEY`) and uses a
distinct domain-separated format (`rmm-script-ed25519-v1`, SHA-256 prefix
`"openrmm-script-signature-v1\x00"`), so a binary update signature can never be
replayed as a script signature.

### 1. Generate a script signing keypair offline

```bash
rmm-sign -gen-script-key
```

Store `RMM_SCRIPT_SIGNING_KEY` offline (never on the OpenRMM server) and
distribute `RMM_SCRIPT_SIGNING_PUBLIC_KEY` to endpoints via `policy.json` or
service flags.

### 2. Sign a library script

1. In the console, open the library script and click **Get signing payload**
   (or call `GET /api/scripts/{id}/signing-payload`).
2. Download or copy the canonical JSON payload — it binds `version`, `shell`,
   `execution_mode`, `body`, declared `params` (names, kinds, enum values or
   regex patterns), and declared `variables` names.
3. On the offline signing workstation:

```bash
export RMM_SCRIPT_SIGNING_KEY="<base64-private-key>"
rmm-sign -sign-script payload.json
# prints: rmm-script-ed25519-v1 <base64-signature>
```

You can also verify locally before uploading:

```bash
rmm-sign -verify-script -sig "rmm-script-ed25519-v1 ..." \
  -script-public-key "$RMM_SCRIPT_SIGNING_PUBLIC_KEY" payload.json
```

### 3. Attach the signature and deploy

Paste the `rmm-script-ed25519-v1 ...` line in the script editor's **Offline
script signature** panel (or call `PUT /api/scripts/{id}/signature` with
`{signature, content_hash}`).

- Editing `shell`, `body`, `params`, `variables`, or `execution_mode` revokes
  the stored signature atomically in the database and writes a
  `script.signature.revoked` audit entry.
- Running a signed library script (from a device, the script editor, bulk
  deploy, a scheduled task, or AI pre-approved autonomy) snapshots the
  signature and the signed parameter/variable declarations onto the job.
- On the endpoint, the agent verifies the Ed25519 signature over the exact
  received `shell`, `execution_mode`, `script`, `script_param_defs`, and
  `script_var_names`, and then validates the runtime `params` and `vars`
  against those signed declarations locally — preventing a compromised server
  from injecting out-of-policy parameters or undeclared variables into a signed
  script.

## What this does and does not give you

- **`elevated` is not contained against itself.** An elevated script runs with
  the agent's own rights (`root` / `SYSTEM`) and can undo any restriction here.
  The limits bound runaway scripts; the privilege boundary is the `sandboxed`
  mode, the approval it needs to be raised, and the endpoint policy.
- **Dropping privileges needs a root agent.** On Linux and macOS a `sandboxed`
  run changes to the worker account only when the agent runs as `root` (the
  installers do). An agent started by an ordinary user runs the script as that
  user, still in its own temporary directory, resource limits and
  `NO_NEW_PRIVS`. With no usable worker account the run fails; it never falls
  back to `root`.
- **Containers that map few ids.** The agent changes to a UID above 2^30. A
  kernel that maps only a low range (some unprivileged containers) refuses it,
  the run does not start, and the job's output says to set `RMM_SANDBOX_USER` to
  an account inside that range. It never falls back to a shared or a more
  privileged identity.
- **No account to create.** Each `sandboxed` run gets an identity of its own
  and gives it back when it ends, so nothing is shared with other services or
  with a concurrent run. Files a script leaves outside its own directory (for
  example in `/var/tmp`) stay owned by a UID nothing else uses.
- **Network isolation is Linux-only and opt-in.** `network: "none"` (from a
  script check or `policy.json`) gives the run an empty network namespace. On
  Windows and macOS the request is refused rather than ignored.
- **A signature authenticates content, not the decision to run it.** A
  signature proves the key holder approved that exact script, mode, parameters
  and variable names. It does not stop whoever controls the server from asking a
  device that pins the key to run that signed script again, or with a different
  allowed parameter value. Use `sandbox_only` where the device should never run
  an elevated script at all.
- **The policy covers script jobs, script checks and the interactive terminal.**
  Patch installation, built-in checks, device queries and remote desktop are
  separate agent features and are not governed by `policy.json`.
- **The Windows worker is verified in CI only.** The restricted token, Low
  Integrity level and Job Object cannot be exercised on a Linux build machine;
  check a sandboxed run on a Windows lab device (as `SYSTEM`) before relying on
  it in production.
