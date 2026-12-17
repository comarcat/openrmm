import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

const rmm = await readFile(new URL('../src/screens-rmm.jsx', import.meta.url), 'utf8');
const rmm2 = await readFile(new URL('../src/screens-rmm2.jsx', import.meta.url), 'utf8');
const devices = await readFile(new URL('../src/screens-devices.jsx', import.meta.url), 'utf8');
const jobsSrc = await readFile(new URL('../src/screens-jobs.jsx', import.meta.url), 'utf8');
const mockapi = await readFile(new URL('../src/mockapi.jsx', import.meta.url), 'utf8');
const labels = await readFile(new URL('../src/labels.jsx', import.meta.url), 'utf8');
const ui = await readFile(new URL('../src/ui.jsx', import.meta.url), 'utf8');

const slice = (src, from, to) => {
  const start = src.indexOf(from);
  const end = src.indexOf(to, start + from.length);
  assert.ok(start >= 0 && end > start, `${from} .. ${to} not found`);
  return src.slice(start, end);
};

const walk = (pred, node, out = []) => {
  if (!node || typeof node !== 'object') return out;
  if (pred(node)) out.push(node);
  (node.children || []).flat(Infinity).forEach((c) => walk(pred, c, out));
  return out;
};
const text = (node) => (typeof node === 'string' || typeof node === 'number' ? String(node) : (node?.children || []).flat(Infinity).map(text).join(''));

// The real timeout helpers (labels.jsx) and field (ui.jsx) run with each
// component under test, rather than stubs of them.
const timeoutKit = slice(labels, '// A job or task time limit, exact to the second', '\nwindow.auditActionLabel')
  + slice(ui, '// JobTimeoutField is the time limit', '\nfunction Textarea(');
// t with the duration units filled in as the English locale has them, and any
// other key shown with its values.
const units = { 'unit.hour': 'h', 'unit.min': 'm', 'unit.sec': 's' };
const tUnits = (k, vars) => (units[k] ? `${vars.n}${units[k]}` : vars ? `${k}:${JSON.stringify(vars)}` : k);
const createElement = (type, props, ...children) => (typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children });
const hooks = () => {
  const states = []; let cursor = 0;
  return {
    reset() { cursor = 0; },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
  };
};
const timeoutInput = (tree) => walk((n) => n.type === 'Input' && n.props['aria-label'] === 'jobs.timeoutLabel', tree)[0];
const primary = (tree) => walk((n) => n.type === 'Button' && n.props.variant === 'primary', tree)[0];

test('fmtDuration shows a time limit exactly, without rounding to minutes', () => {
  const sandbox = { t: tUnits, cx: (...v) => v.filter(Boolean).join(' ') };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(timeoutKit, { loader: 'jsx' }).code, sandbox);
  const cases = { 5: '5s', 59: '59s', 60: '1m', 89: '1m 29s', 600: '10m', 629: '10m 29s', 3600: '1h', 3661: '1h 1m 1s', 5400: '1h 30m', 86399: '23h 59m 59s', 86400: '24h' };
  for (const [sec, want] of Object.entries(cases)) assert.equal(sandbox.fmtDuration(Number(sec)), want, `fmtDuration(${sec})`);
});

test('jobTimeoutValid accepts only what the server accepts: whole seconds from 5 to 86400', () => {
  const sandbox = { t: tUnits, cx: (...v) => v.filter(Boolean).join(' ') };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(timeoutKit, { loader: 'jsx' }).code, sandbox);
  for (const ok of [5, 600, 86400, '5', ' 3600 ', '86400']) assert.equal(sandbox.jobTimeoutValid(ok), true, `valid: ${JSON.stringify(ok)}`);
  for (const bad of ['', '  ', null, undefined, 'abc', 0, 4, '4', 86401, '86401', 600.5, '600.5', -1, NaN]) assert.equal(sandbox.jobTimeoutValid(bad), false, `invalid: ${JSON.stringify(bad)}`);
});

