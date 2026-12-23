import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { createServer } from 'node:http';
import { mkdtemp, readFile, rm, stat } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import WebSocket from 'ws';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', 'dist');
const types = { '.css': 'text/css', '.html': 'text/html', '.js': 'text/javascript', '.png': 'image/png', '.woff2': 'font/woff2' };
const permissions = ['ai_chat.use', 'alerts.view', 'alerts.manage', 'jobs.view', 'jobs.create', 'jobs.manage', 'checks.view', 'checks.manage', 'tasks.view', 'tasks.manage', 'policies.view', 'policies.manage', 'scripts.view', 'scripts.manage', 'scripts.variables', 'patches.view', 'patches.manage', 'patches.policies.manage', 'devices.view', 'devices.manage', 'devices.delete', 'devices.remote', 'devices.files', 'devices.terminal', 'clients.view', 'clients.manage', 'reports.view', 'audit.view', 'settings.manage', 'enrollment.manage', 'api_tokens.manage', 'users.manage', 'roles.manage'];
let routingBrowserMode = false;
const routingUsers = [{ id: 'routing-alice', username: 'Alice', email: 'alice@example.test' }, { id: 'routing-bob', username: 'Bob', email: 'bob@example.test' }];
const routingSettings = { client: { mode: 'inherit', user_ids: [], version: 0 }, site: { mode: 'inherit', user_ids: [], version: 0 } };
let routingConflict = true;
function routingResponse(scope) {
  const local = routingSettings[scope];
  const origin = local.mode === 'selected' ? scope : scope === 'site' && routingSettings.client.mode === 'selected' ? 'client' : null;
  const route = origin ? routingSettings[origin] : { mode: 'automatic', user_ids: [], version: 0 };
  return { local: { ...local, recipients: routingUsers.filter((u) => local.user_ids.includes(u.id)), unavailable_count: 0 }, effective: { mode: route.mode, version: route.version, scope_type: origin || '', scope_id: origin === 'client' ? 'routing-client' : origin ? 'routing-site' : '', source_name: origin === 'client' ? 'Routing client' : origin ? 'Routing office' : '', recipients: routingUsers.filter((u) => route.user_ids.includes(u.id)), unavailable_count: 0 } };
}
const user = { id: 'user-1', username: 'smoke-admin', role: 'admin', permissions, created_at: '2026-01-01T00:00:00Z' };
const apiRequests = [];
const deviceLinkId = 'abcdef01-2345-4678-9abc-def012345678';
const deviceLinkMissingId = '00000000-0000-0000-0000-000000000001';
const deviceLinkOutOfScopeId = '00000000-0000-0000-0000-000000000002';
let deviceLinkBrowserScenario = false;
let deviceLinkAuthMode = 'password';
let deviceLinkTotpPrompted = false;
let deviceLinkOIDCRedirect = '';
let deviceLinkOIDCRefusals = 0;
// A pre-existing direct check to edit and then share through a policy.
const sharedPolicy = { id: 'pol-shared-e2e', name: 'Backup coverage', enabled: true, description: '' };
const sharedCheck = { id: 'check-share-e2e', name: 'Existing memory check', type: 'memory', config: {}, enabled: true,
  interval_sec: 300, attachments: [{ agent_id: 'dev-1', name: 'SMOKE-PC' }] };
const editProposal = { id: 'edit-check-e2e', kind: 'check', target_id: sharedCheck.id, target_name: sharedCheck.name,
  status: 'pending', reason: 'Make the memory check easier to identify', proposed_by: 'ai:smoke', created_at: '2026-11-12T00:00:00Z' };

const ruleChecks = [];
let overrideManager = true;
const extraChecks = Array.from({ length: 60 }, (_, i) => ({ id: 'sample-rule-' + (i + 1), name: 'Monitor ' + String(i + 1).padStart(2, '0'), type: 'ping', agent_id: 'dev-1', config: { host: '127.0.0.1' }, enabled: true, interval_sec: 300 }));
const ruleDefaults = Object.fromEntries(['connectivity', 'job_failure', 'patch_failure', 'reboot_pending', 'agent_outdated'].map((type) => [type, { type, config: type === 'connectivity' ? { mode: 'alert', severity: 'error', after_min: 3 } : { mode: 'ignore', severity: 'warning' } }]));
let rulePrefs = { mode: 'all', include_defaults: true, check_ids: [] };

const scriptVariables = [];
// Enough definitions that the Variables tab and the editor's picker must scroll and be searched.
const extraVariables = Array.from({ length: 199 }, (_, i) => ({ id: 'variable-extra-' + i, name: 'SAMPLE_VAR_' + String(i).padStart(3, '0'), description: 'Synthetic variable ' + i, secret: i % 2 === 0, values: [],
  // One of them is a proposal from an assistant, awaiting review.
  ...(i === 198 ? { pending: true, proposed_by: 'mcp:claude' } : {}) }));
const libraryScripts = [{ id: 'script-e2e', name: 'Variable installer', description: '', category: 'Tests', shell: 'sh', body: 'printf \'%s\' "$customerKey"', params: [], variables: [] },
  // Proposed by an assistant over MCP: reviewed and approved in the console.
  { id: 'script-proposal', name: 'Proposed cleanup', description: 'Removes stale temp files', category: 'AI proposals', shell: 'sh', body: 'find /tmp -mtime +7 -delete', params: [], variables: [], pending: true, proposed_by: 'mcp:claude' },
  // Deployed to many devices from the library, with a parameter and a variable.
  { id: 'script-bulk', name: 'Bulk installer', description: '', category: 'Tests', shell: 'sh', body: 'install --site "$OPENRMM_PARAM_SITE" --key "$customerKey"',
    params: [{ name: 'site', description: 'Which office', kind: 'enum', values: ['hq', 'branch'] }], variables: ['customerKey'] },
  // An assistant's script nobody reviews in these flows: never deployable.
  { id: 'script-unreviewed', name: 'Unreviewed deploy', description: '', category: 'AI proposals', shell: 'sh', body: 'echo unreviewed', params: [], variables: [], pending: true, proposed_by: 'mcp:claude' }];

// An assistant's policy, patch policy and device task, all switched off and
// awaiting review. The first activation of the policy is refused as stale (the
// assistant added a task while the review was open); the second goes through.
const aiPolicy = { id: 'pol-ai', name: 'AI workstations', description: 'Proposed over MCP', enabled: false, pending: true, proposed_by: 'mcp:claude', created_at: '2026-11-12T00:00:00Z' };
let policyReviews = 0;
const policyReviewTasks = [
  { id: 'pol-task-1', policy_id: 'pol-ai', name: 'Clean temp', shell: 'bash', script: 'find /tmp -mtime +7 -delete', schedule_kind: 'interval', interval_sec: 3600, run_at_minutes: [], timezone: 'UTC', enabled: false, proposed_by: 'mcp:claude' },
  { id: 'pol-task-2', policy_id: 'pol-ai', name: 'Second task', shell: 'bash', script: 'uptime', schedule_kind: 'interval', interval_sec: 7200, run_at_minutes: [], timezone: 'UTC', enabled: false, proposed_by: 'mcp:claude' },
];
const aiPatchPolicy = { id: 'patch-ai', name: 'AI weekend', enabled: false, pending: true, proposed_by: 'mcp:claude', auto_approve: ['security'], auto_approve_age_days: 3,
  exclusions: [], window_days: [0, 6], window_start_min: 120, window_end_min: 360, timezone: 'America/Sao_Paulo', reboot: 'always' };
const aiTask = { id: 'task-ai', agent_id: 'dev-1', name: 'AI cleanup task', shell: 'bash', script: 'find /var/tmp -mtime +30 -delete', schedule_kind: 'interval',
  interval_sec: 3600, run_at_minute: 0, days_of_week: 0, run_at_minutes: [], timezone: 'UTC', enabled: false, proposed_by: 'mcp:claude' };

// The fleet: who is logged in where (Devices ▸ Logged-in user), with a device
// no one is logged in to and one offline with its last report.
const rebootTime = new Date().toISOString();
const fleet = [
  { reboot_pending: true, reboot_status: 'required', reboot_reason: 'Kernel update requires restart', reboot_checked_at: rebootTime, reboot_pending_since: rebootTime, reboot_requested_at: rebootTime, reboot_observed_at: rebootTime, id: 'dev-1', site_id: 'site-main', group_id: 'dept-ops', hostname: 'SMOKE-PC', description: 'Smoke device', os: 'Linux', arch: 'amd64', version: '1.0.0', status: 'online', tags: [], last_seen: '2026-01-01T00:00:00Z', logged_in_user: 'ACME\\zoe', logged_in_user_since: '2026-01-01T00:00:00Z', last_boot_at: '2026-01-01T00:00:00Z' },
  { reboot_status: 'not_required', reboot_checked_at: rebootTime, id: 'dev-2', site_id: 'site-main', group_id: 'dept-ops', hostname: 'ALPHA-WS', description: '', os: 'windows', arch: 'amd64', version: '0.11.0', status: 'online', tags: [], last_seen: '2026-01-01T00:00:00Z', logged_in_user: 'AzureAD\\Ana', last_boot_at: '2025-12-01T00:00:00Z' },
  { id: 'dev-3', site_id: 'site-remote', hostname: 'BETA-SRV', description: '', os: 'windows', arch: 'amd64', version: '0.11.0', status: 'offline', tags: [], last_seen: '2025-12-31T00:00:00Z', logged_in_user: '' },
];

// Devices ▸ a device ▸ Jobs: one finished with output, one waiting for approval.
const deviceJobs = [
  { id: 'djob-done', agent_id: 'dev-1', status: 'completed', description: 'Disk report', created_by: 'smoke-admin', created_at: '2026-01-01T00:00:00Z', exit_code: 0, stdout: 'olá from SMOKE-PC\n', stderr: '' },
  { id: 'djob-wait', agent_id: 'dev-1', status: 'awaiting_approval', description: 'Reboot', created_by: 'smoke-admin', created_at: '2026-01-01T00:00:00Z', exit_code: null, stdout: '', stderr: '' },
];

// Patches > Compliance: descriptions belong to devices, counts sort as
// numbers, and dates with offsets must be compared by their actual instant.
const complianceRows = [
  { agent_id: 'dev-1', client_id: 'client-north', client: 'Acme North', site_id: 'site-main', site: 'Primary', group_id: 'dept-ops', department: 'Operations', hostname: 'SMOKE-PC', description: 'Room 10', os: 'linux', status: 'critical', missing_total: 10, missing_security: 10, approved: 2, failed: 0, reboot_pending: false, last_scan: '2026-01-01T00:00:00Z' },
  { agent_id: 'dev-2', client_id: 'client-north', client: 'Acme North', site_id: 'site-main', site: 'Primary', group_id: 'dept-ops', department: 'Operations', hostname: 'ALPHA-WS', description: 'Room 2', os: 'windows', status: 'at_risk', missing_total: 2, missing_security: 0, approved: 1, failed: 0, reboot_pending: false, last_scan: '2026-01-01T01:00:00+02:00' },
  { agent_id: 'dev-3', client_id: 'client-south', client: 'Acme South', site_id: 'site-remote', site: 'Remote site', hostname: 'BETA-SRV', description: '', os: 'windows', status: 'unknown', missing_total: 0, missing_security: 0, approved: 0, failed: 0, reboot_pending: false },
];

// Reports ▸ Hardware & System: the last logged-in user, kept after logoff; one
// is endpoint text that would be a formula in a spreadsheet.
const hardwareRows = [
  { hostname: 'SMOKE-PC', os: 'linux', arch: 'amd64', cpu_model: 'Test CPU', client: 'Acme', last_logged_in_user: 'ACME\\maria', last_logged_in_user_at: '2026-01-01T00:00:00Z' },
  { hostname: 'ALPHA-WS', os: 'windows', arch: 'amd64', cpu_model: 'Test CPU', client: 'Acme', last_logged_in_user: '@SUM(1+1)', last_logged_in_user_at: '2026-01-01T00:00:00Z' },
  { hostname: 'BETA-SRV', os: 'windows', arch: 'amd64', cpu_model: 'Test CPU', client: 'Acme', last_logged_in_user: '' },
];

// Policy targeting (RFC #258): the device's role, and the assistant policy's
// assignments and exceptions as the console changes them.
const smokeRole = { os_role: '', role_override: '' };
const freshReboot = (d) => d.reboot_checked_at ? { ...d, reboot_checked_at: new Date().toISOString() } : d;
const smokeDevice = () => ({ ...freshReboot(fleet[0]), os: 'linux', ...smokeRole, role: smokeRole.role_override || smokeRole.os_role });
const policyAssignments = [{ id: 'asg-1', policy_id: 'pol-ai', scope_type: 'agent', scope_id: 'dev-1', os: '', role: '' }];
const policyExclusions = [];
// The assistant's patch policy, as its searchable pickers change it.
const patchAssignments = [{ id: 'pasg-1', policy_id: 'patch-ai', scope_type: 'agent', scope_id: 'dev-1', os: '', role: '' }];
const patchExclusions = [];
let patchPolicyDeleted = false;
// Alerts > Silences & maintenance: one window of each state the dialog shows.
const hourFromNow = (h) => new Date(Date.now() + h * 3600 * 1000).toISOString();
const suppressions = [
  { id: 'sup-active', kind: 'maintenance', scope_type: 'agent', scope_id: 'dev-1', starts_at: hourFromNow(-1), ends_at: hourFromNow(2), reason: 'Nightly patching', created_by: 'user-1', created_at: hourFromNow(-1) },
  { id: 'sup-canceled', kind: 'silence', scope_type: 'agent', scope_id: 'dev-1', starts_at: hourFromNow(-3), ends_at: hourFromNow(3), reason: 'Called off', created_by: 'user-1', created_at: hourFromNow(-3), canceled_at: hourFromNow(-2), canceled_by: 'user-1' },
  { id: 'sup-ended', kind: 'silence', scope_type: 'agent', scope_id: 'dev-1', starts_at: hourFromNow(-5), ends_at: hourFromNow(-4), reason: 'Old window', created_by: 'user-1', created_at: hourFromNow(-5) },
];
const suppressionQueries = [];

const remoteConfig = {
  ai: { provider: 'openai-compatible', base_url: '', model: '', api_key_set: true, configured: true },
  remote: { default: 'native', providers: ['native', 'meshcentral', 'rustdesk'], meshcentral_enabled: true, meshcentral_url: 'https://mesh.example.invalid', meshcentral_user: 'admin', meshcentral_token_set: true, meshcentral_shared_account: true, meshcentral_match_hostname: false, rustdesk_enabled: false, guest_access: false, e2e_policy: 'preferred' },
  jobs: { allow_unapproved: false }, server: { version: 'e2e', base_url: 'https://agents.example.invalid' },
};

function json(res, status, body) {
  res.statusCode = status;
  res.setHeader('Content-Type', 'application/json');
  res.end(JSON.stringify(body));
}

// Patch scan freshness fixture: known security plus an old API's clean row.
const patchScanTime = new Date().toISOString();
let patchScanState = { status: 'failed', scan_mode: 'cached', error_code: 'refresh_failed', last_attempt: patchScanTime, last_success: patchScanTime, last_metadata_refresh: patchScanTime, freshness: 'unverified' };
let patchScanCalls = 0;
let patchScanScenario = false;
let listPagingScenario = false;
const pagedJobs = Array.from({ length: 125 }, (_, i) => ({
  id: 'pjob-' + (i + 1), agent_id: 'dev-1', status: 'awaiting_approval',
  description: i === 120 ? 'NeedleJob rollout' : 'Queued job ' + String(i + 1).padStart(3, '0'),
  created_by: 'smoke-admin', shell: 'bash', script: 'echo ok', created_at: '2026-01-01T00:00:00Z',
}));
const pagedChecks = Array.from({ length: 125 }, (_, i) => ({
  id: 'pchk-' + (i + 1), name: i === 120 ? 'NeedleCheck disk' : 'Paged check ' + String(i + 1).padStart(3, '0'),
  type: 'diskspace', enabled: true, interval_sec: 300, attachments: [{ agent_id: 'dev-1', name: 'SMOKE-PC' }],
  summary: { total: 1, passing: 1 },
}));
const pagedTasks = Array.from({ length: 125 }, (_, i) => ({
  id: 'ptask-' + (i + 1), name: i === 120 ? 'NeedleTask cleanup' : 'Paged task ' + String(i + 1).padStart(3, '0'),
  schedule_kind: 'interval', interval_sec: 3600, shell: 'bash', script: 'true', enabled: true, timeout_sec: 600,
  attachments: [{ agent_id: 'dev-1', name: 'SMOKE-PC' }],
}));
const pagedPolicies = Array.from({ length: 125 }, (_, i) => ({
  id: 'ppol-' + (i + 1), name: i === 120 ? 'NeedlePolicy baseline' : 'Paged policy ' + String(i + 1).padStart(3, '0'),
  description: 'Policy description ' + (i + 1), enabled: true,
}));
const pagedScripts = Array.from({ length: 125 }, (_, i) => ({
  id: 'psc-' + (i + 1), name: i === 120 ? 'NeedleScript audit' : 'Paged script ' + String(i + 1).padStart(3, '0'),
  description: 'Script description ' + (i + 1), category: 'Tests', shell: 'bash', body: 'echo ok',
}));
const pagedPatchPolicies = Array.from({ length: 125 }, (_, i) => ({
  id: 'pppol-' + (i + 1), name: i === 120 ? 'NeedlePatchPol servers' : 'Paged patch policy ' + String(i + 1).padStart(3, '0'),
  enabled: true, auto_approve: ['security'], auto_approve_age_days: 3, exclusions: [],
  window_days: [0], window_start_min: 60, window_end_min: 180, timezone: 'UTC', reboot: 'if_required',
}));
const pagedDevices = Array.from({ length: 125 }, (_, i) => ({
  id: 'pdev-' + (i + 1), hostname: i === 120 ? 'ZNeedleDevice-121' : 'PagedDev-' + String(i + 1).padStart(3, '0'),
  description: i === 120 ? 'ZNeedleDevice desc' : '', os: 'linux', arch: 'amd64', status: 'online',
  tags: [], site_id: 'psite-1', group_id: i < 20 ? '' : 'pgrp-1', last_seen: '2026-01-01T00:00:00Z',
}));
const patchFindings = [{ patch_id: 'patch-openssl', identifier: 'openssl', title: 'OpenSSL security update', classification: 'security', status: 'missing' }];
// Alert to device: a patch_failure alert about dev-1, whose failed update keeps
// the error the agent reported. Served only while the flow runs.
let alertDeviceScenario = false;
const alertDevicePatches = [
  ...patchFindings,
  { patch_id: 'patch-kb-failed', identifier: 'KB5034441', title: '2024-01 Security Update', kb: 'KB5034441', classification: 'security', status: 'failed', error: 'Installer exited with 0x80070643' },
];
const patchFailureAlert = {
  id: 'alert-patch-e2e', agent_id: 'dev-1', source_type: 'rule', source_id: 'dev-1', condition_key: 'patch_failure',
  severity: 'warning', status: 'new', occurrence_count: 1, version: 1,
  message: 'Update failed to install on SMOKE-PC: 2024-01 Security Update (KB5034441).',
  output: '2024-01 Security Update (KB5034441)\n  Error: Installer exited with 0x80070643',
  first_seen_at: '2026-12-14T12:00:00Z', last_seen_at: '2026-12-14T12:05:00Z', created_at: '2026-12-14T12:00:00Z',
};

