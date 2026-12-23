/* screens-patches.jsx — Patch management: compliance, catalog (approval) and
   policies (maintenance windows / auto-approve / exclusions / reboot). */

const PATCH_CLASS_STYLE = {
  security: 'text-bad bg-badsoft border-bad/25',
  critical: 'text-bad bg-badsoft border-bad/25',
  important: 'text-warn bg-warnsoft border-warn/25',
  moderate: 'text-warn bg-warnsoft border-warn/25',
  optional: 'text-faint bg-raised border-line2',
  other: 'text-faint bg-raised border-line2',
};
function ClassBadge({ c }) {
  return <span className={cx('inline-flex items-center rounded-md border px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wide', PATCH_CLASS_STYLE[c] || PATCH_CLASS_STYLE.other)}>{tEnum('patch.class', c)}</span>;
}

// Label: t('comp.<status>').
const COMPLIANCE_STYLE = {
  compliant: 'text-ok bg-oksoft border-ok/25',
  at_risk: 'text-warn bg-warnsoft border-warn/25',
  critical: 'text-bad bg-badsoft border-bad/25',
  unknown: 'text-faint bg-raised border-line2',
};
// A single field of the wrong shape used to blank the whole screen: a policy
// whose auto_approve arrived as "security" instead of ["security"] threw on
// .join and took the React tree down with it. Nothing renders a list without
// going through here now — a malformed field costs that field, not the page.
function asList(value) {
  if (Array.isArray(value)) return value;
  if (typeof value === 'string') return value.split(',').map((v) => v.trim()).filter(Boolean);
  return [];
}

// A catalog row's approval, worked out by the server from where its devices
// are. Approved stays approved through the install: a claimed or failed install
// is not a reason to ask for the decision again. Label: t('patch.approval.<a>').
const APPROVAL_STYLE = {
  pending: 'text-faint bg-raised border-line2',
  approved: 'text-ok bg-oksoft border-ok/25',
  declined: 'text-bad bg-badsoft border-bad/25',
  partial: 'text-warn bg-warnsoft border-warn/25',
};
function ApprovalBadge({ a }) {
  const key = APPROVAL_STYLE[a] ? a : 'pending';
  return <span className={cx('inline-flex items-center rounded-full border px-2 py-[3px] text-[11.5px] font-medium', APPROVAL_STYLE[key])}>{tEnum('patch.approval', key)}</span>;
}
// The catalog's lists. A patch is in a list when at least one of its devices
// is in that state, so one approved for a client and declined for another is
// in both: the same rule as ?approval= on GET /api/patches.
const n0 = (v) => Number(v) || 0;
const PATCH_LISTS = {
  all: () => true,
  pending: (p) => n0(p.pending_count) > 0,
  approved: (p) => n0(p.approved_count) + n0(p.installing_count) + n0(p.failed_count) + n0(p.installed_count) > 0,
  declined: (p) => n0(p.declined_count) > 0,
};
// Where a patch's devices are, in the words the device's own patch list uses.
const DEVICE_STATES = [['missing', 'pending_count'], ['approved', 'approved_count'], ['installing', 'installing_count'], ['failed', 'failed_count'], ['installed', 'installed_count'], ['excluded', 'declined_count']];
function devicesWithPatch(p) { return DEVICE_STATES.reduce((sum, [, field]) => sum + n0(p[field]), 0); }
function approvalBreakdown(p) {
  return DEVICE_STATES.filter(([, field]) => n0(p[field]) > 0).map(([status, field]) => tEnum('patch.status', status) + ' ' + n0(p[field])).join(' · ');
}

function ComplianceBadge({ s }) {
  const key = COMPLIANCE_STYLE[s] ? s : 'unknown';
  return <span className={cx('inline-flex items-center gap-1.5 rounded-full border px-2 py-[3px] text-[11.5px] font-medium', COMPLIANCE_STYLE[key])}>{t('comp.' + key)}</span>;
}

// Freshness belongs to this successful report, never to an earlier catalog.
function patchScanVerified(state) {
  if (state?.status !== 'succeeded' || !state.last_success) return false;
  const age = Date.now() - Date.parse(state.last_success);
  if (!Number.isFinite(age) || age < 0 || age > 24 * 3600000) return false;
  return state.scan_mode === 'native' || (state.scan_mode === 'refreshed' && state.last_metadata_refresh === state.last_success);
}
// compact: a fleet table shows one line per device (short freshness and the
// last successful scan) and the full provenance only when the row is expanded,
// so a large fleet or tree is not five lines per device. The device page has
// room for one device and always shows everything.
function PatchScanSummary({ state, lastScan, compact = false, expanded = false, onToggle }) {
  const mode = ['cached', 'refreshed', 'native'].includes(state?.scan_mode) ? state.scan_mode : 'legacy';
  const pending = state?.status === 'pending' && (!state.deadline || Date.parse(state.deadline) > Date.now());
  const failed = ['failed', 'offline', 'timed_out'].includes(state?.status) || (state?.status === 'pending' && !pending);
  const freshness = pending ? 'pending' : failed ? 'failed' : patchScanVerified(state) ? 'verified' : state?.last_success && Date.now() - Date.parse(state.last_success) > 24 * 3600000 ? 'stale' : 'unverified';
  const scanError = ['busy', 'timeout', 'permission', 'output_limit', 'refresh_failed', 'scan_failed', 'unsupported', 'offline', 'refresh_unverified'].includes(state?.error_code) ? state.error_code : failed ? 'scan_failed' : '';
  const date = (v) => v ? timeAgo(v) : t('patches.never');
  const tone = freshness === 'verified' ? 'text-ok' : failed ? 'text-bad' : 'text-warn';
  const details = <>
    <div className={tone}>{t('pscan.' + freshness)} · {t('pscan.mode.' + mode)}</div>
    {scanError && <div className="text-bad">{t('pscan.error.' + scanError)}</div>}
    <div>{t('pscan.attempt')}: {date(state?.last_attempt)}</div>
    <div>{t('pscan.success')}: {date(state?.last_success || lastScan)}</div>
    <div>{t('pscan.catalog')}: {date(state?.last_metadata_refresh)}</div>
  </>;
  if (!compact) return <div className="text-[11.5px] space-y-0.5" data-patch-freshness={freshness}>{details}</div>;
  return <div className="text-[11.5px] space-y-0.5" data-patch-freshness={freshness} data-scan-details={expanded ? 'open' : 'closed'}>
    <button type="button" onClick={onToggle} aria-expanded={expanded} title={t(expanded ? 'pscan.details.hide' : 'pscan.details.show')}
      className="inline-flex items-center gap-1 hover:text-ink">
      <Icon name={expanded ? 'chevdown' : 'chevright'} size={11} />
      <span className={tone}>{t('pscan.short.' + freshness)}</span>
      <span>· {date(state?.last_success || lastScan)}</span>
    </button>
    {expanded && <div className="ps-4 space-y-0.5">{details}</div>}
  </div>;
}
window.PatchScanSummary = PatchScanSummary;
window.patchScanVerified = patchScanVerified;

