/* screens-devices.jsx — Devices list + Device detail drawer */

// Who is on an endpoint right now. Simultaneous sessions stay allowed — one
// technician watching while another works is a legitimate hand-off — so this
// only ever announces; it never blocks. Two people each believing they are
// alone is the failure worth preventing.
function useRemotePresence() {
  const { can } = useAuth();
  const q = useQuery(['remote-presence'], () => (can('devices.view') ? api.listRemotePresence() : Promise.resolve({ viewers: [] })), { poll: 10000 });
  const byAgent = {};
  // The name comes resolved from the server. Looking it up here would have made
  // the banner depend on permission to list users, which most technicians do
  // not have — and the banner then read as a raw user id.
  (q.data?.viewers || []).forEach((v) => {
    // A guest is named as one, with the technician supervising them: an
    // outsider on the screen must not read as a colleague.
    const name = v.guest ? t('presence.guest', { name: v.user_name, sponsor: v.sponsor_name || t('presence.someone') }) : (v.user_name || v.user || t('presence.someone'));
    (byAgent[v.agent_id] = byAgent[v.agent_id] || []).push({ ...v, name });
  });
  return byAgent;
}

const PRESENCE_KINDS = ['native', 'files', 'terminal'];

function presenceSummary(viewers) {
  if (!viewers || !viewers.length) return '';
  const who = viewers.map((v) => v.name + ' (' + (PRESENCE_KINDS.includes(v.kind) ? t('presence.kind.' + v.kind) : v.kind) + ')');
  return t(who.length === 1 ? 'presence.one' : 'presence.many', { who: formatList(who) });
}

// The Devices grid's optional columns (shown or hidden per viewer) and the
// localStorage key that remembers the choice.
const DEVICE_COLUMNS_KEY = 'rmm-devices-hidden-columns';
const DEVICE_OPTIONAL_COLUMNS = ['description', 'os', 'user', 'reboot', 'client', 'site', 'department', 'tags', 'last_boot'];
const DEVICE_COLUMN_LABELS = { description: 'common.description', os: 'devices.col.os', user: 'devices.col.user', reboot: 'reboot.col', client: 'devices.col.client', site: 'devices.col.site', department: 'devices.col.department', tags: 'devices.col.tags', last_boot: 'devices.col.lastBoot' };
// Columns that start hidden, so they do not appear unasked in a list someone
// has already arranged. Showing one is remembered under its own key: the hidden
// key only lists what a viewer turned off.
const DEVICE_COLUMNS_HIDDEN_BY_DEFAULT = ['last_boot'];
const DEVICE_COLUMNS_SHOWN_KEY = 'rmm-devices-shown-columns';

// hiddenDeviceColumns reads the remembered choice, keeping only known optional
// columns: anything else stored under the key (an older format, a hand edit)
// shows every column rather than breaking the list.
function hiddenDeviceColumns(raw) {
  let parsed;
  try { parsed = JSON.parse(raw || '[]'); } catch (e) { return []; }
  return Array.isArray(parsed) ? parsed.filter((k) => DEVICE_OPTIONAL_COLUMNS.includes(k)) : [];
}

// deviceHiddenColumns is what a viewer does not see: the columns they hid, and
// the columns hidden by default that they have not chosen to show.
function deviceHiddenColumns(hiddenRaw, shownRaw) {
  const shown = hiddenDeviceColumns(shownRaw);
  return [
    ...hiddenDeviceColumns(hiddenRaw).filter((k) => !DEVICE_COLUMNS_HIDDEN_BY_DEFAULT.includes(k)),
    ...DEVICE_COLUMNS_HIDDEN_BY_DEFAULT.filter((k) => !shown.includes(k)),
  ];
}

// saveDeviceColumns remembers hidden columns under the hidden key, and the
// default-hidden ones shown under the shown key.
function saveDeviceColumns(storage, hidden) {
  storage.setItem(DEVICE_COLUMNS_KEY, JSON.stringify(hidden.filter((k) => !DEVICE_COLUMNS_HIDDEN_BY_DEFAULT.includes(k))));
  storage.setItem(DEVICE_COLUMNS_SHOWN_KEY, JSON.stringify(DEVICE_COLUMNS_HIDDEN_BY_DEFAULT.filter((k) => !hidden.includes(k))));
}

// sortDevices sorts in place by a column value; empty values go last either
// way, so "no user logged in" never crowds the top of a sorted list.
function sortDevices(list, value, dir) {
  const sign = dir === 'desc' ? -1 : 1;
  list.sort((a, b) => {
    const x = String(value(a) || ''), y = String(value(b) || '');
    if (!x !== !y) return x ? -1 : 1;
    return sign * x.localeCompare(y, undefined, { sensitivity: 'base', numeric: true });
  });
  return list;
}

// LoggedInUser shows who is logged in interactively, as the agent last
// reported it; an offline device shows its last report, dimmed, with when.
function LoggedInUser({ device }) {
  if (!device.logged_in_user) return <span className="text-faint">{t('devices.noUser')}</span>;
  const since = device.logged_in_user_since ? t('devices.userSince', { when: timeAgo(device.logged_in_user_since) }) : undefined;
  return <span className={cx('mono', device.status === 'online' ? 'text-ink' : 'text-faint')} title={since}>{device.logged_in_user}</span>;
}

// LastBoot shows when the device last booted, as the server worked it out from
// the uptime in the latest inventory; the exact time is in the tooltip.
function LastBoot({ device }) {
  if (!device.last_boot_at) return <span className="text-faint">—</span>;
  return <span className="text-muted tabular" title={fmtTime(device.last_boot_at)}>{timeAgo(device.last_boot_at)}</span>;
}

// A retained positive flag is not lost when the next observation is unknown.
// Conversely, stale or legacy false flags must never look freshly healthy.
// Prefer the server-computed freshness flag when present so browser clock skew
// cannot misclassify a live observation.
function rebootPresentation(device, now = Date.now()) {
  const status = device.agent_status || device.status;
  const offline = status !== 'online';
  let stale;
  if (typeof device.reboot_observation_fresh === 'boolean') {
    stale = !device.reboot_observation_fresh || offline;
  } else {
    const checked = Date.parse(device.reboot_checked_at || '');
    stale = !Number.isFinite(checked) || now - checked > 120000 || offline;
  }
  const unknown = !['required', 'not_required'].includes(device.reboot_status);
  const state = device.reboot_pending ? 'required' : (unknown || stale ? 'unknown' : device.reboot_status);
  const lastKnown = state === 'required' && (unknown || stale);
  return { state, stale, unknown, lastKnown };
}

function matchesRebootFilter(device, filter, now = Date.now()) {
  const view = rebootPresentation(device, now);
  if (filter === 'required') return view.state === 'required';
  if (filter === 'unknown') return view.unknown || view.stale;
  if (filter === 'not_required') return view.state === 'not_required';
  return true;
}

function RebootStatusBadge({ device }) {
  const view = rebootPresentation(device);
  const label = view.lastKnown ? 'reboot.lastKnownRequired' : 'reboot.state.' + view.state;
  const tooltip = [device.reboot_reason, device.reboot_checked_at ? t('reboot.checked', { when: timeAgo(device.reboot_checked_at) }) : t('reboot.neverChecked')].filter(Boolean).join(' · ');
  return <span title={tooltip} className={cx('inline-flex rounded-md border px-2 py-0.5 text-[11px]', view.state === 'required' ? 'text-warn border-warn/25 bg-warnsoft' : view.state === 'not_required' ? 'text-ok border-ok/25 bg-oksoft' : 'text-faint border-line bg-raised')}>{t(label)}</span>;
}

function RebootDetails({ device }) {
  return <div className="mt-3 rounded-lg border border-line bg-elevated/30 p-3 text-[12px] space-y-1">
    <div className="flex items-center gap-2"><span className="font-medium">{t('reboot.col')}</span><RebootStatusBadge device={device} /></div>
    {device.reboot_reason && <p className="text-muted break-words max-h-24 overflow-y-auto">{device.reboot_reason}</p>}
    <p className="text-faint">{device.reboot_checked_at ? t('reboot.checked', { when: timeAgo(device.reboot_checked_at) }) : t('reboot.neverChecked')}</p>
    {device.reboot_pending && device.reboot_pending_since && <p className="text-faint">{t('reboot.detectedSince', { when: timeAgo(device.reboot_pending_since) })}</p>}
    {device.reboot_requested_at && <p className="text-faint">{t('reboot.lastRequest', { when: timeAgo(device.reboot_requested_at) })}</p>}
    {device.reboot_observed_at && <p className="text-faint">{t('reboot.observed', { when: timeAgo(device.reboot_observed_at) })}</p>}
  </div>;
}

function DevicesScreen({ navigate, route }) {
  const devicesQ = useQuery(['devices'], () => api.listDevices(), { invalidateOn: ['devices'], poll: 10000 });
  const { can } = useAuth();
  const sitesQ = useQuery(['sites-all'], () => can('clients.view') ? api.listSites() : Promise.resolve({ sites: [] }), { invalidateOn: ['org'] });
  const clientsQ = useQuery(['clients-all'], () => can('clients.view') ? api.listClients() : Promise.resolve({ clients: [] }), { invalidateOn: ['org'] });
  const limitQ = useQuery(['device-limit-count'], () => api.deviceLimit(), { invalidateOn: ['devices'] });
  const [q, setQ] = useState('');
  const [osF, setOsF] = useState('all');
  const [statusF, setStatusF] = useState('all');
  const [roleF, setRoleF] = useState('all');
  const [userF, setUserF] = useState('all');
  const [rebootF, setRebootF] = useState('all');
  const [clientF, setClientF] = useState('all');
  // Sorting by any column, and optional columns each viewer shows or hides
  // (kept in this browser only).
  const [sort, setSort] = useState({ key: 'hostname', dir: 'asc' });
  const [hiddenCols, setHiddenCols] = useState(() => {
    try { return deviceHiddenColumns(localStorage.getItem(DEVICE_COLUMNS_KEY), localStorage.getItem(DEVICE_COLUMNS_SHOWN_KEY)); } catch (e) { return [...DEVICE_COLUMNS_HIDDEN_BY_DEFAULT]; }
  });
  const toggleCol = (key) => setHiddenCols((h) => {
    const next = h.includes(key) ? h.filter((k) => k !== key) : [...h, key];
    try { saveDeviceColumns(localStorage, next); } catch (e) {}
    return next;
  });
  const shows = (key) => !hiddenCols.includes(key);
  const [selected, setSelected] = useState(() => route?.params?.deviceId || null);
  const [bulkOpen, setBulkOpen] = useState(false);
  const presence = useRemotePresence();
  // Department names for the list's Department column and the pending-operations
  // panel. Moving and deleting devices themselves happen in Clients & Sites, not here.
  const groupsQ = useQuery(['groups'], () => can('clients.view') ? api.listGroups() : Promise.resolve({ groups: [] }), { invalidateOn: ['groups', 'org'] });

  const devices = devicesQ.data?.devices || [];
  const canSeeOrg = can('clients.view');
  // Do not expose cached organization labels after a permission change.
  const groups = canSeeOrg ? groupsQ.data?.groups || [] : [];
  const sites = canSeeOrg ? sitesQ.data?.sites || [] : [];
  const clients = canSeeOrg ? clientsQ.data?.clients || [] : [];
  const siteById = new Map(sites.map((s) => [s.id, s]));
  const clientById = new Map(clients.map((c) => [c.id, c]));
  const groupById = new Map(groups.map((g) => [g.id, g]));
  const siteName = (id) => siteById.get(id)?.name || '—';
  const clientOfSite = (id) => siteById.get(id)?.client_id || '';
  // A device belongs to a client (company) through its site; unassigned devices
  // and sites whose client is gone both fall back to the em dash.
  const clientName = (siteId) => clientById.get(clientOfSite(siteId))?.name || '—';
  // A department (device group) sits under a site; most devices have none.
  const departmentName = (groupId) => (groupId && groupById.get(groupId)?.name) || '—';

  const now = Date.now();
  const needle = q.trim().toLowerCase();
  const filtered = devices.filter((d) => {
    if (needle && !(window.deviceNames(d).some((name) => name.toLowerCase().includes(needle)) || (d.description || '').toLowerCase().includes(needle) || (canSeeOrg && [clientName(d.site_id), siteName(d.site_id), departmentName(d.group_id)].some((name) => name !== '—' && name.toLowerCase().includes(needle))) || (d.logged_in_user || '').toLowerCase().includes(needle) || d.tags.some((tag) => tag.includes(needle)))) return false;
    if (userF === 'with' && !d.logged_in_user) return false;
    if (userF === 'none' && d.logged_in_user) return false;
    if (!matchesRebootFilter(d, rebootF, now)) return false;
    if (osF !== 'all' && window.osFamily(d.os) !== osF) return false;
    if (statusF !== 'all' && d.status !== statusF) return false;
    // The role policy assignments filter on; "none" finds the devices that
    // still need one (Linux, until an administrator sets it).
    if (roleF !== 'all' && (d.role || 'none') !== roleF) return false;
    if (canSeeOrg && clientF !== 'all' && clientOfSite(d.site_id) !== clientF) return false;
    return true;
  });
  const sortValue = {
    hostname: (d) => d.hostname, description: (d) => d.description || '', os: (d) => window.osLabel(d.os),
    client: (d) => clientName(d.site_id).replace('—', ''), site: (d) => siteName(d.site_id).replace('—', ''),
    department: (d) => departmentName(d.group_id).replace('—', ''),
    user: (d) => d.logged_in_user || '',
    reboot: (d) => { const s = rebootPresentation(d, now).state; return s === 'required' ? '3' : s === 'unknown' ? '2' : '1'; },
    status: (d) => d.status, last_seen: (d) => d.last_seen || '',
    last_boot: (d) => d.last_boot_at || '',
  };
  sortDevices(filtered, sortValue[sort.key] || sortValue.hostname, sort.dir);
  const sortBy = (key) => setSort((s) => ({ key, dir: s.key === key && s.dir === 'asc' ? 'desc' : 'asc' }));
  const optionalCols = DEVICE_OPTIONAL_COLUMNS.map((key) => ({ key }));
  const visibleCount = 3 + DEVICE_OPTIONAL_COLUMNS.filter(shows).length;
  const filterKey = [
    needle,
    osF !== 'all' ? 'os:' + osF : '',
    statusF !== 'all' ? 'status:' + statusF : '',
    roleF !== 'all' ? 'role:' + roleF : '',
    userF !== 'all' ? 'user:' + userF : '',
    rebootF !== 'all' ? 'reboot:' + rebootF : '',
    canSeeOrg && clientF !== 'all' ? 'client:' + clientF : '',
  ].filter(Boolean).join('|');
  const tree = window.FleetTree.use('devices', canSeeOrg && (sites.length > 0 || groups.length > 0), filterKey);
  const entries = tree.mode === 'tree' ? window.FleetTree.project(filtered, (d) => {
    const group = d.group_id ? groupById.get(d.group_id) : null;
    const siteId = d.site_id || group?.site_id || '';
    const site = siteId ? siteById.get(siteId) : null;
    const client = site ? clientById.get(site.client_id) : null;
    return {
      site_id: siteId, site: site?.name,
      client_id: site?.client_id || '', client: client?.name,
      group_id: d.group_id || '', department: group?.name,
    };
  }, (d) => d.id, tree.closed, {
    clientDir: sort.key === 'client' ? sort.dir : 'asc',
    siteDir: sort.key === 'site' ? sort.dir : 'asc',
    deptDir: sort.key === 'department' ? sort.dir : 'asc',
  }) : filtered.map((row) => ({ kind: 'agent', key: 'agent:' + row.id, row }));
  // A view the viewer picks starts again at page 1. The switch from the list to
  // the tree when sites and groups arrive after the devices does not, or a page
  // turned in that moment would be thrown back to page 1.
  const paging = useListPaging('rmm-devices-page-size', filterKey + '\n' + sort.key + ':' + sort.dir + '\n' + tree.preferred);
  const paged = window.FleetTree.page(entries, paging.page, paging.pageSize);
  // A sortable header cell (a render helper, not a component, so the header
  // keeps its focus across renders).
  const sortTh = (k, label, className = 'px-3') => (
    <th key={k} className={cx('font-semibold py-2.5', className)} aria-sort={sort.key === k ? (sort.dir === 'asc' ? 'ascending' : 'descending') : 'none'}>
      <button type="button" onClick={() => sortBy(k)} className="inline-flex items-center gap-1 uppercase tracking-wide hover:text-ink">
        {label}{sort.key === k && <Icon name={sort.dir === 'asc' ? 'chevdown' : 'chevright'} size={11} className={sort.dir === 'asc' ? '' : '-rotate-90'} />}
      </button>
    </th>
  );

  return (
    <Page wide>
      <PageHeader title={t('title.devices')} subtitle={tn('devices.agentCount', devices.length) + ' · ' + t('devices.onlineCount', { n: devices.filter((d) => d.status === 'online').length })
        + (limitQ.data?.limit > 0 ? ' · ' + t('devlimit.ofPlan', { used: limitQ.data.used, limit: limitQ.data.limit }) : '')}
        actions={can('jobs.create') && <Button icon="flash" onClick={() => setBulkOpen(true)}>{t('devices.deployMany')}</Button>} />

      <Card className="mb-4">
        <div className="flex flex-wrap items-center gap-2 p-2.5">
          <div className="relative flex-1 min-w-[220px]">
            <Icon name="search" size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint" />
            <input value={q} onChange={(e) => setQ(e.target.value)}  placeholder={t('devices.searchPlaceholder')} className={cx(inputCls, 'pl-9')} />
          </div>
          {q && <Button variant="ghost" onClick={() => setQ('')}>{t('action.clear')}</Button>}
          <Select value={osF} onChange={(e) => setOsF(e.target.value)} className="w-auto min-w-[120px]">
            <option value="all">{t('devices.filter.allOs')}</option><option>Windows</option><option>macOS</option><option>Linux</option>
          </Select>
          <Select value={statusF} onChange={(e) => setStatusF(e.target.value)} className="w-auto min-w-[120px]">
            <option value="all">{t('devices.filter.anyStatus')}</option><option value="online">{t('status.online')}</option><option value="offline">{t('status.offline')}</option>
          </Select>
          <Select aria-label={t('device.role')} value={roleF} onChange={(e) => setRoleF(e.target.value)} className="w-auto min-w-[120px]">
            <option value="all">{t('target.anyRole')}</option>
            {DEVICE_ROLES.map((r) => <option key={r} value={r}>{t('target.role.' + r)}</option>)}
            <option value="none">{t('device.roleUnknown')}</option>
          </Select>
          <Select aria-label={t('devices.col.user')} value={userF} onChange={(e) => setUserF(e.target.value)} className="w-auto min-w-[140px]">
            <option value="all">{t('devices.filter.anyUser')}</option>
            <option value="with">{t('devices.filter.withUser')}</option>
            <option value="none">{t('devices.noUser')}</option>
          </Select>
          <Select aria-label={t('reboot.col')} value={rebootF} onChange={(e) => setRebootF(e.target.value)} className="w-auto min-w-[150px]">
            <option value="all">{t('reboot.filter.all')}</option>
            <option value="required">{t('reboot.state.required')}</option>
            <option value="not_required">{t('reboot.state.not_required')}</option>
            <option value="unknown">{t('reboot.filter.unknown')}</option>
          </Select>
          <Select value={clientF} onChange={(e) => setClientF(e.target.value)} className="w-auto min-w-[150px]">
            <option value="all">{t('devices.filter.allClients')}</option>
            {clients.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </Select>
          <window.FleetTree.Choice tree={tree} />
          <window.ColumnPicker columns={optionalCols} hidden={hiddenCols} onToggle={toggleCol} labelOf={(c) => t(DEVICE_COLUMN_LABELS[c.key])} />
        </div>
      </Card>

      <PendingDeviceOperations devices={devices} sites={sites} groups={groups} />
      {window.RemoteApprovalProposalsPanel && <window.RemoteApprovalProposalsPanel />}

      {devicesQ.error && devices.length > 0 && (
        <div role="alert" className="mb-4 rounded-xl border border-bad/30 bg-badsoft px-4 py-3 text-[12.5px] text-bad flex items-center justify-between gap-3">
          <div><div className="font-medium">{t('dmon.loadFailed')}</div>{devicesQ.error.message && <div className="text-[12px] opacity-90">{devicesQ.error.message}</div>}</div>
          <Button size="sm" variant="ghost" onClick={devicesQ.refetch}>{t('action.retry')}</Button>
        </div>
      )}

      <Card className="overflow-hidden">
        <table className="w-full text-left">
          <thead>
            <tr className="text-[11px] uppercase tracking-wide text-faint border-b border-line">
              {sortTh('hostname', t('devices.col.hostname'), 'px-4')}
              {shows('description') && sortTh('description', t('common.description'))}
              {shows('os') && sortTh('os', t('devices.col.os'))}
              {shows('user') && sortTh('user', t('devices.col.user'), 'px-3 hidden sm:table-cell')}
              {shows('reboot') && sortTh('reboot', t('reboot.col'))}
              {shows('client') && sortTh('client', t('devices.col.client'), 'px-3 hidden md:table-cell')}
              {shows('site') && sortTh('site', t('devices.col.site'), 'px-3 hidden md:table-cell')}
              {shows('department') && sortTh('department', t('devices.col.department'), 'px-3 hidden md:table-cell')}
              {shows('tags') && <th className="font-semibold px-3 py-2.5 hidden lg:table-cell">{t('devices.col.tags')}</th>}
              {shows('last_boot') && sortTh('last_boot', t('devices.col.lastBoot'), 'px-3 hidden md:table-cell')}
              {sortTh('status', t('devices.col.status'))}
              {sortTh('last_seen', t('devices.col.lastSeen'), 'px-4 text-right')}
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {devicesQ.loading && Array.from({ length: 6 }).map((_, i) => (
              <tr key={i}><td className="px-4 py-3" colSpan={visibleCount}><Skeleton className="h-5 w-full" /></td></tr>
            ))}
            {!devicesQ.loading && paged.entries.map((entry) => {
              if (entry.kind !== 'agent') return <window.FleetTree.GroupRow key={entry.key} node={entry} colSpan={visibleCount} onToggle={tree.toggle} />;
              const d = entry.row;
              return <tr key={entry.key} data-agent-id={d.id} onClick={() => setSelected(d.id)} className="cursor-pointer hover:bg-elevated/50 transition group">
                <td className={tree.mode === 'tree' ? (entry.depth === 3 ? 'ps-16 pe-4 py-3' : 'ps-12 pe-4 py-3') : 'px-4 py-3'}>
                  <div className="flex items-center gap-2.5">
                    <span className={cx('h-2 w-2 rounded-full shrink-0', d.status === 'online' ? 'bg-ok' : 'bg-bad')} />
                    <div className="text-[13px] font-medium text-ink truncate group-hover:text-brandhi transition-colors">{d.hostname}</div>
                  </div>
                </td>
                {shows('description') && <td className="px-3 py-3 text-[12.5px] truncate max-w-[220px]">{d.description ? <span className="text-ink">{d.description}</span> : <span className="text-faint">—</span>}</td>}
                {shows('os') && <td className="px-3 py-3"><div className="flex items-center gap-2 text-[12.5px] text-muted"><OsIcon os={d.os} size={15} /><span className="truncate max-w-[170px]" title={d.os}>{window.osLabel(d.os)}</span><span className="text-faint text-[11px] mono">{d.arch}</span>{d.role && <span className="text-faint text-[11px]">{t('target.role.' + d.role)}</span>}{presence[d.id]?.length ? <Tip label={presenceSummary(presence[d.id])}><span className="inline-flex items-center gap-1 text-[11px] text-brandhi border border-brandhi/40 rounded-sm px-1.5 py-0.5"><Icon name="remote" size={11} />{presence[d.id].length > 1 ? presence[d.id].length : t('presence.inUse')}</span></Tip> : null}</div></td>}
                {shows('user') && <td className="px-3 py-3 hidden sm:table-cell text-[12.5px] truncate max-w-[200px]"><LoggedInUser device={d} /></td>}
                {shows('reboot') && <td className="px-3 py-3"><RebootStatusBadge device={d} /></td>}
                {shows('client') && <td className="px-3 py-3 hidden md:table-cell text-[12.5px] text-muted truncate max-w-[180px]">{clientName(d.site_id)}</td>}
                {shows('site') && <td className="px-3 py-3 hidden md:table-cell text-[12.5px] text-muted">{siteName(d.site_id)}</td>}
                {shows('department') && <td className="px-3 py-3 hidden md:table-cell text-[12.5px] text-muted truncate max-w-[180px]">{departmentName(d.group_id)}</td>}
                {shows('tags') && <td className="px-3 py-3 hidden lg:table-cell">
                  <div className="flex gap-1 flex-wrap max-w-[200px]">{d.tags.slice(0, 3).map((tag) => <span key={tag} className="rounded-md bg-raised border border-line text-[10.5px] text-muted px-1.5 py-0.5">{tag}</span>)}</div>
                </td>}
                {shows('last_boot') && <td className="px-3 py-3 hidden md:table-cell text-[12px] whitespace-nowrap"><LastBoot device={d} /></td>}
                <td className="px-3 py-3"><StatusPill status={d.status} size="sm" /></td>
                <td className="px-4 py-3 text-right text-[12px] text-muted tabular">{timeAgo(d.last_seen)}</td>
              </tr>
            })}
          </tbody>
        </table>
        {!devicesQ.loading && devicesQ.error && devices.length === 0 && (
          <EmptyState icon="alert" title={t('dmon.loadFailed')} msg={devicesQ.error.message}
            action={<Button variant="secondary" icon="refresh" onClick={devicesQ.refetch}>{t('action.retry')}</Button>} />
        )}
        {!devicesQ.loading && (!devicesQ.error || devices.length > 0) && filtered.length === 0 && <EmptyState icon="devices" title={t('devices.empty.title')} msg={t('devices.empty.msg')} />}
        {!devicesQ.loading && <ListPager name="devices" pageSize={paging.pageSize} onPageSize={paging.onPageSize} info={paged} onPage={paging.setPage} />}
      </Card>

      <DeviceDetail id={selected} onClose={() => setSelected(null)} navigate={navigate} sites={sites} clients={clients} />
      <BulkDeployModal open={bulkOpen} onClose={() => setBulkOpen(false)} devices={devices} sites={sites} clients={clients} navigate={navigate} />
    </Page>
  );
}

// PendingDeviceOperations lists the moves and deletions the AI assistant or an
// MCP client has proposed. Nothing in them has happened: a person reviews each
// one here, and approving runs it with that person's permissions and scope.
function PendingDeviceOperations({ devices, sites, groups }) {
  const { can } = useAuth();
  // A server without the feature, or a caller without access, simply shows
  // nothing: this panel must never be what breaks the Devices screen.
  const opsQ = useQuery(['device-ops'], () => api.listDeviceOperations().catch(() => ({ operations: [] })), { invalidateOn: ['devices', 'device-ops'], poll: 15000 });
  const [review, setReview] = useState(null);
  const pending = window.DeviceBulk.awaiting(opsQ.data?.operations);
  if (!pending.length) return null;
  const names = {
    site: (id) => sites.find((s) => s.id === id)?.name,
    group: (id) => groups.find((g) => g.id === id)?.name,
  };
  return (
    <Card className="mb-3 border-warn/40">
      <div className="px-4 py-2.5 border-b border-line flex items-center gap-2">
        <Icon name="sparkle" size={15} className="text-warn" />
        <span className="text-[13px] font-semibold text-ink">{t('devices.pending.title')}</span>
        <span className="text-[12px] text-muted">{t('devices.pending.hint')}</span>
      </div>
      <div className="divide-y divide-line">
        {pending.map((op) => (
          <div key={op.id} className="flex items-center gap-3 px-4 py-2.5">
            <Icon name={op.kind === 'delete' ? 'trash' : 'building'} size={15} className={op.kind === 'delete' ? 'text-bad' : 'text-brandhi'} />
            <div className="flex-1 min-w-0">
              <div className="text-[13px] text-ink truncate">{window.DeviceBulk.describe(op, names)}</div>
              <div className="text-[11.5px] text-faint truncate">{window.DeviceBulk.proposer(op.proposed_by)} · {timeAgo(op.created_at)}{op.description ? ' · ' + op.description : ''}</div>
            </div>
            <Button size="sm" onClick={() => setReview(op)}>{t('action.review')}</Button>
          </div>
        ))}
      </div>
      <DeviceOperationReview op={review} onClose={() => setReview(null)} devices={devices} names={names} canDecide={review ? can(window.DeviceBulk.decidePermission(review)) : false} />
    </Card>
  );
}

function DeviceOperationReview({ op, onClose, devices, names, canDecide }) {
  const toast = useToast();
  const [typed, setTyped] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => { setTyped(''); }, [op && op.id]);
  if (!op) return null;
  const isDelete = op.kind === 'delete';
  const n = op.agent_ids.length;
  const listed = op.agent_ids.map((id) => devices.find((d) => d.id === id)).filter(Boolean);
  const missing = n - listed.length;
  const confirmed = !isDelete || window.DeviceBulk.confirmMatches(typed, n);
  const decide = async (approve) => {
    setBusy(true);
    try {
      if (approve) {
        const r = await api.approveDeviceOperation(op.id, isDelete ? n : undefined);
        if (r.failed && r.failed.length) toast.error(t('devices.review.partly'), t('devices.review.notDeleted', { list: formatList(r.failed.map((f) => f.hostname || f.agent_id)) }));
        else toast.success(t('devices.review.approved'), window.DeviceBulk.describe(op, names));
      } else {
        await api.rejectDeviceOperation(op.id);
        toast.info(t('devices.review.rejected'), t('devices.review.nothingChanged'));
      }
      window.dataBus.emit('device-ops'); window.dataBus.emit('devices');
      onClose();
    } catch (e) {
      toast.error(approve ? t('devices.review.notApproved') : t('devices.review.notRejected'), e.message);
      window.dataBus.emit('device-ops');
    } finally { setBusy(false); }
  };
  return (
    <Modal open={!!op} onClose={onClose} width="max-w-lg">
      <div className="p-5 space-y-4">
        <div className="flex items-start gap-3">
          <div className={cx('h-9 w-9 rounded-xl flex items-center justify-center shrink-0', isDelete ? 'bg-badsoft text-bad' : 'bg-brandsoft text-brandhi')}><Icon name={isDelete ? 'trash' : 'building'} size={18} /></div>
          <div className="min-w-0">
            <div className="text-[15px] font-semibold text-ink">{window.DeviceBulk.describe(op, names)}</div>
            <div className="text-[12.5px] text-muted">{window.DeviceBulk.proposer(op.proposed_by)} · {timeAgo(op.created_at)}</div>
          </div>
        </div>
        {op.description && <div className="rounded-lg border border-line bg-elevated/40 px-3 py-2 text-[12.5px] text-ink">{op.description}</div>}
        <div className="rounded-xl border border-line max-h-56 overflow-y-auto scroll-area divide-y divide-line">
          {listed.map((d) => (
            <div key={d.id} className="flex items-center gap-2 px-3 py-1.5 text-[12.5px]">
              <span className={cx('h-2 w-2 rounded-full', d.status === 'online' ? 'bg-ok' : 'bg-bad')} />
              <span className="text-ink flex-1 truncate">{d.hostname}</span>
              <span className="text-faint">{names.site(d.site_id) || t('devices.unassigned')}</span>
            </div>
          ))}
          {missing > 0 && <div className="px-3 py-1.5 text-[12px] text-faint">{t('devices.review.missing', { devices: window.DeviceBulk.countLabel(missing) })}</div>}
        </div>
        {isDelete && <div className="text-[12.5px] text-muted">{t('devices.review.deleteWarning')}</div>}
        {!canDecide && <div className="text-[12.5px] text-warn">{t('devices.review.needsPerm', { perm: window.DeviceBulk.decidePermission(op) })}</div>}
        {canDecide && isDelete && (
          <Field label={t('ui.typeToConfirm', { word: n })}><Input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={String(n)} autoFocus /></Field>
        )}
        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" onClick={onClose} disabled={busy}>{t('action.close')}</Button>
          {canDecide && <Button variant="ghost" onClick={() => decide(false)} disabled={busy}>{t('action.reject')}</Button>}
          {canDecide && <Button variant={isDelete ? 'danger' : 'primary'} loading={busy} disabled={!confirmed} onClick={() => decide(true)}>{isDelete ? t('devices.review.approveDelete') : t('devices.review.approveMove')}</Button>}
        </div>
      </div>
    </Modal>
  );
}

