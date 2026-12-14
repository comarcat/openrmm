import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// Patches > Catalog draws a fleet's updates a page at a time, as Reports does,
// so a catalog of thousands is not thousands of table rows.

const source = await readFile(new URL('../src/screens-patches.jsx', import.meta.url), 'utf8');
// The real OS-family rule from icons.jsx, so the filter is tested against what Devices uses.
const icons = await readFile(new URL('../src/icons.jsx', import.meta.url), 'utf8');
const osFamilySource = icons.slice(icons.indexOf('function osFamily('), icons.indexOf('function osLabel('));

const patch = (i, extra = {}) => ({ id: 'p-' + i, title: 'Update ' + String(i).padStart(4, '0'), identifier: 'pkg-' + i, os: 'linux', classification: 'security', approval: 'pending', pending_count: 1, ...extra });
const catalog = (n, extra) => Array.from({ length: n }, (_, i) => patch(i + 1, typeof extra === 'function' ? extra(i + 1) : extra));

function harness({ patches = [], stored = null } = {}) {
  const states = [], calls = []; let cursor = 0;
  const data = { patches };
  const storage = new Map(stored == null ? [] : [['rmm-patch-catalog-page-size', stored]]);
  const sandbox = {
    React: { createElement(type, props, ...children) { return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children }; }, Fragment: 'Fragment' },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useAuth: () => ({ can: () => true, user: { id: 'user-1' } }),
    useToast: () => ({ success() {}, error() {}, info() {} }),
    useQuery: () => ({ data, loading: false }),
    api: { async approvePatch(id, body) { calls.push([id, body.decision]); } },
    localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, v) },
    t: (key, values) => key + (values ? JSON.stringify(values) : ''), tn: (key) => key, tEnum: (key, value) => key + '.' + value,
    cx: (...args) => args.filter(Boolean).join(' '), timeAgo: (v) => 'ago:' + v, Date,
    window: { dataBus: { emit() {} } },
    ...Object.fromEntries(['Card', 'Button', 'Icon', 'Input', 'Select', 'Skeleton', 'EmptyState', 'OsIcon', 'ConfirmDialog', 'Badge', 'Pill'].map((name) => [name, name])),
  };
  vm.createContext(sandbox);
  vm.runInContext(osFamilySource + '\nwindow.osFamily = osFamily;', sandbox);
  vm.runInContext(transformSync(source.slice(0, source.indexOf('function PoliciesTab(')), { loader: 'jsx' }).code, sandbox);
  let tree;
  const render = () => { cursor = 0; tree = sandbox.CatalogTab(); return tree; };
  const find = (node, predicate, results = []) => { if (!node || typeof node !== 'object') return results; if (predicate(node)) results.push(node); (node.children || []).flat(Infinity).forEach((child) => find(child, predicate, results)); return results; };
  const text = (node) => typeof node === 'string' || typeof node === 'number' ? String(node) : (node?.children || []).flat(Infinity).map(text).join(' ');
  const shown = () => find(tree, (n) => n.type === 'tr' && n.props.key).map((n) => n.props.key);
  const pager = () => find(tree, (n) => n.props?.['data-pager'] === 'catalog')[0];
  const pagerText = () => text(pager());
  const nav = (title) => find(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const select = () => find(pager(), (n) => n.type === 'Select')[0];
  const osSelect = () => find(tree, (n) => n.type === 'Select' && n.props['data-filter'] === 'os')[0];
  const listButton = (key) => find(tree, (n) => n.type === 'button' && n.children.flat(Infinity).includes('patches.list.' + key))[0];
  const search = () => find(tree, (n) => n.type === 'Input')[0];
  return { data, calls, storage, render, shown, pager, pagerText, nav, select, osSelect, listButton, search, find: (p) => find(tree, p), text: (n) => text(n) };
}

test('a large catalog is drawn a page at a time', () => {
  const ui = harness({ patches: catalog(1234) });
  ui.render();
  assert.equal(ui.shown().length, 100, 'the default page is 100 rows, not the whole catalog');
  assert.deepEqual(ui.shown().slice(0, 2), ['p-1', 'p-2']);
  assert.match(ui.pagerText(), /rep\.showing\{"range":"1–100","total":1234\}/);
  assert.match(ui.pagerText(), /audit\.pageOf\{"page":1,"pages":13\}/);
  assert.equal(ui.nav('rep.prevPage').props.disabled, true);
  assert.equal(ui.nav('rep.nextPage').props.disabled, false);

  ui.nav('rep.nextPage').props.onClick();
  ui.render();
  assert.equal(ui.shown()[0], 'p-101');
  assert.equal(ui.shown().at(-1), 'p-200');
  assert.match(ui.pagerText(), /"range":"101–200"/);

  // The last page holds only what is left, and cannot go further.
  for (let i = 0; i < 20; i++) { const next = ui.nav('rep.nextPage'); if (next.props.disabled) break; next.props.onClick(); ui.render(); }
  assert.equal(ui.shown().length, 34);
  assert.equal(ui.shown().at(-1), 'p-1234');
  assert.match(ui.pagerText(), /"range":"1201–1234"/);
  assert.match(ui.pagerText(), /audit\.pageOf\{"page":13,"pages":13\}/);
  assert.equal(ui.nav('rep.nextPage').props.disabled, true);
});