test('JobTimeoutField marks an invalid limit and spells out a valid one', () => {
  const sandbox = { React: { createElement }, t: tUnits, cx: (...v) => v.filter(Boolean).join(' '), Field: 'Field', Input: 'Input' };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(timeoutKit, { loader: 'jsx' }).code, sandbox);
  const changes = [];
  const valid = sandbox.JobTimeoutField({ value: 5400, onChange: (v) => changes.push(v) });
  const input = timeoutInput(valid);
  assert.equal(input.props['aria-invalid'], false);
  assert.doesNotMatch(input.props.className, /border-bad/);
  assert.match(text(valid), /1h 30m/);
  input.props.onChange({ target: { value: '90' } });
  assert.deepEqual(changes, ['90'], 'onChange gets the typed value');
  for (const bad of ['', 'abc', '4', '86401', '1.5']) {
    const tree = sandbox.JobTimeoutField({ value: bad, onChange() {} });
    assert.equal(timeoutInput(tree).props['aria-invalid'], true, `invalid: ${bad}`);
    assert.match(timeoutInput(tree).props.className, /border-bad/);
    assert.doesNotMatch(text(tree), /\d+[hms]/, 'no duration is shown for an invalid value');
  }
});

// taskEditorHarness renders TaskEditor with the real awaitingReview and
// timeout helpers, and records what it sends.
function taskEditorHarness(task, { scripts = [] } = {}) {
  const src = slice(rmm, 'function awaitingReview(', '\nfunction ProposalBadge(')
    + slice(rmm, 'function TaskEditor(', '\nwindow.AlertsScreen = AlertsScreen;') + timeoutKit;
  const h = hooks(), calls = []; let tree;
  const sandbox = {
    React: { createElement, Fragment: 'Fragment' },
    useState: h.useState,
    useAuth: () => ({ can: () => true }),
    useToast: () => ({ success() {}, info() {}, error(...a) { calls.push(['error', a]); } }),
    useQuery: () => ({ data: { checks: [] } }),
    SERVER_RULE_TYPES: [],
    t: tUnits, cx: (...v) => v.filter(Boolean).join(' '),
    scheduleZone: (z) => z || 'UTC',
    browserTimezone: () => 'UTC',
    attachmentTargets: () => [],
    syncAttachments: async () => {},
    minuteToHHMM: () => '03:00',
    WEEKDAY_BITS: [0, 1, 2, 3, 4, 5, 6],
    weekdayShort: (i) => String(i),
    api: {
      async createTask(b) { calls.push(['createTask', JSON.parse(JSON.stringify(b))]); },
      async updateTask(id, b) { calls.push(['updateTask', id, JSON.parse(JSON.stringify(b))]); },
    },
    ...Object.fromEntries(['Modal', 'Field', 'Input', 'Button', 'Icon', 'Combobox', 'Toggle', 'TimezoneSelect', 'AttachmentsField', 'PolicyAttachmentActions', 'ConfirmDialog', 'CodeBlock', 'ProposalBadge', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice'].map((n) => [n, n])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(src, { loader: 'jsx' }).code, sandbox);
  const render = () => { h.reset(); tree = sandbox.TaskEditor({ task, onClose() {}, devMap: {}, policies: [], scripts }); return tree; };
  render();
  return {
    calls,
    render,
    tree: () => tree,
    timeoutInput: () => timeoutInput(tree),
    save: () => primary(tree).props.onClick(),
  };
}

test('TaskEditor defaults timeout_sec to 600, loads existing timeout, and saves updated value', async () => {
  const fresh = taskEditorHarness(null);
  assert.equal(fresh.timeoutInput().props.value, 600);
  fresh.timeoutInput().props.onChange({ target: { value: '7200' } });
  fresh.render();
  await fresh.save();
  assert.equal(fresh.calls[0][0], 'createTask');
  assert.equal(fresh.calls[0][1].timeout_sec, 7200);

  const existing = taskEditorHarness({ id: 't1', name: 'Backup', schedule_kind: 'interval', interval_sec: 3600, timeout_sec: 14400, enabled: true, timezone: 'UTC' });
  assert.equal(existing.timeoutInput().props.value, 14400);
  existing.timeoutInput().props.onChange({ target: { value: '3600' } });
  existing.render();
  await existing.save();
  assert.equal(existing.calls[0][0], 'updateTask');
  assert.equal(existing.calls[0][2].timeout_sec, 3600);
});

test('TaskEditor keeps Save off while the timeout is empty or out of range', () => {
  const editor = taskEditorHarness({ id: 't1', name: 'Backup', schedule_kind: 'interval', interval_sec: 3600, timeout_sec: 600, enabled: true, timezone: 'UTC' });
  assert.ok(!primary(editor.tree()).props.disabled);
  for (const bad of ['', '4', '86401', '12.5']) {
    editor.timeoutInput().props.onChange({ target: { value: bad } });
    editor.render();
    assert.equal(primary(editor.tree()).props.disabled, true, `Save is off for ${JSON.stringify(bad)}`);
  }
  editor.timeoutInput().props.onChange({ target: { value: '900' } });
  editor.render();
  assert.ok(!primary(editor.tree()).props.disabled);
});

test('TaskEditor keeps an inline task\'s own script and shell when it saves, and shows the script', async () => {
  const inline = { id: 't2', name: 'Clean temp', shell: 'powershell', script: 'Remove-Item $env:TEMP\\* -Recurse', schedule_kind: 'interval', interval_sec: 3600, timeout_sec: 600, enabled: true, timezone: 'UTC' };
  const editor = taskEditorHarness(inline, { scripts: [{ id: 's-1', name: 'Uptime', shell: 'bash' }] });
  const shown = walk((n) => n.type === 'CodeBlock', editor.tree())[0];
  assert.ok(shown, 'the inline script is shown');
  assert.equal(shown.props.code, inline.script);
  editor.timeoutInput().props.onChange({ target: { value: '1800' } });
  editor.render();
  await editor.save();
  const [, id, body] = editor.calls[0];
  assert.equal(id, 't2');
  assert.equal(body.script, inline.script, 'the script is sent back, not emptied');
  assert.equal(body.shell, 'powershell', 'the shell is kept, not reset to bash');
  assert.equal(body.timeout_sec, 1800);

  // Picking a saved script replaces the inline one, as before.
  const picked = taskEditorHarness(inline, { scripts: [{ id: 's-1', name: 'Uptime', shell: 'bash' }] });
  walk((n) => n.type === 'Combobox', picked.tree())[0].props.onChange('s-1');
  picked.render();
  assert.equal(walk((n) => n.type === 'CodeBlock', picked.tree()).length, 0);
  await picked.save();
  assert.equal(picked.calls[0][2].script_id, 's-1');
  assert.equal(picked.calls[0][2].script, undefined);
  assert.equal(picked.calls[0][2].shell, 'bash');

  // A task that runs a saved script sends no script of its own.
  const library = taskEditorHarness({ ...inline, id: 't3', script: '', script_id: 's-1', shell: 'bash' }, { scripts: [{ id: 's-1', name: 'Uptime', shell: 'bash' }] });
  await library.save();
  assert.equal(library.calls[0][2].script, undefined);
});

test('TaskEditor cannot switch on an AI proposal: that goes through its review', async () => {
  const proposal = { id: 't4', name: 'AI cleanup', shell: 'bash', script: 'rm -rf /tmp/x', schedule_kind: 'interval', interval_sec: 3600, timeout_sec: 86400, enabled: false, proposed_by: 'ai:alice', approved_by: '', timezone: 'UTC' };
  const editor = taskEditorHarness(proposal);
  const toggle = walk((n) => n.type === 'Toggle', editor.tree())[0];
  assert.equal(toggle.props.disabled, true);
  assert.ok(walk((n) => n.type === 'ProposalBadge', editor.tree()).length === 1, 'says it is an AI proposal');
  await editor.save();
  assert.equal(editor.calls[0][2].enabled, false, 'an edit leaves it off');

  const approved = taskEditorHarness({ ...proposal, enabled: true, approved_by: 'bob' });
  assert.ok(!walk((n) => n.type === 'Toggle', approved.tree())[0].props.disabled, 'an approved one toggles as usual');
  assert.equal(walk((n) => n.type === 'ProposalBadge', approved.tree()).length, 0);
});

test('TaskReview renders the exact timeout for review modals and policy activation', () => {
  const src = slice(rmm, 'function TaskReview(', '\n// CheckReview shows') + timeoutKit;
  const sandbox = {
    React: { createElement },
    t: tUnits, cx: (...v) => v.filter(Boolean).join(' '),
    taskSchedule: () => 'Daily at 03:00 UTC',
    ReviewRow: 'ReviewRow',
    CodeBlock: 'CodeBlock',
    ExecutionModeBadge: 'ExecutionModeBadge',
    ExecutionModeNotice: 'ExecutionModeNotice',
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(src, { loader: 'jsx' }).code, sandbox);
  const row = (timeout_sec) => text(walk((n) => n.type === 'ReviewRow' && n.props.label === 'review.timeout',
    sandbox.TaskReview({ task: { name: 'Backup', shell: 'bash', script: 'restic backup /', timeout_sec }, target: 'prod-1' }))[0]);
  assert.equal(row(7200), '2h');
  assert.equal(row(86399), '23h 59m 59s', 'not rounded to 1440m');
  assert.equal(row(629), '10m 29s', 'not shown as the 10m default');
});

function runScriptFormHarness() {
  const src = slice(devices, '// libraryScriptOptions lists saved scripts', 'function DevicePatches(') + timeoutKit;
  const scripts = [{ id: 's-vars', name: 'Backup', shell: 'bash', body: 'restic backup', params: [], variables: ['BACKUP_KEY'] }];
  const h = hooks(), calls = []; let tree;
  const sandbox = {
    React: { createElement },
    useState: h.useState,
    useAuth: () => ({ can: () => true }),
    useToast: () => ({ success() {}, info() {}, error() {} }),
    useQuery: (key) => ({ data: key[0] === 'scripts-pick' ? { scripts } : key[0] === 'script-variables' ? { variables: [] } : { jobs: { allow_unapproved: false } } }),
    t: tUnits, cx: (...v) => v.filter(Boolean).join(' '),
    api: {
      async createJob(b) { calls.push(['createJob', JSON.parse(JSON.stringify(b))]); },
      async runLibraryScript(...a) { calls.push(['runLibraryScript', JSON.parse(JSON.stringify(a))]); },
    },
    ...Object.fromEntries(['Field', 'Select', 'Input', 'Button', 'CodeEditor', 'Icon', 'EmptyState', 'Combobox', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice'].map((n) => [n, n])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(src, { loader: 'jsx' }).code, sandbox);
  const render = () => { h.reset(); tree = sandbox.RunScriptForm({ device: { id: 'dev-1', hostname: 'SRV-1', os: 'linux' }, onCreated() {} }); };
  render();
  return { calls, render, tree: () => tree };
}

test('RunScriptForm sends custom timeout_sec on ad-hoc and library jobs and resets on Clear', async () => {
  const form = runScriptFormHarness();
  // Ad-hoc with custom timeout.
  walk((n) => n.type === 'CodeEditor', form.tree())[0].props.onChange('tar -czf /backup.tgz /data');
  timeoutInput(form.tree()).props.onChange({ target: { value: '3600' } });
  form.render();
  await primary(form.tree()).props.onClick();
  assert.equal(form.calls[0][0], 'createJob');
  assert.equal(form.calls[0][1].timeout_sec, 3600);

  // Clear resets timeout back to 600.
  walk((n) => n.type === 'Button' && text(n) === 'run.clear', form.tree())[0].props.onClick();
  form.render();
  assert.equal(timeoutInput(form.tree()).props.value, 600);

  // Library run with custom timeout.
  walk((n) => n.type === 'Combobox' && n.props.placeholder === 'run.startFrom', form.tree())[0].props.onChange('s-vars');
  timeoutInput(form.tree()).props.onChange({ target: { value: '7200' } });
  form.render();
  await primary(form.tree()).props.onClick();
  assert.deepEqual(form.calls[1], ['runLibraryScript', ['dev-1', 's-vars', {}, { direct: false, timeout_sec: 7200 }]]);

  // The default limit is left out of the request.
  timeoutInput(form.tree()).props.onChange({ target: { value: '600' } });
  form.render();
  await primary(form.tree()).props.onClick();
  assert.deepEqual(form.calls[2], ['runLibraryScript', ['dev-1', 's-vars', {}, { direct: false }]]);
});

test('RunScriptForm keeps its submit off while the timeout is invalid, instead of sending the default', () => {
  const form = runScriptFormHarness();
  walk((n) => n.type === 'CodeEditor', form.tree())[0].props.onChange('uptime');
  form.render();
  assert.ok(!primary(form.tree()).props.disabled);
  for (const bad of ['', 'x', '3', '90000']) {
    timeoutInput(form.tree()).props.onChange({ target: { value: bad } });
    form.render();
    assert.equal(primary(form.tree()).props.disabled, true, `off for ${JSON.stringify(bad)}`);
  }
});

function bulkDeployHarness() {
  const src = slice(devices, 'function BulkDeployModal(', '/* ----------------------------- Device detail')
    + slice(devices, '// libraryScriptOptions lists saved scripts', 'function RunScriptForm(') + timeoutKit;
  const scripts = [{ id: 's-1', name: 'Backup', category: 'Ops', shell: 'bash', body: 'backup.sh', variables: [], params: [] }];
  const fleet = [{ id: 'dev-1', hostname: 'SRV-1', status: 'online', os: 'linux', site_id: 'site-1' }];
  const h = hooks(), calls = []; let tree;
  const sandbox = {
    React: { createElement, Fragment: 'Fragment' },
    useState: h.useState,
    useEffect() {},
    useAuth: () => ({ can: () => true }),
    useToast: () => ({ success() {}, error() {} }),
    useQuery: (key) => ({ data: key[0] === 'scripts-pick' ? { scripts } : { groups: [] } }),
    t: tUnits, tn: (k, n) => `${k}:${n}`, cx: (...v) => v.filter(Boolean).join(' '),
    api: { async createBulkJob(body) { calls.push(JSON.parse(JSON.stringify(body))); return { count: 1, companies: 1 }; } },
    ...Object.fromEntries(['Modal', 'Field', 'Select', 'Input', 'Button', 'Icon', 'OsIcon', 'CodeEditor', 'CodeBlock', 'Combobox', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice'].map((n) => [n, n])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(src, { loader: 'jsx' }).code, sandbox);
  const render = () => { h.reset(); tree = sandbox.BulkDeployModal({ open: true, onClose() {}, devices: fleet, sites: [{ id: 'site-1', client_id: 'c-1', name: 'HQ' }], clients: [{ id: 'c-1', name: 'Acme' }] }); };
  render();
  return { calls, render, tree: () => tree };
}

test('BulkDeployModal sends custom timeout_sec for both text and library deployments', async () => {
  const modal = bulkDeployHarness();
  walk((n) => n.type === 'input' && n.props.type === 'checkbox', modal.tree())[0].props.onChange();
  walk((n) => n.type === 'CodeEditor', modal.tree())[0].props.onChange('echo long');
  timeoutInput(modal.tree()).props.onChange({ target: { value: '5400' } });
  modal.render();
  await primary(modal.tree()).props.onClick();
  assert.equal(modal.calls[0].timeout_sec, 5400);

  // Switch to library mode and submit with same custom timeout.
  walk((n) => n.type === 'button' && n.props['aria-pressed'] !== undefined && text(n) === 'deploy.source.library', modal.tree())[0].props.onClick();
  modal.render();
  walk((n) => n.type === 'Combobox' && n.props.placeholder === 'deploy.pickScript', modal.tree())[0].props.onChange('s-1');
  modal.render();
  await primary(modal.tree()).props.onClick();
  assert.equal(modal.calls[1].script_id, 's-1');
  assert.equal(modal.calls[1].timeout_sec, 5400);
});

test('BulkDeployModal keeps its submit off while the timeout is invalid', () => {
  const modal = bulkDeployHarness();
  walk((n) => n.type === 'input' && n.props.type === 'checkbox', modal.tree())[0].props.onChange();
  walk((n) => n.type === 'CodeEditor', modal.tree())[0].props.onChange('echo long');
  modal.render();
  assert.ok(!primary(modal.tree()).props.disabled);
  timeoutInput(modal.tree()).props.onChange({ target: { value: '' } });
  modal.render();
  assert.equal(primary(modal.tree()).props.disabled, true);
});

function runOnDeviceHarness(script) {
  const src = slice(rmm2, 'function RunOnDevice(', '\n// The values a script accepts') + timeoutKit;
  const h = hooks(), calls = []; let tree;
  const sandbox = {
    React: { createElement },
    useState: h.useState,
    useToast: () => ({ success() {}, error() {} }),
    t: tUnits, cx: (...v) => v.filter(Boolean).join(' '), statusLabel: (s) => s,
    api: {
      async runLibraryScript(...a) { calls.push(['runLibraryScript', JSON.parse(JSON.stringify(a))]); },
      async runScript(...a) { calls.push(['runScript', JSON.parse(JSON.stringify(a))]); },
    },
    ...Object.fromEntries(['Modal', 'Field', 'Select', 'Input', 'Button', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice'].map((n) => [n, n])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(src, { loader: 'jsx' }).code, sandbox);
  const render = () => { h.reset(); tree = sandbox.RunOnDevice({ script, devMap: { a1: { id: 'a1', hostname: 'SRV-1', status: 'online' } }, onClose() {}, onDone() {} }); };
  render();
  walk((n) => n.type === 'Select', tree)[0].props.onChange({ target: { value: 'a1' } });
  render();
  return { calls, render, tree: () => tree };
}

test('RunOnDevice forwards custom timeout_sec for both library-by-id and ad-hoc script runs', async () => {
  const runCase = async (script) => {
    const run = runOnDeviceHarness(script);
    timeoutInput(run.tree()).props.onChange({ target: { value: '3600' } });
    run.render();
    await primary(run.tree()).props.onClick();
    return run.calls;
  };

  const withVars = await runCase({ id: 's1', name: 'Backup', shell: 'bash', body: 'backup.sh', params: [], variables: ['KEY'] });
  assert.deepEqual(withVars, [['runLibraryScript', ['a1', 's1', {}, { timeout_sec: 3600 }]]]);

  const plain = await runCase({ id: 's2', name: 'Plain', shell: 'bash', body: 'echo hi', params: [], variables: [] });
  assert.equal(plain[0][0], 'runScript');
  assert.equal(plain[0][1][1].timeout_sec, 3600);
});

test('RunOnDevice keeps Create job off while the timeout is invalid', () => {
  const run = runOnDeviceHarness({ id: 's2', name: 'Plain', shell: 'bash', body: 'echo hi', params: [], variables: [] });
  assert.ok(!primary(run.tree()).props.disabled);
  timeoutInput(run.tree()).props.onChange({ target: { value: 'abc' } });
  run.render();
  assert.equal(primary(run.tree()).props.disabled, true);
});

test('JobCard and BatchCard display the exact timeout when awaiting approval or customized', () => {
  const src = slice(jobsSrc, 'function JobCard(', '\n/* ================================= AUDIT') + timeoutKit;
  const sandbox = {
    React: { createElement, Fragment: 'Fragment' },
    useState: (v) => [typeof v === 'function' ? v() : v, () => {}],
    useRef: (v) => ({ current: v }),
    useEffect() {},
    useAuth: () => ({ can: () => true }),
    useToast: () => ({ success() {}, info() {}, error() {} }),
    t: tUnits,
    tn: (k, n) => `${k}:${n}`,
    cx: (...v) => v.filter(Boolean).join(' '),
    timeAgo: () => '1m ago',
    jobCreator: (j) => j.created_by,
    jobApprover: (j) => j.approved_by,
    DESTRUCTIVE: /$^/,
    api: {},
    ...Object.fromEntries(['Card', 'Icon', 'OsIcon', 'StatusPill', 'CodeBlock', 'JobParams', 'JobVariables', 'OutputBlock', 'Button', 'Spinner', 'ConfirmDialog', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice', 'AgentUpdateNotice'].map((n) => [n, n])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(src, { loader: 'jsx' }).code, sandbox);

  const awaitingCard = sandbox.JobCard({
    job: { id: 'j1', agent_id: 'a1', type: 'run_script', shell: 'bash', script: 'echo 1', description: 'Backup', created_by: 'ai:u1', status: 'awaiting_approval', timeout_sec: 86399 },
    device: { hostname: 'SRV-1', os: 'linux' },
    defaultOpen: false,
  });
  assert.match(text(awaitingCard), /jobs\.timeoutValue:\{"duration":"23h 59m 59s"\}/);

  const completedDefault = sandbox.JobCard({
    job: { id: 'j2', agent_id: 'a1', type: 'run_script', shell: 'bash', script: 'echo 1', description: 'Quick', created_by: 'admin', status: 'completed', timeout_sec: 600 },
    device: { hostname: 'SRV-1', os: 'linux' },
    defaultOpen: false,
  });
  assert.doesNotMatch(text(completedDefault), /jobs\.timeoutValue/);

  const batchCard = sandbox.BatchCard({
    jobs: [{ id: 'j3', batch_id: 'b1', agent_id: 'a1', shell: 'bash', script: 'echo 1', description: 'Bulk', created_by: 'admin', status: 'awaiting_approval', timeout_sec: 89 }],
    devMap: { a1: { hostname: 'SRV-1', os: 'linux' } },
    defaultOpen: false,
  });
  assert.match(text(batchCard), /jobs\.timeoutValue:\{"duration":"1m 29s"\}/);
});

test('every console screen shows a time limit with fmtDuration, never the rounding fmtInterval', () => {
  const sources = { rmm, rmm2, devices, jobsSrc };
  for (const [name, src] of Object.entries(sources)) {
    assert.doesNotMatch(src, /fmtInterval\([^)]*timeout/, `${name} formats a timeout with fmtInterval`);
  }
});

test('mockapi client forwards timeout_sec on runLibraryScript and runScript', () => {
  assert.match(mockapi, /runLibraryScript\(agentId, scriptId, params, \{ direct, timeout_sec \} = \{\}\)/);
  assert.match(mockapi, /timeout_sec != null \? \{ timeout_sec \} : \{\}/);
  assert.match(mockapi, /body\.timeout_sec != null \? \{ timeout_sec: body\.timeout_sec \} : \{\}/);
});