// BulkDeployModal creates ONE approval-gated batch across many devices. Targets
// are picked client-side (transparent review) — multi-select + "add a whole
// site" — and sent as agent_ids; the batch awaits approval in Jobs & Approvals.
function BulkDeployModal({ open, onClose, devices, sites, clients, navigate }) {
  const { can } = useAuth();
  const toast = useToast();
  const groupsQ = useQuery(['groups'], () => can('clients.view') ? api.listGroups() : Promise.resolve({ groups: [] }), {});
  const groups = groupsQ.data?.groups || [];
  const [sel, setSel] = useState({});
  const [q, setQ] = useState('');
  const [companyF, setCompanyF] = useState('');
  const [siteF, setSiteF] = useState('');
  const [deptF, setDeptF] = useState('');
  const [shell, setShell] = useState('bash');
  const [script, setScript] = useState('');
  const [desc, setDesc] = useState('');
  const [timeoutSec, setTimeoutSec] = useState(600);
  const [busy, setBusy] = useState(false);
  // The script is typed here ('text') or is a saved one run by id ('library'),
  // which takes its parameters and script variables to every device.
  const [source, setSource] = useState('text');
  const [libId, setLibId] = useState('');
  const [values, setValues] = useState({});
  const canLibrary = can('scripts.view');
  const scriptsQ = useQuery(['scripts-pick'], () => canLibrary ? api.listScripts() : Promise.resolve({ scripts: [] }), { invalidateOn: ['scripts'] });
  // A proposal awaiting review cannot run; the server would refuse it.
  const runnable = (scriptsQ.data?.scripts || []).filter((s) => !s.pending);
  const lib = source === 'library' ? runnable.find((s) => s.id === libId) : null;
  const declared = lib?.params || [];
  const missing = declared.some((p) => !values[p.name]);
  const pickScript = (id) => {
    const s = runnable.find((x) => x.id === id);
    setLibId(id);
    setValues(Object.fromEntries(((s && s.params) || []).map((p) => [p.name, p.kind === 'enum' ? (p.values || [])[0] || '' : ''])));
  };
  useEffect(() => { if (open) { setSel({}); setQ(''); setCompanyF(''); setSiteF(''); setDeptF(''); setScript(''); setDesc(''); setTimeoutSec(600); setShell('bash'); setSource('text'); setLibId(''); setValues({}); } }, [open]);

  const clientOfSite = (sid) => (sites.find((s) => s.id === sid) || {}).client_id;
  const companyOf = (d) => clientOfSite(d.site_id);
  const ids = Object.keys(sel).filter((k) => sel[k]);
  const ready = ids.length > 0 && (source === 'library' ? !!lib && !missing : !!script.trim()) && jobTimeoutValid(timeoutSec);
  const toggle = (id) => setSel((s) => ({ ...s, [id]: !s[id] }));
  const filtered = devices.filter((d) =>
    (!q || window.deviceNames(d).some((name) => name.toLowerCase().includes(q.toLowerCase())) || (d.description || '').toLowerCase().includes(q.toLowerCase())) &&
    (!companyF || companyOf(d) === companyF) &&
    (!siteF || d.site_id === siteF) &&
    (!deptF || d.group_id === deptF));
  const selectAll = () => { const n = { ...sel }; filtered.forEach((d) => { n[d.id] = true; }); setSel(n); };
  const selCompanies = new Set(devices.filter((d) => sel[d.id]).map((d) => companyOf(d) || '∅')).size;

  const submit = async () => {
    if (!ready) return;
    setBusy(true);
    try {
      // The default limit is left out, as before limits could be set.
      const timeout = Number(timeoutSec) !== 600 ? { timeout_sec: Number(timeoutSec) } : {};
      // A saved script is described as "library: <name>" by the server unless
      // the operator wrote something, as a run from one device is.
      const body = lib
        ? { agent_ids: ids, script_id: lib.id, ...(declared.length ? { params: values } : {}), ...(desc ? { description: desc } : {}), ...timeout }
        : { agent_ids: ids, shell, script, description: desc || t('deploy.defaultDesc', { devices: tn('bulk.devices', ids.length) }), ...timeout };
      const r = await api.createBulkJob(body);
      toast.success(t('deploy.created'), r.companies > 1 ? t('deploy.createdSplit', { jobs: tn('bulk.jobs', r.count), companies: r.companies }) : t('deploy.createdOne', { jobs: tn('bulk.jobs', r.count) }));
      onClose();
      navigate && navigate('jobs');
    } catch (e) { toast.error(t('deploy.failed'), e.message); } finally { setBusy(false); }
  };

  return (
    <Modal open={open} onClose={onClose} width="max-w-5xl">
      <div className="p-5 space-y-4">
        <div className="flex items-center gap-2.5">
          <div className="h-9 w-9 rounded-xl bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi"><Icon name="flash" size={18} /></div>
          <div><div className="text-[15px] font-semibold text-ink">{t('deploy.title')}</div><div className="text-[12.5px] text-muted">{t('deploy.subtitle')}</div></div>
        </div>
        <div className="grid md:grid-cols-2 gap-4">
          <div className="space-y-2 min-w-0">
            <div className="flex flex-wrap sm:flex-nowrap gap-1.5">
              <div className="min-w-0 max-w-full"><Select compact value={companyF} onChange={(e) => { setCompanyF(e.target.value); setSiteF(''); setDeptF(''); }}><option value="">{t('deploy.allCompanies')}</option>{clients.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}</Select></div>
              <div className="min-w-0 max-w-full"><Select compact value={siteF} onChange={(e) => { setSiteF(e.target.value); setDeptF(''); }}><option value="">{t('deploy.allSites')}</option>{sites.filter((s) => !companyF || s.client_id === companyF).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}</Select></div>
              <div className="min-w-0 max-w-full"><Select compact value={deptF} onChange={(e) => setDeptF(e.target.value)} disabled={!siteF}><option value="">{siteF ? t('deploy.allDepts') : t('deploy.pickSite')}</option>{groups.filter((g) => g.site_id === siteF).map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}</Select></div>
            </div>
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('deploy.filterHost')} className="h-8" />
            <div className="flex items-center justify-between text-[11.5px] text-faint"><span>{t('deploy.selection', { selected: ids.length, companies: tn('deploy.companies', selCompanies), batches: tn('deploy.batches', selCompanies) })}</span><span className="flex gap-3"><button onClick={selectAll} className="hover:text-ink">{t('action.selectAll')}</button><button onClick={() => setSel({})} className="hover:text-ink">{t('action.clear')}</button></span></div>
            <div className="rounded-xl border border-line max-h-60 overflow-y-auto scroll-area divide-y divide-line">
              {filtered.map((d) => (
                <label key={d.id} className="flex items-center gap-2 px-3 py-2 text-[12.5px] cursor-pointer hover:bg-elevated/40">
                  <input type="checkbox" checked={!!sel[d.id]} onChange={() => toggle(d.id)} />
                  <span className={cx('h-1.5 w-1.5 rounded-full', d.status === 'online' ? 'bg-ok' : 'bg-bad')} />
                  <OsIcon os={d.os} size={13} /><span className="text-ink truncate flex-1">{d.hostname}</span>
                  {d.status !== 'online' && <span className="text-[10px] text-faint">{t('status.offline')}</span>}
                </label>
              ))}
              {filtered.length === 0 && <div className="px-3 py-6 text-center text-[12px] text-faint">{t('deploy.noDevices')}</div>}
            </div>
          </div>
          <div className="space-y-3 min-w-0">
            {canLibrary && (
              <div role="group" aria-label={t('deploy.source')} className="flex gap-1 p-0.5 bg-app rounded-lg border border-line2 w-fit">
                {['text', 'library'].map((v) => (
                  <button key={v} type="button" aria-pressed={source === v} onClick={() => setSource(v)}
                    className={cx('px-3 h-7 rounded-md text-[12px] font-medium transition', source === v ? 'bg-raised text-ink shadow-sm' : 'text-muted hover:text-ink')}>{t('deploy.source.' + v)}</button>
                ))}
              </div>
            )}
            {source === 'library' ? (
              <div className="space-y-3" data-deploy="library">
                <Field label={t('deploy.libraryScript')}>
                  <Combobox value={libId} onChange={pickScript} placeholder={t('deploy.pickScript')} options={libraryScriptOptions(runnable)} />
                </Field>
                {lib && <>
                  {(lib.variables || []).length > 0 && (
                    <div className="flex items-start gap-2 rounded-xl border border-line bg-elevated/50 px-3 py-2.5 text-[12px] text-ink">
                      <Icon name="info" size={14} className="mt-0.5 shrink-0 text-brandhi" />
                      <span>{t('deploy.libraryVars', { names: lib.variables.join(', ') })}</span>
                    </div>
                  )}
                  {declared.map((p) => (
                    <Field key={p.name} label={p.name} hint={p.description || undefined}>
                      {p.kind === 'enum'
                        ? <Select value={values[p.name]} onChange={(e) => setValues((v) => ({ ...v, [p.name]: e.target.value }))}>{(p.values || []).map((v) => <option key={v} value={v}>{v}</option>)}</Select>
                        : <Input className="mono" value={values[p.name]} onChange={(e) => setValues((v) => ({ ...v, [p.name]: e.target.value }))} placeholder={p.pattern} />}
                    </Field>
                  ))}
                  <Field label={t('common.description')}><Input value={desc} onChange={(e) => setDesc(e.target.value)} placeholder={'library: ' + lib.name /* i18n-ignore: the job description the server gives a saved script */} /></Field>
                  <CodeBlock code={lib.body} shell={lib.shell} maxHeight={160} />
                </>}
              </div>
            ) : <>
              <Field label={t('deploy.shell')}><Select value={shell} onChange={(e) => setShell(e.target.value)}><option value="bash">bash</option><option value="sh">sh</option><option value="powershell">powershell</option><option value="cmd">cmd</option><option value="python">python</option></Select></Field>
              <Field label={t('common.description')}><Input value={desc} onChange={(e) => setDesc(e.target.value)} placeholder={t('deploy.descPlaceholder')} /></Field>
              {/* Typed text only: no saved script's variables or parameters go
                  with it, and only the built-in RMM_* context arrives. A saved
                  script that uses them is deployed from the library. */}
              <Field label={t('deploy.script')} hint={t(canLibrary ? 'deploy.noVariablesHint' : 'deploy.noVariablesHintNoLibrary')}><CodeEditor value={script} onChange={setScript} shell={shell} minHeight={150} placeholder={t('deploy.scriptPlaceholder')} /></Field>
            </>}
            <JobTimeoutField value={timeoutSec} onChange={setTimeoutSec} />
          </div>
        </div>
        <div className="flex items-center justify-between gap-3 pt-3 border-t border-line">
          <div className="text-[11.5px] text-faint flex items-center gap-1.5 max-w-[60%]"><Icon name="shield" size={13} className="shrink-0" />{t('deploy.companyNote')}</div>
          <div className="flex gap-2">
            <Button variant="ghost" onClick={onClose}>{t('action.cancel')}</Button>
            <Button variant="primary" icon="flash" loading={busy} disabled={!ready} onClick={submit}>{t('deploy.create', { n: ids.length })}</Button>
          </div>
        </div>
      </div>
    </Modal>
  );
}

/* ----------------------------- Device detail ------------------------------ */
// DeviceRole shows the role policy assignments filter on, and lets an
// administrator correct it on any OS: a Mac can serve, a Linux machine can be
// a desktop. "Follow detection" clears the correction (RFC #258).
function DeviceRole({ device, canEdit }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const detected = device.os_role ? t('target.role.' + device.os_role) : t('device.roleUnknown');
  const save = async (role) => {
    setBusy(true);
    try { await api.setDeviceRole(device.id, role); window.dataBus.emit('devices'); toast.success(t('device.roleSaved')); }
    catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setBusy(false); }
  };
  return (
    <div className="mt-2 flex flex-wrap items-center gap-2 text-[12px] text-muted">
      <span>{t('device.role')}:</span>
      {canEdit ? (
        <Select aria-label={t('device.role')} value={device.role_override || ''} disabled={busy} onChange={(e) => save(e.target.value)} className="w-auto">
          <option value="">{t('device.roleFollow', { role: detected })}</option>
          {DEVICE_ROLES.map((r) => <option key={r} value={r}>{t('target.role.' + r)}</option>)}
        </Select>
      ) : <span className="text-ink">{device.role ? t('target.role.' + device.role) : t('device.roleUnknown')}</span>}
    </div>
  );
}

function DeviceRemoteApproval({ device, sites, clients, groups, canEdit, onUpdated }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const site = (sites || []).find((s) => s.id === device.site_id);
  const client = site ? (clients || []).find((c) => c.id === site.client_id) : null;
  const group = (groups || []).find((g) => g.id === device.group_id);
  const inheritedEffective = group?.remote_approval_required != null ? !!group.remote_approval_required
    : site?.remote_approval_required != null ? !!site.remote_approval_required
    : client?.remote_approval_required != null ? !!client.remote_approval_required
    : false;
  const own = device.remote_approval_required;
  const encoded = own === true ? 'true' : own === false ? 'false' : '';
  const save = async (next) => {
    const required = next === 'true' ? true : next === 'false' ? false : null;
    setBusy(true);
    try {
      await api.setRemoteApproval('agent', device.id, required);
      window.dataBus.emit('devices');
      if (onUpdated) onUpdated();
      toast.success(t('approval.saved'));
    } catch (e) {
      toast.error(t('common.failed'), e.message);
    } finally {
      setBusy(false);
    }
  };
  const inheritedLabel = inheritedEffective ? t('approval.inheritRequired') : t('approval.inheritOff');
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[12px] text-muted">
      <span>{t('approval.label')}:</span>
      {canEdit ? (
        <Select aria-label={t('approval.label')} value={encoded} disabled={busy} onChange={(e) => save(e.target.value)} className="w-auto">
          <option value="">{inheritedLabel}</option>
          <option value="true">{t('approval.required')}</option>
          <option value="false">{t('approval.notRequired')}</option>
        </Select>
      ) : (
        <span className={cx(device.effective_remote_approval ? 'text-warn font-medium' : 'text-ink')}>
          {device.effective_remote_approval
            ? t('approval.required')
            : (device.remote_approval_source && device.remote_approval_source !== 'default' ? t('approval.notRequired') : t('approval.offDefault'))}
          {device.remote_approval_source && device.remote_approval_source !== 'default' && device.remote_approval_source !== 'agent'
            ? ' (' + tEnum('approval.source', device.remote_approval_source) + ')' : ''}
        </span>
      )}
    </div>
  );
}

