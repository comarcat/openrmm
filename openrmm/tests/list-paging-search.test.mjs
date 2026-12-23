import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import vm from 'node:vm';
import { transformSync } from 'esbuild';

// Jobs, Checks, Policies, Scripts, Scheduled tasks and Patches > Policies all
// draw one page at a time (50, 100 default, 250 or 500, remembered per list in
// localStorage) and offer a search field, matching Reports and Patches.

const uiSrc = await readFile(new URL('../src/ui.jsx', import.meta.url), 'utf8');
const jobsSrc = await readFile(new URL('../src/screens-jobs.jsx', import.meta.url), 'utf8');
const rmmSrc = await readFile(new URL('../src/screens-rmm.jsx', import.meta.url), 'utf8');
const rmm2Src = await readFile(new URL('../src/screens-rmm2.jsx', import.meta.url), 'utf8');
const patchesSrc = await readFile(new URL('../src/screens-patches.jsx', import.meta.url), 'utf8');
const appSrc = await readFile(new URL('../src/app.jsx', import.meta.url), 'utf8');
const devicesSrc = await readFile(new URL('../src/screens-devices.jsx', import.meta.url), 'utf8');
const fleetTreeSrc = await readFile(new URL('../src/fleet-tree.jsx', import.meta.url), 'utf8');
const deviceBulkSrc = await readFile(new URL('../src/device-bulk.jsx', import.meta.url), 'utf8');

const pagingSrc = uiSrc.slice(uiSrc.indexOf('/* ------------------------------ list paging'), uiSrc.indexOf('Object.assign(window,'));
const slice = (src, from, to) => src.slice(src.indexOf(from), to ? src.indexOf(to) : undefined);

function makeEnv({ stored = {}, extra = {} } = {}) {
  const states = [];
  const effects = {};
  const cleanups = {};
  let cursor = 0;
  let effectCursor = 0;
  let pendingEffects = [];
  let nextTimerId = 1;
  const timers = new Map();
  const storage = new Map(Object.entries(stored));
  const sandbox = {
    React: {
      createElement(type, props, ...children) {
        return typeof type === 'function' ? type({ ...props, children }) : { type, props: props || {}, children };
      },
      Fragment: 'Fragment',
    },
    useState(initial) {
      const i = cursor++;
      if (!(i in states)) states[i] = typeof initial === 'function' ? initial() : initial;
      return [states[i], (v) => { states[i] = typeof v === 'function' ? v(states[i]) : v; }];
    },
    useEffect(fn, deps) {
      const i = effectCursor++;
      const key = JSON.stringify(deps);
      if (effects[i] !== key) {
        pendingEffects.push({ i, key, fn });
      }
    },
    useRef(initial) { return { current: initial }; },
    useMemo(fn) { return fn(); },
    useCallback(fn) { return fn; },
    setTimeout(fn, ms) {
      const id = nextTimerId++;
      timers.set(id, { fn, ms });
      return id;
    },
    clearTimeout(id) { timers.delete(id); },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, v),
    },
    t: (key, vars) => key + (vars ? JSON.stringify(vars) : ''),
    tn: (key, n) => key + ':' + n,
    tEnum: (ns, v) => ns + '.' + v,
    cx: (...args) => args.filter(Boolean).join(' '),
    timeAgo: (v) => 'ago:' + v,
    fmtInterval: (s) => s + 's',
    fmtDuration: (s) => s + 's',
    minuteToHHMM: (m) => String(m),
    weekdayShort: (d) => 'd' + d,
    scheduleZone: (z) => z || 'UTC',
    statusLabel: (s) => 'status.' + s,
    useAuth: () => ({ can: () => true, user: { id: 'u1', username: 'admin' } }),
    useToast: () => ({ success() {}, error() {}, info() {} }),
    useDeviceMap: () => ({}),
    window: {
      dataBus: { emit() {} },
      EditProposalsPanel: 'EditProposalsPanel',
    },
    ...Object.fromEntries([
      'Page', 'PageHeader', 'Tabs', 'Card', 'Button', 'Icon', 'Input', 'Select', 'Skeleton',
      'EmptyState', 'Spinner', 'StatusPill', 'Toggle', 'ConfirmDialog', 'ReviewModal', 'Modal',
      'Field', 'AppliesTo', 'ProposalBadge', 'CheckDetail', 'CheckEditor', 'CheckReview',
      'AlertDefaultsEditor', 'TaskEditor', 'TaskReview', 'EditProposalsPanel', 'JobCard',
      'BatchCard', 'PolicyCard', 'PolicyDetail', 'ScriptEditor', 'CategoryManager',
      'ScriptVariablesPanel', 'PolicyModal', 'PatchPolicyActivation',
    ].map((name) => [name, name])),
    ...extra,
  };
  vm.createContext(sandbox);
  vm.runInContext(transformSync(pagingSrc, { loader: 'jsx' }).code, sandbox);

  const walk = (node, pred, out = []) => {
    if (!node || typeof node !== 'object') return out;
    if (pred(node)) out.push(node);
    (node.children || []).flat(Infinity).forEach((c) => walk(c, pred, out));
    return out;
  };
  const text = (node) => (typeof node === 'string' || typeof node === 'number'
    ? String(node)
    : (node?.children || []).flat(Infinity).map(text).join(' '));

  const run = (code) => vm.runInContext(transformSync(code, { loader: 'jsx' }).code, sandbox);
  const renderWith = (fn) => {
    let tree;
    // Allow synchronous derived-state reset (useListPaging) to settle in one extra pass.
    for (let pass = 0; pass < 3; pass++) {
      const before = JSON.stringify(states);
      cursor = 0;
      effectCursor = 0;
      pendingEffects = [];
      tree = fn();
      if (JSON.stringify(states) === before) break;
    }
    const toRun = pendingEffects;
    pendingEffects = [];
    toRun.forEach(({ i, key, fn: eff }) => {
      effects[i] = key;
      if (typeof cleanups[i] === 'function') cleanups[i]();
      cleanups[i] = eff();
    });
    return tree;
  };
  const flushTimers = () => {
    const due = [...timers.entries()];
    timers.clear();
    due.forEach(([, t]) => t.fn());
  };
  return { sandbox, storage, timers, flushTimers, run, renderWith, walk, text };
}

