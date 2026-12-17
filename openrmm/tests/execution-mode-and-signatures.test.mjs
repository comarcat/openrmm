import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

const rmm2 = await readFile(new URL('../src/screens-rmm2.jsx', import.meta.url), 'utf8');
const rmm = await readFile(new URL('../src/screens-rmm.jsx', import.meta.url), 'utf8');
const devices = await readFile(new URL('../src/screens-devices.jsx', import.meta.url), 'utf8');

function walk(pred, node, out = []) {
  if (!node || typeof node !== 'object') return out;
  if (pred(node)) out.push(node);
  (node.children || []).flat(Infinity).forEach((c) => walk(pred, c, out));
  return out;
}

function signaturePanelHarness(script, { contentChanged = false, canManage = true, apiOverrides = {} } = {}) {
  const start = rmm2.indexOf('function ScriptSignaturePanel(');
  const end = rmm2.indexOf('// Releasing a script for the AI', start);
  const { code } = transformSync(rmm2.slice(start, end), { loader: 'jsx' });
  const states = [];
  const calls = [];
  let cursor = 0;
  let tree;
  const sandbox = {
    React: { createElement: (type, props, ...children) => ({ type, props: props || {}, children }) },
    useState(initial) {
      const i = cursor++;
      if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial;
      return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }];
    },
    useAuth: () => ({ can: (p) => p === 'scripts.manage' && canManage }),
    useToast: () => ({ success(...a) { calls.push({ name: 'toast.success', args: a }); }, error(...a) { calls.push({ name: 'toast.error', args: a }); } }),
    api: {
      async getScriptSigningPayload(id) {
        calls.push({ name: 'getScriptSigningPayload', args: [id] });
        return { script_id: id, content_hash: script.content_hash, canonical_json: '{"version":"rmm-script-ed25519-v1"}', payload: { version: 'rmm-script-ed25519-v1' } };
      },
      async setScriptSignature(...args) {
        calls.push({ name: 'setScriptSignature', args });
        return { ...script, signed: true, signature: args[1], signed_hash: args[2], signed_by: 'admin' };
      },
      async clearScriptSignature(id) {
        calls.push({ name: 'clearScriptSignature', args: [id] });
        return { ...script, signed: false, signature: '', signed_hash: '' };
      },
      ...apiOverrides,
    },
    t: (key) => key,
    cx: (...args) => args.filter(Boolean).join(' '),
    timeAgo: () => 'just now',
    downloadText: (...a) => calls.push({ name: 'downloadText', args: a }),
    Icon: 'Icon', Button: 'Button', Input: 'Input', CopyButton: 'CopyButton',
  };
  vm.createContext(sandbox);
  vm.runInContext(code, sandbox);
  const render = () => {
    cursor = 0;
    tree = sandbox.ScriptSignaturePanel({ script, contentChanged });
    return tree;
  };
  render();
  return {
    calls,
    render,
    find: (pred) => walk(pred, tree),
    button: (label) => walk((n) => n.type === 'Button' && n.children.flat(Infinity).includes(label), tree)[0],
    text: () => JSON.stringify(tree),
  };
}

test('ScriptSignaturePanel loads payload, attaches signature bound to visibly reviewed content_hash, and removes it', async () => {
  const reviewed = { id: 'sc-1', name: 'Restart Nginx', signed: false, content_hash: 'hash-reviewed-1' };
  const ui = signaturePanelHarness(reviewed, {
    apiOverrides: {
      // Simulate server returning a newer content_hash on clear (changed in another tab).
      async clearScriptSignature(id) {
        ui.calls.push({ name: 'clearScriptSignature', args: [id] });
        return { ...reviewed, signed: false, content_hash: 'hash-other-tab-2' };
      },
    },
  });
  await ui.button('script.signPrepare').props.onClick();
  ui.render();
  assert.equal(ui.calls.find((c) => c.name === 'getScriptSigningPayload')?.args[0], 'sc-1');

  const input = ui.find((n) => n.props?.['data-testid'] === 'script-signature-input')[0];
  assert.ok(input, 'signature input rendered after loading payload');
  input.props.onChange({ target: { value: 'rmm-script-ed25519-v1 AAAA' } });
  ui.render();

  await ui.button('script.signSave').props.onClick();
  ui.render();
  assert.deepEqual(
    ui.calls.find((c) => c.name === 'setScriptSignature')?.args,
    ['sc-1', 'rmm-script-ed25519-v1 AAAA', 'hash-reviewed-1'],
  );

  // Remove signature, then re-attach: must STILL pass script.content_hash (hash-reviewed-1),
  // never the unreviewed hash returned by clearScriptSignature.
  await ui.button('script.signRemove').props.onClick();
  ui.render();
  await ui.button('script.signPrepare').props.onClick();
  ui.render();
  ui.find((n) => n.props?.['data-testid'] === 'script-signature-input')[0].props.onChange({ target: { value: 'rmm-script-ed25519-v1 BBBB' } });
  ui.render();
  await ui.button('script.signSave').props.onClick();
  const secondSet = ui.calls.filter((c) => c.name === 'setScriptSignature').at(-1);
  assert.equal(secondSet.args[2], 'hash-reviewed-1');
});

