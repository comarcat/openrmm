/* screens-core.jsx — shared layout helpers, Dashboard, Devices, Device detail */

/* ------------------------------ layout bits ------------------------------- */
function Page({ children, className = '', wide }) {
  return <div className={cx('mx-auto px-3 py-4 sm:px-6 sm:py-6', wide ? 'max-w-[1500px]' : 'max-w-[1240px]', className)}>{children}</div>;
}
function PageHeader({ title, subtitle, actions, children }) {
  return (
    <div className="flex items-start gap-3 sm:gap-4 mb-5 flex-wrap">
      <div className="min-w-0">
        <h1 className="text-[20px] font-semibold text-ink tracking-tight">{title}</h1>
        {subtitle && <p className="text-[13px] text-muted mt-0.5">{subtitle}</p>}
      </div>
      <div className="flex-1" />
      {actions}
      {children}
    </div>
  );
}

/* dropdown menu
   Positioned fixed against the trigger rather than absolutely inside it: these
   menus open from rows that sit in cards with `overflow-hidden` (the users and
   devices tables, the site list), and an absolutely positioned menu is clipped
   by that — the last row's menu was cut off entirely. Fixed positioning escapes
   every ancestor's overflow.
   The direction is chosen from the space available, so a row near the bottom of
   the window opens upward instead of off-screen. GAP is the breathing room the
   old `mt-1.5` gave. */
const DROPDOWN_GAP = 6;
const DROPDOWN_MARGIN = 16;   // never touch the window edge
const DROPDOWN_TYPICAL = 240; // open upward only when less than this fits below

function Dropdown({ trigger, children, align = 'right', width = 'w-52' }) {
  const [open, setOpen] = useState(false);
  const [place, setPlace] = useState(null);
  const ref = useRef(null);

  const locate = () => {
    const r = ref.current?.getBoundingClientRect();
    if (!r) return;
    const below = window.innerHeight - r.bottom;
    const up = below < DROPDOWN_TYPICAL && r.top > below;
    const wMatch = /\bw-(\d+)\b/.exec(width);
    const menuW = wMatch ? Number(wMatch[1]) * 4 : 208;
    const inOverlay = !!ref.current.closest?.('.fixed');
    const bounds = !inOverlay ? ref.current.closest?.('main')?.getBoundingClientRect() : null;
    const minLeft = bounds ? Math.max(DROPDOWN_MARGIN, bounds.left + 8) : DROPDOWN_MARGIN;
    const maxRight = bounds ? Math.min(window.innerWidth - DROPDOWN_MARGIN, bounds.right - 8) : window.innerWidth - DROPDOWN_MARGIN;
    const leftSpace = r.right - minLeft;
    const rightSpace = maxRight - r.left;
    const alignRight = align === 'right'
      ? (leftSpace >= menuW || leftSpace >= rightSpace)
      : (rightSpace < menuW && leftSpace > rightSpace);
    setPlace({
      up,
      ...(up ? { bottom: window.innerHeight - r.top + DROPDOWN_GAP } : { top: r.bottom + DROPDOWN_GAP }),
      ...(alignRight ? { right: Math.max(DROPDOWN_MARGIN, window.innerWidth - r.right) } : { left: Math.max(minLeft, r.left) }),
      maxHeight: (up ? r.top : below) - DROPDOWN_GAP - DROPDOWN_MARGIN,
    });
  };

  useEffect(() => {
    if (!open) return;
    const away = (e) => { if (ref.current && !ref.current.contains(e.target)) setOpen(false); };
    // A fixed menu does not travel with its trigger, so anything that moves the
    // trigger closes it rather than leaving it stranded mid-page.
    const dismiss = () => setOpen(false);
    window.addEventListener('mousedown', away);
    window.addEventListener('resize', dismiss);
    window.addEventListener('scroll', dismiss, true);
    return () => {
      window.removeEventListener('mousedown', away);
      window.removeEventListener('resize', dismiss);
      window.removeEventListener('scroll', dismiss, true);
    };
  }, [open]);

  return (
    <div className="relative" ref={ref}>
      <div onClick={() => { if (!open) locate(); setOpen((o) => !o); }}>{trigger}</div>
      {open && place && (
        <div style={{ position: 'fixed', top: place.top, bottom: place.bottom, left: place.left, right: place.right, maxHeight: place.maxHeight }}
          className={cx('z-50 max-w-[calc(100vw-2rem)] overflow-y-auto scroll-area rounded-xl border border-line2 bg-raised shadow-2xl shadow-black/40 py-1 animate-scale-in', width)}
          onClick={() => setOpen(false)}>
          {children}
        </div>
      )}
    </div>
  );
}
function MenuItem({ icon, children, onClick, danger, disabled, hint }) {
  return (
    <button disabled={disabled} onClick={onClick} className={cx('w-full flex items-center gap-2.5 px-3 py-2 text-[13px] text-left transition disabled:opacity-40 disabled:pointer-events-none [.light_&]:hover:bg-elevated', danger ? 'text-bad hover:bg-bad/10' : 'text-muted hover:text-ink hover:bg-card')}>
      {icon && <Icon name={icon} size={15} className="shrink-0" />}<span className="flex-1">{children}</span>
      {hint && <span className="text-[11px] text-faint">{hint}</span>}
    </button>
  );
}