test('shared paging helpers enforce offered page sizes, clamp out-of-range pages and hide empty pagers', () => {
  const env = makeEnv({ stored: { 'k-valid': '250', 'k-bad': '999999' } });
  const { readListPageSize, saveListPageSize, pageList, pageMeta, ListPager } = env.sandbox;

  assert.equal(readListPageSize('k-valid'), 250);
  assert.equal(readListPageSize('k-missing'), 100);
  for (const bad of ['999999', '7', '-5', 'abc', '']) {
    env.storage.set('k-bad', bad);
    assert.equal(readListPageSize('k-bad'), 100, bad);
    assert.equal(saveListPageSize('k-bad', bad), 100, bad);
    assert.equal(env.storage.get('k-bad'), '100');
  }
  assert.equal(saveListPageSize('k-good', 50), 50);
  assert.equal(env.storage.get('k-good'), '50');

  const items = Array.from({ length: 125 }, (_, i) => i + 1);
  const p1 = pageList(items, 0, 50);
  assert.deepEqual([p1.total, p1.first, p1.last, p1.current, p1.pageCount, p1.items.length], [125, 1, 50, 0, 3, 50]);
  const pEnd = pageList(items, 99, 50);
  assert.deepEqual([pEnd.first, pEnd.last, pEnd.current, pEnd.items.length], [101, 125, 2, 25]);
  const pNeg = pageList(items, -4, 50);
  assert.equal(pNeg.current, 0);
  // Tampered pageSize falls back to 100.
  assert.equal(pageList(items, 0, 99999).items.length, 100);
  assert.equal(pageMeta(0, 0, 100).first, 0);
  // Pager stays hidden when every item fits within the minimum page size (50),
  // and appears once total > 50 or multiple pages exist (e.g. grouped batch cap).
  for (const n of [0, 1, 12, 50]) {
    assert.equal(ListPager({ name: 'small', pageSize: 100, onPageSize() {}, info: pageMeta(n, 0, 100), onPage() {} }), null, `hidden for ${n} items`);
    assert.equal(ListPager({ name: 'small-50', pageSize: 50, onPageSize() {}, info: pageMeta(n, 0, 50), onPage() {} }), null, `hidden at 50/page for ${n} items`);
  }
  assert.ok(ListPager({ name: 'over-min', pageSize: 100, onPageSize() {}, info: pageMeta(51, 0, 100), onPage() {} }), 'shown at 51 items even with 100/page');
  assert.ok(ListPager({ name: 'over-min-500', pageSize: 500, onPageSize() {}, info: pageMeta(51, 0, 500), onPage() {} }), 'shown at 51 items even with 500/page so operator can switch back');
  assert.ok(ListPager({ name: 'batch-cap', pageSize: 100, onPageSize() {}, info: { total: 10, first: 1, last: 2, current: 0, pageCount: 2, pageSize: 100 }, onPage() {} }), 'shown when server splits into >1 page');
});

test('JobsScreen pages and searches server-side, debounces search, pauses polling, handles next_offset/drain/errors and deep-link focus', () => {
  const queries = [];
  const pollOpts = [];
  const focusCalls = [];
  let serverReply = {
    jobs: Array.from({ length: 100 }, (_, i) => ({
      id: 'j-' + (i + 1), agent_id: 'a1', status: 'awaiting_approval',
      description: 'Job ' + (i + 1), created_by: 'admin', shell: 'bash', script: 'echo 1',
    })),
    total: 230,
    next_offset: 100,
    counts: { all: 350, awaiting: 230 },
  };
  let serverError = null;
  let refetches = 0;
  const env = makeEnv({
    extra: {
      useQuery(key, fn, opts) {
        if (key[0] === 'jobs-all') {
          pollOpts.push(opts?.poll ?? 0);
          fn();
          return { data: serverReply, loading: false, error: serverError, refetch: () => { refetches++; } };
        }
        if (key[0] === 'job-focus') {
          const out = fn();
          return { data: out && out.id ? out : null, loading: false };
        }
        return { data: {}, loading: false };
      },
      api: {
        listJobs(params) { queries.push(params); return serverReply; },
        getJob(id) { focusCalls.push(id); return { id, agent_id: 'a1', status: 'completed', description: 'Older focused job', created_by: 'admin', shell: 'bash', script: 'echo old' }; },
      },
    },
  });
  env.run(slice(jobsSrc, 'const JOBS_PAGE_SIZE_KEY', 'function JobCard('));

  let tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.deepEqual(JSON.parse(JSON.stringify(queries.at(-1))), { limit: 100, offset: 0, group_batches: '1', status: 'awaiting_approval' });
  assert.equal(pollOpts.at(-1), 2500, 'page 1 without search polls live');
  assert.equal(env.walk(tree, (n) => n.type === 'Spinner').length, 1, 'live indicator shown while polling');
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'jobs')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const select = () => env.walk(pager(), (n) => n.type === 'Select')[0];
  const search = () => env.walk(tree, (n) => n.type === 'Input' && n.props.placeholder === 'jobs.search')[0];

  assert.match(env.text(pager()), /rep\.showing\{"range":"1–100","total":230\}/);
  assert.match(env.text(pager()), /audit\.pageOf\{"page":1,"pages":3\}/);

  // Page 2 sends offset=100 and pauses live polling + hides live spinner.
  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(queries.at(-1).offset, 100);
  assert.equal(pollOpts.at(-1), 0, 'page 2 pauses polling');
  assert.equal(env.walk(tree, (n) => n.type === 'Spinner').length, 0, 'live spinner hidden on page 2');

  // Queue draining to total=0 while on page 2 MUST step back to page 1 so live polling resumes.
  serverReply = { jobs: [], total: 0, counts: { all: 120, awaiting: 0 } };
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(queries.at(-1).offset, 0, 'draining to 0 steps back to offset 0');
  assert.equal(pollOpts.at(-1), 2500, 'live polling resumes after draining to 0');

  // Restore multi-page list and verify row-budget next_offset advances by exact returned groups.
  serverReply = {
    jobs: [
      { id: 'b1a', batch_id: 'batch-a', agent_id: 'a1', status: 'awaiting_approval', description: 'Bulk A', created_by: 'admin', shell: 'bash', script: 'true' },
      { id: 'b1b', batch_id: 'batch-a', agent_id: 'a2', status: 'awaiting_approval', description: 'Bulk A', created_by: 'admin', shell: 'bash', script: 'true' },
      { id: 'b2a', batch_id: 'batch-b', agent_id: 'a1', status: 'awaiting_approval', description: 'Bulk B', created_by: 'admin', shell: 'bash', script: 'true' },
    ],
    total: 10,
    next_offset: 2,
    counts: { all: 10, awaiting: 10 },
  };
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.match(env.text(pager()), /rep\.showing\{"range":"1–2","total":10\}/);
  assert.equal(nav('rep.nextPage').props.disabled, false);
  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(queries.at(-1).offset, 2, 'follows server next_offset instead of skipping groups');

  // Typing a search is debounced (cancels intermediate keystrokes), resets offset to 0, sends q, and pauses polling.
  const qCountBeforeType = queries.length;
  search().props.onChange({ target: { value: 'spo' } });
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(env.timers.size, 1);
  assert.equal('q' in queries.at(-1), false, 'intermediate keystroke does not fire search immediately');
  search().props.onChange({ target: { value: '  spooler  ' } });
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(env.timers.size, 1, 'second keystroke replaces pending debounce timer');
  env.flushTimers();
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(queries.at(-1).offset, 0);
  assert.equal(queries.at(-1).q, 'spooler');
  assert.equal(pollOpts.at(-1), 0, 'polling pauses while search filter is active');
  assert.equal(env.walk(tree, (n) => n.type === 'Spinner').length, 0, 'live spinner hidden while searching');
  assert.ok(queries.length > qCountBeforeType);

  // Changing page size persists under rmm-jobs-page-size and rejects tampered sizes.
  select().props.onChange({ target: { value: '50' } });
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(queries.at(-1).limit, 50);
  assert.equal(env.storage.get('rmm-jobs-page-size'), '50');
  select().props.onChange({ target: { value: '99999' } });
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(queries.at(-1).limit, 100);
  assert.equal(env.storage.get('rmm-jobs-page-size'), '100');

  // Empty search results render jobs.noMatch and hide the pager.
  serverReply = { jobs: [], total: 0, counts: { all: 350, awaiting: 230 } };
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.msg === 'jobs.noMatch').length, 1);
  assert.equal(pager(), undefined);

  // Switching to the All tab drops status filter; clearing search immediately removes q without waiting for debounce.
  env.walk(tree, (n) => n.type === 'Button' && env.text(n).includes('action.clear'))[0].props.onClick();
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  env.walk(tree, (n) => n.type === 'Tabs')[0].props.onChange('all');
  serverReply = {
    jobs: [
      { id: 'b1', batch_id: 'batch-1', agent_id: 'a1', status: 'completed', description: 'Rollout', created_by: 'admin', shell: 'bash', script: 'true' },
      { id: 'b2', batch_id: 'batch-1', agent_id: 'a2', status: 'completed', description: 'Rollout', created_by: 'admin', shell: 'bash', script: 'true' },
    ],
    total: 1,
    counts: { all: 2, awaiting: 0 },
  };
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal('status' in queries.at(-1), false);
  assert.equal('q' in queries.at(-1), false);
  assert.equal(env.walk(tree, (n) => n.type === 'BatchCard').length, 1);
  assert.equal(pager(), undefined, 'pager hidden when total <= 50 on page 1');

  // Fetch error fails closed: never shows "Approval queue is clear" or stale jobs, renders error + Retry button.
  serverError = new Error('503 database unavailable');
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(env.walk(tree, (n) => n.type === 'BatchCard' || n.type === 'JobCard').length, 0, 'no stale jobs shown on error');
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.title === 'jobs.queueClear').length, 0);
  const errState = env.walk(tree, (n) => n.type === 'EmptyState' && n.props.title === 'dmon.loadFailed')[0];
  assert.ok(errState, 'error EmptyState rendered');
  assert.equal(errState.props.msg, '503 database unavailable');
  errState.props.action.props.onClick();
  assert.equal(refetches, 1, 'Retry triggers refetch');
  assert.equal(pager(), undefined, 'pager hidden on error');
  serverError = null;

  // Next button is disabled once next_offset would exceed JOBS_MAX_OFFSET (1,000,000).
  serverReply = {
    jobs: [{ id: 'j-max', agent_id: 'a1', status: 'completed', description: 'Edge', created_by: 'admin', shell: 'bash', script: 'true' }],
    total: 1500000,
    next_offset: 1000001,
    counts: { all: 1500000, awaiting: 0 },
  };
  tree = env.renderWith(() => env.sandbox.JobsScreen({}));
  assert.equal(nav('rep.nextPage').props.disabled, true, 'cannot step past server MaxListOffset');

  // Deep-linking to an off-page job fetches it via getJob so it is still surfaced.
  const deepCache = new Map();
  const deepEnv = makeEnv({
    extra: {
      useQuery(key, fn) {
        if (key[0] === 'jobs-all') return { data: { jobs: [], total: 200, counts: { all: 200, awaiting: 0 } }, loading: false };
        if (key[0] === 'job-focus') {
          const cacheKey = JSON.stringify(key);
          if (!deepCache.has(cacheKey)) deepCache.set(cacheKey, fn());
          return { data: deepCache.get(cacheKey), loading: false };
        }
        return { data: {}, loading: false };
      },
      api: {
        listJobs() { return { jobs: [], total: 200, counts: { all: 200, awaiting: 0 } }; },
        getJob(id) { focusCalls.push(id); return { id, agent_id: 'a1', status: 'completed', description: 'Focused on page 3', created_by: 'admin', shell: 'bash', script: 'true' }; },
      },
    },
  });
  deepEnv.run(slice(jobsSrc, 'const JOBS_PAGE_SIZE_KEY', 'function JobCard('));
  const deepTree = deepEnv.renderWith(() => deepEnv.sandbox.JobsScreen({ route: { params: { focus: 'job-old-99' } } }));
  assert.deepEqual(focusCalls, ['job-old-99']);
  assert.equal(deepEnv.walk(deepTree, (n) => n.type === 'JobCard' && n.props.focused && n.props.job.id === 'job-old-99').length, 1);

  // Sidebar asks for at most 1 awaiting job with counts=0 and reads total (with fallback to counts.awaiting).
  assert.match(appSrc, /api\.listJobs\(\{ status: 'awaiting_approval', limit: 1, counts: '0' \}\)/);
  assert.match(appSrc, /jobsQ\.data\?\.total \?\? jobsQ\.data\?\.counts\?\.awaiting/);
});