function DeviceDetail({ id, onClose, navigate, sites, clients, initialTab }) {
  const { can } = useAuth();
  const toast = useToast();
  const [tab, setTab] = useState(initialTab || 'inventory');
  useEffect(() => { setTab(initialTab || 'inventory'); }, [id, initialTab]);
  const devQ = useQuery([id, 'dev'], () => id ? api.getDevice(id) : Promise.resolve(null), { invalidateOn: ['devices'], poll: 15000 });
  const d = devQ.data;
  const cfgQ = useQuery(['config'], () => api.getConfig(), {});
  const rustdeskEnabled = !!cfgQ.data?.remote?.rustdesk_enabled;
  const guestAccess = !!cfgQ.data?.remote?.guest_access;
  const meshEnabled = cfgQ.data?.remote?.meshcentral_enabled !== false;
  // An unlinked device opens in MeshCentral by its hostname only when an
  // administrator turned that on (issue #226).
  const meshByHostname = meshEnabled && !!cfgQ.data?.remote?.meshcentral_match_hostname;
  const capsQ = useQuery([id, 'remote-capabilities'], () => id ? api.getRemoteCapabilities(id) : Promise.resolve(null), { invalidateOn: ['devices'] });
  const nativeCaps = capsQ.data;
  const nativeUnavailable = nativeCaps?.capture === 'unavailable';
  // The agent reports why in a code (no_xorg, wayland_unsupported…); the menu
  // says it in words, and shows an unrecognised code as it came.
  const nativeHint = nativeUnavailable ? tEnum('remote.reason', nativeCaps.reason_code || 'unavailable') : (nativeCaps?.capture === 'unknown' ? t('remote.capUnknown') : undefined);

  const [remoteBusy, setRemoteBusy] = useState(false);
  const presenceByAgent = useRemotePresence();
  const attached = presenceByAgent[id] || [];
  const [remote, setRemote] = useState(null); // { deviceId, hostname } for the native viewer
  const [term, setTerm] = useState(null);     // { deviceId, hostname } for the terminal viewer
  const [orgOpen, setOrgOpen] = useState(false);
  const [confirmDel, setConfirmDel] = useState(false);
  const [shareOpen, setShareOpen] = useState(false);
  const startRemote = async (provider) => {
    // Announced, never blocked: joining a colleague is sometimes the point.
    if (attached.length) toast.info(t('remote.alreadyConnected'), t('remote.alreadyConnectedTo', { who: presenceSummary(attached), host: d.hostname }));
    if (provider === 'native') { setRemote({ deviceId: id, hostname: d.hostname, os: d.os }); return; } // viewer brokers + reconnects
    setRemoteBusy(true);
    try {
      const s = await api.startRemote(id, provider);
      window.open(s.connect_url, '_blank', 'noopener,noreferrer');
      // Found by a name another computer could share: say so, and how to fix it.
      if (s.matched_by === 'hostname') toast.info(t('remote.ready'), t('remote.openedByHostname', { host: d.hostname }));
      else toast.success(t('remote.ready'), t('remote.openedTab', { provider }));
    } catch (e) { toast.error(t('remote.failed'), e.message); } finally { setRemoteBusy(false); }
  };
  // Native remote in a standalone browser tab (auth is shared via sessionStorage).
  const startRemoteNewTab = () => {
    const url = new URL(window.__BASE_PATH__ || '/', location.origin);
    url.searchParams.set('dev', id);
    url.searchParams.set('host', d.hostname);
    url.searchParams.set('os', d.os || '');
    window.open(url.toString(), '_blank');
  };
  // The remote id is asked in a console dialog, not the browser's prompt.
  const [remoteIdAsk, setRemoteIdAsk] = useState(null); // { field, label }
  const linkRemote = (field, label) => setRemoteIdAsk({ field, label });
  const saveRemoteId = async (values) => {
    const { field, label } = remoteIdAsk;
    try { await api.setRemoteIds(id, { [field]: values.value.trim() }); toast.success(t('remote.linked', { label })); setRemoteIdAsk(null); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };

  const groupsQ = useQuery(['groups'], () => can('clients.view') ? api.listGroups() : Promise.resolve({ groups: [] }), { invalidateOn: ['groups'] });
  const groups = groupsQ.data?.groups || [];
  const currentSite = d ? sites.find((s) => s.id === d.site_id) : null;
  const currentClient = currentSite ? clients.find((c) => c.id === currentSite.client_id) : null;
  const currentGroup = d ? groups.find((g) => g.id === d.group_id) : null;
  const orgLabel = currentSite ? [currentClient?.name, currentSite.name, currentGroup?.name].filter(Boolean).join(' / ') : t('devices.unassignedTitle');

  const saveOrg = async ({ siteId, groupId }) => {
    try {
      if ((d.group_id || '') && d.site_id !== siteId) await api.setDeviceGroup(id, null);
      if ((d.site_id || '') !== (siteId || '')) await api.setDeviceSite(id, siteId || null);
      if ((d.group_id || '') !== (groupId || '')) await api.setDeviceGroup(id, groupId || null);
      toast.success(t('org.updated')); setOrgOpen(false); devQ.refetch();
    } catch (e) { toast.error(t('org.updateFailed'), e.message); }
  };
  const deleteDevice = async () => {
    try { await api.deleteDevice(id); toast.info(t('device.deleted')); setConfirmDel(false); onClose(); window.dataBus.emit('devices'); }
    catch (e) { toast.error(t('device.deleteFailed'), e.message); }
  };

  return (
    <>
    <Drawer open={!!id} onClose={onClose} width="max-w-[860px]">
      {d && (
        <>
          <div className="px-5 pt-4 pb-4 border-b border-line">
            <div className="flex items-start gap-3">
              <div className="h-11 w-11 rounded-xl bg-raised border border-line flex items-center justify-center text-muted shrink-0"><OsIcon os={d.os} size={22} /></div>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2.5">
                  <h2 className="text-[17px] font-semibold text-ink tracking-tight truncate">{d.hostname}</h2>
                  <StatusPill status={d.status} size="sm" pulse />
                </div>
                <div className="text-[12.5px] text-muted mt-0.5 flex items-center gap-2 flex-wrap">
                  <span title={d.os}>{window.osLabel(d.os)}</span><span className="text-faint">·</span><span className="mono text-faint">{d.arch}</span>
                  <span className="text-faint">·</span><span>{t('device.agentVersion', { version: d.version })}</span><span className="text-faint">·</span>
                  <span>{t('device.lastSeen', { when: timeAgo(d.last_seen) })}</span>
                  <span className="text-faint">·</span><span className="flex items-center gap-1"><Icon name="user" size={12} className="text-faint" /><LoggedInUser device={d} /></span>
                </div>
                {attached.length > 0 && (
                  <div className="mt-2 flex items-start gap-2 rounded-lg border border-brandhi/40 bg-brandhi/10 px-2.5 py-1.5 text-[12px] text-ink">
                    <Icon name="remote" size={13} className="text-brandhi mt-0.5 shrink-0" />
                    <span>
                      {presenceSummary(attached)}.
                      <span className="text-muted"> {t('presence.since', { times: formatList(attached.map((v) => timeAgo(v.since))) })}</span>
                    </span>
                  </div>
                )}
                {d.description && <div className="text-[12px] text-faint mt-1">{d.description}</div>}
                <DeviceRole device={d} canEdit={can('devices.manage')} />
                <DeviceRemoteApproval device={d} sites={sites} clients={clients} groups={groups} canEdit={can('devices.remote.approval')} onUpdated={() => devQ.refetch()} />
              </div>
              <button onClick={onClose} className="text-faint hover:text-ink p-1.5 -mr-1.5"><Icon name="close" size={18} /></button>
            </div>
            <DeviceKeyReview device={d} canReview={can('devices.delete')} onChanged={() => devQ.refetch()} />

            <div className="flex items-center gap-2 mt-4 flex-wrap">
              {(can('devices.remote') || can('devices.terminal') || can('devices.files')) && <Dropdown align="left" width="w-60" trigger={
                <Button variant="primary" icon="remote" iconRight="chevdown" loading={remoteBusy} disabled={d.status !== 'online'}>{t('device.remote')}</Button>
              }>
                <div className="px-3 py-1.5 text-[10.5px] uppercase tracking-wide text-faint font-semibold">{t('device.connectVia')}</div>
                {can('devices.remote') && <MenuItem icon="remote" onClick={() => startRemote('native')} disabled={nativeUnavailable} hint={nativeHint}>{t('device.native')}</MenuItem>}
                {can('devices.remote') && <MenuItem icon="external" onClick={startRemoteNewTab} disabled={nativeUnavailable} hint={nativeUnavailable ? nativeHint : t('device.newTab')}>{t('device.nativeNewTab')}</MenuItem>}
                {can('devices.terminal') && <MenuItem icon="terminal" onClick={() => setTerm({ deviceId: id, hostname: d.hostname })} hint={t('device.elevated')}>{t('device.terminal')}</MenuItem>}
                {can('devices.files') && <MenuItem icon="folder" onClick={() => setRemote({ deviceId: id, hostname: d.hostname, os: d.os, filesOnly: true })}>{t('device.fileTransfer')}</MenuItem>}
                {can('devices.remote') && meshEnabled && <MenuItem icon="external" onClick={() => startRemote('meshcentral')} disabled={!d.mesh_id && !meshByHostname} hint={d.mesh_id ? '' : (meshByHostname ? t('device.meshByHostname') : t('device.noNodeId'))}>MeshCentral</MenuItem>}
                {can('devices.remote') && rustdeskEnabled && <MenuItem icon="external" onClick={() => startRemote('rustdesk')} hint="rustdesk://">RustDesk</MenuItem>}
                {can('devices.remote') && can('devices.remote.share') && guestAccess && <>
                  <div className="my-1 border-t border-line" />
                  <MenuItem icon="users" onClick={() => setShareOpen(true)} hint={t('share.menuHint')}>{t('share.menu')}</MenuItem>
                </>}
                {can('devices.manage') && meshEnabled && <>
                  <div className="my-1 border-t border-line" />
                  <MenuItem icon="external" onClick={() => linkRemote('mesh_id', t('remote.meshNodeId'))}>{t('device.linkMesh')}</MenuItem>
                </>}
              </Dropdown>}
              {can('jobs.create') && <Button variant="secondary" icon="terminal" onClick={() => setTab('run')}>{t('device.runScript')}</Button>}
              <div className="flex-1" />
              {can('clients.manage') && <><div className="min-w-0 max-w-[300px] text-right hidden sm:block"><div className="text-[10.5px] uppercase tracking-wide text-faint">{t('nav.clients')}</div><div className="text-[12px] text-muted truncate">{orgLabel}</div></div><Button variant="secondary" icon="building" onClick={() => setOrgOpen(true)}>{t('nav.clients')}</Button></>}
              {can('devices.delete') && <Button variant="danger" icon="trash" onClick={() => setConfirmDel(true)}>{t('action.delete')}</Button>}
            </div>
          </div>

          <div className="px-5 pb-3"><RebootDetails device={d} /></div>
          <Tabs className="px-5" value={tab} onChange={setTab} tabs={[{ value: 'inventory', label: t('device.tab.inventory') }, ...(can('jobs.view') ? [{ value: 'jobs', label: t('nav.jobs') }] : []), ...(can('checks.view') ? [{ value: 'checks', label: t('device.tab.checks') }] : []), ...(can('tasks.view') ? [{ value: 'tasks', label: t('device.tab.tasks') }] : []), ...(can('devices.view') && window.DeviceHistory ? [{ value: 'history', label: t('device.tab.history') }] : []), ...(can('patches.view') ? [{ value: 'patches', label: t('nav.patches') }] : []), ...(can('jobs.create') ? [{ value: 'run', label: t('device.runScript') }] : []), ...(can('devices.manage') ? [{ value: 'notes', label: t('device.tab.notes') }] : [])]} />

          <div className="flex-1 overflow-y-auto scroll-area p-5">
            {tab === 'inventory' && <InventoryView id={id} />}
            {tab === 'history' && can('devices.view') && window.DeviceHistory && <window.DeviceHistory device={d} navigate={navigate} onClose={onClose} />}
            {tab === 'jobs' && can('jobs.view') && <DeviceJobs id={id} navigate={navigate} onClose={onClose} />}
            {tab === 'checks' && can('checks.view') && <DeviceChecks id={id} navigate={navigate} onClose={onClose} />}
            {tab === 'tasks' && can('tasks.view') && <DeviceTasks id={id} navigate={navigate} onClose={onClose} />}
            {tab === 'patches' && can('patches.view') && <DevicePatches id={id} hostname={d.hostname} />}
            {tab === 'run' && can('jobs.create') && <RunScriptForm device={d} onCreated={() => setTab('jobs')} />}
            {tab === 'notes' && can('devices.manage') && <DeviceNotes device={d} />}
          </div>
        </>
      )}
      {!d && devQ.error && <div className="flex-1 flex items-center justify-center p-6"><EmptyState icon="alert" title={t('dmon.loadFailed')} action={<Button variant="secondary" icon="close" onClick={onClose}>{t('action.close')}</Button>} /></div>}
      {!d && !devQ.error && <div className="flex-1 flex items-center justify-center"><Spinner size={22} /></div>}
      {remote && <RemoteViewer deviceId={remote.deviceId} hostname={remote.hostname} os={remote.os} filesOnly={remote.filesOnly} onClose={() => setRemote(null)} />}
      {term && <TerminalViewer deviceId={term.deviceId} hostname={term.hostname} onClose={() => setTerm(null)} />}
      {d && <ShareAccessModal open={shareOpen} onClose={() => setShareOpen(false)} device={d} />}
      {d && <DeviceOrgModal open={orgOpen} onClose={() => setOrgOpen(false)} device={d} clients={clients} sites={sites} groups={groups} onSave={saveOrg} />}
      {d && <ConfirmDialog open={confirmDel} onClose={() => setConfirmDel(false)} onConfirm={deleteDevice} danger title={t('device.delete.title')} body={t('device.delete.body', { host: d.hostname })} confirmLabel={t('device.delete.confirm')} />}
    </Drawer>
    <FormDialog open={!!remoteIdAsk} onClose={() => setRemoteIdAsk(null)} title={remoteIdAsk?.label || ''}
      fields={[{ name: 'value', type: 'text', label: t('remote.enterId', { label: remoteIdAsk?.label || '' }) }]}
      validate={(v) => ((v.value || '').trim() ? '' : t('ui.valueRequired'))} submitLabel={t('action.save')} onSubmit={saveRemoteId} />
    </>
  );
}

function DeviceOrgModal({ open, onClose, device, clients, sites, groups, onSave }) {
  const [q, setQ] = useState('');
  const [siteId, setSiteId] = useState('');
  const [groupId, setGroupId] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (open) { setQ(''); setSiteId(device.site_id || ''); setGroupId(device.group_id || ''); } }, [open, device.id]);
  const query = q.trim().toLowerCase();
  const matches = (v) => !query || (v || '').toLowerCase().includes(query);
  const groupsForSite = (sid) => groups.filter((g) => g.site_id === sid);
  const visibleClients = clients.filter((c) => matches(c.name) || sites.some((s) => s.client_id === c.id && (matches(s.name) || groupsForSite(s.id).some((g) => matches(g.name)))));
  const chooseSite = (sid) => { setSiteId(sid); setGroupId(''); };
  const chooseGroup = (sid, gid) => { setSiteId(sid); setGroupId(gid); };
  const save = async () => { setBusy(true); try { await onSave({ siteId, groupId }); } finally { setBusy(false); } };
  const changed = (siteId || '') !== (device.site_id || '') || (groupId || '') !== (device.group_id || '');

  return (
    <Modal open={open} onClose={onClose} width="max-w-2xl">
      <div className="p-5 space-y-4">
        <div className="flex items-start gap-3">
          <div className="h-9 w-9 rounded-xl bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi"><Icon name="building" size={18} /></div>
          <div><div className="text-[15px] font-semibold text-ink">{t('nav.clients')}</div><div className="text-[12.5px] text-muted">{t('org.assign', { host: device.hostname })}</div></div>
        </div>
        <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('org.search')} autoFocus />
        <div className="rounded-xl border border-line max-h-80 overflow-y-auto scroll-area p-1">
          <button onClick={() => chooseSite('')} className={cx('w-full flex items-center gap-2 rounded-lg px-3 py-2 text-left text-[12.5px] transition', !siteId ? 'bg-brandsoft text-ink' : 'text-muted hover:bg-elevated/50')}><Icon name="close" size={13} />{t('devices.unassignedTitle')}</button>
          {visibleClients.map((c) => {
            const clientSites = sites.filter((s) => s.client_id === c.id && (matches(c.name) || matches(s.name) || groupsForSite(s.id).some((g) => matches(g.name))));
            return (
              <div key={c.id} className="mt-1">
                <div className="px-3 py-1.5 text-[10.5px] uppercase tracking-wide text-faint font-semibold flex items-center gap-1.5"><Icon name="building" size={12} />{c.name}</div>
                {clientSites.map((s) => {
                  const selectedSite = siteId === s.id && !groupId;
                  const siteGroups = groupsForSite(s.id).filter((g) => matches(c.name) || matches(s.name) || matches(g.name));
                  return (
                    <div key={s.id}>
                      <button onClick={() => chooseSite(s.id)} className={cx('w-full flex items-center gap-2 rounded-lg pl-6 pr-3 py-2 text-left text-[12.5px] transition', selectedSite ? 'bg-brandsoft text-ink' : 'text-muted hover:bg-elevated/50')}><Icon name="pin" size={13} /><span className="flex-1 truncate">{s.name}</span><span className="text-[10.5px] text-faint">{t('org.site')}</span></button>
                      {siteGroups.map((g) => (
                        <button key={g.id} onClick={() => chooseGroup(s.id, g.id)} className={cx('w-full flex items-center gap-2 rounded-lg pl-11 pr-3 py-1.5 text-left text-[12.5px] transition', groupId === g.id ? 'bg-brandsoft text-ink' : 'text-muted hover:bg-elevated/50')}><Icon name="building" size={12} /><span className="flex-1 truncate">{g.name}</span><span className="text-[10.5px] text-faint">{t('org.department')}</span></button>
                      ))}
                    </div>
                  );
                })}
              </div>
            );
          })}
          {visibleClients.length === 0 && <div className="px-3 py-8 text-center text-[12px] text-faint">{t('org.noMatches')}</div>}
        </div>
        <div className="flex items-center justify-end gap-2"><Button variant="ghost" onClick={onClose} disabled={busy}>{t('action.cancel')}</Button><Button variant="primary" loading={busy} disabled={!changed} onClick={save}>{t('org.save')}</Button></div>
      </div>
    </Modal>
  );
}

// DeviceNotes edits the device's identification fields: Description (shown in the
// device list — e.g. the user's name) and Note (a private observation, only here).
function DeviceNotes({ device }) {
  const { can } = useAuth();
  const toast = useToast();
  const editable = can('devices.manage');
  const [desc, setDesc] = useState(device.description || '');
  const [note, setNote] = useState(device.note || '');
  const [busy, setBusy] = useState(false);
  const dirty = desc !== (device.description || '') || note !== (device.note || '');

  const save = async () => {
    setBusy(true);
    try { await api.updateDevice(device.id, { description: desc, note }); toast.success(t('common.saved')); }
    catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); }
  };

  return (
    <div className="max-w-2xl space-y-4">
      <Field label={t('common.description')} hint={t('notes.descHint')}>
        <Input value={desc} onChange={(e) => setDesc(e.target.value)} disabled={!editable} placeholder={t('notes.descPlaceholder')} />
      </Field>
      <Field label={t('notes.note')} hint={t('notes.noteHint')}>
        <Textarea value={note} onChange={(e) => setNote(e.target.value)} disabled={!editable} rows={8} placeholder={t('notes.notePlaceholder')} />
      </Field>
      {editable
        ? <div className="flex justify-end"><Button variant="primary" loading={busy} disabled={!dirty} onClick={save}>{t('action.save')}</Button></div>
        : <div className="text-[12px] text-faint flex items-center gap-1.5"><Icon name="info" size={13} />{t('notes.needPerm')}</div>}
    </div>
  );
}

// RemoteViewer is the native remote-desktop viewer: it connects to the relay as
// the viewer peer and multiplexes video (JPEG frames), input, chat and file
// transfer over the one socket. Pairs with cmd/rmm-remote.
//   binary [0x01][tile-delta] screen frame  (agent -> viewer; see encoder.go)
//   binary [0x02][id][bytes]  file chunk     (both directions)
//   text   {"t":...}          input / chat / file control ({t:'kf'} = request keyframe)
const CH_VIDEO = 0x01, CH_FILE = 0x02;
const { RemoteCrypto, RemoteChat } = window;
function relayProtocols(ticket) {
  try {
    const auth = JSON.parse(sessionStorage.getItem('rmm-ai-auth') || 'null');
    if (auth?.token) return ['rmm-v1', 'rmm-ticket.' + ticket, 'rmm-auth.' + auth.token];
  } catch (e) {}
  return ['rmm-v1', 'rmm-ticket.' + ticket];
}

// Why a guest's session closed, by relay close code (internal/remote/guest.go).
const GUEST_CLOSE_REASONS = { 4410: 'replaced', 4411: 'removed', 4412: 'sponsor_left', 4413: 'expired' };
const SHARE_LIFETIMES = [15, 60, 240, 480, 1440];

// GuestRequests sits at the top of a technician's own session: guests waiting
// for this technician's decision on this device, and those already in. Only
// the technician who sent an invitation sees its guest here, and accepting
// needs this session open — which is why it lives in the viewer.
function GuestRequests({ deviceId, accept, sync }) {
  const toast = useToast();
  const q = useQuery(['remote-shares-pending', deviceId], () => api.pendingRemoteShares(deviceId), { poll: 3000 });
  const pending = q.data?.pending || [];
  const guests = q.data?.guests || [];
  useEffect(() => {
    if (q.data) sync(q.data.guests);
  }, [q.data]);
  const act = async (fn) => {
    try { await fn(); q.refetch(); }
    catch (e) { toast.error(t('guest.actionFailed'), e.message); }
  };
  if (!pending.length && !guests.length) return null;
  return (<>
    {pending.map((g) => (
      <div key={g.id} className="pointer-events-auto w-full rounded-lg border border-brand bg-card px-3.5 py-2.5 shadow-lg flex flex-wrap items-center gap-2.5 text-[12.5px] text-ink">
        <Icon name="bell" size={15} className="text-brandhi shrink-0" />
        <span className="flex-1 min-w-[180px]">{g.redeem_count > 1
          ? t('guest.wantsToRejoin', { name: g.guest_name, ip: g.guest_ip, mode: tEnum('guest.mode', g.mode) })
          : t('guest.wantsToJoin', { name: g.guest_name, ip: g.guest_ip, mode: tEnum('guest.mode', g.mode) })}</span>
        <Button size="sm" variant="primary" icon="approve" onClick={() => act(() => accept(g))}>{t('guest.accept')}</Button>
        <Button size="sm" variant="ghost" icon="reject" onClick={() => act(() => api.rejectRemoteShare(g.id))}>{t('guest.reject')}</Button>
      </div>
    ))}
    {guests.map((g) => (
      <div key={g.id} className="pointer-events-auto rounded-full border border-line2 bg-card px-3 py-1 shadow-sm flex items-center gap-2 text-[11.5px] text-ink">
        <span className={cx('h-2 w-2 rounded-full', g.connected ? 'bg-ok' : 'bg-faint')} />
        <span>{t(g.connected ? 'guest.chipConnected' : 'guest.chipWaiting', { name: g.guest_name, mode: tEnum('guest.mode', g.mode) })}</span>
        <button onClick={() => act(() => api.closeRemoteShare(g.id))} className="text-bad hover:underline">{t('guest.remove')}</button>
      </div>
    ))}
  </>);
}

// ShareAccessModal issues an invitation for a device and lists the caller's
// open ones. The link and the code are shown once: only their hashes are kept.
// How to read a device's key fingerprint on the device itself, per OS.
const FINGERPRINT_COMMAND = {
  windows: '& "$Env:ProgramData\\rmm-agent\\rmm-agent.exe" -state "$Env:ProgramData\\rmm-agent\\state.json" -fingerprint',
  darwin: 'sudo /usr/local/libexec/openrmm/rmm-agent -state /etc/rmm-agent/state.json -fingerprint',
  linux: 'sudo /usr/local/bin/rmm-agent -state /etc/rmm-agent/state.json -fingerprint',
};