/* stat tile */
function StatTile({ label, value, icon, tone = 'default', sub, onClick, highlight }) {
  const tones = {
    default: 'text-muted', ok: 'text-ok', warn: 'text-warn', run: 'text-run', bad: 'text-bad', brand: 'text-brandhi',
  };
  return (
    <button onClick={onClick} disabled={!onClick} className={cx('text-left rounded-2xl border bg-card p-4 transition-all', onClick && 'hover:border-line2 hover:bg-elevated cursor-pointer', highlight ? 'border-warn/35 bg-warn/[0.04]' : 'border-line')}>
      <div className="flex items-center justify-between">
        <span className="text-[12px] font-medium text-muted">{label}</span>
        <span className={cx('opacity-80', tones[tone])}><Icon name={icon} size={16} /></span>
      </div>
      <div className={cx('mt-2 text-[26px] font-semibold tracking-tight tabular', tone === 'default' ? 'text-ink' : tones[tone])}>{value}</div>
      {sub && <div className="text-[11.5px] text-faint mt-0.5">{sub}</div>}
    </button>
  );
}

/* role-gated wrapper: hides children for insufficient role, optionally shows disabled */
function Gate({ min, children, fallback = null }) {
  const { can } = useAuth();
  return can(min) ? children : fallback;
}

/* =============================== DASHBOARD ================================= */
// Dashboard sections the user can show/hide via "Customize". Each also has a
// permission gate; a widget only appears when permitted AND not hidden. The
// hidden set is persisted per browser in localStorage.
// Labels are t('dash.widget.<id>'), read at render.
const DASH_WIDGETS = [
  { id: 'ai', perm: 'ai_chat.use' },
  { id: 'stats', perm: null },
  { id: 'awaiting', perm: 'jobs.view' },
  { id: 'activity', perm: 'audit.view' },
  { id: 'alerts', perm: 'alerts.view' },
];
const DASH_HIDDEN_KEY = 'rmm-dash-hidden';
function loadDashHidden() {
  try { return JSON.parse(localStorage.getItem(DASH_HIDDEN_KEY)) || []; } catch { return []; }
}

// The dashboard shows the latest few entries; the audit log has the rest.
const DASH_ACTIVITY_LIMIT = 8;

