import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// Patches > Compliance draws the fleet a page of devices at a time, in the list
// and in the Client > Site > Department tree, as Reports does.

const source = await readFile(new URL('../src/screens-patches.jsx', import.meta.url), 'utf8');
const treeSource = await readFile(new URL('../src/fleet-tree.jsx', import.meta.url), 'utf8');

const pad = (i) => String(i).padStart(3, '0');
const devices = (prefix, n, org = {}) => Array.from({ length: n }, (_, i) => ({ agent_id: prefix + '-' + pad(i + 1), hostname: prefix + '-' + pad(i + 1), os: 'linux', status: 'compliant', missing_total: 0, ...org }));
const orgA1 = { client_id: 'A', client: 'Alpha', site_id: 'a1', site: 'A one' };
const orgA2 = { client_id: 'A', client: 'Alpha', site_id: 'a2', site: 'A two' };
const orgA3 = { client_id: 'A', client: 'Alpha', site_id: 'a3', site: 'A three' };
const orgB = { client_id: 'B', client: 'Beta', site_id: 'b1', site: 'B one', group_id: 'd1', department: 'Desk' };

function harness({ rows = [], stored = {} } = {}) {
  const states = [], calls = []; let cursor = 0, tree;
  const storage = new Map(Object.entries(stored));
  const sandbox = {
    React: { createElement(type, props, ...children) { return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children }; }, Fragment: 'Fragment' },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useAuth: () => ({ can: () => true, user: { id: 'user-1' } }),
    useToast: () => ({ success() {}, error() {}, info() {} }),
    useQuery: () => ({ data: { rows }, loading: false }),
    api: { async scanFleetPatches(ids, opts) { calls.push(['scanFleetPatches', ids, opts]); return { dispatched: ids.length }; } },
    localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, v) },
    t: (key, values) => key + (values ? JSON.stringify(values) : ''), tn: (key, n) => key + ':' + n, tEnum: (key, value) => key + '.' + value,
    cx: (...args) => args.filter(Boolean).join(' '), timeAgo: (v) => 'ago:' + v, Date,
    window: { dataBus: { emit() {} }, RebootStatusBadge: 'RebootStatusBadge', osLabel: (os) => os },
    ...Object.fromEntries(['Card', 'Button', 'Icon', 'Input', 'Select', 'Skeleton', 'EmptyState', 'OsIcon', 'ConfirmDialog', 'ComplianceBadge'].map((name) => [name, name])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(treeSource, { loader: 'jsx' }).code, sandbox);
  vm.runInContext(transformSync(source.slice(0, source.indexOf('function CatalogTab()')), { loader: 'jsx' }).code, sandbox);
  const walk = (node, predicate) => !node || typeof node !== 'object' ? [] : [...(predicate(node) ? [node] : []), ...(node.children || []).flat(Infinity).flatMap((n) => walk(n, predicate))];
  const text = (node) => typeof node === 'string' || typeof node === 'number' ? String(node) : (node?.children || []).flat(Infinity).map(text).join(' ');
  const render = () => { cursor = 0; tree = sandbox.ComplianceTab(); return tree; };
  const find = (predicate) => walk(tree, predicate);
  const pager = () => find((n) => n.props?.['data-pager'] === 'compliance')[0];
  const nav = (title) => find((n) => n.type === 'Button' && n.props.title === title)[0];
  render();
  return {
    calls, storage, render, find, sandbox,
    shown: () => find((n) => n.type === 'tr' && n.props['data-agent-id']).map((n) => n.props['data-agent-id']),
    lines: () => find((n) => n.type === 'tr' && (n.props['data-agent-id'] || n.props['data-fleet-group'])).map((n) => n.props['data-fleet-group'] || n.props['data-agent-id']),
    pagerText: () => text(pager()),
    pager,
    next: () => { nav('rep.nextPage').props.onClick(); render(); },
    prev: () => { nav('rep.prevPage').props.onClick(); render(); },
    nav,
    search: (value) => { find((n) => n.type === 'Input')[0].props.onChange({ target: { value } }); render(); },
    sort: (label) => { find((n) => n.type === 'th' && walk(n, (c) => c.type === 'button' && c.children.includes(label)).length)[0].children.flat(Infinity)[0].props.onClick(); render(); },
    pageSize: (value) => { find((n) => n.type === 'Select')[0].props.onChange({ target: { value } }); render(); },
    view: (mode) => { find((n) => n.type === 'button' && n.children.flat(Infinity).includes('fleetTree.' + mode))[0].props.onClick(); render(); },
    toggle: (key) => { walk(find((n) => n.type === 'tr' && n.props['data-fleet-group'] === key)[0], (n) => n.type === 'button')[0].props.onClick({ stopPropagation() {} }); render(); },
    click: (label) => find((n) => n.type === 'Button' && n.children.flat(Infinity).includes(label))[0].props.onClick(),
  };
}