const PATCH_CLASSES = ['security', 'critical', 'important', 'moderate', 'optional', 'other'];
// Sunday first, the index the server stores; names come from weekdayShort().
const WEEKDAY_INDEXES = [0, 1, 2, 3, 4, 5, 6];

function PatchesScreen({ navigate }) {
  const { can } = useAuth();
  const [tab, setTab] = useState('compliance');
  const tabs = [
    { value: 'compliance', label: t('patches.tab.compliance') },
    { value: 'catalog', label: t('patches.tab.catalog') },
    ...(can('patches.policies.manage') ? [{ value: 'policies', label: t('patches.tab.policies') }] : []),
  ];
  return (
    <div className="p-5">
      <div className="mb-4">
        <h1 className="text-[18px] font-semibold text-ink">{t('title.patches')}</h1>
        <p className="text-[13px] text-muted mt-0.5">{t('patches.subtitle')}</p>
      </div>
      <Tabs value={tab} onChange={setTab} className="mb-4" tabs={tabs} />
      {tab === 'compliance' && <ComplianceTab navigate={navigate} />}
      {tab === 'catalog' && <CatalogTab />}
      {tab === 'policies' && <PoliciesTab />}
    </div>
  );
}

// Keep the API order for ties and missing values last in either direction.
// Sort actual counts and timestamps, never their formatted display strings.
function complianceRows(data, search, sort) {
  const now = Date.now();
  const needle = search.trim().toLowerCase();
  const values = {
    hostname: (r) => r.hostname, description: (r) => r.description, os: (r) => r.os,
    status: (r) => r.status ? t('comp.' + r.status) : null,
    missing_total: (r) => r.missing_total, missing_security: (r) => r.missing_security,
    approved: (r) => r.approved, failed: (r) => r.failed,
    reboot_pending: (r) => {
      if (r.reboot_pending == null && !r.reboot_status) return null;
      if (r.reboot_status && typeof window !== 'undefined' && typeof window.rebootPresentation === 'function') {
        const state = window.rebootPresentation(r, now).state;
        return state === 'required' ? 2 : state === 'unknown' ? 1 : 0;
      }
      return r.reboot_pending ? 2 : 0;
    },
    last_scan: (r) => r.last_scan ? Date.parse(r.last_scan) : null,
  };
  const value = values[sort.key] || values.hostname;
  const empty = (v) => v == null || (typeof v === 'string' && !v.trim()) || (typeof v === 'number' && !Number.isFinite(v));
  return data.filter((r) => !needle || [r.hostname, r.description, r.client, r.site, r.department].some((v) => (v || '').toLowerCase().includes(needle)))
    .sort((a, b) => {
      const x = value(a), y = value(b);
      if (empty(x) || empty(y)) return empty(x) === empty(y) ? 0 : empty(x) ? 1 : -1;
      const compared = typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y), undefined, { sensitivity: 'base', numeric: true });
      return (sort.dir === 'desc' ? -1 : 1) * compared;
    });
}

// The fleet table's expand-all choice outlives the page and, like the
// tree/flat choice, belongs to the signed-in user in this browser.
function scanDetailsKey(user) { return 'rmm-scan-details:' + (user?.id || user?.username || 'anonymous'); }
function readScanDetailsPref(key) { try { return localStorage.getItem(key) === 'open'; } catch (e) { return false; } }
function saveScanDetailsPref(key, open) { try { localStorage.setItem(key, open ? 'open' : 'closed'); } catch (e) {} }

// Patches tables can hold thousands of devices or updates, so they are drawn
// a page at a time, as Reports is. The page size is the user's choice per
// table and outlives the page; only these sizes are taken, from the select or
// from storage.
const PATCH_PAGE_SIZES = [50, 100, 250, 500];
function readPageSize(key) {
  try { const n = Number(localStorage.getItem(key)); return PATCH_PAGE_SIZES.includes(n) ? n : 100; } catch (e) { return 100; }
}
function savePageSize(key, n) {
  const size = PATCH_PAGE_SIZES.includes(n) ? n : 100;
  try { localStorage.setItem(key, String(size)); } catch (e) {}
  return size;
}
// info: { total, first, last, current, pageCount }, current counted from 0.
function PatchPager({ name, pageSize, onPageSize, info, onPage }) {
  if (!info || !(info.total > PATCH_PAGE_SIZES[0] || info.pageCount > 1 || info.current > 0)) return null;
  return (
    <div data-pager={name} className="flex flex-wrap items-center justify-between gap-3 px-4 min-h-11 py-1.5 border-t border-line">
      <div className="flex items-center gap-2 text-[12px] text-muted">
        <span>{t('rep.rowsPerPage')}</span>
        {/* Select hands over the change event, not the value. */}
        <Select value={String(pageSize)} onChange={(e) => onPageSize(Number(e.target.value))} className="h-7 w-[84px] text-[12px]">
          {PATCH_PAGE_SIZES.map((n) => <option key={n} value={String(n)}>{n}</option>)}
        </Select>
        {info.total > 0 && <span className="text-faint tabular">{t('rep.showing', { range: `${info.first}–${info.last}`, total: info.total })}</span>}
      </div>
      <div className="flex items-center gap-1.5 text-[12px] text-muted">
        <Button size="icon" variant="ghost" icon="chevleft" disabled={info.current === 0} onClick={() => onPage(info.current - 1)} title={t('rep.prevPage')} />
        <span className="tabular px-1">{t('audit.pageOf', { page: info.current + 1, pages: info.pageCount })}</span>
        <Button size="icon" variant="ghost" icon="chevright" disabled={info.current >= info.pageCount - 1} onClick={() => onPage(info.current + 1)} title={t('rep.nextPage')} />
      </div>
    </div>
  );
}

// A device's hostname opens its full panel here too, as it does in Devices and
// in Clients & Sites. Mounted only while open, so the organization lists the
// panel needs are not fetched for every visit to Patches.
function PatchDevicePanel({ id, onClose, navigate }) {
  const { can } = useAuth();
  const canSeeOrg = can('clients.view');
  const sitesQ = useQuery(['sites-all'], () => canSeeOrg ? api.listSites() : Promise.resolve({ sites: [] }), { invalidateOn: ['org'] });
  const clientsQ = useQuery(['clients-all'], () => canSeeOrg ? api.listClients() : Promise.resolve({ clients: [] }), { invalidateOn: ['org'] });
  const Detail = window.DeviceDetail;
  return <Detail id={id} onClose={onClose} navigate={navigate}
    sites={canSeeOrg ? sitesQ.data?.sites || [] : []} clients={canSeeOrg ? clientsQ.data?.clients || [] : []} />;
}