function DashboardScreen({ navigate }) {
  const { can, role } = useAuth();
  // Counts come from the server, over everything the caller may see: counting
  // here meant downloading the fleet and the latest jobs with their output,
  // and missed a job waiting for approval older than that page.
  const dashQ = useQuery(['dash-summary', role], () => (can('devices.view') || can('jobs.view')) ? api.getDashboard() : Promise.resolve({}), { invalidateOn: ['devices', 'jobs'], poll: (can('devices.view') || can('jobs.view')) ? 5000 : 0 });
  const auditQ = useQuery(['dash-audit', role], () => can('audit.view') ? api.listAudit({ limit: DASH_ACTIVITY_LIMIT }) : Promise.resolve({ entries: [] }), { invalidateOn: ['audit'], poll: can('audit.view') ? 8000 : 0 });
  const alertsQ = useQuery(['dash-alerts', role], () => can('alerts.view') ? api.listAlerts() : Promise.resolve({ alerts: [] }), { invalidateOn: ['alerts'], poll: can('alerts.view') ? 8000 : 0 });
  // Moves and deletions the AI or an MCP client proposed wait for a person just
  // like jobs do, so they count here too. A failure shows nothing rather than
  // breaking the dashboard.
  const opsQ = useQuery(['dash-device-ops', role], () => can('devices.view') ? api.listDeviceOperations().catch(() => ({ operations: [] })) : Promise.resolve({ operations: [] }), { invalidateOn: ['device-ops', 'devices'], poll: can('devices.view') ? 8000 : 0 });
  const [ask, setAsk] = useState('');
  const [hidden, setHidden] = useState(loadDashHidden);
  const show = (id) => !hidden.includes(id);
  const toggleWidget = (id) => setHidden((h) => {
    const next = h.includes(id) ? h.filter((x) => x !== id) : [...h, id];
    try { localStorage.setItem(DASH_HIDDEN_KEY, JSON.stringify(next)); } catch {}
    return next;
  });
  const customizable = DASH_WIDGETS.filter((w) => !w.perm || can(w.perm));

  const deviceCounts = dashQ.data?.devices || { total: 0, online: 0 };
  const jobCounts = dashQ.data?.jobs || { awaiting: 0, failed: 0, failed_window: 24, awaiting_items: [] };
  const alerts = alertsQ.data?.alerts || [];
  const awaiting = jobCounts.awaiting_items || [];
  const pendingOps = window.DeviceBulk.awaiting(opsQ.data?.operations);
  const awaitingTotal = jobCounts.awaiting + pendingOps.length;
  const canSeeApprovals = can('jobs.view') || can('devices.view');
  const openAlerts = alerts.filter((a) => a.status === 'new' || a.status === 'acked');
  const openAlertCount = alertsQ.data?.counts?.open ?? openAlerts.length;

  const submitAsk = () => { if (ask.trim()) { sessionStorage.setItem('rmm-ask', ask.trim()); navigate('chat', { prompt: ask.trim() }); } };

  return (
    <Page wide>
      <PageHeader title={t('title.dashboard')} subtitle={t('dash.subtitle')} actions={
        <Dropdown align="right" width="w-56" trigger={<Button variant="ghost" icon="settings">{t('dash.customize')}</Button>}>
          <div className="px-3 py-1.5 text-[11px] font-semibold uppercase tracking-wide text-faint">{t('dash.showPanels')}</div>
          {customizable.map((w) => (
            <button key={w.id} onClick={(e) => { e.stopPropagation(); toggleWidget(w.id); }}
              className="w-full flex items-center gap-2.5 px-3 py-2 text-[13px] text-left text-muted hover:text-ink hover:bg-card [.light_&]:hover:bg-elevated transition">
              <span className={cx('h-4 w-4 rounded-sm border flex items-center justify-center shrink-0', show(w.id) ? 'bg-brand border-brand text-white' : 'border-line2')}>
                {show(w.id) && <Icon name="check" size={12} />}
              </span>
              <span className="flex-1">{t('dash.widget.' + w.id)}</span>
            </button>
          ))}
        </Dropdown>
      } />

      {show('ai') && can('ai_chat.use') && (
        <Card className="p-4 mb-5 relative overflow-hidden grain">
          <div className="flex items-center gap-3">
            <div className="h-9 w-9 rounded-xl bg-brandsoft border border-brand/30 flex items-center justify-center text-brandhi shrink-0"><Icon name="sparkle" size={18} /></div>
            <input value={ask} onChange={(e) => setAsk(e.target.value)} onKeyDown={(e) => e.key === 'Enter' && submitAsk()}
              placeholder={t('dash.askPlaceholder')}
              className="flex-1 bg-transparent text-[14px] text-ink placeholder:text-faint outline-hidden min-w-0" />
            <Button variant="primary" icon="arrowright" onClick={submitAsk} disabled={!ask.trim()}>{t('dash.ask')}</Button>
          </div>
        </Card>
      )}

      {show('stats') && (
      <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-5 gap-3 mb-5">
        {can('devices.view') && <StatTile label={t('dash.totalDevices')} value={deviceCounts.total} icon="devices" onClick={() => navigate('devices')} />}
        {can('devices.view') && <StatTile label={t('status.online')} value={deviceCounts.online} icon="dot" tone="ok" sub={t('dash.offlineCount', { n: deviceCounts.total - deviceCounts.online })} onClick={() => navigate('devices')} />}
        {canSeeApprovals && <StatTile label={t('dash.widget.awaiting')} value={awaitingTotal} icon="flash" tone="warn" highlight={awaitingTotal > 0} onClick={() => navigate(jobCounts.awaiting === 0 && pendingOps.length > 0 ? 'devices' : 'jobs')} sub={window.DeviceBulk.approvalSummary(jobCounts.awaiting, pendingOps.length)} />}
        {can('alerts.view') && <StatTile label={t('dash.widget.alerts')} value={openAlertCount} icon="alert" tone={openAlerts.some((a) => a.severity === 'error') ? 'bad' : 'warn'} onClick={() => navigate('alerts')} />}
        {can('jobs.view') && <StatTile label={t('dash.recentFailures')} value={jobCounts.failed} icon="reject" tone="bad" sub={t('dash.lastHours', { n: jobCounts.failed_window })} onClick={() => navigate('jobs')} />}
      </div>
      )}

      {(() => {
        const showAwaiting = canSeeApprovals && show('awaiting');
        const showActivity = can('audit.view') && show('activity');
        const showAlerts = can('alerts.view') && show('alerts');
        const leftHasContent = showAwaiting || showActivity;
        if (!leftHasContent && !showAlerts) {
          // Only surface the "everything hidden" hint when the stats/AI rows are
          // also gone — otherwise the grid just collapses silently.
          const nothingElse = !show('stats') && !(show('ai') && can('ai_chat.use'));
          return nothingElse
            ? <Card className="p-10"><EmptyState icon="dashboard" title={t('dash.allHidden')} msg={t('dash.allHiddenMsg')} /></Card>
            : null;
        }
        return (
      <div className="grid lg:grid-cols-3 gap-5">
        {/* Approval queue preview */}
        {leftHasContent && <div className={cx(showAlerts ? 'lg:col-span-2' : 'lg:col-span-3', 'space-y-5')}>
          {showAwaiting && <Card>
            <div className="flex items-center justify-between px-4 h-12 border-b border-line">
              <div className="flex items-center gap-2 text-[13.5px] font-semibold text-ink"><Icon name="flash" size={15} className="text-warn" />{t('dash.widget.awaiting')}</div>
              <button onClick={() => navigate('jobs')} className="text-[12px] text-muted hover:text-ink flex items-center gap-1">{t('dash.viewAll')} <Icon name="chevright" size={13} /></button>
            </div>
            <div className="divide-y divide-line">
              {awaitingTotal === 0 && <div className="px-4 py-8 text-center text-[13px] text-faint">{t('dash.queueClear')}</div>}
              {pendingOps.slice(0, 4).map((op) => (
                <button key={op.id} onClick={() => navigate('devices')} className="w-full text-left px-4 py-3 hover:bg-elevated/50 transition flex items-center gap-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                      <span className="text-[13px] text-ink font-medium truncate">{window.DeviceBulk.describe(op)}</span>
                      <span className="inline-flex items-center gap-1 rounded-md bg-brandsoft border border-brand/25 text-brandhi px-1.5 py-0.5 text-[10px] font-semibold"><Icon name="sparkle" size={10} />{String(op.proposed_by).startsWith('mcp:') ? 'MCP' : t('dash.aiBadge')}</span>
                    </div>
                    <div className="text-[11.5px] text-faint mt-0.5 flex items-center gap-1.5"><Icon name={op.kind === 'delete' ? 'trash' : 'building'} size={12} />{op.description || window.DeviceBulk.proposer(op.proposed_by)} · {timeAgo(op.created_at)}</div>
                  </div>
                  <StatusPill status="awaiting_approval" size="sm" />
                </button>
              ))}
              {awaiting.slice(0, Math.max(0, 4 - pendingOps.length)).map((j) => {
                const ai = j.created_by.startsWith('ai:');
                return (
                  <button key={j.id} onClick={() => navigate('jobs', { focus: j.id })} className="w-full text-left px-4 py-3 hover:bg-elevated/50 transition flex items-center gap-3">
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2">
                        <span className="text-[13px] text-ink font-medium truncate">{j.description}</span>
                        {ai && <span className="inline-flex items-center gap-1 rounded-md bg-brandsoft border border-brand/25 text-brandhi px-1.5 py-0.5 text-[10px] font-semibold"><Icon name="sparkle" size={10} />{t('dash.aiBadge')}</span>}
                      </div>
                      <div className="text-[11.5px] text-faint mt-0.5 flex items-center gap-1.5"><OsIcon os={j.os} size={12} />{j.hostname || j.agent_id} · {timeAgo(j.created_at)}</div>
                    </div>
                    <StatusPill status="awaiting_approval" size="sm" />
                  </button>
                );
              })}
            </div>
          </Card>}

          {showActivity && (
            <Card>
              <div className="px-4 h-12 flex items-center justify-between border-b border-line">
                <div className="flex items-center gap-2 text-[13.5px] font-semibold text-ink"><Icon name="history" size={15} className="text-muted" />{t('dash.widget.activity')}</div>
                <button onClick={() => navigate('audit')} className="text-[12px] text-muted hover:text-ink flex items-center gap-1">{t('dash.auditLog')} <Icon name="chevright" size={13} /></button>
              </div>
              <div className="p-2">
                {(auditQ.data?.entries || []).slice(0, DASH_ACTIVITY_LIMIT).map((e) => <ActivityRow key={e.id} entry={e} />)}
              </div>
            </Card>
          )}
        </div>}

        {showAlerts && <div className="space-y-5">
          <Card>
            <div className="px-4 h-12 flex items-center justify-between border-b border-line">
              <div className="flex items-center gap-2 text-[13.5px] font-semibold text-ink"><Icon name="alert" size={15} className="text-bad" />{t('dash.widget.alerts')}</div>
              <button onClick={() => navigate('alerts')} className="text-[12px] text-muted hover:text-ink flex items-center gap-1">{t('dash.all')} <Icon name="chevright" size={13} /></button>
            </div>
            <div className="divide-y divide-line">
              {openAlerts.length === 0 && <div className="px-4 py-8 text-center text-[13px] text-faint">{t('dash.noAlerts')}</div>}
              {openAlerts.slice(0, 5).map((a) => {
                return (
                  <button key={a.id} onClick={() => navigate('alerts')} className="w-full text-left px-4 py-2.5 hover:bg-elevated/50 transition flex items-start gap-2.5">
                    <span className={cx('mt-1 h-1.5 w-1.5 rounded-full shrink-0', a.severity === 'error' ? 'bg-bad' : a.severity === 'warning' ? 'bg-warn' : 'bg-run')} />
                    <div className="min-w-0 flex-1">
                      <div className="text-[12.5px] text-ink leading-snug">{a.message}</div>
                      <div className="text-[11px] text-faint mt-0.5">{a.agent_hostname || t('dash.fleet')} · {timeAgo(a.created_at)}</div>
                    </div>
                  </button>
                );
              })}
            </div>
          </Card>
        </div>}
      </div>
        );
      })()}
    </Page>
  );
}

