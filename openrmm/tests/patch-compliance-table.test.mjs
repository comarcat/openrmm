import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

const source = await readFile(new URL('../src/screens-patches.jsx', import.meta.url), 'utf8');
const treeSource = await readFile(new URL('../src/fleet-tree.jsx', import.meta.url), 'utf8');
const code = source.slice(source.indexOf('function patchScanVerified('), source.indexOf('const PATCH_CLASSES')) +
  source.slice(source.indexOf('function complianceRows('), source.indexOf('function CatalogTab('));
function harness(rows, { can = () => true, queries = {}, navigate = () => {} } = {}) {
  const states = [], calls = [], fetched = []; let cursor = 0, tree;
  const sandbox = {
    React: { createElement(type, props, ...children) { return { type, props: props || {}, children }; } },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useAuth: () => ({ can }),
    useQuery: (key, fetcher) => { if (key[0] !== 'compliance') fetched.push([key[0], fetcher]); return { data: key[0] === 'compliance' ? { rows } : queries[key[0]] }; },
    useToast: () => ({ info() {}, error() {} }),
    t: (key) => key, timeAgo: (v) => v, cx: (...values) => values.filter(Boolean).join(' '),
    window: { dataBus: { emit() {} }, DeviceDetail: 'DeviceDetail', osLabel: (os) => (os === 'linux' ? 'Linux' : os) },
    api: Object.fromEntries(['scanDevicePatches', 'scanFleetPatches', 'installDevicePatches', 'rebootDevice'].map((name) => [name, async (...args) => {
      calls.push({ name, args });
      return { dispatched: 1 };
    }])),
    ...Object.fromEntries(['Card', 'Icon', 'Input', 'Button', 'Select', 'Skeleton', 'EmptyState', 'OsIcon', 'ComplianceBadge', 'ConfirmDialog'].map((v) => [v, v])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(treeSource, { loader: 'jsx' }).code, sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);
  const walk = (node, predicate) => !node || typeof node !== 'object' ? [] : [...(predicate(node) ? [node] : []), ...(node.children || []).flat(Infinity).flatMap((n) => walk(n, predicate))];
  const render = () => { cursor = 0; tree = sandbox.ComplianceTab({ navigate }); };
  const find = (predicate) => walk(tree, predicate);
  const header = (label) => find((n) => n.type === 'th' && walk(n, (c) => c.type === 'button' && c.children.includes(label)).length)[0];
  render();
  return { calls, fetched, render, find, header, panel: (props) => sandbox.PatchDevicePanel(props),
    sort: (label) => { header(label).children.flat(Infinity)[0].props.onClick(); render(); },
    search: (value) => { find((n) => n.type === 'Input')[0].props.onChange({ target: { value } }); render(); },
    rows: () => find((n) => n.type === 'tr' && n.props['data-agent-id'] != null),
    sorted: (key, dir) => [...sandbox.complianceRows(rows, '', { key, dir })].map((r) => r.agent_id),
  };
}
const rows = [
  { agent_id: 'ten', hostname: 'Server 10', description: 'Room 10', os: 'windows', status: 'critical', missing_total: 10, missing_security: 10, approved: 10, failed: 10, reboot_pending: true, last_scan: '2026-01-01T00:00:00Z' },
  { agent_id: 'two', hostname: 'server 2', description: 'Room 2', os: 'linux', status: 'compliant', missing_total: 2, missing_security: 2, approved: 2, failed: 2, reboot_pending: false, last_scan: '2026-01-01T01:00:00+02:00' },
  { agent_id: 'empty', hostname: 'Unknown', description: '', last_scan: null },
  { agent_id: 'tie', hostname: 'SERVER 2', description: 'room 2', os: 'Linux', status: 'compliant', missing_total: 2, missing_security: 2, approved: 2, failed: 2, reboot_pending: false, last_scan: '2025-12-31T23:00:00Z' },
];

test('all data headers sort with natural text, numeric counts, actual time and stable ties; missing values stay last', () => {
  const before = JSON.stringify(rows), ui = harness(rows);
  assert.equal(ui.find((n) => n.type === 'th' && n.props['aria-sort']).length, 10);
  for (const key of ['description', 'os', 'status', 'missing_total', 'missing_security', 'approved', 'failed', 'reboot_pending', 'last_scan']) {
    assert.deepEqual(ui.sorted(key, 'asc'), ['two', 'tie', 'ten', 'empty'], key);
    assert.deepEqual(ui.sorted(key, 'desc'), ['ten', 'two', 'tie', 'empty'], key);
  }
  assert.deepEqual(ui.sorted('hostname', 'asc'), ['two', 'tie', 'ten', 'empty']);
  assert.equal(JSON.stringify(rows), before, 'query cache is not mutated');
  ui.sort('patches.col.missing');
  assert.equal(ui.header('patches.col.missing').props['aria-sort'], 'ascending');
  ui.sort('patches.col.missing');
  assert.equal(ui.header('patches.col.missing').props['aria-sort'], 'descending');
  assert.equal(ui.header('patches.col.host').props['aria-sort'], 'none');
});

test('descriptions render with tooltip and fallback; search matches hostname or description', () => {
  const ui = harness(rows);
  assert.ok(ui.find((n) => n.type === 'td' && n.props.title === 'Room 10' && n.props.className.includes('truncate')).length);
  // Every cell stays on one line: a crowded table used to break hostnames at
  // their hyphens, OS names and badges, one piece per line. A long OS name is
  // cut short with its full text in a tooltip, as in Devices.
  const table = ui.find((n) => n.type === 'table')[0];
  assert.match(table.props.className, /\bwhitespace-nowrap\b/);
  const twoCell = ui.rows().find((r) => r.props['data-agent-id'] === 'two').children.flat(Infinity)[2];
  const osBox = twoCell.children.flat(Infinity)[0];
  assert.equal(osBox.props.title, 'linux');
  assert.match(osBox.props.className, /\bmax-w-\[170px\]/);
  const osText = osBox.children.flat(Infinity).find((n) => n.type === 'span');
  assert.match(osText.props.className, /\btruncate\b/);
  assert.deepEqual(osText.children.flat(Infinity), ['Linux']);
  const emptyRow = ui.rows().find((r) => r.props['data-agent-id'] === 'empty');
  assert.equal(emptyRow.children.flat(Infinity)[1].children[0].children[0], '—');
  ui.search('ROOM 10'); assert.deepEqual(ui.rows().map((r) => r.props['data-agent-id']), ['ten']);
  ui.search('SERVER 2'); assert.deepEqual(ui.rows().map((r) => r.props['data-agent-id']), ['two', 'tie']);
  ui.search('not present'); assert.equal(ui.find((n) => n.type === 'EmptyState').length, 1);
});

test('sorted and filtered rows keep scan/install/reboot and bulk scan targets attached', async () => {
  const ui = harness(rows);
  ui.sort('patches.col.missing'); ui.sort('patches.col.missing');
  assert.equal(ui.rows()[0].props['data-agent-id'], 'ten');
  ui.search('ROOM 10');
  // The row's scan is an icon button named for screen readers and tooltips.
  const rowScan = ui.find((n) => n.type === 'Button' && n.props['aria-label'] === 'dpatch.scan')[0];
  assert.equal(rowScan.props.title, 'dpatch.scan');
  await rowScan.props.onClick();
  await ui.find((n) => n.type === 'Button' && n.children.includes('patches.installN'))[0].props.onClick();
  ui.find((n) => n.type === 'Button' && n.children.includes('reboot.button'))[0].props.onClick(); ui.render();
  await ui.find((n) => n.type === 'ConfirmDialog')[0].props.onConfirm();
  await ui.find((n) => n.type === 'Button' && n.children.includes('patches.scanAll'))[0].props.onClick();
  assert.deepEqual(JSON.parse(JSON.stringify(ui.calls)), [
    { name: 'scanDevicePatches', args: ['ten', { refresh_metadata: false }] }, { name: 'installDevicePatches', args: ['ten', []] },
    { name: 'rebootDevice', args: ['ten'] }, { name: 'scanFleetPatches', args: [['ten'], { refresh_metadata: false }] },
  ]);
});

test('zero is a value while whitespace, invalid dates, null and undefined are missing', () => {
  const ui = harness([{ agent_id: 'a', description: ' ', last_scan: 'invalid' }, { agent_id: 'b', description: null }, { agent_id: 'c', description: 'Actual', missing_total: 0, last_scan: '2020-01-01' }]);
  for (const dir of ['asc', 'desc']) for (const key of ['description', 'missing_total', 'last_scan']) assert.deepEqual(ui.sorted(key, dir), ['c', 'a', 'b']);
});

test('reboot column sorts three-state observations consistently when rebootPresentation is present', () => {
  const sandbox = {
    window: {
      rebootPresentation: (r) => ({ state: r.reboot_pending ? 'required' : (r.reboot_observation_fresh && r.reboot_status === 'not_required' ? 'not_required' : 'unknown') }),
    },
    t: (k) => k,
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code.slice(0, code.indexOf('function ComplianceTab(')), { loader: 'jsx' }).code, sandbox);
  const sample = [
    { agent_id: 'req', hostname: 'a', reboot_pending: true, reboot_status: 'required', reboot_observation_fresh: true },
    { agent_id: 'unk', hostname: 'b', reboot_pending: false, reboot_status: 'unknown', reboot_observation_fresh: true },
    { agent_id: 'ok', hostname: 'c', reboot_pending: false, reboot_status: 'not_required', reboot_observation_fresh: true },
  ];
  assert.deepEqual(sandbox.complianceRows(sample, '', { key: 'reboot_pending', dir: 'asc' }).map((r) => r.agent_id), ['ok', 'unk', 'req']);
  assert.deepEqual(sandbox.complianceRows(sample, '', { key: 'reboot_pending', dir: 'desc' }).map((r) => r.agent_id), ['req', 'unk', 'ok']);
});

