/* ui.jsx — shared primitives, query hooks, code viewer. Exports to window. */
const { useState, useEffect, useRef, useCallback, useMemo, createContext, useContext } = React;

const cx = (...a) => a.filter(Boolean).join(' ');

/* ------------------------------ time helpers ------------------------------ */
// Dates and relative times follow the console's language, not the browser's:
// a console set to Portuguese on an English browser said "5m ago" next to
// Portuguese labels. Intl does the wording, so no table entry is needed.
function relTime(value, unit) {
  return new Intl.RelativeTimeFormat(getLocale(), { style: 'narrow', numeric: 'auto' }).format(value, unit);
}
function timeAgo(iso) {
  if (!iso) return '—';
  const s = Math.floor((Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 0) return relTime(0, 'second');
  if (s < 45) return relTime(-s, 'second');
  const m = Math.floor(s / 60); if (m < 60) return relTime(-m, 'minute');
  const h = Math.floor(m / 60); if (h < 24) return relTime(-h, 'hour');
  const d = Math.floor(h / 24); if (d < 30) return relTime(-d, 'day');
  return new Date(iso).toLocaleDateString(getLocale());
}
function fmtTime(iso) { if (!iso) return '—'; return new Date(iso).toLocaleString(getLocale(), { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }); }
function fmtClock(iso) { if (!iso) return '—'; return new Date(iso).toLocaleTimeString(getLocale(), { hour: '2-digit', minute: '2-digit', second: '2-digit' }); }
// Undefined in, em dash out: a missing window on a policy is a blank field, not
// "NaN:NaN" — and never an exception that takes the screen with it.
function minuteToHHMM(m) {
  const n = Number(m);
  if (!Number.isFinite(n)) return '—';
  const h = Math.floor(n / 60); const mm = Math.floor(n % 60);
  return String(h).padStart(2, '0') + ':' + String(mm).padStart(2, '0');
}

// The zone a new schedule starts in: the one this browser runs in, since that
// is the clock a person picks a time by. A schedule's times are read in its
// zone on the server, never in the server's own.
function browserTimezone() {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'; } catch { return 'UTC'; }
}
// "03:00 America/New_York": a schedule's time with the zone it is read in, so
// nobody takes a UTC time for their own. Schedules from before zones are UTC.
function scheduleZone(tz) { return tz || 'UTC'; }

/* --------------------------- query / mutation ----------------------------- */
function useQuery(deps, fn, opts = {}) {
  const [state, setState] = useState({ data: opts.initial, loading: true, error: null });
  const fnRef = useRef(fn); fnRef.current = fn;
  const mounted = useRef(true);
  const seqRef = useRef(0);
  const inFlightRef = useRef(false);
  const load = useCallback(async (silent, skipIfBusy) => {
    if (skipIfBusy && inFlightRef.current) return;
    const seq = ++seqRef.current;
    inFlightRef.current = true;
    if (!silent) setState((s) => ({ ...s, loading: s.data === undefined }));
    try { const d = await fnRef.current(); if (mounted.current && seq === seqRef.current) setState({ data: d, loading: false, error: null }); }
    catch (e) { if (mounted.current && seq === seqRef.current) setState((s) => ({ ...s, loading: false, error: e })); }
    finally { if (seq === seqRef.current) inFlightRef.current = false; }
  }, []);
  useEffect(() => {
    mounted.current = true; load();
    const invalidate = opts.invalidateOn;
    const off = window.dataBus.sub((k) => { if (k === '*' || !invalidate || invalidate.includes(k)) load(true); });
    let timer; if (opts.poll) timer = setInterval(() => load(true, true), opts.poll);
    return () => { mounted.current = false; off(); if (timer) clearInterval(timer); };
    // eslint-disable-next-line
  }, deps);
  return { ...state, refetch: () => load(true) };
}

function useMutation(fn) {
  const [pending, setPending] = useState(false);
  const run = useCallback(async (...args) => { setPending(true); try { return await fn(...args); } finally { setPending(false); } }, [fn]);
  return [run, pending];
}

/* -------------------------------- toasts ---------------------------------- */
const ToastCtx = createContext(null);
function useToast() { return useContext(ToastCtx); }
function ToastProvider({ children }) {
  const [toasts, setToasts] = useState([]);
  const push = useCallback((note) => {
    const id = Math.random().toString(36).slice(2);
    setToasts((x) => [...x, { id, ...note }]);
    setTimeout(() => setToasts((x) => x.filter((y) => y.id !== id)), note.duration || 4200);
  }, []);
  const toast = useMemo(() => ({
    success: (title, msg) => push({ kind: 'success', title, msg }),
    error: (title, msg) => push({ kind: 'error', title, msg }),
    info: (title, msg) => push({ kind: 'info', title, msg }),
  }), [push]);
  return (
    <ToastCtx.Provider value={toast}>
      {children}
      <div className="fixed bottom-5 right-5 z-[200] flex flex-col gap-2.5 w-[360px] max-w-[calc(100vw-2rem)]">
        {toasts.map((note) => {
          const c = note.kind === 'success' ? 'ok' : note.kind === 'error' ? 'bad' : 'run';
          const icon = note.kind === 'success' ? 'approve' : note.kind === 'error' ? 'alert' : 'info';
          return (
            <div key={note.id} className="animate-slide-in flex gap-3 items-start rounded-xl border border-line bg-elevated/95 backdrop-blur-sm px-3.5 py-3 shadow-2xl shadow-black/40">
              <span className={`mt-0.5 text-${c}`}><Icon name={icon} size={17} /></span>
              <div className="min-w-0 flex-1">
                <div className="text-[13px] font-semibold text-ink">{note.title}</div>
                {note.msg && <div className="text-[12.5px] text-muted mt-0.5 leading-snug break-words">{note.msg}</div>}
              </div>
            </div>
          );
        })}
      </div>
    </ToastCtx.Provider>
  );
}

/* -------------------------------- buttons --------------------------------- */
function Button({ variant = 'secondary', size = 'md', icon, iconRight, children, className = '', loading, ...rest }) {
  const base = 'inline-flex items-center justify-center gap-2 font-medium rounded-lg transition-all duration-150 select-none disabled:opacity-45 disabled:pointer-events-none whitespace-nowrap focus:outline-hidden focus-visible:ring-2 focus-visible:ring-brand/60';
  const sizes = { sm: 'h-7 px-2.5 text-[12.5px]', md: 'h-9 px-3.5 text-[13px]', lg: 'h-11 px-5 text-[14px]', icon: 'h-9 w-9' };
  const variants = {
    primary: 'bg-brand text-white hover:bg-brandhi shadow-xs shadow-brand/30',
    secondary: 'bg-raised text-ink border border-line2 hover:border-faint hover:bg-card',
    ghost: 'text-muted hover:text-ink hover:bg-elevated',
    subtle: 'bg-elevated/60 text-muted hover:text-ink hover:bg-elevated border border-line',
    danger: 'bg-bad/15 text-bad border border-bad/30 hover:bg-bad/25',
    success: 'bg-ok text-onok hover:brightness-110 shadow-xs shadow-ok/30 font-semibold',
  };
  return (
    <button className={cx(base, sizes[size], variants[variant], className)} {...rest}>
      {loading ? <Spinner size={size === 'lg' ? 16 : 14} /> : icon && <Icon name={icon} size={size === 'lg' ? 17 : 15} />}
      {children}
      {iconRight && <Icon name={iconRight} size={15} />}
    </button>
  );
}

function Spinner({ size = 16, className = '' }) {
  return <svg width={size} height={size} viewBox="0 0 24 24" className={cx('animate-spin', className)} fill="none"><circle cx="12" cy="12" r="9" stroke="currentColor" strokeOpacity="0.25" strokeWidth="3" /><path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" strokeWidth="3" strokeLinecap="round" /></svg>;
}

/* ------------------------------ status pill ------------------------------- */
// Colour per status; the label is t('status.<name>'), looked up at render so a
// language change reaches pills already on screen.
const STATUS_META = {
  online: 'ok', completed: 'ok', passing: 'ok',
  awaiting_approval: 'warn', pending: 'warn', warning: 'warn', acked: 'warn', new: 'warn',
  running: 'run', sent: 'run', info: 'run', suppressed: 'run',
  failed: 'bad', offline: 'bad', rejected: 'bad', failing: 'bad', error: 'bad',
  resolved: 'muted', disabled: 'muted', unknown: 'muted',
};
function statusLabel(status) { return STATUS_META[status] ? t('status.' + status) : status; }
function StatusPill({ status, label, size = 'md', pulse }) {
  const m = STATUS_META[status] ? { c: STATUS_META[status], label: t('status.' + status) } : { c: 'muted', label: label || status };
  const c = m.c;
  const animate = pulse && (status === 'running' || status === 'sent' || status === 'pending');
  const colorMap = {
    ok: 'text-ok bg-oksoft border-ok/25', warn: 'text-warn bg-warnsoft border-warn/25',
    run: 'text-run bg-runsoft border-run/25', bad: 'text-bad bg-badsoft border-bad/25',
    muted: 'text-faint bg-raised border-line2',
  };
  return (
    <span className={cx('inline-flex items-center gap-1.5 rounded-full border font-medium whitespace-nowrap', colorMap[c], size === 'sm' ? 'px-1.5 py-0.5 text-[10.5px]' : 'px-2 py-[3px] text-[11.5px]')}>
      <span className={cx('rounded-full', size === 'sm' ? 'h-1.5 w-1.5' : 'h-[7px] w-[7px]', c === 'ok' ? 'bg-ok' : c === 'warn' ? 'bg-warn' : c === 'run' ? 'bg-run' : c === 'bad' ? 'bg-bad' : 'bg-faint', animate && 'animate-pulse')} />
      {label || m.label}
    </span>
  );
}

/* ----------------------------- card / panel ------------------------------- */
function Card({ children, className = '', ...rest }) {
  return <div className={cx('rounded-2xl border border-line bg-card', className)} {...rest}>{children}</div>;
}

/* ------------------------------ drawer ------------------------------------ */
function Drawer({ open, onClose, children, width = 'max-w-[840px]' }) {
  useEffect(() => {
    if (!open) return;
    const h = (e) => { if (e.key === 'Escape') onClose(); };
    window.addEventListener('keydown', h); return () => window.removeEventListener('keydown', h);
  }, [open, onClose]);
  if (!open) return null;
  return (
    <div className="fixed inset-0 z-[120]">
      <div className="absolute inset-0 bg-black/55 backdrop-blur-[2px] animate-fade-in" onClick={onClose} />
      <div className={cx('absolute right-0 top-0 h-full w-full bg-panel border-l border-line shadow-2xl animate-slide-in flex flex-col', width)}>
        {children}
      </div>
    </div>
  );
}

/* ------------------------------- modal ------------------------------------ */
function Modal({ open, onClose, children, width = 'max-w-lg' }) {
  useEffect(() => {
    if (!open) return;
    const h = (e) => { if (e.key === 'Escape') onClose(); };
    window.addEventListener('keydown', h); return () => window.removeEventListener('keydown', h);
  }, [open, onClose]);
  if (!open) return null;
  return (
    <div className="fixed inset-0 z-[140] flex items-center justify-center p-4">
      <div className="absolute inset-0 bg-black/60 backdrop-blur-[2px] animate-fade-in" onClick={onClose} />
      <div className={cx('relative w-full max-h-[calc(100vh-2rem)] overflow-y-auto scroll-area rounded-2xl border border-line bg-panel shadow-2xl animate-scale-in', width)}>{children}</div>
    </div>
  );
}

/* -------------------------------- tabs ------------------------------------ */
function Tabs({ tabs, value, onChange, className = '' }) {
  return (
    <div className={cx('flex items-center gap-1 border-b border-line', className)}>
      {tabs.map((tab) => (
        <button key={tab.value} onClick={() => onChange(tab.value)}
          className={cx('relative px-3.5 h-9 text-[13px] font-medium transition-colors -mb-px border-b-2',
            value === tab.value ? 'text-ink border-brand' : 'text-faint border-transparent hover:text-muted')}>
          {tab.label}{tab.count != null && <span className="ml-1.5 text-[11px] text-faint tabular">{tab.count}</span>}
        </button>
      ))}
    </div>
  );
}

/* ------------------------------ form controls ----------------------------- */
function Field({ label, hint, children, className = '' }) {
  return (
    <label className={cx('block', className)}>
      {label && <div className="text-[12px] font-medium text-muted mb-1.5">{label}</div>}
      {children}
      {hint && <div className="text-[11.5px] text-faint mt-1">{hint}</div>}
    </label>
  );
}
const inputCls = 'w-full h-9 rounded-lg bg-app border border-line2 px-3 text-[13px] text-ink placeholder:text-faint focus:outline-hidden focus:border-brand focus:ring-2 focus:ring-brand/25 transition';
function Input(props) { return <input {...props} className={cx(inputCls, props.className)} />; }
// JobTimeoutField is the time limit a job or task gets on the device, in
// seconds, with the limit spelled out beside it. An invalid value is marked and
// its form keeps the submit button off (jobTimeoutValid) instead of sending it.
function JobTimeoutField({ value, onChange, className }) {
  const ok = jobTimeoutValid(value);
  return (
    <Field label={t('jobs.timeoutLabel')} hint={t('jobs.timeoutHint')} className={className}>
      <div className="flex items-center gap-2">
        <Input type="number" min="5" max="86400" step="1" aria-label={t('jobs.timeoutLabel')} aria-invalid={!ok} value={value} onChange={(e) => onChange(e.target.value)} className={cx('w-32', !ok && 'border-bad')} />
        {ok && <span className="text-[12px] text-faint tabular">{fmtDuration(Number(value))}</span>}
      </div>
    </Field>
  );
}
function Textarea(props) { return <textarea {...props} className={cx('w-full rounded-lg bg-app border border-line2 px-3 py-2 text-[13px] text-ink placeholder:text-faint focus:outline-hidden focus:border-brand focus:ring-2 focus:ring-brand/25 transition resize-none', props.className)} />; }
function Select({ children, ...props }) {
  return (
    <div className="relative">
      <select {...props} className={cx(inputCls, 'appearance-none pr-8 cursor-pointer', props.className)}>{children}</select>
      <Icon name="chevdown" size={14} className="absolute right-2.5 top-1/2 -translate-y-1/2 text-faint pointer-events-none" />
    </div>
  );
}
// ExecutionModeBadge names the privilege tier a script runs in (issue #349).
// Elevated runs with the agent's own rights (SYSTEM on Windows, root elsewhere):
// it is the exception and the one a reviewer has to notice, so it is the one
// that is lit. Sandboxed is the quiet default. A row without a mode shows
// nothing rather than a claim.
function ExecutionModeBadge({ mode, size = 'md', className }) {
  if (mode !== 'elevated' && mode !== 'sandboxed') return null;
  const elevated = mode === 'elevated';
  const small = size === 'sm';
  return (
    <span title={t(elevated ? 'execmode.elevatedHint' : 'execmode.sandboxedHint')}
      className={cx('inline-flex items-center gap-1 rounded-md border font-semibold whitespace-nowrap',
        elevated ? 'text-warn bg-warnsoft border-warn/40' : 'text-faint bg-raised border-line2',
        small ? 'px-1.5 py-0.5 text-[10px]' : 'px-2 py-[3px] text-[11.5px]', className)}>
      <Icon name={elevated ? 'shield' : 'lock'} size={small ? 10 : 12} />
      {t(elevated ? 'execmode.elevated' : 'execmode.sandboxed')}
    </span>
  );
}
// ExecutionModeNotice is what a reviewer reads next to an elevated script,
// where it waits for approval or for a review. Nothing is shown for a
// sandboxed one: the notice would be noise on the common case.
function ExecutionModeNotice({ mode, text, className }) {
  if (mode !== 'elevated') return null;
  return (
    <div role="note" className={cx('rounded-lg border border-warn/30 bg-warnsoft px-3 py-2 text-[12px] text-warn flex items-start gap-2', className)}>
      <Icon name="shield" size={13} className="mt-0.5 shrink-0" />
      <span>{text || t('execmode.reviewElevated')}</span>
    </div>
  );
}
// AgentUpdateNotice tells an operator that a sandboxed script is on hold, not
// failed, because the device's agent predates the mode and would run it with
// full rights: the job is sent once the agent is updated. Shown on the card
// itself, not behind the expander, since a held job would otherwise look stuck.
function AgentUpdateNotice({ version, count, className }) {
  if (!version) return null;
  return (
    <div role="note" className={cx('rounded-lg border border-warn/30 bg-warnsoft px-3 py-2 text-[12px] text-warn flex items-start gap-2', className)}>
      <Icon name="download" size={13} className="mt-0.5 shrink-0" />
      <span>{count ? t('execmode.updateAgentBatch', { version, n: count }) : t('execmode.updateAgent', { version })}</span>
    </div>
  );
}
// ExecutionModeField picks the tier. It starts on sandboxed wherever something
// new is created, so full rights are a choice made on this screen, and it says
// what each one means beside the choice.
function ExecutionModeField({ value, onChange, className, disabled }) {
  const elevated = value === 'elevated';
  return (
    <Field label={t('execmode.label')} className={className}
      hint={<span className={elevated ? 'text-warn' : undefined}>{t(elevated ? 'execmode.elevatedHint' : 'execmode.sandboxedHint')}</span>}>
      <Select aria-label={t('execmode.label')} value={elevated ? 'elevated' : 'sandboxed'} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
        <option value="sandboxed">{t('execmode.sandboxed')}</option>
        <option value="elevated">{t('execmode.elevatedOption')}</option>
      </Select>
    </Field>
  );
}
// TimezoneSelect lists every IANA zone this browser knows, UTC first, and
// keeps the current value even when the browser does not list it.
function TimezoneSelect({ value, onChange, ...props }) {
  const zones = useMemo(() => {
    let list = [];
    try { list = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : []; } catch { list = []; }
    const all = new Set(['UTC', ...list]);
    if (value) all.add(value);
    return [...all];
  }, [value]);
  return <Select value={value || 'UTC'} onChange={(e) => onChange(e.target.value)} {...props}>{zones.map((z) => <option key={z} value={z}>{z}</option>)}</Select>;
}
// Combobox is a searchable single-select. Drop-in for <Select> when the option
// list is long: options are [{ value, label, group? }]; typing filters by label
// (and group). Keeps the native Select styling so the two read the same.
// creatable turns the picker into "choose one of these, or name a new one": the
// search box doubles as the field for a value that does not exist yet, offered
// as an explicit "Create …" row. Without it a free-text field is the only way to
// file something under a new name, and free text is how one category becomes
// two that differ by a keystroke.
// With creatable the value need not appear in options, so it is displayed as
// typed rather than falling back to the placeholder.
function Combobox({ value, onChange, options = [], placeholder = t('ui.select'), disabled, className, creatable }) {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState('');
  const ref = useRef(null);
  const inputRef = useRef(null);
  useEffect(() => {
    if (!open) return;
    const onDoc = (e) => { if (ref.current && !ref.current.contains(e.target)) setOpen(false); };
    document.addEventListener('mousedown', onDoc);
    return () => document.removeEventListener('mousedown', onDoc);
  }, [open]);
  useEffect(() => { if (open && inputRef.current) inputRef.current.focus(); }, [open]);
  const selected = options.find((o) => o.value === value);
  const ql = q.trim().toLowerCase();
  const filtered = ql ? options.filter((o) => o.label.toLowerCase().includes(ql) || (o.group || '').toLowerCase().includes(ql)) : options;
  const groups = [];
  filtered.forEach((o) => {
    const g = o.group || '';
    let bucket = groups.find((x) => x.name === g);
    if (!bucket) { bucket = { name: g, items: [] }; groups.push(bucket); }
    bucket.items.push(o);
  });
  const pick = (v) => { onChange(v); setOpen(false); setQ(''); };
  // Offer creation only for a name that is not already on the list — otherwise
  // "Create Networking" would sit under the Networking that already exists.
  const typed = q.trim();
  const canCreate = creatable && typed !== '' && !options.some((o) => o.label.toLowerCase() === typed.toLowerCase());
  const shown = selected ? selected.label : (creatable && value ? value : placeholder);
  return (
    <div className={cx('relative', className)} ref={ref}>
      <button type="button" disabled={disabled} onClick={() => setOpen((v) => !v)}
        className={cx(inputCls, 'appearance-none pr-8 text-left flex items-center', disabled ? 'opacity-60 cursor-not-allowed' : 'cursor-pointer', !selected && !(creatable && value) && 'text-faint')}>
        <span className="truncate">{shown}</span>
      </button>
      <Icon name="chevdown" size={14} className="absolute right-2.5 top-1/2 -translate-y-1/2 text-faint pointer-events-none" />
      {open && (
        <div className="absolute z-30 mt-1 w-full rounded-lg bg-raised border border-line shadow-xl overflow-hidden">
          <div className="p-1.5 border-b border-line">
            <div className="relative">
              <Icon name="search" size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-faint" />
              <input ref={inputRef} value={q} onChange={(e) => setQ(e.target.value)} placeholder={creatable ? t('ui.searchOrCreate') : t('ui.search')}
                className={cx(inputCls, 'h-8 pl-8')}
                onKeyDown={(e) => {
                  if (e.key === 'Escape') { setOpen(false); return; }
                  // Enter commits the typed name, so naming a new one never needs
                  // the mouse.
                  if (e.key === 'Enter' && canCreate) { e.preventDefault(); pick(typed); }
                }} />
            </div>
          </div>
          <div className="max-h-60 overflow-auto py-1">
            {groups.length === 0 && !canCreate && <div className="px-3 py-2 text-[12px] text-faint">{t('ui.noMatches')}</div>}
            {canCreate && (
              <button type="button" onClick={() => pick(typed)}
                className="w-full text-left px-3 py-1.5 text-[13px] flex items-center gap-2 text-brandhi hover:bg-app [.light_&]:hover:bg-elevated transition">
                <Icon name="plus" size={14} className="shrink-0" />
                <span className="truncate">{t('ui.createNamed', { name: typed })}</span>
              </button>
            )}
            {canCreate && groups.length > 0 && <div className="my-1 border-t border-line" />}
            {groups.map((g) => (
              <div key={g.name || '_'}>
                {g.name && <div className="px-3 pt-1.5 pb-0.5 text-[10.5px] font-semibold uppercase tracking-wide text-faint">{g.name}</div>}
                {g.items.map((o) => (
                  <button key={o.value} type="button" onClick={() => pick(o.value)}
                    className={cx('w-full text-left px-3 py-1.5 text-[13px] flex items-center gap-2 hover:bg-app [.light_&]:hover:bg-elevated transition', o.value === value ? 'text-brandhi' : 'text-ink')}>
                    <span className="truncate flex-1">{o.label}</span>
                    {o.value === value && <Icon name="check" size={14} className="text-brandhi shrink-0" />}
                  </button>
                ))}
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
function Toggle({ checked, onChange, disabled }) {
  return (
    <button type="button" disabled={disabled} onClick={() => onChange(!checked)}
      className={cx('relative h-[22px] w-[38px] rounded-full transition-colors shrink-0 disabled:opacity-40', checked ? 'bg-brand' : 'bg-line2')}>
      <span className={cx('absolute top-[3px] h-4 w-4 rounded-full bg-white transition-all shadow-sm', checked ? 'left-[19px]' : 'left-[3px]')} />
    </button>
  );
}

/* ------------------------------ misc bits --------------------------------- */
function Avatar({ name, size = 28 }) {
  const initials = (name || '?').split(/[@\s._-]/).filter(Boolean).slice(0, 2).map((s) => s[0].toUpperCase()).join('');
  const tone = (name || '').split('').reduce((a, c) => a + c.charCodeAt(0), 0) % 8;
  return <span className={cx('inline-flex items-center justify-center rounded-full font-semibold text-white shrink-0', `avatar-${size}`, `avatar-tone-${tone}`)}>{initials}</span>;
}
function RoleBadge({ role }) {
  const map = { admin: 'text-brandhi bg-brandsoft border-brand/30', tech: 'text-run bg-runsoft border-run/25', readonly: 'text-faint bg-raised border-line2' };
  const builtin = role === 'admin' || role === 'tech' || role === 'readonly';
  return <span className={cx('inline-flex items-center rounded-md border px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wide', map[role] || map.readonly)}>{builtin ? t('role.' + role) : role}</span>;
}
function Kbd({ children }) { return <kbd className="inline-flex items-center h-5 px-1.5 rounded-sm border border-line2 bg-raised text-[10.5px] text-muted font-sans">{children}</kbd>; }

function Skeleton({ className = '' }) { return <div className={cx('relative overflow-hidden rounded-md bg-elevated', className)}><div className="absolute inset-0 -translate-x-full animate-[shimmer_1.4s_infinite] bg-gradient-to-r from-transparent via-white/[0.04] to-transparent" /></div>; }

// One screen that threw while rendering used to take the whole console with it:
// React unmounts the tree, and the operator was left with a white page and no
// navigation — Settings ▸ Configuration did exactly that on a /api/config reply
// without an `ai` block. This keeps a failure to the screen (or settings tab)
// that had it, says so, and leaves the sidebar working. Navigating away mounts a
// fresh one (the key changes); Retry renders this one again.
class ErrorBoundary extends React.Component {
  constructor(props) { super(props); this.state = { error: null }; }
  static getDerivedStateFromError(error) { return { error }; }
  componentDidCatch(error, info) { console.error('openrmm: a screen failed to render', error, info && info.componentStack); }
  render() {
    if (!this.state.error) return this.props.children;
    return (
      <EmptyState icon="alert" title={t('app.screenFailed')} msg={t('app.screenFailedMsg')}
        action={<Button variant="secondary" icon="refresh" onClick={() => this.setState({ error: null })}>{t('action.retry')}</Button>} />
    );
  }
}

function EmptyState({ icon = 'info', title, msg, action }) {
  return (
    <div className="flex flex-col items-center justify-center text-center py-16 px-6">
      <div className="h-12 w-12 rounded-2xl bg-raised border border-line flex items-center justify-center text-faint mb-3.5"><Icon name={icon} size={22} /></div>
      <div className="text-[14px] font-semibold text-ink">{title}</div>
      {msg && <div className="text-[13px] text-muted mt-1 max-w-sm">{msg}</div>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

// Tip labels its child on hover, centred above it. The hidden label still takes
// up room, so a control at the top right of the screen uses place="bottom-end":
// centred above, the label would leave the window at the top and widen a phone's
// page past its right edge.
function Tip({ children, label, place = 'top' }) {
  return (
    <span className="relative group inline-flex">
      {children}
      <span className={cx('pointer-events-none absolute whitespace-nowrap rounded-md bg-raised border border-line2 px-2 py-1 text-[11px] text-ink opacity-0 group-hover:opacity-100 transition-opacity z-50 shadow-lg',
        place === 'bottom-end' ? 'top-full right-0 mt-1.5' : 'bottom-full left-1/2 -translate-x-1/2 mb-1.5')}>{label}</span>
    </span>
  );
}

// copyText copies to the clipboard, falling back to a legacy execCommand path.
// The async Clipboard API (navigator.clipboard) only exists in SECURE contexts
// (HTTPS or localhost); when the console is served over plain HTTP on a LAN IP it
// is undefined, so we drop to a hidden-textarea + execCommand('copy'). Returns
// whether the copy succeeded so the UI only confirms on success.
function copyText(value) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(value).catch(() => execCopy(value));
      return true;
    }
  } catch (e) { /* fall through */ }
  return execCopy(value);
}

function execCopy(value) {
  try {
    const ta = document.createElement('textarea');
    ta.value = value;
    ta.setAttribute('readonly', '');
    ta.className = 'clipboard-fallback';
    document.body.appendChild(ta);
    ta.select();
    ta.setSelectionRange(0, value.length);
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch (e) {
    return false;
  }
}

function CopyButton({ value, label = t('action.copy'), size = 'sm', variant = 'subtle' }) {
  const [done, setDone] = useState(false);
  const toast = useToast();
  const onCopy = () => {
    if (copyText(value)) {
      setDone(true);
      setTimeout(() => setDone(false), 1500);
    } else {
      toast?.error?.(t('ui.copyFailed'), t('ui.copyFailedHint'));
    }
  };
  return (
    <Button size={size} variant={variant} icon={done ? 'approve' : 'copy'} onClick={onCopy}>
      {done ? t('action.copied') : label}
    </Button>
  );
}

/* ============================ CODE HIGHLIGHTER ============================= */
const CODE_COLORS = { comment: 'code-comment', string: 'code-string', variable: 'code-variable', number: 'code-number', flag: 'code-flag', keyword: 'code-keyword', builtin: 'code-builtin', op: 'code-op' };
const BASH_KW = new Set(['set', 'if', 'then', 'else', 'elif', 'fi', 'for', 'while', 'do', 'done', 'case', 'esac', 'function', 'return', 'exit', 'local', 'export', 'in', 'sudo', 'source']);
const BASH_BUILTIN = new Set(['echo', 'apt', 'apt-get', 'find', 'awk', 'df', 'du', 'grep', 'sed', 'cat', 'curl', 'wget', 'systemctl', 'service', 'uptime', 'btrfs', 'mdls', 'defaults', 'rm', 'ls', 'ps', 'kill', 'chmod', 'chown', 'head', 'tail', 'printf', 'ipconfig']);
const PS_KW = new Set(['if', 'else', 'elseif', 'foreach', 'param', 'function', 'try', 'catch', 'finally', 'return', 'while', 'for', 'switch', 'in', 'iex']);
const PY_KW = new Set(['and', 'as', 'assert', 'break', 'class', 'continue', 'def', 'del', 'elif', 'else', 'except', 'finally', 'for', 'from', 'global', 'if', 'import', 'in', 'is', 'lambda', 'nonlocal', 'not', 'or', 'pass', 'raise', 'return', 'try', 'while', 'with', 'yield', 'None', 'True', 'False', 'async', 'await']);
const PY_BUILTIN = new Set(['print', 'len', 'range', 'open', 'str', 'int', 'float', 'bool', 'list', 'dict', 'set', 'tuple', 'sorted', 'sum', 'min', 'max', 'abs', 'enumerate', 'zip', 'isinstance', 'type', 'input', 'format', 'repr', 'exit', 'self']);

function tokenizeLine(line, shell) {
  const isPS = shell === 'powershell';
  const isCmd = shell === 'cmd';
  const isPy = shell === 'python';
  const nodes = []; let key = 0;
  // whole-line comment for cmd REM / ::
  if (isCmd && /^\s*(rem|::)/i.test(line)) { return [<span key={0} className={CODE_COLORS.comment}>{line}</span>]; }
  const re = /(#[^\n]*)|("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')|(\$\{[^}]+\}|\$[A-Za-z_][\w]*|\$[!@#?*]?)|(\b\d+(?:\.\d+)?\b)|(--?[A-Za-z][\w-]*)|([A-Za-z_][\w-]*)/g;
  let last = 0, m;
  while ((m = re.exec(line))) {
    if (m.index > last) nodes.push(<span key={key++}>{line.slice(last, m.index)}</span>);
    let color = null, txt = m[0];
    if (m[1]) color = CODE_COLORS.comment;
    else if (m[2]) color = CODE_COLORS.string;
    else if (m[3]) color = CODE_COLORS.variable;
    else if (m[4]) color = CODE_COLORS.number;
    else if (m[5]) color = CODE_COLORS.flag;
    else if (m[6]) {
      const w = m[6];
      if (isPS) { if (/^[A-Z][a-z]+-[A-Za-z]+$/.test(w)) color = CODE_COLORS.builtin; else if (PS_KW.has(w.toLowerCase())) color = CODE_COLORS.keyword; }
      else if (isPy) { if (PY_KW.has(w)) color = CODE_COLORS.keyword; else if (PY_BUILTIN.has(w)) color = CODE_COLORS.builtin; }
      else { if (BASH_KW.has(w)) color = CODE_COLORS.keyword; else if (BASH_BUILTIN.has(w)) color = CODE_COLORS.builtin; }
    }
    nodes.push(color ? <span key={key++} className={color}>{txt}</span> : <span key={key++}>{txt}</span>);
    last = m.index + m[0].length;
  }
  if (last < line.length) nodes.push(<span key={key++}>{line.slice(last)}</span>);
  return nodes;
}

// CodeBlock, CodeEditor and OutputBlock are dark in both themes, so a line
// inside one takes the dark palette's line colour: border-line follows the
// theme and is near-white on them in the light one. Only their outer edge,
// which sits against the page, follows the theme.
const CODE_SURFACE_LINE = 'border-[#24262f]';
// Status text inside them takes the dark palette's colours for the same
// reason: the light theme's are darker, for contrast on white, and dim here.
const CODE_SURFACE_TEXT = { ok: 'text-[#34d399]', warn: 'text-[#fbbf24]', bad: 'text-[#f87171]' };

// wrap soft-wraps long lines instead of scrolling them sideways. Off by default:
// a script is easier to read when its indentation is literal and a long line is
// visibly long. It is for the one-line commands an operator has to read and copy
// — an install command scrolled off the right edge is one they cannot check
// before running it as Administrator.
function CodeBlock({ code = '', shell = 'bash', maxHeight = 320, showCopy = true, label, dryRun, wrap }) {
  const lines = code.replace(/\n$/, '').split('\n');
  return (
    <div className="rounded-xl border border-line2 bg-[#0a0b0e] overflow-hidden">
      {(label || dryRun || showCopy) && (
        <div className={cx('flex items-center justify-between px-3 h-9 border-b bg-elevated/40', CODE_SURFACE_LINE)}>
          <div className="flex items-center gap-2 min-w-0">
            <Icon name="terminal" size={13} className="text-faint" />
            <span className="text-[11.5px] text-muted font-medium">{label || shell}</span>
            {dryRun && <span className={cx('inline-flex items-center gap-1 rounded-md bg-warnsoft border border-transparent px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide whitespace-nowrap', CODE_SURFACE_TEXT.warn)}><Icon name="eye" size={11} />{t('ui.dryRun')}</span>}
          </div>
          {showCopy && <CopyButton value={code} variant="ghost" size="sm" />}
        </div>
      )}
      <div className={cx('overflow-auto scroll-area mono text-[12.5px] leading-[1.65]', `max-h-code-${maxHeight}`)}>
        <table className="w-full border-collapse">
          <tbody>
            {lines.map((ln, i) => (
              <tr key={i} className="hover:bg-white/[0.02]">
                <td className="select-none text-right pr-3 pl-3 text-[#3a4150] w-10 align-top tabular sticky left-0 bg-[#0a0b0e]">{i + 1}</td>
                <td className={cx('pr-4 py-px align-top text-[#c8d0e0]', wrap ? 'whitespace-pre-wrap break-words' : 'whitespace-pre')}>{tokenizeLine(ln, shell).length ? tokenizeLine(ln, shell) : '\u00a0'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

/* editable code editor: textarea + highlighted underlay */
function CodeEditor({ value, onChange, shell = 'bash', minHeight = 200, placeholder }) {
  const lines = (value || '').split('\n');
  const taRef = useRef(null);
  const preRef = useRef(null);
  const sync = (e) => { if (preRef.current) { preRef.current.scrollTop = e.target.scrollTop; preRef.current.scrollLeft = e.target.scrollLeft; } };
  return (
    <div className="rounded-xl border border-line2 bg-[#0a0b0e] overflow-hidden focus-within:border-brand focus-within:ring-2 focus-within:ring-brand/25 transition">
      <div className={cx('flex items-center gap-2 px-3 h-8 border-b bg-elevated/40', CODE_SURFACE_LINE)}>
        <Icon name="terminal" size={12} className="text-faint" />
        <span className="text-[11px] text-muted font-medium">{shell}</span>
        <span className="ml-auto text-[10.5px] text-faint">{lines.length} lines</span>
      </div>
      <div className={cx('relative mono text-[12.5px] leading-[1.65]', `min-h-code-${minHeight}`)}>
        <pre ref={preRef} aria-hidden="true" className="absolute inset-0 m-0 p-3 overflow-auto whitespace-pre pointer-events-none text-[#c8d0e0]">
          {lines.map((ln, i) => <div key={i}>{tokenizeLine(ln, shell).length ? tokenizeLine(ln, shell) : '\u00a0'}</div>)}
        </pre>
        <textarea ref={taRef} value={value} onChange={(e) => onChange(e.target.value)} onScroll={sync} spellCheck={false} placeholder={placeholder}
          className={cx('absolute inset-0 w-full h-full m-0 p-3 bg-transparent text-transparent caret-white resize-none outline-hidden whitespace-pre overflow-auto scroll-area placeholder:text-faint', `min-h-code-${minHeight}`)} />
      </div>
    </div>
  );
}

/* output console block */
function OutputBlock({ stdout, stderr, exitCode }) {
  const has = stdout || stderr;
  return (
    <div className="rounded-xl border border-line2 bg-[#0a0b0e] overflow-hidden">
      <div className={cx('flex items-center justify-between px-3 h-8 border-b bg-elevated/40', CODE_SURFACE_LINE)}>
        <span className="text-[11.5px] text-muted font-medium flex items-center gap-1.5"><Icon name="terminal" size={12} />{t('ui.output')}</span>
        {exitCode != null && <span className={cx('text-[11px] font-semibold mono', exitCode === 0 ? CODE_SURFACE_TEXT.ok : CODE_SURFACE_TEXT.bad)}>exit {exitCode}</span>}
      </div>
      <div className="p-3 mono text-[12px] leading-relaxed max-h-64 overflow-auto scroll-area whitespace-pre-wrap">
        {stdout && <div className="text-[#c8d0e0]">{stdout}</div>}
        {stderr && <div className={cx('mt-1', CODE_SURFACE_TEXT.bad)}>{stderr}</div>}
        {!has && <div className="text-faint">{t('ui.noOutput')}</div>}
      </div>
    </div>
  );
}

/* sparkline for check history */
function Sparkline({ data, width = 160, height = 36, colorFn }) {
  if (!data || !data.length) return null;
  const vals = data.map((d) => d.value ?? 0);
  const min = Math.min(...vals), max = Math.max(...vals, 1);
  const range = max - min || 1;
  const pts = data.map((d, i) => {
    const x = (i / (data.length - 1 || 1)) * width;
    const y = height - 4 - ((d.value ?? 0) - min) / range * (height - 8);
    return [x, y];
  });
  const path = pts.map((p, i) => (i ? 'L' : 'M') + p[0].toFixed(1) + ' ' + p[1].toFixed(1)).join(' ');
  const last = data[data.length - 1];
  const lc = last.status === 'failing' ? 'var(--bad)' : last.status === 'warning' ? 'var(--warn)' : 'var(--ok)';
  return (
    <svg width={width} height={height} className="overflow-visible">
      <path d={path} fill="none" stroke={lc} strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" opacity="0.85" />
      {pts.length > 0 && <circle cx={pts[pts.length - 1][0]} cy={pts[pts.length - 1][1]} r="2.5" fill={lc} />}
    </svg>
  );
}

/* ------------------------------ csv / download ---------------------------- */
// CSV is for spreadsheet viewing, so formula-like text gets a leading
// apostrophe wherever a cell could begin: at the start of the value and after
// every cell break. A comma is this file's separator, but Excel opens a .csv
// with the regional list separator (';' in pt-BR, de-DE, es-ES) and honours
// quotes only at the start of its own cells, so "x;=1+1" would otherwise give a
// second cell starting with the formula. Leading whitespace, control and
// format characters are looked past. Same policy as the server's
// spreadsheetSafeCell. Typed numbers stay numeric; only the exported
// representation changes, never the source value.
const CSV_FORMULA_PREFIX = /[=+\-@＝＋－＠]/u;
const CSV_CELL_BREAK = /[,;\t\r\n]/;
const CSV_INVISIBLE = /[\p{White_Space}\p{Cc}\p{Cf}]/u;
function csvGuardFormulas(text) {
  const at = [];
  let pending = true, insertAt = 0, i = 0;
  for (const ch of text) {
    if (CSV_CELL_BREAK.test(ch)) { pending = true; insertAt = i + ch.length; }
    else if (pending && !CSV_INVISIBLE.test(ch)) { if (CSV_FORMULA_PREFIX.test(ch)) at.push(insertAt); pending = false; }
    i += ch.length;
  }
  // A value that starts with a tab or line break is guarded as a whole too.
  if (/^[\t\r\n]/.test(text) && at[0] !== 0) at.unshift(0);
  if (!at.length) return text;
  let out = '', prev = 0;
  for (const p of at) { out += text.slice(prev, p) + "'"; prev = p; }
  return out + text.slice(prev);
}
function csvEscape(v, alwaysQuote = false) {
  const text = v == null ? '' : String(v);
  const cell = typeof v === 'number' ? text : csvGuardFormulas(text);
  return alwaysQuote || cell !== text || /[",;\r\n]/.test(cell) ? '"' + cell.replace(/"/g, '""') + '"' : cell;
}
// Audit exports retain their historical all-fields-quoted representation.
function toCSV(headers, rows, alwaysQuote = false) {
  return [headers, ...rows].map((row) => row.map((value) => csvEscape(value, alwaysQuote)).join(',')).join('\r\n');
}
// downloadText saves text as a file from the browser — no server/endpoint write.
function downloadText(name, text, mime) {
  const url = URL.createObjectURL(new Blob([text], { type: (mime || 'text/plain') + ';charset=utf-8' }));
  const a = document.createElement('a');
  a.href = url; a.download = name;
  document.body.appendChild(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/* confirm dialog hook-ish component */
// FormDialog asks for values inside the console, where the browser's
// window.prompt used to: a dialog over the page rather than a popup on top of
// the tab. fields: [{ name, label, type ('text' | 'number' | 'textarea'),
// initial, placeholder, min }]. validate(values) returns an error message, or
// '' when the values are good; onSubmit(values) may be async, and the dialog
// stays open with its button busy until it settles.
function FormDialog({ open, onClose, onSubmit, title, body, fields, submitLabel = t('ui.confirm'), validate, danger }) {
  const initial = () => Object.fromEntries((fields || []).map((f) => [f.name, f.initial ?? '']));
  const [values, setValues] = useState(initial);
  const [formError, setFormError] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (open) { setValues(initial()); setFormError(''); setBusy(false); } }, [open]);
  const label = (s) => String(s || '').replace(/[:：]\s*$/, '');
  const submit = async (e) => {
    if (e) e.preventDefault();
    const problem = validate ? validate(values) : '';
    if (problem) { setFormError(problem); return; }
    setBusy(true);
    try { await onSubmit(values); } finally { setBusy(false); }
  };
  return (
    <Modal open={open} onClose={() => { if (!busy) onClose(); }} width="max-w-md">
      <form className="p-5" onSubmit={submit}>
        <div className="text-[15px] font-semibold text-ink">{title}</div>
        {body && <div className="text-[13px] text-muted mt-1 leading-relaxed">{body}</div>}
        <div className="space-y-3 mt-4">
          {(fields || []).map((f, i) => (
            <Field key={f.name} label={label(f.label)}>
              {f.type === 'textarea'
                ? <Textarea rows={3} value={values[f.name] ?? ''} placeholder={f.placeholder} autoFocus={i === 0} onChange={(e) => { const v = e.target.value; setValues((s) => ({ ...s, [f.name]: v })); setFormError(''); }} />
                : <Input type={f.type === 'number' ? 'number' : 'text'} min={f.min} value={values[f.name] ?? ''} placeholder={f.placeholder} autoFocus={i === 0} onChange={(e) => { const v = e.target.value; setValues((s) => ({ ...s, [f.name]: v })); setFormError(''); }} />}
            </Field>
          ))}
        </div>
        {formError && <div className="mt-3 text-[12px] text-bad">{formError}</div>}
        <div className="flex justify-end gap-2 mt-5">
          <Button type="button" variant="ghost" onClick={onClose} disabled={busy}>{t('action.cancel')}</Button>
          <Button type="submit" variant={danger ? 'danger' : 'primary'} loading={busy}>{submitLabel}</Button>
        </div>
      </form>
    </Modal>
  );
}

function ConfirmDialog({ open, onClose, onConfirm, title, body, confirmLabel = t('ui.confirm'), danger, requireType, blocked }) {
  const [typed, setTyped] = useState('');
  useEffect(() => { if (open) setTyped(''); }, [open]);
  // blocked: the action cannot go ahead as things stand, and the body says why.
  const ok = !blocked && (!requireType || typed.trim().toUpperCase() === requireType.toUpperCase());
  return (
    <Modal open={open} onClose={onClose} width="max-w-md">
      <div className="p-5">
        <div className="flex items-start gap-3">
          <div className={cx('h-9 w-9 rounded-xl flex items-center justify-center shrink-0', danger ? 'bg-badsoft text-bad' : 'bg-brandsoft text-brandhi')}><Icon name={danger ? 'alert' : 'shield'} size={18} /></div>
          <div className="flex-1 min-w-0">
            <div className="text-[15px] font-semibold text-ink">{title}</div>
            <div className="text-[13px] text-muted mt-1 leading-relaxed">{body}</div>
          </div>
        </div>
        {requireType && !blocked && (
          <div className="mt-4">
            <Field label={t('ui.typeToConfirm', { word: requireType })}>
              <Input value={typed} onChange={(e) => setTyped(e.target.value)} placeholder={requireType} autoFocus />
            </Field>
          </div>
        )}
        <div className="flex justify-end gap-2 mt-5">
          <Button variant="ghost" onClick={onClose}>{t('action.cancel')}</Button>
          <Button variant={danger ? 'danger' : 'primary'} disabled={!ok} onClick={() => { onConfirm(); onClose(); }}>{confirmLabel}</Button>
        </div>
      </div>
    </Modal>
  );
}

/* ------------------------------ list paging ------------------------------- */
// Shared pagination controls across operator lists, matching Reports and
// Patches: 50, 100 (default), 250 or 500 items per page, remembered per list in
// localStorage. Tampered or unexpected values always fall back to 100.
const LIST_PAGE_SIZES = [50, 100, 250, 500];
const MIN_LIST_PAGE_SIZE = LIST_PAGE_SIZES[0];
function shouldShowListPager(info) {
  return !!info && (info.total > MIN_LIST_PAGE_SIZE || info.pageCount > 1 || info.current > 0);
}
function readListPageSize(key) {
  try {
    const n = Number(localStorage.getItem(key));
    return LIST_PAGE_SIZES.includes(n) ? n : 100;
  } catch (e) {
    return 100;
  }
}
function saveListPageSize(key, n) {
  const size = LIST_PAGE_SIZES.includes(Number(n)) ? Number(n) : 100;
  try { localStorage.setItem(key, String(size)); } catch (e) {}
  return size;
}
function pageMeta(total, page, pageSize) {
  const size = LIST_PAGE_SIZES.includes(Number(pageSize)) ? Number(pageSize) : 100;
  const count = Math.max(0, Math.floor(Number(total) || 0));
  const pageCount = Math.max(1, Math.ceil(count / size));
  const current = Math.min(Math.max(0, Math.floor(Number(page) || 0)), pageCount - 1);
  const first = count ? current * size + 1 : 0;
  const last = Math.min(count, (current + 1) * size);
  return { total: count, first, last, current, pageCount, pageSize: size };
}
function pageList(items, page, pageSize) {
  const list = Array.isArray(items) ? items : [];
  const meta = pageMeta(list.length, page, pageSize);
  return {
    ...meta,
    items: list.slice(meta.current * meta.pageSize, (meta.current + 1) * meta.pageSize),
  };
}
function useListPaging(storageKey, resetKey) {
  const [pageSize, setPageSize] = useState(() => readListPageSize(storageKey));
  const key = String(resetKey ?? '') + '\n' + pageSize;
  const [paging, setPaging] = useState({ key, page: 0 });
  // Forget the old page synchronously when filters, search, tab or page size
  // change, so returning to an earlier filter always opens at page 1.
  if (paging.key !== key) setPaging({ key, page: 0 });
  const page = paging.key === key ? paging.page : 0;
  const setPage = (next) => setPaging({ key, page: Math.max(0, Math.floor(Number(next) || 0)) });
  const onPageSize = (n) => setPageSize(saveListPageSize(storageKey, n));
  return { page, pageSize, setPage, onPageSize };
}
function ListPager({ name, pageSize, onPageSize, info, onPage, standalone = false }) {
  if (!shouldShowListPager(info)) return null;
  const bar = (
    <div data-pager={name} className={cx('flex flex-wrap items-center justify-between gap-3 px-4 min-h-11 py-1.5', !standalone && 'border-t border-line')}>
      <div className="flex items-center gap-2 text-[12px] text-muted">
        <span>{t('rep.rowsPerPage')}</span>
        <Select aria-label={t('rep.rowsPerPage')} value={String(pageSize)} onChange={(e) => onPageSize(Number(e.target.value))} className="h-7 w-[84px] text-[12px]">
          {LIST_PAGE_SIZES.map((n) => <option key={n} value={String(n)}>{n}</option>)}
        </Select>
        <span className="text-faint tabular">{t('rep.showing', { range: `${info.first}–${info.last}`, total: info.total })}</span>
      </div>
      <div className="flex items-center gap-1.5 text-[12px] text-muted">
        <Button size="icon" variant="ghost" icon="chevleft" disabled={info.current === 0} onClick={() => onPage(info.current - 1)} title={t('rep.prevPage')} />
        <span className="tabular px-1">{t('audit.pageOf', { page: info.current + 1, pages: info.pageCount })}</span>
        <Button size="icon" variant="ghost" icon="chevright" disabled={info.current >= info.pageCount - 1} onClick={() => onPage(info.current + 1)} title={t('rep.nextPage')} />
      </div>
    </div>
  );
  return standalone ? <Card className="mt-4 overflow-hidden">{bar}</Card> : bar;
}

Object.assign(window, {
  cx, timeAgo, fmtTime, fmtClock, minuteToHHMM, browserTimezone, scheduleZone, TimezoneSelect, useQuery, useMutation, useToast, ToastProvider,
  Button, Spinner, StatusPill, STATUS_META, statusLabel, Card, Drawer, Modal, Tabs, Field, Input, JobTimeoutField, ExecutionModeBadge, ExecutionModeNotice, AgentUpdateNotice, ExecutionModeField, Textarea, Select, Combobox, Toggle, inputCls,
  Avatar, RoleBadge, Kbd, Skeleton, EmptyState, ErrorBoundary, Tip, CopyButton, CodeBlock, CodeEditor, OutputBlock, Sparkline, ConfirmDialog, FormDialog,
  csvEscape, toCSV, downloadText,
  LIST_PAGE_SIZES, MIN_LIST_PAGE_SIZE, shouldShowListPager, readListPageSize, saveListPageSize, pageMeta, pageList, useListPaging, ListPager,
});
