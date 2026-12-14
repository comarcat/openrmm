import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// The Patches > Compliance table keeps scan provenance to one line per device
// until it is asked for (per row, or for every row), and its "Download report"
// saves the CSV the server builds from the caller's own access.

const source = await readFile(new URL('../src/screens-patches.jsx', import.meta.url), 'utf8');
const deviceSource = await readFile(new URL('../src/screens-devices.jsx', import.meta.url), 'utf8');
const treeSource = await readFile(new URL('../src/fleet-tree.jsx', import.meta.url), 'utf8');
const apiSource = await readFile(new URL('../src/mockapi.jsx', import.meta.url), 'utf8');

const now = new Date().toISOString();
const verified = { status: 'succeeded', scan_mode: 'refreshed', last_success: now, last_metadata_refresh: now, last_attempt: now };
const failed = { status: 'failed', scan_mode: 'cached', error_code: 'refresh_failed', last_attempt: now };

function harness({ rows = [], download, stored = null } = {}) {
  const states = [], notices = [], saved = [], downloads = []; let cursor = 0;
  const storage = new Map(stored == null ? [] : [['rmm-scan-details:user-1', stored]]);
  const sandbox = {
    React: { createElement(type, props, ...children) { return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children }; }, Fragment: 'Fragment' },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useAuth: () => ({ can: () => true, user: { id: 'user-1' } }),
    useToast: () => Object.fromEntries(['error', 'info', 'success'].map((kind) => [kind, (...args) => notices.push({ kind, args })])),
    useQuery: (key) => ({ data: key[0] === 'compliance' ? { rows } : { patches: [], scan_state: verified }, loading: false }),
    api: {
      async downloadComplianceReport() { downloads.push(true); if (download instanceof Error) throw download; return download || { text: 'hostname\r\nhost-a\r\n', filename: 'patch-status-2026-12-09.csv' }; },
    },
    downloadText: (...args) => saved.push(args),
    localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, v) },
    t: (key, values) => key + (values ? JSON.stringify(values) : ''), tn: (key) => key, tEnum: (key, value) => key + '.' + value,
    cx: (...args) => args.filter(Boolean).join(' '), timeAgo: (v) => 'ago:' + v, Date,
    window: { dataBus: { emit() {} }, osLabel: (os) => os },
    ...Object.fromEntries(['Card', 'Button', 'Icon', 'Input', 'Select', 'Skeleton', 'EmptyState', 'OsIcon', 'ConfirmDialog'].map((name) => [name, name])),
  };
  sandbox.window.localStorage = sandbox.localStorage;
  vm.createContext(sandbox);
  vm.runInContext(transformSync(treeSource, { loader: 'jsx' }).code, sandbox);
  vm.runInContext(transformSync(source.slice(0, source.indexOf('function CatalogTab()')), { loader: 'jsx' }).code, sandbox);
  vm.runInContext(transformSync(deviceSource.slice(deviceSource.indexOf('function DevicePatches('), deviceSource.indexOf('window.DevicesScreen')), { loader: 'jsx' }).code, sandbox);
  let tree;
  const render = (device = false) => { cursor = 0; tree = device ? sandbox.DevicePatches({ id: 'dev-1' }) : sandbox.ComplianceTab(); return tree; };
  const find = (node, predicate, results = []) => { if (!node || typeof node !== 'object') return results; if (predicate(node)) results.push(node); (node.children || []).flat(Infinity).forEach((child) => find(child, predicate, results)); return results; };
  const text = (node) => typeof node === 'string' ? node : (node?.children || []).flat(Infinity).map(text).join(' ');
  const summaries = () => find(tree, (n) => n.props?.['data-scan-details']);
  const rowSummary = (id) => find(find(tree, (n) => n.type === 'tr' && n.props['data-agent-id'] === id)[0], (n) => n.props?.['data-scan-details'])[0];
  const button = (label) => find(tree, (n) => n.type === 'Button' && n.children.flat(Infinity).includes(label))[0];
  return { sandbox, notices, saved, downloads, storage, render, find: (p) => find(tree, p), text: (n) => text(n || tree), summaries, rowSummary, button };
}
const rows = [
  { agent_id: 'dev-a', hostname: 'host-a', status: 'compliant', scan_state: verified },
  { agent_id: 'dev-b', hostname: 'host-b', status: 'critical', scan_state: failed },
];

test('the fleet table shows one scan line per device until a row is expanded', () => {
  const ui = harness({ rows });
  ui.render();
  assert.deepEqual(ui.summaries().map((n) => n.props['data-scan-details']), ['closed', 'closed']);
  // Collapsed: short freshness and the last success only, no provenance lines.
  const a = ui.rowSummary('dev-a');
  assert.match(ui.text(a), /pscan\.short\.verified/);
  assert.match(ui.text(a), new RegExp('ago:' + now));
  assert.doesNotMatch(ui.text(), /pscan\.attempt|pscan\.catalog|pscan\.mode\./);
  assert.match(ui.text(ui.rowSummary('dev-b')), /pscan\.short\.failed/);
  assert.doesNotMatch(ui.text(), /pscan\.error\.refresh_failed/);

  // One row opens; the other stays a single line.
  const toggle = ui.find((n) => n.type === 'button' && n.props['aria-expanded'] === false)[1];
  assert.equal(toggle.props.title, 'pscan.details.show');
  toggle.props.onClick();
  ui.render();
  assert.equal(ui.rowSummary('dev-a').props['data-scan-details'], 'closed');
  const b = ui.rowSummary('dev-b');
  assert.equal(b.props['data-scan-details'], 'open');
  assert.match(ui.text(b), /pscan\.failed\s+·\s+pscan\.mode\.cached/);
  assert.match(ui.text(b), /pscan\.error\.refresh_failed/);
  assert.match(ui.text(b), /pscan\.attempt/);
  assert.match(ui.text(b), /pscan\.catalog/);
  assert.equal(ui.find((n) => n.type === 'button' && n.props['aria-expanded'] === true)[0].props.title, 'pscan.details.hide');
});

