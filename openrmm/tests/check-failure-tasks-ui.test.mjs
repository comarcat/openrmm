import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// A task that runs on check failure (#350): the editor links it to checks
// and sets its limits instead of targets and a schedule, the task list and an
// AI proposal's review say where and when it runs, and an alert's timeline
// opens the job it started.
const rmm = await readFile(new URL('../src/screens-rmm.jsx', import.meta.url), 'utf8');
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
const plain = (x) => JSON.parse(JSON.stringify(x));

const timeoutKit = slice(labels, '// A job or task time limit, exact to the second', '\nwindow.auditActionLabel')
  + slice(ui, '// JobTimeoutField is the time limit', '\nfunction Textarea(');
const units = { 'unit.hour': 'h', 'unit.min': 'm', 'unit.sec': 's' };
const t = (k, vars) => (units[k] ? `${vars.n}${units[k]}` : vars ? `${k}:${JSON.stringify(vars)}` : k);
const createElement = (type, props, ...children) => (typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children });
const hooks = () => {
  const states = []; let cursor = 0;
  return {
    reset() { cursor = 0; },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
  };
};
const stubs = (names) => Object.fromEntries(names.map((n) => [n, n]));
const SERVER_RULE_TYPES = ['connectivity', 'job_failure', 'patch_failure', 'reboot_pending', 'agent_outdated'];
const CHECKS = [
  { id: 'c1', name: 'Spooler running', type: 'script', attachments: [{ agent_id: 'a1', name: 'host-1' }], instances: [{ agent_id: 'a1' }] },
  { id: 'c2', name: 'Disk C:', type: 'diskspace', attachments: [{ policy_id: 'p1', name: 'Servers' }], instances: [{ agent_id: 'a1' }, { agent_id: 'a2' }] },
  { id: 'c3', name: 'Pending AI check', type: 'script', proposed_by: 'mcp:claude' },
  { id: 'r1', name: 'Job failures', type: 'job_failure' },
  { id: 'r2', name: 'Offline', type: 'connectivity' },
];

const taskSchedule = slice(rmm, 'function taskSchedule(', '\nfunction checkAggregateStatus(');

function run(src, extra) {
  const sandbox = { React: { createElement, Fragment: 'Fragment' }, t, cx: (...v) => v.filter(Boolean).join(' '), ...extra };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(src, { loader: 'jsx' }).code, sandbox);
  return sandbox;
}