const server = createServer(async (req, res) => {
  try {
    const url = new URL(req.url, 'http://localhost');
    const pathname = url.pathname;

    if (pathname.startsWith('/api/')) {
      const token = (req.headers.authorization || '').replace(/^Bearer\s+/, '');
      let payload;
      if (req.method === 'POST' || req.method === 'PUT') {
        let raw = '';
        for await (const chunk of req) raw += chunk;
        if (raw) payload = JSON.parse(raw);
      }
      apiRequests.push({ method: req.method, pathname, token, payload });
      if (deviceLinkBrowserScenario && pathname === '/api/auth/oidc/start') {
        deviceLinkOIDCRedirect = url.searchParams.get('redirect_to') || '';
        res.statusCode = 302;
        // The server sends a refused sign-in back to the console's root, without the link.
        if (deviceLinkOIDCRefusals > 0) {
          deviceLinkOIDCRefusals--;
          res.setHeader('Location', '/#sso_error=sso_denied');
          return res.end();
        }
        res.setHeader('Location', `${deviceLinkOIDCRedirect}#sso_code=smoke-code`);
        return res.end();
      }
      if (deviceLinkBrowserScenario && pathname === '/api/auth/oidc/exchange' && req.method === 'POST') return json(res, 200, { token: 'device-link-token', user, role: 'admin', permissions });
      if (pathname === '/api/auth/oidc') return json(res, 200, { enabled: deviceLinkBrowserScenario && deviceLinkAuthMode === 'oidc', label: 'Single sign-on', button: true });
      if (pathname === '/api/auth/method' && req.method === 'POST') return json(res, 200, { method: deviceLinkAuthMode === 'oidc' ? 'sso' : 'password' });
      if (pathname === '/api/auth/login' && req.method === 'POST') {
        if (deviceLinkBrowserScenario && deviceLinkAuthMode === 'totp' && !payload.code) {
          deviceLinkTotpPrompted = true;
          return json(res, 401, { error: 'code required', totp_required: true });
        }
        if (deviceLinkBrowserScenario && deviceLinkAuthMode === 'totp' && payload.code !== '123456') return json(res, 401, { error: 'bad code', totp_required: true });
        return json(res, 200, { token: 'device-link-token', user, role: 'admin', permissions });
      }
      if (!token) return json(res, 401, { error: 'missing bearer token' });
      if (token === 'expire-token') return json(res, 401, { error: 'expired token' });
      const routingMatch = /^\/api\/(clients|sites)\/routing-(client|site)\/notification-routing(\/recipients)?$/.exec(pathname);
      if (routingMatch && routingBrowserMode) {
        const scope = routingMatch[1] === 'clients' ? 'client' : 'site';
        if (routingMatch[3]) return json(res, 200, { recipients: routingUsers, has_more: false });
        if (req.method === 'PUT') {
          if (scope === 'site' && routingConflict) { routingConflict = false; routingSettings.site.version++; return json(res, 409, { error: 'concurrent fixture edit' }); }
          if (payload.expected_version !== routingSettings[scope].version) return json(res, 409, { error: 'version conflict' });
          routingSettings[scope] = { mode: payload.mode, user_ids: payload.user_ids, version: payload.expected_version + 1 };
        }
        return json(res, 200, routingResponse(scope));
      }
      if (routingBrowserMode && pathname === '/api/clients') return json(res, 200, { clients: [{ id: 'routing-client', name: 'Routing client' }] });
      if (routingBrowserMode && pathname === '/api/sites') return json(res, 200, { sites: [{ id: 'routing-site', client_id: 'routing-client', name: 'Routing office' }] });
      if (pathname === '/api/me') return json(res, 200, user);
      if (deviceLinkBrowserScenario && pathname === `/api/devices/${deviceLinkId}`) return json(res, 200, {
        ...fleet[0], id: deviceLinkId, hostname: 'DEVICE-LINK-SMOKE', site_id: '', group_id: '', status: 'offline',
      });
      if (deviceLinkBrowserScenario && pathname === `/api/devices/${deviceLinkMissingId}`) return json(res, 404, { error: 'not found' });
      if (deviceLinkBrowserScenario && pathname === `/api/devices/${deviceLinkOutOfScopeId}`) return json(res, 403, { error: 'device is outside your access scope' });
      if (listPagingScenario) {
        if (pathname === '/api/jobs') {
          const q = (url.searchParams.get('q') || '').trim().toLowerCase();
          const status = url.searchParams.get('status') || '';
          const limit = Number(url.searchParams.get('limit')) || 100;
          const offset = Number(url.searchParams.get('offset')) || 0;
          const filtered = pagedJobs.filter((j) => (!status || j.status === status) && (!q || j.description.toLowerCase().includes(q)));
          return json(res, 200, { jobs: filtered.slice(offset, offset + limit), total: filtered.length, limit, offset, counts: { all: pagedJobs.length, awaiting: pagedJobs.length } });
        }
        if (pathname === '/api/checks') return json(res, 200, { checks: url.searchParams.get('policy_id') ? [] : pagedChecks, total: pagedChecks.length });
        if (pathname === '/api/tasks') return json(res, 200, { tasks: url.searchParams.get('policy_id') ? [] : pagedTasks, total: pagedTasks.length });
        if (pathname === '/api/policies') return json(res, 200, { policies: pagedPolicies, total: pagedPolicies.length });
        if (/^\/api\/policies\/ppol-\d+\/assignments$/.test(pathname)) return json(res, 200, { assignments: [] });
        if (pathname === '/api/scripts') return json(res, 200, { scripts: pagedScripts, total: pagedScripts.length });
        if (pathname === '/api/patch-policies') return json(res, 200, { policies: pagedPatchPolicies, total: pagedPatchPolicies.length });
        if (pathname === '/api/devices') return json(res, 200, { devices: pagedDevices });
        if (pathname === '/api/clients') return json(res, 200, { clients: [{ id: 'pclient-1', name: 'Paged Client' }] });
        // Sites and groups answer after the devices and after the flow has
        // started, as they can on a busy server. They turn the Devices list
        // into the organization tree, which must keep a page already turned.
        if (pathname === '/api/sites') { setTimeout(() => json(res, 200, { sites: [{ id: 'psite-1', client_id: 'pclient-1', name: 'Paged HQ' }] }), 3000); return; }
        if (pathname === '/api/groups') { setTimeout(() => json(res, 200, { groups: [{ id: 'pgrp-1', site_id: 'psite-1', name: 'Operations' }] }), 3000); return; }
        if (pathname === '/api/enroll-tokens') return json(res, 200, []);
      }
      if (patchScanScenario) {
        if (pathname === '/api/reports/compliance') return json(res, 200, { rows: [
          { agent_id: 'dev-1', hostname: 'SMOKE-PC', os: 'linux', status: 'critical', missing_total: 1, missing_security: 1, failed: 0, scan_state: patchScanState },
          { agent_id: 'dev-2', hostname: 'LEGACY-CLEAN', os: 'windows', status: 'compliant', missing_total: 0, missing_security: 0, failed: 0 },
        ] });
        if (pathname === '/api/devices/dev-1/patches' && req.method === 'GET') return json(res, 200, { patches: patchFindings, scan_state: patchScanState });
        if (pathname === '/api/devices/dev-1/patches/scan' && req.method === 'POST') {
          patchScanCalls++;
          if (patchScanCalls === 1) return json(res, 409, { error: 'patch scan already pending', dispatched: 0, busy: 1, offline: 0 });
          patchScanState = { ...patchScanState, status: 'pending', request_id: 'scan-e2e', refresh_metadata: !!payload?.refresh_metadata, error_code: '', deadline: new Date(Date.now() + 60000).toISOString() };
          setTimeout(() => { patchScanState = { ...patchScanState, status: 'failed', error_code: 'refresh_failed', deadline: null }; }, 500);
          return json(res, 202, { status: 'scanning', request_id: 'scan-e2e', dispatched: 1, busy: 0, offline: 0 });
        }
        if (pathname === '/api/patches/scan' && req.method === 'POST') return json(res, 202, { dispatched: 0, busy: 1, offline: 1, failed: 0 });
      }

      if (pathname === '/api/script-variables') {
        if (req.method === 'POST') {
          const item = { id: 'variable-e2e', ...payload, values: [] }; scriptVariables.push(item);
          return json(res, 201, item);
        }
        return json(res, 200, { variables: [...scriptVariables, ...extraVariables] });
      }
      if (pathname === '/api/script-variables/variable-e2e/values' && req.method === 'PUT') {
        const item = scriptVariables[0];
        item.values = [{ scope_type: payload.scope_type, scope_id: payload.scope_id, set: true, ...(item.secret ? {} : { value: payload.value }) }];
        return json(res, 200, { name: item.name, set: true });
      }
      if (pathname === '/api/scripts') return json(res, 200, { scripts: libraryScripts });
      if (pathname === '/api/scripts/script-proposal/approve' && req.method === 'POST') {
        Object.assign(libraryScripts[1], { pending: false, approved_by: user.id }); return json(res, 200, libraryScripts[1]);
      }
      if (pathname === '/api/script-variables/variable-extra-198/approve' && req.method === 'POST') {
        Object.assign(extraVariables[198], { pending: false, approved_by: user.id }); return json(res, 200, { id: 'variable-extra-198', name: extraVariables[198].name });
      }
      if (pathname === '/api/script-categories') return json(res, 200, { categories: [{ name: 'Tests', count: 1 }] });
      if (pathname === '/api/scripts/script-bulk' && req.method === 'DELETE') {
        libraryScripts.splice(libraryScripts.findIndex((s) => s.id === 'script-bulk'), 1); return json(res, 200, { status: 'deleted' });
      }
      if (pathname === '/api/scripts/script-e2e' && req.method === 'DELETE') return json(res, 409, { error: 'the script is in use' });
      if (pathname === '/api/scripts/script-e2e' && req.method === 'PUT') {
        Object.assign(libraryScripts[0], payload); return json(res, 200, libraryScripts[0]);
      }
      if (pathname === '/api/devices/dev-1' && req.method === 'GET') return json(res, 200, smokeDevice());
      if (pathname === '/api/devices/dev-1/role' && req.method === 'PUT') {
        if (!['', 'workstation', 'server'].includes(payload?.role)) return json(res, 400, { error: 'invalid role' });
        smokeRole.role_override = payload.role;
        return json(res, 200, smokeDevice());
      }
      if (pathname === '/api/policies/pol-ai/exclusions') {
        if (req.method === 'POST') policyExclusions.push({ agent_id: payload.agent_id, hostname: 'SMOKE-PC', created_by: user.id, created_at: '2026-11-12T00:00:00Z' });
        return json(res, req.method === 'POST' ? 201 : 200, { exclusions: policyExclusions });
      }
      if (pathname === '/api/policies/pol-ai/exclusions/dev-1' && req.method === 'DELETE') {
        policyExclusions.splice(policyExclusions.findIndex((e) => e.agent_id === 'dev-1'), 1);
        return json(res, 200, { exclusions: policyExclusions });
      }
      if (pathname === '/api/devices/dev-1/run-script' && req.method === 'POST') return json(res, 201, { id: 'variable-job-e2e', status: 'awaiting_approval', requires_approval: true });
      if (pathname === '/api/checks') {
        if (req.method === 'POST') {
          const check = { id: ruleChecks.length ? 'service-e2e-' + ruleChecks.length : 'rule-e2e', ...payload };
          ruleChecks.push(check);
          return json(res, 201, check);
        }
        const policy = url.searchParams.get('policy_id');
        const checks = [...ruleChecks, ...extraChecks, sharedCheck];
        return json(res, 200, { checks: policy ? checks.filter((c) => c.attachments?.some((a) => a.policy_id === policy)) : checks });
      }
      if (pathname === '/api/edit-proposals') {
        return json(res, 200, { proposals: url.searchParams.get('kind') === 'check' && editProposal.status === 'pending' ? [editProposal] : [] });
      }
      if (pathname === '/api/edit-proposals/edit-check-e2e') {
        return json(res, 200, { proposal: editProposal, current: { fields: { name: sharedCheck.name, interval_sec: 300 } },
          proposed: { fields: { name: 'Reviewed memory check', interval_sec: 300 } }, stale: false });
      }
      if (pathname === '/api/edit-proposals/edit-check-e2e/apply' && req.method === 'POST') {
        if (editProposal.status !== 'pending') return json(res, 409, { error: 'already decided' });
        editProposal.status = 'applied';
        sharedCheck.name = 'Reviewed memory check';
        return json(res, 200, { status: 'applied', steps: ['update'] });
      }
      if (pathname === '/api/checks/check-share-e2e/attachments' && req.method === 'POST') {
        if (payload?.policy_id !== sharedPolicy.id) return json(res, 400, { error: 'unexpected target' });
        if (sharedCheck.attachments.some((a) => a.policy_id === sharedPolicy.id)) return json(res, 409, { error: 'already attached' });
        sharedCheck.attachments.push({ policy_id: sharedPolicy.id, name: sharedPolicy.name });
        return json(res, 200, sharedCheck);
      }
      if (pathname === '/api/policies') return json(res, 200, { policies: [aiPolicy, sharedPolicy] });
      if (pathname === '/api/policies/pol-shared-e2e/assignments') return json(res, 200, { assignments: [] });
      if (pathname === '/api/policies/pol-shared-e2e/exclusions') return json(res, 200, { exclusions: [] });
      if (pathname.startsWith('/api/checks/') && req.method === 'PUT') { const check = ruleChecks.find((c) => c.id === pathname.split('/').pop()); Object.assign(check, payload); return json(res, 200, check); }
      if (pathname === '/api/policies/pol-ai/assignments') {
        if (req.method === 'POST') {
          const a = { id: 'asg-' + (policyAssignments.length + 1), policy_id: 'pol-ai', ...payload };
          policyAssignments.push(a);
          return json(res, 201, a);
        }
        return json(res, 200, { assignments: policyAssignments });
      }
      if (pathname === '/api/policies/pol-ai/review') {
        policyReviews++;
        return json(res, 200, { fingerprint: 'fp-' + policyReviews, policy: aiPolicy, assignments: [{ id: 'asg-1', policy_id: 'pol-ai', scope_type: 'agent', scope_id: 'dev-1' }],
          tasks: policyReviews === 1 ? policyReviewTasks.slice(0, 1) : policyReviewTasks, checks: ruleChecks.filter((c) => c.attachments?.some((a) => a.policy_id === 'pol-ai')), pending_tasks: policyReviews === 1 ? 1 : 2, pending_checks: 0 });
      }
      if (pathname === '/api/policies/pol-ai/activate' && req.method === 'POST') {
        if (payload?.fingerprint !== 'fp-' + policyReviews || policyReviews < 2) return json(res, 409, { error: 'conflict: it changed after this review was opened; review it again' });
        Object.assign(aiPolicy, { enabled: true, pending: false, approved_by: user.id });
        return json(res, 200, { policy: aiPolicy, approved_policy: true, approved_tasks: 2, approved_checks: 0 });
      }
      if (pathname === '/api/patch-policies/patch-ai' && req.method === 'DELETE') { patchPolicyDeleted = true; return json(res, 200, { ok: true }); }
      if (pathname === '/api/patch-policies') return json(res, 200, { policies: patchPolicyDeleted ? [] : [aiPatchPolicy] });
      if (pathname === '/api/patch-policies/patch-ai/assignments') {
        if (req.method === 'POST') { const item = { id: 'pasg-' + (patchAssignments.length + 1), policy_id: 'patch-ai', ...payload }; patchAssignments.push(item); return json(res, 201, item); }
        return json(res, 200, { assignments: patchAssignments });
      }
      if (pathname === '/api/patch-policies/patch-ai/exclusions') {
        if (req.method === 'POST') { if (payload?.agent_id !== 'dev-1') return json(res, 404, { error: 'no such device' }); patchExclusions.push({ agent_id: 'dev-1', hostname: 'SMOKE-PC' }); }
        return json(res, req.method === 'POST' ? 201 : 200, { exclusions: patchExclusions });
      }
      if (pathname === '/api/patch-policies/patch-ai/exclusions/dev-1' && req.method === 'DELETE') {
        const i = patchExclusions.findIndex((e) => e.agent_id === 'dev-1');
        if (i < 0) return json(res, 404, { error: 'the device is not excluded from this policy' });
        patchExclusions.splice(i, 1);
        return json(res, 200, { exclusions: patchExclusions });
      }
      if (pathname.startsWith('/api/patch-policies/assignments/') && req.method === 'DELETE') {
        const i = patchAssignments.findIndex((a) => a.id === pathname.split('/').pop());
        if (i < 0) return json(res, 404, { error: 'not found' });
        patchAssignments.splice(i, 1);
        return json(res, 200, { ok: true });
      }
      if (pathname === '/api/patch-policies/patch-ai/review') return json(res, 200, { fingerprint: 'pfp', policy: aiPatchPolicy, assignments: [{ id: 'pasg-1', policy_id: 'patch-ai', scope_type: 'agent', scope_id: 'dev-1' }] });
      if (pathname === '/api/patch-policies/patch-ai/activate' && req.method === 'POST') {
        if (payload?.fingerprint !== 'pfp') return json(res, 409, { error: 'stale' });
        Object.assign(aiPatchPolicy, { enabled: true, pending: false, approved_by: user.id });
        return json(res, 200, aiPatchPolicy);
      }
      if (pathname === '/api/tasks') return json(res, 200, { tasks: url.searchParams.get('policy_id') ? [] : [aiTask] });
      if (pathname === '/api/tasks/task-ai' && req.method === 'PUT') {
        Object.assign(aiTask, payload, { approved_by: user.id }); return json(res, 200, aiTask);
      }
      if (pathname === '/api/alert-defaults') return json(res, 200, { defaults: ruleDefaults, can_manage: overrideManager });
      if (pathname.startsWith('/api/alert-defaults/') && req.method === 'PUT') {
        const type = pathname.split('/').at(-1);
        ruleDefaults[type] = { type, config: payload };
        return json(res, 200, ruleDefaults[type]);
      }
      if (pathname === '/api/me/notifications') {
        if (req.method === 'PUT') rulePrefs = payload.rules;
        return json(res, 200, { email: 'e2e@example.invalid', delivery_configured: true, subscriptions: [{ event_type: 'agent_offline', enabled: true }], rules: rulePrefs, available_rules: [...ruleChecks, ...extraChecks].map(({ id, name, type }) => ({ id, name, type })) });
      }
      if (pathname === '/api/config') {
        if (req.method === 'PUT') {
          if (payload?.remote?.default && !['native', 'meshcentral', 'rustdesk'].includes(payload.remote.default)) return json(res, 400, { error: 'invalid remote provider' });
          if (payload?.remote?.default === 'rustdesk' && !(payload.remote.rustdesk_enabled ?? remoteConfig.remote.rustdesk_enabled)) return json(res, 400, { error: 'RustDesk must be enabled to be the default remote provider' });
          const { meshcentral_token_key, ...remote } = payload.remote || {};
          Object.assign(remoteConfig.remote, remote);
          if (meshcentral_token_key?.trim()) remoteConfig.remote.meshcentral_token_set = true;
        }
        return json(res, 200, remoteConfig);
      }
      if (pathname === '/api/devices') return json(res, 200, { devices: fleet.map(freshReboot) });
      if (pathname === '/api/reports/compliance') return json(res, 200, { rows: complianceRows });
      if (pathname === '/api/devices/dev-3/patches/scan' && req.method === 'POST') {
        return json(res, 503, { error: 'device is offline', code: 'device_offline' });
      }
      if (/^\/api\/devices\/dev-[123]\/patches\/scan$/.test(pathname) && req.method === 'POST') return json(res, 200, { ok: true });
      if (pathname === '/api/patches/scan' && req.method === 'POST') return json(res, 202, { dispatched: (payload?.agent_ids || []).length, busy: 0, offline: 0, failed: 0 });
      if (pathname === '/api/reports/hardware') return json(res, 200, { rows: hardwareRows });
      if (pathname === '/api/jobs/bulk' && req.method === 'POST') {
        return json(res, 201, { batches: [{ client_id: 'client-a', batch_id: 'batch-a', count: 1 }, { client_id: 'client-b', batch_id: 'batch-b', count: 1 }], companies: 2, count: 2 });
      }
      if (pathname === '/api/jobs') return json(res, 200, { jobs: url.searchParams.get('agent_id') === 'dev-1' ? deviceJobs : [] });
      if (pathname === '/api/audit') {
        const entries = Number(url.searchParams.get('limit')) >= 50 ? [
          { id: 'audit-snapshot', actor: user.id, action: 'alert.ack', target: 'alert-target-1', detail: { hostname: '=1+1' }, created_at: '2026-11-10T12:00:00Z' },
          { id: 'audit-legacy', actor: user.id, action: 'alert.resolve', target: 'alert-target-2', detail: { version: 2 }, target_label: 'ORDINARY-HOST', created_at: '2026-11-10T12:00:00Z' },
        ] : [];
        return json(res, 200, { entries, total: entries.length });
      }
      if (pathname === '/api/alert-suppressions' && req.method === 'GET') {
        suppressionQueries.push(url.search);
        const all = url.searchParams.get('active') === 'false';
        return json(res, 200, { suppressions: suppressions.filter((s) => all || (!s.canceled_at && new Date(s.ends_at) > new Date())) });
      }
      if (pathname.startsWith('/api/alert-suppressions/') && req.method === 'DELETE') {
        const row = suppressions.find((s) => s.id === pathname.split('/').pop() && !s.canceled_at);
        if (!row) return json(res, 404, { error: 'suppression not found' });
        Object.assign(row, { canceled_at: new Date().toISOString(), canceled_by: user.id });
        return json(res, 200, { status: 'canceled' });
      }
      if (alertDeviceScenario) {
        if (pathname === '/api/alerts') return json(res, 200, { alerts: [patchFailureAlert] });
        if (pathname === '/api/alerts/alert-patch-e2e' && req.method === 'GET') return json(res, 200, { alert: patchFailureAlert, events: [] });
        if (pathname === '/api/devices/dev-1/patches' && req.method === 'GET') return json(res, 200, { patches: alertDevicePatches });
      }
      if (pathname === '/api/alerts') return json(res, 200, { alerts: [] });
      if (pathname === '/api/sites') return json(res, 200, { sites: [{ id: 'site-main', client_id: 'client-north', name: 'Primary' }, { id: 'site-remote', client_id: 'client-south', name: 'Remote site' }] });
      if (pathname === '/api/clients') return json(res, 200, { clients: [{ id: 'client-north', name: 'Acme North' }, { id: 'client-south', name: 'Acme South' }] });
      if (pathname === '/api/groups') return json(res, 200, { groups: [{ id: 'dept-ops', site_id: 'site-main', name: 'Operations' }] });
      if (pathname === '/api/chat/sessions') return json(res, 200, { sessions: [] });
      return json(res, 200, {});
    }

    if (pathname === '/auth-config.js') {
      const token = url.searchParams.get('expired') === '1' ? 'expire-token' : 'smoke-token';
      res.setHeader('Content-Type', 'text/javascript');
      res.end(`window.__API_BASE__=location.origin;addEventListener('error',(event)=>document.documentElement.dataset.smokeError=event.message);addEventListener('unhandledrejection',(event)=>document.documentElement.dataset.smokeError=String(event.reason));sessionStorage.setItem('rmm-ai-auth',${JSON.stringify(JSON.stringify({ token, user, role: 'admin', permissions }))});const route=new URLSearchParams(location.search).get('route');if(route){const timer=setInterval(()=>{const button=route==='Open navigation'?document.querySelector('[aria-label="Open navigation"]'):[...document.querySelectorAll('button')].find((el)=>el.textContent.trim()===route);if(button){button.click();clearInterval(timer)}},25)}setTimeout(()=>{document.documentElement.dataset.smokeWidth=innerWidth+':'+document.documentElement.scrollWidth},900);`);
      return;
    }

    if (pathname === '/join' || pathname === '/join/') {
      res.setHeader('Content-Type', 'text/html');
      res.end(await readFile(path.join(root, 'index.html'), 'utf8'));
      return;
    }

    if (pathname === '/authenticated/' || pathname === '/expired/') {
      const html = await readFile(path.join(root, 'index.html'), 'utf8');
      const expired = pathname === '/expired/' ? '?expired=1' : '';
      res.setHeader('Content-Type', 'text/html');
      res.end(html.replace('/config.js', '/auth-config.js' + expired));
      return;
    }

    const requested = pathname === '/' ? 'index.html' : pathname.slice(1);
    const file = path.resolve(root, requested);
    assert.ok(file.startsWith(root + path.sep));
    const info = await stat(file);
    if (!info.isFile()) throw new Error('not a file');
    res.setHeader('Content-Type', types[path.extname(file)] || 'application/octet-stream');
    res.end(await readFile(file));
  } catch {
    res.statusCode = 404;
    res.setHeader('Content-Type', 'text/plain');
    res.end('not found');
  }
});