// A device presented another encryption key than the pinned one, none, or is
// used by more than one machine. The server keeps it online and pauses only its
// native remote sessions. An administrator compares the fingerprint on the
// device, then approves exactly the key it presented, or keeps the pinned one.
function DeviceKeyReview({ device, canReview, onChanged }) {
  const toast = useToast();
  const issue = device.device_key_issue;
  const pending = device.pending_device_public_key || '';
  const [fps, setFps] = useState({ pinned: '', pending: '' });
  const [action, setAction] = useState(''); // '' | 'approve' | 'dismiss'
  const [checked, setChecked] = useState(false);
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    const show = (k) => (k ? RemoteCrypto.displayFingerprint(k).catch(() => '') : Promise.resolve(''));
    Promise.all([show(device.device_public_key), show(pending)]).then(([a, b]) => { if (live) setFps({ pinned: a, pending: b }); });
    return () => { live = false; };
  }, [device.device_public_key, pending]);
  useEffect(() => { setAction(''); setChecked(false); setReason(''); }, [issue, pending]);
  if (!issue) return null;
  const command = FINGERPRINT_COMMAND[device.os] || FINGERPRINT_COMMAND.linux;
  const approving = action === 'approve';
  const submit = async () => {
    setBusy(true);
    try {
      if (approving) {
        await api.approveDeviceKey(device.id, pending, reason.trim());
        toast.success(t('devkey.approvedToast'));
      } else {
        await api.dismissDeviceKeyIssue(device.id, reason.trim());
        toast.success(t('devkey.dismissedToast'));
      }
      setAction('');
      onChanged?.();
    } catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); }
  };
  return (
    <div className="mt-3 rounded-xl border border-warn/40 bg-warn/10 p-3 text-[12.5px] text-ink" data-testid="device-key-review">
      <div className="flex items-start gap-2">
        <Icon name="alert" size={15} className="text-warn mt-0.5 shrink-0" />
        <div className="flex-1 min-w-0 space-y-1.5">
          <div className="font-semibold">{t('devkey.title.' + issue)}</div>
          <div className="text-muted leading-relaxed">{t('devkey.body.' + issue)} {t('devkey.paused')}</div>
          <div className="grid grid-cols-[auto,1fr] gap-x-3 gap-y-0.5">
            {fps.pinned && <><span className="text-faint">{t('devkey.pinned')}</span><span className="font-mono" data-testid="device-key-pinned">{fps.pinned}</span></>}
            {fps.pending && <><span className="text-faint">{t('devkey.presented')}</span><span className="font-mono" data-testid="device-key-pending">{fps.pending}</span></>}
          </div>
          {device.device_key_issue_seen_at && <div className="text-faint">{t('devkey.seen', {
            when: timeAgo(device.device_key_issue_seen_at), ip: device.device_key_issue_ip || '—',
            version: device.device_key_issue_version || '—', count: device.device_key_issue_count || 1,
          })}</div>}
          <div className="text-faint">{t('devkey.howToCheck')}</div>
          <code className="block rounded-lg bg-elevated/60 px-2 py-1 font-mono text-[11.5px] break-all">{command}</code>
          {canReview && (
            <div className="flex gap-2 pt-1 flex-wrap">
              {issue === 'changed' && pending && <Button size="sm" variant="primary" onClick={() => setAction('approve')}>{t('devkey.approve')}</Button>}
              <Button size="sm" variant="ghost" onClick={() => setAction('dismiss')}>{t('devkey.dismiss')}</Button>
            </div>
          )}
        </div>
      </div>
      <Modal open={!!action} onClose={() => { if (!busy) setAction(''); }} width="max-w-md">
        <div className="p-5 space-y-3">
          <div className="text-[15px] font-semibold text-ink">{t(approving ? 'devkey.approveTitle' : 'devkey.dismissTitle')}</div>
          <div className="text-[13px] text-muted leading-relaxed">{approving ? t('devkey.approveBody') : t('devkey.dismissBody.' + issue)}</div>
          {approving && <div className="font-mono text-[13px] text-ink">{fps.pending}</div>}
          {approving && (
            <label className="flex items-start gap-2 text-[12.5px] text-ink">
              <input type="checkbox" checked={checked} onChange={(e) => setChecked(e.target.checked)} className="mt-0.5" data-testid="device-key-checked" />
              <span>{t('devkey.checked')}</span>
            </label>
          )}
          <Field label={t('devkey.reason')}><Input value={reason} onChange={(e) => setReason(e.target.value)} maxLength={200} data-testid="device-key-reason" /></Field>
          <div className="flex justify-end gap-2 pt-1">
            <Button variant="ghost" onClick={() => setAction('')} disabled={busy}>{t('action.cancel')}</Button>
            <Button variant="primary" loading={busy} disabled={!reason.trim() || (approving && !checked)} onClick={submit} data-testid="device-key-submit">
              {t(approving ? 'devkey.approve' : 'devkey.dismiss')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  );
}

// This browser remembered a device's key and refuses another one. When an
// administrator approved the new key on the server, show both fingerprints and
// who approved it, and continue only if the technician accepts. A key the
// server did not record as approved is refused, as before.
function useDeviceKeyChange() {
  const [prompt, setPrompt] = useState(null);
  const check = async (deviceId, deviceKey) => {
    if (RemoteCrypto.deviceIdentity(deviceId, deviceKey)) return true;
    const known = RemoteCrypto.knownDeviceKey(deviceId);
    if (!known || !deviceKey) return false;
    let d = null;
    try { d = await api.getDevice(deviceId); } catch (e) { return false; }
    if (!d || d.device_public_key !== deviceKey || !d.device_key_changed_by || d.device_key_issue) return false;
    let before, after;
    try {
      [before, after] = await Promise.all([RemoteCrypto.displayFingerprint(known), RemoteCrypto.displayFingerprint(deviceKey)]);
    } catch {
      return false;
    }
    const accepted = await new Promise((resolve) => setPrompt({ before, after, by: d.device_key_changed_by, at: d.device_key_changed_at, resolve }));
    setPrompt(null);
    return accepted && RemoteCrypto.rememberDeviceKey(deviceId, deviceKey, known);
  };
  const element = (
    <Modal open={!!prompt} onClose={() => prompt?.resolve(false)} width="max-w-md">
      {prompt && (
        <div className="p-5 space-y-3" data-testid="device-key-change">
          <div className="text-[15px] font-semibold text-ink">{t('viewer.keyChangeTitle')}</div>
          <div className="text-[13px] text-muted leading-relaxed">{t('viewer.keyChangeBody', { who: prompt.by, when: prompt.at ? timeAgo(prompt.at) : '—' })}</div>
          <div className="grid grid-cols-[auto,1fr] gap-x-3 gap-y-1 text-[12.5px]">
            <span className="text-faint">{t('viewer.keyChangeOld')}</span><span className="font-mono text-ink">{prompt.before}</span>
            <span className="text-faint">{t('viewer.keyChangeNew')}</span><span className="font-mono text-ink">{prompt.after}</span>
          </div>
          <div className="flex justify-end gap-2 pt-1">
            <Button variant="ghost" onClick={() => prompt.resolve(false)}>{t('action.cancel')}</Button>
            <Button variant="primary" onClick={() => prompt.resolve(true)} data-testid="device-key-change-accept">{t('viewer.keyChangeAccept')}</Button>
          </div>
        </div>
      )}
    </Modal>
  );
  return [check, element];
}

function ShareAccessModal({ open, onClose, device }) {
  const toast = useToast();
  const [checkKey, keyChangePrompt] = useDeviceKeyChange();
  const [mode, setMode] = useState('view');
  const [minutes, setMinutes] = useState('60');
  // A guest who closes the page may come back with the same link and code
  // until the invitation expires, and you approve each time, unless you ask
  // for a link that works only once.
  const [singleUse, setSingleUse] = useState(false);
  const [busy, setBusy] = useState(false);
  const [issued, setIssued] = useState(null); // { link, code, expires_at, mode }
  const listQ = useQuery(['remote-shares', device.id, open], () => open ? api.listRemoteShares(device.id) : Promise.resolve({ shares: [] }), { poll: open ? 5000 : 0 });
  useEffect(() => { if (open) { setIssued(null); setMode('view'); setMinutes('60'); setSingleUse(false); } }, [open, device.id]);
  const create = async () => {
    setBusy(true);
    try {
      if (!(await checkKey(device.id, device.device_public_key))) throw new Error(t('viewer.deviceKeyChanged'));
      if (device.device_public_key && !globalThis.crypto?.subtle) throw new Error(t('viewer.encryptionFailed'));
      const r = await api.createRemoteShare(device.id, { mode, minutes: Number(minutes), reusable: !singleUse });
      const abort = (msg) => { api.closeRemoteShare(r.share.id).catch(() => {}); throw new Error(msg); };
      if (!(await checkKey(device.id, r.device_public_key))) abort(t('viewer.deviceKeyChanged'));
      if (r.device_public_key && !globalThis.crypto?.subtle) abort(t('viewer.encryptionFailed'));
      const pin = r.device_public_key ? '.' + await RemoteCrypto.fingerprint(r.device_public_key) : '';
      const link = new URL((window.__BASE_PATH__ || '/') + 'join', location.origin).toString() + '#' + r.token + pin;
      setIssued({ link, code: r.code, expires_at: r.share.expires_at, mode: r.share.mode, reusable: r.share.reusable });
      listQ.refetch();
      toast.success(t('share.created'));
    } catch (e) {
      toast.error(t('share.failed'), e.code === 'guest_access_disabled' ? t('share.disabled') : e.code === 'remote_device_key_issue' ? t('viewer.deviceKeyIssue') : e.message);
    } finally { setBusy(false); }
  };
  const close = async (id) => {
    try { await api.closeRemoteShare(id); listQ.refetch(); }
    catch (e) { toast.error(t('guest.actionFailed'), e.message); }
  };
  const shares = listQ.data?.shares || [];
  return (
    <>
    <Modal open={open} onClose={onClose} width="max-w-xl">
      <div className="p-5 space-y-4">
        <div className="flex items-start gap-3">
          <div className="h-9 w-9 rounded-xl bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi"><Icon name="users" size={18} /></div>
          <div><div className="text-[15px] font-semibold text-ink">{t('share.title')}</div><div className="text-[12.5px] text-muted">{t('share.subtitle', { host: device.hostname })}</div></div>
        </div>
        {issued ? (
          <div className="space-y-3 rounded-xl border border-brand/30 bg-brandsoft/40 p-4">
            <Field label={t('share.link')}>
              <div className="flex gap-1.5"><Input readOnly value={issued.link} className="mono text-[11.5px]" onFocus={(e) => e.target.select()} /><CopyButton value={issued.link} /></div>
            </Field>
            <Field label={t('share.code')}>
              <div className="flex items-center gap-2"><span className="mono text-[22px] tracking-[0.3em] text-ink">{issued.code}</span><CopyButton value={issued.code} /></div>
            </Field>
            <div className="text-[12px] text-muted">{tEnum('guest.mode', issued.mode)} · {t('share.expires', { when: fmtTime(issued.expires_at) })} · {issued.reusable ? t('share.reusableOn') : t('share.singleUse')}</div>
            <div className="flex items-start gap-2 text-[12px] text-warn"><Icon name="info" size={14} className="shrink-0 mt-0.5" /><span>{t('share.onceWarning')}</span></div>
            <div className="text-[12px] text-muted">{t('share.acceptHint')}</div>
          </div>
        ) : (
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t('share.mode')}>
              <Select value={mode} onChange={(e) => setMode(e.target.value)}>
                <option value="view">{tEnum('guest.mode', 'view')}</option>
                <option value="control">{tEnum('guest.mode', 'control')}</option>
              </Select>
            </Field>
            <Field label={t('share.validFor')}>
              <Select value={minutes} onChange={(e) => setMinutes(e.target.value)}>
                {SHARE_LIFETIMES.map((m) => <option key={m} value={String(m)}>{tEnum('share.minutes', m)}</option>)}
              </Select>
            </Field>
            <label className="sm:col-span-2 flex items-start gap-2.5 cursor-pointer">
              <Toggle checked={singleUse} onChange={setSingleUse} />
              <span><span className="block text-[12.5px] text-ink">{t('share.singleUseOption')}</span><span className="block text-[11.5px] text-muted">{t('share.singleUseHint')}</span></span>
            </label>
          </div>
        )}
        <div>
          <div className="text-[11px] uppercase tracking-wide text-faint font-semibold mb-1.5">{t('share.open')}</div>
          {shares.length === 0 && <div className="text-[12px] text-faint">{t('share.none')}</div>}
          {shares.map((s) => (
            <div key={s.id} className="flex items-center gap-2 border-b border-line py-1.5 text-[12px]">
              <span className="text-ink">{s.guest_name || tEnum('guest.mode', s.mode)}</span>
              <span className="text-[11px] px-1.5 py-0.5 rounded-sm bg-elevated text-muted">{tEnum('share.status', s.status)}</span>
              {!s.reusable && <span className="text-[11px] px-1.5 py-0.5 rounded-sm bg-elevated text-muted">{t('share.singleUse')}</span>}
              <span className="text-faint">{t('share.expires', { when: fmtTime(s.expires_at) })}</span>
              <button onClick={() => close(s.id)} className="ml-auto text-bad hover:underline">{s.status === 'accepted' ? t('guest.remove') : t('share.revoke')}</button>
            </div>
          ))}
        </div>
        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>{t('action.close')}</Button>
          {!issued && <Button variant="primary" icon="link" loading={busy} onClick={create}>{t('share.create')}</Button>}
        </div>
      </div>
    </Modal>
    {keyChangePrompt}
    </>
  );
}

// GuestJoinScreen opens /join#<token> or /join#<token>.<device fingerprint>, for
// someone with no account: name and code, then a wait for the technician, then
// the reduced viewer. The token leaves the address bar at once; after the code
// is accepted the page holds only the guest's own credential, for this tab.
const GUEST_STORE = 'rmm-guest';
// useStoredTheme is the console's theme on a page outside the console shell:
// the same saved choice (rmm-theme), applied to the document as Shell does.
function useStoredTheme() {
  const [theme, setTheme] = useState(() => { try { return localStorage.getItem('rmm-theme') || 'dark'; } catch (e) { return 'dark'; } });
  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark');
    document.documentElement.classList.toggle('light', theme === 'light');
    try { localStorage.setItem('rmm-theme', theme); } catch (e) {}
  }, [theme]);
  return [theme, () => setTheme((v) => (v === 'dark' ? 'light' : 'dark'))];
}

// ThemeButton switches the console between dark and light. The guest pages have
// no top bar to carry the console's own switch.
function ThemeButton({ theme, onToggle, className }) {
  const label = theme === 'dark' ? t('app.lightMode') : t('app.darkMode');
  return (
    <button onClick={onToggle} title={label} aria-label={label}
      className={cx('h-8 w-8 shrink-0 flex items-center justify-center rounded-lg border border-line2 bg-raised text-muted hover:text-ink transition', className)}>
      <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={15} />
    </button>
  );
}