test('a hostname opens the device panel, as in Devices and Clients & Sites, and only with devices.view', () => {
  const navigate = () => {};
  const ui = harness(rows, { navigate });
  const opened = () => ui.find((n) => typeof n.type === 'function' && n.type.name === 'PatchDevicePanel');
  const link = ui.find((n) => n.type === 'button' && n.props['data-open-device'] === 'two')[0];
  assert.ok(link, 'the hostname is a button');
  assert.deepEqual(link.children.flat(Infinity), ['server 2']);
  assert.equal(link.props.title, 'site.openDevice');
  assert.equal(opened().length, 0, 'nothing is mounted before a click');
  assert.equal(ui.fetched.length, 0, 'Patches alone does not load the organization lists');

  // Sorting and searching keep each link bound to its own row.
  ui.search('ROOM 10');
  ui.find((n) => n.type === 'button' && n.props['data-open-device'])[0].props.onClick();
  ui.render();
  assert.equal(opened().length, 1);
  assert.equal(opened()[0].props.id, 'ten');
  assert.equal(opened()[0].props.navigate, navigate, 'jobs/checks/tasks links inside the panel can navigate');
  opened()[0].props.onClose();
  ui.render();
  assert.equal(opened().length, 0);

  // The panel reads the device itself, so without devices.view the name stays text.
  const limited = harness(rows, { can: (perm) => perm !== 'devices.view' });
  assert.equal(limited.find((n) => n.props?.['data-open-device']).length, 0);
  const firstCell = limited.rows()[0].children.flat(Infinity)[0];
  assert.ok(firstCell.children.flat(Infinity).every((c) => typeof c === 'string'), 'plain hostname text');
});