test('ScriptSignaturePanel disables signing while unsaved edits exist and warns on signed scripts', () => {
  const signed = { id: 'sc-2', name: 'Signed script', signed: true, signed_hash: 'abcdef1234567890', content_hash: 'abcdef1234567890' };
  const ui = signaturePanelHarness(signed, { contentChanged: true });
  assert.equal(ui.button('script.signPrepare').props.disabled, true);
  assert.ok(ui.text().includes('script.signEditRevokes'));
});

test('signed parameterless library scripts dispatch by script_id in RunOnDevice and RunScriptForm', async () => {
  // 1. RunOnDevice
  const runSrc = rmm2.slice(rmm2.indexOf('function RunOnDevice('), rmm2.indexOf('// A parameter\'s list'));
  const states1 = [];
  const calls1 = [];
  let cursor1 = 0;
  const sb1 = {
    React: { createElement: (type, props, ...children) => ({ type, props: props || {}, children }) },
    useState(initial) { const i = cursor1++; if (!(i in states1)) states1[i] = typeof initial === 'function' ? initial() : initial; return [states1[i], (v) => { states1[i] = typeof v === 'function' ? v(states1[i]) : v; }]; },
    useToast: () => ({ success() {}, error() {} }),
    t: (k) => k, statusLabel: (v) => v, jobTimeoutValid: () => true,
    api: {
      async runLibraryScript(...a) { calls1.push({ name: 'runLibraryScript', args: JSON.parse(JSON.stringify(a)) }); },
      async runScript(...a) { calls1.push({ name: 'runScript', args: JSON.parse(JSON.stringify(a)) }); },
    },
    ...Object.fromEntries(['Modal', 'Field', 'Select', 'Input', 'Button', 'JobTimeoutField', 'ExecutionModeBadge', 'ExecutionModeNotice'].map((n) => [n, n])),
  };
  vm.createContext(sb1);
  vm.runInContext(transformSync(runSrc, { loader: 'jsx' }).code, sb1);
  const render1 = () => { cursor1 = 0; return sb1.RunOnDevice({ script: { id: 's-signed', name: 'Signed', shell: 'bash', body: 'echo hi', params: [], variables: [], execution_mode: 'elevated', signed: true }, devMap: { d1: { id: 'd1', hostname: 'HOST-1', status: 'online' } }, onClose() {}, onDone() {} }); };
  let t1 = render1();
  walk((n) => n.type === 'Select', t1)[0].props.onChange({ target: { value: 'd1' } });
  t1 = render1();
  await walk((n) => n.type === 'Button' && n.props.variant === 'primary', t1)[0].props.onClick();
  assert.deepEqual(calls1, [{ name: 'runLibraryScript', args: ['d1', 's-signed', {}] }]);

  // 2. RunScriptForm: picking a signed library script without params/vars still runs by script_id when unedited.
  const formSrc = devices.slice(devices.indexOf('// libraryScriptOptions lists saved scripts'), devices.indexOf('function DevicePatches('));
  const states2 = [];
  const calls2 = [];
  let cursor2 = 0;
  const libScripts = [{ id: 's-signed', name: 'Signed Elevated', shell: 'bash', body: 'systemctl restart nginx', params: [], variables: [], execution_mode: 'elevated', signed: true }];
  const sb2 = {
    React: { createElement(type, props, ...children) { return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children }; } },
    useState(initial) { const i = cursor2++; if (!(i in states2)) states2[i] = typeof initial === 'function' ? initial() : initial; return [states2[i], (v) => { states2[i] = typeof v === 'function' ? v(states2[i]) : v; }]; },
    useAuth: () => ({ can: () => true }),
    useToast: () => ({ success() {}, info() {}, error() {} }),
    useQuery: (key) => ({ data: key[0] === 'scripts-pick' ? { scripts: libScripts } : key[0] === 'script-variables' ? { variables: [] } : { jobs: { allow_unapproved: false } } }),
    t: (k) => k, cx: (...v) => v.filter(Boolean).join(' '), jobTimeoutValid: () => true,
    api: {
      async runLibraryScript(...a) { calls2.push({ name: 'runLibraryScript', args: JSON.parse(JSON.stringify(a)) }); },
      async createJob(...a) { calls2.push({ name: 'createJob', args: JSON.parse(JSON.stringify(a)) }); },
    },
    ...Object.fromEntries(['Field', 'Select', 'Input', 'Button', 'CodeEditor', 'Icon', 'EmptyState', 'Combobox', 'JobTimeoutField', 'ExecutionModeField', 'ExecutionModeBadge', 'ExecutionModeNotice'].map((n) => [n, n])),
  };
  vm.createContext(sb2);
  vm.runInContext(transformSync(formSrc, { loader: 'jsx' }).code, sb2);
  const render2 = () => { cursor2 = 0; return sb2.RunScriptForm({ device: { id: 'd1', hostname: 'HOST-1', os: 'linux' }, onCreated() {} }); };
  let t2 = render2();
  walk((n) => n.type === 'Combobox' && n.props.placeholder === 'run.startFrom', t2)[0].props.onChange('s-signed');
  t2 = render2();
  await walk((n) => n.type === 'Button' && n.props.variant === 'primary', t2)[0].props.onClick();
  assert.deepEqual(calls2, [{ name: 'runLibraryScript', args: ['d1', 's-signed', {}, { direct: false }] }]);
});

