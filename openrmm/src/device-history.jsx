/* device-history.jsx — a device's History tab (docs/29-device-history.md).
   One timeline of what the device has done: OS patch installs and failures,
   scripts and scheduled task runs, alerts, restarts, agent updates, remote sessions,
   changes people made to it, and (when asked for) going online and offline.
   The server assembles it from the records that keep each one and leaves out
   the categories the signed-in person may not see. */

const HISTORY_CATEGORIES = ['updates', 'scripts', 'tasks', 'alerts', 'remote', 'device', 'connection'];
// Online/offline is noise most of the time, so it starts switched off.
const HISTORY_DEFAULT = HISTORY_CATEGORIES.filter((c) => c !== 'connection');
const HISTORY_ICONS = { updates: 'shield', scripts: 'script', tasks: 'tasks', alerts: 'alert', remote: 'remote', device: 'devices', connection: 'network' };
const HISTORY_TONES = { ok: 'text-ok', failed: 'text-bad', warning: 'text-warn', pending: 'text-run', info: 'text-faint' };
const HISTORY_AUDIT_KINDS = ['patch.install', 'patch.scan', 'reboot', 'remote.start', 'device.enrolled', 'device.update', 'device.move', 'device.role', 'device.revoke', 'device.credential_rotate'];
const HISTORY_SCAN_ERRORS = ['busy', 'timeout', 'permission', 'output_limit', 'refresh_failed', 'scan_failed', 'unsupported', 'offline', 'refresh_unverified'];

// What happened, in the console's language. Jobs keep the description they
// were created with; audit entries use the audit log's labels.
function historyTitle(it) {
  const d = it.detail || {};
  switch (it.kind) {
    case 'patch_installed':
    case 'patch_failed':
      return t('history.kind.' + it.kind, { name: it.title || d.identifier || '' });
    case 'restarted':
      return t(d.estimated ? 'history.kind.restartEstimated' : 'history.kind.restarted');
    case 'patch_scan_failed':
    case 'online':
    case 'offline':
      return t('history.kind.' + it.kind);
    case 'agent_updated':
      return t('history.kind.agent_updated', { from: d.from || '?', to: d.to || '?' });
    case 'alert_opened':
    case 'alert_reopened':
    case 'alert_resolved':
      return t('history.kind.' + it.kind, { message: it.title || '' });
    default:
      if (it.kind === 'job') return it.title || t('history.cat.' + it.category);
      // Audit entries are what someone asked for, worded as a request so they
      // are not mistaken for the result recorded beside them.
      if (HISTORY_AUDIT_KINDS.includes(it.kind)) return t('history.audit.' + it.kind);
      return window.auditActionLabel ? window.auditActionLabel(it.kind) : it.kind;
  }
}

function historyActor(it) {
  if (!it.actor || it.actor === 'system') return t('history.system');
  if (it.actor === 'agent') return t('history.agent');
  if (it.actor.startsWith('ai:')) return it.actor_name ? t('audit.aiAs', { user: it.actor_name }) : t('history.ai');
  if (it.actor.startsWith('mcp:')) return it.actor_name ? 'MCP · ' + it.actor_name : 'MCP';
  return it.actor_name || it.actor;
}

// The day an entry belongs to, as a heading.
function historyDay(iso) {
  const d = new Date(iso);
  const today = new Date(); today.setHours(0, 0, 0, 0);
  const day = new Date(d); day.setHours(0, 0, 0, 0);
  const diff = Math.round((today - day) / 86400000);
  if (diff === 0) return t('history.today');
  if (diff === 1) return t('history.yesterday');
  return d.toLocaleDateString(getLocale(), { weekday: 'long', month: 'long', day: 'numeric', year: d.getFullYear() === today.getFullYear() ? undefined : 'numeric' });
}

function historyHasDetail(it) {
  const d = it.detail || {};
  return !!(d.error || d.output_tail || d.job_id || d.error_code || d.kb || d.reboot_required);
}

function HistoryOutcome({ it }) {
  const d = it.detail || {};
  if (it.kind === 'job') return d.status ? <StatusPill status={d.status} size="sm" pulse /> : null;
  // An alert's icon already carries its severity.
  if (it.category === 'alerts') return null;
  if (it.outcome === 'failed') return <StatusPill status="failed" label={t('history.outcome.failed')} size="sm" />;
  if (it.outcome === 'ok' && it.category === 'updates') return <StatusPill status="completed" label={t('history.outcome.ok')} size="sm" />;
  return null;
}

