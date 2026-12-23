import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

const src = (name) => readFile(new URL('../src/' + name, import.meta.url), 'utf8');
const ui = await src('ui.jsx');
const csvCode = ui.slice(ui.indexOf('const CSV_FORMULA_PREFIX'), ui.indexOf('// downloadText saves'));
const { code } = transformSync(await src('screens-reports.jsx'), { loader: 'jsx' });

const find = (n, fn, out = []) => {
  if (!n || typeof n !== 'object') return out;
  if (fn(n)) out.push(n);
  (n.children || []).flat(Infinity).forEach((c) => find(c, fn, out));
  return out;
};

// Run the real query hook so a tab change can happen between responses.
const queryCode = ui.slice(ui.indexOf('function useQuery('), ui.indexOf('function useMutation('));
function reports(rows, hidden = {}) {
  const downloads = [], states = [];
  let cursor = 0;
  const components = Object.fromEntries([...code.matchAll(/React\.createElement\(\s*([A-Z]\w*)/g)].map((m) => [m[1], m[1]]));
  const sandbox = {
    ...components,
    React: { createElement: (type, props, ...children) => ({ type, props: props || {}, children }) },
    useState(initial) {
      const i = cursor++;
      if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial;
      return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }];
    },
    useEffect(fn, deps) {
      const i = cursor++;
      if (!states[i] || deps.some((d, j) => d !== states[i][j])) {
        states[i] = deps;
        effects.push(fn);
      }
    },
    useRef: (current) => sandbox.useState({ current })[0],
    useMemo: (fn) => fn(), useCallback: (fn) => fn,
    dataBus: { sub: () => () => {} }, osProductName: () => '',
    useAuth: () => ({ can: () => true }), useToast: () => ({ info() {}, success() {} }),
    api: { listClients: () => ({}), listSites: () => ({}), listGroups: () => ({}), reportSoftware: () => ({ rows }) },
    localStorage: { getItem: (key) => key === 'rmm-report-hidden' ? JSON.stringify(hidden) : null, setItem() {} },
    t: (k) => k, tn: (k) => k, cx: (...v) => v.filter(Boolean).join(' '), fmtTime: (v) => v, timeAgo: (v) => v,
    downloadText: (name, text) => downloads.push([name, text]),
  };
  sandbox.window = sandbox;
  vm.createContext(sandbox);
  vm.runInContext(queryCode + csvCode + code, sandbox);
  let tree, effects;
  const render = () => {
    cursor = 0;
    effects = [];
    tree = sandbox.ReportsScreen();
    effects.forEach((fn) => fn());
  };
  const first = (type, icon) => find(tree, (n) => n.type === type && (!icon || n.props.icon === icon))[0]?.props;
  render();
  return {
    api: sandbox.api, downloads, render, first,
    async settle() { await new Promise((resolve) => setImmediate(resolve)); render(); },
    download: () => first('Button', 'download'),
    picker: () => first(sandbox.ColumnPicker),
  };
}

// Software names and hostnames come from the endpoint's own inventory, and a
// device's description is free text an operator typed: none of them may reach
// a spreadsheet as a formula, while ordinary text, commas and quotes survive
// the round trip.
test('Reports CSV export guards endpoint-controlled inventory text', async () => {
  const rows = [
    { name: '=HYPERLINK("https://example.invalid","x")', manufacturer: '@SUM(A1)', version: '1.0', hostname: '=1+1', description: '-2+3', client: 'São Paulo, Ltd', site: '', department: '' },
    { name: '7-Zip', manufacturer: 'Igor "7z" Pavlov', version: '24.08', hostname: 'WINDOWS-TEST', description: 'Front desk, "Reception"', client: 'Acme', site: 'HQ', department: 'IT' },
    // A ';' list separator (pt-BR, de-DE, es-ES Excel) would split these into cells starting with a formula.
    { name: 'x;=1+1;y', manufacturer: 'Acme', version: '2.0', hostname: 'WIN;=2+2', client: 'Acme', site: '', department: '' },
  ];
  const before = JSON.stringify(rows);
  const screen = reports(rows);
  await screen.settle();
  screen.download().onClick();
  const { downloads } = screen;
  assert.equal(downloads.length, 1);
  const [name, csv] = downloads[0];
  assert.match(name, /^report-software-\d{4}-\d{2}-\d{2}\.csv$/);
  const lines = csv.split('\r\n');
  assert.equal(lines[0], 'rep.col.name,rep.col.manufacturer,rep.col.version,rep.col.hostname,rep.col.description,rep.col.client,rep.col.site,rep.col.department');
  assert.equal(lines[1], '"\'=HYPERLINK(""https://example.invalid"",""x"")","\'@SUM(A1)",1.0,"\'=1+1","\'-2+3","São Paulo, Ltd",,');
  assert.equal(lines[2], '7-Zip,"Igor ""7z"" Pavlov",24.08,WINDOWS-TEST,"Front desk, ""Reception""",Acme,HQ,IT');
  assert.equal(lines[3], '"x;\'=1+1;y",Acme,2.0,"WIN;\'=2+2",,Acme,,');
  assert.equal(JSON.stringify(rows), before, 'only the exported representation changes');
});