await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
const { port } = server.address();
const baseURL = `http://127.0.0.1:${port}`;

// The console follows the browser's language, and headless Chrome takes that
// from the environment on Linux: on a pt_BR machine every assertion below read
// Portuguese and failed. The checks are written in English, so pin it.
const chromeEnv = { ...process.env, LANG: 'en_US.UTF-8', LANGUAGE: 'en_US', LC_ALL: 'en_US.UTF-8' };

function runChrome(chrome, url, width = 1280, height = 800) {
  return new Promise((resolve, reject) => {
    const child = spawn(chrome, ['--headless', '--no-sandbox', '--disable-gpu', '--lang=en-US', `--window-size=${width},${height}`, '--virtual-time-budget=1800', '--dump-dom', url], { stdio: ['ignore', 'pipe', 'pipe'], env: chromeEnv });
    let stdout = '';
    let stderr = '';
    child.stdout.on('data', (data) => { stdout += data; });
    child.stderr.on('data', (data) => { stderr += data; });
    child.on('error', reject);
    child.on('close', (code) => resolve({ code, stdout, stderr }));
  });
}

const delay = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function freePort() {
  const probe = createServer();
  await new Promise((resolve) => probe.listen(0, '127.0.0.1', resolve));
  const { port } = probe.address();
  await new Promise((resolve) => probe.close(resolve));
  return port;
}

async function runMobileChrome(chrome, url, { width = 375, flow, preload, retryFlowOnNavigation = false } = {}) {
  const port = await freePort();
  const profile = await mkdtemp(path.join(os.tmpdir(), 'openrmm-smoke-'));
  const child = spawn(chrome, ['--headless', '--no-sandbox', '--disable-gpu', '--lang=en-US', `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'], env: chromeEnv });
  let chromeErrors = '';
  child.stderr.on('data', (data) => { chromeErrors += data; });
  let socket;
  try {
    let ready = false;
    // The first start on a cold machine can take several seconds.
    for (let attempt = 0; attempt < 400; attempt++) {
      try { ready = (await fetch(`http://127.0.0.1:${port}/json/version`)).ok; } catch {}
      if (ready || child.exitCode !== null) break;
      await delay(50);
    }
    assert.ok(ready, `Chrome DevTools did not start: ${chromeErrors}`);
    const target = await (await fetch(`http://127.0.0.1:${port}/json/new?${encodeURIComponent(url)}`, { method: 'PUT' })).json();
    socket = new WebSocket(target.webSocketDebuggerUrl);
    await new Promise((resolve, reject) => { socket.once('open', resolve); socket.once('error', reject); });
    let commandId = 0;
    const pending = new Map();
    const exceptions = [];
    socket.on('message', (raw) => {
      const message = JSON.parse(raw.toString());
      if (message.id && pending.has(message.id)) {
        const { resolve, reject } = pending.get(message.id);
        pending.delete(message.id);
        if (message.error) reject(new Error(message.error.message)); else resolve(message.result);
      } else if (message.method === 'Runtime.exceptionThrown') {
        exceptions.push(message.params.exceptionDetails.exception?.description || message.params.exceptionDetails.text);
      }
    });
    const command = (method, params = {}) => new Promise((resolve, reject) => {
      const id = ++commandId;
      pending.set(id, { resolve, reject });
      socket.send(JSON.stringify({ id, method, params }));
    });
    await command('Page.enable');
    await command('Runtime.enable');
    if (preload) await command('Page.addScriptToEvaluateOnNewDocument', { source: preload });
    const metrics = (requested) => command('Emulation.setDeviceMetricsOverride', { width: requested, height: 812, deviceScaleFactor: 1, mobile: width === 375 });
    await metrics(width);
    await command('Page.navigate', { url });
    await delay(250);
    // An early sample is not the settled page: correct until the width
    // matches, then record that width ourselves (the page's own timer can run
    // first). A phone is measured by its layout viewport, clientWidth.
    // innerWidth is the visual viewport, which Chrome widens to fit content
    // that overflows the screen, so an overflow could steer the correction and
    // then pass as the right width.
    const viewport = width === 375 ? 'document.documentElement.clientWidth' : 'innerWidth';
    let requested = width;
    for (let attempt = 0; attempt < 3; attempt++) {
      const reading = await command('Runtime.evaluate', { expression: viewport, returnByValue: true });
      const actual = reading.result.value;
      if (actual === width) break;
      if (!Number.isFinite(actual)) break;
      requested += width - actual;
      await metrics(requested);
      await delay(100);
    }
    await delay(1750);
    await command('Runtime.evaluate', {
      expression: `document.documentElement.dataset.smokeWidth=${viewport}+":"+document.documentElement.scrollWidth`,
      returnByValue: true,
    });
    if (flow) {
      const expression = `(${flow.toString()})()`;
      // Leaving the page for the provider ends the evaluation with a protocol
      // error: run the flow again on the page that comes back. An exception from
      // the flow itself is a failure, so it is reported and never retried.
      let result;
      for (let navigations = 0; !result; navigations++) {
        try {
          result = await command('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
        } catch (error) {
          if (!retryFlowOnNavigation || navigations === 5) throw error;
          for (let attempt = 0; attempt < 100; attempt++) {
            const state = await command('Runtime.evaluate', { expression: 'document.readyState', returnByValue: true }).catch(() => null);
            if (state?.result.value === 'complete') break;
            await delay(50);
          }
        }
      }
      assert.equal(result.exceptionDetails, undefined, JSON.stringify(result.exceptionDetails));
      assert.equal(result.result.value, true, 'browser rule flow did not finish');
    }
    const evaluated = await command('Runtime.evaluate', { expression: 'document.documentElement.outerHTML', returnByValue: true });
    return { code: 0, stdout: evaluated.result.value, stderr: exceptions.join('\n') };
  } finally {
    if (socket?.readyState === WebSocket.OPEN) socket.close();
    child.kill('SIGTERM');
    await new Promise((resolve) => child.once('close', resolve));
    await rm(profile, { recursive: true, force: true });
  }
}

// Actual browser interactions against the bundled console and HTTP fixture.
// This script starts listeners and is run only by the CI smoke step.
async function listPagingSearchBrowserFlow() {
  const wait = async (fn, label = '') => {
    for (let i = 0; i < 160; i++) {
      const value = fn();
      if (value) return value;
      await new Promise((r) => setTimeout(r, 50));
    }
    throw new Error('List paging E2E timed out: ' + label);
  };
  const navBtn = (text) => [...document.querySelectorAll('aside button')].find((el) => el.textContent.trim().startsWith(text));
  const typeIn = (el, value) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(el, value);
    el.dispatchEvent(new Event('input', { bubbles: true }));
  };
  const choose = (el, value) => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(el, value);
    el.dispatchEvent(new Event('change', { bubbles: true }));
  };
  const verifyScreen = async (navLabel, pagerName, searchPlaceholder, needleText, extraTab, emptyText = 'No matches', settled) => {
    (await wait(() => navBtn(navLabel), 'nav ' + navLabel)).click();
    if (extraTab) {
      (await wait(() => [...document.querySelectorAll('main button')].find((el) => el.textContent.trim() === extraTab), 'tab ' + extraTab)).click();
    }
    const pager = () => document.querySelector(`[data-pager="${pagerName}"]`);
    await wait(() => pager()?.textContent.includes('1–100') && pager()?.textContent.includes('125'), pagerName + ' page 1');
    pager().querySelector('button[title="Next page"]').click();
    await wait(() => pager()?.textContent.includes('101–125') && document.body.textContent.includes(needleText), pagerName + ' page 2');
    if (settled) {
      await wait(settled, pagerName + ' settled');
      await wait(() => pager()?.textContent.includes('101–125'), pagerName + ' page 2 kept');
    }
    choose(pager().querySelector('select'), '50');
    await wait(() => pager()?.textContent.includes('1–50') && pager()?.textContent.includes('Page 1 of 3'), pagerName + ' page size 50');
    const input = await wait(() => document.querySelector(`input[placeholder*="${searchPlaceholder}"]`), pagerName + ' search input');
    typeIn(input, needleText);
    await wait(() => !pager() && document.body.textContent.includes(needleText), pagerName + ' filtered');
    typeIn(input, 'no-such-row-ever');
    await wait(() => !pager() && document.body.textContent.includes(emptyText), pagerName + ' empty search');
    typeIn(input, '');
    await wait(() => pager()?.textContent.includes('1–50'), pagerName + ' restored');
  };

  // The view choice appears once sites or groups have loaded.
  const fleetViewChoice = () => document.querySelector('main [role="group"][aria-label="View"]');
  await verifyScreen('Devices', 'devices', 'Search hostname', 'ZNeedleDevice-121', undefined, 'No devices match', fleetViewChoice);
  await verifyScreen('Jobs', 'jobs', 'Search jobs', 'NeedleJob');
  await verifyScreen('Checks', 'checks', 'Search checks', 'NeedleCheck');
  await verifyScreen('Scheduled tasks', 'tasks', 'Search scheduled tasks', 'NeedleTask');
  await verifyScreen('Policies', 'policies', 'Search policies', 'NeedlePolicy');
  await verifyScreen('Scripts', 'scripts', 'Search scripts', 'NeedleScript');
  await verifyScreen('Patches', 'patch-policies', 'Search patch policies', 'NeedlePatchPol', 'Policies');

  // Clients & Sites -> site devices pagination using existing Clients search (no duplicate input)
  (await wait(() => navBtn('Clients & Sites'), 'nav Clients & Sites')).click();
  (await wait(() => [...document.querySelectorAll('main button')].find((el) => el.textContent.includes('Paged HQ')), 'select Paged HQ')).click();
  const sitePager = () => document.querySelector('[data-pager="site-devices"]');
  await wait(() => sitePager()?.textContent.includes('1–100') && sitePager()?.textContent.includes('125'), 'site-devices page 1');
  if (document.querySelector('input[placeholder*="Search hostname"]')) throw new Error('Clients & Sites must not render a duplicate device search input');
  sitePager().querySelector('button[title="Next page"]').click();
  await wait(() => sitePager()?.textContent.includes('101–125') && document.body.textContent.includes('ZNeedleDevice-121'), 'site-devices page 2');
  choose(sitePager().querySelector('select'), '50');
  await wait(() => sitePager()?.textContent.includes('1–50') && sitePager()?.textContent.includes('Page 1 of 3'), 'site-devices page size 50');
  const siteSearch = await wait(() => document.querySelector('input[placeholder*="Search client, site or device"]'), 'clients search input');
  typeIn(siteSearch, 'ZNeedleDevice-121');
  await wait(() => !sitePager() && document.body.textContent.includes('ZNeedleDevice-121'), 'site-devices filtered hides pager');
  typeIn(siteSearch, '');
  await wait(() => sitePager()?.textContent.includes('1–50'), 'site-devices restored');

  document.documentElement.dataset.listPagingE2e = 'passed';
  return true;
}

async function deviceLinkBrowserFlow() {
  const mode = sessionStorage.getItem('__deviceLinkAuthMode') || 'password';
  // Set just before leaving for the provider. On the way back the console may
  // already have opened the device and cleaned the address.
  const returned = sessionStorage.getItem('__deviceLinkLeft') === 'yes';
  const wait = async (fn, label) => {
    for (let i = 0; i < 160; i++) {
      const value = fn();
      if (value) return value;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    throw new Error('Device link E2E timed out: ' + label);
  };
  const button = (label, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === label);
  const input = (selector, value) => {
    const element = document.querySelector(selector);
    if (!element) throw new Error('Device link E2E missing input ' + selector);
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  };
  const initial = new URL(location.href);
  const expectedId = 'abcdef01-2345-4678-9abc-def012345678';
  if (initial.searchParams.get('keep') !== 'yes') throw new Error('sign-in dropped the other query parameter');
  if (!returned) {
    if (initial.searchParams.get('device')?.toLowerCase() !== expectedId) throw new Error('the sign-in page did not retain the device link');
    await wait(() => document.body.textContent.includes('Sign in to your instance'), 'sign-in screen');
    input('[autocomplete="username"]', mode === 'oidc' ? 'device-link-sso' : 'device-link-operator');
    if (mode === 'oidc') sessionStorage.setItem('__deviceLinkLeft', 'yes');
    button('Continue')?.click();
  }
  if (mode !== 'oidc') {
    await wait(() => document.querySelector('[autocomplete="current-password"]'), 'password screen');
    input('[autocomplete="current-password"]', 'fixture-password');
    button('Sign in')?.click();
    if (mode === 'totp') {
      await wait(() => document.querySelector('input[placeholder="123456 or xxxxx-xxxxx"]'), 'TOTP prompt');
      input('input[placeholder="123456 or xxxxx-xxxxx"]', '123456');
      button('Sign in')?.click();
    }
  }
  const panel = await wait(() => {
    const found = [...document.querySelectorAll('.fixed.inset-0')].find((el) => [...el.querySelectorAll('h2')].some((h) => h.textContent === 'DEVICE-LINK-SMOKE'));
    return found;
  }, `device detail after ${mode} sign-in`);
  if (panel.querySelector('h2')?.textContent !== 'DEVICE-LINK-SMOKE') throw new Error('linked detail panel did not contain the expected device');
  await wait(() => !new URL(location.href).searchParams.has('device') && new URL(location.href).searchParams.get('keep') === 'yes' && !sessionStorage.getItem('rmm-pending-device-link'), 'URL and pending id cleaned');
  const closeArea = panel;
  const close = [...closeArea.querySelectorAll('button')].find((el) => !el.textContent.trim());
  if (!close) throw new Error('device panel close button missing');
  close.click();
  await wait(() => ![...document.querySelectorAll('h2')].some((el) => el.textContent === 'DEVICE-LINK-SMOKE'), 'panel close');
  button('Dashboard', document.querySelector('aside')).click();
  await wait(() => document.body.textContent.includes('Fleet health at a glance'), 'dashboard navigation');
  button('Devices', document.querySelector('aside')).click();
  await wait(() => document.body.textContent.includes('3 agents · 2 online'), 'return to Devices');
  if ([...document.querySelectorAll('h2')].some((el) => el.textContent === 'DEVICE-LINK-SMOKE')) throw new Error('closed device panel reopened after navigation');
  sessionStorage.setItem('rmm-pending-device-link', expectedId);
  document.querySelector('[aria-label="Sign out"]')?.click();
  await wait(() => document.body.textContent.includes('Sign in to your instance'), 'signed out');
  if (sessionStorage.getItem('rmm-pending-device-link')) throw new Error('sign out retained the pending device id');
  document.documentElement.dataset.deviceLinkE2e = 'passed';
  return true;
}

// The provider refuses the first sign-in and the browser comes back without the
// link in its address: the copy kept by the tab still opens the device.
async function refusedDeviceLinkBrowserFlow() {
  const wait = async (fn, label) => { for (let i = 0; i < 160; i++) { const value = fn(); if (value) return value; await new Promise((resolve) => setTimeout(resolve, 50)); } throw new Error('Refused device link E2E timed out: ' + label); };
  const attempt = Number(sessionStorage.getItem('__deviceLinkAttempt') || 0);
  if (attempt < 2) {
    // The button shows that the page knows single sign-on is on; before that,
    // Continue asks for a password instead of leaving for the provider.
    await wait(() => document.querySelector('[autocomplete="username"]') && document.body.textContent.includes('Single sign-on'), 'sign-in screen');
    if (attempt === 1) {
      await wait(() => document.body.textContent.includes('Your identity provider declined the sign-in.'), 'refusal message');
      if (new URL(location.href).searchParams.has('device')) throw new Error('the refused sign-in was meant to come back without the link');
    }
    const element = document.querySelector('[autocomplete="username"]');
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, 'device-link-sso');
    element.dispatchEvent(new Event('input', { bubbles: true }));
    sessionStorage.setItem('__deviceLinkAttempt', String(attempt + 1));
    [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === 'Continue').click();
    await wait(() => false, 'leaving for the provider');
  }
  await wait(() => [...document.querySelectorAll('.fixed.inset-0 h2')].some((el) => el.textContent === 'DEVICE-LINK-SMOKE'), 'device detail after the second sign-in');
  if (sessionStorage.getItem('rmm-pending-device-link')) throw new Error('the pending device id outlived its use');
  document.documentElement.dataset.deviceLinkE2e = 'passed';
  return true;
}