const page = (entries, at, size) => JSON.parse(JSON.stringify(harness().sandbox.window.FleetTree.page(entries, at, size)));
const project = (rows, closed = {}) => harness().sandbox.window.FleetTree.project(rows, (r) => r, (r) => r.agent_id, closed);
const keys = (result) => result.entries.map((e) => e.key.replace(/^agent:/, ''));

test('a tree page is counted in devices and repeats the branch above them', () => {
  const entries = project([...devices('a', 150, orgA1), ...devices('b', 30, orgB)]);
  const first = page(entries, 0, 100);
  assert.deepEqual([first.total, first.pageCount, first.current, first.first, first.last], [180, 2, 0, 1, 100]);
  assert.deepEqual(keys(first).slice(0, 3), ['client:A', 'site:a1', 'a-001']);
  assert.equal(first.entries.filter((e) => e.kind === 'agent').length, 100);
  assert.ok(!keys(first).includes('client:B'));

  // Page 2 opens under its own Client and Site rows, which still count the
  // whole branch, not the devices of this page.
  const second = page(entries, 1, 100);
  assert.deepEqual(keys(second).slice(0, 3), ['client:A', 'site:a1', 'a-101']);
  assert.equal(second.entries[0].count, 150);
  assert.deepEqual(keys(second).slice(52, 56), ['client:B', 'site:b1', 'dept:d1', 'b-001']);
  assert.equal(second.entries.filter((e) => e.kind === 'agent').length, 80);
  assert.deepEqual([second.first, second.last], [101, 180]);
  // No branch row appears twice on a page.
  assert.equal(new Set(keys(second)).size, keys(second).length);

  // A page past the end is the last page.
  assert.equal(page(entries, 9, 100).current, 1);
  assert.equal(page(entries, -3, 100).current, 0);
});

test('a department split across pages is repeated on the next page', () => {
  const entries = project(devices('b', 120, orgB));
  assert.deepEqual(keys(page(entries, 1, 100)).slice(0, 4), ['client:B', 'site:b1', 'dept:d1', 'b-101']);
});

test('a collapsed branch stays on the page where its devices would have been', () => {
  const rows = [...devices('a', 100, orgA1), ...devices('x', 20, orgA2), ...devices('z', 10, orgA3)];
  // Sites sort by name: A one, A three, A two. Collapse "A three" (z), which
  // comes right after the 100th device.
  const entries = project(rows, { 'site:a3': true });
  const first = page(entries, 0, 100), second = page(entries, 1, 100);
  assert.equal(first.total, 120, 'a collapsed branch hides its devices from the count');
  assert.ok(!keys(first).includes('site:a3'));
  assert.deepEqual(keys(second).slice(0, 3), ['client:A', 'site:a3', 'site:a2']);
  assert.equal(second.entries.find((e) => e.key === 'site:a3').expanded, false);

  // At the very end, a collapsed branch is on the last page, not a page of its own.
  const tail = project([...devices('a', 100, orgA1), ...devices('z', 10, orgA3)], { 'site:a3': true });
  const only = page(tail, 0, 100);
  assert.equal(only.pageCount, 1);
  assert.equal(keys(only).at(-1), 'site:a3');

  // Everything collapsed: one page with the collapsed clients and no devices.
  const closed = page(project(rows.concat(devices('b', 5, orgB)), { 'client:A': true, 'client:B': true }), 0, 100);
  assert.deepEqual([closed.total, closed.pageCount, closed.first, closed.last], [0, 1, 0, 0]);
  assert.deepEqual(keys(closed), ['client:A', 'client:B']);
});

