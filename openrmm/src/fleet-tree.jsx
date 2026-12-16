/* Shared Client > Site > Department > device projection. Input is already
   authorized, filtered and sorted by the screen. Never build branches from
   fleet totals. A site shows Department nodes only when at least one device
   in that site belongs to a department. */
function fleetTreeRows(rows, orgOf, idOf, closed = {}, opts = {}) {
  const clients = new Map();
  for (const row of rows) {
    const org = orgOf(row) || {};
    // A known site or department with no resolved parent means metadata is
    // unavailable, not that the device is unassigned. Keep those branches distinct.
    const clientUnavailable = !org.client_id && (!!org.site_id || !!org.group_id);
    const siteUnavailable = !org.site_id && !!org.group_id;
    const clientKey = 'client:' + (org.client_id || (clientUnavailable ? 'unavailable' : 'unassigned'));
    const siteKey = 'site:' + (org.site_id || (siteUnavailable ? 'unavailable:' : 'unassigned:') + clientKey);
    const deptKey = 'dept:' + (org.group_id || 'unassigned:' + siteKey);
    const clientLabel = org.client?.trim();
    const siteLabel = org.site?.trim();
    const deptLabel = org.department?.trim();
    if (!clients.has(clientKey)) clients.set(clientKey, {
      kind: 'client', key: clientKey, fallback: !org.client_id || !clientLabel,
      name: clientLabel || t(org.client_id || clientUnavailable ? 'fleetTree.unknownClient' : 'fleetTree.noClient'),
      sites: new Map(), count: 0,
    });
    const client = clients.get(clientKey);
    if (!client.sites.has(siteKey)) client.sites.set(siteKey, {
      kind: 'site', key: siteKey, fallback: !org.site_id || !siteLabel,
      name: siteLabel || t(org.site_id || siteUnavailable ? 'fleetTree.unknownSite' : 'fleetTree.noSite'),
      departments: new Map(), hasDepartments: false, rows: [], count: 0,
    });
    const site = client.sites.get(siteKey);
    if (org.group_id) site.hasDepartments = true;
    if (!site.departments.has(deptKey)) site.departments.set(deptKey, {
      kind: 'department', key: deptKey, fallback: !org.group_id || !deptLabel,
      name: deptLabel || t(org.group_id ? 'fleetTree.unknownDepartment' : 'fleetTree.noDepartment'),
      rows: [], count: 0,
    });
    const dept = site.departments.get(deptKey);
    const leaf = { kind: 'agent', key: 'agent:' + idOf(row), row };
    site.rows.push(leaf);
    dept.rows.push(leaf);
    client.count++; site.count++; dept.count++;
  }
  const byName = (dir) => (a, b) => {
    if (a.fallback !== b.fallback) return a.fallback ? 1 : -1;
    const compared = a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true }) || a.key.localeCompare(b.key);
    return (dir === 'desc' ? -1 : 1) * compared;
  };
  const out = [];
  for (const client of [...clients.values()].sort(byName(opts.clientDir))) {
    const expanded = !closed[client.key];
    out.push({ kind: client.kind, key: client.key, name: client.name, count: client.count, expanded });
    if (!expanded) continue;
    for (const site of [...client.sites.values()].sort(byName(opts.siteDir))) {
      const siteExpanded = !closed[site.key];
      out.push({ kind: site.kind, key: site.key, name: site.name, count: site.count, expanded: siteExpanded });
      if (!siteExpanded) continue;
      if (site.hasDepartments) {
        for (const dept of [...site.departments.values()].sort(byName(opts.deptDir))) {
          const deptExpanded = !closed[dept.key];
          out.push({ kind: dept.kind, key: dept.key, name: dept.name, count: dept.count, expanded: deptExpanded });
          if (deptExpanded) out.push(...dept.rows.map((entry) => ({ ...entry, depth: 3 })));
        }
      } else {
        out.push(...site.rows.map((entry) => ({ ...entry, depth: 2 })));
      }
    }
  }
  return out;
}