async function missingDeviceLinkBrowserFlow() {
  const wait = async (fn, label) => {
    for (let i = 0; i < 160; i++) {
      const value = fn();
      if (value) return value;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    throw new Error('Missing device link E2E timed out: ' + label);
  };
  const panel = await wait(() => [...document.querySelectorAll('.fixed.inset-0')].find((el) => el.textContent.includes('Could not load')), 'generic load failure in device panel');
  const failure = [...panel.querySelectorAll('*')].find((el) => el.childElementCount === 0 && el.textContent.trim() === 'Could not load');
  const close = [...panel.querySelectorAll('button')].find((el) => el.textContent.trim() === 'Close');
  if (!failure || !close) throw new Error('device panel did not show the generic, closable failure');
  close.click();
  await wait(() => !document.body.textContent.includes('Could not load'), 'failure close');
  document.documentElement.dataset.deviceLinkError = failure.textContent.trim();
  document.documentElement.dataset.deviceLinkMissingE2e = 'passed';
  return true;
}

async function malformedDeviceLinkBrowserFlow() {
  for (let i = 0; i < 160 && !document.querySelector('aside'); i++) await new Promise((resolve) => setTimeout(resolve, 50));
  if (!document.body.textContent.includes('Fleet health at a glance')) throw new Error('malformed device link did not open the dashboard');
  if (document.querySelector('h2')) throw new Error('malformed device link opened a panel');
  return true;
}

async function stalePendingDeviceLinkBrowserFlow() {
  const wait = async (fn, label) => { for (let i = 0; i < 160; i++) { const value = fn(); if (value) return value; await new Promise((resolve) => setTimeout(resolve, 50)); } throw new Error('stale device link: ' + label); };
  const button = (label) => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === label);
  const input = (selector, value) => { const element = document.querySelector(selector); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, value); element.dispatchEvent(new Event('input', { bubbles: true })); };
  await wait(() => document.body.textContent.includes('Sign in to your instance'), 'sign-in screen');
  input('[autocomplete="username"]', 'device-link-operator'); button('Continue')?.click();
  await wait(() => document.querySelector('[autocomplete="current-password"]'), 'password screen');
  input('[autocomplete="current-password"]', 'fixture-password'); button('Sign in')?.click();
  await wait(() => document.body.textContent.includes('Fleet health at a glance'), 'dashboard after invalid device link');
  if (document.querySelector('.fixed.inset-0 h2')) throw new Error('invalid link restored a stale device panel');
  if (sessionStorage.getItem('rmm-pending-device-link')) throw new Error('invalid link did not remove stale pending id');
  document.documentElement.dataset.deviceLinkE2e = 'passed';
  return true;
}

// Choosing another account drops the link: whoever signs in next starts at the dashboard.
async function anotherAccountDeviceLinkBrowserFlow() {
  const wait = async (fn, label) => { for (let i = 0; i < 160; i++) { const value = fn(); if (value) return value; await new Promise((resolve) => setTimeout(resolve, 50)); } throw new Error('Another account E2E timed out: ' + label); };
  const button = (label) => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === label);
  const input = (selector, value) => { const element = document.querySelector(selector); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, value); element.dispatchEvent(new Event('input', { bubbles: true })); };
  const identify = async (username) => {
    await wait(() => document.querySelector('[autocomplete="username"]'), 'sign-in screen');
    input('[autocomplete="username"]', username); button('Continue').click();
    await wait(() => document.querySelector('[autocomplete="current-password"]'), 'password screen');
  };
  await identify('first-operator');
  if (!sessionStorage.getItem('rmm-pending-device-link')) throw new Error('the link was not kept for the first account');
  button('Use another account').click();
  await identify('second-operator');
  if (new URL(location.href).searchParams.has('device') || sessionStorage.getItem('rmm-pending-device-link')) throw new Error('the link outlived the change of account');
  input('[autocomplete="current-password"]', 'fixture-password'); button('Sign in').click();
  await wait(() => document.body.textContent.includes('Fleet health at a glance'), 'dashboard');
  if (document.querySelector('.fixed.inset-0 h2')) throw new Error('the second account opened the first one\'s device');
  document.documentElement.dataset.deviceLinkE2e = 'passed';
  return true;
}

async function accountLinkPrecedenceBrowserFlow() {
  const kind = sessionStorage.getItem('__accountLinkKind');
  for (let i = 0; i < 160; i++) {
    const url = new URL(location.href);
    if (!url.searchParams.has('device') && !document.querySelector('.fixed.inset-0 h2')) break;
    await new Promise((resolve) => setTimeout(resolve, 50));
  }
  const url = new URL(location.href);
  if (url.searchParams.has('device')) throw new Error(`${kind} link retained the device query`);
  if (sessionStorage.getItem('rmm-pending-device-link')) throw new Error(`${kind} link retained a pending device id`);
  if (document.querySelector('.fixed.inset-0 h2')) throw new Error(`${kind} link opened a device panel`);
  if (kind === 'reset' && !document.querySelector('input[autocomplete="new-password"]')) throw new Error('reset link did not open the password reset screen');
  if (kind === 'verify-email' && !document.body.textContent.includes('Confirm your address')) throw new Error('verification link did not open the email verification screen');
  return true;
}

async function joinLinkPrecedenceBrowserFlow() {
  for (let i = 0; i < 160 && !document.body.textContent; i++) await new Promise((resolve) => setTimeout(resolve, 50));
  if (document.querySelector('.fixed.inset-0 h2')) throw new Error('join link opened a device panel');
  if (!document.body.textContent.includes('Remote support')) throw new Error('guest join screen did not render for the join link');
  if (document.body.textContent.includes('Fleet health at a glance') || document.body.textContent.includes('Sign in to your instance')) throw new Error('join link did not take precedence over the device link');
  return true;
}

async function parentRuleOverrideBrowserFlow() {
  const wait = async (fn) => { for (let i=0;i<150;i++) { const x=fn(); if(x) return x; await new Promise((r)=>setTimeout(r,50)); } throw new Error('Parent override timed out: '+fn); };
  const button = (text, root=document) => [...root.querySelectorAll('button')].find((el)=>el.textContent.trim()===text);
  const choose = (el,value) => { Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype,'value').set.call(el,value); el.dispatchEvent(new Event('change',{bubbles:true})); };
  (await wait(()=>button('Checks'))).click();
  (await wait(()=>button('New check'))).click();
  choose(await wait(()=>[...document.querySelectorAll('select')].find((el)=>[...el.options].some((o)=>o.value==='connectivity'))),'connectivity');
  (await wait(()=>button('Add a policy or device…'))).click();
  (await wait(()=>button('AI workstations (policy)'))).click();
  const label = await wait(()=>[...document.querySelectorAll('label')].find((el)=>el.textContent.includes('Replace the parent rule for Client/Site')));
  label.querySelector('button').click();
  const enabled=[...document.querySelectorAll('label')].find((el)=>el.textContent.trim()==='Enabled'); enabled.querySelector('button').click();
  const name=document.querySelector('input[placeholder="Device connectivity"]');
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(name,'Site explicit exception');name.dispatchEvent(new Event('input',{bubbles:true}));
  (await wait(()=>button('Create check')&&!button('Create check').disabled&&button('Create check'))).click();
  await wait(()=>!button('Create check'));
  (await wait(()=>[...document.querySelectorAll('tr')].find((el)=>el.textContent.includes('Site explicit exception')))).click();
  (await wait(()=>button('Edit'))).click();
  (await wait(()=>button('Save check')&&!button('Save check').disabled&&button('Save check'))).click();
  await wait(()=>!button('Save check'));
  (await wait(()=>button('Policies'))).click();
  (await wait(()=>[...document.querySelectorAll('button')].find((el)=>el.textContent.includes('AI workstations')))).click();
  (await wait(()=>button('Activate'))).click();
  const review=await wait(()=>[...document.querySelectorAll('[role="dialog"]')].find((d)=>(d.getAttribute('aria-label')||'').startsWith('Review and activate')));
  await wait(()=>review.textContent.includes('Replace the parent rule for Client/Site') && review.textContent.includes('override_parent'));
  document.documentElement.dataset.parentOverrideE2e='passed'; return true;
}

async function scopedParentRuleBrowserFlow() {
  const wait=async(fn)=>{for(let i=0;i<150;i++){const x=fn();if(x)return x;await new Promise((r)=>setTimeout(r,50));}throw new Error('Scoped override timed out: '+fn);};
  (await wait(()=>[...document.querySelectorAll('button')].find((el)=>el.textContent.trim()==='Checks'))).click();
  const row=await wait(()=>[...document.querySelectorAll('tr')].find((el)=>el.textContent.includes('Site explicit exception')));
  if(!row.querySelector('button')?.disabled)throw new Error('Scoped rule toggle was not disabled');
  row.click();
  await wait(()=>document.body.textContent.includes('Explicit parent rule replacement'));
  if([...document.querySelectorAll('button')].some((el)=>el.textContent.trim()==='Edit'))throw new Error('Scoped rule edit was offered');
  document.documentElement.dataset.scopedOverrideE2e='passed';return true;
}

async function alertRulesBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) {
      const result = fn();
      if (result) return result;
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
    throw new Error('Alert rule E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const choose = (element, value) => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('change', { bubbles: true }));
  };
  (await wait(() => button('Checks'))).click();
  (await wait(() => button('New check'))).click();
  const type = await wait(() => [...document.querySelectorAll('select')].find((el) => [...el.options].some((o) => o.value === 'connectivity')));
  choose(type, 'connectivity');
  (await wait(() => button('Add a policy or device…'))).click();
  (await wait(() => button('SMOKE-PC'))).click();
  const mode = await wait(() => [...document.querySelectorAll('select')].find((el) => [...el.options].some((o) => o.value === 'ignore')));
  choose(mode, 'ignore');
  (await wait(() => button('Create check') && !button('Create check').disabled && button('Create check'))).click();
  await wait(() => !button('Create check'));
  (await wait(() => button('Fleet defaults'))).click();
  const delayInput = await wait(() => document.querySelector('input[max="10080"]'));
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(delayInput, '30');
  delayInput.dispatchEvent(new Event('input', { bubbles: true }));
  delayInput.dispatchEvent(new Event('change', { bubbles: true }));
  (await wait(() => button('Save'))).click();
  await wait(() => !document.querySelector('input[max="10080"]'));
  (await wait(() => button('Users & Settings'))).click();
  const card = await wait(() => [...document.querySelectorAll('div')].find((el) => el.textContent.trim() === 'Email notifications')?.closest('.max-w-2xl'));
  const ruleMode = await wait(() => card.querySelector('select'));
  choose(ruleMode, 'selected');
  const labels = await wait(() => card.querySelectorAll('label').length > 1 && card.querySelectorAll('label'));
  const defaults = [...labels].find((el) => el.textContent.includes('Include built-in alerts'));
  defaults.querySelector('button').click();
  const rule = [...labels].find((el) => el.textContent.includes('Device connectivity'));
  if (!rule) throw new Error('Created rule missing from email preferences');
  rule.querySelector('button').click();
  const list = await wait(() => document.getElementById('notification-custom-rules'));
  const rows = list.querySelectorAll('label');
  if (rows.length < 60 || list.scrollHeight <= list.clientHeight) throw new Error('Large rule list must scroll');
  if (list.clientHeight > rows[0].getBoundingClientRect().height * 5 + 2) throw new Error('More than five rule rows visible');
  const search = card.querySelector('input[aria-controls="notification-custom-rules"]');
  const filter = (value) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(search, value);
    search.dispatchEvent(new Event('input', { bubbles: true }));
    search.dispatchEvent(new Event('change', { bubbles: true }));
  };
  filter('MONITOR 60');
  await wait(() => list.querySelectorAll('label').length === 1);
  list.querySelector('label button').click();
  filter('no matching monitor');
  await wait(() => list.querySelectorAll('label').length === 0);
  filter('');
  await wait(() => list.querySelectorAll('label').length > 60);
  (await wait(() => button('Save', card))).click();
  await wait(() => document.body.textContent.includes('Notification settings saved'));
  document.documentElement.dataset.alertRulesE2e = 'passed';
  return true;
}

async function scriptVariablesBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Script variables E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const change = (element, value) => {
    const prototype = element instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true })); element.dispatchEvent(new Event('change', { bubbles: true }));
  };
  (await wait(() => button('Scripts'))).click();
  (await wait(() => document.getElementById('scripts-tab-variables'))).click();
  (await wait(() => button('New variable'))).click();
  const definition = await wait(() => document.querySelector('[role="dialog"][aria-label="Script variables"]'));
  change(definition.querySelector('input[aria-label="Name"]'), 'customerKey');
  definition.querySelector('input[type="checkbox"]').click();
  (await wait(() => button('Save', definition) && !button('Save', definition).disabled && button('Save', definition))).click();
  await wait(() => !document.contains(definition));
  // 200 variables: a bounded scroll area, a counter, search and the secret filter.
  const list = await wait(() => document.getElementById('script-variables-list'));
  await wait(() => list.querySelectorAll('button[aria-expanded]').length === 200);
  if (list.scrollHeight <= list.clientHeight) throw new Error('The variables list must scroll');
  if (!document.body.textContent.includes('200 of 200 variables')) throw new Error('Variable counter missing');
  change(document.querySelector('select[aria-label="Filter variables"]'), 'secret');
  await wait(() => document.getElementById('script-variables-list')?.querySelectorAll('button[aria-expanded]').length === 101);
  // The proposal from an assistant: the review filter shows it, Approve accepts it.
  change(document.querySelector('select[aria-label="Filter variables"]'), 'pending');
  await wait(() => document.getElementById('script-variables-list')?.querySelectorAll('button[aria-expanded]').length === 1);
  button('Approve', document.getElementById('script-variables-list')).click();
  // Approve opens the review; the proposal is approved from inside it.
  const variableReview = await wait(() => [...document.querySelectorAll('[role="dialog"]')].find((d) => (d.getAttribute('aria-label') || '').startsWith('Approve the variable')));
  if (!variableReview.textContent.includes('mcp:claude')) throw new Error('The variable review does not name its proposer');
  button('Approve', variableReview).click();
  await wait(() => !document.getElementById('script-variables-list'));
  change(document.querySelector('select[aria-label="Filter variables"]'), 'all');
  change(document.querySelector('input[aria-label="Search variables…"]'), 'CUSTOMERKEY');
  await wait(() => document.getElementById('script-variables-list')?.querySelectorAll('button[aria-expanded]').length === 1);
  // Values open on demand.
  const row = document.getElementById('script-variables-list').querySelector('button[aria-expanded]');
  if (row.getAttribute('aria-expanded') !== 'false') throw new Error('Values must start closed');
  row.click();
  (await wait(() => button('Set a value'))).click();
  const dialog = await wait(() => document.querySelector('[role="dialog"][aria-label="Value"]'));
  const input = dialog.querySelector('input[type="password"]');
  if (!input || input.value !== '') throw new Error('Secret must start blank in a password field');
  change(input, 'q7X');
  (await wait(() => button('Save', dialog) && !button('Save', dialog).disabled && button('Save', dialog))).click();
  await wait(() => !document.contains(dialog) && document.body.textContent.includes('Stored (hidden)'));
  if (document.body.textContent.includes('q7X')) throw new Error('Secret rendered after save');
  document.getElementById('scripts-tab-library').click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.includes('Proposed cleanup') && el.textContent.includes('Awaiting review')))).click();
  await wait(() => document.querySelector('[role="note"]')?.textContent.includes('mcp:claude'));
  if (button('Run on device')) throw new Error('A proposed script offered Run on device');
  (await wait(() => button('Approve'))).click();
  const scriptReview = await wait(() => [...document.querySelectorAll('[role="dialog"]')].find((d) => (d.getAttribute('aria-label') || '').startsWith('Review and approve the script')));
  if (!scriptReview.textContent.includes('find /tmp -mtime +7 -delete')) throw new Error('The script review does not show the script');
  button('Approve', scriptReview).click();
  await wait(() => !button('Approve') && !document.querySelector('[role="note"]'));
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.includes('Variable installer')))).click();
  // The editor's picker: bounded to five rows, searchable, selection shown as a chip.
  const picker = await wait(() => document.getElementById('script-variable-picker'));
  await wait(() => picker.querySelectorAll('input[type="checkbox"]').length === 200);
  if (picker.scrollHeight <= picker.clientHeight) throw new Error('The variable picker must scroll');
  if (picker.clientHeight > picker.querySelector('label').getBoundingClientRect().height * 5 + 2) throw new Error('More than five picker rows visible');
  change(document.querySelector('input[aria-controls="script-variable-picker"]'), 'customerkey');
  await wait(() => picker.querySelectorAll('input[type="checkbox"]').length === 1);
  const label = await wait(() => [...picker.querySelectorAll('label')].find((el) => el.textContent.includes('customerKey') && el.querySelector('input[type="checkbox"]')));
  label.querySelector('input').click();
  change(document.querySelector('input[aria-controls="script-variable-picker"]'), 'nothing like this');
  await wait(() => picker.querySelectorAll('input[type="checkbox"]').length === 0);
  await wait(() => [...document.querySelectorAll('button')].some((el) => el.getAttribute('aria-label') === 'Remove: customerKey'));
  (await wait(() => button('Save script'))).click();
  await wait(() => !button('Save script'));
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.includes('Variable installer') && el.textContent.includes('Script variables')))).click();
  (await wait(() => button('Run on device'))).click();
  const device = await wait(() => [...document.querySelectorAll('select')].find((el) => [...el.options].some((o) => o.value === 'dev-1')));
  change(device, 'dev-1');
  (await wait(() => button('Create job') && !button('Create job').disabled && button('Create job'))).click();
  await wait(() => !button('Create job'));
  document.documentElement.dataset.scriptVariablesE2e = 'passed'; return true;
}