test('ChecksScreen pages large check lists, searches by name/type/target/status and keeps fleet summary totals intact', () => {
  const checks = Array.from({ length: 230 }, (_, i) => ({
    id: 'chk-' + (i + 1),
    name: i === 225 ? 'Print Spooler Health' : 'Check ' + String(i + 1).padStart(3, '0'),
    type: i === 225 ? 'winservice' : 'diskspace',
    enabled: true,
    interval_sec: 300,
    attachments: [{ policy_id: i === 225 ? 'pol-print' : 'pol-base', name: i === 225 ? 'Print Servers' : 'Baseline' }],
    summary: i === 225 ? { total: 2, failing: 2 } : { total: 1, passing: 1 },
  }));
  const env = makeEnv({
    extra: {
      useQuery: (key) => ({
        data: key[0] === 'checks' ? { checks }
          : key[0] === 'pols-c' ? { policies: [{ id: 'pol-print', name: 'Print Servers' }, { id: 'pol-base', name: 'Baseline' }] }
          : { can_manage: true },
        loading: false,
      }),
      api: {},
    },
  });
  env.run(
    slice(rmmSrc, 'const CHECK_TYPES', 'const SERVER_RULE_TYPES')
    + slice(rmmSrc, 'function checkType(', 'function taskSchedule(')
    + slice(rmmSrc, 'function checkAggregateStatus(', '/* ================================ ALERTS')
    + slice(rmmSrc, 'function awaitingReview(', 'function ProposalBadge(')
    + slice(rmmSrc, 'const CHECKS_PAGE_SIZE_KEY', 'function CheckDetail('),
  );

  let tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  const rows = () => env.walk(tree, (n) => n.type === 'tr' && n.props.key).map((n) => n.props.key);
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'checks')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const search = () => env.walk(tree, (n) => n.type === 'Input' && n.props.placeholder === 'checks.search')[0];

  assert.equal(rows().length, 100);
  assert.deepEqual([rows()[0], rows().at(-1)], ['chk-1', 'chk-100']);
  assert.match(env.text(pager()), /rep\.showing\{"range":"1–100","total":230\}/);
  assert.match(env.text(pager()), /audit\.pageOf\{"page":1,"pages":3\}/);

  // Page 3 has 30 rows, including chk-226.
  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  assert.equal(rows().length, 30);
  assert.ok(rows().includes('chk-226'));

  // Search by attached policy name resets to page 1, finds chk-226 and hides pager (<= 50 items).
  search().props.onChange({ target: { value: 'Print Servers' } });
  tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  assert.deepEqual(rows(), ['chk-226']);
  assert.equal(pager(), undefined, 'pager hidden when filtered to <= 50 checks');
  // Top summary tiles still count ALL 229 passing + 2 failing checks across the fleet.
  assert.match(env.text(tree), /\b229\b/);

  // Search by aggregate status works too.
  search().props.onChange({ target: { value: 'failing' } });
  tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  assert.deepEqual(rows(), ['chk-226']);

  // Non-matching search shows checks.noMatch and hides pager.
  search().props.onChange({ target: { value: 'does-not-exist' } });
  tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  assert.equal(rows().length, 0);
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.msg === 'checks.noMatch').length, 1);
  assert.equal(pager(), undefined);

  // Clear restores full list and page size change persists under rmm-checks-page-size.
  env.walk(tree, (n) => n.type === 'Button' && env.text(n).includes('action.clear'))[0].props.onClick();
  tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  env.walk(pager(), (n) => n.type === 'Select')[0].props.onChange({ target: { value: '50' } });
  tree = env.renderWith(() => env.sandbox.ChecksScreen({}));
  assert.equal(rows().length, 50);
  assert.equal(env.storage.get('rmm-checks-page-size'), '50');
});

