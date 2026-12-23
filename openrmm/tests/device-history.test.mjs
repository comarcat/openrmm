import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// A device's History tab (docs/29-device-history.md).
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const read = (file) => readFile(path.join(root, file), 'utf8');

test('the device drawer has a History tab behind devices.view, after Tasks', async () => {
  const source = await read('src/screens-devices.jsx');
  const tabs = source.match(/<Tabs className="px-5" value=\{tab\} onChange=\{setTab\} tabs=\{\[(.*)\]\} \/>/);
  assert.ok(tabs, 'the device drawer tab list moved; update this test');
  const order = [...tabs[1].matchAll(/value: '([a-z]+)'/g)].map((m) => m[1]);
  assert.equal(order[order.indexOf('tasks') + 1], 'history');
  assert.match(tabs[1], /can\('devices\.view'\) && window\.DeviceHistory \? \[\{ value: 'history'/);
  assert.match(source, /tab === 'history' && can\('devices\.view'\) && window\.DeviceHistory && <window\.DeviceHistory device=\{d\}/);
});

test('the History tab is built into the console and reads the history endpoint', async () => {
  const build = await read('scripts/build.mjs');
  assert.match(build, /'src\/device-history\.jsx'/);
  const api = await read('src/mockapi.jsx');
  assert.match(api, /deviceHistory\(id, params\) \{ return GET\('\/api\/devices\/' \+ id \+ '\/history' \+ qs\(params\)\); \}/);
});

test('every audit action the server puts in a history has a request-worded label', async () => {
  const server = await read('../internal/store/store_device_history.go');
  const block = server.match(/var historyAuditActions = map\[string\]string\{([\s\S]*?)\n\}/);
  assert.ok(block, 'historyAuditActions moved; update this test');
  const actions = [...block[1].matchAll(/"([a-z_.]+)":/g)].map((m) => m[1]).sort();
  const ui = await read('src/device-history.jsx');
  const kinds = JSON.parse(ui.match(/const HISTORY_AUDIT_KINDS = (\[.*?\]);/)[1].replace(/'/g, '"')).sort();
  assert.deepEqual(kinds, actions);
  const en = await read('src/locales/en.jsx');
  for (const a of actions) assert.ok(en.includes(`'history.audit.${a}':`), `no label for ${a}`);
});

test('the server and console agree on the history categories', async () => {
  const server = await read('../internal/store/store_device_history.go');
  const consts = Object.fromEntries([...server.matchAll(/(History[A-Z][a-z]+)\s+= "([a-z]+)"/g)].map((m) => [m[1], m[2]]));
  const order = server.match(/var HistoryCategories = \[\]string\{([^}]*)\}/)[1].split(',').map((s) => consts[s.trim()]);
  const ui = await read('src/device-history.jsx');
  const cats = JSON.parse(ui.match(/const HISTORY_CATEGORIES = (\[.*?\]);/)[1].replace(/'/g, '"'));
  assert.deepEqual(cats, order);
});

// The tab itself, run with a stand-in for the server.
const code = transformSync(await read('src/device-history.jsx'), { loader: 'jsx' }).code;
const ALL = ['updates', 'scripts', 'tasks', 'alerts', 'remote', 'device', 'connection'];
const at = '2026-12-20T10:00:00Z';

function harness(page, { can = () => true, more = {} } = {}) {
  const states = []; const queries = []; const calls = []; const errors = []; let cursor = 0; let tree;
  const sandbox = {
    window: {}, Date, Set, Math,
    React: { Fragment: 'fragment', createElement(type, p, ...children) { return typeof type === 'function' ? type({ ...p, children }) : { type, props: p || {}, children }; } },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useEffect() {}, useToast: () => ({ error: (...a) => errors.push(a) }), useAuth: () => ({ can }),
    useQuery(key, load) { queries.push(key); sandbox.load = load; return page instanceof Error ? { error: page } : { data: page, loading: !page }; },
    api: { deviceHistory: async (id, params) => { calls.push({ id, ...params }); if (more instanceof Error) throw more; return more; } },
    t: (key, vars) => (vars ? key + ' ' + JSON.stringify(vars) : key), tEnum: (group, v) => group + ':' + v,
    cx: (...v) => v.filter(Boolean).join(' '), fmtTime: (v) => v, getLocale: () => 'en-US',
    ...Object.fromEntries(['Icon', 'Button', 'Toggle', 'EmptyState', 'Skeleton', 'StatusPill'].map((n) => [n, n])),
  };
  vm.createContext(sandbox); vm.runInContext(code, sandbox);
  const navigated = []; let closed = 0;
  const render = (id = 'd1') => { cursor = 0; tree = sandbox.DeviceHistory({ device: { id }, navigate: (...a) => navigated.push(a), onClose: () => { closed++; } }); return tree; };
  const walk = (pred, node, out) => { if (!node || typeof node !== 'object') return out; if (pred(node)) out.push(node); (node.children || []).flat(Infinity).forEach((c) => walk(pred, c, out)); return out; };
  render();
  const find = (pred, node = tree) => walk(pred, node, []);
  const text = (node = tree) => (node && typeof node === 'object' ? (node.children || []).flat(Infinity).map((c) => text(c ?? '')).join(' ') : typeof node === 'string' || typeof node === 'number' ? String(node) : '');
  return { render, find, text, calls, errors, queries, navigated, load: () => sandbox.load(), closed: () => closed,
    rows: () => find((n) => n.props['data-history']), filters: () => find((n) => n.type === 'button' && 'aria-pressed' in n.props),
    empty: () => find((n) => n.type === 'EmptyState')[0]?.props.title,
    button: (label) => find((n) => n.type === 'Button' && text(n).trim() === label)[0] };
}
const plain = (v) => JSON.parse(JSON.stringify(v));

test('with nothing filtered out, an empty history says there is none yet', () => {
  for (const categories of [ALL, ['device', 'connection'], ['remote', 'device', 'connection']]) {
    const ui = harness({ items: [], has_more: false, categories });
    assert.equal(ui.empty(), 'history.empty', categories.join());
    assert.deepEqual(ui.filters().map((b) => ui.text(b).trim()), categories.map((c) => 'history.cat.' + c), 'only the categories this person may see are offered');
    // Leaving one out is a filter; so is asking for problems only.
    ui.filters().find((b) => ui.text(b).includes('history.cat.device')).props.onClick(); ui.render();
    assert.equal(ui.empty(), 'history.emptyFiltered');
  }
  const ui = harness({ items: [], has_more: false, categories: ALL });
  ui.find((n) => n.type === 'Toggle')[0].props.onChange(true); ui.render();
  assert.equal(ui.empty(), 'history.emptyFiltered');
});

test('the filters are what the server is asked for', async () => {
  const ui = harness({ items: [], has_more: false, categories: ALL });
  await ui.load();
  ui.filters().find((b) => ui.text(b).includes('history.cat.connection')).props.onClick(); ui.render(); await ui.load();
  for (const b of ui.filters()) { ui.filters().find((x) => ui.text(x) === ui.text(b) && x.props['aria-pressed'])?.props.onClick(); ui.render(); }
  ui.find((n) => n.type === 'Toggle')[0].props.onChange(true); ui.render(); await ui.load();
  assert.deepEqual(plain(ui.calls), [
    { id: 'd1', categories: 'updates,scripts,tasks,alerts,remote,device' },
    { id: 'd1', categories: ALL.join(',') },
    { id: 'd1', categories: 'none', problems: 1 },
  ]);
});

test('history distinguishes an estimated restart from a confirmed boot change', () => {
  const restart = { at, category: 'device', kind: 'restarted', outcome: 'info', actor: 'system' };
  const ui = harness({ has_more: false, categories: ALL, items: [
    { ...restart, id: 'event:1', detail: { estimated: true } },
    { ...restart, id: 'event:2' },
  ] });
  assert.ok(ui.text(ui.rows()[0]).includes('history.kind.restartEstimated'));
  assert.ok(ui.text(ui.rows()[1]).includes('history.kind.restarted'));
});

test('a failed entry opens to its error, and a job links to Jobs only for who may see it', () => {
  const page = { has_more: false, categories: ALL, items: [
    { id: 'event:1', at, category: 'updates', kind: 'patch_failed', outcome: 'failed', title: 'KB5002', actor: 'system', detail: { kb: 'KB5002', error: '0x80240022' } },
    { id: 'event:2', at, category: 'updates', kind: 'patch_scan_failed', outcome: 'failed', actor: 'system', detail: { error_code: 'something new' } },
    { id: 'job:1', at, category: 'scripts', kind: 'job', outcome: 'failed', title: 'Clear temp', actor: 'dana', detail: { job_id: 'j1', status: 'failed', output_tail: 'Access is denied.' } },
    { id: 'event:3', at, category: 'device', kind: 'restarted', outcome: 'info', actor: 'system' },
  ] };
  for (const mayOpen of [true, false]) {
    const ui = harness(page, { can: (p) => p !== 'jobs.view' || mayOpen });
    assert.ok(!ui.text().includes('0x80240022'));
    const opens = (row) => ui.find((n) => n.type === 'button', row);
    assert.deepEqual(ui.rows().map((r) => opens(r).length), [1, 1, 1, 0], 'a restart has nothing to open');
    for (const i of [0, 1, 2]) { opens(ui.rows()[i])[0].props.onClick(); ui.render(); }
    assert.ok(ui.text(ui.rows()[0]).includes('0x80240022'));
    assert.ok(ui.text(ui.rows()[1]).includes('pscan.error.scan_failed'), 'an unknown code still reads as a failed scan');
    assert.ok(ui.text(ui.rows()[2]).includes('Access is denied.'));
    assert.equal(!!ui.button('history.openJob'), mayOpen);
    if (mayOpen) {
      ui.button('history.openJob').props.onClick();
      assert.deepEqual(plain(ui.navigated), [['jobs', { focus: 'j1' }]]);
      assert.equal(ui.closed(), 1);
    }
  }
});

test('Load older continues from the cursor, repeats nothing and ends', async () => {
  const entry = (id) => ({ id, at, category: 'device', kind: 'restarted', outcome: 'info', actor: 'system' });
  const first = { items: [entry('event:1'), entry('event:2')], has_more: true, next_cursor: 'c1', categories: ALL };
  const ui = harness(first, { more: { items: [entry('event:2'), entry('event:3')], has_more: false, categories: ALL } });
  await ui.button('history.loadMore').props.onClick(); ui.render();
  assert.equal(ui.calls[0].cursor, 'c1');
  assert.deepEqual(ui.rows().map((r) => r.props['data-history']), ['event:1', 'event:2', 'event:3']);
  assert.equal(ui.button('history.loadMore'), undefined);
  const failing = harness(first, { more: new Error('offline') });
  await failing.button('history.loadMore').props.onClick(); failing.render();
  assert.deepEqual(plain(failing.errors), [['history.loadFailed', 'offline']]);
  assert.equal(failing.rows().length, 2, 'what was already loaded stays');
});

test('people, the assistant, the agent and the server are named', () => {
  const actors = ['dana', 'ai:dana', 'agent', 'system', ''];
  const ui = harness({ has_more: false, categories: ALL, items: actors.map((actor, i) => ({ id: 'audit:' + i, at, category: 'device', kind: 'device.update', outcome: 'info', actor })) });
  assert.deepEqual(ui.rows().map((r) => ['dana', 'history.ai', 'history.agent', 'history.system'].find((n) => ui.text(r).split(/\s+/).includes(n))),
    ['dana', 'history.ai', 'history.agent', 'history.system', 'history.system']);
});

test('every category has an icon the console can draw', async () => {
  const icons = await read('src/icons.jsx');
  const ui = harness({ items: [], has_more: false, categories: ALL });
  for (const b of ui.filters()) {
    const { name } = ui.find((n) => n.type === 'Icon', b)[0].props;
    assert.match(icons, new RegExp(`^  ['"]?${name}['"]?:`, 'm'), `${name} is not in the icon set`);
  }
});

test('job actor names preserve who acted for the user', () => {
  const items = ['uid', 'ai:uid', 'mcp:uid'].map((actor, i) => ({
    id: 'job:' + i, at, category: 'scripts', kind: 'job', outcome: 'ok', actor, actor_name: 'dana',
  }));
  const ui = harness({ items, categories: ALL });
  const [human, assistant, mcp] = ui.rows().map((row) => ui.text(row));
  assert.match(human, /dana/);
  assert.doesNotMatch(human, /audit.aiAs|MCP/);
  assert.match(assistant, /audit.aiAs.*dana/);
  assert.match(mcp, /MCP.*dana/);
});

test('a late history page stays on the device it came from', async () => {
  const first = { items: [{ id: 'event:new', at, category: 'device', kind: 'restarted', outcome: 'info' }], has_more: true, next_cursor: 'c1', categories: ALL };
  const ui = harness(first, { more: { items: [{ id: 'event:old', at, category: 'device', kind: 'restarted', outcome: 'info' }] } });
  const pending = ui.button('history.loadMore').props.onClick();
  ui.render('d2');
  await pending;
  ui.render('d2');
  assert.equal(ui.rows().length, 1);
});