test('the device panel gets the organization lists only with clients.view', async () => {
  const queries = { 'sites-all': { sites: [{ id: 's1', client_id: 'c1' }] }, 'clients-all': { clients: [{ id: 'c1' }] } };
  const onClose = () => {}, navigate = () => {};
  const ui = harness(rows, { queries });
  const element = ui.panel({ id: 'two', onClose, navigate });
  assert.equal(element.type, 'DeviceDetail', 'the same panel as Devices');
  assert.equal(element.props.id, 'two');
  assert.equal(element.props.onClose, onClose);
  assert.equal(element.props.navigate, navigate);
  assert.deepEqual(element.props.sites, [{ id: 's1', client_id: 'c1' }]);
  assert.deepEqual(element.props.clients, [{ id: 'c1' }]);

  const noOrg = harness(rows, { queries, can: (perm) => perm !== 'clients.view' });
  const hidden = noOrg.panel({ id: 'two', onClose, navigate });
  // Arrays made inside the sandbox have its own prototype; compare their content.
  const plain = (value) => JSON.parse(JSON.stringify(value));
  assert.deepEqual(plain(hidden.props.sites), [], 'cached organization labels are not shown after a permission change');
  assert.deepEqual(plain(hidden.props.clients), []);
  // Without clients.view the lists are not requested at all.
  assert.deepEqual(noOrg.fetched.map(([key]) => key), ['sites-all', 'clients-all']);
  for (const [, fetcher] of noOrg.fetched) assert.deepEqual(plain(Object.values(await fetcher())[0]), []);
});