test('TasksScreen pages scheduled tasks and searches by name, target, schedule, linked check and script', () => {
  const tasks = Array.from({ length: 180 }, (_, i) => ({
    id: 'task-' + (i + 1),
    name: i === 150 ? 'Restart Print Service' : 'Scheduled Task ' + String(i + 1).padStart(3, '0'),
    schedule_kind: i === 150 ? 'on_check_failure' : 'interval',
    interval_sec: i === 150 ? 0 : 3600,
    trigger_check_ids: i === 150 ? ['c-spooler'] : [],
    script_id: i === 150 ? 'sc-spooler' : '',
    enabled: true,
    timeout_sec: 600,
    attachments: i === 150 ? [] : [{ policy_id: 'pol-1', name: 'Office Workstations' }],
  }));
  const env = makeEnv({
    extra: {
      useQuery: (key) => ({
        data: key[0] === 'tasks' ? { tasks }
          : key[0] === 'scripts-t' ? { scripts: [{ id: 'sc-spooler', name: 'FixSpooler.ps1' }] }
          : key[0] === 'checks-t' ? { checks: [{ id: 'c-spooler', name: 'Spooler Alive' }] }
          : { policies: [{ id: 'pol-1', name: 'Office Workstations' }] },
        loading: false,
      }),
      api: {},
    },
  });
  env.run(
    'const WEEKDAY_BITS = [0, 1, 2, 3, 4, 5, 6];\n'
    + slice(rmmSrc, 'function taskSchedule(', 'function checkAggregateStatus(')
    + slice(rmmSrc, 'function awaitingReview(', 'function ProposalBadge(')
    + slice(rmmSrc, 'function TasksScreen(', '// The checks a task that runs on check failure'),
  );

  let tree = env.renderWith(() => env.sandbox.TasksScreen());
  const rows = () => env.walk(tree, (n) => n.type === 'tr' && n.props.key).map((n) => n.props.key);
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'tasks')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const search = () => env.walk(tree, (n) => n.type === 'Input' && n.props.placeholder === 'tasks.search')[0];

  assert.equal(rows().length, 100);
  assert.match(env.text(pager()), /"range":"1–100","total":180/);

  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.TasksScreen());
  assert.equal(rows().length, 80);
  assert.ok(rows().includes('task-151'));

  // Search by library script name resets to page 1, finds task-151 and hides pager (<= 50 items).
  search().props.onChange({ target: { value: 'FixSpooler' } });
  tree = env.renderWith(() => env.sandbox.TasksScreen());
  assert.deepEqual(rows(), ['task-151']);
  assert.equal(pager(), undefined, 'pager hidden when filtered to <= 50 tasks');

  // Search by linked check name for on_check_failure task.
  search().props.onChange({ target: { value: 'Spooler Alive' } });
  tree = env.renderWith(() => env.sandbox.TasksScreen());
  assert.deepEqual(rows(), ['task-151']);

  // Non-matching search shows tasks.noMatch.
  search().props.onChange({ target: { value: 'zzz-none' } });
  tree = env.renderWith(() => env.sandbox.TasksScreen());
  assert.equal(rows().length, 0);
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.msg === 'tasks.noMatch').length, 1);

  // Page size preference is stored independently under rmm-tasks-page-size.
  search().props.onChange({ target: { value: '' } });
  tree = env.renderWith(() => env.sandbox.TasksScreen());
  env.walk(pager(), (n) => n.type === 'Select')[0].props.onChange({ target: { value: '50' } });
  tree = env.renderWith(() => env.sandbox.TasksScreen());
  assert.equal(rows().length, 50);
  assert.equal(env.storage.get('rmm-tasks-page-size'), '50');
});

test('PoliciesScreen bounds mounted PolicyCard count to the page and searches by name, description and status', () => {
  const policies = Array.from({ length: 230 }, (_, i) => ({
    id: 'pol-' + (i + 1),
    name: i === 210 ? 'PCI Compliance Servers' : 'Policy ' + String(i + 1).padStart(3, '0'),
    description: i === 210 ? 'Hardened payment gateways' : 'Standard policy ' + (i + 1),
    enabled: i !== 210,
  }));
  const env = makeEnv({
    extra: {
      useQuery: () => ({ data: { policies }, loading: false }),
      api: {},
    },
  });
  env.run(slice(rmm2Src, 'function PoliciesScreen(', 'function PolicyOffBadge('));

  let tree = env.renderWith(() => env.sandbox.PoliciesScreen());
  const cards = () => env.walk(tree, (n) => n.type === 'PolicyCard').map((n) => n.props.policy.id);
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'policies')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const search = () => env.walk(tree, (n) => n.type === 'Input' && n.props.placeholder === 'pol.search')[0];

  // Only 100 PolicyCard instances mount on page 1 instead of all 230.
  assert.equal(cards().length, 100);
  assert.deepEqual([cards()[0], cards().at(-1)], ['pol-1', 'pol-100']);
  assert.match(env.text(pager()), /"range":"1–100","total":230/);

  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.PoliciesScreen());
  assert.equal(cards()[0], 'pol-101');

  // Search by description resets to page 1 and hides pager (<= 50 items).
  search().props.onChange({ target: { value: 'payment gateways' } });
  tree = env.renderWith(() => env.sandbox.PoliciesScreen());
  assert.deepEqual(cards(), ['pol-211']);
  assert.equal(pager(), undefined, 'pager hidden when filtered to <= 50 policies');

  // Non-matching search shows pol.noMatch and hides pager.
  search().props.onChange({ target: { value: 'no-such-policy' } });
  tree = env.renderWith(() => env.sandbox.PoliciesScreen());
  assert.equal(cards().length, 0);
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.msg === 'pol.noMatch').length, 1);
  assert.equal(pager(), undefined);

  // Page size persists under rmm-policies-page-size.
  search().props.onChange({ target: { value: '' } });
  tree = env.renderWith(() => env.sandbox.PoliciesScreen());
  env.walk(pager(), (n) => n.type === 'Select')[0].props.onChange({ target: { value: '250' } });
  tree = env.renderWith(() => env.sandbox.PoliciesScreen());
  assert.equal(cards().length, 230);
  assert.equal(env.storage.get('rmm-policies-page-size'), '250');
});