test('the toolbar expands and collapses every row, and the choice is remembered', () => {
  const ui = harness({ rows });
  ui.render();
  ui.find((n) => n.type === 'button' && n.props['aria-expanded'] === false)[0].props.onClick();
  ui.render();
  const all = ui.button('pscan.details.expandAll');
  assert.equal(all.props['aria-pressed'], false);
  all.props.onClick();
  ui.render();
  assert.deepEqual(ui.summaries().map((n) => n.props['data-scan-details']), ['open', 'open']);
  assert.equal(ui.storage.get('rmm-scan-details:user-1'), 'open');
  // A row closed by hand overrides the global choice until the next global one.
  ui.find((n) => n.type === 'button' && n.props['aria-expanded'] === true)[0].props.onClick();
  ui.render();
  assert.deepEqual(ui.summaries().map((n) => n.props['data-scan-details']), ['closed', 'open']);
  ui.button('pscan.details.collapseAll').props.onClick();
  ui.render();
  assert.deepEqual(ui.summaries().map((n) => n.props['data-scan-details']), ['closed', 'closed']);
  assert.equal(ui.storage.get('rmm-scan-details:user-1'), 'closed');

  // A stored "open" choice opens the table expanded next time.
  const again = harness({ rows, stored: 'open' });
  again.render();
  assert.deepEqual(again.summaries().map((n) => n.props['data-scan-details']), ['open', 'open']);
  assert.ok(again.button('pscan.details.collapseAll'));
});

test('the device page keeps the full scan provenance without a toggle', () => {
  const ui = harness();
  ui.render(true);
  assert.equal(ui.summaries().length, 0);
  assert.match(ui.text(), /pscan\.verified\s+·\s+pscan\.mode\.refreshed/);
  assert.match(ui.text(), /pscan\.attempt/);
  assert.match(ui.text(), /pscan\.catalog/);
});

test('Download report saves the server file under the server name, and reports failures', async () => {
  const ui = harness({ rows });
  ui.render();
  const button = ui.button('patches.downloadReport');
  assert.equal(button.props.disabled, false);
  assert.equal(button.props.title, 'patches.downloadReportHint');
  await button.props.onClick();
  assert.equal(ui.downloads.length, 1);
  assert.deepEqual(ui.saved, [['patch-status-2026-12-09.csv', 'hostname\r\nhost-a\r\n', 'text/csv']]);
  assert.deepEqual(ui.notices.map((n) => [n.kind, n.args[0]]), [['success', 'patches.reportDownloaded']]);

  const refused = harness({ rows, download: new Error('too many report downloads; wait a minute and try again') });
  refused.render();
  await refused.button('patches.downloadReport').props.onClick();
  assert.deepEqual(refused.saved, []);
  assert.deepEqual(refused.notices.map((n) => n.kind), ['error']);
  assert.deepEqual(refused.notices[0].args, ['patches.reportFailed', 'too many report downloads; wait a minute and try again']);
  refused.render();
  assert.equal(refused.button('patches.downloadReport').props.disabled, false, 'the button is usable again after a failure');

  const empty = harness({ rows: [] });
  empty.render();
  // An empty fleet shows the empty state; the toolbar button is disabled.
  assert.equal(empty.button('patches.downloadReport').props.disabled, true);
});

async function loadApi(respond) {
  const calls = [];
  const store = new Map([['rmm-ai-auth', JSON.stringify({ token: 'session-token', role: 'tech' })]]);
  const sandbox = {
    console, URL, URLSearchParams, setTimeout, clearTimeout,
    Event: class { constructor(type) { this.type = type; } },
    location: { origin: 'https://console.test', href: 'https://console.test/' },
    sessionStorage: { getItem: (k) => (store.has(k) ? store.get(k) : null), setItem: (k, v) => store.set(k, v), removeItem: (k) => store.delete(k) },
    t: (key, values) => key + (values ? JSON.stringify(values) : ''),
    async fetch(url, init) { calls.push({ url, init }); return respond(); },
    dispatchEvent() {},
  };
  sandbox.window = sandbox;
  sandbox.globalThis = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(apiSource, sandbox, { filename: 'mockapi.jsx' });
  return { api: sandbox.api, calls };
}

test('the client fetches the report with the session token and surfaces the server refusal', async () => {
  const ok = await loadApi(() => ({ ok: true, status: 200, headers: { get: (h) => (h === 'content-disposition' ? 'attachment; filename="patch-status-2026-12-09.csv"' : null) }, async text() { return 'hostname\r\n'; } }));
  const res = await ok.api.downloadComplianceReport();
  assert.equal(ok.calls[0].url, 'https://console.test/api/reports/compliance/csv');
  assert.equal(ok.calls[0].init.headers.Authorization, 'Bearer session-token');
  assert.equal(res.filename, 'patch-status-2026-12-09.csv');
  assert.equal(res.text, 'hostname\r\n');

  const limited = await loadApi(() => ({ ok: false, status: 429, headers: { get: () => null }, async json() { return { error: 'too many report downloads; wait a minute and try again' }; } }));
  await assert.rejects(limited.api.downloadComplianceReport(), /too many report downloads/);
  assert.equal(limited.calls.length, 1, 'a refused download is not retried into the same limit');
});