function GuestJoinScreen() {
  const [theme, onToggleTheme] = useStoredTheme();
  const [[token, fingerprint = '', extra]] = useState(() => (location.hash || '').replace(/^#/, '').split('.'));
  const [saved, setSaved] = useState(() => { try { return token ? null : JSON.parse(sessionStorage.getItem(GUEST_STORE) || 'null'); } catch (e) { return null; } });
  const [phase, setPhase] = useState(saved ? 'waiting' : (token && extra === undefined && (!fingerprint || /^[A-Za-z0-9_-]{22}$/.test(fingerprint)) ? 'loading' : 'invalid'));
  const [technician, setTechnician] = useState(saved?.technician || '');
  const [mode, setMode] = useState(saved?.mode || 'view');
  const [name, setName] = useState('');
  const [code, setCode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [ended, setEnded] = useState('');
  useEffect(() => {
    if (location.hash) {
      history.replaceState(null, '', location.pathname + location.search);
      try {
        RemoteChat.forget(JSON.parse(sessionStorage.getItem(GUEST_STORE) || 'null')?.requestId);
        sessionStorage.removeItem(GUEST_STORE);
      } catch (e) {}
    }
  }, []);
  useEffect(() => {
    if (phase !== 'loading') return;
    api.guest.lookup(token).then((r) => { setTechnician(r.technician); setMode(r.mode); setPhase('form'); }).catch(() => setPhase('invalid'));
  }, [phase]);
  const remember = (s) => { setSaved(s); try { s ? sessionStorage.setItem(GUEST_STORE, JSON.stringify(s)) : sessionStorage.removeItem(GUEST_STORE); } catch (e) {} };
  const finish = (reason) => {
    try { RemoteChat.forget(saved?.requestId); } catch (e) {}
    remember(null); setEnded(reason); setPhase('ended');
  };
  const submit = async (e) => {
    e.preventDefault();
    setBusy(true); setError('');
    try {
      if (fingerprint && !globalThis.crypto?.subtle) { setError(t('viewer.encryptionFailed')); return; }
      const keys = fingerprint ? await RemoteChat.guestKeys() : null;
      const r = await api.guest.join(token, code.trim(), name.trim(), keys?.publicKeys);
      remember({ credential: r.guest_credential, technician: r.technician, mode: r.mode, requestId: r.request_id, fingerprint, keys });
      setTechnician(r.technician); setMode(r.mode); setPhase('waiting');
    } catch (err) {
      if (err.code === 'link_invalid') setPhase('invalid');
      else setError(err.code === 'wrong_code' ? t('guest.wrongCode') : err.code === 'name_required' ? t('guest.nameRequired') : err.message);
    } finally { setBusy(false); }
  };
  // While waiting, and while the technician is away, ask for the decision.
  useEffect(() => {
    if (!saved || (phase !== 'waiting' && phase !== 'paused')) return;
    let stopped = false;
    const tick = async () => {
      try {
        const st = await api.guest.status(saved.credential);
        if (stopped) return;
        if (st.status === 'accepted') setPhase(st.sponsor_present ? 'viewer' : 'paused');
        else if (st.status !== 'pending') finish(st.status);
      } catch (err) { if (!stopped && err.status === 401) finish('ended'); }
    };
    tick();
    const id = setInterval(tick, 3000);
    return () => { stopped = true; clearInterval(id); };
  }, [phase, saved && saved.credential]);
  const onEnd = (reason) => {
    // The technician stepped away, or the device dropped offline: wait for
    // either to come back while the invitation lasts.
    if (reason === 'sponsor_left' || reason === 'sponsor_absent' || reason === 'device_unavailable') setPhase('paused');
    else if (reason === 'share_expired' || reason === 'expired') finish('expired');
    else if (reason === 'replaced') finish('replaced');
    else finish('ended');
  };
  const guest = useMemo(() => saved ? { ...saved, control: saved.mode === 'control', broker: (viewerKey) => api.guest.session(saved.credential, viewerKey), onEnd } : null, [saved]);

  if (phase === 'viewer' && guest) {
    return <RemoteViewer deviceId="" hostname={t('guest.sharedBy', { tech: technician })} os="" guest={guest} theme={theme} onToggleTheme={onToggleTheme} onClose={() => finish('left')} />;
  }
  return (
    <div className="min-h-full flex items-center justify-center p-4">
      <div className="w-full max-w-sm rounded-2xl border border-line bg-panel p-6 shadow-2xl space-y-4">
        <div className="flex items-center gap-2.5"><BrandMark size={28} /><span className="text-[15px] font-semibold text-ink">{t('guest.title')}</span><ThemeButton theme={theme} onToggle={onToggleTheme} className="ml-auto" /></div>
        {phase === 'loading' && <div className="flex justify-center py-6"><Spinner size={20} /></div>}
        {phase === 'invalid' && <>
          <div className="text-[14px] font-semibold text-ink">{t('guest.invalidTitle')}</div>
          <p className="text-[12.5px] text-muted">{t('guest.invalidBody')}</p>
        </>}
        {phase === 'form' && (
          <form onSubmit={submit} className="space-y-3">
            <p className="text-[12.5px] text-muted">{t(mode === 'control' ? 'guest.invitedControl' : 'guest.invitedView', { tech: technician })}</p>
            <Field label={t('guest.name')}><Input value={name} onChange={(e) => setName(e.target.value)} maxLength={60} autoFocus autoComplete="name" /></Field>
            <Field label={t('guest.code')} hint={t('guest.codeHint', { tech: technician })}><Input value={code} onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))} inputMode="numeric" autoComplete="one-time-code" className="mono tracking-[0.3em]" /></Field>
            {error && <div className="text-[12px] text-bad">{error}</div>}
            <Button type="submit" variant="primary" className="w-full" loading={busy} disabled={!name.trim() || code.length !== 6}>{t('guest.join')}</Button>
          </form>
        )}
        {(phase === 'waiting' || phase === 'paused') && <>
          <div className="flex items-center gap-2.5"><Spinner size={16} /><span className="text-[14px] font-semibold text-ink">{t(phase === 'paused' ? 'guest.pausedTitle' : 'guest.waitingTitle', { tech: technician })}</span></div>
          <p className="text-[12.5px] text-muted">{t(phase === 'paused' ? 'guest.pausedBody' : 'guest.waitingBody', { tech: technician })}</p>
          <Button variant="secondary" className="w-full" onClick={() => finish('left')}>{t('guest.leave')}</Button>
        </>}
        {phase === 'ended' && <>
          <div className="text-[14px] font-semibold text-ink">{t('guest.endedTitle')}</div>
          <p className="text-[12.5px] text-muted">{tEnum('guest.ended', ended || 'ended')}</p>
        </>}
      </div>
    </div>
  );
}
window.GuestJoinScreen = GuestJoinScreen;
// guest, when set, makes this the reduced viewer of someone a technician let in
// (GuestJoinScreen). The guest policy applies at the endpoint for encrypted
// sessions. The viewer hides file, clipboard, shortcut, and input-lock controls,
// and only sends mouse and keyboard events when the guest has control.
function RemoteViewer({ deviceId, hostname, os, filesOnly, onClose, guest, theme, onToggleTheme }) {
  const toast = useToast();
  const [checkKey, keyChangePrompt] = useDeviceKeyChange();
  const auth = useAuth() || { can: () => false };
  const can = auth.can;
  const guestRef = useRef(guest); guestRef.current = guest;
  const isGuest = !!guest;
  const control = !guest || !!guest.control;
  const allowFiles = !isGuest && (filesOnly || can('devices.files'));
  const isWin = os ? /^win/i.test(os) : true; // unknown host => Windows-style (legacy)
  const isMac = /darwin|macos|mac os/i.test(os || '');
  const shortcutLabel = isMac ? '⌘⌥Esc' : 'Ctrl+Alt+Delete';
  const canLock = !isGuest && (isWin || /linux/i.test(os || '')); // input lock: Windows + Linux (not macOS)
  const viewerRef = useRef(null);
  const canvasRef = useRef(null);
  const wsRef = useRef(null);
  const dlRef = useRef({});   // active downloads: id -> { name, chunks: [] }
  const tidRef = useRef(0);
  const openedFilesRef = useRef(false);
  const fileInputRef = useRef(null);
  const [status, setStatus] = useState('connecting');
  const [encrypted, setEncrypted] = useState(false);
  const [chatKid, setChatKid] = useState('');
  const [chatRekeying, setChatRekeying] = useState(false);
  const roomRef = useRef(null);
  const [chat, setChat] = useState([]); // { from: 'tech'|'user', text }
  // The panel follows new lines, unless the reader scrolled up to read back:
  // then it stays where they are until they return to the bottom.
  const chatBoxRef = useRef(null);
  const chatStickRef = useRef(true);
  const [draft, setDraft] = useState('');
  const [fb, setFb] = useState(null); // file browser: null=closed; else { path, entries|null }
  const [fbSel, setFbSel] = useState([]); // selected entry names
  const [fbClip, setFbClip] = useState(null); // { op:'copy'|'cut', base, names }
  const [pathEdit, setPathEdit] = useState(''); // editable address bar
  useEffect(() => { if (fb) setPathEdit(fb.path); }, [fb && fb.path]);
  const [uac, setUac] = useState(false); // UAC prompts moved to the interactive desktop
  const [locked, setLocked] = useState(false); // host's physical keyboard/mouse blocked (Windows)
  const [ver, setVer] = useState(null);  // running sidecar version (staleness check)
  const [hostUser, setHostUser] = useState(''); // the account signed in at the machine (sidecar 0.18+)
  const [cad, setCad] = useState({ available: false, reason: t('viewer.waitingModule') });
  const [monitors, setMonitors] = useState({ list: [], selected: 0, all: true }); // host displays; empty unless there are two or more
  const [frameSize, setFrameSize] = useState({ width: 0, height: 0 });
  const [scale, setScale] = useState('fit');
  const [fullscreen, setFullscreen] = useState(false);
  const [notice, setNotice] = useState(null); // host-side notice (e.g. Wayland can't be captured)
  // One desktop session per operator per device: 'active' when this tab was
  // refused because another has it, 'replaced' when another tab took it over.
  // Either way this tab stops reconnecting until the operator chooses.
  const [conflict, setConflict] = useState(null);
  const takeOverRef = useRef(() => {});
  const retryConnectRef = useRef(() => {});
  // End-user remote access approval state:
  // null | { state: 'pending'|'denied'|'timeout'|'no_user'|'unsupported'|'ended', remainingSec?, message? }
  const [approval, setApproval] = useState(null);
  // The user approved this session: they can end it, so their input stays free.
  const [approvalGated, setApprovalGated] = useState(false);
  const approvalTerminalRef = useRef(false);
  const approvalPendingRef = useRef(false);
  const approvalBlockedRef = useRef(false);
  useEffect(() => { approvalBlockedRef.current = !!approval; }, [approval]);
  useEffect(() => {
    if (approval?.state !== 'pending') return;
    const timer = setInterval(() => {
      setApproval((cur) => cur && cur.state === 'pending'
        ? { ...cur, remainingSec: Math.max(0, (cur.remainingSec || 0) - 1) } : cur);
    }, 1000);
    return () => clearInterval(timer);
  }, [approval?.state]);
  const [chatOpen, setChatOpen] = useState(!guest); // side chat panel visible
  useEffect(() => {
    const box = chatBoxRef.current;
    if (box && chatStickRef.current) box.scrollTop = box.scrollHeight;
  }, [chat, chatOpen]);
  const [unread, setUnread] = useState(0);
  const openRef = useRef(true);
  const noticeRef = useRef(null); // last notice toasted, so a reconnect loop doesn't repeat it
  const captureErrorRef = useRef(null); // the capture problem the endpoint last reported, so a later hello can retract it
  useEffect(() => { openRef.current = chatOpen; if (chatOpen) setUnread(0); }, [chatOpen]);

  const nextId = () => (tidRef.current = (tidRef.current + 1) & 0xff);
  const sendJSON = (o) => { const ws = wsRef.current; if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); };
  const appendChat = (line) => {
    setChat((lines) => [...lines, line]);
    if (!openRef.current) setUnread((n) => n + 1);
  };
  const setRoom = (room) => { roomRef.current = room; setChatKid(room?.kid || ''); };
  const rotateChatRoom = async (ws, guests, pending) => {
    if (ws.rotatingChat || ws.readyState !== 1) throw new Error(t('viewer.encryptedChatPending'));
    ws.rotatingChat = true;
    setChatRekeying(true);
    setRoom(null);
    const ensureAttached = () => {
      if (ws !== wsRef.current || ws.readyState !== 1) throw new Error(t('viewer.encryptedChatPending'));
    };
    try {
      const accepted = guests.filter((entry) => entry.status === 'accepted');
      const { agentID, deviceKey } = ws.identity;
      const room = await RemoteChat.create(agentID, deviceKey);
      room.members = new Map(accepted.map((entry) => [entry.id, entry.redeem_count]));
      room.generation = (ws.chatGeneration || 0) + 1;
      ws.chatGeneration = room.generation;
      room.cursor = 0;
      for (const entry of accepted) {
        if (!entry.guest_public_key || !entry.guest_sign_key) throw new Error(t('viewer.encryptionFailed'));
        const payload = await RemoteChat.wrap(room, entry);
        ensureAttached();
        await api.setRemoteShareChatKey(entry.id, { ...payload, redeem_count: entry.redeem_count });
      }
      if (pending) {
        if (!pending.guest_public_key || !pending.guest_sign_key) throw new Error(t('viewer.encryptionFailed'));
        const payload = await RemoteChat.wrap(room, pending);
        ensureAttached();
        await api.acceptRemoteShare(pending.id, { ...payload, redeem_count: pending.redeem_count });
        room.members.set(pending.id, pending.redeem_count);
      }
      ensureAttached();
      ws.send(JSON.stringify({ t: 'chat_init', kid: room.kid, k: RemoteCrypto.encode(room.material), tech_pub: room.techPub }));
      setRoom(room);
      if (room.members.size) ws.exchangeChat?.(room).catch(() => {});
    } finally {
      ws.rotatingChat = false;
      if (ws === wsRef.current) setChatRekeying(false);
    }
  };

  const acceptGuest = async (guestShare) => {
    const ws = wsRef.current;
    if (!ws?.encrypted) return api.acceptRemoteShare(guestShare.id);
    const shares = await api.pendingRemoteShares(deviceId);
    if (ws !== wsRef.current) throw new Error(t('viewer.encryptedChatPending'));
    await rotateChatRoom(ws, shares.guests, guestShare);
  };

  // The person at the endpoint is told in its chat window when a guest comes
  // in: once per admission, when the server reports the guest connected (an
  // invitation alone, or a guest still waiting, says nothing). A guest who
  // rejoins is admitted again, so is announced again.
  const announcedGuestsRef = useRef(new Set());
  const announceGuests = (guests) => {
    if (wsRef.current?.readyState !== 1) return;
    for (const entry of guests) {
      const key = entry.id + ':' + entry.redeem_count;
      if (!entry.connected || announcedGuestsRef.current.has(key)) continue;
      announcedGuestsRef.current.add(key);
      sendJSON({ t: 'guest_joined', name: entry.guest_name });
    }
  };

  const syncGuestRooms = (guests) => {
    const ws = wsRef.current;
    if (!ws?.encrypted || ws.readyState !== 1 || ws.rotatingChat) return;
    const room = roomRef.current;
    const accepted = guests.filter((entry) => entry.status === 'accepted');
    if (room && accepted.length === room.members.size && accepted.every((entry) =>
      room.members.get(entry.id) === entry.redeem_count && entry.chat_key_id === room.kid)) return;
    if (!room && !accepted.length) return;
    rotateChatRoom(ws, accepted).catch(() => {}); // Retry using the next authoritative roster.
  };

  useEffect(() => {
    const changed = () => setFullscreen(document.fullscreenElement === viewerRef.current);
    document.addEventListener('fullscreenchange', changed);
    return () => document.removeEventListener('fullscreenchange', changed);
  }, []);

  const toggleFullscreen = async () => {
    try {
      if (document.fullscreenElement === viewerRef.current) await document.exitFullscreen();
      else if (viewerRef.current?.requestFullscreen) await viewerRef.current.requestFullscreen();
    } catch (e) {
      toast.error(t('viewer.fullscreenFailed'), e.message || t('viewer.fullscreenDenied'));
    }
  };

  useEffect(() => {
    const cv = canvasRef.current;
    let stopped = false, retries = 0;

    const onMsg = (ev) => {
      if (typeof ev.data === 'string') {
        const m = JSON.parse(ev.data);
        if (m.t === 'chat_init_ack') {
          const ws = wsRef.current;
          const room = roomRef.current;
          if (ws?.encrypted && !isGuest && room?.kid === m.kid) {
            RemoteChat.userCert(room, m.user_pub).then((cert) => {
              if (room === roomRef.current && ws === wsRef.current && ws.readyState === 1) {
                ws.send(JSON.stringify({ t: 'chat_user_cert', kid: room.kid, cert }));
              }
            }).catch(() => {});
          }
        }
        else if (m.t === 'chat_group' && !isGuest && wsRef.current?.encrypted) {
          const ws = wsRef.current;
          const room = roomRef.current;
          if (room?.members.size && m.envelope?.kid === room.kid) {
            ws.exchangeChat?.(room, m.envelope, 'user').catch(() => {});
          }
        }
        else if (m.t === 'consent_pending') {
          const sec = Number(m.remaining_sec ?? m.timeout_sec ?? 600);
          approvalPendingRef.current = true;
          approvalBlockedRef.current = true;
          setStatus('awaiting_approval');
          setApproval({ state: 'pending', remainingSec: Math.max(0, Math.round(sec)), timeoutSec: Number(m.timeout_sec || 600) });
        }
        else if (m.t === 'consent_result') {
          approvalPendingRef.current = false;
          if (m.decision === 'approved') {
            approvalTerminalRef.current = false;
            approvalBlockedRef.current = false;
            setApproval(null);
            setStatus('streaming');
            try { wsRef.current?.send(JSON.stringify({ t: 'kf' })); } catch (e) {}
          } else {
            approvalTerminalRef.current = true;
            approvalBlockedRef.current = true;
            const st = ['denied', 'timeout', 'no_user', 'unsupported'].includes(m.decision) ? m.decision : 'denied';
            setApproval({ state: st, message: m.text || '' });
            setStatus('closed');
          }
        }
        else if (m.t === 'hello') {
          setVer(m.v);
          setHostUser(m.user || '');
          approvalPendingRef.current = false;
          approvalBlockedRef.current = false;
          setApproval((cur) => cur?.state === 'pending' ? null : cur);
          setStatus((cur) => cur === 'awaiting_approval' ? 'streaming' : cur);
          setCad({ available: !!m.cad, reason: m.cad_error || (m.cad ? '' : t('viewer.updateModule')) });
          // A capture the endpoint cannot perform is the black screen this
          // viewer would otherwise show without explanation.
          if (m.capture_error) { captureErrorRef.current = m.capture_error; setNotice(m.capture_error); if (noticeRef.current !== m.capture_error) { noticeRef.current = m.capture_error; toast.error(t('viewer.captureBlocked'), m.capture_error); } }
          // A later hello without it means the permission arrived mid-session;
          // leaving the old banner up would contradict the picture beneath it.
          else if (window.RemoteInput.staleCaptureNotice(noticeRef.current, captureErrorRef.current, m)) { captureErrorRef.current = null; noticeRef.current = null; setNotice(null); }
        }
        else if (m.t === 'notice') { if (m.text) { setNotice(m.text); if (noticeRef.current !== m.text) { noticeRef.current = m.text; toast.info(t('viewer.remoteNotice'), m.text); } } else { noticeRef.current = null; setNotice(null); } }
        // The endpoint's clipboard, mirrored while the session is open, so a copy
        // on the remote screen can be pasted on this machine. Writing can be
        // refused by the browser when the tab is not focused; that is a missed
        // update, not an error worth interrupting the session for.
        else if (m.t === 'clip') {
          const text = window.RemoteInput.incomingClipText(m);
          if (text && navigator.clipboard?.writeText) { navigator.clipboard.writeText(text).catch(() => {}); }
        }
        // Lines from the person at the machine, and — carried over by the server
        // from the other sessions on this device — from the technician and
        // their guests (internal/api/api_guest_chat.go).
        else if (m.t === 'chat' && (!wsRef.current?.encrypted || (!isGuest && m.from === 'user'))) appendChat({ from: m.from, name: m.name, text: m.text });
        else if (m.t === 'cad') { if (m.ok) { if (isMac) setCad({ available: true, reason: '' }); toast.info(t('viewer.shortcutSent'), `${hostname}: ${shortcutLabel}`); } else toast.error(t('viewer.shortcutFailed'), m.err || t('viewer.shortcutRejected')); }
        else if (m.t === 'paste') { if (m.ok && isMac) setCad({ available: true, reason: '' }); else if (!m.ok) toast.error(t('viewer.pasteFailed'), m.err || t('viewer.pasteRejected')); }
        else if (m.t === 'monitors') setMonitors({ list: m.list || [], selected: m.selected || 0, all: m.all !== false })
        else if (allowFiles && m.t === 'flist') setFb({ path: m.path, entries: m.entries || [] });
        else if (m.t === 'uac') { setUac(!!m.enabled); if (m.err) toast.error(t('viewer.uacFailed'), m.err); }
        else if (m.t === 'inputlocked') { setLocked(!!m.enabled); if (m.err) toast.error(t('viewer.lockFailed'), m.err); }
        else if (allowFiles && m.t === 'fmeta') dlRef.current[m.id] = { name: m.name, chunks: [] };
        else if (allowFiles && m.t === 'fend') {
          const d = dlRef.current[m.id];
          if (d && d.chunks) { saveBlob(new Blob(d.chunks), d.name); toast.success(t('viewer.downloaded'), d.name); delete dlRef.current[m.id]; }
        } else if (allowFiles && m.t === 'ferr') toast.error(t('viewer.transferFailed'), m.err || '');
        return;
      }
      const bytes = new Uint8Array(ev.data);
      if (bytes[0] === CH_VIDEO) {
        drawVideo(ev.data);
      } else if (allowFiles && bytes[0] === CH_FILE) {
        const d = dlRef.current[bytes[1]];
        if (d) d.chunks.push(ev.data.slice(2));
      }
    };

    // drawVideo composites a tile-delta frame (see cmd/rmm-remote/encoder.go):
    //   [1] flags  [2] frameW  [2] frameH  [2] tileCount
    //   per tile:  [2] x [2] y [2] w [2] h [4] jpegLen [jpeg…]
    // Only changed tiles arrive; a keyframe covers the whole screen (one tile,
    // or horizontal stripes). Tiles DECODE in parallel but PAINT in frame order
    // (drawChain): a slow whole-screen keyframe decode must never finish after —
    // and overwrite — newer delta tiles, or fresh content (e.g. a login field
    // that was just clicked/typed into) "vanishes" under the stale keyframe.
    let drawChain = Promise.resolve();
    const drawVideo = (buf) => {
      if (buf.byteLength < 8) return;
      const dv = new DataView(buf, 1);
      const fw = dv.getUint16(1), fh = dv.getUint16(3), n = dv.getUint16(5);
      let p = 7;
      const jobs = [];
      for (let i = 0; i < n; i++) {
        if (p + 12 > dv.byteLength) break;
        const x = dv.getUint16(p), y = dv.getUint16(p + 2);
        const len = dv.getUint32(p + 8);
        p += 12;
        const jpg = buf.slice(1 + p, 1 + p + len);
        p += len;
        jobs.push(createImageBitmap(new Blob([jpg], { type: 'image/jpeg' }))
          .then((bmp) => ({ x, y, bmp })).catch(() => null));
      }
      const decoded = Promise.all(jobs); // decode starts now, in parallel
      drawChain = drawChain.then(() => decoded).then((tiles) => {
        const cv2 = canvasRef.current;
        if (!cv2) return;
        if (cv2.width !== fw || cv2.height !== fh) {
          cv2.width = fw; cv2.height = fh;
        }
        setFrameSize((old) => old.width === fw && old.height === fh ? old : { width: fw, height: fh });
        const ctx = cv2.getContext('2d');
        for (const tile of tiles) { if (tile) { ctx.drawImage(tile.bmp, tile.x, tile.y); if (tile.bmp.close) tile.bmp.close(); } }
      }).catch(() => {});
    };

    // Broker a session and connect. On drop (e.g. user logoff tears the session
    // down) re-broker and reconnect — the agent re-spawns the SYSTEM sidecar into
    // the now-active session (login screen included).
    let sessionId = null; // this tab's last session, taken back without asking after a drop
    let stopChatPoll = () => {};
    let reconnectTimer = null;
    const clearReconnect = () => { if (reconnectTimer) { clearTimeout(reconnectTimer); reconnectTimer = null; } };
    const connect = async (replace) => {
      clearReconnect();
      approvalTerminalRef.current = false;
      approvalPendingRef.current = false;
      approvalBlockedRef.current = false;
      setApproval(null);
      setConflict(null);
      setCad({ available: false, reason: t('viewer.waitingModule') });
      setMonitors({ list: [], selected: 0, all: true });
      setVer(null);
      if (stopped) return;
      setEncrypted(false);
      setChatRekeying(false);
      setRoom(null);
      setStatus(retries ? 'reconnecting' : 'connecting');
      const g = guestRef.current;
      let session, ephemeral;
      try {
        if (globalThis.crypto?.subtle) ephemeral = await RemoteCrypto.keyPair('ECDH');
        if (stopped) return;
        const options = { viewer_key: ephemeral?.pub, replace: !!replace, resume: sessionId || undefined };
        session = g ? await g.broker(ephemeral?.pub) : await api.startRemote(deviceId, filesOnly ? 'files' : 'native', options);
      } catch (e) {
        if (!stopped && e.code === 'remote_approval_agent_update_required') {
          approvalTerminalRef.current = true;
          const message = t('viewer.approvalAgentUpdate');
          setApproval({ state: 'unsupported', message });
          setStatus('closed'); toast.error(message); return;
        }
        if (!stopped && ['remote_e2e_required', 'remote_agent_update_required', 'remote_device_key_issue'].includes(e.code)) {
          const message = t(e.code === 'remote_agent_update_required' ? 'viewer.encryptionAgentUpdate'
            : e.code === 'remote_device_key_issue' ? 'viewer.deviceKeyIssue' : 'viewer.encryptionFailed');
          setStatus('closed'); setNotice(message); toast.error(message); return;
        }
        // A guest's broker refuses for a reason the guest page explains
        // (the technician left, the invitation ended); retrying here would not.
        // "too_soon" is only the server spacing out reconnects: retry below.
        if (g && e.code && e.code !== 'too_soon') { if (!stopped) { setStatus('closed'); g.onEnd(e.code); } return; }
        if (e.code === 'remote_session_active') { if (!stopped) { setConflict('active'); setStatus('closed'); } return; }
        if (!stopped && retries++ < 40) reconnectTimer = setTimeout(() => { reconnectTimer = null; connect(); }, 3000);
        else setStatus('closed');
        return;
      }
      if (stopped) return;
      const deviceKey = session.device_public_key;
      if (!g && !(await checkKey(deviceId, deviceKey))) {
        if (!stopped) { setStatus('closed'); setNotice(t('viewer.deviceKeyChanged')); toast.error(t('viewer.deviceKeyChanged')); }
        return;
      }
      if (stopped) return;
      if ((session.e2e && (!ephemeral || !(g ? g.fingerprint : deviceKey))) ||
          (!session.e2e && (g?.fingerprint || deviceKey))) {
        setStatus('closed'); setNotice(t('viewer.encryptionFailed')); toast.error(t('viewer.encryptionFailed')); return;
      }
      sessionId = session.id;
      const awaitingApproval = !!session.require_approval && !filesOnly && !g;
      setApprovalGated(awaitingApproval);
      if (awaitingApproval) {
        // Set before WebSocket open so a drop during E2E/handshake does not
        // fall into the 40-attempt auto-reconnect loop and re-broker prompts.
        approvalPendingRef.current = true;
        approvalBlockedRef.current = true;
      }
      const wsUrl = api.websocketURL('/ws/remote?session=' + encodeURIComponent(session.id) + '&role=viewer');
      const protocols = g ? ['rmm-v1', 'rmm-ticket.' + session.viewer_ticket, 'rmm-guest.' + g.credential] : relayProtocols(session.viewer_ticket);
      const raw = new WebSocket(wsUrl, protocols);
      const ws = session.e2e ? RemoteCrypto.connect(raw, {
        id: session.id, agentID: g ? session.agent_id : deviceId, kind: filesOnly ? 'files' : 'desktop',
        guestMode: g ? (g.control ? 'control' : 'view') : '', deviceKey, inviteFP: g?.fingerprint, ephemeral,
      }) : raw;
      wsRef.current = ws;
      raw.binaryType = 'arraybuffer';
      let identityRejected = false;
      ws.onopen = () => {
        if (!g && ws.encrypted && !RemoteCrypto.deviceIdentity(deviceId, ws.identity.deviceKey, true)) {
          identityRejected = true;
          setNotice(t('viewer.deviceKeyChanged')); toast.error(t('viewer.deviceKeyChanged')); ws.close(); return;
        }
        retries = 0;
        const awaiting = !!session.require_approval && !filesOnly && !g;
        setApprovalGated(awaiting);
        if (awaiting) {
          approvalPendingRef.current = true;
          approvalBlockedRef.current = true;
        }
        setStatus(filesOnly ? 'connected' : (awaiting ? 'awaiting_approval' : 'streaming'));
        if (awaiting) setApproval((cur) => cur || { state: 'pending', remainingSec: 600, timeoutSec: 600 });
        setNotice(null);
        setEncrypted(!!ws.encrypted);
        if (ws.encrypted && !filesOnly && (g || can('devices.remote.share'))) {
          let exchange = Promise.resolve(), queued = 0, ticks = 0, polling = false;
          const attached = () => !stopped && ws === wsRef.current && ws.readyState === 1;
          ws.exchangeChat = (room, envelope, source) => {
            if (queued >= 32) return Promise.reject(new Error(t('viewer.encryptedChatPending')));
            queued++;
            const result = exchange.then(async () => {
              if (!attached() || roomRef.current !== room) throw new Error(t('viewer.encryptedChatPending'));
              const packet = typeof envelope === 'function' ? await envelope() : envelope;
              if (!attached() || roomRef.current !== room) throw new Error(t('viewer.encryptedChatPending'));
              const input = { session_id: session.id, kid: room.kid, cursor: room.cursor, generation: room.generation, envelope: packet, source };
              let lines;
              try {
                ({ lines } = g ? await api.guest.chat(g.credential, input) : await api.remoteChat(deviceId, input));
              } catch (err) {
                if (g && err.code === 'chat_room_changed' && roomRef.current === room) setRoom(null);
                throw err;
              }
              if (!attached() || roomRef.current !== room) return;
              for (const line of lines) {
                if (!attached() || roomRef.current !== room) break;
                room.cursor = Math.max(room.cursor, line.cursor);
                if (g ? line.share_id === g.requestId : line.from !== 'guest') continue;
                try {
                  const message = await RemoteChat.decrypt(room, line.envelope, line);
                  if (!message || roomRef.current !== room || !attached()) continue;
                  appendChat(message);
                  if (!g) ws.send(JSON.stringify({ t: 'chat_guest', share_id: line.share_id, envelope: line.envelope }));
                } catch (e) {} // Invalid signatures or retired epochs never reach the viewer.
              }
            }).finally(() => { queued--; });
            exchange = result.catch(() => {});
            return result;
          };
          const pollChat = async () => {
            if (!attached() || polling || queued) return;
            polling = true;
            try {
              if (g && (ticks++ % 2 === 0 || !roomRef.current)) {
                const state = await api.guest.status(g.credential);
                if (!attached()) return;
                if (state.status !== 'accepted' || !state.wrapped_chat_key) {
                  setRoom(null);
                  return;
                }
                if (roomRef.current?.kid !== state.chat_key_id) {
                  setRoom(null);
                  const room = await RemoteChat.unwrap(state, g, ws.identity);
                  if (!attached()) return;
                  room.cursor = 0;
                  setRoom(room);
                }
              }
              const room = roomRef.current;
              if (room && (g || room.members.size)) await ws.exchangeChat(room);
            } catch (e) {
              // A rekey or a network error leaves the next poll to retry.
            } finally { polling = false; }
          };
          const timer = setInterval(pollChat, 1500);
          stopChatPoll = () => clearInterval(timer);
          pollChat();
        }
        setLocked(false); // a fresh sidecar starts unlocked (reconnect after logoff/desktop switch)
        // File-transfer-only sessions never stream the screen, so don't ask for a
        // keyframe; jump straight into the browser. Desktop sessions request a frame.
        if (filesOnly && allowFiles) {
          if (!openedFilesRef.current) { openedFilesRef.current = true; browse(rootPath); }
        } else if (!awaiting) {
          try { ws.send(JSON.stringify({ t: 'kf' })); } catch (e) {}
        }
      };
      ws.onerror = () => {};
      ws.onclose = (ev) => {
        if (stopped || ws !== wsRef.current) return;
        stopChatPoll();
        setEncrypted(false);
        setRoom(null);
        if (identityRejected || approvalTerminalRef.current) { setStatus('closed'); return; }
        if (ev.cryptoFailed) {
          approvalPendingRef.current = false;
          setStatus('closed'); setNotice(t('viewer.encryptionFailed')); toast.error(t('viewer.encryptionFailed')); return;
        }
        if (approvalPendingRef.current) {
          // Never auto-reconnect while waiting for end-user approval: doing so
          // would re-broker sessions and spam repeated native prompts.
          approvalPendingRef.current = false;
          approvalTerminalRef.current = true;
          approvalBlockedRef.current = true;
          setApproval((cur) => cur?.state === 'pending' ? { state: 'denied', message: '' } : cur);
          setStatus('closed');
          return;
        }
        // A guest's session closed on purpose (internal/remote/guest.go): the
        // guest page says why, and reconnects itself when that makes sense.
        const gc = guestRef.current;
        if (gc && GUEST_CLOSE_REASONS[ev.code]) { setStatus('closed'); gc.onEnd(GUEST_CLOSE_REASONS[ev.code]); return; }
        // Codes from the relay (internal/remote/relay.go): the session is in
        // another tab. Reconnecting here would take it back from there.
        // The user pressed "End session": reconnecting would only ask them again.
        if (ev.code === 4414) { approvalTerminalRef.current = true; approvalBlockedRef.current = true; setApproval({ state: 'ended', message: '' }); setStatus('closed'); return; }
        if (ev.code === 4409 || ev.code === 4410) { setConflict(ev.code === 4410 ? 'replaced' : 'active'); setStatus('closed'); return; }
        if (retries++ < 40) { setStatus('reconnecting'); reconnectTimer = setTimeout(() => { reconnectTimer = null; connect(); }, 2000); }
        else setStatus('closed');
      };
      ws.onmessage = onMsg;
    };
    takeOverRef.current = () => { retries = 0; connect(true); };
    retryConnectRef.current = () => { retries = 0; connect(false); };

    const send = (o) => { const ws = wsRef.current; if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); };
    const norm = (e) => { const r = cv.getBoundingClientRect(); return { x: Math.min(1, Math.max(0, (e.clientX - r.left) / r.width)), y: Math.min(1, Math.max(0, (e.clientY - r.top) / r.height)) }; };
    const typing = () => window.RemoteInput.isTypingTarget(document.activeElement);
    let lastMove = 0;
    const onMove = (e) => { const now = Date.now(); if (now - lastMove < 33) return; lastMove = now; const p = norm(e); send({ t: 'm', x: p.x, y: p.y }); };
    // preventDefault() cancels the browser's default focus, so clicking the
    // remote screen would leave focus stuck in the chat input (typing() then
    // stays true and keystrokes keep going to the chat box, not the host).
    // Focus the canvas explicitly so a click on the screen takes over input.
    const onDown = (e) => { e.preventDefault(); cv.focus(); if (cv.setPointerCapture) cv.setPointerCapture(e.pointerId); const p = norm(e); send({ t: 'b', x: p.x, y: p.y, button: e.button < 0 ? 0 : e.button, down: true }); };
    const onUp = (e) => { e.preventDefault(); const p = norm(e); send({ t: 'b', x: p.x, y: p.y, button: e.button, down: false }); };
    const onWheel = (e) => { e.preventDefault(); send({ t: 'w', dy: e.deltaY }); };
    const onCtx = (e) => e.preventDefault();
    let skipFullscreenEscapeUp = false;
    const heldKeys = new Map();
    const releasedForPaste = new Set();
    const releasePasteModifiers = () => {
      for (const sourceCode of [17, 91, 93]) {
        const remoteCode = heldKeys.get(sourceCode);
        if (remoteCode == null) continue;
        send({ t: 'k', code: remoteCode, down: false });
        heldKeys.delete(sourceCode);
        releasedForPaste.add(sourceCode);
      }
    };
    const releaseHeldKeys = () => {
      for (const remoteCode of heldKeys.values()) send({ t: 'k', code: remoteCode, down: false });
      heldKeys.clear();
      releasedForPaste.clear();
    };
    const kd = (e) => {
      if (approvalBlockedRef.current || typing()) return;
      if (e.key === 'Escape' && document.fullscreenElement === viewerRef.current) { skipFullscreenEscapeUp = true; return; }
      // Not forwarded and, above all, not preventDefault()ed: that is what lets
      // the browser raise the paste event the clipboard text arrives on. The
      // endpoint presses its own paste shortcut when the text gets there.
      if (window.RemoteInput.isPasteShortcut(e)) { releasePasteModifiers(); return; }
      const code = window.RemoteInput.endpointKeyCode(e.keyCode, isMac);
      e.preventDefault();
      heldKeys.set(e.keyCode, code);
      send({ t: 'k', code, down: true });
    };
    const ku = (e) => {
      if (approvalBlockedRef.current && !heldKeys.has(e.keyCode)) return;
      // A key may have gone down on the canvas just before focus moved to chat.
      // Still release that key remotely so the endpoint never keeps it held.
      if (typing() && !heldKeys.has(e.keyCode) && !releasedForPaste.has(e.keyCode)) return;
      if (e.key === 'Escape' && skipFullscreenEscapeUp) { skipFullscreenEscapeUp = false; return; }
      if (window.RemoteInput.isPasteShortcut(e)) return;
      e.preventDefault();
      if (releasedForPaste.delete(e.keyCode)) return;
      const code = heldKeys.get(e.keyCode) ?? window.RemoteInput.endpointKeyCode(e.keyCode, isMac);
      heldKeys.delete(e.keyCode);
      send({ t: 'k', code, down: false });
    };
    // The technician's clipboard, on their own paste keystroke. The paste event
    // carries the text with it, so nothing has to ask the browser for clipboard
    // read permission, and the endpoint applies the paste shortcut its own
    // platform uses — Command-V on a Mac, Control-V elsewhere — which a raw
    // Ctrl+V forwarded as keystrokes would get wrong. Only this direction: the
    // endpoint's clipboard is never read back, because silently collecting what
    // somebody copied on their own machine is surveillance, not support.
    const onPaste = (e) => {
      if (approvalBlockedRef.current || typing()) return;
      const message = window.RemoteInput.clipMessage(e.clipboardData && e.clipboardData.getData('text/plain'));
      if (!message) return;
      e.preventDefault();
      send(message);
    };
    // No screen/input wiring in file-transfer-only mode (the canvas isn't shown),
    // and none for a guest who may only watch. A guest never pastes.
    if (!filesOnly && cv && control) {
      cv.addEventListener('pointermove', onMove);
      cv.addEventListener('pointerdown', onDown);
      cv.addEventListener('pointerup', onUp);
      cv.addEventListener('pointercancel', onUp);
      cv.addEventListener('wheel', onWheel, { passive: false });
      cv.addEventListener('contextmenu', onCtx);
      window.addEventListener('keydown', kd);
      window.addEventListener('keyup', ku);
      if (!isGuest) window.addEventListener('paste', onPaste);
      window.addEventListener('blur', releaseHeldKeys);
    }
    connect();
    return () => {
      stopped = true;
      clearReconnect();
      stopChatPoll();
      releaseHeldKeys();
      if (wsRef.current) wsRef.current.close();
      if (cv) {
        cv.removeEventListener('pointermove', onMove);
        cv.removeEventListener('pointerdown', onDown);
        cv.removeEventListener('pointerup', onUp);
        cv.removeEventListener('pointercancel', onUp);
        cv.removeEventListener('wheel', onWheel);
        cv.removeEventListener('contextmenu', onCtx);
      }
      window.removeEventListener('paste', onPaste);
      window.removeEventListener('keydown', kd);
      window.removeEventListener('keyup', ku);
      window.removeEventListener('blur', releaseHeldKeys);
    };
  }, [deviceId, filesOnly, allowFiles, isMac, isGuest, control]);

  const sendChat = async () => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== 1 || ws.rotatingChat || approval || (!filesOnly && status !== 'streaming')) return;
    const text = ws.encrypted ? RemoteChat.cleanText(draft) : draft.trim();
    if (!text) return;
    const room = roomRef.current;
    if (ws.encrypted && isGuest && !room) return;
    setDraft('');
    try {
      // Keep the technician-to-endpoint conversation available during rekey.
      if (!ws.encrypted || !isGuest) sendJSON(isGuest ? { t: 'chat', text } : { t: 'chat', from: 'tech', text });
      if (ws.encrypted && room && (isGuest || room.members.size)) {
        await ws.exchangeChat(room, () => RemoteChat.encrypt(room, text));
      }
      chatStickRef.current = true;
      setChat((c) => [...c, { from: 'self', text }]);
    } catch (e) {
      if (isGuest) setDraft((current) => current || text);
      else setChat((c) => [...c, { from: 'self', text }]);
      toast.error(t('viewer.encryptedChatPending'));
    }
  };
  const chatLabel = (m) => m.from === 'self' ? (isGuest ? t('guest.chatYou') : t('viewer.techYou'))
    : m.from === 'guest' ? t('viewer.chatGuest', { name: m.name || '?' })
    : m.from === 'tech' ? t('guest.chatTech', { tech: guest?.technician || '' })
    : hostUser || (isGuest ? t('guest.chatUser') : hostname);
  const shortcutAvailable = window.RemoteInput.shortcutAvailable(isMac, cad.available);
  const sendCtrlAltDelete = () => {
    if (!shortcutAvailable) { toast.error(t('viewer.shortcutUnavailable'), cad.reason); return; }
    sendJSON({ t: 'cad' });
  };
  // Remote file browser: navigate folders, download a file, or
  // upload into the current folder — no path typing. Path semantics follow the
  // host OS: Windows uses "\\" + a drive list at the root; POSIX uses "/".
  const rootPath = isWin ? '' : '/';
  const joinPath = (base, name) => {
    if (isWin) return !base ? name : base.endsWith('\\') ? base + name : base + '\\' + name;
    return !base || base === '/' ? '/' + name : base.endsWith('/') ? base + name : base + '/' + name;
  };
  const parentPath = (p) => {
    if (isWin) {
      if (!p) return null;            // already at "This PC" (drive list)
      const trimmed = p.replace(/\\+$/, '');
      if (/^[A-Za-z]:$/.test(trimmed)) return '';        // drive root -> drive list
      const i = trimmed.lastIndexOf('\\');
      return i <= 2 ? trimmed.slice(0, 2) + '\\' : trimmed.slice(0, i);
    }
    if (!p || p === '/') return null;  // already at "/"
    const trimmed = p.replace(/\/+$/, '');
    const i = trimmed.lastIndexOf('/');
    return i <= 0 ? '/' : trimmed.slice(0, i);
  };
  const browse = (path) => { if (!allowFiles) return; const p = path == null ? rootPath : path; setFb({ path: p, entries: null }); setFbSel([]); sendJSON({ t: 'fls', id: nextId(), path: p }); };
  const downloadEntry = (name) => { if (allowFiles) sendJSON({ t: 'fget', id: nextId(), path: joinPath(fb.path, name) }); };
  const toggleSel = (name) => setFbSel((s) => s.includes(name) ? s.filter((x) => x !== name) : [...s, name]);
  // New folder, rename and delete ask in console dialogs inside the viewer
  // (which can be full screen), not in the browser's prompt and confirm.
  const [fbAsk, setFbAsk] = useState(null); // { kind: 'mkdir' } | { kind: 'rename', old }
  const [fbConfirmDel, setFbConfirmDel] = useState(false);
  const doMkdir = () => setFbAsk({ kind: 'mkdir' });
  const doDelete = () => { if (fbSel.length) setFbConfirmDel(true); };
  const doRename = () => { if (fbSel.length === 1) setFbAsk({ kind: 'rename', old: fbSel[0] }); };
  const submitFbAsk = (values) => {
    const n = (values.name || '').trim();
    if (fbAsk.kind === 'mkdir') sendJSON({ t: 'fmkdir', id: nextId(), path: joinPath(fb.path, n) });
    if (fbAsk.kind === 'rename' && n !== fbAsk.old) { sendJSON({ t: 'frename', id: nextId(), src: joinPath(fb.path, fbAsk.old), dst: joinPath(fb.path, n) }); setFbSel([]); }
    setFbAsk(null);
  };
  const confirmFbDelete = () => { fbSel.forEach((n) => sendJSON({ t: 'fdel', id: nextId(), path: joinPath(fb.path, n) })); setFbSel([]); };
  const doClip = (op) => { if (fbSel.length) setFbClip({ op, base: fb.path, names: [...fbSel] }); };
  const doPaste = () => { if (!fbClip) return; fbClip.names.forEach((n) => sendJSON({ t: fbClip.op === 'cut' ? 'fmove' : 'fcopy', id: nextId(), src: joinPath(fbClip.base, n), dst: joinPath(fb.path, n) })); if (fbClip.op === 'cut') setFbClip(null); };
  const doDownloadSel = () => fbSel.forEach((n) => { const en = (fb.entries || []).find((e) => e.name === n); if (en && !en.dir) downloadEntry(n); });
  const uploadFile = async (file) => {
    if (!allowFiles || !file || !fb) return;
    const ws = wsRef.current; if (!ws || ws.readyState !== 1) return;
    const dest = joinPath(fb.path, file.name);
    const id = nextId();
    sendJSON({ t: 'fput', id, path: dest, size: file.size });
    try {
      const CHUNK = 64 * 1024;
      for (let off = 0; off < file.size; off += CHUNK) {
        const slice = new Uint8Array(await file.slice(off, off + CHUNK).arrayBuffer());
        if (ws !== wsRef.current || ws.readyState !== 1) return;
        const frame = new Uint8Array(slice.length + 2); frame[0] = CH_FILE; frame[1] = id; frame.set(slice, 2);
        ws.send(frame);
        if (ws.encrypted) await ws.flush();
      }
      if (ws !== wsRef.current || ws.readyState !== 1) return;
      sendJSON({ t: 'fend', id });
      toast.success(t('viewer.uploadSent'), dest);
    } catch (e) { toast.error(t('viewer.uploadFailed'), dest); }
  };

  const statusCls = status === 'streaming' ? 'bg-oksoft text-ok' : status === 'error' || status === 'closed' ? 'bg-badsoft text-bad' : 'bg-warnsoft text-warn';
  const zoom = Number(scale);
  const canvasStyle = scale === 'fit' || !frameSize.width ? undefined : {
    width: Math.round(frameSize.width * zoom / 100) + 'px',
    height: Math.round(frameSize.height * zoom / 100) + 'px',
    maxWidth: 'none', maxHeight: 'none',
  };
  return (
    <div ref={viewerRef} className="fixed inset-0 z-[80] bg-black flex flex-col">
      <div className="flex items-center gap-2 px-2 sm:px-4 min-h-11 bg-raised border-b border-line shrink-0 overflow-x-auto scroll-area">
        <Icon name={filesOnly ? 'devices' : 'remote'} size={15} className="text-muted" />
        <span className="text-[13px] font-semibold text-ink whitespace-nowrap">{filesOnly ? t('viewer.fileTransferOn', { host: hostname }) : hostname}</span>
        <span className={cx('text-[11px] px-2 py-0.5 rounded-md', statusCls)}>{tEnum('viewer.status', status)}</span>
        {encrypted && <RemoteEncryptionStatus />}
        {ver && !isGuest && <span className="text-[10px] text-faint">{t('viewer.sidecar', { version: ver })}</span>}
        <div className="ml-auto flex items-center gap-1 sm:gap-2 whitespace-nowrap">
          <input ref={fileInputRef} type="file" className="hidden" onChange={(e) => { uploadFile(e.target.files[0]); e.target.value = ''; }} />
          {isGuest && <span className={cx('text-[11px] px-2 py-0.5 rounded-md', control ? 'bg-warnsoft text-warn' : 'bg-elevated text-muted')}>{tEnum('guest.mode', control ? 'control' : 'view')}</span>}
          {onToggleTheme && <ThemeButton theme={theme} onToggle={onToggleTheme} />}
          {!filesOnly && <>
            {!isGuest && <>
            <Button variant="ghost" size="sm" icon="key" onClick={sendCtrlAltDelete} disabled={status !== 'streaming' || !shortcutAvailable} title={isMac ? (cad.available ? t('viewer.forceQuit') : t('viewer.retryAfterGrant', { reason: cad.reason })) : !cad.available ? cad.reason : isWin ? t('viewer.winSecurity') : t('viewer.linuxCad')}>{shortcutLabel}</Button>
            {isWin && <Button variant={uac ? 'primary' : 'ghost'} size="sm" icon="shield" disabled={status !== 'streaming' || !!approval} onClick={() => sendJSON({ t: 'uac', enable: !uac })} title={t('viewer.uacHint')}>UAC</Button>}
            {canLock && !approvalGated && <Button variant={locked ? 'primary' : 'ghost'} size="sm" icon="lock" disabled={status !== 'streaming' || !!approval} onClick={() => sendJSON({ t: 'lockinput', enable: !locked })} title={t('viewer.lockHint')}>{locked ? t('viewer.locked') : t('viewer.lockInput')}</Button>}
            {allowFiles && <Button variant="ghost" size="sm" icon="link" disabled={status !== 'streaming' || !!approval} onClick={() => browse(rootPath)}>{t('viewer.files')}</Button>}
            </>}
            <Button variant={chatOpen ? 'primary' : 'ghost'} size="sm" icon="chat" onClick={() => setChatOpen((o) => !o)} title={t('viewer.chatToggle')}>{t('viewer.chat')}{unread ? ` (${unread})` : ''}</Button>
            {monitors.list.length > 1 && (
              <Select value={String(monitors.selected)} onChange={(e) => { const id = Number(e.target.value); setMonitors((m) => ({ ...m, selected: id })); sendJSON({ t: 'mon', id }); }}
                 aria-label={t('viewer.hostDisplay')} title={t('viewer.chooseDisplay')} className="h-7 w-[150px] bg-card py-0 text-[12px]">
                {monitors.all !== false && <option value="0">{t('viewer.allDisplays')}</option>}
                {monitors.list.map((m) => <option key={m.id} value={String(m.id)}>{t(m.primary ? 'viewer.displayMain' : 'viewer.display', { id: m.id, size: `${m.w}×${m.h}` })}</option>)}
              </Select>
            )}
            <span className="text-[10.5px] text-faint tabular" title={t('viewer.resolution')}>{frameSize.width ? `${frameSize.width}×${frameSize.height}` : '—×—'}</span>
            <Select value={scale} onChange={(e) => setScale(e.target.value)}  aria-label={t('viewer.scale')} title={t('viewer.scaleHint')} className="h-7 w-[132px] bg-card py-0 text-[12px]">
              <option value="fit">{t('viewer.fit')}</option>
              <option value="50">50%</option><option value="75">75%</option><option value="100">{t('viewer.native100')}</option><option value="125">125%</option>
            </Select>
            <Button variant={fullscreen ? 'primary' : 'ghost'} size="sm" icon={fullscreen ? 'fullscreenexit' : 'fullscreen'} onClick={toggleFullscreen} disabled={!document.fullscreenEnabled} title={fullscreen ? t('viewer.exitFullscreen') : t('viewer.openFullscreen')}>{fullscreen ? t('viewer.exitFullscreen') : t('viewer.fullscreen')}</Button>
          </>}
          <button onClick={onClose} className="text-faint hover:text-ink p-1.5"><Icon name="close" size={18} /></button>
        </div>
      </div>
      {allowFiles && fb && (
        <div className="absolute inset-0 z-[5] bg-black/55 flex items-center justify-center" onClick={() => filesOnly ? onClose() : setFb(null)}>
          <div className="w-[calc(100%-1rem)] max-w-[760px] h-[calc(100%-1rem)] sm:h-[80vh] bg-card border border-line rounded-xl flex flex-col overflow-hidden shadow-2xl" onClick={(e) => e.stopPropagation()}>
            <div className="flex items-center gap-2 px-3 h-11 border-b border-line">
              <Icon name="folder" size={15} className="text-muted" />
              <span className="text-[12.5px] font-semibold text-ink">{t('viewer.fileTransferOn', { host: hostname })}</span>
              <button onClick={() => filesOnly ? onClose() : setFb(null)} className="ml-auto text-faint hover:text-ink p-1"><Icon name="close" size={16} /></button>
            </div>
            {/* toolbar */}
            <div className="flex items-center gap-0.5 px-2 min-h-10 border-b border-line bg-elevated/40 overflow-x-auto scroll-area shrink-0">
              <Button variant="ghost" size="sm" icon="chevleft" title={t('viewer.up')} disabled={parentPath(fb.path) === null} onClick={() => browse(parentPath(fb.path))} />
              <Button variant="ghost" size="sm" icon="refresh" title={t('action.refresh')} onClick={() => browse(fb.path)} />
              <Button variant="ghost" size="sm" icon="plus" title={t('viewer.newFolder')} disabled={!fb.path} onClick={doMkdir} />
              <div className="w-px h-5 bg-line mx-1" />
              <Button variant="ghost" size="sm" icon="upload" title={t('viewer.uploadHere')} disabled={!fb.path} onClick={() => fileInputRef.current?.click()} />
              <Button variant="ghost" size="sm" icon="download" title={t('action.download')} disabled={!fbSel.length} onClick={doDownloadSel} />
              <Button variant="ghost" size="sm" icon="copy" title={t('action.copy')} disabled={!fbSel.length} onClick={() => doClip('copy')} />
              <Button variant="ghost" size="sm" icon="scissors" title={t('viewer.cut')} disabled={!fbSel.length} onClick={() => doClip('cut')} />
              <Button variant="ghost" size="sm" icon="edit" title={t('viewer.rename')} disabled={fbSel.length !== 1} onClick={doRename} />
              <Button variant="ghost" size="sm" icon="trash" title={t('action.delete')} disabled={!fbSel.length} onClick={doDelete} />
              {fbClip && <Button variant="secondary" size="sm" icon="approve" onClick={doPaste}>{t('viewer.paste', { n: fbClip.names.length })}</Button>}
              <span className="ml-auto text-[11px] text-faint pr-1">{fbSel.length ? t('viewer.selected', { n: fbSel.length }) : (fb.entries ? tn('viewer.items', fb.entries.length) : '')}</span>
            </div>
            {/* editable address bar */}
            <div className="px-2 h-10 flex items-center gap-2 border-b border-line shrink-0">
              <Input value={pathEdit} onChange={(e) => setPathEdit(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') browse(pathEdit.trim()); }} placeholder={isWin ? t('viewer.pathWin') : t('viewer.pathPosix')} className="text-[11.5px] mono h-7" />
              <Button variant="secondary" size="sm" icon="arrowright" onClick={() => browse(pathEdit.trim())} title={t('viewer.go')} />
            </div>
            {/* list */}
            <div className="flex-1 overflow-y-auto">
              {fb.entries === null && <div className="p-6 text-center text-faint text-[12px]">{t('common.loading')}</div>}
              {fb.entries && fb.entries.length === 0 && <div className="p-6 text-center text-faint text-[12px]">{t('viewer.emptyFolder')}</div>}
              {fb.entries && fb.entries.map((en, i) => (
                <div key={i} className={cx('flex items-center gap-2 px-3 py-1.5 border-b border-line', fbSel.includes(en.name) ? 'bg-brand/10' : 'hover:bg-elevated')}>
                  <input type="checkbox" checked={fbSel.includes(en.name)} onChange={() => toggleSel(en.name)} className="h-3.5 w-3.5 accent-brand shrink-0" />
                  <button onClick={() => en.dir ? browse(joinPath(fb.path, en.name)) : toggleSel(en.name)} onDoubleClick={() => !en.dir && downloadEntry(en.name)} className="flex items-center gap-2 flex-1 text-left min-w-0">
                    <Icon name={en.dir ? 'folder' : 'file'} size={14} className={en.dir ? 'text-brand' : 'text-faint'} />
                    <span className="text-[12.5px] text-ink truncate">{en.name}</span>
                  </button>
                  <span className="text-[11px] text-faint w-32 text-right shrink-0 hidden sm:block">{en.mod || ''}</span>
                  <span className="text-[11px] text-faint w-20 text-right shrink-0">{en.dir ? '' : fmtSize(en.size)}</span>
                </div>
              ))}
            </div>
            <div className="px-3 py-1.5 border-t border-line text-[11px] text-faint">{t('viewer.browserHelp')}</div>
          </div>
        </div>
      )}
      <div className="relative flex-1 flex overflow-hidden">
        {filesOnly ? (
          <div className="flex-1 flex items-center justify-center text-faint text-[12.5px]">
            {fb ? t('viewer.fileSession') : t('viewer.openingBrowser')}
          </div>
        ) : (<>
        <div className="relative flex-1 overflow-auto p-2 scroll-area">
          <canvas ref={canvasRef} tabIndex={0} style={canvasStyle} className={cx('outline-hidden remote-canvas', scale === 'fit' ? 'absolute inset-0 m-auto max-w-full max-h-full' : 'block mx-auto')} />
          {approval && (
            <div className="absolute inset-0 z-[3] flex items-center justify-center bg-black/75 p-4">
              <div className="max-w-sm w-full rounded-xl border border-line bg-card p-5 text-center shadow-2xl">
                {approval.state === 'pending' ? (
                  <>
                    <div className="mx-auto flex justify-center"><Spinner size={24} /></div>
                    <div className="mt-3 text-[14px] font-semibold text-ink">{t('viewer.approvalWaitingTitle')}</div>
                    <p className="mt-1.5 text-[12.5px] text-muted">{t('viewer.approvalWaitingBody', { host: hostname })}</p>
                    <div className="mt-2 text-[12px] text-faint mono tabular">
                      {t('viewer.approvalCountdown', {
                        time: Math.floor((approval.remainingSec || 0) / 60) + ':' + String((approval.remainingSec || 0) % 60).padStart(2, '0'),
                      })}
                    </div>
                    <div className="mt-4 flex justify-center">
                      <Button variant="secondary" size="sm" onClick={() => { sendJSON({ t: 'consent_cancel' }); onClose(); }}>{t('action.cancel')}</Button>
                    </div>
                  </>
                ) : (
                  <>
                    <Icon name="consentAsk" size={22} className="mx-auto text-warn" />
                    <div className="mt-2 text-[14px] font-semibold text-ink">
                      {t(approval.state === 'ended' ? 'viewer.approvalEndedTitle'
                        : approval.state === 'timeout' ? 'viewer.approvalTimeoutTitle'
                        : approval.state === 'no_user' ? 'viewer.approvalNoUserTitle'
                        : approval.state === 'unsupported' ? 'viewer.approvalUnsupportedTitle'
                        : 'viewer.approvalDeniedTitle')}
                    </div>
                    <p className="mt-1.5 text-[12.5px] text-muted">
                      {approval.message || t(approval.state === 'ended' ? 'viewer.approvalEndedBody'
                        : approval.state === 'timeout' ? 'viewer.approvalTimeoutBody'
                        : approval.state === 'no_user' ? 'viewer.approvalNoUserBody'
                        : approval.state === 'unsupported' ? 'viewer.approvalAgentUpdate'
                        : 'viewer.approvalDeniedBody', { host: hostname })}
                    </p>
                    <div className="mt-4 flex justify-center gap-2">
                      <Button variant="secondary" size="sm" onClick={onClose}>{t('action.close')}</Button>
                      {approval.state !== 'unsupported' && (
                        <Button variant="primary" size="sm" icon="refresh" onClick={() => retryConnectRef.current()}>{t('viewer.approvalRetry')}</Button>
                      )}
                    </div>
                  </>
                )}
              </div>
            </div>
          )}
          {conflict && (
            <div className="absolute inset-0 z-[3] flex items-center justify-center bg-black/70 p-4">
              <div className="max-w-sm rounded-xl border border-line bg-card p-5 text-center shadow-2xl">
                <Icon name="remote" size={22} className="mx-auto text-warn" />
                <div className="mt-2 text-[14px] font-semibold text-ink">{t(conflict === 'replaced' ? 'viewer.replacedTitle' : 'viewer.activeTitle')}</div>
                <p className="mt-1.5 text-[12.5px] text-muted">{t(conflict === 'replaced' ? 'viewer.replacedBody' : 'viewer.activeBody', { host: hostname })}</p>
                <div className="mt-4 flex justify-center gap-2">
                  <Button variant="secondary" size="sm" onClick={onClose}>{t('action.close')}</Button>
                  <Button variant="primary" size="sm" icon="remote" onClick={() => takeOverRef.current()}>{t('viewer.continueHere')}</Button>
                </div>
              </div>
            </div>
          )}
          {/* Solid colours on purpose: the palette is CSS variables, and Tailwind
              emits nothing for an opacity modifier on one (bg-panel/95), which
              left these see-through over the black viewer. */}
          <div className="absolute top-3 left-1/2 -translate-x-1/2 z-[2] w-[min(92%,640px)] flex flex-col items-center gap-2 pointer-events-none">
            {!isGuest && !approval && status === 'streaming' && can('devices.remote.share') && <GuestRequests deviceId={deviceId} accept={acceptGuest} sync={(guests) => { syncGuestRooms(guests); announceGuests(guests); }} />}
            {notice && (
              <div className="pointer-events-auto max-w-full rounded-lg border border-warn bg-card px-3.5 py-2 text-[12px] text-ink flex items-start gap-2 shadow-lg">
                <Icon name="info" size={14} className="text-warn shrink-0 mt-0.5" />
                <span>{notice}</span>
                <button onClick={() => setNotice(null)} className="text-faint hover:text-ink shrink-0"><Icon name="close" size={13} /></button>
              </div>
            )}
          </div>
        </div>
        {chatOpen && <div className="absolute inset-0 z-[4] w-full border-l border-line bg-app flex flex-col sm:static sm:w-72 sm:shrink-0">
          <div className="px-3 h-9 flex items-center text-[11.5px] font-semibold text-muted border-b border-line">{t('viewer.chat')}<button onClick={() => setChatOpen(false)} className="ml-auto text-faint hover:text-ink" title={t('viewer.collapseChat')}><Icon name="chevright" size={16} /></button></div>
          <div ref={chatBoxRef} onScroll={(e) => { const el = e.currentTarget; chatStickRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 48; }} className="flex-1 overflow-y-auto p-3 space-y-2">
            {chat.length === 0 && <div className="text-[11.5px] text-faint">{isGuest ? t('guest.chatEmpty') : t('viewer.noMessages', { host: hostname })}</div>}
            {chat.map((m, i) => (
              <div key={i} className={cx('text-[12px] max-w-[85%] rounded-lg px-2.5 py-1.5', m.from === 'self' ? 'ml-auto bg-brand text-white shadow-xs shadow-brand/20' : 'mr-auto bg-raised text-ink border border-line2')}>
                <div className={cx('text-[10px] mb-0.5 font-semibold', m.from === 'self' ? 'text-white/75' : m.from === 'guest' ? 'text-warn' : m.from === 'tech' ? 'text-brandhi' : 'text-run')}>{chatLabel(m)}</div>{m.text}
              </div>
            ))}
          </div>
          <div className="p-2 border-t border-line flex gap-1.5">
            <Input value={draft} disabled={chatRekeying || (isGuest && encrypted && !chatKid)} onChange={(e) => setDraft(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') sendChat(); }} placeholder={t('viewer.message')} maxLength={isGuest ? 1000 : undefined} className="text-[12px]" />
            <Button variant="primary" size="sm" icon="send" onClick={sendChat} disabled={!draft.trim() || chatRekeying || (isGuest && encrypted && !chatKid)} />
          </div>
        </div>}
        </>)}
      </div>
      <FormDialog open={!!fbAsk} onClose={() => setFbAsk(null)}
        title={fbAsk?.kind === 'rename' ? t('viewer.rename') : t('viewer.newFolder')}
        fields={[{ name: 'name', type: 'text', initial: fbAsk?.kind === 'rename' ? fbAsk.old : '', label: fbAsk?.kind === 'rename' ? t('viewer.renamePrompt') : t('viewer.newFolderPrompt') }]}
        validate={(v) => ((v.name || '').trim() ? '' : t('ui.valueRequired'))} submitLabel={t('action.save')} onSubmit={submitFbAsk} />
      <ConfirmDialog open={fbConfirmDel} onClose={() => setFbConfirmDel(false)} onConfirm={confirmFbDelete} danger
        title={t('viewer.deletePrompt', { items: tn('viewer.items', fbSel.length), host: hostname })} body="" confirmLabel={t('action.delete')} />
      {keyChangePrompt}
    </div>
  );
}

// adoptDynamicStyles lets xterm.js render under our strict CSP without loosening it.
//
// xterm builds four <style> elements at runtime and fills them with values it can
// only know then — theme colours, cell dimensions, font metrics. `style-src-elem
// 'self'` blocks exactly that, which is why the terminal came up as a blank black
// screen. Neither a static stylesheet nor a CSP hash can cover content computed at
// runtime, and xterm has no nonce option (the library never reads one).
//
// A CSSStyleSheet built with `new CSSStyleSheet()` and adopted is not a <style>
// *element*, so style-src-elem does not govern it and it applies under the policy
// unchanged. Verified in Chrome against this exact CSP: the element form does not
// apply, the constructed form does.
//
// So we intercept the style elements xterm creates and mirror their text into one
// adopted sheet. The element is still inserted and stays inert, which is harmless:
// xterm's selectors are document-wide (`#xterm-<id> …`, `.xterm …`), so where the
// rules live does not change what they match.
//
// The alternative was a per-request nonce injected by nginx. It would work, but it
// needs the same interception to stamp the nonce onto xterm's elements, plus
// server-side templating of a static file and a dev/prod split. This keeps the fix
// entirely in the client and identical in both.
function adoptDynamicStyles() {
  if (window.__rmmStyleShim || typeof CSSStyleSheet !== 'function' || !('adoptedStyleSheets' in Document.prototype)) return;
  window.__rmmStyleShim = true;
  const sheets = new WeakMap();
  const nativeCreate = document.createElement.bind(document);

  const sheetFor = (el) => {
    let sheet = sheets.get(el);
    if (!sheet) {
      sheet = new CSSStyleSheet();
      sheets.set(el, sheet);
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    }
    return sheet;
  };
  const mirror = (el, css) => {
    // A malformed rule must never take the terminal down with it.
    try { sheetFor(el).replaceSync(String(css == null ? '' : css)); } catch (e) {}
  };

  document.createElement = function (tagName, options) {
    const el = nativeCreate(tagName, options);
    if (String(tagName).toLowerCase() !== 'style') return el;
    // xterm writes through textContent in three places and innerText in one, so
    // both are mirrored. The value is still written to the element itself, which
    // keeps anything that reads it back working.
    for (const prop of ['textContent', 'innerText']) {
      const base = Object.getOwnPropertyDescriptor(Node.prototype, prop)
        || Object.getOwnPropertyDescriptor(HTMLElement.prototype, prop);
      if (!base || !base.set) continue;
      Object.defineProperty(el, prop, {
        configurable: true,
        get() { return base.get.call(this); },
        set(v) { base.set.call(this, v); mirror(this, v); },
      });
    }
    return el;
  };
}

// TerminalViewer is the native "Terminal" remote provider's viewer: an xterm.js
// terminal bridged to an elevated shell on the endpoint. It brokers a session
// (provider 'terminal'), connects to the relay as the viewer peer, and exchanges
// raw bytes with the agent — keystrokes out (binary), shell output in (binary),
// plus JSON control ({t:'resize'} out; {t:'hello'|'exit'|'error'} in). Pairs with
// cmd/agent/terminal.go.
function RemoteEncryptionStatus() {
  const label = t('viewer.encrypted');
  return <span className="text-muted" title={label} role="img" aria-label={label}><Icon name="lock" size={13} /></span>;
}

function TerminalViewer({ deviceId, hostname, onClose }) {
  const toast = useToast();
  const [checkKey, keyChangePrompt] = useDeviceKeyChange();
  const elRef = useRef(null);
  const wsRef = useRef(null);
  const fitRef = useRef(null);
  const [status, setStatus] = useState('connecting');
  const [encrypted, setEncrypted] = useState(false);
  const [info, setInfo] = useState(null); // { shell, user, elevated, os }

  useEffect(() => {
    if (!window.Terminal) { toast.error(t('term.unavailable'), t('term.xtermFailed')); setStatus('closed'); return; }
    adoptDynamicStyles(); // must precede construction: xterm styles on open()
    const term = new window.Terminal({
      cursorBlink: true, fontSize: 13, scrollback: 5000,
      fontFamily: 'JetBrains Mono, ui-monospace, Menlo, Consolas, monospace', // i18n-ignore: a font stack
      theme: { background: '#0b0e14', foreground: '#d6deeb' },
    });
    const Fit = window.FitAddon && window.FitAddon.FitAddon;
    const fit = Fit ? new Fit() : null;
    if (fit) term.loadAddon(fit);
    term.open(elRef.current);
    const doFit = () => { if (fit) { try { fit.fit(); } catch (e) {} } };
    doFit();
    fitRef.current = fit;

    const enc = new TextEncoder();
    const sendResize = () => { const ws = wsRef.current; if (ws && ws.readyState === 1) ws.send(JSON.stringify({ t: 'resize', cols: term.cols, rows: term.rows })); };
    term.onData((d) => { const ws = wsRef.current; if (ws && ws.readyState === 1) ws.send(enc.encode(d)); });
    term.onResize(sendResize);

    let stopped = false;
    const connect = async () => {
      setStatus('connecting');
      let session, ephemeral;
      try {
        if (globalThis.crypto?.subtle) ephemeral = await RemoteCrypto.keyPair('ECDH');
        if (stopped) return;
        session = await api.startRemote(deviceId, 'terminal', { viewer_key: ephemeral?.pub });
      } catch (e) {
        if (!stopped) {
          setStatus('closed');
          const message = e.code === 'remote_agent_update_required' ? t('viewer.encryptionAgentUpdate')
            : e.code === 'remote_device_key_issue' ? t('viewer.deviceKeyIssue')
              : e.code === 'remote_e2e_required' ? t('viewer.encryptionFailed') : e.message;
          toast.error(t('term.failed'), message);
        }
        return;
      }
      if (stopped) return;
      if (!(await checkKey(deviceId, session.device_public_key))) {
        if (!stopped) { setStatus('closed'); toast.error(t('viewer.deviceKeyChanged')); }
        return;
      }
      if (stopped) return;
      if ((session.e2e && (!ephemeral || !session.device_public_key)) || (!session.e2e && session.device_public_key)) {
        setStatus('closed'); toast.error(t('viewer.encryptionFailed')); return;
      }
      const wsUrl = api.websocketURL('/ws/remote?session=' + encodeURIComponent(session.id) + '&role=viewer');
      const raw = new WebSocket(wsUrl, relayProtocols(session.viewer_ticket));
      const ws = session.e2e ? RemoteCrypto.connect(raw, {
        id: session.id, agentID: deviceId, kind: 'terminal', guestMode: '', deviceKey: session.device_public_key, ephemeral,
      }) : raw;
      wsRef.current = ws;
      raw.binaryType = 'arraybuffer';
      ws.onopen = () => {
        if (ws.encrypted && !RemoteCrypto.deviceIdentity(deviceId, ws.identity.deviceKey, true)) {
          toast.error(t('viewer.deviceKeyChanged')); ws.close(); return;
        }
        setEncrypted(!!ws.encrypted); setStatus('connected'); doFit(); sendResize(); term.focus();
      };
      ws.onmessage = (ev) => {
        if (typeof ev.data === 'string') {
          try {
            const m = JSON.parse(ev.data);
            if (m.t === 'hello') setInfo(m);
            else if (m.t === 'exit') { term.write('\r\n\x1b[33m' + t('term.ended') + '\x1b[0m\r\n'); setStatus('closed'); }
            else if (m.t === 'error') term.write('\r\n\x1b[31m' + (m.msg || 'error') + '\x1b[0m\r\n');
          } catch (e) {}
          return;
        }
        term.write(new Uint8Array(ev.data));
      };
      ws.onclose = (event) => {
        if (stopped) return;
        setEncrypted(false); setStatus('closed');
        if (event.cryptoFailed) toast.error(t('viewer.encryptionFailed'));
      };
      ws.onerror = () => {};
    };

    const onWinResize = () => doFit();
    window.addEventListener('resize', onWinResize);
    connect();
    return () => {
      stopped = true;
      window.removeEventListener('resize', onWinResize);
      if (wsRef.current) wsRef.current.close();
      term.dispose();
    };
  }, [deviceId]);

  const statusCls = status === 'connected' ? 'bg-oksoft text-ok' : status === 'closed' ? 'bg-badsoft text-bad' : 'bg-warnsoft text-warn';
  return (
    <div className="fixed inset-0 z-[80] bg-[#0b0e14] flex flex-col">
      <div className="flex items-center gap-2 px-2 sm:px-4 min-h-11 bg-raised border-b border-line shrink-0 overflow-x-auto scroll-area">
        <Icon name="terminal" size={15} className="text-muted" />
        <span className="text-[13px] font-semibold text-ink">{hostname}</span>
        <span className={cx('text-[11px] px-2 py-0.5 rounded-md', statusCls)}>{tEnum('viewer.status', status)}</span>
        {encrypted && <RemoteEncryptionStatus />}
        {info && (
          <span className="text-[10.5px] text-faint flex items-center gap-2">
            <span className="mono">{info.shell}</span>
            {info.elevated
              ? <span className="text-ok inline-flex items-center gap-1"><Icon name="shield" size={11} />{t('device.elevated')}{info.user ? ` · ${info.user}` : ''}</span>
              : (info.user && <span>{info.user}</span>)}
          </span>
        )}
        <div className="ml-auto flex items-center gap-2">
          <button onClick={onClose} className="text-faint hover:text-ink p-1.5"><Icon name="close" size={18} /></button>
        </div>
      </div>
      <div ref={elRef} className="flex-1 overflow-hidden p-2" />
      {keyChangePrompt}
    </div>
  );
}
window.TerminalViewer = TerminalViewer;

// fmtSize renders a byte count compactly (KB/MB/GB).
function fmtSize(b) {
  if (!b) return '0 KB';
  if (b < 1024 * 1024) return Math.max(1, (b / 1024) | 0).toLocaleString() + ' KB';
  if (b < 1024 * 1024 * 1024) return (b / 1048576).toFixed(1) + ' MB';
  return (b / 1073741824).toFixed(2) + ' GB';
}

// saveBlob triggers a browser download of a received remote file.
function saveBlob(blob, name) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url; a.download = name || 'download';
  document.body.appendChild(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/* inventory */
function InfoGrid({ rows }) {
  return (
    <div className="grid grid-cols-2 gap-x-6 gap-y-2.5">
      {rows.map(([k, v]) => (
        <div key={k} className="flex items-center justify-between gap-3 border-b border-line pb-2">
          <span className="text-[12px] text-faint">{k}</span>
          <span className={cx('text-[12.5px] text-ink font-medium text-right mono', String(v || '').includes('\n') ? 'whitespace-pre-line break-words' : 'truncate')}>{v}</span>
        </div>
      ))}
    </div>
  );
}
function InventorySection({ title, icon, children, className = '' }) {
  return (
    <Card className={cx('p-4', className)}>
      <div className="flex items-center gap-2 mb-3 text-[12.5px] font-semibold text-ink"><Icon name={icon} size={14} className="text-muted" />{title}</div>
      {children}
    </Card>
  );
}
function inventoryBytes(bytes) {
  const n = Number(bytes);
  return Number.isFinite(n) && n > 0 ? Math.round(n / 1e9) + ' GB' : '';
}
function inventoryText(v) {
  return v == null || String(v).trim() === '' ? t('inv.notReported') : String(v).trim();
}
function inventoryList(items, formatter) {
  const lines = (items || []).map(formatter).filter(Boolean);
  return lines.length ? lines.join('\n') : t('inv.notReported');
}
function hardwareRows(hw, cpu, mem) {
  const mb = hw.motherboard || {};
  const motherboard = [mb.manufacturer, mb.product || mb.model, mb.version].filter(Boolean).join(' ');
  const motherboardSerial = mb.serial ? 'SN ' + mb.serial : '';
  // Fold the (old) CPU & Memory section into the static rows: cores + live load
  // ride along the Processor row, and live used% rides along the Memory row.
  const procBase = inventoryText(hw.processor || cpu.model);
  const procExtra = [cpu.cores ? t('inv.cores', { n: cpu.cores }) : '', cpu.load_pct != null ? t('inv.load', { pct: cpu.load_pct }) : ''].filter(Boolean).join(' · ');
  const memTotal = inventoryBytes(hw.memory_total_bytes) || (mem.total_gb ? mem.total_gb + ' GB' : '');
  const memVal = memTotal ? (memTotal + (mem.used_pct != null ? ' · ' + t('inv.used', { pct: mem.used_pct }) : '')) : t('inv.notReported');
  return [
    [t('inv.serviceTag'), inventoryText(hw.service_tag || hw.serial_number)],
    [t('inv.systemModel'), inventoryText([hw.manufacturer, hw.system_model].filter(Boolean).join(' '))],
    [t('inv.processor'), procExtra ? procBase + ' · ' + procExtra : procBase],
    [t('inv.memory'), memVal],
    [t('inv.motherboard'), inventoryText([motherboard, motherboardSerial].filter(Boolean).join('\n'))],
    [t('inv.videoCard'), inventoryList(hw.gpus, (g) => [g.name || g.model, inventoryBytes(g.memory_bytes) || g.memory, g.driver_version].filter(Boolean).join(' · '))],
    [t('inv.storage'), inventoryList(hw.storage_devices, (d) => [d.model || d.name, d.type || d.interface, inventoryBytes(d.size_bytes)].filter(Boolean).join(' · '))],
    [t('inv.bios'), inventoryText(hw.bios)],
  ];
}
function InventoryView({ id }) {
  const invQ = useQuery([id, 'inv'], () => api.getInventory(id), {});
  const [raw, setRaw] = useState(false);
  if (invQ.loading) return <div className="space-y-3">{Array.from({ length: 3 }).map((_, i) => <Skeleton key={i} className="h-28 w-full rounded-2xl" />)}</div>;
  const data = invQ.data?.data || {};
  const sys = data.system || {}, cpu = data.cpu || {}, mem = data.memory || {}, net = data.network || {};
  const disks = data.disks || [], hw = data.hardware || {}, sw = data.software || [];
  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between">
        <span className="text-[11.5px] text-faint">{t('inv.collected', { when: timeAgo(invQ.data?.collected_at) })}</span>
        <button onClick={() => setRaw((r) => !r)} className="text-[12px] text-muted hover:text-ink flex items-center gap-1.5"><Icon name="script" size={13} />{raw ? t('inv.structured') : t('inv.rawJson')}</button>
      </div>
      {raw ? <CodeBlock code={JSON.stringify(data, null, 2)} shell="bash" label="inventory.json" maxHeight={520} /> : (
        <div className="grid md:grid-cols-2 gap-4">
          <InventorySection title={t('inv.system')} icon="devices">
            <InfoGrid rows={[[t('inv.hostname'), sys.hostname], [t('inv.os'), sys.os], [t('inv.arch'), sys.arch], [t('inv.domain'), sys.domain], [t('inv.uptime'), t('inv.hours', { n: sys.uptime_hours || 0 })]]} />
          </InventorySection>
          <InventorySection title={t('inv.hardware')} icon="wrench" className="md:col-span-2">
            <InfoGrid rows={hardwareRows(hw, cpu, mem)} />
          </InventorySection>
          <InventorySection title={t('inv.storage')} icon="disk">
            <div className="space-y-2.5">
              {disks.map((dk, i) => {
                const usedPct = dk.used_pct != null ? dk.used_pct : dk.total_gb > 0 && dk.free_gb != null ? Math.round((1 - dk.free_gb / dk.total_gb) * 100) : null;
                return (
                  <div key={i}>
                    {/* A long mount path shortens with an ellipsis (whole on hover) instead of leaving the card. */}
                    <div className="flex items-center justify-between gap-3 text-[12px] mb-1"><span className="mono text-ink min-w-0 truncate" title={[dk.mount, dk.fs].filter(Boolean).join(' ')}>{dk.mount} <span className="text-faint">{dk.fs}</span></span><span className="text-muted shrink-0 whitespace-nowrap">{dk.total_gb != null && dk.free_gb != null ? t('inv.free', { free: dk.free_gb, total: dk.total_gb }) : t('inv.notReported')}</span></div>
                    {usedPct != null && <progress value={usedPct} max="100" className={cx('disk-usage', usedPct > 88 ? 'bad' : usedPct > 75 ? 'warn' : '')} />}
                  </div>
                );
              })}
              {disks.length === 0 && <div className="text-[12.5px] text-faint">{t('inv.notReported')}</div>}
            </div>
          </InventorySection>
          <InventorySection title={t('inv.network')} icon="network">
            {(net.interfaces || []).map((ifc, i) => <InfoGrid key={i} rows={[[t('inv.interface'), ifc.name], ['IPv4', ifc.ipv4], ['MAC', ifc.mac]]} />)}
            {(net.interfaces || []).length === 0 && <div className="text-[12.5px] text-faint">{t('inv.noInterfaces')}</div>}
          </InventorySection>
          <InstalledSoftware software={sw} />
        </div>
      )}
    </div>
  );
}

/* Installed software: a workstation reports hundreds of entries, and rendering
   all of them buried the rest of the inventory tab under a wall of names. Shows
   a first page with a filter, and opens on demand. */
function InstalledSoftware({ software }) {
  const PREVIEW = 12;
  const [expanded, setExpanded] = useState(false);
  const [q, setQ] = useState('');
  const list = software || [];
  const ql = q.trim().toLowerCase();
  const matching = !ql ? list : list.filter((s) => String(s.name || '').toLowerCase().includes(ql) || String(s.version || '').toLowerCase().includes(ql));
  // A search is a request to see what matches, so it opens the list on its own.
  const shown = expanded || ql ? matching : matching.slice(0, PREVIEW);
  const hidden = matching.length - shown.length;

  return (
    <Card className="p-4 md:col-span-2">
      <div className="flex items-center gap-2 mb-3 text-[12.5px] font-semibold text-ink">
        <Icon name="grid" size={14} className="text-muted" />{t('inv.software')}
        <span className="text-faint font-normal">({list.length})</span>
        {list.length > PREVIEW && (
          <div className="ml-auto relative">
            <Icon name="search" size={13} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-faint" />
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('inv.filterSoftware')} className="h-7 pl-7 text-[12px] w-[200px]" />
          </div>
        )}
      </div>
      <div className="grid sm:grid-cols-2 gap-x-6 gap-y-1.5">
        {shown.map((s, i) => <div key={i} className="flex items-center justify-between border-b border-line pb-1.5"><span className="text-[12.5px] text-ink">{s.name}</span><span className="text-[11.5px] text-faint mono">{s.version}</span></div>)}
      </div>
      {list.length === 0 && <div className="text-[12.5px] text-faint">{t('inv.noSoftware')}</div>}
      {list.length > 0 && !matching.length && <div className="text-[12.5px] text-faint">{t('inv.nothingMatches', { q })}</div>}
      {hidden > 0 && (
        <Button variant="ghost" size="sm" icon="chevdown" className="mt-3" onClick={() => setExpanded(true)}>
          {t('inv.showMore', { n: hidden })}
        </Button>
      )}
      {expanded && !ql && matching.length > PREVIEW && (
        <Button variant="ghost" size="sm" icon="chevdown" className="mt-3" onClick={() => setExpanded(false)}>
          {t('inv.showLess')}
        </Button>
      )}
    </Card>
  );
}

/* device jobs tab */
// What an expanded job shows before it has output: why there is none yet.
const DEVICE_JOB_WAITING = { awaiting_approval: 'djobs.awaiting', rejected: 'djobs.rejected' };

// The device's jobs, newest first. A row expands in place to show the job's
// output, which the list already carries, so checking a result does not mean
// leaving the device; "Open in Jobs" still leads to the full job.
function DeviceJobs({ id, navigate, onClose }) {
  const [expanded, setExpanded] = useState(null);
  const jobsQ = useQuery([id, 'jobs'], () => api.listJobs({ agent_id: id }), { invalidateOn: ['jobs'], poll: 3000 });
  const jobs = jobsQ.data?.jobs || [];
  if (jobsQ.loading) return <div className="space-y-2">{Array.from({ length: 3 }).map((_, i) => <Skeleton key={i} className="h-16 w-full rounded-xl" />)}</div>;
  if (!jobs.length) return <EmptyState icon="flash" title={t('djobs.empty')} msg={t('djobs.emptyMsg')} />;
  return (
    <div className="space-y-2">
      {jobs.map((j) => {
        const open = expanded === j.id;
        const done = j.status === 'completed' || j.status === 'failed';
        return (
          <div key={j.id} data-job={j.id} className={cx('rounded-xl border bg-card transition', open ? 'border-line2' : 'border-line hover:border-line2')}>
            <button type="button" aria-expanded={open} onClick={() => setExpanded(open ? null : j.id)} className="w-full text-left rounded-xl hover:bg-elevated/40 transition p-3.5 flex items-center gap-3">
              <Icon name={open ? 'chevdown' : 'chevright'} size={14} className="text-faint shrink-0" />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2"><span className="text-[13px] text-ink font-medium truncate">{j.description}</span>{j.created_by.startsWith('ai:') && <Icon name="sparkle" size={12} className="text-brandhi" />}</div>
                <div className="text-[11.5px] text-faint mt-0.5"><span title={j.created_by}>{window.jobCreator ? window.jobCreator(j) : j.created_by}</span> · {timeAgo(j.created_at)}{j.timeout_sec && j.timeout_sec !== 600 && <> · {t('jobs.timeoutValue', { duration: fmtDuration(j.timeout_sec) })}</>}{j.exit_code != null && <span className="mono"> · {t('djobs.exit', { code: j.exit_code })}</span>}</div>
              </div>
              <StatusPill status={j.status} size="sm" pulse />
            </button>
            {open && (
              <div className="px-3.5 pb-3.5 space-y-2.5">
                {done
                  ? <OutputBlock stdout={j.stdout} stderr={j.stderr} exitCode={j.exit_code} />
                  : <p className="text-[12px] text-faint">{t(DEVICE_JOB_WAITING[j.status] || 'djobs.inProgress')}</p>}
                <div className="flex justify-end">
                  <Button size="sm" variant="ghost" icon="arrowright" onClick={() => { onClose(); navigate('jobs', { focus: j.id }); }}>{t('djobs.openInJobs')}</Button>
                </div>
              </div>
            )}
          </div>
        );
      })}
    </div>
  );
}

// Where a check or task on this device comes from: attached to the device,
// and/or each policy that reaches it. A shared one lists every source and
// still runs once. A server without sources sends one policy or none.
function MonitoringSource({ row }) {
  const sources = row.sources || (row.policy_id ? [{ policy_id: row.policy_id, name: row.policy_name }] : [{ direct: true }]);
  return (
    <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-0.5">
      {sources.map((s, i) => (s.direct
        ? <span key={'direct-' + i}>{t('dmon.direct')}</span>
        : <span key={s.policy_id} className="inline-flex items-center gap-1 text-brandhi"><Icon name="policy" size={12} />{s.name || t('dmon.policy')}</span>))}
    </span>
  );
}

// The link to the screen where these are created and changed: the drawer only
// shows what applies here.
function MonitoringFooter({ hint, screen, label, navigate, onClose }) {
  return (
    <div className="flex items-center justify-between gap-3 pt-1">
      <p className="text-[11.5px] text-faint">{hint}</p>
      {navigate && <Button size="sm" variant="ghost" icon="arrowright" onClick={() => { onClose(); navigate(screen); }}>{label}</Button>}
    </div>
  );
}

/* device checks tab: the enabled checks the scheduler runs on this device, with
   this device's latest state */
function DeviceChecks({ id, navigate, onClose }) {
  const checksQ = useQuery([id, 'device-checks'], () => api.listDeviceChecks(id), { invalidateOn: ['checks', 'policies'], poll: 10000 });
  const checks = checksQ.data?.checks || [];
  if (checksQ.loading) return <div className="space-y-2">{Array.from({ length: 3 }).map((_, i) => <Skeleton key={i} className="h-16 w-full rounded-xl" />)}</div>;
  if (checksQ.error) return <EmptyState icon="alert" title={t('dmon.loadFailed')} msg={checksQ.error.message} />;
  const footer = <MonitoringFooter hint={t('dchecks.hint')} screen="checks" label={t('dchecks.manage')} navigate={navigate} onClose={onClose} />;
  if (!checks.length) return <div className="space-y-3"><EmptyState icon="check" title={t('dchecks.empty')} msg={t('dchecks.emptyMsg')} />{footer}</div>;
  return (
    <div className="space-y-2">
      {checks.map((c) => {
        const ct = window.checkType(c.type);
        // The value is shown only when there is no output: a check's output
        // usually states it already ("92% used").
        const value = c.value != null && !c.output ? Math.round(c.value * 10) / 10 + (ct.unit || '') : null;
        return (
          <div key={c.id} className="rounded-xl border border-line bg-card p-3.5 flex items-start gap-3">
            <Icon name={ct.icon} size={15} className="text-muted mt-0.5 shrink-0" />
            <div className="min-w-0 flex-1">
              <div className="text-[13px] text-ink font-medium truncate">{c.name}</div>
              <div className="text-[11.5px] text-faint mt-0.5 flex flex-wrap items-center gap-x-1.5">
                <span>{ct.label}</span><span>·</span><span>{ct.server ? t('rules.server') : fmtInterval(c.interval_sec)}</span><span>·</span><MonitoringSource row={c} />
              </div>
              {c.output && <div className="text-[11.5px] text-muted mono mt-1 truncate" title={c.output}>{c.output}</div>}
              <div className="text-[11px] text-faint mt-0.5">
                {ct.server ? t(c.governing === true ? 'rules.effective' : c.governing === false ? 'rules.notEffective' : 'rules.priority') : c.last_result_at ? t('dchecks.lastResult', { when: timeAgo(c.last_result_at) }) : t('dchecks.noResult')}
                {value != null && <span className="mono"> · {value}</span>}
              </div>
            </div>
            <StatusPill status={ct.server ? 'info' : c.status} label={ct.server ? t('rules.server') : undefined} size="sm" />
          </div>
        );
      })}
      {footer}
    </div>
  );
}

/* device tasks tab: the enabled tasks the scheduler runs on this device, with
   their last run here */
function DeviceTasks({ id, navigate, onClose }) {
  const tasksQ = useQuery([id, 'device-tasks'], () => api.listDeviceTasks(id), { invalidateOn: ['tasks', 'policies', 'jobs'], poll: 15000 });
  const tasks = tasksQ.data?.tasks || [];
  if (tasksQ.loading) return <div className="space-y-2">{Array.from({ length: 3 }).map((_, i) => <Skeleton key={i} className="h-16 w-full rounded-xl" />)}</div>;
  if (tasksQ.error) return <EmptyState icon="alert" title={t('dmon.loadFailed')} msg={tasksQ.error.message} />;
  const footer = <MonitoringFooter hint={t('dtasks.hint')} screen="tasks" label={t('dtasks.manage')} navigate={navigate} onClose={onClose} />;
  if (!tasks.length) return <div className="space-y-3"><EmptyState icon="tasks" title={t('dtasks.empty')} msg={t('dtasks.emptyMsg')} />{footer}</div>;
  return (
    <div className="space-y-2">
      {tasks.map((task) => (
        <div key={task.id} className="rounded-xl border border-line bg-card p-3.5 flex items-start gap-3">
          <Icon name="tasks" size={15} className="text-muted mt-0.5 shrink-0" />
          <div className="min-w-0 flex-1">
            <div className="text-[13px] text-ink font-medium truncate">{task.name}</div>
            <div className="text-[11.5px] text-faint mt-0.5 flex flex-wrap items-center gap-x-1.5">
              <span className="inline-flex items-center gap-1"><Icon name="clock" size={12} />{window.taskSchedule(task)}</span>{task.timeout_sec && task.timeout_sec !== 600 && <><span>·</span><span>{t('jobs.timeoutValue', { duration: fmtDuration(task.timeout_sec) })}</span></>}<span>·</span><MonitoringSource row={task} />
            </div>
            <div className="text-[11px] text-faint mt-0.5">{task.last_run_at ? t('dtasks.lastRun', { when: timeAgo(task.last_run_at) }) : t('dtasks.neverRun')}</div>
          </div>
        </div>
      ))}
      {footer}
    </div>
  );
}

/* run script form */

// libraryScriptOptions lists saved scripts for the searchable picker: grouped
// by category, categories and names in alphabetical order, uncategorized last.
function libraryScriptOptions(scripts) {
  const byName = (a, b) => a.localeCompare(b, undefined, { sensitivity: 'base', numeric: true });
  return [...scripts]
    .sort((a, b) => (!a.category - !b.category) || byName(a.category || '', b.category || '') || byName(a.name || '', b.name || ''))
    .map((s) => ({ value: s.id, label: s.name || '', group: s.category || t('script.uncategorized') }));
}

function RunScriptForm({ device, onCreated }) {
  const { can } = useAuth();
  const toast = useToast();
  const defShell = device.os.toLowerCase().includes('win') ? 'powershell' : 'bash';
  const [shell, setShell] = useState(defShell);
  const [desc, setDesc] = useState('');
  const [timeoutSec, setTimeoutSec] = useState(600);
  // The editor starts empty with the sample as its placeholder. Starting it
  // with the sample as text made every new script begin with deleting it.
  const [script, setScript] = useState('');
  const sample = { powershell: 'Get-Service | Where-Object Status -eq "Running" | Select-Object -First 10', cmd: 'ipconfig /all', python: 'import platform\nprint(platform.platform())' }[shell] || 'uptime\ndf -h /'; // i18n-ignore: sample scripts
  // The saved script the editor was filled from. Its script variables and
  // parameters reach the device only when the saved script itself runs (by id):
  // a copy of its text carries no binding, and only the built-in RMM_* context
  // would arrive. So while the editor still holds that script, unedited, the job
  // runs it by id; once edited, the form says what no longer goes with it.
  const [lib, setLib] = useState(null);
  const [values, setValues] = useState({});
  const declared = lib?.params || [];
  const bound = !!lib && ((lib.variables || []).length > 0 || declared.length > 0);
  const byId = bound && script === lib.body && shell === lib.shell;
  const edited = bound && !byId;
  const missing = byId && declared.some((p) => !values[p.name]);
  // Someone who may bind script variables to a saved script (scripts.manage
  // and scripts.variables; the server also requires an unrestricted principal)
  // may give a one-off job the same names: it routes no value they could not
  // already route. For anyone else, an edited copy carries none.
  const canBind = can('scripts.manage') && can('scripts.variables');
  const varsQ = useQuery(['script-variables'], () => canBind ? api.listScriptVariables() : Promise.resolve({ variables: [] }), { invalidateOn: ['scripts'] });
  const [vars, setVars] = useState([]);
  const adHocVars = canBind && !byId && shell !== 'cmd' ? vars : [];
  const pickable = (varsQ.data?.variables || []).filter((v) => !v.pending && !vars.includes(v.name)).map((v) => ({ value: v.name, label: v.name }));
  const clear = () => { setScript(''); setDesc(''); setTimeoutSec(600); setShell(defShell); setLib(null); setValues({}); setVars([]); };
  const [busy, setBusy] = useState(false);
  const [runNow, setRunNow] = useState(false);
  const scriptsQ = useQuery(['scripts-pick'], () => can('scripts.view') ? api.listScripts() : Promise.resolve({ scripts: [] }), { invalidateOn: ['scripts'] });
  const cfgQ = useQuery(['config'], () => api.getConfig(), {});
  // Settings ▸ Configuration ▸ Jobs; an older server sends only the server field.
  const cfgJobs = cfgQ.data?.jobs;
  // Skipping approval is for those the instance lets do it, whatever the job
  // carries: the server checks the same setting and permissions.
  const canDirect = can('jobs.manage') && can('settings.manage') && !!(cfgJobs ? cfgJobs.allow_unapproved : cfgQ.data?.server?.allow_unapproved_jobs);
  const direct = canDirect && runNow;

  if (!can('jobs.create')) return <EmptyState icon="shield" title={t('run.readOnly')} msg={t('run.needPerm')} />;

  const submit = async () => {
    setBusy(true);
    try {
      // The default limit is left out, as before limits could be set.
      const timeout = Number(timeoutSec) !== 600 ? { timeout_sec: Number(timeoutSec) } : {};
      if (byId) await api.runLibraryScript(device.id, lib.id, values, { direct, ...timeout });
      else await api.createJob({ agent_id: device.id, shell, script, description: desc || t('run.defaultDesc'), require_approval: !direct, ...(adHocVars.length ? { variables: adHocVars } : {}), ...timeout });
      if (direct) toast.success(t('run.dispatched'), t('run.runningOn', { host: device.hostname }));
      else toast.success(t('run.created'), t('run.queued'));
      onCreated();
    } catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); }
  };

  return (
    <div className="space-y-4 max-w-2xl">
      <div className={cx('flex items-start gap-2.5 rounded-xl border px-3.5 py-3', direct ? 'border-bad/25 bg-badsoft' : 'border-warn/25 bg-warnsoft')}>
        <Icon name="info" size={16} className={cx('mt-0.5 shrink-0', direct ? 'text-bad' : 'text-warn')} />
        <div className="text-[12.5px] text-ink leading-relaxed">{direct
          ? t('run.directOn', { host: device.hostname })
          : t('run.gated', { host: device.hostname })}</div>
      </div>
      {canDirect && (
        <label className="flex items-center gap-2.5 cursor-pointer select-none">
          <input type="checkbox" checked={runNow} onChange={(e) => setRunNow(e.target.checked)} className="h-4 w-4 accent-bad" />
          <span className="text-[12.5px] text-ink">{t('run.immediately')}</span>
          <span className="text-[11.5px] text-faint">{t('run.immediatelyHint')}</span>
        </label>
      )}
      <div className="flex gap-3">
        <Field label={t('deploy.shell')} className="w-44">
          <Select value={shell} onChange={(e) => setShell(e.target.value)}><option value="bash">bash</option><option value="sh">sh</option><option value="powershell">powershell</option><option value="cmd">cmd</option><option value="python">python</option></Select>
        </Field>
        {/* Inserts a copy and springs back to the placeholder. Leaving the chosen
            name selected read as "this job is bound to that library script", so
            an operator writing something ad-hoc looked for a way to deselect —
            when the editor below was theirs to type in all along. A script
            without variables or parameters is submitted as its text; one with
            them runs by id while unedited (see lib above). */}
        {/* Searchable and grouped by category: a library grows to hundreds of
            scripts, too many to scroll through in a plain list. */}
        <Field label={t('run.fromLibrary')} className="flex-1" hint={t('run.fromLibraryHint')}>
          <Combobox value="" placeholder={t('run.startFrom')} options={libraryScriptOptions(scriptsQ.data?.scripts || [])} onChange={(id) => {
            const s = (scriptsQ.data?.scripts || []).find((x) => x.id === id);
            if (!s) return;
            setScript(s.body); setShell(s.shell); setDesc(s.name); setLib(s);
            // An edited copy keeps the script's names for whoever may pass them.
            setVars(canBind ? (s.variables || []) : []);
            setValues(Object.fromEntries((s.params || []).map((p) => [p.name, p.kind === 'enum' ? (p.values || [])[0] || '' : ''])));
            const carries = (s.variables || []).length > 0 || (s.params || []).length > 0;
            toast.info(t('run.loaded', { name: s.name }), carries ? t('run.loadedBoundHint') : t('run.loadedHint'));
          }} />
        </Field>
      </div>
      <Field label={t('common.description')}><Input value={desc} onChange={(e) => setDesc(e.target.value)} placeholder={t('run.whatDoes')} /></Field>
      <JobTimeoutField value={timeoutSec} onChange={setTimeoutSec} />
      <Field label={t('deploy.script')}><CodeEditor value={script} onChange={setScript} shell={shell} minHeight={220} placeholder={sample} /></Field>
      {byId && (
        <div className="rounded-xl border border-line bg-elevated/50 px-3.5 py-3 space-y-3" data-run="library">
          <div className="flex items-start gap-2 text-[12.5px] text-ink"><Icon name="info" size={15} className="mt-0.5 shrink-0 text-brandhi" /><span>{t('run.libraryBound', { name: lib.name })}</span></div>
          {declared.map((p) => (
            <Field key={p.name} label={p.name} hint={p.description || undefined}>
              {p.kind === 'enum'
                ? <Select value={values[p.name]} onChange={(e) => setValues((v) => ({ ...v, [p.name]: e.target.value }))}>{(p.values || []).map((v) => <option key={v} value={v}>{v}</option>)}</Select>
                : <Input className="mono" value={values[p.name]} onChange={(e) => setValues((v) => ({ ...v, [p.name]: e.target.value }))} placeholder={p.pattern} />}
            </Field>
          ))}
        </div>
      )}
      {edited && (
        <div className="flex flex-wrap items-center gap-2.5 rounded-xl border border-warn/25 bg-warnsoft px-3.5 py-3" data-run="edited">
          <Icon name="alert" size={15} className="shrink-0 text-warn" />
          <span className="flex-1 min-w-[220px] text-[12.5px] text-ink">{canBind
            ? t('run.libraryEditedVars', { name: lib.name }) + (declared.length ? ' ' + t('run.libraryEditedParams') : '')
            : t('run.libraryEdited', { name: lib.name })}</span>
          <Button size="sm" variant="secondary" onClick={() => { setScript(lib.body); setShell(lib.shell); setVars(canBind ? (lib.variables || []) : []); }}>{t('run.undoEdits')}</Button>
        </div>
      )}
      {canBind && !byId && (
        <Field label={t('vars.variables')} hint={shell === 'cmd' ? undefined : t('run.varsHint')}>
          {shell === 'cmd'
            ? <div className="text-[12px] text-warn">{t('vars.cmdUnsupported')}</div>
            : <div className="space-y-2" data-run="variables">
                <div aria-label={t('vars.selected')} className="flex flex-wrap gap-1.5">{vars.length === 0
                  ? <span className="text-[12px] text-faint">{t('vars.noneSelected')}</span>
                  : vars.map((name) => <span key={name} className="inline-flex items-center gap-1 rounded-md border border-line bg-raised px-1.5 py-0.5 text-[11.5px]"><code>{name}</code><button type="button" aria-label={t('action.remove') + ': ' + name} onClick={() => setVars((v) => v.filter((x) => x !== name))} className="text-faint hover:text-ink">×</button></span>)}</div>
                <Combobox value="" onChange={(name) => name && setVars((v) => (v.includes(name) ? v : [...v, name]))} options={pickable} placeholder={t('run.addVariable')} />
              </div>}
        </Field>
      )}
      <div className="flex justify-end gap-2">
        {(script || desc) && <Button variant="ghost" icon="close" onClick={clear} disabled={busy}>{t('run.clear')}</Button>}
        <Button variant="primary" icon="plus" loading={busy} onClick={submit} disabled={!script.trim() || missing || !jobTimeoutValid(timeoutSec)}>{direct ? t('run.runNowOn', { host: device.hostname }) : t('run.createGated')}</Button>
      </div>
    </div>
  );
}