// A parameter's list of values typed into a new script one key at a time, as a
// person types it: React re-renders the field after every key, which is where
// a comma or a space used to vanish. Leaving the field tidies the list; the
// parsed list is what the script is created with (checked against the request).
async function scriptParamValuesBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Script parameter values E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const set = (element, value) => {
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(element), 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  };
  (await wait(() => button('Scripts'))).click();
  (await wait(() => button('New script'))).click();
  const name = await wait(() => document.querySelector('input[placeholder="Disk cleanup"]'));
  const drawer = name.closest('.fixed.inset-0');
  set(name, 'Maintenance mode');
  set(drawer.querySelector('textarea'), 'echo "$OPENRMM_PARAM_MODE"');
  button('Add parameter', drawer).click();
  set(await wait(() => drawer.querySelector('input[placeholder="name"]')), 'mode');
  const values = drawer.querySelector('input[placeholder="value1, value2"]');
  const typed = ' remote ,maintenance,, two words ,';
  for (const key of typed) {
    set(values, values.value + key);
    await new Promise((r) => setTimeout(r, 0));
  }
  if (values.value !== typed) throw new Error('The typed list was rewritten while typing: ' + JSON.stringify(values.value));
  values.dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
  await wait(() => values.value === 'remote, maintenance, two words');
  button('Create script', drawer).click();
  await wait(() => !document.contains(drawer));
  document.documentElement.dataset.scriptParamValuesE2e = 'passed'; return true;
}

// The device page's Run script tab, filled from a saved script with script
// variables (the previous flow bound customerKey to it): unedited, the job runs
// the saved script by id, so the variables go with it; an edit turns it into a
// copy, which the form calls out, and Undo edits brings the run by id back. The
// smoke user may bind variables, so the edited copy keeps the script's names
// and goes as a one-off job that asks for them.
async function deviceLibraryRunBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Device library run E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const change = (element, value) => {
    const prototype = element instanceof HTMLSelectElement ? HTMLSelectElement.prototype : element instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true })); element.dispatchEvent(new Event('change', { bubbles: true }));
  };
  const bound = () => document.querySelector('[data-run="library"]');
  const edited = () => document.querySelector('[data-run="edited"]');
  (await wait(() => button('Devices'))).click();
  (await wait(() => [...document.querySelectorAll('tbody tr')].find((tr) => tr.textContent.includes('SMOKE-PC')))).click();
  (await wait(() => button('Run script'))).click();
  // The saved script is picked from the searchable library picker.
  const pickLibraryScript = async () => {
    (await wait(() => button('Start from a saved script…'))).click();
    (await wait(() => button('Variable installer'))).click();
  };
  await pickLibraryScript();
  await wait(() => bound()?.textContent.includes('Variable installer'));
  const editor = await wait(() => [...document.querySelectorAll('textarea')].find((el) => el.value.includes('customerKey')));
  change(editor, editor.value + '\necho edited');
  await wait(() => edited() && !bound());
  if (!edited().textContent.includes('Variable installer')) throw new Error('The edited notice does not name the script');
  // The smoke user may bind variables: the edited copy keeps the script's names.
  if (!document.querySelector('[data-run="variables"]')?.textContent.includes('customerKey')) throw new Error('An edited copy lost its variables for a binder');
  (await wait(() => button('Undo edits'))).click();
  await wait(() => bound() && !edited());
  const create = 'Create approval-gated job';
  // First the edited copy, as a one-off job with the variable; then the saved script, by id.
  const again = await wait(() => [...document.querySelectorAll('textarea')].find((el) => el.value.includes('customerKey')));
  change(again, again.value + '\necho edited');
  await wait(() => edited());
  (await wait(() => button(create) && !button(create).disabled && button(create))).click();
  await wait(() => !edited());
  (await wait(() => button('Run script'))).click();
  await pickLibraryScript();
  await wait(() => bound());
  (await wait(() => button(create) && !button(create).disabled && button(create))).click();
  await wait(() => !bound());
  document.documentElement.dataset.deviceLibraryRunE2e = 'passed'; return true;
}

async function servicesAndRemoteSettingsBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Services/settings E2E timed out: ' + fn.toString());
  };
  const button = (text) => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const change = (element, value) => {
    const prototype = element instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
    element.dispatchEvent(new Event('change', { bubbles: true }));
  };
  (await wait(() => button('Checks'))).click();
  for (const [kind, service] of [['linuxservice', 'sshd.service'], ['macservice', 'system/com.apple.notifyd']]) {
    (await wait(() => button('New check'))).click();
    const type = await wait(() => [...document.querySelectorAll('select')].find((el) => [...el.options].some((o) => o.value === kind)));
    change(type, kind);
    const input = await wait(() => document.querySelector('input[placeholder="' + service + '"]'));
    change(input, service);
    if (kind === 'macservice') {
      const state = await wait(() => [...document.querySelectorAll('select')].find((el) => [...el.options].some((o) => o.value === 'loaded')));
      change(state, 'loaded');
    }
    (await wait(() => button('Add a policy or device…'))).click();
    (await wait(() => button('SMOKE-PC'))).click();
    (await wait(() => button('Create check') && !button('Create check').disabled && button('Create check'))).click();
    await wait(() => !button('Create check'));
  }
  (await wait(() => button('Users & Settings'))).click();
  (await wait(() => button('Configuration'))).click();
  const tab = (key) => document.getElementById('remote-config-tab-' + key);
  const panel = () => document.querySelector('[role="tabpanel"]:not([hidden])');
  await wait(() => tab('native'));
  const assert = (condition, message) => { if (!condition) throw new Error(message); };
  assert(panel().id === 'remote-config-panel-default', 'The default provider is the first and initial tab');
  assert(document.querySelector('[role="tab"]') === tab('default'), 'The default provider tab comes first');
  tab('native').click();
  await wait(() => panel().id === 'remote-config-panel-native');
  assert(!panel().querySelector('input[type="password"]'), 'Native does not show MeshCentral credentials');
  tab('meshcentral').click();
  await wait(() => panel().id === 'remote-config-panel-meshcentral');
  change(panel().querySelector('input[placeholder="https://mesh.example.com"]'), 'https://updated-mesh.example.invalid');
  change(panel().querySelector('input[type="password"]'), 'e2e-token-placeholder');
  tab('rustdesk').click();
  await wait(() => panel().id === 'remote-config-panel-rustdesk');
  change(panel().querySelector('select'), 'on');
  tab('default').click();
  await wait(() => panel().id === 'remote-config-panel-default');
  change(panel().querySelector('select'), 'rustdesk');
  tab('native').click();
  await wait(() => panel().id === 'remote-config-panel-native');
  const selectContaining = (value) => panel().querySelector('option[value="' + value + '"]').parentElement;
  change(selectContaining('on'), 'on');
  change(selectContaining('required'), 'required');
  tab('meshcentral').click();
  await wait(() => panel().id === 'remote-config-panel-meshcentral');
  assert(panel().querySelector('input[type="password"]').value === 'e2e-token-placeholder', 'Unsaved token survives tab navigation');
  tab('meshcentral').focus();
  tab('meshcentral').dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }));
  await wait(() => panel().id === 'remote-config-panel-default');
  assert(document.activeElement === tab('default'), 'Keyboard moves focus to selected provider');
  (await wait(() => button('Save configuration'))).click();
  await wait(() => document.body.textContent.includes('Configuration saved'));
  document.documentElement.dataset.servicesSettingsE2e = 'passed';
  return true;
}

// Policy targeting: correct a device's role, assign a policy to every Windows
// server, and leave a device out of it and put it back.
async function policyTargetingBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Policy targeting E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const choose = (element, value) => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('change', { bubbles: true }));
  };
  // The device page: Linux has no role until one is set; set it, then follow detection again.
  (await wait(() => button('Devices'))).click();
  (await wait(() => [...document.querySelectorAll('tbody tr')].find((tr) => tr.textContent.includes('SMOKE-PC')))).click();
  // The list's role filter has the same label; the device page's selector is the one that can follow detection ('').
  const roleSelect = () => [...document.querySelectorAll('select[aria-label="Role"]')].find((el) => [...el.options].some((o) => o.value === ''));
  const role = await wait(roleSelect);
  if (role.options[0].textContent !== 'Detected (Not set)') throw new Error('Linux must show that no role is detected: ' + role.options[0].textContent);
  choose(role, 'server');
  await wait(() => roleSelect()?.value === 'server' && document.body.textContent.includes('Device role saved'));
  choose(roleSelect(), '');
  await wait(() => roleSelect()?.value === '' && document.body.textContent.includes('Device role saved'));
  // The policy drawer: an assignment to every Windows server.
  (await wait(() => button('Policies'))).click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.includes('AI workstations') && el.textContent.includes('AI proposal')))).click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim().startsWith('Assignments')))).click();
  (await wait(() => button('Add an assignment…'))).click();
  (await wait(() => button('Every device (narrow it with OS and role)'))).click();
  choose(await wait(() => document.querySelector('select[aria-label="Operating system"]')), 'windows');
  choose(await wait(() => document.querySelector('select[aria-label="Device role"]')), 'server');
  (await wait(() => button('Assign') && !button('Assign').disabled && button('Assign'))).click();
  await wait(() => [...document.querySelectorAll('span.flex-1')].some((name) => name.textContent === 'Every deviceWindowsServer'));
  // Exceptions: leave SMOKE-PC out, then put it back.
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim().startsWith('Exceptions')))).click();
  await wait(() => document.body.textContent.includes('No device is left out.'));
  (await wait(() => button('Leave out a device…'))).click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === 'SMOKE-PC' && el.closest('.max-h-60')))).click();
  (await wait(() => button('Leave out') && !button('Leave out').disabled && button('Leave out'))).click();
  (await wait(() => document.querySelector('button[aria-label="Put back in the policy"]'))).click();
  await wait(() => document.body.textContent.includes('No device is left out.'));
  document.documentElement.dataset.policyTargetingE2e = 'passed';
  return true;
}

async function patchComplianceBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Patch compliance E2E timed out: ' + fn.toString());
  };
  const button = (label, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === label);
  const rows = () => [...document.querySelectorAll('tbody tr[data-agent-id]')];
  // A row's scan is an icon button, named by its aria-label.
  const scanButton = (root) => root?.querySelector('button[aria-label="Scan"]');
  const order = () => rows().map((r) => r.cells[0].textContent).join(',');
  const assert = (condition, message) => { if (!condition) throw new Error(message); };
  (await wait(() => button('Patches'))).click();
  await wait(() => rows().length === 3 && button('Description', document.querySelector('thead')));
  button('List').click();
  await wait(() => order() === 'ALPHA-WS,BETA-SRV,SMOKE-PC');
  assert(rows()[2].cells[1].title === 'Room 10', 'Description tooltip uses the device description');
  const sort = async (label, expected, direction) => {
    const header = button(label, document.querySelector('thead'));
    header.focus(); header.click();
    await wait(() => order() === expected && header.closest('th').getAttribute('aria-sort') === direction);
    assert(document.activeElement === header, 'Sort header retains keyboard focus');
  };
  await sort('Description', 'ALPHA-WS,SMOKE-PC,BETA-SRV', 'ascending');
  await sort('Description', 'SMOKE-PC,ALPHA-WS,BETA-SRV', 'descending');
  await sort('Missing', 'BETA-SRV,ALPHA-WS,SMOKE-PC', 'ascending');
  await sort('Missing', 'SMOKE-PC,ALPHA-WS,BETA-SRV', 'descending');
  await sort('Last scan', 'ALPHA-WS,SMOKE-PC,BETA-SRV', 'ascending');
  await sort('Last scan', 'SMOKE-PC,ALPHA-WS,BETA-SRV', 'descending');
  const input = document.querySelector('input[placeholder="Filter devices…"]');
  const filter = (text) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, text);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  };
  filter('ROOM 2');
  await wait(() => order() === 'ALPHA-WS');
  scanButton(rows()[0]).click();
  await wait(() => document.body.textContent.includes('Scan requested'));
  filter('BETA-SRV');
  await wait(() => order() === 'BETA-SRV');
  scanButton(rows()[0]).click();
  await wait(() => document.body.textContent.includes('Device offline'));
  document.documentElement.dataset.patchComplianceE2e = 'passed';
  return true;
}

// Alerts: a failed update's alert opens its device on Patches, where the error
// the agent reported is shown; the alert's drawer gives way to the device's.
async function alertOpenDeviceBrowserFlow() {
  const wait = async (fn) => { for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); } throw new Error('Alert to device E2E timed out: ' + fn.toString()); };
  (await wait(() => [...document.querySelectorAll('aside button, nav button')].find((el) => el.textContent.trim().startsWith('Alerts')))).click();
  (await wait(() => [...document.querySelectorAll('tbody tr')].find((tr) => tr.textContent.includes('2024-01 Security Update')))).click();
  const open = await wait(() => document.querySelector('[data-alert-open-device]'));
  if (open.textContent.trim() !== 'Open device details') throw new Error('Open device button label: ' + open.textContent);
  open.click();
  const error = await wait(() => document.querySelector('[data-patch-error]'));
  if (!error.textContent.includes('Installer exited with 0x80070643')) throw new Error('Failed update error missing: ' + error.textContent);
  const tab = [...document.querySelectorAll('button.border-b-2')].find((el) => el.textContent.trim() === 'Patches');
  if (!tab?.classList.contains('border-brand')) throw new Error('The device panel did not open on its Patches tab');
  if (document.querySelector('[data-alert-open-device]')) throw new Error('The alert drawer stayed open under the device panel');
  if (!document.body.textContent.includes('OpenSSL security update')) throw new Error('Patches tab lost the other findings');
  document.documentElement.dataset.alertOpenDeviceE2e = 'passed'; return true;
}

async function patchScanFreshnessBrowserFlow() {
  const wait = async (fn) => { for (let i = 0; i < 180; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); } throw new Error('Patch scan E2E timed out: ' + fn.toString()); };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const row = (name) => [...document.querySelectorAll('tbody tr')].find((tr) => tr.textContent.includes(name));
  const scanButton = (root) => root?.querySelector('button[aria-label="Scan"]');
  (await wait(() => button('Patches'))).click();
  await wait(() => row('SMOKE-PC') && row('LEGACY-CLEAN'));
  if (!row('SMOKE-PC').textContent.includes('Critical')) throw new Error('Known security finding hidden');
  if (!row('LEGACY-CLEAN').textContent.includes('Compliant')) throw new Error('Freshness replaced the server compliance status');
  if (!row('LEGACY-CLEAN').querySelector('[data-patch-freshness="unverified"]')) throw new Error('Legacy freshness missing');
  const refresh = [...document.querySelectorAll('label')].find((el) => el.textContent.includes('Refresh package metadata'))?.querySelector('input');
  if (!refresh) throw new Error('Fresh scan option missing'); refresh.click();
  (await wait(() => scanButton(row('SMOKE-PC')))).click();
  await wait(() => document.body.textContent.includes('patch scan already pending'));
  if (document.body.textContent.includes('Scan requested')) throw new Error('Conflict announced success');
  (await wait(() => scanButton(row('SMOKE-PC')))).click();
  await wait(() => row('SMOKE-PC')?.querySelector('[data-patch-freshness="pending"]'));
  if (!scanButton(row('SMOKE-PC')).disabled) throw new Error('Pending scan can be dispatched twice');
  // The per-device view reads the same failure and preserves the known finding.
  await new Promise((r) => setTimeout(r, 650));
  (await wait(() => button('Devices'))).click();
  (await wait(() => row('SMOKE-PC')?.textContent.includes('zoe') && row('SMOKE-PC'))).click();
  (await wait(() => { const tabs = [...document.querySelectorAll('button')].filter((el) => el.textContent.trim() === 'Patches'); return tabs.length > 1 && tabs.at(-1); })).click();
  await wait(() => document.querySelector('[data-patch-freshness="failed"]'));
  if (!document.body.textContent.includes('OpenSSL security update')) throw new Error('Failure erased known findings');
  if (!document.body.textContent.includes('Catalog refresh failed. No cached fallback was used.')) throw new Error('Failure category missing');
  if (!document.body.textContent.includes('Last verified catalog refresh')) throw new Error('Historical refresh date missing');
  // Navigate back to fleet and verify a zero-dispatch response is not success.
  (await wait(() => button('Patches'))).click();
  // The button waits for the list: a click before that does nothing.
  (await wait(() => { const scanAll = button('Scan all'); return scanAll && !scanAll.disabled && scanAll; })).click();
  await wait(() => document.body.textContent.includes('Dispatched: 0. Busy: 1. Offline: 1. Failed: 0.'));
  if (document.body.textContent.includes('Scan requested for online devices')) throw new Error('Fleet announced unconditional success');
  document.documentElement.dataset.patchScanE2e = 'passed'; return true;
}

// Same inline tree in Devices and Compliance, with real clicks and a filtered
// scan-all request that still includes devices hidden by a collapsed client.
async function fleetTreeBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Fleet tree E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...(root?.querySelectorAll('button') || [])].find((el) => el.textContent.trim() === text);
  const group = (key) => document.querySelector('[data-fleet-group="' + key + '"] button');
  const ids = () => [...document.querySelectorAll('tbody tr[data-agent-id]')].map((r) => r.dataset.agentId).join(',');
  const type = (input, text) => { Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, text); input.dispatchEvent(new Event('input', { bubbles: true })); };
  const assert = (condition, message) => { if (!condition) throw new Error(message); };
  (await wait(() => button('Devices'))).click();
  await wait(() => group('client:client-north') && group('dept:dept-ops'));
  assert(!group('dept:unassigned:site:site-remote'), 'Sites without departments do not emit an empty department row');
  assert(ids() === 'dev-2,dev-1,dev-3', 'Initially expanded devices, sorted within their departments');
  group('dept:dept-ops').click();
  await wait(() => ids() === 'dev-3');
  const input = [...document.querySelectorAll('input')].find((el) => /search/i.test(el.placeholder || ''));
  type(input, 'Operations'); await wait(() => ids() === 'dev-2,dev-1');
  type(input, ''); await wait(() => ids() === 'dev-3');
  group('dept:dept-ops').click(); await wait(() => ids() === 'dev-2,dev-1,dev-3');
  const site = group('site:site-main'); site.focus(); site.click();
  await wait(() => ids() === 'dev-3');
  assert(document.activeElement === site, 'Chevron retains focus');
  assert(!button('Inventory'), 'A group toggle does not open device details');
  type(input, 'Smoke device'); await wait(() => ids() === 'dev-1');
  type(input, ''); await wait(() => ids() === 'dev-3');
  group('site:site-main').click(); await wait(() => ids() === 'dev-2,dev-1,dev-3');
  button('Hostname', document.querySelector('thead')).click();
  await wait(() => ids() === 'dev-1,dev-2,dev-3');
  document.querySelector('[data-agent-id="dev-1"]').click();
  await wait(() => button('Inventory'));
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
  await wait(() => !button('Inventory'));
  type(input, 'Primary'); await wait(() => ids() === 'dev-1,dev-2');
  type(input, ''); await wait(() => ids() === 'dev-1,dev-2,dev-3');
  button('List').click(); await wait(() => !group('client:client-north'));
  assert(localStorage.getItem('rmm-fleet-view:user-1:devices') === 'flat', 'List choice is saved for this viewer');
  button('Organization').click(); await wait(() => group('client:client-north') && group('dept:dept-ops'));
  (await wait(() => button('Patches'))).click();
  await wait(() => document.querySelector('input[placeholder="Filter devices…"]') && group('dept:dept-ops') && button('Missing', document.querySelector('thead')));
  button('Missing', document.querySelector('thead')).click(); await wait(() => ids() === 'dev-2,dev-1,dev-3');
  button('Missing', document.querySelector('thead')).click(); await wait(() => ids() === 'dev-1,dev-2,dev-3');
  group('site:site-main').click(); await wait(() => ids() === 'dev-3');
  const patchInput = document.querySelector('input[placeholder="Filter devices…"]');
  type(patchInput, 'ROOM 2'); await wait(() => ids() === 'dev-2');
  type(patchInput, ''); await wait(() => ids() === 'dev-3');
  type(patchInput, 'Acme North'); await wait(() => ids() === 'dev-1,dev-2');
  group('client:client-north').click(); await wait(() => ids() === '');
  assert(group('client:client-north').textContent.includes('2 agents'), 'Count is based on filtered devices');
  button('Scan all').click();
  await wait(() => document.body.textContent.includes('Dispatched: 2. Busy: 0. Offline: 0. Failed: 0.'));
  document.documentElement.dataset.fleetTreeE2e = 'passed';
  return true;
}