test('only a successful response for the current tab and scope can be exported', async () => {
  const screen = reports([{ name: 'App', manufacturer: 'Publisher' }]);
  await screen.settle();
  let fail;
  screen.api.reportHardware = () => new Promise((_, reject) => { fail = reject; });
  screen.first('Tabs').onChange('hardware');
  const blocked = () => {
    assert.equal(screen.download().disabled, true);
    assert.equal(screen.first('table'), undefined);
    screen.download().onClick();
    assert.equal(screen.downloads.length, 0);
  };
  screen.render();
  blocked();
  await screen.settle();
  blocked();
  fail(new Error('offline'));
  await screen.settle();
  assert.equal(screen.first('EmptyState').title, 'rep.loadFailed');
  blocked();

  screen.api.reportHardware = () => ({ rows: [{ hostname: 'PC', manufacturer: 'Maker' }] });
  screen.first('Button', 'refresh').onClick();
  await screen.settle();
  assert.equal(screen.download().disabled, false);
  screen.first('Select').onChange({ target: { value: 'client-a' } });
  screen.api.reportHardware = ({ id }) => ({ rows: [{ hostname: id + '-PC' }] });
  screen.render();
  blocked();
  await screen.settle();
  screen.download().onClick();
  assert.match(screen.downloads[0][1], /client-a-PC/);
  assert.doesNotMatch(screen.downloads[0][1], /Publisher|Maker/);
});

test('a failed refresh invalidates the last download until a retry succeeds', async () => {
  const screen = reports([{ name: 'Old' }]);
  await screen.settle();
  screen.api.reportSoftware = async () => { throw new Error('offline'); };
  screen.first('Button', 'refresh').onClick();
  screen.render();
  assert.equal(screen.download().disabled, true);
  await screen.settle();
  assert.equal(screen.download().disabled, true);
  screen.download().onClick();
  assert.equal(screen.downloads.length, 0);

  screen.api.reportSoftware = () => ({ rows: [{ name: 'New' }] });
  screen.first('Button', 'refresh').onClick();
  await screen.settle();
  screen.download().onClick();
  assert.match(screen.downloads[0][1], /\r\nNew,/);
});

test('hiding every column disables search and download until a column is selected', async () => {
  const screen = reports([{ name: 'App' }]);
  await screen.settle();
  for (const col of screen.picker().columns) screen.picker().onToggle(col.key);
  screen.render();
  assert.equal(screen.first('table'), undefined);
  assert.equal(screen.first('EmptyState').msg, 'rep.chooseColumns');
  assert.equal(screen.first('Input').disabled, true);
  assert.equal(screen.download().disabled, true);
  screen.download().onClick();
  assert.equal(screen.downloads.length, 0);

  screen.picker().onToggle('name');
  screen.render();
  assert.equal(screen.first('Input').disabled, false);
  assert.equal(screen.download().disabled, false);
  screen.download().onClick();
  assert.equal(screen.downloads[0][1], 'rep.col.name\r\nApp');
});

test('a saved empty selection can be restored without changing other reports', async () => {
  const software = ['name', 'version', 'hostname', 'description', 'manufacturer', 'client', 'site', 'department'];
  const screen = reports([{ name: 'App' }], { software: [...software, 'old', 'name'], hardware: ['mac'] });
  await screen.settle();
  assert.equal(screen.picker().hidden.length, software.length);
  assert.equal(screen.download().disabled, true);
  const { action } = screen.first('EmptyState');
  assert.equal(action.children[0], 'rep.showAllColumns');
  action.props.onClick();
  screen.render();
  assert.equal(screen.picker().hidden.length, 0);
  screen.download().onClick();
  assert.match(screen.downloads[0][1], /\r\nApp,/);

  screen.api.reportHardware = () => ({ rows: [] });
  screen.first('Tabs').onChange('hardware');
  screen.render();
  await screen.settle();
  assert.deepEqual([...screen.picker().hidden], ['mac']);
  assert.equal(screen.first('EmptyState').title, 'rep.noData');
});