function useFleetTree(screen, available, search) {
  const { user } = useAuth();
  const storageKey = 'rmm-fleet-view:' + (user?.id || user?.username || 'anonymous') + ':' + screen;
  const readMode = () => { try { return localStorage.getItem(storageKey) === 'flat' ? 'flat' : 'tree'; } catch (e) { return 'tree'; } };
  const [preference, setPreference] = useState(() => ({ key: storageKey, mode: readMode() }));
  const [manual, setManual] = useState({});
  // Search starts with all ancestors open. Its temporary toggles never overwrite
  // manual expansion, and a different query starts open again. No polling effect.
  const [searched, setSearched] = useState({ query: '', closed: {} });
  const query = search.trim().toLowerCase();
  // Clear temporary toggles on every query transition, including clearing and
  // later repeating the same search. The derived value is open immediately.
  if (searched.query !== query) setSearched({ query, closed: {} });
  const closed = query ? (searched.query === query ? searched.closed : {}) : manual;
  // The view the viewer chose, and the one shown: the list until there is an
  // organization to draw.
  const preferred = preference.key === storageKey ? preference.mode : readMode();
  const mode = available ? preferred : 'flat';
  const setMode = (value) => {
    setPreference({ key: storageKey, mode: value });
    try { localStorage.setItem(storageKey, value); } catch (e) {}
  };
  const toggle = (key) => {
    if (query) setSearched((s) => {
      const cur = s.query === query ? s.closed : {};
      return { query, closed: { ...cur, [key]: !cur[key] } };
    });
    else setManual((s) => ({ ...s, [key]: !s[key] }));
  };
  return { mode, preferred, setMode, closed, toggle, available };
}

function FleetViewChoice({ tree }) {
  if (!tree.available) return null;
  return <div className="inline-flex gap-1" role="group" aria-label={t('fleetTree.view')}>
    {['flat', 'tree'].map((mode) => <button key={mode} type="button" aria-pressed={tree.mode === mode} onClick={() => tree.setMode(mode)}
      className={cx('h-8 px-2.5 rounded-lg border text-[12px] whitespace-nowrap', tree.mode === mode ? 'border-brand bg-brandsoft text-ink' : 'border-line2 text-muted hover:text-ink')}>{t('fleetTree.' + mode)}</button>)}
  </div>;
}

const FLEET_GROUP_STYLE = {
  client: { cell: 'px-4 py-2', label: 'devices.col.client' },
  site: { cell: 'ps-8 pe-4 py-1.5', label: 'devices.col.site' },
  department: { cell: 'ps-12 pe-4 py-1.5', label: 'devices.col.department' },
};

function FleetGroupRow({ node, colSpan, onToggle }) {
  const style = FLEET_GROUP_STYLE[node.kind] || FLEET_GROUP_STYLE.client;
  return <tr data-fleet-group={node.key} className="bg-elevated border-b border-line">
    <td colSpan={colSpan} className={style.cell}>
      <button type="button" aria-expanded={node.expanded} onClick={(event) => { event.stopPropagation(); onToggle(node.key); }}
        className="w-full text-left inline-flex items-center gap-2 text-[12.5px] font-medium text-ink hover:text-brandhi">
        <Icon name={node.expanded ? 'chevdown' : 'chevright'} size={12} />
        <span className="text-faint text-[11px]">{t(style.label)}</span>
        <span>{node.name}</span><span className="text-faint tabular">{tn('devices.agentCount', node.count)}</span>
      </button>
    </td>
  </tr>;
}

/* One page of a projection, counted in devices rather than lines, so a page
   holds the same number of devices in the list and in the tree. Each page
   repeats the Client, Site and Department rows above its devices, so no device
   is shown without its branch (their counts stay the whole branch's), and a
   collapsed branch stays on the page where its devices would have been, so it
   can still be opened. A page past the end falls back to the last one. */
const FLEET_GROUP_LEVEL = { client: 0, site: 1, department: 2 };
function fleetTreePage(entries, page, pageSize) {
  const size = Math.max(1, Math.floor(Number(pageSize)) || 1);
  const total = entries.reduce((n, entry) => n + (entry.kind === 'agent' ? 1 : 0), 0);
  const pageCount = Math.max(1, Math.ceil(total / size));
  const current = Math.min(Math.max(0, Math.floor(Number(page)) || 0), pageCount - 1);
  const out = [], shown = new Set(), branch = [];
  let seen = 0;
  const place = (entry, at) => {
    if (at !== current) return;
    for (const parent of branch) if (!shown.has(parent.key)) { shown.add(parent.key); out.push(parent); }
    out.push(entry);
  };
  for (const entry of entries) {
    if (entry.kind === 'agent') { place(entry, Math.floor(seen / size)); seen++; continue; }
    branch.length = FLEET_GROUP_LEVEL[entry.kind] ?? 0;
    if (entry.expanded) branch.push(entry);
    else place(entry, Math.min(Math.floor(seen / size), pageCount - 1));
  }
  return { entries: out, total, pageCount, current, first: total ? current * size + 1 : 0, last: Math.min(total, (current + 1) * size) };
}

window.FleetTree = { project: fleetTreeRows, page: fleetTreePage, use: useFleetTree, Choice: FleetViewChoice, GroupRow: FleetGroupRow };