function HistoryDetail({ it, navigate, onClose }) {
  const { can } = useAuth();
  const d = it.detail || {};
  const facts = [];
  if (d.kb) facts.push(d.kb);
  if (d.classification) facts.push(tEnum('patch.class', d.classification));
  if (d.exit_code != null) facts.push(t('history.exitCode', { code: d.exit_code }));
  const scanError = d.error_code ? (HISTORY_SCAN_ERRORS.includes(d.error_code) ? d.error_code : 'scan_failed') : '';
  return (
    <div className="px-3.5 pb-3.5 pl-10 space-y-2">
      {facts.length > 0 && <div className="text-[11.5px] text-muted mono">{facts.join(' · ')}</div>}
      {d.reboot_required && <div className="text-[12px] text-warn">{t('history.rebootRequired')}</div>}
      {scanError && <div className="text-[12px] text-bad">{t('pscan.error.' + scanError)}</div>}
      {d.error && <div><div className="text-[10.5px] uppercase tracking-wide text-faint mb-1">{t('history.error')}</div><pre className="mono text-[11.5px] text-bad whitespace-pre-wrap break-words rounded-lg bg-raised border border-line p-2.5">{d.error}</pre></div>}
      {d.output_tail && <div><div className="text-[10.5px] uppercase tracking-wide text-faint mb-1">{t('history.output')}</div><pre className="mono text-[11.5px] text-muted whitespace-pre-wrap break-words rounded-lg bg-raised border border-line p-2.5">{d.output_tail}</pre></div>}
      {d.job_id && navigate && can('jobs.view') && (
        <div className="flex justify-end">
          <Button size="sm" variant="ghost" icon="arrowright" onClick={() => { onClose && onClose(); navigate('jobs', { focus: d.job_id }); }}>{t('history.openJob')}</Button>
        </div>
      )}
    </div>
  );
}

function HistoryRow({ it, open, onToggle, navigate, onClose }) {
  const expandable = historyHasDetail(it);
  const body = (
    <>
      {expandable ? <Icon name={open ? 'chevdown' : 'chevright'} size={14} className="text-faint shrink-0" /> : <span className="w-[14px] shrink-0" />}
      <span className={cx('shrink-0', HISTORY_TONES[it.outcome] || 'text-faint')}><Icon name={HISTORY_ICONS[it.category] || 'dot'} size={15} /></span>
      <div className="min-w-0 flex-1">
        <div className="text-[13px] text-ink truncate" title={historyTitle(it)}>{historyTitle(it)}</div>
        <div className="text-[11.5px] text-faint mt-0.5">
          <span>{t('history.cat.' + it.category)}</span> · <span title={it.actor}>{historyActor(it)}</span> · <span title={fmtTime(it.at)}>{new Date(it.at).toLocaleTimeString(getLocale(), { hour: '2-digit', minute: '2-digit' })}</span>
        </div>
      </div>
      <HistoryOutcome it={it} />
    </>
  );
  return (
    <div data-history={it.id} className={cx('rounded-xl border bg-card transition', open ? 'border-line2' : 'border-line')}>
      {expandable
        ? <button type="button" aria-expanded={open} onClick={onToggle} className="w-full text-left rounded-xl hover:bg-elevated/40 transition p-3 flex items-center gap-3">{body}</button>
        : <div className="p-3 flex items-center gap-3">{body}</div>}
      {open && expandable && <HistoryDetail it={it} navigate={navigate} onClose={onClose} />}
    </div>
  );
}