test('Compliance draws one page of devices in the list', () => {
  const ui = harness({ rows: devices('h', 230) });
  assert.equal(ui.shown().length, 100);
  assert.deepEqual([ui.shown()[0], ui.shown().at(-1)], ['h-001', 'h-100']);
  assert.match(ui.pagerText(), /rep\.showing\{"range":"1–100","total":230\}/);
  assert.match(ui.pagerText(), /audit\.pageOf\{"page":1,"pages":3\}/);
  assert.equal(ui.nav('rep.prevPage').props.disabled, true);
  ui.next(); ui.next();
  assert.deepEqual([ui.shown()[0], ui.shown().length], ['h-201', 30]);
  assert.equal(ui.nav('rep.nextPage').props.disabled, true);
  ui.prev();
  assert.equal(ui.shown()[0], 'h-101');
});

test('Compliance draws one page of devices in the tree, under their branch', () => {
  const ui = harness({ rows: [...devices('a', 150, orgA1), ...devices('b', 30, orgB)] });
  assert.deepEqual(ui.lines().slice(0, 3), ['client:A', 'site:a1', 'a-001']);
  assert.equal(ui.shown().length, 100);
  ui.next();
  assert.deepEqual(ui.lines().slice(0, 3), ['client:A', 'site:a1', 'a-101']);
  assert.equal(ui.shown().length, 80);
  // Collapsing a branch on another page keeps this page (now clamped) usable.
  ui.toggle('client:B');
  assert.match(ui.pagerText(), /"range":"101–150","total":150/);
  assert.equal(ui.lines().at(-1), 'client:B');
});

test('a new search, sort, view or page size starts at page 1; a branch toggle keeps the page', () => {
  const rows = [...devices('a', 100, orgA1), ...devices('x', 130, orgA2)];
  const ui = harness({ rows });
  ui.next();
  assert.equal(ui.shown()[0], 'x-001');
  // Closing this page's branch leaves one page (shown clamped); opening it
  // again returns to page 2, since a toggle is not a new listing.
  ui.toggle('site:a2');
  assert.match(ui.pagerText(), /"page":1,"pages":1/);
  ui.toggle('site:a2');
  assert.match(ui.pagerText(), /"page":2,"pages":3/);
  assert.equal(ui.shown()[0], 'x-001');

  ui.search('x-');
  assert.match(ui.pagerText(), /"page":1,"pages":2/);
  ui.next();
  ui.sort('patches.col.host');
  assert.match(ui.pagerText(), /"page":1,/);
  ui.next();
  ui.view('flat');
  assert.match(ui.pagerText(), /"page":1,/);
  ui.next();
  ui.pageSize('250');
  assert.match(ui.pagerText(), /"page":1,"pages":1/);
  assert.equal(ui.storage.get('rmm-patch-compliance-page-size'), '250');
  // Back to 100 (a tampered size is the default): an earlier page under the
  // same search and size is not revived; the listing starts at page 1.
  ui.pageSize('100000');
  assert.equal(ui.storage.get('rmm-patch-compliance-page-size'), '100');
  assert.match(ui.pagerText(), /"page":1,"pages":2/);
  assert.equal(ui.shown().length, 100);
});

test('the page size is remembered, and only the offered sizes are taken from storage', () => {
  assert.equal(harness({ rows: devices('h', 600), stored: { 'rmm-patch-compliance-page-size': '500' } }).shown().length, 500);
  for (const bad of ['100000', '7', 'abc', '']) {
    assert.equal(harness({ rows: devices('h', 600), stored: { 'rmm-patch-compliance-page-size': bad } }).shown().length, 100, bad);
  }
  // Catalog and Compliance keep separate choices.
  assert.equal(harness({ rows: devices('h', 600), stored: { 'rmm-patch-catalog-page-size': '500' } }).shown().length, 100);
});

test('Scan all still covers every device the filter leaves, not only the page', async () => {
  const ui = harness({ rows: devices('h', 230) });
  ui.next();
  await ui.click('patches.scanAll');
  assert.equal(ui.calls.length, 1);
  assert.equal(ui.calls[0][1].length, 230);
});

test('no devices or up to minimum page size: no pager; above 50: pager shown', () => {
  assert.equal(harness({ rows: [] }).pager(), undefined);
  assert.equal(harness({ rows: devices('h', 50) }).pager(), undefined);
  assert.ok(harness({ rows: devices('h', 51) }).pager());
});