test('the page size is the user choice, remembered, and only the offered sizes are taken', () => {
  const ui = harness({ patches: catalog(600) });
  ui.render();
  assert.deepEqual(ui.select().children.flat(Infinity).map((n) => n.props.value), ['50', '100', '250', '500']);
  ui.nav('rep.nextPage').props.onClick();
  ui.render();
  ui.select().props.onChange({ target: { value: '250' } });
  ui.render();
  assert.equal(ui.select().props.value, '250');
  assert.equal(ui.shown().length, 250);
  assert.equal(ui.shown()[0], 'p-1', 'a new page size starts at the first page');
  assert.equal(ui.storage.get('rmm-patch-catalog-page-size'), '250');

  const again = harness({ patches: catalog(600), stored: '500' });
  again.render();
  assert.equal(again.shown().length, 500);

  // Anything else in storage (or a tampered select) is the default, not a
  // page of 100000 rows.
  for (const bad of ['100000', '7', 'abc', '']) {
    const odd = harness({ patches: catalog(600), stored: bad });
    odd.render();
    assert.equal(odd.shown().length, 100, bad);
  }
  ui.select().props.onChange({ target: { value: '100000' } });
  ui.render();
  assert.equal(ui.shown().length, 100);
  assert.equal(ui.storage.get('rmm-patch-catalog-page-size'), '100');
});

test('each list and each search starts at its first page and pages its own rows', () => {
  const patches = catalog(450, (i) => (i % 3 === 0 ? { approval: 'approved', pending_count: 0, approved_count: 1 } : {}));
  const ui = harness({ patches });
  ui.render();
  // React draws the table again after each click; so does the test.
  for (let i = 0; i < 2; i++) { ui.nav('rep.nextPage').props.onClick(); ui.render(); }
  assert.match(ui.pagerText(), /"page":3,"pages":5/);

  ui.listButton('approved').props.onClick();
  ui.render();
  assert.equal(ui.listButton('approved').props['aria-pressed'], true);
  assert.equal(ui.shown()[0], 'p-3');
  assert.match(ui.pagerText(), /"range":"1–100","total":150/);
  assert.match(ui.pagerText(), /"page":1,"pages":2/);

  ui.nav('rep.nextPage').props.onClick();
  ui.render();
  ui.search().props.onChange({ target: { value: 'Update 00' } });
  ui.render();
  assert.equal(ui.shown().length, 33);
  assert.equal(ui.pager(), undefined, 'pager hidden when filtered down to <= 50 rows');
  assert.ok(ui.shown().every((id) => Number(id.slice(2)) < 100 && Number(id.slice(2)) % 3 === 0));
});

test('a list that shrinks under the open page falls back to its last page', () => {
  const ui = harness({ patches: catalog(300) });
  ui.render();
  // React draws the table again after each click; so does the test.
  for (let i = 0; i < 2; i++) { ui.nav('rep.nextPage').props.onClick(); ui.render(); }
  assert.equal(ui.shown()[0], 'p-201');
  // Approvals elsewhere moved most rows out of the list.
  ui.data.patches = catalog(120);
  ui.render();
  assert.match(ui.pagerText(), /"page":2,"pages":2/);
  assert.deepEqual([ui.shown()[0], ui.shown().length], ['p-101', 20]);
  ui.nav('rep.prevPage').props.onClick();
  ui.render();
  assert.equal(ui.shown()[0], 'p-1', 'Previous goes back from the page shown, not the one that vanished');
});

test("actions on a later page act on that page's own rows", async () => {
  const ui = harness({ patches: catalog(150) });
  ui.render();
  ui.nav('rep.nextPage').props.onClick();
  ui.render();
  const row = ui.find((n) => n.type === 'tr' && n.props.key === 'p-120')[0];
  assert.ok(row, 'row 120 is on page 2');
  const buttons = [];
  const walk = (n) => { if (!n || typeof n !== 'object') return; if (n.type === 'Button' && n.props.variant === 'success') buttons.push(n); (n.children || []).flat(Infinity).forEach(walk); };
  walk(row);
  assert.equal(buttons.length, 1);
  await buttons[0].props.onClick();
  assert.deepEqual(ui.calls, [['p-120', 'approve']]);
});

