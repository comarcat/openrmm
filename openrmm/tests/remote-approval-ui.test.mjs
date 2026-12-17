import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

const devicesSrc = await readFile(new URL('../src/screens-devices.jsx', import.meta.url), 'utf8');
const rmm2Src = await readFile(new URL('../src/screens-rmm2.jsx', import.meta.url), 'utf8');

test('DeviceRemoteApproval shows read-only status without devices.remote.approval and saves tri-state overrides with it', async () => {
  const code = devicesSrc.slice(
    devicesSrc.indexOf('function DeviceRemoteApproval('),
    devicesSrc.indexOf('function DeviceDetail('),
  );
  const calls = [];
  const emitted = [];
  const sandbox = {
    React: {
      createElement(type, props, ...children) {
        return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children };
      },
    },
    useState: (v) => [v, () => {}],
    useToast: () => ({ success() {}, error() {} }),
    api: {
      async setRemoteApproval(scope, id, required) {
        calls.push({ scope, id, required });
      },
    },
    window: { dataBus: { emit: (k) => emitted.push(k) } },
    t: (k) => k,
    tEnum: (p, v) => `${p}.${v}`,
    cx: (...v) => v.filter(Boolean).join(' '),
    Select: 'Select',
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);

  const find = (node, fn, out = []) => {
    if (!node || typeof node !== 'object') return out;
    if (fn(node)) out.push(node);
    (node.children || []).flat(Infinity).forEach((c) => find(c, fn, out));
    return out;
  };

  const device = {
    id: 'dev-1',
    site_id: 'site-1',
    group_id: 'grp-1',
    remote_approval_required: null,
    effective_remote_approval: true,
    remote_approval_source: 'client',
  };
  const clients = [{ id: 'cli-1', remote_approval_required: true }];
  const sites = [{ id: 'site-1', client_id: 'cli-1', remote_approval_required: null }];
  const groups = [{ id: 'grp-1', site_id: 'site-1', remote_approval_required: null }];

  // Read-only technician sees effective state and source, with no Select control.
  const roTree = sandbox.DeviceRemoteApproval({ device, sites, clients, groups, canEdit: false });
  assert.equal(find(roTree, (n) => n.type === 'Select').length, 0);

  // Admin / perm holder gets the tri-state selector showing inherited Required.
  const rwTree = sandbox.DeviceRemoteApproval({ device, sites, clients, groups, canEdit: true });
  const sel = find(rwTree, (n) => n.type === 'Select')[0];
  assert.ok(sel);
  const opts = find(sel, (n) => n.type === 'option').map((o) => [o.props.value, o.children[0]]);
  assert.deepEqual(opts, [
    ['', 'approval.inheritRequired'],
    ['true', 'approval.required'],
    ['false', 'approval.notRequired'],
  ]);

  await sel.props.onChange({ target: { value: 'false' } });
  await sel.props.onChange({ target: { value: '' } });
  assert.deepEqual(calls, [
    { scope: 'agent', id: 'dev-1', required: false },
    { scope: 'agent', id: 'dev-1', required: null },
  ]);
  assert.deepEqual(emitted, ['devices', 'devices']);
});

test('RemoteApprovalSelect offers two options on client and three on site/department', async () => {
  const code = rmm2Src.slice(
    rmm2Src.indexOf('function RemoteApprovalSelect('),
    rmm2Src.indexOf('function ClientNode('),
  );
  const calls = [];
  const sandbox = {
    React: {
      createElement(type, props, ...children) {
        return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children };
      },
    },
    useState: (v) => [v, () => {}],
    useToast: () => ({ success() {}, error() {} }),
    api: {
      async setRemoteApproval(scope, id, required) {
        calls.push({ scope, id, required });
      },
    },
    window: { dataBus: { emit() {} } },
    t: (k) => k,
    cx: (...v) => v.filter(Boolean).join(' '),
    Select: 'Select',
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);

  const find = (node, fn, out = []) => {
    if (!node || typeof node !== 'object') return out;
    if (fn(node)) out.push(node);
    (node.children || []).flat(Infinity).forEach((c) => find(c, fn, out));
    return out;
  };

  const clientTree = sandbox.RemoteApprovalSelect({
    scopeType: 'client', scopeId: 'cli-1', value: null, inheritedEffective: false, canEdit: true,
  });
  const clientOpts = find(clientTree, (n) => n.type === 'option').map((o) => o.props.value);
  assert.deepEqual(clientOpts, ['', 'true']);

  const siteTree = sandbox.RemoteApprovalSelect({
    scopeType: 'site', scopeId: 'site-1', value: null, inheritedEffective: true, canEdit: true,
  });
  const siteOpts = find(siteTree, (n) => n.type === 'option').map((o) => o.props.value);
  assert.deepEqual(siteOpts, ['', 'true', 'false']);

  await find(siteTree, (n) => n.type === 'Select')[0].props.onChange({ target: { value: 'true' } });
  assert.deepEqual(calls, [{ scope: 'site', id: 'site-1', required: true }]);
});

test('RemoteViewer wires consent_pending, consent_result, consent_cancel, and agent update errors', () => {
  assert.match(devicesSrc, /m\.t === 'consent_pending'/);
  assert.match(devicesSrc, /m\.t === 'consent_result'/);
  assert.match(devicesSrc, /t: 'consent_cancel'/);
  assert.match(devicesSrc, /remote_approval_agent_update_required/);
  assert.match(devicesSrc, /approvalTerminalRef\.current/);
  assert.match(devicesSrc, /if \(approvalPendingRef\.current\)/);
  assert.match(devicesSrc, /if \(approvalBlockedRef\.current \|\| typing\(\)\) return;/);
  assert.match(devicesSrc, /clearReconnect\(\)/);
});