// editorHarness renders TaskEditor with its check picker and records what it
// sends, in order.
function editorHarness(task, { defaultPolicyId, can = () => true } = {}) {
  const src = slice(rmm, 'function awaitingReview(', '\nfunction ProposalBadge(')
    + slice(rmm, '// The checks a task that runs on check failure is linked to', '\n// defaultPolicyId pre-selects')
    + slice(rmm, 'function TaskEditor(', '\nwindow.AlertsScreen = AlertsScreen;') + timeoutKit;
  const h = hooks(), calls = [], toasts = [], queries = []; let tree;
  const sandbox = run(src, {
    useState: h.useState,
    useAuth: () => ({ can }),
    useToast: () => ({ success() {}, info() {}, error(...a) { toasts.push(a); } }),
    useQuery: (key, fn) => { queries.push([key, fn]); return { data: { checks: CHECKS } }; },
    SERVER_RULE_TYPES,
    scheduleZone: (z) => z || 'UTC',
    browserTimezone: () => 'UTC',
    attachmentTargets: (atts) => atts || [],
    async syncAttachments(...a) { calls.push(['syncAttachments', ...plain(a)]); },
    minuteToHHMM: () => '03:00',
    WEEKDAY_BITS: [0, 1, 2, 3, 4, 5, 6],
    weekdayShort: (i) => String(i),
    api: {
      async createTask(b) { calls.push(['createTask', plain(b)]); },
      async updateTask(id, b) { calls.push(['updateTask', id, plain(b)]); },
      async listChecks() { calls.push(['listChecks']); return { checks: CHECKS }; },
    },
    ...stubs(['Modal', 'Field', 'Input', 'Button', 'Icon', 'Combobox', 'Toggle', 'TimezoneSelect', 'AttachmentsField', 'PolicyAttachmentActions', 'ConfirmDialog', 'CodeBlock', 'ProposalBadge', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice']),
  });
  const render = () => { h.reset(); queries.length = 0; tree = sandbox.TaskEditor({ task, onClose() {}, devMap: {}, policies: [], scripts: [], defaultPolicyId }); return tree; };
  render();
  const find = (pred) => walk(pred, tree);
  const kinds = () => find((n) => n.type === 'button' && /^tasks\.kind\./.test(text(n))).map((n) => text(n).slice('tasks.kind.'.length));
  const input = (min, max) => find((n) => n.type === 'Input' && n.props.min === min && n.props.max === max)[0];
  return {
    calls, toasts, queries, render,
    tree: () => tree,
    find,
    kinds,
    pickKind(kind) { find((n) => n.type === 'button' && text(n) === 'tasks.kind.' + kind)[0].props.onClick(); render(); },
    picker: () => find((n) => n.type === 'Combobox' && n.props.placeholder === 'tasks.chooseChecks')[0],
    chips: () => find((n) => n.type === 'span' && n.children.flat(Infinity).some((c) => c?.type === 'button')).map(text),
    warningToggle: () => find((n) => n.type === 'label' && text(n).includes('tasks.triggerOnWarning')).map((l) => walk((n) => n.type === 'Toggle', l)[0])[0],
    cooldown: () => input(1, 1440),
    maxRuns: () => input(1, 100),
    saveButton: () => find((n) => n.type === 'Button' && n.props.variant === 'primary')[0],
    save: () => find((n) => n.type === 'Button' && n.props.variant === 'primary')[0].props.onClick(),
  };
}

test('TaskEditor makes a task that runs on check failure: checks and limits instead of targets and a schedule', async () => {
  const editor = editorHarness(null);
  assert.deepEqual(editor.kinds(), ['interval', 'daily', 'weekly', 'on_check_failure']);
  assert.equal(editor.picker(), undefined, 'no check picker for a scheduled task');
  editor.pickKind('daily');
  assert.equal(editor.find((n) => n.type === 'TimezoneSelect').length, 1, 'a daily task has a zone');
  editor.pickKind('on_check_failure');
  for (const gone of ['AttachmentsField', 'PolicyAttachmentActions', 'TimezoneSelect']) {
    assert.equal(editor.find((n) => n.type === gone).length, 0, `${gone} is not shown`);
  }
  assert.match(text(editor.tree()), /tasks\.onFailureHint/);
  assert.match(text(editor.tree()), /tasks\.triggerVarsHint/, 'says which variables the script gets');
  assert.deepEqual(editor.picker().props.options.map((o) => o.value), ['c1', 'c2'], 'server rules and unapproved AI checks cannot be linked');

  // Saving without a check is refused before anything is sent.
  await editor.save();
  assert.deepEqual(editor.toasts.map((a) => a[0]), ['tasks.pickCheck']);
  assert.equal(editor.calls.length, 0);

  editor.picker().props.onChange('c1');
  editor.render();
  editor.picker().props.onChange('c1');
  editor.render();
  assert.deepEqual(editor.chips(), ['Spooler running'], 'a check is linked once');
  assert.deepEqual(editor.picker().props.options.map((o) => o.value), ['c2'], 'a linked check leaves the picker');
  assert.equal(editor.warningToggle().props.checked, false, 'failing only by default');
  assert.equal(editor.cooldown().props.value, 15, '15 minutes by default');
  assert.equal(editor.maxRuns().props.value, 3);
  editor.warningToggle().props.onChange(true);
  editor.cooldown().props.onChange({ target: { value: '30' } });
  editor.maxRuns().props.onChange({ target: { value: '5' } });
  editor.render();
  await editor.save();
  assert.equal(editor.calls.length, 1);
  const [call, body] = editor.calls[0];
  assert.equal(call, 'createTask');
  assert.equal(body.schedule_kind, 'on_check_failure');
  assert.deepEqual(body.trigger_check_ids, ['c1']);
  assert.equal(body.trigger_on_warning, true);
  assert.equal(body.trigger_cooldown_sec, 1800);
  assert.equal(body.trigger_max_runs, 5);
  assert.equal(body.interval_sec, 0);
  assert.equal('attachments' in body, false, 'it is sent without targets');
});

test('TaskEditor keeps Save off while a limit is out of the range the server accepts', () => {
  const editor = editorHarness({ id: 't1', name: 'Restart Spooler', shell: 'bash', script: 'x', schedule_kind: 'on_check_failure', trigger_check_ids: ['c1'], timeout_sec: 600, enabled: true });
  assert.ok(!editor.saveButton().props.disabled);
  for (const [field, bad] of [['cooldown', '0'], ['cooldown', '1.5'], ['cooldown', '1441'], ['cooldown', ''], ['maxRuns', '0'], ['maxRuns', '2.5'], ['maxRuns', '101'], ['maxRuns', '']]) {
    const good = field === 'cooldown' ? '15' : '3';
    editor[field]().props.onChange({ target: { value: bad } });
    editor.render();
    assert.equal(editor.saveButton().props.disabled, true, `Save is off for ${field} ${JSON.stringify(bad)}`);
    editor[field]().props.onChange({ target: { value: good } });
    editor.render();
    assert.ok(!editor.saveButton().props.disabled, `Save is back on for ${field} ${good}`);
  }
  // A scheduled task has no such limits.
  editor.cooldown().props.onChange({ target: { value: '0' } });
  editor.pickKind('interval');
  assert.ok(!editor.saveButton().props.disabled);
});

test('TaskEditor loads a task that runs on check failure and saves what changed', async () => {
  const task = { id: 't1', name: 'Restart Spooler', shell: 'bash', script: 'systemctl restart cups', schedule_kind: 'on_check_failure',
    trigger_check_ids: ['c1', 'gone'], trigger_on_warning: true, trigger_cooldown_sec: 90, trigger_max_runs: 7, timeout_sec: 600, enabled: true, attachments: [] };
  const editor = editorHarness(task);
  assert.deepEqual(editor.chips(), ['Spooler running', 'tasks.unknownCheck'], 'a check no longer listed still shows, and can be removed');
  assert.equal(editor.warningToggle().props.checked, true);
  assert.equal(editor.cooldown().props.value, 2);
  assert.equal(editor.maxRuns().props.value, 7);
  const removeGone = editor.find((n) => n.type === 'span' && text(n).startsWith('tasks.unknownCheck'))[0];
  walk((n) => n.type === 'button', removeGone)[0].props.onClick();
  editor.render();
  await editor.save();
  const order = editor.calls.map((c) => c[0]);
  assert.deepEqual(order, ['updateTask'], 'an existing on_check_failure task saves in one update');
  const body = editor.calls[0][2];
  assert.deepEqual(body.trigger_check_ids, ['c1']);
  assert.equal(body.trigger_on_warning, true);
  assert.equal(body.trigger_cooldown_sec, 90, 'untouched sub-minute cooldown is preserved without rounding');
  assert.equal(body.trigger_max_runs, 7);
  assert.equal(body.clear_targets, undefined);
});

test('TaskEditor atomically clears a task\'s targets when switching to on_check_failure, and sends no checks when it stops being one', async () => {
  const scheduled = { id: 't2', name: 'Cleanup', shell: 'bash', script: 'x', schedule_kind: 'interval', interval_sec: 3600, timeout_sec: 600, enabled: true, timezone: 'UTC', attachments: [{ agent_id: 'a1' }] };
  const toFailure = editorHarness(scheduled);
  toFailure.pickKind('on_check_failure');
  toFailure.picker().props.onChange('c2');
  toFailure.render();
  await toFailure.save();
  assert.deepEqual(toFailure.calls.map((c) => c[0]), ['updateTask'], 'single atomic update with clear_targets instead of non-atomic detach');
  assert.equal(toFailure.calls[0][2].clear_targets, true);
  assert.deepEqual(toFailure.calls[0][2].trigger_check_ids, ['c2']);

  const onFailure = { id: 't3', name: 'Restart Spooler', shell: 'bash', script: 'x', schedule_kind: 'on_check_failure', trigger_check_ids: ['c1'], timeout_sec: 600, enabled: true, attachments: [] };
  const toInterval = editorHarness(onFailure);
  toInterval.pickKind('interval');
  assert.equal(toInterval.picker(), undefined);
  assert.equal(toInterval.find((n) => n.type === 'AttachmentsField').length, 1, 'targets are back');
  await toInterval.save();
  assert.deepEqual(toInterval.calls.map((c) => c[0]), ['updateTask', 'syncAttachments'], 'the update first, then the targets, as for any scheduled task');
  const body = toInterval.calls[0][2];
  assert.equal(body.schedule_kind, 'interval');
  assert.deepEqual(body.trigger_check_ids, [], 'its checks are unlinked');
  assert.equal(body.trigger_cooldown_sec, undefined);
});

test('TaskEditor opened in a policy does not offer a new task that runs on check failure', () => {
  assert.deepEqual(editorHarness(null, { defaultPolicyId: 'p1' }).kinds(), ['interval', 'daily', 'weekly']);
  const existing = { id: 't4', name: 'Restart Spooler', shell: 'bash', script: 'x', schedule_kind: 'on_check_failure', trigger_check_ids: ['c1'], timeout_sec: 600, enabled: true, attachments: [] };
  assert.deepEqual(editorHarness(existing, { defaultPolicyId: 'p1' }).kinds(), ['interval', 'daily', 'weekly', 'on_check_failure'], 'one that already is keeps its kind');
});

test('TaskEditor lists checks only for a user who may see them', async () => {
  const allowed = editorHarness(null);
  const [key, fn] = allowed.queries.find(([k]) => k[0] === 'task-trigger-checks');
  assert.deepEqual(plain(key), ['task-trigger-checks']);
  assert.deepEqual(plain(await fn()), { checks: CHECKS });
  assert.deepEqual(allowed.calls, [['listChecks']]);

  const denied = editorHarness(null, { can: (p) => p !== 'checks.view' });
  const [, deniedFn] = denied.queries.find(([k]) => k[0] === 'task-trigger-checks');
  assert.deepEqual(plain(await deniedFn()), { checks: [] });
  assert.equal(denied.calls.length, 0, 'no request without checks.view');
});

test('taskSchedule names every linked check without silently hiding unavailable ones', () => {
  const sandbox = run(taskSchedule, {});
  const task = { schedule_kind: 'on_check_failure', trigger_check_ids: ['c1', 'c2', 'gone'] };
  assert.equal(sandbox.taskSchedule(task, { c1: 'Spooler running', c2: 'Disk C:' }), 'tasks.onFailureOf:{"checks":"Spooler running, Disk C:, tasks.unknownCheck"}');
  assert.equal(sandbox.taskSchedule(task, {}), 'tasks.kind.on_check_failure');
  assert.equal(sandbox.taskSchedule(task), 'tasks.kind.on_check_failure');
  assert.equal(sandbox.taskSchedule({ schedule_kind: 'on_check_failure' }, { c1: 'x' }), 'tasks.kind.on_check_failure');
});

// tasksScreen renders the task list with the rows given.
function tasksScreen(tasks, { can = () => true } = {}) {
  const src = slice(rmm, 'function awaitingReview(', '\nfunction ProposalBadge(') + taskSchedule
    + slice(rmm, 'function TasksScreen(', '\n// The checks a task that runs on check failure is linked to');
  const h = hooks();
  const data = { tasks: { tasks }, 'pols-t': { policies: [] }, 'scripts-t': { scripts: [] }, 'checks-t': { checks: CHECKS } };
  const sandbox = run(src, {
    useState: h.useState,
    useAuth: () => ({ can }),
    useToast: () => ({ success() {}, info() {}, error() {} }),
    useQuery: (key) => ({ data: data[key[0]], loading: false }),
    useDeviceMap: () => ({}),
    tn: (k, n) => `${k}:${n}`,
    fmtDuration: (s) => `${s}s`,
    scheduleZone: (z) => z || 'UTC',
    fmtInterval: (s) => `${s}s`,
    useListPaging: () => ({ page: 0, pageSize: 100, setPage() {}, onPageSize() {} }),
    pageList: (items) => ({ items, total: items.length, first: items.length ? 1 : 0, last: items.length, current: 0, pageCount: 1, pageSize: 100 }),
    api: {},
    ...stubs(['Page', 'PageHeader', 'Button', 'EditProposalsPanel', 'Card', 'Icon', 'Input', 'ListPager', 'ProposalBadge', 'AppliesTo', 'Toggle', 'EmptyState', 'TaskEditor', 'ReviewModal', 'TaskReview', 'ConfirmDialog', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice']),
  });
  h.reset();
  return sandbox.TasksScreen();
}

test('The task list says where and when a task that runs on check failure runs, and offers no Run now', () => {
  const tree = tasksScreen([
    { id: 't1', name: 'Restart Spooler', schedule_kind: 'on_check_failure', trigger_check_ids: ['c1'], enabled: true, timeout_sec: 600 },
    { id: 't2', name: 'Cleanup', schedule_kind: 'interval', interval_sec: 3600, enabled: true, timeout_sec: 600 },
  ]);
  const rows = walk((n) => n.type === 'tr' && n.props.key !== undefined, tree);
  const [failure, scheduled] = rows;
  assert.equal(rows.length, 2);
  assert.match(text(failure), /tasks\.whereChecksFail/);
  assert.match(text(failure), /tasks\.onFailureOf:\{"checks":"Spooler running"\}/);
  assert.equal(walk((n) => n.type === 'AppliesTo', failure).length, 0);
  assert.equal(walk((n) => n.type === 'Button' && n.props.icon === 'play', failure).length, 0, 'no Run now');
  assert.equal(walk((n) => n.type === 'Button' && n.props.icon === 'edit', failure).length, 1, 'it can be edited');
  assert.equal(walk((n) => n.type === 'Icon' && n.props.name === 'alert', failure).length, 1);
  assert.equal(walk((n) => n.type === 'AppliesTo', scheduled).length, 1);
  assert.equal(walk((n) => n.type === 'Button' && n.props.icon === 'play', scheduled).length, 1, 'a scheduled task keeps Run now');
});

test('An AI proposal of a task that runs on check failure is reviewed with its checks and limits', () => {
  const src = slice(rmm, 'function ReviewRow(', '\n}\n') + '\n}\n' + taskSchedule
    + slice(rmm, '// TaskReview shows what approving a task switches on', '\n// CheckReview');
  const sandbox = run(src, { fmtDuration: (s) => `${s}s`, tn: (k, n) => `${k}:${n}`, scheduleZone: (z) => z || 'UTC', fmtInterval: (s) => `${s}s`, ...stubs(['CodeBlock', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice']) });
  const rows = (tree) => Object.fromEntries(walk((n) => n.type === 'div' && n.props.className === 'flex gap-3 text-[12.5px] py-1', tree)
    .map((r) => [text(r.children[0]), text(r.children[1])]));
  const proposal = { id: 't1', name: 'Restart Spooler', shell: 'bash', script: 'systemctl restart cups', schedule_kind: 'on_check_failure',
    trigger_check_ids: ['c1'], trigger_cooldown_sec: 1800, trigger_max_runs: 2, timeout_sec: 600, proposed_by: 'mcp:claude' };
  const shown = rows(sandbox.TaskReview({ task: proposal, checkNames: { c1: 'Spooler running' } }));
  assert.equal(shown['review.target'], 'tasks.whereChecksFail');
  assert.equal(shown['review.schedule'], 'tasks.onFailureOf:{"checks":"Spooler running"}');
  assert.equal(shown['tasks.triggerCooldown'], '1800s');
  assert.equal(shown['tasks.triggerMaxRuns'], '2');
  assert.equal('tasks.triggerOnWarning' in shown, false, 'failing only is the default and goes unsaid');
  assert.ok('tasks.triggerOnWarning' in rows(sandbox.TaskReview({ task: { ...proposal, trigger_on_warning: true }, checkNames: {} })));

  // With checksById, TaskReview surfaces each linked check's scope and deduplicated blast radius, and never hides unavailable checks.
  const checksById = { c1: CHECKS[0], c2: CHECKS[1] };
  const blast = rows(sandbox.TaskReview({ task: { ...proposal, trigger_check_ids: ['c1', 'c2', 'gone'] }, checksById }));
  assert.equal(blast['review.target'], 'Spooler running (host-1); Disk C: (Servers); tasks.unknownCheck — tasks.agents:2');
  const loading = rows(sandbox.TaskReview({ task: proposal, checksById, checksLoading: true }));
  assert.equal(loading['review.target'], 'state.loading');
  assert.equal(loading['review.schedule'], 'state.loading');

  const scheduled = rows(sandbox.TaskReview({ task: { ...proposal, schedule_kind: 'interval', interval_sec: 3600 }, target: 'host-1' }));
  assert.equal(scheduled['review.target'], 'host-1');
  assert.equal('tasks.triggerCooldown' in scheduled, false);
});

// alertDetail renders an alert's drawer with the events given.
function alertDetail(events, { can = () => true, navigate } = {}) {
  const src = slice(rmm, 'function AlertDetail(', '\n}\n') + '\n}\n';
  const closed = [];
  const sandbox = run(src, {
    useAuth: () => ({ can }),
    useQuery: () => ({ data: { alert: { id: 'al1', status: 'new', message: 'Spooler running failing', agent_hostname: 'host-1' }, events } }),
    tEnum: (prefix, v) => `${prefix}.${v}`,
    fmtTime: () => 'now',
    ...stubs(['Drawer', 'Card', 'Button', 'Icon', 'StatusPill', 'Skeleton', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice']),
  });
  const tree = sandbox.AlertDetail({ alertID: 'al1', onClose: () => closed.push(true), canManage: true, onAction() {}, navigate });
  const links = walk((n) => n.type === 'button' && text(n).includes('djobs.openInJobs'), tree);
  return { tree, links, closed };
}

test('An alert\'s timeline opens the job a task started for it', () => {
  const visits = [];
  const navigate = (...a) => visits.push(a);
  const events = [
    { id: 'e1', event_type: 'opened', actor: 'system', message: 'Spooler running failing', created_at: '' },
    { id: 'e2', event_type: 'task_run', actor: 'system', message: 'Task "Restart Spooler" started.', metadata: { job_id: 'j1', task_id: 't1', outcome: 'started' }, created_at: '' },
    { id: 'e3', event_type: 'task_run', actor: 'system', message: 'Task "Restart Spooler" did not start: limit', metadata: { job_id: null, task_id: 't1', outcome: 'limit' }, created_at: '' },
  ];
  const shown = alertDetail(events, { navigate });
  assert.match(text(shown.tree), /alerts\.event\.task_run/);
  assert.equal(shown.links.length, 1, 'only the run that started has a job to open');
  shown.links[0].props.onClick();
  assert.deepEqual(shown.closed, [true], 'the drawer closes');
  assert.deepEqual(plain(visits), [['jobs', { focus: 'j1' }]]);

  assert.equal(alertDetail(events, { navigate, can: (p) => p !== 'jobs.view' }).links.length, 0, 'not without jobs.view');
  assert.equal(alertDetail(events, {}).links.length, 0, 'not where the drawer cannot navigate');
});