test('ScriptsScreen pages the script library, searches across name/description/category/shell and combines with category filter', () => {
  const scripts = Array.from({ length: 160 }, (_, i) => ({
    id: 'sc-' + (i + 1),
    name: i === 145 ? 'Audit Open Ports' : 'Script ' + String(i + 1).padStart(3, '0'),
    description: i === 145 ? 'Inspects listening sockets' : 'Helper ' + (i + 1),
    category: i % 2 === 0 ? 'Maintenance' : 'Security',
    shell: i === 145 ? 'python' : 'bash',
  }));
  const env = makeEnv({
    extra: {
      useQuery: (key) => ({
        data: key[0] === 'scripts' ? { scripts } : { categories: [{ name: 'Maintenance', count: 80 }, { name: 'Security', count: 80 }] },
        loading: false,
      }),
      api: {},
    },
  });
  env.run(slice(rmm2Src, 'function ScriptsScreen(', 'function ScriptVariablesPanel('));

  let tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  const cards = () => env.walk(tree, (n) => n.type === 'button' && n.props.key && String(n.props.key).startsWith('sc-')).map((n) => n.props.key);
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'scripts')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const search = () => env.walk(tree, (n) => n.type === 'Input' && n.props.placeholder === 'scripts.search')[0];
  const catSelect = () => env.walk(tree, (n) => n.type === 'Select' && !n.props['aria-label'])[0];

  assert.equal(cards().length, 100);
  assert.match(env.text(pager()), /"range":"1–100","total":160/);

  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  assert.equal(cards().length, 60);

  // Category filter resets to page 1.
  catSelect().props.onChange({ target: { value: 'Security' } });
  tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  assert.equal(cards().length, 80);
  assert.match(env.text(pager()), /"page":1,"pages":1/);

  // Search by shell or description narrows within category and hides pager (<= 50 items).
  search().props.onChange({ target: { value: 'listening sockets' } });
  tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  assert.deepEqual(cards(), ['sc-146']);
  assert.equal(pager(), undefined, 'pager hidden when filtered to <= 50 scripts');

  search().props.onChange({ target: { value: 'python' } });
  tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  assert.deepEqual(cards(), ['sc-146']);

  // Zero matches shows scripts.noMatch and hides pager.
  search().props.onChange({ target: { value: 'unmatched-query' } });
  tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.msg === 'scripts.noMatch').length, 1);
  assert.equal(pager(), undefined);

  // Clear resets both search and category; page size persists under rmm-scripts-page-size.
  env.walk(tree, (n) => n.type === 'Button' && env.text(n).includes('action.clear'))[0].props.onClick();
  tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  assert.equal(cards().length, 100);
  env.walk(pager(), (n) => n.type === 'Select')[0].props.onChange({ target: { value: '50' } });
  tree = env.renderWith(() => env.sandbox.ScriptsScreen());
  assert.equal(cards().length, 50);
  assert.equal(env.storage.get('rmm-scripts-page-size'), '50');
});

test('Patches > Policies tab pages patch policies and searches by name, class, reboot mode and exclusions', () => {
  const policies = Array.from({ length: 140 }, (_, i) => ({
    id: 'pp-' + (i + 1),
    name: i === 120 ? 'Weekend Critical Servers' : 'Patch Policy ' + String(i + 1).padStart(3, '0'),
    enabled: true,
    auto_approve: i === 120 ? ['critical'] : ['security'],
    auto_approve_age_days: 3,
    window_days: [0],
    window_start_min: 60,
    window_end_min: 180,
    timezone: 'UTC',
    reboot: i === 120 ? 'always' : 'never',
    exclusions: i === 120 ? ['KB5099999'] : [],
  }));
  const env = makeEnv({
    extra: {
      useQuery: () => ({ data: { policies }, loading: false }),
      api: {},
    },
  });
  env.run(
    slice(patchesSrc, 'function asList(', 'const APPROVAL_STYLE')
    + slice(patchesSrc, 'const PATCH_PAGE_SIZES', 'function PatchDevicePanel(')
    + slice(patchesSrc, 'const PATCH_POLICIES_PAGE_SIZE_KEY', 'function PatchPolicyActivation('),
  );

  let tree = env.renderWith(() => env.sandbox.PoliciesTab());
  const cards = () => env.walk(tree, (n) => n.type === 'Card' && n.props.key && String(n.props.key).startsWith('pp-')).map((n) => n.props.key);
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'patch-policies')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const search = () => env.walk(tree, (n) => n.type === 'Input' && n.props.placeholder === 'patchpol.search')[0];

  assert.equal(cards().length, 100);
  assert.match(env.text(pager()), /"range":"1–100","total":140/);

  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.PoliciesTab());
  assert.equal(cards().length, 40);

  // Search by KB exclusion resets to page 1 and hides pager (<= 50 items).
  search().props.onChange({ target: { value: 'KB5099999' } });
  tree = env.renderWith(() => env.sandbox.PoliciesTab());
  assert.deepEqual(cards(), ['pp-121']);
  assert.equal(pager(), undefined, 'pager hidden when filtered to <= 50 patch policies');

  // Zero matches shows patchpol.noMatch and hides pager.
  search().props.onChange({ target: { value: 'nonexistent-kb' } });
  tree = env.renderWith(() => env.sandbox.PoliciesTab());
  assert.equal(cards().length, 0);
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.msg === 'patchpol.noMatch').length, 1);
  assert.equal(pager(), undefined);

  // Clear restores and page size saves under rmm-patch-policies-page-size.
  env.walk(tree, (n) => n.type === 'Button' && env.text(n).includes('action.clear'))[0].props.onClick();
  tree = env.renderWith(() => env.sandbox.PoliciesTab());
  env.walk(pager(), (n) => n.type === 'Select')[0].props.onChange({ target: { value: '50' } });
  tree = env.renderWith(() => env.sandbox.PoliciesTab());
  assert.equal(cards().length, 50);
  assert.equal(env.storage.get('rmm-patch-policies-page-size'), '50');
});