function DeviceHistory({ device, navigate, onClose }) {
  const id = device.id;
  const toast = useToast();
  const [cats, setCats] = useState(HISTORY_DEFAULT);
  const [problems, setProblems] = useState(false);
  const [expanded, setExpanded] = useState(() => new Set());
  const toggleRow = (rowId) => setExpanded((cur) => { const next = new Set(cur); if (next.has(rowId)) next.delete(rowId); else next.add(rowId); return next; });
  const [paged, setPaged] = useState(null);
  const [loadingMore, setLoadingMore] = useState(false);
  const key = id + '|' + cats.join(',') + '|' + (problems ? 1 : 0);
  // An empty selection still asks the server for none, not for its default.
  const params = { categories: cats.join(',') || 'none', problems: problems ? 1 : undefined };
  const q = useQuery([id, 'history', key], () => api.deviceHistory(id, params), { invalidateOn: ['jobs', 'patches', 'alerts', 'devices'], poll: 30000 });
  useEffect(() => { setPaged(null); }, [id, key]);

  const first = q.data;
  const allowed = first?.categories || HISTORY_CATEGORIES;
  // Once older pages are loaded the list stays as it is, so nothing is skipped
  // between pages; newer activity is offered with a button instead.
  const view = paged && paged.key === key ? paged : (first ? { items: first.items || [], cursor: first.next_cursor, more: first.has_more } : null);
  const newer = !!(paged && paged.key === key && first?.items?.[0] && first.items[0].id !== paged.items[0]?.id);

  const toggle = (c) => setCats((cur) => (cur.includes(c) ? cur.filter((x) => x !== c) : HISTORY_CATEGORIES.filter((x) => x === c || cur.includes(x))));
  const loadMore = async () => {
    if (!view?.cursor) return;
    setLoadingMore(true);
    try {
      const r = await api.deviceHistory(id, { ...params, cursor: view.cursor });
      const seen = new Set(view.items.map((it) => it.id));
      setPaged({ key, items: [...view.items, ...(r.items || []).filter((it) => !seen.has(it.id))], cursor: r.next_cursor, more: r.has_more });
    } catch (e) {
      toast.error(t('history.loadFailed'), e.message);
    } finally {
      setLoadingMore(false);
    }
  };

  const filters = (
    <div className="flex flex-wrap items-center gap-1.5 mb-3">
      <div className="flex flex-wrap gap-1.5" role="group" aria-label={t('history.filterLabel')}>
        {HISTORY_CATEGORIES.filter((c) => allowed.includes(c)).map((c) => (
          <button key={c} type="button" aria-pressed={cats.includes(c)} onClick={() => toggle(c)}
            className={cx('h-8 px-2.5 rounded-lg border text-[12px] transition inline-flex items-center gap-1.5', cats.includes(c) ? 'border-brand bg-brandsoft text-ink' : 'border-line2 text-muted hover:text-ink')}>
            <Icon name={HISTORY_ICONS[c]} size={12} />{t('history.cat.' + c)}
          </button>
        ))}
      </div>
      <div className="flex-1" />
      <label className="inline-flex items-center gap-2 text-[12px] text-muted cursor-pointer">
        <Toggle checked={problems} onChange={setProblems} />{t('history.problems')}
      </label>
    </div>
  );

  if (q.loading && !view) return <div>{filters}<div className="space-y-2">{Array.from({ length: 4 }).map((_, i) => <Skeleton key={i} className="h-14 w-full rounded-xl" />)}</div></div>;
  if (q.error && !view) return <div>{filters}<EmptyState icon="alert" title={t('history.loadFailed')} msg={q.error.message} /></div>;
  const items = view?.items || [];
  if (!items.length) {
    // Categories this person may not see are not something they filtered out.
    const filtered = problems || HISTORY_DEFAULT.some((c) => allowed.includes(c) && !cats.includes(c));
    return <div>{filters}<EmptyState icon="history" title={t(filtered ? 'history.emptyFiltered' : 'history.empty')} msg={t(filtered ? 'history.emptyFilteredMsg' : 'history.emptyMsg')} /></div>;
  }

  const groups = [];
  for (const it of items) {
    const day = historyDay(it.at);
    if (!groups.length || groups[groups.length - 1].day !== day) groups.push({ day, items: [] });
    groups[groups.length - 1].items.push(it);
  }
  return (
    <div>
      {filters}
      {newer && <div className="mb-3"><Button size="sm" variant="secondary" icon="refresh" onClick={() => setPaged(null)}>{t('history.newer')}</Button></div>}
      <div className="space-y-4">
        {groups.map((g) => (
          <section key={g.day}>
            <h3 className="text-[11px] uppercase tracking-wide text-faint font-semibold mb-2">{g.day}</h3>
            <div className="space-y-1.5">
              {g.items.map((it) => <HistoryRow key={it.id} it={it} open={expanded.has(it.id)} onToggle={() => toggleRow(it.id)} navigate={navigate} onClose={onClose} />)}
            </div>
          </section>
        ))}
      </div>
      {view?.more && <div className="flex justify-center mt-4"><Button size="sm" variant="secondary" loading={loadingMore} onClick={loadMore}>{t('history.loadMore')}</Button></div>}
    </div>
  );
}

window.DeviceHistory = DeviceHistory;
