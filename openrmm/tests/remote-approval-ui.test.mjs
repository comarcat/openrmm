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
  const toasts = [];
  let exempt = 0;
  const sandbox = {
    React: {
      createElement(type, props, ...children) {
        return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children };
      },
    },
    useState: (v) => [v, () => {}],
    useToast: () => ({ success: (...a) => toasts.push(a), error() {} }),
    api: {
      async setRemoteApproval(scope, id, required) {
        calls.push({ scope, id, required });
        return { status: 'ok', lower_level_off: exempt };
      },
    },
    window: { dataBus: { emit() {} } },
    t: (k, v) => (v ? `${k}:${v.n}` : k),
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
  assert.deepEqual(toasts.pop(), ['approval.saved', undefined]);

  // Devices a lower level exempts stay exempt, and the administrator is told.
  exempt = 2;
  await find(siteTree, (n) => n.type === 'Select')[0].props.onChange({ target: { value: 'true' } });
  assert.deepEqual(toasts.pop(), ['approval.saved', 'approval.proposals.lowerOffNote:2']);
});

test('RemoteViewer wires consent_pending, consent_result, consent_cancel, and agent update errors', () => {
  assert.match(devicesSrc, /m\.t === 'consent_pending'/);
  assert.match(devicesSrc, /m\.t === 'consent_result'/);
  assert.match(devicesSrc, /t: 'consent_cancel'/);
  assert.match(devicesSrc, /remote_approval_agent_update_required/);
  assert.match(devicesSrc, /approvalTerminalRef\.current/);
  assert.match(devicesSrc, /if \(approvalPendingRef\.current\)/);
  // A session the user ended is terminal: the reconnect below it must not run.
  const ended = devicesSrc.indexOf('ev.code === 4414');
  assert.ok(ended > 0 && devicesSrc.indexOf('retries++ < 40', ended) > ended);
  assert.match(devicesSrc.slice(ended, devicesSrc.indexOf('\n', ended)), /approvalTerminalRef\.current = true;.*state: 'ended'.*return;/);
  // The user must stay able to press "End session", so no input lock here.
  assert.match(devicesSrc, /setApprovalGated\(awaiting\);/);
  assert.match(devicesSrc, /\{canLock && !approvalGated && <Button[^\n]*lockinput/);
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

test('RemoteApprovalProposalReview treats inherit under ancestor_required=true as enabling and shows lower_level_off warning', () => {
  const code = rmm2Src.slice(
    rmm2Src.indexOf('function RemoteApprovalProposalReview('),
    rmm2Src.indexOf('window.RemoteApprovalProposalsPanel = RemoteApprovalProposalsPanel;'),
  );
  const sandbox = {
    React: {
      createElement(type, props, ...children) {
        return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children };
      },
    },
    useState: (v) => [v, () => {}],
    useToast: () => ({ success() {}, info() {}, error() {} }),
    api: {},
    window: { dataBus: { emit() {} } },
    t: (k, v) => (v ? `${k}:${v.n}` : k),
    cx: (...v) => v.filter(Boolean).join(' '),
    timeAgo: () => '1m',
    approvalPolicyLabel: () => 'Inherit',
    Modal: 'Modal',
    Icon: 'Icon',
    Button: 'Button',
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);
  const textOf = (n) => (n == null ? '' : typeof n === 'string' ? n : Array.isArray(n) ? n.map(textOf).join(' ') : textOf(n.children));

  const inheritUnderReq = sandbox.RemoteApprovalProposalReview({
    proposal: {
      id: 'p1', scope_type: 'site', target_id: 's1', target_name: 'HQ',
      required: null, ancestor_required: true, lower_level_off: 2, affected_devices: 5,
      proposed_by: 'mcp:api:tok1', created_at: '2026-01-01T00:00:00Z',
    },
    onClose() {},
    canDecide: true,
  });
  const textReq = textOf(inheritUnderReq);
  assert.match(textReq, /approval\.proposals\.enableWarn/);
  assert.match(textReq, /approval\.proposals\.lowerOffNote:2/);
  assert.doesNotMatch(textReq, /approval\.proposals\.weakenWarn/);

  // Control: inherit when no ancestor requires approval still warns as weakening.
  const inheritOff = sandbox.RemoteApprovalProposalReview({
    proposal: {
      id: 'p2', scope_type: 'site', target_id: 's1', target_name: 'HQ',
      required: null, ancestor_required: false, lower_level_off: 0, affected_devices: 5,
      proposed_by: 'mcp:api:tok1', created_at: '2026-01-01T00:00:00Z',
    },
    onClose() {},
    canDecide: true,
  });
  assert.match(textOf(inheritOff), /approval\.proposals\.weakenWarn/);
});

test('RemoteViewer arms approvalPendingRef before WebSocket open and cleans up chat poll on terminal close', () => {
  const startIdx = devicesSrc.indexOf('sessionId = session.id;');
  const openIdx = devicesSrc.indexOf('ws.onopen = () => {', startIdx);
  const beforeOpen = devicesSrc.slice(startIdx, openIdx);
  assert.match(beforeOpen, /approvalPendingRef\.current = true;/);
  const closeIdx = devicesSrc.indexOf('ws.onclose = (ev) => {', openIdx);
  const closeHead = devicesSrc.slice(closeIdx, closeIdx + 400);
  assert.ok(closeHead.indexOf('stopChatPoll();') < closeHead.indexOf('if (identityRejected || approvalTerminalRef.current)'));
});

test('ApprovalRequiredIcon renders its own icon with hover tooltip instead of text badge', async () => {
  const code = rmm2Src.slice(
    rmm2Src.indexOf('function ApprovalRequiredIcon('),
    rmm2Src.indexOf('function RemoteApprovalProposalsPanel('),
  );
  const sandbox = {
    React: {
      createElement(type, props, ...children) {
        return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children };
      },
    },
    t: (k) => (k === 'approval.badgeRequired' ? 'Approval required for remote sessions' : k),
    tEnum: (p, v) => (v === 'client' ? 'from client' : `${p}.${v}`),
    Icon: 'Icon',
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);

  const direct = sandbox.ApprovalRequiredIcon({ size: 13 });
  assert.equal(direct.type, 'span');
  assert.equal(direct.props.role, 'img');
  assert.equal(direct.props.title, 'Approval required for remote sessions');
  assert.equal(direct.props['aria-label'], 'Approval required for remote sessions');
  assert.equal(direct.children[0].type, 'Icon');
  assert.equal(direct.children[0].props.name, 'consentAsk');
  assert.equal(direct.children[0].props.size, 13);

  const inherited = sandbox.ApprovalRequiredIcon({ size: 14, source: 'client' });
  assert.equal(inherited.props.title, 'Approval required for remote sessions (from client)');
  assert.equal(inherited.props['aria-label'], 'Approval required for remote sessions (from client)');

  // Verify no inline text badge remains using t('approval.badgeRequired') directly in screens-rmm2.jsx.
  const withoutIconDef = rmm2Src.slice(rmm2Src.indexOf('function RemoteApprovalProposalsPanel('));
  assert.doesNotMatch(withoutIconDef, /approval\.badgeRequired/);
  assert.match(withoutIconDef, /<ApprovalRequiredIcon size=\{14\} \/>/);
  // Any smaller and the question mark loses its dot.
  assert.doesNotMatch(withoutIconDef, /<ApprovalRequiredIcon size=\{1[0-3]\}/);
  assert.match(withoutIconDef, /<ApprovalRequiredIcon size=\{14\} source=\{site\.remote_approval_required == null \? 'client' : null\} \/>/);
});

test('remote approval never wears the shield of patches and security', async () => {
  const icons = await readFile(new URL('../src/icons.jsx', import.meta.url), 'utf8');
  assert.match(icons, /^  consentAsk: 'M/m); // an unknown name draws a dot
  const devices = await readFile(new URL('../src/screens-devices.jsx', import.meta.url), 'utf8');
  const uses = [...rmm2Src.split('\n'), ...devices.split('\n')].filter((l) => l.includes('"consentAsk"'));
  assert.equal(uses.length, 9);
  for (const line of rmm2Src.split('\n')) {
    if (line.includes("t('approval.label')")) assert.doesNotMatch(line, /"shield"/, line.trim());
  }
});

test('Clients & Sites marks only what requires approval, never what does not', () => {
  const tree = rmm2Src.slice(rmm2Src.indexOf('function ClientNode('));
  // "Not required" stays a choice in the menus, not a badge beside a name.
  assert.doesNotMatch(tree, /<span[^>]*>\{t\('approval\.notRequired'\)\}<\/span>/);
  assert.match(tree, /<option value="false">\{t\('approval\.notRequired'\)\}<\/option>/);
  for (const shown of ['d.effective_remote_approval', 'siteEffectiveApproval', 'deptEffectiveApproval']) {
    assert.ok(tree.includes(`{${shown} && <ApprovalRequiredIcon `), shown);
  }
});

test('removing the company logo asks first', async () => {
  const code = rmm2Src.slice(rmm2Src.indexOf('function RemoteChatLogoControl('), rmm2Src.indexOf('function RemoteProviderSettings('));
  const states = [], calls = []; let cursor = 0, tree;
  const sandbox = {
    React: { Fragment: 'Fragment', createElement: (type, props, ...children) => ({ type, props: props || {}, children }) },
    useState(initial) { const i = cursor++; if (!(i in states)) states[i] = initial; return [states[i], (v) => { states[i] = v; }]; },
    useEffect() {},
    useToast: () => ({ success() {}, info() {}, error() {} }),
    api: { async deleteRemoteLogo() { calls.push('delete'); } },
    t: (k) => k,
    Field: 'Field', Icon: 'Icon', Button: 'Button', ConfirmDialog: 'ConfirmDialog',
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);
  const find = (node, pred, out = []) => {
    if (!node || typeof node !== 'object') return out;
    if (pred(node)) out.push(node);
    (node.children || []).flat(Infinity).forEach((c) => find(c, pred, out));
    return out;
  };
  const render = () => { cursor = 0; tree = sandbox.RemoteChatLogoControl({ remote: { chat_logo_set: true }, canManage: true }); };
  const dialog = () => find(tree, (n) => n.type === 'ConfirmDialog')[0];
  render();
  assert.equal(dialog().props.open, false);
  // A Field is a label: a click on the question would open the file picker.
  assert.equal(find(find(tree, (n) => n.type === 'Field')[0], (n) => n.type === 'ConfirmDialog').length, 0);

  find(tree, (n) => n.props.icon === 'trash')[0].props.onClick();
  render();
  assert.equal(dialog().props.open, true);
  assert.deepEqual(calls, [], 'the click alone removes nothing');
  dialog().props.onClose();
  render();
  assert.equal(dialog().props.open, false);
  assert.deepEqual(calls, []);
  await dialog().props.onConfirm();
  assert.deepEqual(calls, ['delete']);
});