test('an empty or up-to-50 catalog hides the pager; 51+ shows it', () => {
  const none = harness({ patches: [] });
  none.render();
  assert.equal(none.pager(), undefined, 'no pager under the empty state');
  const few = harness({ patches: catalog(3) });
  few.render();
  assert.equal(few.shown().length, 3);
  assert.equal(few.pager(), undefined, 'no pager for 3 items');
  const atMin = harness({ patches: catalog(50) });
  atMin.render();
  assert.equal(atMin.shown().length, 50);
  assert.equal(atMin.pager(), undefined, 'no pager at minimum page size (50)');
  const overMin = harness({ patches: catalog(51) });
  overMin.render();
  assert.equal(overMin.shown().length, 51);
  assert.match(overMin.pagerText(), /"range":"1–51","total":51/);
  assert.equal(overMin.nav('rep.prevPage').props.disabled, true);
  assert.equal(overMin.nav('rep.nextPage').props.disabled, true);
});

test('the operating-system filter narrows the rows and the list counts, and starts at page 1', () => {
  const linux = catalog(150);
  const windows = Array.from({ length: 30 }, (_, i) => patch(1001 + i, i % 2 ? { os: 'windows', approval: 'approved', pending_count: 0, approved_count: 1 } : { os: 'windows' }));
  const mac = [patch(2001, { os: 'darwin' })];
  const ui = harness({ patches: [...linux, ...windows, ...mac] });
  ui.render();
  const options = ui.osSelect().children.flat(Infinity);
  assert.deepEqual(options.map((n) => n.props.value), ['all', 'Windows', 'macOS', 'Linux'], 'the same families as Devices');
  assert.equal(options[0].children.flat(Infinity)[0], 'devices.filter.allOs');
  assert.equal(ui.osSelect().props['aria-label'], 'devices.col.os');
  assert.equal(ui.osSelect().props.value, 'all');
  assert.match(ui.pagerText(), /"total":181/);
  ui.nav('rep.nextPage').props.onClick();
  ui.render();

  ui.osSelect().props.onChange({ target: { value: 'Windows' } });
  ui.render();
  assert.equal(ui.osSelect().props.value, 'Windows');
  assert.equal(ui.shown().length, 30);
  assert.ok(ui.shown().every((id) => Number(id.slice(2)) > 1000 && Number(id.slice(2)) < 2000));
  assert.equal(ui.pager(), undefined, 'pager hidden when Windows filter has <= 50 rows');
  assert.match(ui.text(ui.listButton('all')), /\b30\b/, 'the list counts follow the chosen system');
  assert.match(ui.text(ui.listButton('approved')), /\b15\b/);

  // The filter combines with the list and the search.
  ui.listButton('approved').props.onClick();
  ui.render();
  assert.equal(ui.shown().length, 15);
  ui.search().props.onChange({ target: { value: 'Update 1002' } });
  ui.render();
  assert.deepEqual(ui.shown(), ['p-1002']);
  ui.search().props.onChange({ target: { value: '' } });
  ui.listButton('all').props.onClick();

  // darwin is macOS, as everywhere else in the console.
  ui.osSelect().props.onChange({ target: { value: 'macOS' } });
  ui.render();
  assert.deepEqual(ui.shown(), ['p-2001']);

  ui.osSelect().props.onChange({ target: { value: 'Linux' } });
  ui.render();
  assert.match(ui.pagerText(), /"total":150/);

  // A tampered value shows everything rather than nothing.
  ui.osSelect().props.onChange({ target: { value: 'Plan9' } });
  ui.render();
  assert.equal(ui.osSelect().props.value, 'all');
  assert.match(ui.pagerText(), /"total":181/);
});

test('a system with no updates in the list says so instead of drawing an empty table', () => {
  const ui = harness({ patches: catalog(5) });
  ui.render();
  ui.osSelect().props.onChange({ target: { value: 'Windows' } });
  ui.render();
  assert.equal(ui.shown().length, 0);
  assert.equal(ui.find((n) => n.type === 'EmptyState' && n.props.title === 'patches.noneInList').length, 1);
  assert.ok(ui.osSelect(), 'the filter stays on screen to change it back');
  assert.equal(ui.pager(), undefined);
});