test('Checks, Tasks, Policies, Scripts and Patch Policies render error states instead of false empty states', () => {
  const err = new Error('500 upstream error');
  const assertErrorShown = (tree, env, forbiddenTitle) => {
    assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.title === forbiddenTitle).length, 0, 'must not show ' + forbiddenTitle);
    const errNode = env.walk(tree, (n) => n.type === 'EmptyState' && n.props.title === 'dmon.loadFailed')[0];
    assert.ok(errNode, 'dmon.loadFailed rendered');
    assert.equal(errNode.props.msg, err.message);
  };

  // ChecksScreen
  const checksEnv = makeEnv({
    extra: {
      useQuery: (key) => (key[0] === 'checks' ? { data: undefined, loading: false, error: err, refetch() {} } : { data: {}, loading: false }),
      api: {},
    },
  });
  checksEnv.run(
    slice(rmmSrc, 'const CHECK_TYPES', 'function ServerRuleFields(')
    + slice(rmmSrc, 'function checkType(', '/* ================================ ALERTS')
    + slice(rmmSrc, 'const CHECKS_PAGE_SIZE_KEY', 'function CheckDetail(')
    + '\nfunction awaitingReview(r){ return !!r?.proposed_by && !r?.approved_by; }\n',
  );
  assertErrorShown(checksEnv.renderWith(() => checksEnv.sandbox.ChecksScreen({})), checksEnv, 'checks.none');

  // TasksScreen
  const tasksEnv = makeEnv({
    extra: {
      useQuery: (key) => (key[0] === 'tasks' ? { data: undefined, loading: false, error: err, refetch() {} } : { data: {}, loading: false }),
      api: {},
    },
  });
  tasksEnv.run(
    slice(rmmSrc, 'const WEEKDAY_BITS', 'const SEV')
    + slice(rmmSrc, 'function taskSchedule(', 'function checkAggregateStatus(')
    + slice(rmmSrc, 'function awaitingReview(', 'function ProposalBadge(')
    + slice(rmmSrc, 'function TasksScreen(', 'function TriggerChecksField('),
  );
  assertErrorShown(tasksEnv.renderWith(() => tasksEnv.sandbox.TasksScreen()), tasksEnv, 'tasks.none');

  // PoliciesScreen
  const polsEnv = makeEnv({
    extra: {
      useQuery: () => ({ data: undefined, loading: false, error: err, refetch() {} }),
      api: {},
    },
  });
  polsEnv.run(slice(rmm2Src, 'function PoliciesScreen(', 'function PolicyOffBadge('));
  assertErrorShown(polsEnv.renderWith(() => polsEnv.sandbox.PoliciesScreen()), polsEnv, 'pol.none');

  // ScriptsScreen
  const scriptsEnv = makeEnv({
    extra: {
      useQuery: (key) => (key[0] === 'scripts' ? { data: undefined, loading: false, error: err, refetch() {} } : { data: { categories: [] }, loading: false }),
      api: {},
    },
  });
  scriptsEnv.run(slice(rmm2Src, 'function ScriptsScreen(', 'function ScriptVariablesPanel('));
  assertErrorShown(scriptsEnv.renderWith(() => scriptsEnv.sandbox.ScriptsScreen()), scriptsEnv, 'scripts.none');

  // Patches > PoliciesTab
  const patchPolsEnv = makeEnv({
    extra: {
      useQuery: () => ({ data: undefined, loading: false, error: err, refetch() {} }),
      api: {},
    },
  });
  patchPolsEnv.run(
    slice(patchesSrc, 'function asList(', 'const APPROVAL_STYLE')
    + slice(patchesSrc, 'const PATCH_PAGE_SIZES', 'function PatchDevicePanel(')
    + slice(patchesSrc, 'const PATCH_POLICIES_PAGE_SIZE_KEY', 'function PatchPolicyActivation('),
  );
  assertErrorShown(patchPolsEnv.renderWith(() => patchPolsEnv.sandbox.PoliciesTab()), patchPolsEnv, 'patchpol.empty');
});

test('useQuery skips overlapping poll ticks while a request is still in flight', async () => {
  const querySrc = slice(uiSrc, 'function useQuery(', 'function useMutation(');
  let intervalCb = null;
  const resolvers = [];
  let calls = 0;
  const refs = [];
  let refCursor = 0;
  const env = makeEnv({
    extra: {
      useRef(initial) {
        const i = refCursor++;
        if (!(i in refs)) refs[i] = { current: initial };
        return refs[i];
      },
      setInterval(fn) { intervalCb = fn; return 1; },
      clearInterval() { intervalCb = null; },
      window: { dataBus: { sub: () => () => {} } },
    },
  });
  env.run(querySrc);

  const fn = () => {
    calls++;
    return new Promise((resolve) => { resolvers.push(resolve); });
  };
  env.renderWith(() => {
    refCursor = 0;
    return env.sandbox.useQuery(['k'], fn, { poll: 2500 });
  });
  assert.equal(calls, 1, 'initial load fires once');

  // Poll ticks while first request is still pending must be skipped.
  intervalCb();
  intervalCb();
  assert.equal(calls, 1, 'overlapping poll ticks skipped while request is in flight');

  // Once the first request resolves, the next poll tick proceeds.
  resolvers.shift()({ ok: true });
  await new Promise((r) => setImmediate(r));
  intervalCb();
  assert.equal(calls, 2, 'poll resumes once prior request settles');
  resolvers.shift()({ ok: true });
  await new Promise((r) => setImmediate(r));
});