test('SiteDetail places remote approval in Site and Department 3-dots menus alongside Edit and Delete', () => {
  const sitePanelSrc = rmm2Src.slice(
    rmm2Src.indexOf('function SiteDetail('),
    rmm2Src.indexOf('function DeviceMoveModal('),
  );
  // Site 3-dots menu opens for either clients.manage or devices.remote.approval and opens the site approval modal.
  assert.match(sitePanelSrc, /data-routing-actions=\{'site:' \+ site\.id\}/);
  assert.match(sitePanelSrc, /onClick=\{\(\) => setSiteApprovalOpen\(true\)\}>\{t\('approval\.label'\)\}<\/MenuItem>/);
  assert.match(sitePanelSrc, /<Modal open=\{siteApprovalOpen\}[\s\S]*?<RemoteApprovalSelect scopeType="site"/);
  // Department 3-dots menu contains remote approval, Edit, and Delete, opening the department approval modal.
  assert.match(sitePanelSrc, /data-dept-actions=\{g\.id\}/);
  assert.match(sitePanelSrc, /onClick=\{\(\) => setDeptApprovalId\(g\.id\)\}>\{t\('approval\.label'\)\}<\/MenuItem>/);
  assert.match(sitePanelSrc, /onClick=\{\(\) => setRenamingDept\(\{ id: g\.id, name: g\.name, value: g\.name \}\)\}>\{t\('action\.edit'\)\}<\/MenuItem>/);
  assert.match(sitePanelSrc, /onClick=\{\(\) => setConfirmDelDept\(g\)\}>\{t\('action\.delete'\)\}<\/MenuItem>/);
  assert.match(sitePanelSrc, /<Modal open=\{!!approvalDept\}[\s\S]*?<RemoteApprovalSelect scopeType="group"/);
  // No compact inline RemoteApprovalSelect remains on the site header or department rows.
  assert.doesNotMatch(sitePanelSrc, /<RemoteApprovalSelect[^>]*\bcompact\b/);
  // Bulk checkbox action button and modal exist for selected devices.
  assert.match(sitePanelSrc, /canRemoteApproval = can\('devices\.remote\.approval'\)/);
  assert.match(sitePanelSrc, /t\('site\.approvalN'/);
  assert.match(sitePanelSrc, /data-bulk-approval-devices/);
  assert.match(sitePanelSrc, /api\.bulkSetRemoteApproval\(activePicked, required\)/);
  assert.match(sitePanelSrc, /setBulkApprovalOpen\(false\)/);
  assert.match(sitePanelSrc, /disabled=\{activePicked\.length === 0 \|\| tooMany\}/);
});

test('DeviceRemoteApproval read-only mode distinguishes explicit OFF override from default off', () => {
  const code = devicesSrc.slice(
    devicesSrc.indexOf('function DeviceRemoteApproval('),
    devicesSrc.indexOf('function DeviceDetail('),
  );
  const sandbox = {
    React: {
      createElement(type, props, ...children) {
        return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children };
      },
    },
    useState: (v) => [v, () => {}],
    useToast: () => ({ success() {}, error() {} }),
    api: {},
    window: { dataBus: { emit() {} } },
    t: (k) => k,
    tEnum: (p, v) => `${p}.${v}`,
    cx: (...v) => v.filter(Boolean).join(' '),
    Select: 'Select',
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);
  const textOf = (n) => (n == null ? '' : typeof n === 'string' ? n : Array.isArray(n) ? n.map(textOf).join('') : textOf(n.children));

  const siteOff = sandbox.DeviceRemoteApproval({
    device: { id: 'd1', site_id: 's1', remote_approval_required: null, effective_remote_approval: false, remote_approval_source: 'site' },
    sites: [{ id: 's1', client_id: 'c1', remote_approval_required: false }],
    clients: [{ id: 'c1', remote_approval_required: true }],
    groups: [],
    canEdit: false,
  });
  const out = textOf(siteOff);
  assert.match(out, /approval\.notRequired/);
  assert.match(out, /approval\.source\.site/);
  assert.doesNotMatch(out, /approval\.offDefault/);
});

test('RemoteApprovalProposalsPanel wires human review, live selection, impact context, and permission guard', () => {
  const propSrc = rmm2Src.slice(
    rmm2Src.indexOf('function RemoteApprovalProposalsPanel('),
    rmm2Src.indexOf('function RemoteApprovalSelect('),
  );
  assert.match(propSrc, /api\.listRemoteApprovalProposals\('awaiting_approval'\)/);
  assert.match(propSrc, /const \[reviewId, setReviewId\] = useState\(null\)/);
  assert.match(propSrc, /pending\.find\(\(p\) => p\.id === reviewId\)/);
  assert.match(propSrc, /canDecide=\{can\('devices\.remote\.approval'\)\}/);
  assert.match(propSrc, /api\.approveRemoteApprovalProposal\(proposal\.id\)/);
  assert.match(propSrc, /api\.rejectRemoteApprovalProposal\(proposal\.id\)/);
  assert.match(propSrc, /approval\.proposals\.reasonLabel/);
  assert.match(propSrc, /approval\.proposals\.affected/);
  assert.match(propSrc, /approval\.proposals\.weakenWarn/);
  assert.match(propSrc, /approval\.proposals\.enableWarn/);
  assert.match(propSrc, /approval\.proposals\.lowerOffNote/);
  assert.match(propSrc, /approval\.proposals\.deviceMissing/);
  assert.match(devicesSrc, /window\.RemoteApprovalProposalsPanel/);
});
