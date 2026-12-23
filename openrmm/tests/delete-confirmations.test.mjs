import assert from 'node:assert/strict';
import { readdir, readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// Deleting something for good asks first, on every screen. A library script and
// a patch policy used to go at the first click.
const read = (name) => readFile(new URL('../src/' + name, import.meta.url), 'utf8');
const slice = (src, from, to) => src.slice(src.indexOf(from), src.indexOf(to, src.indexOf(from)));
const editorCode = slice(await read('screens-rmm2.jsx'), 'function ScriptEditor(', 'function RunOnDevice(');
const listCode = slice(await read('screens-patches.jsx'), 'function PoliciesTab(', 'function PatchPolicyActivation(');

function harness(code, component, props, { data = {}, fail } = {}) {
  const states = [], calls = [], toasts = [], emitted = []; let cursor = 0, tree;
  const known = {
    React: { Fragment: 'Fragment', createElement: (type, p, ...children) => (typeof type === 'function' ? type({ ...p, children }) : { type, props: p || {}, children }) },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useEffect() {}, useAuth: () => ({ can: () => true }), useDeviceMap: () => ({}),
    useToast: () => Object.fromEntries(['success', 'error', 'info'].map((kind) => [kind, (...args) => { toasts.push([kind, ...args]); }])),
    useQuery: (key) => ({ data: data[key[0]] || {}, loading: false, refetch() {} }),
    t: (key, vars) => (vars ? key + ' ' + JSON.stringify(vars) : key), tEnum: (group, v) => v, cx: (...v) => v.filter(Boolean).join(' '),
    asList: (v) => v || [], weekdayShort: String, minuteToHHMM: String, scheduleZone: (zone) => zone,
    PATCH_PAGE_SIZES: [50], PATCH_POLICIES_PAGE_SIZE_KEY: 'k', readPageSize: () => 50, savePageSize: (key, n) => n,
    api: new Proxy({}, { get: (_, name) => async (...args) => { calls.push([name, ...args]); if (fail) throw new Error(fail); } }),
  };
  known.window = { dataBus: { emit: (name) => emitted.push(name) }, EditProposalsPanel: 'EditProposalsPanel' };
  // Any other component renders as its own name.
  const sandbox = new Proxy(known, { has: () => true, get: (target, key) => (key in target ? target[key] : key in globalThis ? globalThis[key] : key) });
  const js = transformSync(code, { loader: 'jsx' }).code;
  const view = new Function('scope', `with (scope) { ${js}; return ${component}; }`)(sandbox);
  const render = () => { cursor = 0; tree = view(props); };
  const walk = (node, pred, out = []) => { if (!node || typeof node !== 'object') return out; if (pred(node)) out.push(node); (node.children || []).flat(Infinity).forEach((c) => walk(c, pred, out)); return out; };
  render();
  return {
    calls, toasts, emitted, render, find: (pred) => walk(tree, pred),
    click(node) { const done = node.props.onClick(); render(); return done; },
    dialog: () => walk(tree, (n) => n.type === 'ConfirmDialog' && n.props.open)[0],
    // As ConfirmDialog does: confirm, then close.
    async confirm() { const { onConfirm, onClose } = walk(tree, (n) => n.type === 'ConfirmDialog' && n.props.open)[0].props; const done = onConfirm(); onClose(); render(); await done; render(); },
  };
}
const trash = (ui) => ui.find((n) => n.type === 'Button' && n.props.icon === 'trash');

const script = { id: 's1', name: 'Install printer', shell: 'bash', body: 'echo hi', variables: [], params: [] };
const editor = (options) => { const closed = []; return { closed, ui: harness(editorCode, 'ScriptEditor', { script, categories: [], onClose: () => closed.push(true) }, options) }; };

test('deleting a library script asks first and names it', async () => {
  const { ui, closed } = editor();
  assert.equal(ui.dialog(), undefined, 'nothing is asked before the click');
  ui.click(trash(ui)[0]);
  assert.deepEqual(ui.calls, [], 'the click alone deletes nothing');
  const { title, body, danger } = ui.dialog().props;
  assert.equal(title, 'script.deleteTitle');
  assert.match(body, /^script\.deleteBody .*Install printer/);
  assert.equal(danger, true);
  ui.dialog().props.onClose(); ui.render();
  assert.equal(ui.dialog(), undefined, 'Cancel closes the dialog');
  assert.deepEqual([ui.calls, closed], [[], []], 'and keeps the script and the editor');
  ui.click(trash(ui)[0]);
  await ui.confirm();
  assert.deepEqual(ui.calls, [['deleteScript', 's1']]);
  assert.deepEqual(ui.toasts, [['info', 'script.deleted']]);
  assert.equal(closed.length, 1, 'the editor closes once the script is gone');
});

test('a script the server refuses to delete says why and stays open', async () => {
  const { ui, closed } = editor({ fail: 'the script is used by 2 tasks' });
  ui.click(trash(ui)[0]);
  await ui.confirm();
  assert.deepEqual(ui.toasts, [['error', 'common.failed', 'the script is used by 2 tasks']]);
  assert.equal(closed.length, 0);
});

test('Escape on the question closes the question, not the editor behind it', () => {
  const { ui, closed } = editor();
  const escape = () => ui.find((n) => n.type === 'Drawer')[0].props.onClose();
  ui.click(trash(ui)[0]);
  escape();
  assert.equal(closed.length, 0, 'an unsaved edit survives');
  ui.dialog().props.onClose(); ui.render();
  escape();
  assert.equal(closed.length, 1, 'with no question open, the editor closes as before');
});

test('deleting a patch policy asks first, and deletes the one that was asked about', async () => {
  const policies = [{ id: 'p1', name: 'Workstations', enabled: true }, { id: 'p2', name: 'Servers', enabled: true }];
  const ui = harness(listCode, 'PoliciesTab', {}, { data: { 'patch-pol': { policies } } });
  assert.equal(trash(ui).length, 2);
  assert.equal(trash(ui)[0].props.title, 'action.delete', 'an icon-only button has a name');
  ui.click(trash(ui)[1]);
  assert.deepEqual(ui.calls, []);
  assert.match(ui.dialog().props.body, /^patchpol\.deleteBody .*Servers/);
  ui.dialog().props.onClose(); ui.render();
  assert.equal(ui.dialog(), undefined);
  ui.click(trash(ui)[1]);
  await ui.confirm();
  assert.deepEqual(ui.calls, [['deletePatchPolicy', 'p2']]);
  assert.deepEqual([ui.toasts, ui.emitted], [[['info', 'patchpol.deleted']], ['patch-pol']]);
});

// The same for whatever comes next: the function that calls a delete is never a
// button's own click. Taking an assignment off a policy is left out: it is put
// back with the picker next to it.
test('no button in the console deletes for good without asking', async () => {
  const undoable = ['deleteAssignment', 'deletePatchAssignment'];
  const direct = []; let deletes = 0;
  for (const file of (await readdir(new URL('../src/', import.meta.url))).filter((name) => /^screens-.*\.jsx$/.test(name))) {
    const src = await read(file);
    for (const m of src.matchAll(/\bapi\.(delete\w+)\(/g)) {
      if (undoable.includes(m[1])) continue;
      deletes++;
      // Handlers in different components share names, so look within this one.
      const end = src.indexOf('\nfunction ', m.index);
      const component = src.slice(src.lastIndexOf('\nfunction ', m.index), end < 0 ? src.length : end);
      const before = component.slice(0, component.indexOf(m[0]));
      const handler = [...before.matchAll(/\bconst (\w+) = async \(/g)].at(-1)[1];
      if (new RegExp(`onClick=\\{(?:\\([^)]*\\) => )?${handler}\\b`).test(component)) direct.push(`${file}: ${handler} (${m[1]})`);
    }
  }
  assert.ok(deletes >= 14, 'expected to find the console\'s deletes, found ' + deletes);
  assert.deepEqual(direct, []);
});