test('DevicesScreen pages flat and tree views, hides pager at <= 50 devices, searches and shows errors', () => {
  const mkDevices = (n) => Array.from({ length: n }, (_, i) => ({
    id: 'dev-' + (i + 1),
    hostname: i === 120 ? 'NeedleHost-01' : 'Host-' + String(i + 1).padStart(3, '0'),
    description: i === 120 ? 'Core billing node' : '',
    os: 'linux', arch: 'amd64', status: 'online', tags: [], site_id: 's1',
  }));
  let list = mkDevices(140);
  let err = null;
  let keepDataOnErr = false;
  const env = makeEnv({
    extra: {
      inputCls: '',
      DEVICE_ROLES: ['workstation', 'server'],
      useQuery: (key) => {
        if (key[0] === 'devices') return { data: err && !keepDataOnErr ? undefined : { devices: list }, loading: false, error: err, refetch() {} };
        if (key[0] === 'sites-all') return { data: { sites: [{ id: 's1', client_id: 'c1', name: 'HQ' }] }, loading: false };
        if (key[0] === 'clients-all') return { data: { clients: [{ id: 'c1', name: 'Acme' }] }, loading: false };
        return { data: {}, loading: false };
      },
      useRemotePresence: () => ({}),
      presenceSummary: () => '',
      LoggedInUser: 'LoggedInUser',
      RebootStatusBadge: 'RebootStatusBadge',
      LastBoot: 'LastBoot',
      PendingDeviceOperations: 'PendingDeviceOperations',
      DeviceDetail: 'DeviceDetail',
      BulkDeployModal: 'BulkDeployModal',
      OsIcon: 'OsIcon',
      Tip: 'Tip',
      window: {
        dataBus: { emit() {} },
        ColumnPicker: 'ColumnPicker',
        osLabel: (v) => v,
        osFamily: () => 'Linux',
        deviceNames: (d) => [d.hostname],
      },
      api: {},
    },
  });
  env.run(fleetTreeSrc);
  env.run(slice(devicesSrc, '// The Devices grid', 'function PendingDeviceOperations('));

  let tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  const rows = () => env.walk(tree, (n) => n.type === 'tr' && n.props['data-agent-id']).map((n) => n.props['data-agent-id']);
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'devices')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];
  const search = () => env.walk(tree, (n) => n.type === 'input' && n.props.placeholder === 'devices.searchPlaceholder')[0];

  assert.equal(rows().length, 100);
  assert.match(env.text(pager()), /"range":"1–100","total":140/);

  // Page 2 shows remaining 40 devices including NeedleHost-01.
  nav('rep.nextPage').props.onClick();
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  assert.equal(rows().length, 40);
  assert.ok(rows().includes('dev-121'));

  // Search narrows to 1 device and hides pager (<= 50).
  search().props.onChange({ target: { value: 'billing node' } });
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  assert.deepEqual(rows(), ['dev-121']);
  assert.equal(pager(), undefined, 'pager hidden when <= 50 matching devices');

  // Clear restores full list; page size persists under rmm-devices-page-size.
  env.walk(tree, (n) => n.type === 'Button' && env.text(n).includes('action.clear'))[0].props.onClick();
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  env.walk(pager(), (n) => n.type === 'Select')[0].props.onChange({ target: { value: '50' } });
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  assert.equal(rows().length, 50);
  assert.equal(env.storage.get('rmm-devices-page-size'), '50');

  // Fleet of <= 50 devices hides pager completely; 51 shows it.
  list = mkDevices(50);
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  assert.equal(pager(), undefined);
  list = mkDevices(51);
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  assert.ok(pager());

  // Error with no cached data renders dmon.loadFailed instead of empty state.
  err = new Error('503 backend down');
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.title === 'dmon.loadFailed').length, 1);
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.title === 'devices.empty.title').length, 0);

  // Stale-data poll error with non-matching filter renders BOTH alert banner and "no devices match".
  keepDataOnErr = true;
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  search().props.onChange({ target: { value: 'no-such-device' } });
  tree = env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  assert.equal(env.walk(tree, (n) => n.props?.role === 'alert').length, 1);
  assert.equal(env.walk(tree, (n) => n.type === 'EmptyState' && n.props.title === 'devices.empty.title').length, 1);
});

test('DevicesScreen keeps the page when sites and groups arrive after the devices, and starts again at page 1 when the viewer switches view', () => {
  const list = Array.from({ length: 140 }, (_, i) => ({
    id: 'dev-' + (i + 1), hostname: 'Host-' + String(i + 1).padStart(3, '0'),
    os: 'linux', arch: 'amd64', status: 'online', tags: [], site_id: 's1',
  }));
  let orgLoaded = false;
  const env = makeEnv({
    extra: {
      inputCls: '',
      DEVICE_ROLES: ['workstation', 'server'],
      useQuery: (key) => {
        if (key[0] === 'devices') return { data: { devices: list }, loading: false, error: null, refetch() {} };
        if (key[0] === 'sites-all') return orgLoaded ? { data: { sites: [{ id: 's1', client_id: 'c1', name: 'HQ' }] }, loading: false } : { data: undefined, loading: true };
        if (key[0] === 'groups') return orgLoaded ? { data: { groups: [] }, loading: false } : { data: undefined, loading: true };
        if (key[0] === 'clients-all') return { data: { clients: [{ id: 'c1', name: 'Acme' }] }, loading: false };
        return { data: {}, loading: false };
      },
      useRemotePresence: () => ({}),
      presenceSummary: () => '',
      LoggedInUser: 'LoggedInUser',
      RebootStatusBadge: 'RebootStatusBadge',
      LastBoot: 'LastBoot',
      PendingDeviceOperations: 'PendingDeviceOperations',
      DeviceDetail: 'DeviceDetail',
      BulkDeployModal: 'BulkDeployModal',
      OsIcon: 'OsIcon',
      Tip: 'Tip',
      window: {
        dataBus: { emit() {} },
        ColumnPicker: 'ColumnPicker',
        osLabel: (v) => v,
        osFamily: () => 'Linux',
        deviceNames: (d) => [d.hostname],
      },
      api: {},
    },
  });
  env.run(fleetTreeSrc);
  env.run(slice(devicesSrc, '// The Devices grid', 'function PendingDeviceOperations('));
  const render = () => env.renderWith(() => env.sandbox.DevicesScreen({ navigate() {} }));
  let tree = render();
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'devices')[0];
  const rows = () => env.walk(tree, (n) => n.type === 'tr' && n.props['data-agent-id']).map((n) => n.props['data-agent-id']);
  const groupRows = () => env.walk(tree, (n) => n.type === 'tr' && n.props['data-fleet-group']).length;

  // The devices are in, the sites and groups are not: the flat list, page 2.
  assert.equal(groupRows(), 0);
  env.walk(pager(), (n) => n.type === 'Button' && n.props.title === 'rep.nextPage')[0].props.onClick();
  tree = render();
  assert.match(env.text(pager()), /"range":"101–140","total":140/);

  // They arrive and the list becomes the tree, still on page 2.
  orgLoaded = true;
  tree = render();
  assert.ok(groupRows() > 0, 'the organization tree is shown');
  assert.match(env.text(pager()), /"range":"101–140","total":140/, 'the page turned before the tree stays');
  assert.ok(rows().includes('dev-140'));

  // A view the viewer picks starts again at page 1.
  const viewChoice = env.walk(tree, (n) => n.props?.role === 'group' && n.props['aria-label'] === 'fleetTree.view')[0];
  env.walk(viewChoice, (n) => n.type === 'button' && env.text(n).includes('fleetTree.flat'))[0].props.onClick();
  tree = render();
  assert.equal(groupRows(), 0);
  assert.match(env.text(pager()), /"range":"1–100","total":140/);
});