const COMPLIANCE_PAGE_SIZE_KEY = 'rmm-patch-compliance-page-size';
function ComplianceTab({ navigate } = {}) {
  const toast = useToast();
  const { can, user } = useAuth();
  const detailsKey = scanDetailsKey(user);
  // The panel reads the device itself, so the link needs devices.view as well.
  const canOpenDevice = can('devices.view');
  const [openDevice, setOpenDevice] = useState(null);
  const q = useQuery(['compliance'], () => api.compliance(), { invalidateOn: ['devices', 'patches'], poll: 15000 });
  const [search, setSearch] = useState('');
  const [refreshMetadata, setRefreshMetadata] = useState(false);
  const [dispatching, setDispatching] = useState(false);
  const [sort, setSort] = useState({ key: 'hostname', dir: 'asc' });
  // Scan provenance is one line per device until asked for. The toolbar toggle
  // sets every row; a row's own toggle overrides it until the next global one.
  const [allDetails, setAllDetails] = useState(() => readScanDetailsPref(detailsKey));
  const [openRows, setOpenRows] = useState({});
  const [downloading, setDownloading] = useState(false);
  const rowOpen = (id) => openRows[id] ?? allDetails;
  const toggleRow = (id) => setOpenRows((open) => ({ ...open, [id]: !(open[id] ?? allDetails) }));
  const toggleAll = () => { const next = !allDetails; setAllDetails(next); setOpenRows({}); saveScanDetailsPref(detailsKey, next); };
  // The server builds the file from the caller's own access, so it holds every
  // device they may see (not only the rows the search leaves on screen).
  const downloadReport = async () => {
    setDownloading(true);
    try {
      const res = await api.downloadComplianceReport();
      downloadText(res.filename || 'patch-status.csv', res.text, 'text/csv');
      toast.success?.(t('patches.reportDownloaded'));
    } catch (e) { toast.error(t('patches.reportFailed'), e.message); }
    finally { setDownloading(false); }
  };
  const rows = complianceRows(q.data?.rows || [], search, sort);
  const tree = window.FleetTree.use('compliance', (q.data?.rows || []).some((r) => r.client_id || r.site_id || r.group_id), search);
  // A page holds pageSize devices in either view. A new search, sort, view or
  // page size starts at the first page; opening or closing a branch keeps it.
  const [pageSize, setPageSize] = useState(() => readPageSize(COMPLIANCE_PAGE_SIZE_KEY));
  const pagingKey = [search, sort.key, sort.dir, tree.mode, pageSize].join('\n');
  const [paging, setPaging] = useState({ key: pagingKey, page: 0 });
  // Forget the old page as soon as the listing changes, so going back to an
  // earlier search or size starts at page 1 too (the useFleetTree pattern).
  if (paging.key !== pagingKey) setPaging({ key: pagingKey, page: 0 });
  const setPage = (page) => setPaging({ key: pagingKey, page });
  const changePageSize = (n) => setPageSize(savePageSize(COMPLIANCE_PAGE_SIZE_KEY, n));
  const projected = tree.mode === 'tree' ? window.FleetTree.project(rows, (r) => r, (r) => r.agent_id, tree.closed) : rows.map((row) => ({ kind: 'agent', key: 'agent:' + row.agent_id, row }));
  const paged = window.FleetTree.page(projected, paging.key === pagingKey ? paging.page : 0, pageSize);
  const entries = paged.entries;
  const sortBy = (key) => setSort((s) => ({ key, dir: s.key === key && s.dir === 'asc' ? 'desc' : 'asc' }));
  const sortTh = (key, label) => (
    <th key={key} className={cx('font-medium py-2.5 whitespace-nowrap', key === 'hostname' ? 'px-4' : 'px-3')} aria-sort={sort.key === key ? (sort.dir === 'asc' ? 'ascending' : 'descending') : 'none'}>
      <button type="button" onClick={() => sortBy(key)} className="inline-flex items-center gap-1 hover:text-ink">
        {label}{sort.key === key && <Icon name={sort.dir === 'asc' ? 'chevdown' : 'chevright'} size={11} className={sort.dir === 'asc' ? '' : '-rotate-90'} />}
      </button>
    </th>
  );
  const scan = async (id) => { try { await api.scanDevicePatches(id, { refresh_metadata: refreshMetadata }); toast.info(t('dpatch.scanRequested'), t('patches.scanRequestedMsg')); window.dataBus.emit('patches'); } catch (e) { toast.error(t('patches.scanFailed'), e.message); } };
  const scanAll = async () => {
    setDispatching(true);
    try {
      const result = await api.scanFleetPatches(rows.map((r) => r.agent_id), { refresh_metadata: refreshMetadata });
      const message = t('pscan.outcomes', { dispatched: result.dispatched || 0, busy: result.busy || 0, offline: result.offline || 0, failed: result.failed || 0 });
      if (result.dispatched > 0) toast.info(message); else toast.error(t('patches.scanFailed'), message);
      window.dataBus.emit('patches');
    } catch (e) { toast.error(t('patches.scanFailed'), e.message); }
    finally { setDispatching(false); }
  };
  const install = async (r) => { try { await api.installDevicePatches(r.agent_id, []); toast.info(t('dpatch.installing'), t('patches.installingOn', { host: r.hostname })); window.dataBus.emit('patches'); } catch (e) { toast.error(t('patches.installFailed'), e.message); } };
  // A reboot takes the machine away from whoever is using it, so it is asked
  // for, not fired on the first click.
  const [rebootRow, setRebootRow] = useState(null);
  const reboot = async (r) => { try { await api.rebootDevice(r.agent_id); toast.info(t('reboot.requested'), t('reboot.requestedOn', { host: r.hostname })); window.dataBus.emit('patches'); } catch (e) { toast.error(t('reboot.failed'), e.message); } };
  return (<>
    <Card className="overflow-hidden">
      <div className="px-4 py-2 text-[12px] text-muted border-b border-line">{t('pscan.scope')}</div>
      <div className="flex flex-wrap items-center gap-2 px-4 py-2 border-b border-line">
        <div className="relative flex-1 max-w-xs">
          <Icon name="search" size={14} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint" />
          <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t('patches.filterDevices')} className="pl-9 h-8" />
        </div>
        <div className="flex-1" />
        <Button size="sm" variant="ghost" icon={allDetails ? 'chevdown' : 'chevright'} aria-pressed={allDetails} onClick={toggleAll}>{t(allDetails ? 'pscan.details.collapseAll' : 'pscan.details.expandAll')}</Button>
        <window.FleetTree.Choice tree={tree} />
        {can('patches.manage') && <label className="text-[12px] text-muted flex items-center gap-1.5"><input type="checkbox" checked={refreshMetadata} onChange={(e) => setRefreshMetadata(e.target.checked)} />{t('pscan.refresh')}</label>}
        {can('patches.manage') && <Button disabled={dispatching || !rows.length} size="sm" variant="secondary" icon="refresh" onClick={scanAll}>{t('patches.scanAll')}</Button>}
        <Button disabled={downloading || q.loading || !(q.data?.rows || []).length} size="sm" variant="secondary" icon="download" title={t('patches.downloadReportHint')} onClick={downloadReport}>{t('patches.downloadReport')}</Button>
      </div>
      {q.loading ? <div className="p-4 space-y-2">{Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-7 w-full" />)}</div>
        : !rows.length ? <EmptyState icon="shield" title={t('patches.noDevices')} msg={t('patches.noDevicesMsg')} />
          : (<>
            <div className="overflow-auto scroll-area max-h-[calc(100vh-260px)]">
              <table className="w-full text-[12.5px] border-collapse whitespace-nowrap">
                <thead className="sticky top-0 z-10 bg-card [&_th]:shadow-[inset_0_-1px_0_var(--line)] text-left text-faint">
                  <tr>
                    {sortTh('hostname', t('patches.col.host'))}
                    {sortTh('description', t('common.description'))}
                    {sortTh('os', t('devices.col.os'))}
                    {sortTh('status', t('patches.col.status'))}
                    {sortTh('missing_total', t('patches.col.missing'))}
                    {sortTh('missing_security', t('patches.col.security'))}
                    {sortTh('approved', t('patches.col.approved'))}
                    {sortTh('failed', t('patches.col.failed'))}
                    {sortTh('reboot_pending', t('patches.col.reboot'))}
                    {sortTh('last_scan', t('patches.col.lastScan'))}
                    <th />
                  </tr>
                </thead>
                <tbody>
                  {entries.map((entry) => {
                    if (entry.kind !== 'agent') return <window.FleetTree.GroupRow key={entry.key} node={entry} colSpan={11} onToggle={tree.toggle} />;
                    const r = entry.row;
                    return <tr key={entry.key} data-agent-id={r.agent_id} className="border-b border-line hover:bg-elevated/50">
                      <td className={cx('py-2 text-ink font-medium whitespace-nowrap', tree.mode === 'tree' ? (entry.depth === 3 ? 'ps-16 pe-4' : 'ps-12 pe-4') : 'px-4')}>
                        {canOpenDevice
                          ? <button type="button" data-open-device={r.agent_id} title={t('site.openDevice')} onClick={() => setOpenDevice(r.agent_id)}
                              className="text-left hover:text-brandhi hover:underline focus-visible:underline underline-offset-2">{r.hostname}</button>
                          : r.hostname}
                      </td>
                      <td className="px-3 py-2 truncate max-w-[220px]" title={r.description || undefined}>{r.description?.trim() ? <span className="text-ink">{r.description}</span> : <span className="text-faint">—</span>}</td>
                      <td className="px-3 py-2"><span className="inline-flex items-center gap-1.5 max-w-[170px]" title={r.os || undefined}><OsIcon os={r.os} className="shrink-0" /><span className="truncate min-w-0">{window.osLabel(r.os)}</span></span></td>
                      <td className="px-3 py-2"><ComplianceBadge s={r.status} /></td>
                      <td className="px-3 py-2 tabular">{r.missing_total}</td>
                      <td className={cx('px-3 py-2 tabular', r.missing_security > 0 && 'text-bad font-semibold')}>{r.missing_security}</td>
                      <td className={cx('px-3 py-2 tabular', r.approved > 0 && 'text-ok font-semibold')}>{r.approved || '—'}</td>
                      <td className={cx('px-3 py-2 tabular', r.failed > 0 && 'text-bad')}>{r.failed}</td>
                      <td className="px-3 py-2"><window.RebootStatusBadge device={r} /></td>
                      <td className="px-3 py-2 text-faint whitespace-nowrap"><PatchScanSummary state={r.scan_state} lastScan={r.last_scan} compact expanded={rowOpen(r.agent_id)} onToggle={() => toggleRow(r.agent_id)} /></td>
                      <td className="px-3 py-2 text-right whitespace-nowrap">{can('patches.manage') && (
                        <span className="inline-flex gap-1.5 justify-end">
                          <Button size="sm" variant="ghost" icon="refresh" aria-label={t('dpatch.scan')} title={t('dpatch.scan')} disabled={r.scan_state?.status === 'pending'} onClick={() => scan(r.agent_id)} />
                          <Button size="sm" variant="primary" icon="download" disabled={!r.approved} title={r.approved ? '' : t('patches.approveFirst')} onClick={() => install(r)}>{r.approved ? t('patches.installN', { n: r.approved }) : t('patches.install')}</Button>
                          {r.reboot_pending && <Button size="sm" variant="secondary" icon="refresh" onClick={() => setRebootRow(r)}>{t('reboot.button')}</Button>}
                        </span>
                      )}</td>
                    </tr>
                  })}
                </tbody>
              </table>
            </div>
            <PatchPager name="compliance" pageSize={pageSize} onPageSize={changePageSize} info={paged} onPage={setPage} />
          </>)}
      <ConfirmDialog open={!!rebootRow} onClose={() => setRebootRow(null)} danger
        title={t('reboot.title', { host: rebootRow?.hostname || '' })} body={t('reboot.body')}
        confirmLabel={t('reboot.confirm')} onConfirm={() => reboot(rebootRow)} />
    </Card>
    {/* Beside the Card, as Clients & Sites mounts its device panel. */}
    {canOpenDevice && openDevice && <PatchDevicePanel id={openDevice} onClose={() => setOpenDevice(null)} navigate={navigate} />}
  </>);
}