async function notificationRoutingBrowserFlow() {
  const wait = async (fn) => { for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); } throw new Error('Routing E2E timed out: ' + fn.toString()); };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const panel = () => document.querySelector('[data-notification-routing]');
  const effective = () => panel()?.querySelector('[data-routing-effective]')?.textContent || '';
  const choose = (value) => { const select = panel().querySelector('select'); Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(select, value); select.dispatchEvent(new Event('change', { bubbles: true })); };
  const pick = (name) => [...panel().querySelectorAll('label')].find((el) => el.textContent.includes(name)).querySelector('input').click();
  const open = async (scope) => { (await wait(() => document.querySelector('[data-routing-actions="' + scope + '"]'))).click(); (await wait(() => button('Alert email recipients'))).click(); await wait(panel); };
  (await wait(() => button('Clients & Sites'))).click();
  await open('client:routing-client');
  choose('selected'); await wait(() => panel().querySelector('input[type="checkbox"]')); pick('Alice');
  button('Save', panel()).click(); await wait(() => effective().includes('Selection from Routing client'));
  button('Close').click(); await wait(() => !panel());
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim().startsWith('Routing office')))).click();
  await open('site:routing-site');
  if (panel().querySelector('select').value !== 'inherit' || !effective().includes('alice@example.test')) throw new Error('Site did not inherit Client selection');
  choose('selected'); await wait(() => panel().querySelector('input[type="checkbox"]')); pick('Bob');
  button('Save', panel()).click(); await wait(() => panel().querySelector('[role="alert"]')?.textContent.includes('Someone changed'));
  if (![...panel().querySelectorAll('label')].find((el) => el.textContent.includes('Bob')).querySelector('input').checked) throw new Error('Conflict lost selected recipient');
  button('Reload saved configuration', panel()).click(); await wait(() => panel()?.querySelector('select')?.value === 'inherit');
  choose('selected'); await wait(() => panel().querySelector('input[type="checkbox"]')); pick('Bob');
  button('Save', panel()).click(); await wait(() => effective().includes('Selection from Routing office') && effective().includes('bob@example.test'));
  if (effective().includes('alice@example.test')) throw new Error('Site selection added to rather than replaced Client');
  choose('inherit'); button('Save', panel()).click(); await wait(() => effective().includes('Selection from Routing client') && effective().includes('alice@example.test'));
  document.documentElement.dataset.notificationRoutingE2e = 'passed'; return true;
}

async function patchPolicyPickersBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Patch policy pickers E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const type = (element, value) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  };
  const options = () => [...document.querySelectorAll('.max-h-60 button')].map((el) => el.textContent.trim());
  // The open picker's own search box (the form's name field may still hold the focus).
  const pickerSearch = () => document.querySelector('.max-h-60')?.previousElementSibling?.querySelector('input');
  (await wait(() => button('Patches'))).click();
  (await wait(() => [...document.querySelectorAll('button')].filter((el) => el.textContent.trim() === 'Policies').length > 1
    && [...document.querySelectorAll('button')].filter((el) => el.textContent.trim() === 'Policies').at(-1))).click();
  (await wait(() => document.body.textContent.includes('AI weekend') && button('Edit'))).click();
  // A device assignment reads by name, not "agent: <id>".
  await wait(() => [...document.querySelectorAll('span.flex-1')].some((el) => el.textContent === 'SMOKE-PC'));
  if (document.body.textContent.includes('agent: dev-1')) throw new Error('A device assignment shows its id');
  // Assigned to: the search narrows the scopes; nothing matching says so.
  (await wait(() => button('Add assignment…'))).click();
  const search = await wait(pickerSearch);
  await wait(() => options().includes('Every device (narrow it with OS and role)') && options().includes('SMOKE-PC'));
  type(search, 'no-such-scope');
  await wait(() => options().length === 0 && document.body.textContent.includes('No matches'));
  type(search, 'every');
  await wait(() => options().join('|') === 'Every device (narrow it with OS and role)');
  (await wait(() => [...document.querySelectorAll('.max-h-60 button')].find((el) => el.textContent.trim().startsWith('Every device')))).click();
  (await wait(() => button('Add') && !button('Add').disabled && button('Add'))).click();
  await wait(() => [...document.querySelectorAll('span.flex-1')].some((el) => el.textContent === 'Every device'));
  // Exceptions: search the devices and leave one out.
  (await wait(() => button('Leave out a device…'))).click();
  type(await wait(pickerSearch), 'smoke');
  await wait(() => options().join('|') === 'SMOKE-PC');
  (await wait(() => [...document.querySelectorAll('.max-h-60 button')].find((el) => el.textContent.trim() === 'SMOKE-PC'))).click();
  (await wait(() => button('Leave out') && !button('Leave out').disabled && button('Leave out'))).click();
  // Put the device back, then remove the assignment just added; the device
  // assignment stays.
  (await wait(() => document.querySelector('button[aria-label="Put back in the policy"]'))).click();
  await wait(() => !document.querySelector('button[aria-label="Put back in the policy"]'));
  const everyDeviceRow = () => [...document.querySelectorAll('span.flex-1')].find((el) => el.textContent === 'Every device')?.parentElement;
  (await wait(() => everyDeviceRow()?.querySelector('button'))).click();
  await wait(() => !everyDeviceRow() && [...document.querySelectorAll('span.flex-1')].some((el) => el.textContent === 'SMOKE-PC'));
  document.documentElement.dataset.patchPickersE2e = 'passed';
  return true;
}

async function policyActivationBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Policy activation E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const dialog = (prefix) => [...document.querySelectorAll('[role="dialog"]')].find((d) => (d.getAttribute('aria-label') || '').startsWith(prefix));
  // A policy proposed by an assistant: switched off, reviewed whole, activated.
  (await wait(() => button('Policies'))).click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.includes('AI workstations') && el.textContent.includes('AI proposal')))).click();
  await wait(() => document.querySelector('[role="note"]')?.textContent.includes('mcp:claude'));
  (await wait(() => button('Activate'))).click();
  let review = await wait(() => dialog('Review and activate'));
  await wait(() => review.textContent.includes('Clean temp') && review.textContent.includes('find /tmp -mtime +7 -delete'));
  button('Activate', review).click();
  // The assistant added a task meanwhile: refused, explained, reloaded.
  await wait(() => review.querySelector('[role="alert"]')?.textContent.includes('It changed after you opened this review') && review.textContent.includes('Second task'));
  button('Activate', review).click();
  await wait(() => !dialog('Review and activate'));
  await wait(() => !document.querySelector('[role="note"]') && button('Switch off'));
  // A patch policy proposed by an assistant.
  (await wait(() => button('Patches'))).click();
  // The Patches tab of the same name comes after the navigation entry.
  (await wait(() => [...document.querySelectorAll('button')].filter((el) => el.textContent.trim() === 'Policies').length > 1
    && [...document.querySelectorAll('button')].filter((el) => el.textContent.trim() === 'Policies').at(-1))).click();
  await wait(() => document.body.textContent.includes('AI weekend') && document.body.textContent.includes('Proposed by mcp:claude'));
  (await wait(() => button('Activate'))).click();
  review = await wait(() => dialog('Review and activate'));
  await wait(() => review.textContent.includes('America/Sao_Paulo') && review.textContent.includes('SMOKE-PC'));
  button('Activate', review).click();
  await wait(() => !dialog('Review and activate'));
  // A task proposed by an assistant: the toggle opens its review.
  (await wait(() => button('Scheduled tasks'))).click();
  const row = await wait(() => [...document.querySelectorAll('tr')].find((tr) => tr.textContent.includes('AI cleanup task')));
  // The enabled column holds the toggle, a button with no text.
  row.children[4].querySelector('button').click();
  review = await wait(() => dialog('Review and approve the task'));
  if (!review.textContent.includes('find /var/tmp -mtime +30 -delete')) throw new Error('The task review does not show its script');
  button('Approve and switch on', review).click();
  await wait(() => !dialog('Review and approve the task'));
  document.documentElement.dataset.policyActivationE2e = 'passed';
  return true;
}

async function deviceJobsAndBootBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Device jobs and last boot E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const rows = () => [...document.querySelectorAll('tbody tr')].filter((tr) => tr.querySelector('td') && !tr.querySelector('[colspan]'));
  const hosts = () => rows().map((tr) => ['SMOKE-PC', 'ALPHA-WS', 'BETA-SRV'].find((h) => tr.textContent.includes(h))).join(',');
  const lastBootHeader = () => [...document.querySelectorAll('th button')].find((el) => el.textContent.trim().startsWith('Last boot'));
  try { localStorage.removeItem('rmm-devices-hidden-columns'); localStorage.removeItem('rmm-devices-shown-columns'); } catch (e) {}
  (await wait(() => button('Devices'))).click();
  await wait(() => rows().length === 3);
  // Last boot starts hidden; the Columns menu shows it.
  if (lastBootHeader()) throw new Error('Last boot is shown before anyone asked for it');
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim().startsWith('Columns')))).click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === 'Last boot' && !el.closest('th')))).click();
  const header = await wait(lastBootHeader);
  const column = header.closest('th').cellIndex;
  const bootCell = (host) => rows().find((tr) => tr.textContent.includes(host))?.cells[column];
  if (bootCell('BETA-SRV')?.textContent.trim() !== '—') throw new Error('A device without a boot time must show a dash');
  if (!bootCell('SMOKE-PC')?.querySelector('[title]')?.title) throw new Error('The boot time is not on hover');
  header.click();
  await wait(() => hosts() === 'ALPHA-WS,SMOKE-PC,BETA-SRV'); // longest running first, no boot time last
  // A device's Jobs tab: a finished job opens in place with its output.
  rows().find((tr) => tr.textContent.includes('SMOKE-PC')).click();
  // The drawer's tab bar, next to its Inventory tab (the sidebar has a Jobs entry too).
  const inventoryTab = await wait(() => button('Inventory'));
  button('Jobs', inventoryTab.parentElement).click();
  const done = await wait(() => document.querySelector('[data-job="djob-done"]'));
  const toggle = done.querySelector('button[aria-expanded]');
  if (toggle.getAttribute('aria-expanded') !== 'false') throw new Error('A job starts collapsed');
  toggle.click();
  await wait(() => done.textContent.includes('olá from SMOKE-PC') && toggle.getAttribute('aria-expanded') === 'true');
  if (!button('Open in Jobs', done)) throw new Error('The expanded job offers no way to the full job');
  const waiting = document.querySelector('[data-job="djob-wait"]');
  waiting.querySelector('button[aria-expanded]').click();
  await wait(() => waiting.textContent.includes('Waiting for approval: nothing has run yet.'));
  if (done.textContent.includes('olá from SMOKE-PC')) throw new Error('Opening another job leaves the first one open');
  document.documentElement.dataset.deviceJobsE2e = 'passed';
  return true;
}

async function bulkLibraryDeployBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Bulk library deploy E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  (await wait(() => button('Devices'))).click();
  (await wait(() => button('Deploy to many'))).click();
  const modal = await wait(() => [...document.querySelectorAll('div')].find((el) => el.textContent.startsWith('Deploy to many devices') && el.querySelector('input[type="checkbox"]')));
  for (const host of ['SMOKE-PC', 'ALPHA-WS']) {
    (await wait(() => [...modal.querySelectorAll('label')].find((l) => l.textContent.includes(host)))).querySelector('input[type="checkbox"]').click();
  }
  (await wait(() => button('From the library', modal))).click();
  (await wait(() => button('Choose a saved script…', modal))).click();
  await wait(() => button('Bulk installer', modal));
  if (button('Unreviewed deploy', modal)) throw new Error('A script awaiting review is offered for deployment');
  button('Bulk installer', modal).click();
  const library = await wait(() => modal.querySelector('[data-deploy="library"]'));
  await wait(() => library.textContent.includes('customerKey'));
  const site = await wait(() => [...library.querySelectorAll('select')].find((el) => [...el.options].some((o) => o.value === 'branch')));
  if (site.value !== 'hq') throw new Error('The parameter does not start on its first value');
  Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(site, 'branch');
  site.dispatchEvent(new Event('change', { bubbles: true }));
  (await wait(() => { const b = button('Create deployment (2)', modal); return b && !b.disabled && b; })).click();
  await wait(() => !document.body.contains(modal) || !button('Create deployment (2)'));
  document.documentElement.dataset.bulkLibraryE2e = 'passed';
  return true;
}

async function sharedMonitoringBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Shared monitoring E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  (await wait(() => button('Checks'))).click();
  const proposals = await wait(() => document.querySelector('[data-edit-proposals="check"]'));
  (await wait(() => button('Review', proposals))).click();
  const field = await wait(() => document.querySelector('[data-edit-review] [data-edit-field="name"]'));
  if (!field.textContent.includes('Existing memory check') || !field.textContent.includes('Reviewed memory check')) {
    throw new Error('The review must show the old and proposed values');
  }
  if (document.querySelector('[data-edit-review] [data-edit-field="interval_sec"]')) throw new Error('An unchanged field appeared in the review');
  (await wait(() => button('Apply edit') && !button('Apply edit').disabled && button('Apply edit'))).click();
  await wait(() => !document.querySelector('[data-edit-proposals="check"]'));
  await wait(() => [...document.querySelectorAll('tbody tr')].some((tr) => tr.textContent.includes('Reviewed memory check')));

  (await wait(() => button('Policies'))).click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim().startsWith('Backup coverage')))).click();
  const checkName = 'Reviewed memory check';
  const picker = await wait(() => button('Add an existing check…'));
  const pickerArea = picker.parentElement;
  picker.click();
  (await wait(() => button(checkName, pickerArea))).click();
  await wait(() => [...document.querySelectorAll('span')]
    .some((span) => span.textContent.trim() === checkName && !pickerArea.contains(span)));

  picker.click();
  // The policy's rows and the picker refresh independently after the attach.
  // Require a known remaining option so a closed or empty picker cannot pass.
  await wait(() => button('Monitor 01', pickerArea) && !button(checkName, pickerArea));
  document.documentElement.dataset.sharedMonitoringE2e = 'passed';
  return true;
}

// Devices ▸ Logged-in user: the column, sorting by it (no user last either
// way), the user filter, search by user, and hiding the column (remembered).
async function devicesUserBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Devices user E2E timed out: ' + fn.toString());
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const choose = (element, value) => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('change', { bubbles: true }));
  };
  const type = (element, value) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  };
  const rows = () => [...document.querySelectorAll('tbody tr')].filter((tr) => tr.querySelector('td') && !tr.querySelector('[colspan]'));
  const hosts = () => rows().map((tr) => ['SMOKE-PC', 'ALPHA-WS', 'BETA-SRV'].find((h) => tr.textContent.includes(h))).join(',');
  try { localStorage.removeItem('rmm-devices-hidden-columns'); } catch (e) {}
  (await wait(() => button('Devices'))).click();
  await wait(() => rows().length === 3 && button('List'));
  button('List').click();
  await wait(() => !document.querySelector('[data-fleet-group]'));
  const header = await wait(() => [...document.querySelectorAll('th button')].find((el) => el.textContent.trim().startsWith('Logged-in user')));
  const beta = rows().find((tr) => tr.textContent.includes('BETA-SRV'));
  if (!beta.textContent.includes('No user logged in')) throw new Error('A device without a session must say so');
  if (!rows().find((tr) => tr.textContent.includes('AzureAD\\Ana'))) throw new Error('The Entra ID user is shown as AzureAD\\user');
  header.click();
  await wait(() => hosts() === 'SMOKE-PC,ALPHA-WS,BETA-SRV'); // ACME\zoe < AzureAD\Ana, empty last
  if (header.closest('th').getAttribute('aria-sort') !== 'ascending') throw new Error('aria-sort is not set');
  header.click();
  await wait(() => hosts() === 'ALPHA-WS,SMOKE-PC,BETA-SRV'); // descending, empty still last
  const userFilter = await wait(() => document.querySelector('select[aria-label="Logged-in user"]'));
  choose(userFilter, 'none');
  await wait(() => hosts() === 'BETA-SRV');
  choose(userFilter, 'with');
  await wait(() => hosts() === 'ALPHA-WS,SMOKE-PC');
  choose(userFilter, 'all');
  const search = await wait(() => [...document.querySelectorAll('input')].find((el) => /search/i.test(el.placeholder || '')));
  type(search, 'azuread');
  await wait(() => hosts() === 'ALPHA-WS');
  type(search, '');
  await wait(() => rows().length === 3);
  // Hide the column; the choice is remembered.
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim().startsWith('Columns')))).click();
  const toggle = await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === 'Logged-in user' && !el.closest('th')));
  toggle.click();
  await wait(() => ![...document.querySelectorAll('th')].some((th) => th.textContent.trim().startsWith('Logged-in user')));
  if (!(localStorage.getItem('rmm-devices-hidden-columns') || '').includes('user')) throw new Error('The hidden column is not remembered');
  toggle.click();
  await wait(() => [...document.querySelectorAll('th')].some((th) => th.textContent.trim().startsWith('Logged-in user')));
  document.documentElement.dataset.devicesUserE2e = 'passed';
  return true;
}