test('an empty column selection still allows retrying a failed request', async () => {
  const screen = reports([{ name: 'App' }]);
  await screen.settle();
  screen.api.reportHardware = async () => { throw new Error('offline'); };
  screen.first('Tabs').onChange('hardware');
  screen.render();
  await screen.settle();
  for (const col of screen.picker().columns) screen.picker().onToggle(col.key);
  screen.render();
  assert.equal(screen.first('EmptyState').title, 'rep.loadFailed');
  screen.api.reportHardware = () => ({ rows: [{ hostname: 'PC' }] });
  screen.first('Button', 'refresh').onClick();
  await screen.settle();
  assert.equal(screen.first('EmptyState').msg, 'rep.chooseColumns');
  assert.equal(screen.download().disabled, true);
});

test('a late response for the previous report does not replace the current one', async () => {
  const screen = reports([{ name: 'App', manufacturer: 'Publisher' }]);
  await screen.settle();
  let late;
  screen.api.reportHardware = () => new Promise((resolve) => { late = resolve; });
  screen.first('Tabs').onChange('hardware');
  screen.render();
  screen.first('Tabs').onChange('software');
  screen.render();
  await screen.settle();
  late({ rows: [{ hostname: 'LATE-HARDWARE', name: 'LATE-HARDWARE' }] });
  await screen.settle();
  screen.download().onClick();
  assert.equal(screen.downloads.length, 1);
  assert.match(screen.downloads[0][0], /^report-software-/);
  assert.match(screen.downloads[0][1], /App,Publisher/);
  assert.doesNotMatch(screen.downloads[0][1], /LATE-HARDWARE/);
});

// The Columns menu on its own, opened, with the given columns hidden.
function columnsMenu(hidden, props) {
  const start = code.indexOf('function ColumnPicker(');
  const states = [], toggled = [];
  let cursor = 0, focused = 0;
  const useState = (initial) => {
    const i = cursor++;
    if (!(i in states)) states[i] = initial;
    return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }];
  };
  const trigger = { focus: () => { focused++; } };
  const box = { getBoundingClientRect: () => ({ left: 900, right: 1000 }), closest: () => null, querySelector: () => trigger };
  const sandbox = {
    React: { createElement: (type, p, ...children) => ({ type, props: p || {}, children }) },
    useState, useRef: () => useState({ current: box })[0], useEffect() {},
    Button: 'Button', Icon: 'Icon', window: { innerWidth: 1280 }, t: (k) => k, cx: (...v) => v.filter(Boolean).join(' '), colLabel: (c) => c.key,
  };
  vm.createContext(sandbox);
  vm.runInContext(code.slice(start, code.indexOf('\nfunction ', start)), sandbox);
  const render = () => { cursor = 0; return sandbox.ColumnPicker({ columns: [{ key: 'a' }, { key: 'b' }], hidden, onToggle: (key) => toggled.push(key), ...props }); };
  const columns = () => find(render(), (n) => n.type === 'button');
  find(render(), (n) => n.type === 'Button')[0].props.onClick();
  return { columns, toggled, focused: () => focused };
}

test('hiding the last column closes the Columns menu and returns the focus to its button', () => {
  const last = columnsMenu(['a'], { closeWhenEmpty: true });
  assert.deepEqual(last.columns().map((c) => c.props['aria-pressed']), [false, true]);
  last.columns()[1].props.onClick();
  assert.deepEqual(last.toggled, ['b']);
  assert.equal(last.columns().length, 0, 'the menu closed');
  assert.equal(last.focused(), 1);

  // It stays open while a column is left, when one is shown again, and in the
  // Devices grid, which does not ask for this.
  for (const [hidden, props, click] of [[[], { closeWhenEmpty: true }, 1], [['a'], { closeWhenEmpty: true }, 0], [['a'], {}, 1]]) {
    const menu = columnsMenu(hidden, props);
    menu.columns()[click].props.onClick();
    assert.equal(menu.columns().length, 2);
    assert.equal(menu.focused(), 0);
  }
});