const CATALOG_PAGE_SIZE_KEY = 'rmm-patch-catalog-page-size';
// The Catalog's operating-system filter offers the same families as Devices.
const CATALOG_OS_FAMILIES = ['Windows', 'macOS', 'Linux'];
function CatalogTab() {
  const { can } = useAuth();
  const toast = useToast();
  const q = useQuery(['catalog'], () => api.patchCatalog(), { invalidateOn: ['patches'] });
  const [search, setSearch] = useState('');
  const [list, setList] = useState('all');
  const [osFamily, setOsFamily] = useState('all');
  const [pageSize, setPageSize] = useState(() => readPageSize(CATALOG_PAGE_SIZE_KEY));
  const [page, setPage] = useState(0);
  const all = q.data?.patches || [];
  const inList = (p) => (PATCH_LISTS[list] || PATCH_LISTS.all)(p);
  // The list counts follow the chosen system, so they add up to what it shows.
  const inOs = (p) => osFamily === 'all' || window.osFamily(p.os) === osFamily;
  const rows = all.filter((p) => inOs(p) && inList(p) && (!search || (p.title || '').toLowerCase().includes(search.toLowerCase()) || (p.identifier || '').toLowerCase().includes(search.toLowerCase())));
  const chooseList = (key) => { setList(key); setPage(0); };
  const chooseOs = (value) => { setOsFamily(CATALOG_OS_FAMILIES.includes(value) ? value : 'all'); setPage(0); };
  const changeSearch = (value) => { setSearch(value); setPage(0); };
  const changePageSize = (n) => { setPageSize(savePageSize(CATALOG_PAGE_SIZE_KEY, n)); setPage(0); };
  // An approval can move rows out of the list on screen; the page then shrinks
  // to the last one that still exists rather than showing an empty table.
  const pageCount = Math.max(1, Math.ceil(rows.length / pageSize));
  const current = Math.min(page, pageCount - 1);
  const pageRows = rows.slice(current * pageSize, (current + 1) * pageSize);
  const firstShown = rows.length ? current * pageSize + 1 : 0;
  const lastShown = Math.min(rows.length, (current + 1) * pageSize);
  const decide = async (p, decision) => {
    try { await api.approvePatch(p.id, { scope_type: '', scope_id: '', decision }); toast.success(decision === 'approve' ? t('patches.approved') : t('patches.declined'), decision === 'approve' ? t('patches.approvedHint') : undefined); window.dataBus.emit('patches'); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  return (
    <Card className="overflow-hidden">
      <div className="flex items-start gap-2.5 px-4 py-2.5 border-b border-line bg-brandsoft/40 text-[12px] text-muted">
        <Icon name="info" size={14} className="text-brandhi mt-0.5 shrink-0" />
        <span>{t('patches.catalogInfo')}</span>
      </div>
      <div className="flex flex-wrap items-center gap-2 px-4 py-2 border-b border-line">
        <div className="relative flex-1 min-w-[200px] max-w-xs">
          <Icon name="search" size={14} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint" />
          <Input value={search} onChange={(e) => changeSearch(e.target.value)} placeholder={t('patches.filterPatches')} className="pl-9 h-8" />
        </div>
        <Select aria-label={t('devices.col.os')} data-filter="os" value={osFamily} onChange={(e) => chooseOs(e.target.value)} className="h-8 w-auto min-w-[120px] text-[12px]">
          <option value="all">{t('devices.filter.allOs')}</option>
          {CATALOG_OS_FAMILIES.map((family) => <option key={family} value={family}>{family}</option>)}
        </Select>
        <div className="flex flex-wrap gap-1.5" role="group" aria-label={t('patches.listLabel')}>
          {Object.keys(PATCH_LISTS).map((key) => (
            <button key={key} type="button" aria-pressed={list === key} onClick={() => chooseList(key)}
              className={cx('h-8 px-2.5 rounded-lg border text-[12px] transition inline-flex items-center gap-1.5', list === key ? 'border-brand bg-brandsoft text-ink' : 'border-line2 text-muted hover:text-ink')}>
              {t('patches.list.' + key)}<span className="tabular text-faint">{all.filter((p) => inOs(p) && PATCH_LISTS[key](p)).length}</span>
            </button>
          ))}
        </div>
      </div>
      {q.loading ? <div className="p-4 space-y-2">{Array.from({ length: 6 }).map((_, i) => <Skeleton key={i} className="h-7 w-full" />)}</div>
        : !all.length ? <EmptyState icon="shield" title={t('patches.none')} msg={t('patches.noneMsg')} />
          : !rows.length ? <EmptyState icon="shield" title={t('patches.noneInList')} />
          : (<>
            <div className="overflow-auto scroll-area max-h-[calc(100vh-260px)]">
              <table className="w-full text-[12.5px] border-collapse">
                <thead className="sticky top-0 z-10 bg-card [&_th]:shadow-[inset_0_-1px_0_var(--line)] text-left text-faint">
                  <tr>{[t('patches.col.class'), t('patches.col.title'), t('devices.col.os'), 'KB', t('patches.col.devices'), t('patches.col.approval'), t('patches.col.reboot'), ''].map((h, i) => <th key={i} className="font-medium px-4 py-2.5 whitespace-nowrap">{h}</th>)}</tr>
                </thead>
                <tbody>
                  {pageRows.map((p) => (
                    <tr key={p.id} className="border-b border-line hover:bg-white/[0.02] [.light_&]:hover:bg-elevated">
                      <td className="px-4 py-2"><ClassBadge c={p.classification} /></td>
                      <td className="px-4 py-2 text-ink max-w-[420px] truncate" title={p.title}>{p.title || p.identifier}</td>
                      <td className="px-4 py-2"><OsIcon os={p.os} /></td>
                      <td className="px-4 py-2 mono text-muted">{p.kb || '—'}</td>
                      <td className="px-4 py-2 tabular">{devicesWithPatch(p)}</td>
                      <td className="px-4 py-2">
                        <ApprovalBadge a={p.approval} />
                        <div className={cx('text-[11px] mt-1 whitespace-nowrap', n0(p.failed_count) > 0 ? 'text-bad' : 'text-faint')}>{approvalBreakdown(p)}</div>
                      </td>
                      <td className="px-4 py-2">{p.reboot_required ? <Icon name="refresh" size={13} className="text-warn" /> : <span className="text-faint">—</span>}</td>
                      <td className="px-4 py-2 text-right">
                        {can('patches.manage') && (
                          <span className="inline-flex gap-1.5 items-center justify-end">
                            {/* Approving again is also how a failed install is retried. */}
                            {p.approval !== 'approved'
                              ? <Button size="sm" variant="success" icon="approve" onClick={() => decide(p, 'approve')}>{t('action.approve')}</Button>
                              : n0(p.failed_count) > 0 && <Button size="sm" variant="secondary" icon="refresh" title={t('patches.retryHint')} onClick={() => decide(p, 'approve')}>{t('patches.retry')}</Button>}
                            {p.approval !== 'declined' && <Button size="sm" variant="ghost" icon="reject" title={p.approval === 'approved' ? t('patches.revoke') : t('patches.decline')} onClick={() => decide(p, 'decline')}>{t('patches.decline')}</Button>}
                          </span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <PatchPager name="catalog" pageSize={pageSize} onPageSize={changePageSize} info={{ total: rows.length, first: firstShown, last: lastShown, current, pageCount }} onPage={setPage} />
          </>)}
    </Card>
  );
}

const PATCH_POLICIES_PAGE_SIZE_KEY = 'rmm-patch-policies-page-size';
function PoliciesTab() {
  const { can } = useAuth();
  const toast = useToast();
  const q = useQuery(['patch-pol'], () => api.listPatchPolicies(), { invalidateOn: ['patch-pol'] });
  const [search, setSearch] = useState('');
  const [pageSize, setPageSize] = useState(() => readPageSize(PATCH_POLICIES_PAGE_SIZE_KEY));
  const [page, setPage] = useState(0);
  const [editing, setEditing] = useState(null);
  const [activating, setActivating] = useState(null);
  const [deleting, setDeleting] = useState(null);
  const pols = q.data?.policies || [];
  const needle = search.trim().toLowerCase();
  const filtered = !needle ? pols : pols.filter((p) => [
    p.name, p.reboot, p.timezone, p.proposed_by,
    ...asList(p.auto_approve), ...asList(p.exclusions),
  ].some((v) => String(v || '').toLowerCase().includes(needle)));
  const changeSearch = (value) => { setSearch(value); setPage(0); };
  const changePageSize = (n) => { setPageSize(savePageSize(PATCH_POLICIES_PAGE_SIZE_KEY, n)); setPage(0); };
  const pageCount = Math.max(1, Math.ceil(filtered.length / pageSize));
  const current = Math.min(page, pageCount - 1);
  const pageRows = filtered.slice(current * pageSize, (current + 1) * pageSize);
  const firstShown = filtered.length ? current * pageSize + 1 : 0;
  const lastShown = Math.min(filtered.length, (current + 1) * pageSize);
  const del = async (p) => { try { await api.deletePatchPolicy(p.id); window.dataBus.emit('patch-pol'); toast.info(t('patchpol.deleted')); } catch (e) { toast.error(t('common.failed'), e.message); } };
  return (
    <div className="space-y-3">
      <window.EditProposalsPanel kind="patch_policy" />
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative flex-1 min-w-[200px] max-w-xs">
          <Icon name="search" size={14} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint" />
          <Input value={search} onChange={(e) => changeSearch(e.target.value)} placeholder={t('patchpol.search')} className="pl-9 h-8" />
        </div>
        {search && <Button size="sm" variant="ghost" onClick={() => changeSearch('')}>{t('action.clear')}</Button>}
        <div className="flex-1" />
        {can('patches.policies.manage') && <Button variant="primary" icon="plus" onClick={() => setEditing({})}>{t('patchpol.new')}</Button>}
      </div>
      {q.error && pols.length > 0 && (
        <div role="alert" className="rounded-xl border border-bad/30 bg-badsoft px-4 py-3 text-[12.5px] text-bad flex items-center justify-between gap-3">
          <div><div className="font-medium">{t('dmon.loadFailed')}</div>{q.error.message && <div className="text-[12px] opacity-90">{q.error.message}</div>}</div>
          <Button size="sm" variant="ghost" onClick={q.refetch}>{t('action.retry')}</Button>
        </div>
      )}
      {q.loading ? <Card className="p-4"><Skeleton className="h-16 w-full" /></Card>
        : q.error && !pols.length ? <Card><EmptyState icon="alert" title={t('dmon.loadFailed')} msg={q.error.message} action={<Button variant="secondary" icon="refresh" onClick={q.refetch}>{t('action.retry')}</Button>} /></Card>
        : !pols.length ? <Card><EmptyState icon="policy" title={t('patchpol.empty')} msg={t('patchpol.emptyMsg')} /></Card>
          : !filtered.length ? <Card><EmptyState icon="search" title={t('ui.noMatches')} msg={t('patchpol.noMatch')} /></Card>
          : (<>
            {pageRows.map((p) => (
            <Card key={p.id} className="p-4">
              <div className="flex items-start gap-3">
                <div className="flex-1 min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="text-[14px] font-semibold text-ink">{p.name}</span>
                    {!p.enabled && <span className="text-[10.5px] uppercase text-faint border border-line2 rounded-sm px-1.5 py-0.5">{t('patchpol.disabled')}</span>}
                    {p.pending && <ProposalBadge />}
                  </div>
                  {p.pending && <div className="text-[12px] text-warn mt-1">{t('patchpol.pendingHint', { who: p.proposed_by })}</div>}
                  <div className="text-[12px] text-muted mt-1.5 flex flex-wrap gap-x-4 gap-y-1">
                    <span>{t('patchpol.autoApprove', { classes: asList(p.auto_approve).length ? asList(p.auto_approve).map((c) => tEnum('patch.class', c)).join(', ') : '—' })} {asList(p.auto_approve).length && p.auto_approve_age_days ? t('patchpol.afterDays', { n: p.auto_approve_age_days }) : ''}</span>
                    <span>{t('patchpol.window', { days: asList(p.window_days).length ? asList(p.window_days).map((d) => weekdayShort(Number(d))).join(', ') : t('patchpol.anyDay'), start: minuteToHHMM(p.window_start_min), end: minuteToHHMM(p.window_end_min) + ' ' + scheduleZone(p.timezone) })}</span>
                    <span>{t('patchpol.reboot', { mode: p.reboot ? tEnum('patchpol.reboot', p.reboot) : '—' })}</span>
                    {asList(p.exclusions).length ? <span>{t('patchpol.excludes', { list: asList(p.exclusions).join(', ') })}</span> : null}
                  </div>
                </div>
                {can('patches.policies.manage') && (
                  <div className="flex gap-1.5 shrink-0">
                    {!p.enabled && <Button size="sm" variant="primary" icon="check" onClick={() => setActivating(p)}>{t('patchpol.activate')}</Button>}
                    <Button size="sm" variant="ghost" icon="edit" onClick={() => setEditing(p)}>{t('action.edit')}</Button>
                    <Button size="sm" variant="ghost" icon="trash" title={t('action.delete')} onClick={() => setDeleting(p)} />
                  </div>
                )}
              </div>
            </Card>
            ))}
            {(filtered.length > PATCH_PAGE_SIZES[0] || pageCount > 1 || current > 0) && (
              <Card className="overflow-hidden">
                <PatchPager name="patch-policies" pageSize={pageSize} onPageSize={changePageSize} info={{ total: filtered.length, first: firstShown, last: lastShown, current, pageCount }} onPage={setPage} />
              </Card>
            )}
          </>)}
      {editing && <PolicyModal policy={editing} onClose={() => setEditing(null)} />}
      {activating && <PatchPolicyActivation policy={activating} onClose={() => setActivating(null)} />}
      <ConfirmDialog open={!!deleting} onClose={() => setDeleting(null)} onConfirm={() => del(deleting)} danger
        title={t('patchpol.deleteTitle')} body={t('patchpol.deleteBody', { name: deleting?.name })} confirmLabel={t('action.delete')} />
    </div>
  );
}

// PatchPolicyActivation switches a patch policy on after the person read what
// it will approve, install and reboot, and where. Sealed like a policy review:
// a change after it was opened makes the server refuse and the review reload.
function PatchPolicyActivation({ policy, onClose }) {
  const { can } = useAuth();
  const toast = useToast();
  const clientsQ = useQuery(['clients'], () => can('clients.view') ? api.listClients() : Promise.resolve({ clients: [] }), { invalidateOn: ['org'] });
  const sitesQ = useQuery(['sites'], () => can('clients.view') ? api.listSites() : Promise.resolve({ sites: [] }), { invalidateOn: ['org'] });
  const devMap = useDeviceMap();
  const [review, setReview] = useState(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const load = async () => {
    try { setReview(await api.reviewPatchPolicy(policy.id)); }
    catch (e) { setError(e.message); }
  };
  useEffect(() => { load(); }, [policy.id]);
  const activate = async () => {
    if (!review) return;
    setBusy(true); setError('');
    try {
      await api.activatePatchPolicy(policy.id, review.fingerprint);
      window.dataBus.emit('patch-pol'); toast.success(t('patchpol.activated'), policy.name); onClose();
    } catch (e) {
      if (e.status === 409) { setError(t('review.stale')); await load(); }
      else setError(e.message);
    } finally { setBusy(false); }
  };
  const clients = clientsQ.data?.clients || [], sites = sitesQ.data?.sites || [];
  const scopeLabel = (a) => {
    if (a.scope_type === 'global') return t('pol.globalName');
    if (a.scope_type === 'client') return t('patchpol.clientScope', { name: clients.find((c) => c.id === a.scope_id)?.name || a.scope_id });
    if (a.scope_type === 'site') return t('patchpol.siteScope', { name: sites.find((x) => x.id === a.scope_id)?.name || a.scope_id });
    return devMap[a.scope_id]?.hostname || a.scope_id;
  };
  const p = review?.policy || policy;
  const classes = asList(p.auto_approve);
  return (
    <ReviewModal open onClose={onClose} busy={busy} error={error} onConfirm={activate}
      title={t('patchpol.activateTitle', { name: policy.name })} intro={t('patchpol.activateIntro')} confirmLabel={t('patchpol.activate')}>
      {!review ? <Skeleton className="h-24 w-full" /> : (
        <>
          <ReviewSection title={t('pol.reviewScopes')}>
            {review.assignments.length
              ? <ul className="space-y-1">{review.assignments.map((a) => <li key={a.id} className="text-[12.5px] text-ink flex flex-wrap items-center gap-1.5">{scopeLabel(a)}<TargetChips os={a.os} role={a.role} /></li>)}</ul>
              : <p className="text-[12.5px] text-warn">{t('pol.reviewNoScopes')}</p>}
          </ReviewSection>
          {(review.exclusions || []).length > 0 && (
            <ReviewSection title={t('pol.reviewExclusions')}>
              <p className="text-[12.5px] text-ink">{review.exclusions.map((e) => e.hostname || e.agent_id).join(', ')}</p>
            </ReviewSection>
          )}
          <ReviewSection title={t('patchpol.reviewSettings')}>
            {p.proposed_by && <ReviewRow label={t('review.proposedByLabel')}>{p.proposed_by}</ReviewRow>}
            <ReviewRow label={t('patchpol.autoClasses')}>{classes.length ? classes.map((c) => tEnum('patch.class', c)).join(', ') + ' ' + t('patchpol.afterDays', { n: p.auto_approve_age_days }) : '—'}</ReviewRow>
            <ReviewRow label={t('patchpol.windowDays')}>{asList(p.window_days).length ? asList(p.window_days).map((d) => weekdayShort(Number(d))).join(', ') : t('patchpol.anyDay')}</ReviewRow>
            <ReviewRow label={t('patchpol.windowStart')}>{minuteToHHMM(p.window_start_min)} – {minuteToHHMM(p.window_end_min)} ({p.timezone || 'UTC'})</ReviewRow>
            <ReviewRow label={t('patchpol.rebootLabel')}>{tEnum('patchpol.reboot', p.reboot)}</ReviewRow>
            <ReviewRow label={t('patchpol.exclusions')}>{asList(p.exclusions).length ? asList(p.exclusions).join(', ') : '—'}</ReviewRow>
          </ReviewSection>
        </>
      )}
    </ReviewModal>
  );
}

function PolicyModal({ policy, onClose }) {
  const toast = useToast();
  const isNew = !policy.id;
  const [name, setName] = useState(policy.name || '');
  const [enabled, setEnabled] = useState(policy.enabled !== false);
  const [auto, setAuto] = useState(policy.auto_approve || []);
  const [age, setAge] = useState(policy.auto_approve_age_days ?? 7);
  const [excl, setExcl] = useState((policy.exclusions || []).join(', '));
  const [days, setDays] = useState(policy.window_days || []);
  const [start, setStart] = useState(minuteToHHMM(policy.window_start_min ?? 0));
  const [end, setEnd] = useState(minuteToHHMM(policy.window_end_min ?? 1439));
  const [reboot, setReboot] = useState(policy.reboot || 'if_required');
  // A new policy's window starts in this browser's zone; an existing one keeps
  // its own, and one from before zones existed shows as the UTC it opens in.
  const [timezone, setTimezone] = useState(isNew ? browserTimezone() : scheduleZone(policy.timezone));
  const [busy, setBusy] = useState(false);
  const toMin = (hhmm) => { const [h, m] = (hhmm || '0:0').split(':').map(Number); return (h || 0) * 60 + (m || 0); };
  const toggle = (arr, v, set) => set(arr.includes(v) ? arr.filter((x) => x !== v) : [...arr, v]);
  const save = async () => {
    setBusy(true);
    const body = {
      name, enabled, auto_approve: auto, auto_approve_age_days: Number(age),
      exclusions: excl.split(',').map((s) => s.trim()).filter(Boolean),
      window_days: days, window_start_min: toMin(start), window_end_min: toMin(end), timezone, reboot,
    };
    try {
      if (isNew) await api.createPatchPolicy(body); else await api.updatePatchPolicy(policy.id, body);
      window.dataBus.emit('patch-pol'); toast.success(t('patchpol.saved')); onClose();
    } catch (e) { toast.error(t('patchpol.saveFailed'), e.message); } finally { setBusy(false); }
  };
  return (
    <Modal open onClose={onClose} width="max-w-2xl">
      <div className="p-5 space-y-4 max-h-[85vh] overflow-auto scroll-area">
        <div className="text-[15px] font-semibold text-ink">{isNew ? t('patchpol.newTitle') : t('patchpol.editTitle')}</div>
        <Field label={t('patchpol.name')}><Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('patchpol.namePlaceholder')} autoFocus /></Field>
        {policy.pending
          ? <p role="note" className="text-[12.5px] text-warn">{t('patchpol.pendingHint', { who: policy.proposed_by })}</p>
          : <label className="flex items-center gap-2 text-[13px] text-ink"><Toggle checked={enabled} onChange={setEnabled} />{t('patchpol.enabled')}</label>}

        <Field label={t('patchpol.autoClasses')} hint={t('patchpol.autoClassesHint')}>
          <div className="flex flex-wrap gap-1.5">
            {PATCH_CLASSES.map((c) => (
              <button key={c} type="button" onClick={() => toggle(auto, c, setAuto)}
                className={cx('px-2.5 py-1 rounded-lg border text-[12px] capitalize transition', auto.includes(c) ? 'border-brand bg-brandsoft text-ink' : 'border-line2 text-muted hover:text-ink')}>{tEnum('patch.class', c)}</button>
            ))}
          </div>
        </Field>
        <Field label={t('patchpol.afterDaysLabel')}><Input type="number" min="0" value={age} onChange={(e) => setAge(e.target.value)} className="w-32" /></Field>

        <Field label={t('patchpol.windowDays')} hint={t('patchpol.windowDaysHint')}>
          <div className="flex flex-wrap gap-1.5">
            {WEEKDAY_INDEXES.map((i) => (
              <button key={i} type="button" onClick={() => toggle(days, i, setDays)}
                className={cx('px-2.5 py-1 rounded-lg border text-[12px] transition', days.includes(i) ? 'border-brand bg-brandsoft text-ink' : 'border-line2 text-muted hover:text-ink')}>{weekdayShort(i)}</button>
            ))}
          </div>
        </Field>
        <div className="flex gap-3">
          <Field label={t('patchpol.windowStart')} className="flex-1"><Input type="time" value={start} onChange={(e) => setStart(e.target.value)} /></Field>
          <Field label={t('patchpol.windowEnd')} className="flex-1"><Input type="time" value={end} onChange={(e) => setEnd(e.target.value)} /></Field>
          <Field label={t('patchpol.rebootLabel')} className="flex-1"><Select value={reboot} onChange={(e) => setReboot(e.target.value)}>
            <option value="never">{t('patchpol.reboot.never')}</option><option value="if_required">{t('patchpol.reboot.if_required')}</option><option value="always">{t('patchpol.reboot.always')}</option>
          </Select></Field>
        </div>
        <Field label={t('schedule.timezone')} hint={t('schedule.windowTimezoneHint')}><TimezoneSelect value={timezone} onChange={setTimezone} /></Field>
        <Field label={t('patchpol.exclusions')} hint={t('patchpol.exclusionsHint')}><Input value={excl} onChange={(e) => setExcl(e.target.value)} placeholder="KB5001234, optional" /></Field>{/* i18n-ignore: example of the values the server accepts */}

        {!isNew && <PolicyAssignments policyId={policy.id} />}

        <div className="flex justify-end gap-2 pt-2">
          <Button variant="ghost" onClick={onClose}>{t('action.cancel')}</Button>
          <Button variant="primary" loading={busy} disabled={!name.trim()} onClick={save}>{t('patchpol.save')}</Button>
        </div>
      </div>
    </Modal>
  );
}

function PolicyAssignments({ policyId }) {
  const { can } = useAuth();
  const toast = useToast();
  const q = useQuery(['patch-assign', policyId], () => api.listPatchAssignments(policyId), { invalidateOn: ['patch-assign'] });
  const clientsQ = useQuery(['clients'], () => can('clients.view') ? api.listClients() : Promise.resolve({ clients: [] }), { invalidateOn: ['org'] });
  const sitesQ = useQuery(['sites'], () => can('clients.view') ? api.listSites() : Promise.resolve({ sites: [] }), { invalidateOn: ['org'] });
  const [val, setVal] = useState('');
  const [os, setOs] = useState('');
  const [role, setRole] = useState('');
  const [excluded, setExcluded] = useState('');
  const devMap = useDeviceMap();
  const exclQ = useQuery(['patch-excl', policyId], () => api.listPatchPolicyExclusions(policyId), { invalidateOn: ['patch-assign'] });
  const exclusions = exclQ.data?.exclusions || [];
  const clients = clientsQ.data?.clients || [], sites = sitesQ.data?.sites || [];
  const assigns = q.data?.assignments || [];
  const label = (a) => {
    if (a.scope_type === 'global') return t('pol.globalName');
    if (a.scope_type === 'client') return t('patchpol.clientScope', { name: clients.find((c) => c.id === a.scope_id)?.name || a.scope_id });
    if (a.scope_type === 'site') return t('patchpol.siteScope', { name: sites.find((s) => s.id === a.scope_id)?.name || a.scope_id });
    if (a.scope_type === 'agent') return devMap[a.scope_id]?.hostname || a.scope_id;
    return a.scope_type + ': ' + a.scope_id;
  };
  // Searchable pickers: a fleet can have hundreds of clients, sites and devices.
  const scopeOptions = [
    { value: 'global:', label: t('pol.globalOption'), group: t('pol.group.global') },
    ...clients.map((c) => ({ value: 'client:' + c.id, label: c.name, group: t('patchpol.clients') })),
    ...sites.map((s) => ({ value: 'site:' + s.id, label: s.name, group: t('patchpol.sites') })),
    ...Object.values(devMap).map((d) => ({ value: 'agent:' + d.id, label: d.hostname, group: t('pol.group.agents') })),
  ];
  const excludable = Object.values(devMap).filter((d) => !exclusions.some((e) => e.agent_id === d.id))
    .map((d) => ({ value: d.id, label: d.hostname, group: t('pol.group.agents') }));
  const add = async () => {
    if (!val) return; const [scope_type, scope_id] = val.split(':');
    try { await api.addPatchAssignment(policyId, { scope_type, scope_id: scope_id || '', os, role }); setVal(''); setOs(''); setRole(''); window.dataBus.emit('patch-assign'); } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const exclude = async () => {
    if (!excluded) return;
    try { await api.addPatchPolicyExclusion(policyId, excluded); setExcluded(''); window.dataBus.emit('patch-assign'); } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const include = async (agentId) => {
    try { await api.removePatchPolicyExclusion(policyId, agentId); window.dataBus.emit('patch-assign'); } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const remove = async (a) => { try { await api.deletePatchAssignment(a.id); window.dataBus.emit('patch-assign'); } catch (e) { toast.error(t('common.failed'), e.message); } };
  return (
    <Field label={t('patchpol.assignedTo')} hint={t('patchpol.assignedHint')}>
      <div className="space-y-1.5">
        {assigns.map((a) => (
          <div key={a.id} className="flex items-center gap-2 text-[12.5px] bg-elevated/50 rounded-lg px-2.5 py-1.5">
            <Icon name="building" size={13} className="text-faint" /><span className="flex-1 text-ink flex flex-wrap items-center gap-1.5">{label(a)}<TargetChips os={a.os} role={a.role} /></span>
            <button onClick={() => remove(a)} className="text-faint hover:text-bad"><Icon name="close" size={14} /></button>
          </div>
        ))}
        <div className="flex flex-wrap gap-2">
          <Combobox value={val} onChange={setVal} className="flex-1 min-w-[200px]" placeholder={t('patchpol.addAssignment')} options={scopeOptions} />
          <TargetSelects os={os} role={role} onOs={setOs} onRole={setRole} />
          <Button variant="secondary" onClick={add} disabled={!val}>{t('action.add')}</Button>
        </div>
        <div className="pt-2 text-[12px] text-muted">{t('pol.exclusionsInfo')}</div>
        {exclusions.map((e) => (
          <div key={e.agent_id} className="flex items-center gap-2 text-[12.5px] bg-elevated/50 rounded-lg px-2.5 py-1.5">
            <Icon name="close" size={13} className="text-faint" /><span className="flex-1 text-ink">{e.hostname || devMap[e.agent_id]?.hostname || e.agent_id}</span>
            <button onClick={() => include(e.agent_id)} aria-label={t('pol.includeBack')} className="text-faint hover:text-ink"><Icon name="close" size={14} /></button>
          </div>
        ))}
        <div className="flex gap-2">
          <Combobox value={excluded} onChange={setExcluded} className="flex-1" placeholder={t('pol.addExclusion')} options={excludable} />
          <Button variant="secondary" onClick={exclude} disabled={!excluded}>{t('pol.exclude')}</Button>
        </div>
      </div>
    </Field>
  );
}

window.PatchesScreen = PatchesScreen;
window.ClassBadge = ClassBadge;
window.ComplianceBadge = ComplianceBadge;