async function rebootBrowserFlow() {
  const wait = async (fn) => { for (let i = 0; i < 150; i++) { const v = fn(); if (v) return v; await new Promise((r) => setTimeout(r, 50)); } throw new Error('Reboot E2E timed out: ' + fn.toString()); };
  const button = (text) => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const rows = () => [...document.querySelectorAll('tbody tr')].filter((tr) => tr.querySelector('td') && !tr.querySelector('[colspan]'));
  (await wait(() => button('Devices'))).click();
  await wait(() => rows().length === 3);
  const filter = await wait(() => document.querySelector('select[aria-label="Restart status"]'));
  const choose = (value) => { Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value').set.call(filter, value); filter.dispatchEvent(new Event('change', { bubbles: true })); };
  choose('required');
  await wait(() => rows().length === 1 && rows()[0].textContent.includes('SMOKE-PC'));
  if (!rows()[0].textContent.includes('Restart required')) throw new Error('Missing reboot badge');
  choose('not_required');
  await wait(() => rows().length === 1 && rows()[0].textContent.includes('ALPHA-WS'));
  choose('unknown');
  await wait(() => rows().length === 1 && rows()[0].textContent.includes('BETA-SRV'));
  if (!rows()[0].textContent.includes('Unknown')) throw new Error('Legacy device must show unknown');
  choose('required');
  await wait(() => rows().length === 1 && rows()[0].textContent.includes('SMOKE-PC'));
  rows()[0].click();
  await wait(() => document.body.textContent.includes('Kernel update requires restart'));
  for (const text of ['Checked', 'First detected', 'Last request', 'not a confirmation', 'Boot change observed']) if (!document.body.textContent.includes(text)) throw new Error('Missing reboot detail: ' + text);
  document.documentElement.dataset.rebootE2e = 'passed';
  return true;
}

async function hardwareLastUserBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const value = fn(); if (value) return value; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Hardware last-user E2E timed out: ' + fn.toString());
  };
  const button = (text) => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  const type = (element, value) => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  };
  const rows = () => [...document.querySelectorAll('tbody tr')].filter((tr) => tr.querySelector('td') && !tr.querySelector('[colspan]'));
  const headers = () => [...document.querySelectorAll('thead th')].map((th) => th.textContent.trim());
  try { localStorage.removeItem('rmm-report-hidden'); } catch (e) {}
  (await wait(() => button('Reports'))).click();
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.includes('Hardware & System')))).click();
  await wait(() => rows().length === 3 && rows().some((tr) => tr.textContent.includes('SMOKE-PC')));
  if (headers().at(-1) !== 'Last logged-in user') throw new Error('The last logged-in user column follows department: ' + headers().join('|'));
  const maria = await wait(() => [...document.querySelectorAll('tbody td span')].find((el) => el.textContent === 'ACME\\maria'));
  if (!/^Last seen /.test(maria.title || '')) throw new Error('The tooltip says when the user was last seen: ' + maria.title);
  const beta = rows().find((tr) => tr.textContent.includes('BETA-SRV'));
  if (beta.lastElementChild.textContent.trim() !== '—') throw new Error('A machine with no user ever seen shows a dash');
  // The row filter matches the user.
  const filter = await wait(() => document.querySelector('input[placeholder="Filter rows…"]'));
  type(filter, 'maria');
  await wait(() => rows().length === 1 && rows()[0].textContent.includes('SMOKE-PC'));
  type(filter, '');
  await wait(() => rows().length === 3);
  // The CSV carries it, guarded against spreadsheet formulas.
  const original = URL.createObjectURL;
  let download;
  URL.createObjectURL = (blob) => { download = blob.text(); return original.call(URL, blob); };
  try {
    (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === 'Download CSV' && !el.disabled))).click();
    await wait(() => download);
    const csv = await download;
    const [head, ...lines] = csv.split('\r\n');
    if (!head.endsWith(',Last logged-in user')) throw new Error('CSV header: ' + head);
    if (!lines.some((l) => l.startsWith('SMOKE-PC,') && l.endsWith(',ACME\\maria'))) throw new Error('CSV misses the last user');
    if (!lines.some((l) => l.endsWith(`,"'@SUM(1+1)"`)) || lines.some((l) => l.endsWith(',@SUM(1+1)'))) throw new Error('The last user reached the CSV unguarded');
  } finally { URL.createObjectURL = original; }
  // Hide the column; the choice is remembered per report.
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim().startsWith('Columns')))).click();
  const toggle = await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === 'Last logged-in user' && !el.closest('th')));
  toggle.click();
  await wait(() => !headers().includes('Last logged-in user'));
  if (!(localStorage.getItem('rmm-report-hidden') || '').includes('last_logged_in_user')) throw new Error('The hidden column is not remembered');
  toggle.click();
  await wait(() => headers().includes('Last logged-in user'));
  document.documentElement.dataset.hardwareUserE2e = 'passed';
  return true;
}

async function auditCsvBrowserFlow() {
  const wait = async (fn) => {
    for (let i = 0; i < 150; i++) { const v = fn(); if (v) return v; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Audit CSV flow timed out');
  };
  (await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.trim() === 'Audit log'))).click();
  const exportButton = await wait(() => [...document.querySelectorAll('button')].find((el) => el.textContent.includes('Export CSV') && !el.disabled));
  const original = URL.createObjectURL;
  let download;
  URL.createObjectURL = (blob) => { download = blob.text(); return original.call(URL, blob); };
  try {
    exportButton.click();
    await wait(() => download);
    const csv = await download;
    if (!csv.includes('"\'=1+1","alert-target-1"') || !csv.includes('"ORDINARY-HOST","alert-target-2"')) throw new Error('CSV guard or legitimate target missing');
    document.documentElement.dataset.auditCsvE2e = 'passed';
    return true;
  } finally { URL.createObjectURL = original; }
}

// Alerts > Silences & maintenance lists every window (active=false) with its
// state, and a manager cancels the active one from the list.
async function alertSilencesBrowserFlow() {
  const wait = async (fn, what) => {
    for (let i = 0; i < 150; i++) { const v = fn(); if (v) return v; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Silences flow timed out: ' + what);
  };
  const button = (text, root = document) => [...root.querySelectorAll('button')].find((el) => el.textContent.trim() === text);
  (await wait(() => [...document.querySelectorAll('aside button, nav button')].find((el) => el.textContent.trim().startsWith('Alerts')), 'Alerts nav')).click();
  (await wait(() => button('Silences & maintenance'), 'dialog button')).click();
  const dialog = await wait(() => [...document.querySelectorAll('div')].find((el) => el.textContent.includes('Scheduled and previous') && el.textContent.includes('Nightly patching') && el.querySelector('button')), 'the list');
  const row = (reason) => [...dialog.querySelectorAll('div.rounded-lg')].find((el) => el.textContent.includes(reason));
  const active = await wait(() => row('Nightly patching'), 'active row');
  if (!active.textContent.includes('Maintenance window') || !button('Cancel', active)) throw new Error('the active window must show its kind and a Cancel button');
  if (!row('Called off')?.textContent.includes('Canceled') || button('Cancel', row('Called off'))) throw new Error('the canceled window must say so and offer no Cancel');
  if (!row('Old window')?.textContent.includes('Ended') || button('Cancel', row('Old window'))) throw new Error('the ended window must say so and offer no Cancel');
  if (document.body.textContent.includes('No suppression windows.')) throw new Error('a list with rows must not show the empty state');
  button('Cancel', active).click();
  await wait(() => document.body.textContent.includes('Suppression canceled'), 'cancel toast');
  document.documentElement.dataset.alertSilencesE2e = 'passed';
  return true;
}

// Deleting a library script or a patch policy asks first: the click deletes
// nothing, Cancel and Escape keep it, and only the dialog's Delete removes it.
async function deleteConfirmationsBrowserFlow() {
  const wait = async (fn, what) => {
    for (let i = 0; i < 150; i++) { const v = fn(); if (v) return v; await new Promise((r) => setTimeout(r, 50)); }
    throw new Error('Delete confirmations E2E timed out: ' + what);
  };
  const buttons = (root = document) => [...root.querySelectorAll('button')];
  const button = (text, root) => buttons(root).find((el) => el.textContent.trim() === text);
  const has = (text) => document.body.textContent.includes(text);
  const dialog = (title) => [...document.querySelectorAll('.max-w-md')].find((el) => el.textContent.includes(title));
  const card = (name) => buttons().find((el) => el.textContent.includes(name) && el.textContent.includes('Tests'));
  (await wait(() => button('Scripts'), 'Scripts in the menu')).click();
  (await wait(() => card('Bulk installer'), 'the script')).click();
  const editor = await wait(() => button('Delete')?.closest('.fixed'), 'the editor');
  const ask = async () => { button('Delete', editor).click(); return wait(() => dialog('Delete script?'), 'the question'); };
  const first = await ask();
  if (!first.textContent.includes('This removes Bulk installer from the library.')) throw new Error('The question does not name the script');
  button('Cancel', first).click();
  await wait(() => !dialog('Delete script?'), 'Cancel to close the question');
  await ask();
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
  await wait(() => !dialog('Delete script?'), 'Escape to close the question');
  if (!editor.isConnected) throw new Error('Escape on the question closed the editor too');
  button('Delete', await ask()).click();
  await wait(() => !editor.isConnected && has('Script deleted') && !card('Bulk installer'), 'the script to go');
  // A refusal is shown and the editor stays.
  (await wait(() => card('Variable installer'), 'the script in use')).click();
  const inUse = await wait(() => button('Delete')?.closest('.fixed'), 'its editor');
  button('Delete', inUse).click();
  button('Delete', await wait(() => dialog('Delete script?'), 'its question')).click();
  await wait(() => has('the script is in use'), 'the refusal');
  if (!inUse.isConnected) throw new Error('A refused delete closed the editor');
  button('Cancel', inUse).click();
  (await wait(() => button('Patches'), 'Patches in the menu')).click();
  (await wait(() => buttons().filter((el) => el.textContent.trim() === 'Policies').length > 1 && buttons().filter((el) => el.textContent.trim() === 'Policies').at(-1), 'the Policies tab')).click();
  const trash = () => document.querySelector('button[title="Delete"]');
  (await wait(trash, 'the patch policy')).click();
  const policy = await wait(() => dialog('Delete patch policy?'), 'the patch policy question');
  if (!policy.textContent.includes('This removes AI weekend with its assignments and exceptions.')) throw new Error('The question does not name the patch policy');
  button('Cancel', policy).click();
  await wait(() => !dialog('Delete patch policy?') && has('AI weekend'), 'Cancel to keep the patch policy');
  trash().click();
  button('Delete', await wait(() => dialog('Delete patch policy?'), 'the question again')).click();
  await wait(() => has('Policy deleted') && !has('AI weekend'), 'the patch policy to go');
  document.documentElement.dataset.deleteConfirmationsE2e = 'passed';
  return true;
}

// Tailwind 4 with the console's Tailwind 3 compatibility rules, checked in a
// real browser cascade: probes built from classes the console uses, measured
// with getComputedStyle. Each assertion would fail on a plain Tailwind 4 build.
async function tailwindCompatBrowserFlow() {
  for (let i = 0; i < 150 && !document.querySelector('aside'); i++) await new Promise((r) => setTimeout(r, 50));
  const host = document.createElement('div');
  host.style.cssText = 'position:fixed;left:0;top:0;width:400px;';
  host.innerHTML = `
    <div class="space-y-1"><div id="tw-a">a</div><code id="tw-b">b</code></div>
    <div class="space-y-2"><div class="hidden">x</div><div id="tw-c">y</div></div>
    <div class="space-y-2"><div>a</div><div id="tw-d" class="mt-4">b</div></div>
    <div class="divide-y divide-line"><div id="tw-e">a</div><div id="tw-f">b</div></div>
    <div id="tw-line" class="border border-line">ref</div>
    <div id="tw-g" class="border">bare border</div>
    <table><tbody><tr><td id="tw-h">cell</td></tr></tbody></table>
    <select id="tw-i" disabled><option>x</option></select>
    <input id="tw-j" class="focus:ring-2" placeholder="placeholder">
    <div id="tw-k" class="bg-elevated/40">dormant</div>
    <button id="tw-l">on</button><button id="tw-m" disabled>off</button>
    <div class="relative overflow-hidden w-40 h-4"><div id="tw-n" class="absolute inset-0 -translate-x-full animate-[shimmer_1.4s_infinite]"></div></div>`;
  document.body.appendChild(host);
  const css = (id, prop, pseudo) => getComputedStyle(document.getElementById(id), pseudo).getPropertyValue(prop);
  const fail = (what, got) => { throw new Error('Tailwind compat: ' + what + ' (got ' + JSON.stringify(got) + ')'); };
  try {
    // Stacks keep Tailwind 3's "every child after the first" rule.
    if (css('tw-a', 'margin-bottom') !== '0px' || css('tw-b', 'margin-top') !== '4px') fail('space-y spaces from the second child', [css('tw-a', 'margin-bottom'), css('tw-b', 'margin-top')]);
    if (css('tw-c', 'margin-top') !== '8px') fail('a child after a class-hidden one is spaced', css('tw-c', 'margin-top'));
    if (css('tw-d', 'margin-top') !== '8px') fail('the stack rule beats a child margin utility', css('tw-d', 'margin-top'));
    if (css('tw-e', 'border-bottom-width') !== '0px' || css('tw-f', 'border-top-width') !== '1px') fail('divide-y borders from the second child', [css('tw-e', 'border-bottom-width'), css('tw-f', 'border-top-width')]);
    if (css('tw-f', 'border-top-color') !== css('tw-line', 'border-top-color')) fail('divide-line colours the divider', css('tw-f', 'border-top-color'));
    // Preflight defaults the console relied on.
    if (css('tw-g', 'border-top-color') !== 'rgb(229, 231, 235)') fail('a bare border is gray-200', css('tw-g', 'border-top-color'));
    if (css('tw-h', 'padding-left') !== '1px') fail('table cells keep the browser padding', css('tw-h', 'padding-left'));
    if (!(parseFloat(css('tw-i', 'opacity')) < 1)) fail('a disabled select stays dimmed', css('tw-i', 'opacity'));
    if (css('tw-j', 'color', '::placeholder') !== 'rgb(156, 163, 175)') fail('placeholders are gray-400', css('tw-j', 'color', '::placeholder'));
    if (css('tw-l', 'cursor') !== 'pointer' || css('tw-m', 'cursor') !== 'default') fail('pointer on buttons, default when disabled', [css('tw-l', 'cursor'), css('tw-m', 'cursor')]);
    document.getElementById('tw-j').focus();
    if (!css('tw-j', 'box-shadow').includes('rgba(59, 130, 246, 0.5)')) fail('a ring with no colour is blue-500 at 50%', css('tw-j', 'box-shadow'));
    // A palette opacity Tailwind 3 never generated stays off.
    if (css('tw-k', 'background-color') !== 'rgba(0, 0, 0, 0)') fail('dormant palette opacity classes render nothing', css('tw-k', 'background-color'));
    // The skeleton sweep runs from -100% to +100% of its track.
    const sweep = document.getElementById('tw-n');
    const [animation] = sweep.getAnimations();
    if (!animation) fail('the shimmer animation runs', null);
    animation.pause();
    const offset = () => sweep.getBoundingClientRect().left - sweep.parentElement.getBoundingClientRect().left;
    const width = sweep.parentElement.getBoundingClientRect().width;
    animation.currentTime = 0;
    const start = offset();
    animation.currentTime = 1400 * 0.999;
    const end = offset();
    if (!(start < -0.95 * width && end > 0.95 * width)) fail('the shimmer sweeps the whole track', { start, end, width });
    // Hover is not wrapped in a hover-capable media query.
    const hoverMedia = [...document.styleSheets].flatMap((sheet) => { try { return [...sheet.cssRules]; } catch { return []; } })
      .some(function hasHover(rule) { return (rule.conditionText || '').includes('hover') || [...(rule.cssRules || [])].some(hasHover); });
    if (hoverMedia) fail('hover applies on every device', 'an @media (hover) rule');
  } finally {
    host.remove();
  }
  document.documentElement.dataset.tailwindCompatE2e = 'passed';
  return true;
}

function assertBrowser(result, pattern) {
  assert.equal(result.code, 0, result.stderr);
  assert.match(result.stdout, pattern, result.stderr);
  assert.doesNotMatch(result.stderr, /Content Security Policy.*(?:refused|violat)|(?:refused|violat).*Content Security Policy/i);
}

function assertMobile(result, pattern) {
  assertBrowser(result, pattern);
  assert.match(result.stdout, /data-smoke-width="(\d+):(\d+)"/);
  const [, viewportWidth, scrollWidth] = result.stdout.match(/data-smoke-width="(\d+):(\d+)"/);
  assert.equal(Number(viewportWidth), 375, 'mobile smoke must use a 375px CSS viewport');
  assert.ok(Number(scrollWidth) <= Number(viewportWidth) + 1, `mobile page overflows horizontally: ${scrollWidth} > ${viewportWidth}`);
}

async function runDeviceLinkBrowserChecks(chrome) {
  deviceLinkBrowserScenario = true;
  try {
    deviceLinkAuthMode = 'password';
    const start = apiRequests.length;
    const linked = await runMobileChrome(chrome, `${baseURL}/?device=${deviceLinkId.toUpperCase()}&keep=yes`, { width: 1280, flow: deviceLinkBrowserFlow });
    assertBrowser(linked, /data-device-link-e2e="passed"/);
    const linkedRequests = apiRequests.slice(start);
    assert.ok(linkedRequests.some((request) => request.method === 'POST' && request.pathname === '/api/auth/login'), 'password login occurred after the signed-out page retained the link');
    assert.ok(linkedRequests.some((request) => request.pathname === `/api/devices/${deviceLinkId}`), 'the valid device was loaded');
    assert.equal(linkedRequests.filter((request) => request.method === 'POST' && (/\/remote$|\/terminal$|\/run-script$|^\/api\/jobs(?:\/|$)/.test(request.pathname))).length, 0,
      'opening and closing the panel sent no remote, terminal, or job request');

    deviceLinkAuthMode = 'totp';
    deviceLinkTotpPrompted = false;
    const totpStart = apiRequests.length;
    const totp = await runMobileChrome(chrome, `${baseURL}/?device=${deviceLinkId}&keep=yes`, { width: 1280, flow: deviceLinkBrowserFlow, preload: `sessionStorage.setItem('__deviceLinkAuthMode','totp');` });
    assertBrowser(totp, /data-device-link-e2e="passed"/);
    assert.ok(deviceLinkTotpPrompted, 'the password request required a TOTP code before the successful login');
    assert.ok(apiRequests.slice(totpStart).some((request) => request.method === 'POST' && request.pathname === '/api/auth/login' && request.payload?.code === '123456'), 'the TOTP code was sent to login');

    deviceLinkAuthMode = 'oidc';
    deviceLinkOIDCRedirect = '';
    const oidcStart = apiRequests.length;
    const oidc = await runMobileChrome(chrome, `${baseURL}/?device=${deviceLinkId}&keep=yes`, { width: 1280, flow: deviceLinkBrowserFlow, preload: `sessionStorage.setItem('__deviceLinkAuthMode','oidc');`, retryFlowOnNavigation: true });
    assertBrowser(oidc, /data-device-link-e2e="passed"/);
    assert.equal(deviceLinkOIDCRedirect, `/?device=${deviceLinkId}&keep=yes`, 'OIDC start carried redirect_to with the device query');
    assert.ok(apiRequests.slice(oidcStart).some((request) => request.method === 'POST' && request.pathname === '/api/auth/oidc/exchange' && request.payload?.code === 'smoke-code'), 'the OIDC return exchanged the fragment handoff');

    // Signed out, and with a session that expired before the link was opened.
    for (const from of ['/', '/expired/']) {
      deviceLinkOIDCRefusals = 1;
      const refused = await runMobileChrome(chrome, `${baseURL}${from}?device=${deviceLinkId}`, { width: 1280, flow: refusedDeviceLinkBrowserFlow, retryFlowOnNavigation: true });
      assertBrowser(refused, /data-device-link-e2e="passed"/);
      assert.equal(deviceLinkOIDCRefusals, 0, 'the provider refused the first sign-in');
    }

    const missingStart = apiRequests.length;
    const missing = await runMobileChrome(chrome, `${baseURL}/authenticated/?device=${deviceLinkMissingId}`, { width: 1280, flow: missingDeviceLinkBrowserFlow });
    assertBrowser(missing, /data-device-link-missing-e2e="passed"/);
    assert.ok(apiRequests.slice(missingStart).some((request) => request.pathname === `/api/devices/${deviceLinkMissingId}`), 'the missing-device fixture answered the detail lookup');

    const outOfScopeStart = apiRequests.length;
    const outOfScope = await runMobileChrome(chrome, `${baseURL}/authenticated/?device=${deviceLinkOutOfScopeId}`, { width: 1280, flow: missingDeviceLinkBrowserFlow });
    assertBrowser(outOfScope, /data-device-link-missing-e2e="passed"/);
    assert.ok(apiRequests.slice(outOfScopeStart).some((request) => request.pathname === `/api/devices/${deviceLinkOutOfScopeId}`), 'the out-of-scope fixture returned 403');
    const panelError = (result) => result.stdout.match(/data-device-link-error="([^"]*)"/)?.[1];
    assert.equal(panelError(missing), 'Could not load', 'missing device panel uses the generic message');
    assert.equal(panelError(outOfScope), 'Could not load', 'out-of-scope device panel uses the identical generic message');

    deviceLinkAuthMode = 'password';
    const stale = await runMobileChrome(chrome, `${baseURL}/?device=not-a-uuid`, {
      width: 1280, flow: stalePendingDeviceLinkBrowserFlow,
      preload: `sessionStorage.setItem('rmm-pending-device-link', '${deviceLinkId}');`,
    });
    assertBrowser(stale, /Fleet health at a glance/);
    assert.match(stale.stdout, /data-device-link-e2e="passed"/);

    const abandoned = await runMobileChrome(chrome, `${baseURL}/`, {
      width: 1280, flow: stalePendingDeviceLinkBrowserFlow,
      preload: `sessionStorage.setItem('rmm-pending-device-link', '${deviceLinkId}');`,
    });
    assertBrowser(abandoned, /Fleet health at a glance/);
    assert.match(abandoned.stdout, /data-device-link-e2e="passed"/);
    const another = await runMobileChrome(chrome, `${baseURL}/?device=${deviceLinkId}`, { width: 1280, flow: anotherAccountDeviceLinkBrowserFlow });
    assertBrowser(another, /data-device-link-e2e="passed"/);

    const reset = await runMobileChrome(chrome, `${baseURL}/?reset=reset-token&device=${deviceLinkId}`, { width: 1280, flow: accountLinkPrecedenceBrowserFlow, preload: `sessionStorage.setItem('__accountLinkKind','reset');sessionStorage.setItem('rmm-pending-device-link','${deviceLinkId}');` });
    assertBrowser(reset, /data-smoke-width=/);
    const verify = await runMobileChrome(chrome, `${baseURL}/?verify-email=verify-token&device=${deviceLinkId}`, { width: 1280, flow: accountLinkPrecedenceBrowserFlow, preload: `sessionStorage.setItem('__accountLinkKind','verify-email');sessionStorage.setItem('rmm-pending-device-link','${deviceLinkId}');` });
    assertBrowser(verify, /data-smoke-width=/);
    const join = await runMobileChrome(chrome, `${baseURL}/join?device=${deviceLinkId}#guest-token`, { width: 1280, flow: joinLinkPrecedenceBrowserFlow });
    assertBrowser(join, /data-smoke-width=/);

    const malformed = '../smoke-device';
    const malformedStart = apiRequests.length;
    const rejected = await runMobileChrome(chrome, `${baseURL}/authenticated/?device=${encodeURIComponent(malformed)}`, { width: 1280, flow: malformedDeviceLinkBrowserFlow });
    assertBrowser(rejected, /Fleet health at a glance/);
    assert.equal(apiRequests.slice(malformedStart).filter((request) => request.pathname.includes('smoke-device')).length, 0,
      'malformed device input never became a device API path');
  } finally {
    deviceLinkBrowserScenario = false;
    deviceLinkAuthMode = 'password';
    deviceLinkOIDCRefusals = 0;
  }
}