// DevicePatches is the device-drawer Patches tab: missing patches + scan/install/
// reboot actions. Self-contained (no cross-file component dependency).
function DevicePatches({ id, hostname }) {
  const { can } = useAuth();
  const toast = useToast();
  // A reboot takes the machine away from whoever is using it: asked, not fired.
  const [confirmReboot, setConfirmReboot] = useState(false);
  const [refreshMetadata, setRefreshMetadata] = useState(false);
  const q = useQuery([id, 'dpatches'], () => api.devicePatches(id), { invalidateOn: ['patches'], poll: 5000 });
  const patches = q.data?.patches || [];
  const approved = patches.filter((p) => p.status === 'approved').length;
  const classColor = (c) => (c === 'security' || c === 'critical') ? 'text-bad' : (c === 'important' || c === 'moderate') ? 'text-warn' : 'text-faint';
  const act = async (fn, msg) => { try { await fn(); toast.info(msg); window.dataBus.emit('patches'); } catch (e) { toast.error(t('common.failed'), e.message); } };
  return (
    <div>
      <p className="text-[12px] text-muted mb-2">{t('pscan.scope')}</p>
      <div className="mb-3"><PatchScanSummary state={q.data?.scan_state} /></div>
      <div className="flex items-center gap-2 mb-3 flex-wrap">
        <div className="text-[12.5px] text-muted flex-1">{approved ? t('dpatch.summary', { items: tn('viewer.items', patches.length), approved }) : tn('viewer.items', patches.length)}</div>
        {can('patches.manage') && <label className="text-[12px] text-muted flex items-center gap-1.5"><input type="checkbox" checked={refreshMetadata} onChange={(e) => setRefreshMetadata(e.target.checked)} />{t('pscan.refresh')}</label>}
        {can('patches.manage') && <Button disabled={q.data?.scan_state?.status === 'pending'} size="sm" variant="secondary" icon="refresh" onClick={() => act(() => api.scanDevicePatches(id, { refresh_metadata: refreshMetadata }), t('dpatch.scanRequested'))}>{t('dpatch.scan')}</Button>}
        {can('patches.manage') && <Button size="sm" variant="primary" icon="download" disabled={!approved} onClick={() => act(() => api.installDevicePatches(id, []), t('dpatch.installing'))}>{t('dpatch.installApproved')}</Button>}
        {can('patches.manage') && <Button size="sm" variant="ghost" icon="refresh" onClick={() => setConfirmReboot(true)}>{t('reboot.button')}</Button>}
      </div>
      {q.loading ? <Skeleton className="h-20 w-full" />
        : !patches.length ? <EmptyState icon="shield" title={t(patchScanVerified(q.data?.scan_state) ? 'dpatch.none' : 'pscan.noneRecorded')} msg={t(patchScanVerified(q.data?.scan_state) ? 'dpatch.noneMsg' : 'pscan.unverified')} />
          : <div className="space-y-1.5">{patches.map((p) => (
            <div key={p.patch_id} className="rounded-lg border border-line bg-card px-3 py-2 text-[12.5px]">
              <div className="flex items-center gap-2.5">
              <span className={cx('text-[10.5px] font-semibold uppercase tracking-wide w-16 shrink-0', classColor(p.classification))}>{tEnum('patch.class', p.classification)}</span>
              <span className="flex-1 min-w-0 truncate text-ink" title={p.title}>{p.title || p.identifier}</span>
              {p.kb && <span className="mono text-faint shrink-0">{p.kb}</span>}
              <span className={cx('text-[11px] shrink-0', p.status === 'installed' ? 'text-ok' : p.status === 'failed' ? 'text-bad' : p.status === 'approved' ? 'text-brandhi' : 'text-faint')}>{tEnum('patch.status', p.status)}</span>
              </div>
              {p.status === 'failed' && p.error && <div data-patch-error className="mt-1 pl-[74px] text-[11.5px] text-bad whitespace-pre-wrap break-words max-h-24 overflow-y-auto">{p.error}</div>}
            </div>
          ))}</div>}
      <ConfirmDialog open={confirmReboot} onClose={() => setConfirmReboot(false)} danger
        title={t('reboot.title', { host: hostname || '' })} body={t('reboot.body')}
        confirmLabel={t('reboot.confirm')} onConfirm={() => act(() => api.rebootDevice(id), t('reboot.requested'))} />
      {patches.some((p) => p.status === 'failed') && <div className="text-[11.5px] text-bad mt-2">{t('dpatch.someFailed')}</div>}
    </div>
  );
}

window.DevicesScreen = DevicesScreen;
window.DeviceDetail = DeviceDetail;

// DevicePanel opens a device's full panel from another screen (an alert, for
// one), optionally on a given tab. Mounted only while open, so the organization
// lists the panel needs are not fetched until then.
function DevicePanel({ id, initialTab, onClose, navigate }) {
  const { can } = useAuth();
  const canSeeOrg = can('clients.view');
  const sitesQ = useQuery(['sites-all'], () => canSeeOrg ? api.listSites() : Promise.resolve({ sites: [] }), { invalidateOn: ['org'] });
  const clientsQ = useQuery(['clients-all'], () => canSeeOrg ? api.listClients() : Promise.resolve({ clients: [] }), { invalidateOn: ['org'] });
  return <DeviceDetail id={id} initialTab={initialTab} onClose={onClose} navigate={navigate}
    sites={canSeeOrg ? sitesQ.data?.sites || [] : []} clients={canSeeOrg ? clientsQ.data?.clients || [] : []} />;
}
window.DevicePanel = DevicePanel;
window.DevicePatches = DevicePatches;
window.RemoteViewer = RemoteViewer;

window.RebootStatusBadge = RebootStatusBadge;
window.rebootPresentation = rebootPresentation;