test('CheckEditor exposes sandbox isolation options only for sandboxed script checks and drops them on elevated', async () => {
  const editorSrc = rmm.slice(rmm.indexOf('function CheckEditor('), rmm.indexOf('// ---- where a check or task applies'));
  const states = [];
  const calls = [];
  let cursor = 0;
  const sandbox = {
    React: { createElement: (type, props, ...children) => ({ type, props: props || {}, children }) },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial; return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }]; },
    useAuth: () => ({ can: () => true }),
    useToast: () => ({ success() {}, info() {}, error() {} }),
    useQuery: () => ({ data: { can_manage: false, assignments: [] } }),
    checkType: (type) => ({ script: { label: 'Script', cfg: 'script', dir: 'script' }, diskspace: { label: 'Disk', cfg: 'path', dir: 'low', unit: '%' } }[type] || { label: type }),
    CHECK_TYPES: { diskspace: {}, script: {} },
    serverRuleConfig: () => ({}),
    attachmentTargets: () => [],
    attachmentKey: (a) => a.agent_id || a.policy_id,
    syncAttachments: async () => {},
    t: (k) => k,
    api: { async createCheck(body) { calls.push(body); } },
    ...Object.fromEntries(['Modal', 'Field', 'Select', 'Input', 'Button', 'Icon', 'Toggle', 'CodeEditor', 'ConfirmDialog', 'ExecutionModeField', 'AttachmentsField', 'PolicyAttachmentActions', 'ServerRuleFields'].map((n) => [n, n])),
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(editorSrc, { loader: 'jsx' }).code, sandbox);
  const render = () => { cursor = 0; return sandbox.CheckEditor({ check: { id: null, type: 'script', name: 'Health', execution_mode: 'sandboxed', config: { shell: 'powershell', script: 'Write-Output 0' } }, onClose() {}, devMap: {}, policies: [] }); };
  // Use fresh check create (check=null) and switch type -> script.
  const renderNew = () => { cursor = 0; return sandbox.CheckEditor({ check: null, onClose() {}, devMap: {}, policies: [] }); };
  let tree = renderNew();
  // Select type = script.
  walk((n) => n.type === 'Select', tree)[0].props.onChange({ target: { value: 'script' } });
  tree = renderNew();
  const box = walk((n) => n.props?.['data-testid'] === 'check-sandbox-options', tree)[0];
  assert.ok(box, 'sandbox isolation options shown for sandboxed script check');
  const toggles = walk((n) => n.type === 'Toggle', box);
  assert.equal(toggles.length, 2);
  toggles[0].props.onChange(true); // network = none
  toggles[1].props.onChange(true); // constrained_language = true
  tree = renderNew();
  await walk((n) => n.type === 'Button' && n.props.variant === 'primary', tree)[0].props.onClick();
  assert.equal(calls[0].execution_mode, 'sandboxed');
  assert.equal(calls[0].config.network, 'none');
  assert.equal(calls[0].config.constrained_language, true);

  // Switching to elevated hides the options and omits them from config.
  walk((n) => n.type === 'ExecutionModeField', tree)[0].props.onChange('elevated');
  tree = renderNew();
  assert.equal(walk((n) => n.props?.['data-testid'] === 'check-sandbox-options', tree).length, 0);
  await walk((n) => n.type === 'Button' && n.props.variant === 'primary', tree)[0].props.onClick();
  assert.equal(calls[1].execution_mode, 'elevated');
  assert.equal(calls[1].config.network, undefined);
  assert.equal(calls[1].config.constrained_language, undefined);
  void render;
});