try {
  const response = await fetch(baseURL + '/');
  assert.equal(response.status, 200);
  const html = await response.text();
  assert.doesNotMatch(html, /https?:\/\/(?:cdn|unpkg|fonts\.)/i);
  for (const asset of ['assets/app.js', 'assets/app.css', 'assets/styles.css', 'assets/logo_open_rmm_edit3.png']) {
    const assetResponse = await fetch(`${baseURL}/${asset}`);
    assert.equal(assetResponse.status, 200, `${asset} must be served`);
    assert.notEqual(assetResponse.headers.get('content-type'), 'text/html', `${asset} must not fall back to HTML`);
  }
  assert.equal((await fetch(baseURL + '/assets/missing.js')).status, 404, 'missing assets must return 404');

  const candidates = [process.env.CHROME_BIN, 'google-chrome', 'chromium', 'chromium-browser'].filter(Boolean);
  const chrome = candidates.find((candidate) => spawnSync(candidate, ['--version'], { stdio: 'ignore' }).status === 0);
  if (process.env.OPENRMM_REQUIRE_BROWSER === '1') assert.ok(chrome, 'CI browser E2E requires Chrome');
  if (chrome) {
    await runDeviceLinkBrowserChecks(chrome);
    assertBrowser(await runChrome(chrome, baseURL + '/'), /Sign in to your instance/);
    assertBrowser(await runChrome(chrome, baseURL + '/authenticated/'), /Fleet health at a glance/);
    assertBrowser(await runChrome(chrome, baseURL + '/authenticated/?route=Devices'), /3 agents · 2 online/);
    assertBrowser(await runChrome(chrome, baseURL + '/authenticated/?route=AI%20Chat'), /Start a conversation/);

    const mobile = await runMobileChrome(chrome, baseURL + '/authenticated/?route=Open%20navigation');
    assertMobile(mobile, /smoke-admin/);
    assert.match(mobile.stdout, /translate-x-0/);
    assertMobile(await runMobileChrome(chrome, baseURL + '/authenticated/?route=Devices'), /3 agents · 2 online/);
    assertMobile(await runMobileChrome(chrome, baseURL + '/authenticated/?route=AI%20Chat'), /Start a conversation/);

    assertBrowser(await runChrome(chrome, baseURL + '/expired/'), /Sign in to your instance/);
    const rules = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: alertRulesBrowserFlow });
    assertBrowser(rules, /data-alert-rules-e2e="passed"/);
    const created = apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/checks');
    assert.equal(created?.payload.type, 'connectivity');
    assert.equal(created?.payload.config.mode, 'ignore');
    assert.equal(created?.payload.enabled, true);
    assert.equal(ruleDefaults.connectivity.config.after_min, 30);
    assert.deepEqual(rulePrefs, { mode: 'selected', include_defaults: false, check_ids: ['rule-e2e', 'sample-rule-60'] });
    const settingsFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: servicesAndRemoteSettingsBrowserFlow });
    assertBrowser(settingsFlow, /data-services-settings-e2e="passed"/);
    for (const [type, service, state] of [['linuxservice', 'sshd.service', undefined], ['macservice', 'system/com.apple.notifyd', 'loaded']]) {
      const body = apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/checks' && r.payload?.type === type)?.payload;
      assert.ok(body, type + ' was submitted');
      assert.equal(body.config.service, service);
      assert.equal(body.config.state, state);
      assert.equal('warn_threshold' in body, false);
    }
    const saved = apiRequests.find((r) => r.method === 'PUT' && r.pathname === '/api/config')?.payload;
    assert.equal(saved?.remote.default, 'rustdesk');
    assert.equal(saved?.remote.meshcentral_url, 'https://updated-mesh.example.invalid');
    assert.equal(saved?.remote.meshcentral_token_key, 'e2e-token-placeholder');
    assert.equal(saved?.remote.rustdesk_enabled, true);
    assert.equal(saved?.remote.guest_access, true);
    assert.equal(saved?.remote.e2e_policy, 'required');
    assert.equal(saved?.jobs.allow_unapproved, false);
    assert.equal(remoteConfig.remote.default, 'rustdesk');
    assert.equal(remoteConfig.remote.rustdesk_enabled, true);
    assert.equal(remoteConfig.remote.e2e_policy, 'required');
    assert.equal('meshcentral_token_key' in remoteConfig.remote, false, 'GET config stays write-only');
    const variablesFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: scriptVariablesBrowserFlow });
    assertBrowser(variablesFlow, /data-script-variables-e2e="passed"/);
    assert.equal(scriptVariables[0]?.name, 'customerKey');
    assert.equal(scriptVariables[0]?.secret, true);
    const variableValue = apiRequests.find((r) => r.method === 'PUT' && r.pathname === '/api/script-variables/variable-e2e/values');
    assert.equal(variableValue?.payload.value, 'q7X', 'short secrets must be submitted without rewriting');
    assert.equal('value' in scriptVariables[0].values[0], false, 'secret read-back is write-only');
    assert.deepEqual(libraryScripts[0].variables, ['customerKey']);
    assert.ok(apiRequests.some((r) => r.method === 'POST' && r.pathname === '/api/script-variables/variable-extra-198/approve'), 'proposed variable approved');
    assert.ok(apiRequests.some((r) => r.method === 'POST' && r.pathname === '/api/scripts/script-proposal/approve'), 'proposed script approved');
    const variableJob = apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/devices/dev-1/run-script');
    assert.deepEqual(variableJob?.payload, { script_id: 'script-e2e', params: {} });
    const paramValuesFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: scriptParamValuesBrowserFlow });
    assertBrowser(paramValuesFlow, /data-script-param-values-e2e="passed"/);
    const createdScript = apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/scripts')?.payload;
    assert.deepEqual(createdScript?.params, [{ name: 'mode', description: '', kind: 'enum', values: ['remote', 'maintenance', 'two words'] }]);
    const libraryRunFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: deviceLibraryRunBrowserFlow });
    assertBrowser(libraryRunFlow, /data-device-library-run-e2e="passed"/);
    const libraryRuns = apiRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/devices/dev-1/run-script');
    assert.equal(libraryRuns.length, 2, 'the device page ran the saved script by id');
    assert.deepEqual(libraryRuns[1].payload, { script_id: 'script-e2e', params: {} });
    const copies = apiRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/jobs' && String(r.payload?.script || '').includes('customerKey'));
    assert.equal(copies.length, 1, 'only the edited copy went as a one-off job');
    assert.ok(copies[0].payload.script.includes('echo edited'));
    assert.deepEqual(copies[0].payload.variables, ['customerKey'], 'the edited copy asked for the script variable');
    alertDeviceScenario = true;
    try {
      const alertDeviceFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: alertOpenDeviceBrowserFlow });
      assertBrowser(alertDeviceFlow, /data-alert-open-device-e2e="passed"/);
    } finally {
      alertDeviceScenario = false;
    }
    const complianceFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: patchComplianceBrowserFlow });
    assertBrowser(complianceFlow, /data-patch-compliance-e2e="passed"/);
    assert.deepEqual(apiRequests.filter((r) => r.method === 'POST' && /\/patches\/scan$/.test(r.pathname)).map((r) => r.pathname), [
      '/api/devices/dev-2/patches/scan',
      '/api/devices/dev-3/patches/scan',
    ], 'each filtered row scans only its own device');
    const treeScanStart = apiRequests.filter((r) => r.method === 'POST' && /\/patches\/scan$/.test(r.pathname)).length;
    const treeFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: fleetTreeBrowserFlow });
    assertBrowser(treeFlow, /data-fleet-tree-e2e="passed"/);
    assert.deepEqual(apiRequests.filter((r) => r.method === 'POST' && /\/patches\/scan$/.test(r.pathname)).slice(treeScanStart).map((r) => [r.pathname, r.payload?.agent_ids]), [['/api/patches/scan', ['dev-1', 'dev-2']]], 'Scan all includes the collapsed matching client, excluding the other client');
    routingBrowserMode = true;
    const routingFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: notificationRoutingBrowserFlow });
    assertBrowser(routingFlow, /data-notification-routing-e2e="passed"/);
    routingBrowserMode = false;
    assert.deepEqual(routingSettings.client.user_ids, ['routing-alice']);
    assert.deepEqual(routingSettings.site, { mode: 'inherit', user_ids: [], version: 3 });
    assert.equal(apiRequests.filter((r) => r.method === 'PUT' && /notification-routing$/.test(r.pathname)).length, 4);
    const targetingFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: policyTargetingBrowserFlow });
    assertBrowser(targetingFlow, /data-policy-targeting-e2e="passed"/);
    assert.deepEqual(apiRequests.filter((r) => r.method === 'PUT' && r.pathname === '/api/devices/dev-1/role').map((r) => r.payload), [{ role: 'server' }, { role: '' }]);
    assert.deepEqual(apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/policies/pol-ai/assignments')?.payload, { scope_type: 'global', scope_id: '', os: 'windows', role: 'server' });
    assert.deepEqual(apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/policies/pol-ai/exclusions')?.payload, { agent_id: 'dev-1' });
    assert.ok(apiRequests.some((r) => r.method === 'DELETE' && r.pathname === '/api/policies/pol-ai/exclusions/dev-1'), 'the device was put back');
    assert.equal(policyExclusions.length, 0);
    patchScanScenario = true;
    const patchScanStart = apiRequests.length;
    const patchScanFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: patchScanFreshnessBrowserFlow });
    patchScanScenario = false;
    assertBrowser(patchScanFlow, /data-patch-scan-e2e="passed"/);
    const patchScanRequests = apiRequests.slice(patchScanStart);
    const scanRequests = patchScanRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/devices/dev-1/patches/scan');
    assert.equal(scanRequests.length, 2);
    assert.ok(scanRequests.every((r) => r.payload?.refresh_metadata === true), 'fresh request option reached the endpoint');
    assert.equal(patchScanRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/patches/scan').length, 1);
    const patchPickersFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: patchPolicyPickersBrowserFlow });
    assertBrowser(patchPickersFlow, /data-patch-pickers-e2e="passed"/);
    assert.deepEqual(apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/patch-policies/patch-ai/assignments')?.payload,
      { scope_type: 'global', scope_id: '', os: '', role: '' }, 'the scope found by search was assigned');
    assert.deepEqual(apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/patch-policies/patch-ai/exclusions')?.payload, { agent_id: 'dev-1' });
    assert.ok(apiRequests.some((r) => r.method === 'DELETE' && r.pathname === '/api/patch-policies/patch-ai/exclusions/dev-1'), 'the device was put back in the patch policy');
    assert.ok(apiRequests.some((r) => r.method === 'DELETE' && r.pathname === '/api/patch-policies/assignments/pasg-2'), 'the assignment was removed');
    assert.equal(patchExclusions.length, 0);
    assert.deepEqual(patchAssignments.map((a) => a.id), ['pasg-1'], 'only the removed assignment is gone');
    const activationFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: policyActivationBrowserFlow });
    assertBrowser(activationFlow, /data-policy-activation-e2e="passed"/);
    const activations = apiRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/policies/pol-ai/activate').map((r) => r.payload?.fingerprint);
    assert.deepEqual(activations, ['fp-1', 'fp-2'], 'the stale review is refused and the reloaded one is sent');
    assert.equal(aiPolicy.enabled, true);
    assert.deepEqual(apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/patch-policies/patch-ai/activate')?.payload, { fingerprint: 'pfp' });
    assert.equal(aiPatchPolicy.enabled, true);
    const approvedTask = apiRequests.find((r) => r.method === 'PUT' && r.pathname === '/api/tasks/task-ai')?.payload;
    assert.equal(approvedTask?.enabled, true, 'the AI task was switched on through its review');
    assert.equal(approvedTask?.script, 'find /var/tmp -mtime +30 -delete');
    const deviceJobsFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: deviceJobsAndBootBrowserFlow });
    assertBrowser(deviceJobsFlow, /data-device-jobs-e2e="passed"/);
    const bulkFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: bulkLibraryDeployBrowserFlow });
    assertBrowser(bulkFlow, /data-bulk-library-e2e="passed"/);
    assert.deepEqual(apiRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/jobs/bulk').map((r) => r.payload),
      [{ agent_ids: ['dev-1', 'dev-2'], script_id: 'script-bulk', params: { site: 'branch' } }], 'the saved script went by id, with the parameter chosen');
    const sharedFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: sharedMonitoringBrowserFlow });
    assertBrowser(sharedFlow, /data-shared-monitoring-e2e="passed"/);
    assert.equal(apiRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/edit-proposals/edit-check-e2e/apply').length, 1);
    assert.deepEqual(apiRequests.filter((r) => r.method === 'POST' && r.pathname === '/api/checks/check-share-e2e/attachments').map((r) => r.payload),
      [{ policy_id: 'pol-shared-e2e' }], 'the console attaches the reviewed check by id');
    assert.equal(sharedCheck.attachments.length, 2, 'sharing preserves the direct device attachment');
    const usersFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: devicesUserBrowserFlow });
    assertBrowser(usersFlow, /data-devices-user-e2e="passed"/);
    const rebootFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: rebootBrowserFlow });
    assertBrowser(rebootFlow, /data-reboot-e2e="passed"/);
    const hardwareFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: hardwareLastUserBrowserFlow });
    assertBrowser(hardwareFlow, /data-hardware-user-e2e="passed"/);
    const csvFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: auditCsvBrowserFlow });
    assertBrowser(csvFlow, /data-audit-csv-e2e="passed"/);
    const silencesFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: alertSilencesBrowserFlow });
    assertBrowser(silencesFlow, /data-alert-silences-e2e="passed"/);
    assert.ok(suppressionQueries.includes('?active=false'), 'the dialog lists every window, ended and canceled ones included');
    assert.ok(apiRequests.some((r) => r.method === 'DELETE' && r.pathname === '/api/alert-suppressions/sup-active'), 'Cancel reached the API for the active window');
    assert.ok(suppressions.find((s) => s.id === 'sup-active').canceled_at, 'the active window was canceled');
    assert.equal(apiRequests.some((r) => r.method === 'DELETE' && /^\/api\/(scripts|patch-policies)\/[^/]+$/.test(r.pathname)), false);
    const deletesFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: deleteConfirmationsBrowserFlow });
    assertBrowser(deletesFlow, /data-delete-confirmations-e2e="passed"/);
    assert.deepEqual(apiRequests.filter((r) => r.method === 'DELETE' && /^\/api\/(scripts|patch-policies)\/[^/]+$/.test(r.pathname)).map((r) => r.pathname),
      ['/api/scripts/script-bulk', '/api/scripts/script-e2e', '/api/patch-policies/patch-ai'], 'each was deleted once, after the question');
    const compatFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: tailwindCompatBrowserFlow });
    assertBrowser(compatFlow, /data-tailwind-compat-e2e="passed"/);
    policyAssignments.splice(0, policyAssignments.length, { id: 'override-site', policy_id: 'pol-ai', scope_type: 'site', scope_id: 'site-1' });
    aiPolicy.enabled = false;
    const overrideFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: parentRuleOverrideBrowserFlow });
    assertBrowser(overrideFlow, /data-parent-override-e2e="passed"/);
    const overrideRequest = apiRequests.find((r) => r.method === 'POST' && r.pathname === '/api/checks' && r.payload?.name === 'Site explicit exception');
    assert.equal(overrideRequest?.payload.config.override_parent, true);
    assert.deepEqual(overrideRequest?.payload.attachments, [{policy_id:'pol-ai'}]);
    assert.equal(overrideRequest?.payload.enabled, false);
    assert.ok(apiRequests.some((r) => r.method === 'PUT' && r.pathname.startsWith('/api/checks/') && r.payload?.config.override_parent === true && r.payload?.enabled === false));
    overrideManager = false;
    const mutationCount = apiRequests.filter((r) => r.method !== 'GET').length;
    const scopedFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: scopedParentRuleBrowserFlow });
    assertBrowser(scopedFlow, /data-scoped-override-e2e="passed"/);
    assert.equal(apiRequests.filter((r) => r.method !== 'GET').length, mutationCount);
    listPagingScenario = true;
    const listPagingFlow = await runMobileChrome(chrome, baseURL + '/authenticated/', { width: 1280, flow: listPagingSearchBrowserFlow });
    listPagingScenario = false;
    assertBrowser(listPagingFlow, /data-list-paging-e2e="passed"/);
    assert.ok(apiRequests.some((request) => request.pathname === '/api/me' && request.token === 'smoke-token'), 'authenticated API requests must include the bearer token');
    assert.ok(apiRequests.some((request) => request.pathname === '/api/me' && request.token === 'expire-token'), '401 scenario must exercise an authenticated request');
  }
  console.log(`Smoke passed${chrome ? ` in ${chrome}` : ' (static checks; browser unavailable)'}.`);
} finally {
  await new Promise((resolve) => server.close(resolve));
}