test('Clients & Sites SiteDetail pages devices across departments, scopes select-all to page, uses existing Clients search and hides pager at <= 50', () => {
  const mkSiteDevices = (n) => Array.from({ length: n }, (_, i) => ({
    id: 'sd-' + (i + 1),
    hostname: i === 120 ? 'SiteNeedle-PC' : 'Office-' + String(i + 1).padStart(3, '0'),
    description: i === 120 ? 'Reception kiosk' : '',
    os: 'windows', status: 'online', site_id: 's1',
    group_id: i < 20 ? '' : 'g1',
    last_seen: '2026-01-01T00:00:00Z',
  }));
  const env = makeEnv({
    extra: {
      useQuery: (key) => {
        if (key[0] === 'groups') return { data: { groups: [{ id: 'g1', site_id: 's1', name: 'Engineering' }, { id: 'g2', site_id: 's1', name: 'Empty Dept' }] }, loading: false };
        return { data: {}, loading: false };
      },
      OsIcon: 'OsIcon',
      Dropdown: 'Dropdown',
      MenuItem: 'MenuItem',
      SiteEnrollTokens: 'SiteEnrollTokens',
      EnrollCommands: 'EnrollCommands',
      DeviceMoveModal: 'DeviceMoveModal',
      DeviceDetail: 'DeviceDetail',
      RemoteApprovalSelect: 'RemoteApprovalSelect',
      formatList: (xs) => xs.join(', '),
      window: {
        dataBus: { emit() {} },
        NotificationRoutingPanel: 'NotificationRoutingPanel',
        DeviceDetail: 'DeviceDetail',
        deviceNames: (d) => [d.hostname],
      },
      api: {},
    },
  });
  env.run(deviceBulkSrc);
  env.run(slice(rmm2Src, 'function SiteDetail(', 'function DeviceMoveModal('));

  const site = { id: 's1', client_id: 'c1', name: 'HQ' };
  const client = { id: 'c1', name: 'Acme' };
  const allSiteDevs = mkSiteDevices(140);
  let siteDevs = allSiteDevs;
  let query = '';
  let focusDept = null;
  const renderSite = () => env.renderWith(() => env.sandbox.SiteDetail({
    site, client, devices: siteDevs, siteDeviceTotal: allSiteDevs.length,
    clients: [client], sites: [site], query, focusDept,
  }));

  let tree = renderSite();
  const devRows = () => env.walk(tree, (n) => n.type === 'div' && n.props.title === 'site.openDevice').map((n) => n.props.key);
  const pager = () => env.walk(tree, (n) => n.props?.['data-pager'] === 'site-devices')[0];
  const nav = (title) => env.walk(tree, (n) => n.type === 'Button' && n.props.title === title)[0];

  // SiteDetail must not render a duplicate device search input (ClientsScreen already has one).
  assert.equal(env.walk(tree, (n) => n.type === 'Input' && n.props.placeholder === 'devices.searchPlaceholder').length, 0);
  assert.equal(devRows().length, 100);
  assert.match(env.text(pager()), /"range":"1–100","total":140/);

  // Page 2 shows remaining 40 devices (including SiteNeedle-PC) plus Empty Dept at the end.
  nav('rep.nextPage').props.onClick();
  tree = renderSite();
  assert.equal(devRows().length, 40);
  assert.ok(devRows().includes('sd-121'));
  assert.match(env.text(tree), /Empty Dept/);

  // Select-all checkbox toggles the 40 devices shown on this page (not all 140),
  // and passes those 40 selected devices to DeviceMoveModal for hostname preview.
  const selectAll = env.walk(tree, (n) => n.type === 'input' && n.props['aria-label'] === 'site.selectAllShown')[0];
  selectAll.props.onChange();
  tree = renderSite();
  assert.match(env.text(tree), /site\.selected\{"n":40\}/);
  let moveModal = env.walk(tree, (n) => n.type === 'DeviceMoveModal')[0];
  assert.equal(moveModal.props.bulkCount, 40);
  assert.equal(moveModal.props.bulkDevices.length, 40);

  // ClientsScreen's search narrows `devices` + `query`, prunes the 39 filtered-out devices
  // from active selection, and hides pager (<= 50).
  query = 'Reception kiosk';
  siteDevs = allSiteDevs.filter((d) => d.id === 'sd-121');
  tree = renderSite();
  assert.deepEqual(devRows(), ['sd-121']);
  assert.equal(pager(), undefined, 'pager hidden when site search has <= 50 devices');
  assert.match(env.text(tree), /site\.selected\{"n":1\}/);
  moveModal = env.walk(tree, (n) => n.type === 'DeviceMoveModal')[0];
  assert.deepEqual([...moveModal.props.bulkDevices.map((d) => d.hostname)], ['SiteNeedle-PC']);

  // Filtering to an unselected device clears active selection entirely.
  query = 'Office-001';
  siteDevs = allSiteDevs.filter((d) => d.id === 'sd-1');
  tree = renderSite();
  assert.deepEqual(devRows(), ['sd-1']);
  assert.doesNotMatch(env.text(tree), /site\.selected/);

  // Clearing ClientsScreen search restores full site list; page size persists under rmm-site-devices-page-size.
  query = '';
  siteDevs = allSiteDevs;
  tree = renderSite();
  env.walk(pager(), (n) => n.type === 'Select')[0].props.onChange({ target: { value: '50' } });
  tree = renderSite();
  assert.equal(devRows().length, 50);
  assert.equal(env.storage.get('rmm-site-devices-page-size'), '50');

  // Focusing a department updates the header count to match that department (120, not 140)
  // and prunes any selection outside that department.
  focusDept = 'g1';
  tree = renderSite();
  assert.match(env.text(tree), /site\.devices\s*·\s*120/);
  focusDept = null;

  // Site with <= 50 devices hides pager; 51 shows it.
  siteDevs = mkSiteDevices(50);
  tree = renderSite();
  assert.equal(pager(), undefined);
  siteDevs = mkSiteDevices(51);
  tree = renderSite();
  assert.ok(pager());
});

test('DeviceMoveModal lists selected hostnames for bulk moves and PatchPager fails closed on malformed info', () => {
  const env = makeEnv({
    extra: {
      formatList: (xs) => xs.join(', '),
      Modal: 'Modal',
    },
  });
  env.run(slice(rmm2Src, 'function DeviceMoveModal(', 'window.ScriptsScreen ='));
  env.run(slice(patchesSrc, 'const PATCH_PAGE_SIZES', 'function PatchDevicePanel('));

  const renderModal = (bulkDevices) => env.renderWith(() => env.sandbox.DeviceMoveModal({
    open: true, onClose() {}, onSave() {},
    bulkCount: bulkDevices.length, bulkDevices,
    device: { id: 'bulk', hostname: bulkDevices.length + ' devices', site_id: '', group_id: '' },
    clients: [{ id: 'c1', name: 'Acme' }], sites: [{ id: 's1', client_id: 'c1', name: 'HQ' }], groups: [],
  }));

  const few = renderModal([{ id: '1', hostname: 'SRV-01' }, { id: '2', hostname: 'SRV-02' }]);
  const previewFew = env.walk(few, (n) => n.props?.['data-bulk-move-devices'])[0];
  assert.ok(previewFew, 'bulk move modal renders hostname preview');
  assert.match(env.text(previewFew), /SRV-01, SRV-02/);

  const many = renderModal(Array.from({ length: 12 }, (_, i) => ({ id: String(i), hostname: 'HOST-' + (i + 1) })));
  const previewMany = env.walk(many, (n) => n.props?.['data-bulk-move-devices'])[0];
  assert.match(env.text(previewMany), /site\.andMore.*"n":4/);
  assert.match(env.text(previewMany), /HOST-8/);
  assert.doesNotMatch(env.text(previewMany), /HOST-9/);

  // PatchPager fails closed on malformed/NaN info objects.
  assert.equal(env.sandbox.PatchPager({ name: 'bad', pageSize: 100, onPageSize() {}, info: {}, onPage() {} }), null);
  assert.equal(env.sandbox.PatchPager({ name: 'nan', pageSize: 100, onPageSize() {}, info: { total: NaN, pageCount: NaN, current: NaN }, onPage() {} }), null);
});