const ACTION_META = {
  'job.approve': { icon: 'approve', c: 'text-ok' }, 'job.create': { icon: 'plus', c: 'text-brandhi' },
  'job.reject': { icon: 'reject', c: 'text-bad' }, 'remote.start': { icon: 'remote', c: 'text-run' },
  'alert.ack': { icon: 'eye', c: 'text-warn' }, 'alert.resolve': { icon: 'approve', c: 'text-ok' },
  'alert.raise': { icon: 'alert', c: 'text-bad' }, 'user.create': { icon: 'users', c: 'text-muted' },
  'auth.login': { icon: 'user', c: 'text-muted' }, 'enroll.create': { icon: 'key', c: 'text-muted' },
  'device.site': { icon: 'pin', c: 'text-muted' },
};
function ActivityRow({ entry }) {
  const m = ACTION_META[entry.action] || { icon: 'dot', c: 'text-faint' };
  const ai = entry.actor.startsWith('ai:');
  const detail = entry.detail || {};
  const desc = detail.description || detail.message || detail.reason || detail.check || detail.host || detail.hostname || detail.name || '';
  return (
    <div className="flex items-start gap-3 px-2.5 py-2 rounded-lg hover:bg-elevated/40 transition">
      <div className={cx('mt-0.5 h-6 w-6 rounded-lg bg-raised border border-line flex items-center justify-center shrink-0', m.c)}><Icon name={m.icon} size={13} /></div>
      <div className="min-w-0 flex-1">
        <div className="text-[12.5px] text-ink">
          <span className={cx('font-medium', ai && 'text-brandhi')}>{ai ? t('dash.widget.ai') : entry.actor}</span>
          <span className="text-muted"> {auditActionLabel(entry.action)}</span>
          {desc && <span className="text-faint"> · {desc}</span>}
        </div>
      </div>
      <span className="text-[11px] text-faint shrink-0 mt-0.5">{timeAgo(entry.created_at)}</span>
    </div>
  );
}

window.Page = Page; window.PageHeader = PageHeader; window.Dropdown = Dropdown; window.MenuItem = MenuItem;
window.StatTile = StatTile; window.Gate = Gate; window.DashboardScreen = DashboardScreen; window.ActivityRow = ActivityRow;
// ACTION_META is shared across files (Audit log); the build isolates each file in
// its own block scope, so cross-file references must resolve through the global.
window.ACTION_META = ACTION_META;
