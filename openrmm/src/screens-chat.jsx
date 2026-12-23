/* screens-chat.jsx — AI Chat: sessions, transparent tool steps, proposed-job cards */

// inlineBold renders **bold** spans within a line of text.
function inlineBold(text, keyPrefix) {
  return text.split(/(\*\*[^*]+\*\*)/g).map((p, j) => p.startsWith('**') && p.endsWith('**')
    ? <b key={keyPrefix + j} className="font-semibold text-ink">{p.slice(2, -2)}</b>
    : <span key={keyPrefix + j}>{p}</span>);
}

// isSep reports whether a line is a Markdown table separator (| --- | :--: |).
function isSep(line) {
  const cells = line.trim().replace(/^\||\|$/g, '').split('|');
  return cells.length > 0 && cells.every((c) => /^\s*:?-{2,}:?\s*$/.test(c));
}
function splitRow(line) {
  return line.trim().replace(/^\||\|$/g, '').split('|').map((c) => c.trim());
}

// parseBlocks turns assistant text into blocks: text / table / code(csv).
function parseBlocks(text) {
  const lines = (text || '').split('\n');
  const blocks = [];
  let buf = [];
  const flush = () => { if (buf.length) { blocks.push({ type: 'text', lines: buf }); buf = []; } };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    // fenced code block ```lang ... ```
    const fence = line.match(/^\s*```(\w*)\s*$/);
    if (fence) {
      flush();
      const lang = fence[1].toLowerCase();
      const body = [];
      i++;
      while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) { body.push(lines[i]); i++; }
      blocks.push({ type: 'code', lang, content: body.join('\n') });
      continue;
    }
    // GitHub-style table: a row line followed by a separator line
    if (line.includes('|') && i + 1 < lines.length && isSep(lines[i + 1])) {
      flush();
      const headers = splitRow(line);
      const rows = [];
      i += 2;
      while (i < lines.length && lines[i].includes('|') && lines[i].trim() !== '') { rows.push(splitRow(lines[i])); i++; }
      i--;
      blocks.push({ type: 'table', headers, rows });
      continue;
    }
    buf.push(line);
  }
  flush();
  return blocks;
}

// exportLink finds a download the SERVER minted, in a message the assistant wrote.
//
// It replaces a "Download CSV" button that used to be built from the model's own
// answer — scanning it for a table or a ```csv block and saving that. Which meant
// the file contained what the model had RETYPED, capped at whatever it managed
// to write out, and paid for in tokens twice. At a thousand rows it was not the
// same data as the database held.
//
// The assistant now calls export_audit / export_inventory, which return a signed
// URL, and the rows stream from Postgres to disk without passing through the
// model at all.
const EXPORT_PATH = '/api/exports/csv?token=';
function exportLink(text) {
  const match = String(text || '').match(/https?:\/\/[^\s)\]]*\/api\/exports\/csv\?token=[A-Za-z0-9._~-]+/);
  if (!match) return null;
  // Only the path and query are kept. The origin in the message is whatever the
  // server was configured to advertise, and following it blindly would let a
  // model — or something that reached its context — point a click elsewhere.
  try {
    const url = new URL(match[0]);
    if (!url.pathname.startsWith('/api/exports/csv')) return null;
    return url.pathname + url.search;
  } catch (_) {
    return null;
  }
}

// downloadText saves text as a file from the browser — no server/endpoint write.
function downloadText(name, text, mime) {
  const url = URL.createObjectURL(new Blob([text], { type: (mime || 'text/plain') + ';charset=utf-8' }));
  const a = document.createElement('a');
  a.href = url; a.download = name;
  document.body.appendChild(a); a.click(); a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function renderRich(text) {
  return parseBlocks(text).map((b, bi) => {
    if (b.type === 'table') {
      return (
        <div key={bi} className="my-2 overflow-x-auto rounded-lg border border-line">
          <table className="w-full text-[12px] border-collapse">
            <thead><tr className="bg-elevated/60">{b.headers.map((h, j) => <th key={j} className="text-left font-semibold text-ink px-2.5 py-1.5 border-b border-line whitespace-nowrap">{inlineBold(h, bi + '-h' + j + '-')}</th>)}</tr></thead>
            <tbody>{b.rows.map((r, ri) => <tr key={ri} className="odd:bg-card/40">{r.map((c, ci) => <td key={ci} className="px-2.5 py-1.5 border-b border-line text-muted align-top">{inlineBold(c, bi + '-' + ri + '-' + ci + '-')}</td>)}</tr>)}</tbody>
          </table>
        </div>
      );
    }
    if (b.type === 'code') {
      return <pre key={bi} className="my-2 rounded-lg border border-line bg-[#0a0b0e] p-2.5 text-[11.5px] mono text-[#c8d0e0] overflow-x-auto whitespace-pre">{b.content}</pre>;
    }
    return b.lines.map((line, i) => {
      if (line.trim() === '') return <div key={bi + '-' + i} className="h-2" />;
      const bullet = /^\s*[•\-]\s+/.test(line);
      const clean = line.replace(/^\s*[•\-]\s+/, '');
      return <div key={bi + '-' + i} className={cx('leading-relaxed', bullet && 'flex gap-2 pl-1')}>{bullet && <span className="text-brandhi mt-0.5">•</span>}<span>{inlineBold(clean, bi + '-' + i + '-')}</span></div>;
    });
  });
}

// Mirrors normalizeChatTitle in internal/api/api.go, which trims the title and
// counts code points. An input's maxLength counts UTF-16 units instead, two for
// most emoji, and would stop such a title at half the length the server accepts.
const CHAT_TITLE_MAX = 120;
function chatTitleLength(title) { return [...(title || '').trim()].length; }

function ChatScreen({ navigate }) {
  const sessionsQ = useQuery(['chat-sessions'], () => api.listSessions(), { invalidateOn: ['chat'] });
  const [active, setActive] = useState(null);
  const sessions = sessionsQ.data?.sessions || [];
  const toast = useToast();
  const [confirmDel, setConfirmDel] = useState(null);
  const [renaming, setRenaming] = useState(null); // { id, title, current }
  const [renameBusy, setRenameBusy] = useState(false);
  const renameLength = chatTitleLength(renaming?.title);
  const renameTooLong = renameLength > CHAT_TITLE_MAX;
  const [sessionsOpen, setSessionsOpen] = useState(false);

  // initialize selection + handle dashboard "ask the AI" handoff
  useEffect(() => {
    const prompt = sessionStorage.getItem('rmm-ask');
    if (prompt) {
      sessionStorage.removeItem('rmm-ask');
      api.createSession(prompt.slice(0, 48)).then((s) => { setActive(s.id); setTimeout(() => api.sendMessage(s.id, prompt), 120); });
      return;
    }
    if (!active && sessions.length) setActive(sessions[0].id);
  }, [sessions.length]);

  const newChat = async () => { const s = await api.createSession(''); setActive(s.id); setSessionsOpen(false); };
  const delSession = async () => {
    const sess = confirmDel; if (!sess) return;
    try { await api.deleteSession(sess.id); if (active === sess.id) setActive(null); toast.info(t('chat.deleted')); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const togglePin = async (sess) => {
    try {
      await api.updateSession(sess.id, { pinned: !sess.pinned_at });
      toast.success(sess.pinned_at ? t('chat.unpinned') : t('chat.pinned'));
    } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const openRename = (sess) => {
    const current = sess.title || '';
    setRenaming({ id: sess.id, title: current, current });
  };
  const saveRename = async () => {
    if (!renaming || renameBusy) return;
    const title = renaming.title.trim();
    if (!title || renameTooLong) return;
    if (title === renaming.current) { setRenaming(null); return; }
    setRenameBusy(true);
    try {
      await api.updateSession(renaming.id, { title });
      setRenaming(null);
      toast.success(t('chat.renamed'));
    } catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setRenameBusy(false); }
  };

  return (
    <div className="h-full flex relative overflow-hidden">
      {/* sessions */}
      <div className={cx('absolute inset-0 z-20 w-full border-r border-line bg-panel flex-col sm:static sm:z-auto sm:flex sm:w-[252px] sm:shrink-0', sessionsOpen ? 'flex' : 'hidden')}>
        <div className="p-3 border-b border-line flex gap-2">
          <Button variant="primary" icon="plus" className="w-full" onClick={newChat}>{t('chat.new')}</Button>
          <Button variant="ghost" size="icon" icon="close" className="sm:hidden" onClick={() => setSessionsOpen(false)} aria-label={t('chat.closeList')} />
        </div>
        <div className="flex-1 overflow-y-auto scroll-area p-2">
          {sessions.map((s) => (
            <div key={s.id} className={cx('group w-full rounded-lg px-2.5 py-2 mb-0.5 transition flex items-center gap-1', active === s.id ? 'bg-elevated' : 'hover:bg-elevated/50')}>
              <button onClick={() => { setActive(s.id); setSessionsOpen(false); }} className="flex-1 min-w-0 text-left">
                <div className="flex items-center gap-2">
                  <Icon name="chat" size={13} className={cx('shrink-0', active === s.id ? 'text-brandhi' : 'text-faint')} />
                  <span className={cx('text-[12.5px] truncate flex-1', active === s.id ? 'text-ink font-medium' : 'text-muted')}>{s.title || t('chat.new')}</span>
                  {s.pinned_at && <span title={t('chat.pinned')} aria-label={t('chat.pinned')} className="text-brandhi shrink-0"><Icon name="thumbtack" size={11} /></span>}
                </div>
                <div className="text-[10.5px] text-faint mt-0.5 pl-5">{timeAgo(s.created_at)}</div>
              </button>
              <Dropdown align="right" width="w-44" trigger={
                <button type="button" title={t('chat.actions')} aria-label={t('chat.actions')}
                  className="opacity-100 sm:opacity-0 sm:group-hover:opacity-100 sm:group-focus-within:opacity-100 text-faint hover:text-ink p-1 rounded-md hover:bg-elevated transition shrink-0">
                  <Icon name="dots" size={14} fill />
                </button>}>
                <MenuItem icon="thumbtack" onClick={() => togglePin(s)}>{s.pinned_at ? t('chat.unpin') : t('chat.pin')}</MenuItem>
                <MenuItem icon="edit" onClick={() => openRename(s)}>{t('chat.rename')}</MenuItem>
                <div className="my-1 border-t border-line" />
                <MenuItem icon="trash" danger onClick={() => setConfirmDel(s)}>{t('action.delete')}</MenuItem>
              </Dropdown>
            </div>
          ))}
        </div>
      </div>

      {/* thread */}
      <div className="flex-1 min-w-0 flex flex-col bg-app">
        {active ? <ChatThread key={active} sessionId={active} navigate={navigate} onOpenSessions={() => setSessionsOpen(true)} /> : (
          <div className="flex-1 flex flex-col"><div className="sm:hidden p-2 border-b border-line"><Button variant="ghost" icon="menu" onClick={() => setSessionsOpen(true)}>{t('chat.conversations')}</Button></div><div className="flex-1 flex items-center justify-center"><EmptyState icon="sparkle" title={t('chat.start')} msg={t('chat.startMsg')} action={<Button variant="primary" icon="plus" onClick={newChat}>{t('chat.new')}</Button>} /></div></div>
        )}
      </div>
      <Modal open={!!renaming} onClose={() => { if (!renameBusy) setRenaming(null); }} width="max-w-sm">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-4">{t('chat.renameTitle')}</div>
          <Field label={t('chat.titleLabel')}>
            <Input value={renaming?.title || ''} autoFocus
              aria-invalid={renameTooLong} aria-describedby={renameTooLong ? 'chat-rename-length' : undefined}
              onFocus={(e) => e.target.select()}
              onChange={(e) => setRenaming((prev) => (prev ? { ...prev, title: e.target.value } : prev))}
              onKeyDown={(e) => { if (e.key === 'Enter') saveRename(); }} />
            {renameTooLong && <div id="chat-rename-length" role="alert" className="mt-1 text-right text-[11.5px] tabular text-bad">{renameLength}/{CHAT_TITLE_MAX}</div>}
          </Field>
          <div className="flex justify-end gap-2 mt-5">
            <Button variant="ghost" onClick={() => setRenaming(null)} disabled={renameBusy}>{t('action.cancel')}</Button>
            <Button variant="primary" loading={renameBusy} onClick={saveRename} disabled={!renameLength || renameTooLong || renameBusy}>{t('action.save')}</Button>
          </div>
        </div>
      </Modal>
      <ConfirmDialog open={!!confirmDel} onClose={() => setConfirmDel(null)} onConfirm={delSession} danger title={t('chat.deleteTitle')} body={t('chat.deleteBody', { title: confirmDel?.title || t('chat.thisConversation') })} confirmLabel={t('chat.delete')} />
    </div>
  );
}

// Sent to the assistant as the operator's own words, so they are in the
// console's language: the assistant answers in the language it is asked in.
const SUGGESTIONS = ['chat.suggest1', 'chat.suggest2', 'chat.suggest3', 'chat.suggest4'];

function ChatThread({ sessionId, navigate, onOpenSessions }) {
  const msgsQ = useQuery([sessionId, 'msgs'], () => api.getMessages(sessionId), { invalidateOn: ['chat'], poll: 1200 });
  const [input, setInput] = useState('');
  const [working, setWorking] = useState(false);
  const scrollRef = useRef(null);
  const messages = (msgsQ.data?.messages || []).filter((m) => m.role !== 'system');

  useEffect(() => { if (scrollRef.current) scrollRef.current.scrollTop = scrollRef.current.scrollHeight; }, [messages.length, working]);
  useEffect(() => {
    // stop the working indicator once the latest assistant message arrives
    if (working) { const last = messages[messages.length - 1]; if (last && last.role === 'assistant') setWorking(false); }
  }, [messages.length]);

  const send = async (text) => {
    const content = (text ?? input).trim();
    if (!content || working) return;
    setInput(''); setWorking(true);
    try { await api.sendMessage(sessionId, content); } finally { setWorking(false); }
  };

  const empty = messages.length === 0;

  return (
    <>
      <div className="sm:hidden p-2 border-b border-line bg-panel"><Button variant="ghost" icon="menu" onClick={onOpenSessions}>{t('chat.conversations')}</Button></div>
      <div ref={scrollRef} className="flex-1 overflow-y-auto overflow-x-hidden scroll-area">
        <div className="max-w-[760px] mx-auto px-3 sm:px-5 py-4 sm:py-6 min-w-0">
          {empty && !working && (
            <div className="pt-10">
              <div className="flex items-center gap-2.5 mb-2"><div className="h-9 w-9 rounded-xl bg-brandsoft border border-brand/30 flex items-center justify-center text-brandhi"><Icon name="sparkle" size={18} /></div><div className="text-[15px] font-semibold text-ink">{t('chat.howHelp')}</div></div>
              <p className="text-[13px] text-muted sm:ml-[46px] mb-5">{t('chat.intro')}</p>
              <div className="grid sm:grid-cols-2 gap-2 sm:ml-[46px]">
                {SUGGESTIONS.map((k) => t(k)).map((s) => <button key={s} onClick={() => send(s)} className="text-left rounded-xl border border-line bg-card hover:border-line2 hover:bg-elevated transition px-3.5 py-2.5 text-[12.5px] text-muted hover:text-ink flex items-center gap-2"><Icon name="arrowright" size={13} className="text-faint shrink-0" />{s}</button>)}
              </div>
            </div>
          )}
          <div className="space-y-4">
            {messages.map((m) => <ChatMessage key={m.id} m={m} navigate={navigate} />)}
            {working && <WorkingIndicator />}
          </div>
        </div>
      </div>

      <div className="border-t border-line bg-panel px-2 sm:px-5 py-2.5 sm:py-3.5">
        <div className="max-w-[760px] mx-auto">
          <div className="flex items-end gap-2 rounded-2xl border border-line2 bg-app px-3 py-2 focus-within:border-transparent focus-within:ring-2 focus-within:ring-run/70 transition">
            <textarea value={input} onChange={(e) => setInput(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); send(); } }} rows={1} placeholder={t('chat.placeholder')} className="flex-1 bg-transparent resize-none outline-hidden text-[13.5px] text-ink placeholder:text-faint py-1.5 max-h-32 chat-input" />
            <Button variant="primary" size="icon" onClick={() => send()} disabled={!input.trim() || working}><Icon name="send" size={16} /></Button>
          </div>
          <div className="text-[11px] text-faint mt-1.5 text-center flex items-center justify-center gap-1.5"><Icon name="shield" size={11} />{t('chat.footer')}</div>
        </div>
      </div>
    </>
  );
}

function WorkingIndicator() {
  return (
    <div className="flex items-start gap-3 animate-fade-in">
      <div className="h-7 w-7 rounded-lg bg-brandsoft border border-brand/30 flex items-center justify-center text-brandhi shrink-0 mt-0.5"><Icon name="sparkle" size={14} /></div>
      <div className="flex items-center gap-1.5 h-7">
        <span className="text-[12.5px] text-muted">{t('chat.working')}</span>
        <span className="flex gap-1">{[0, 1, 2].map((i) => <span key={i} className={cx('h-1.5 w-1.5 rounded-full bg-brandhi/70 animate-bounce', i && `typing-delay-${i}`)} />)}</span>
      </div>
    </div>
  );
}

function ChatMessage({ m, navigate }) {
  if (m.role === 'user') {
    return (
      <div className="flex justify-end animate-fade-in">
        <div className="max-w-[80%] rounded-2xl rounded-br-md bg-raised border border-line2 px-3.5 py-2.5 text-[13.5px] text-ink">{m.content}</div>
      </div>
    );
  }
  if (m.role === 'tool') return <ToolStep m={m} />;
  // assistant
  const jobIds = m.tool_calls?.created_job_ids || [];
  const download = exportLink(m.content);
  return (
    <div className="flex items-start gap-3 animate-fade-in">
      <div className="h-7 w-7 rounded-lg bg-brandsoft border border-brand/30 flex items-center justify-center text-brandhi shrink-0 mt-0.5"><Icon name="sparkle" size={14} /></div>
      <div className="min-w-0 flex-1">
        <div className="text-[13.5px] text-ink space-y-0.5">{renderRich(m.content)}</div>
        {download && <ExportDownload path={download} />}
        {jobIds.map((id) => <ProposedJob key={id} jobId={id} navigate={navigate} />)}
      </div>
    </div>
  );
}


// ExportDownload fetches a minted export with the caller's credentials.
//
// A plain link would not work: the export route requires authentication, and
// this console authenticates with a bearer token held in sessionStorage rather
// than a cookie — so a click would send no Authorization header and come back
// 401. Fetching it here and saving the blob is what makes the link the assistant
// hands over actually openable.
function ExportDownload({ path }) {
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState('');

  const save = async () => {
    setBusy(true);
    setFailed('');
    try {
      const res = await api.downloadExport(path);
      const name = (res.filename || 'export.csv');
      downloadText(name, res.text, 'text/csv');
    } catch (err) {
      // The link expires, and the account has to still be allowed to see the
      // data — saying which is more useful than "download failed".
      setFailed(err.message || t('chat.downloadFailed'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mt-2">
      <button onClick={save} disabled={busy}
        className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-card hover:border-line2 hover:bg-elevated [.light_&]:hover:bg-elevated/60 transition px-2.5 py-1.5 text-[12px] text-muted hover:text-ink disabled:opacity-50">
        <Icon name="download" size={13} className="text-brandhi" />
        {busy ? t('chat.downloading') : t('chat.downloadCsv')}
      </button>
      {failed && <div className="mt-1.5 text-[11.5px] text-bad">{failed}</div>}
    </div>
  );
}

function ToolStep({ m }) {
  const [open, setOpen] = useState(false);
  return (
    <div className="flex items-start gap-3 animate-fade-in">
      <div className="h-7 w-7 rounded-lg bg-raised border border-line flex items-center justify-center text-faint shrink-0 mt-0.5"><Icon name="wrench" size={13} /></div>
      <div className="min-w-0 flex-1">
        <button onClick={() => setOpen((o) => !o)} className="inline-flex items-center gap-2 rounded-lg border border-line bg-card hover:border-line2 hover:bg-elevated [.light_&]:hover:bg-elevated/50 transition px-2.5 py-1.5 text-[12px] text-muted">
          <span className="text-faint mono text-[11px]">{m.name || 'tool'}</span>
          <span className="text-ink">{m.name && tEnum('chat.tool', m.name) !== m.name ? tEnum('chat.tool', m.name) : t('chat.toolStep')}</span>
          <Icon name={open ? 'chevdown' : 'chevright'} size={13} className="text-faint" />
        </button>
        {open && <div className="mt-1.5 rounded-lg border border-line bg-card px-3 py-2 text-[12px] text-muted leading-relaxed mono">{m.content}</div>}
      </div>
    </div>
  );
}

function ProposedJob({ jobId, navigate }) {
  const { can } = useAuth();
  const toast = useToast();
  const jobQ = useQuery([jobId, 'pj'], () => api.getJob(jobId).catch(() => null), { invalidateOn: ['jobs'], poll: 2000 });
  const [busy, setBusy] = useState(false);
  const j = jobQ.data;
  if (!j) return null;
  const isAwaiting = j.status === 'awaiting_approval';
  const done = j.status === 'completed' || j.status === 'failed';
  // Ran without approval at the time: a device query the role allows, or a
  // script an administrator released. Said plainly, with the reason.
  const auto = !!j.autonomy;

  const act = async (fn, label) => { setBusy(true); try { await fn(j.id); toast.success(label); } catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); } };

  return (
    <div className={cx('mt-3 rounded-2xl border overflow-hidden animate-scale-in', auto ? 'border-brand/30 bg-brandsoft/30' : 'border-warn/30 bg-warn/[0.03]')}>
      <div className="flex items-center justify-between px-3.5 h-11 border-b border-line">
        <div className="flex items-center gap-2 min-w-0">
          <Icon name={auto ? 'sparkle' : 'flash'} size={15} className={cx('shrink-0', auto ? 'text-brandhi' : 'text-warn')} />
          <span className="text-[12.5px] font-semibold text-ink truncate">{auto ? t('chat.ranAutomatically') : t('chat.proposedJob')}</span>
          <StatusPill status={j.status} size="sm" pulse />
        </div>
        <button onClick={() => navigate('jobs', { focus: j.id })} className="text-[11.5px] text-muted hover:text-ink flex items-center gap-1 shrink-0">{t('chat.openInQueue')} <Icon name="external" size={12} /></button>
      </div>
      <div className="p-3.5 space-y-3">
        <div className="text-[12.5px] text-ink font-medium">{j.description}</div>
        {j.timeout_sec && (isAwaiting || j.timeout_sec !== 600) && <div className="text-[11.5px] text-faint">{t('jobs.timeoutValue', { duration: fmtDuration(j.timeout_sec) })}</div>}
        {auto && j.approved_by && <div className="text-[11.5px] text-brandhi" title={j.approved_by}>{t('chat.autonomyBasis', { basis: window.jobApprover ? window.jobApprover(j) : j.approved_by })}</div>}
        <CodeBlock code={j.script} shell={j.shell} dryRun={isAwaiting} maxHeight={200} />
        {j.params && Object.keys(j.params).length > 0 && window.JobParams && <window.JobParams params={j.params} />}
        {(j.variables || []).length > 0 && window.JobVariables && <window.JobVariables names={j.variables} oneOff={!j.script_id} />}
        {done && (j.stdout || j.stderr) && <OutputBlock stdout={j.stdout} stderr={j.stderr} exitCode={j.exit_code} />}
        {isAwaiting && (
          <div className="flex items-center justify-between gap-2">
            <span className="text-[11.5px] text-faint flex items-center gap-1.5"><Icon name="eye" size={12} />{t('chat.nothingRun')}</span>
            {can('jobs.manage') && (
              <div className="flex gap-2">
                <Button size="sm" variant="danger" icon="reject" onClick={() => act(api.rejectJob, t('devices.review.rejected'))} disabled={busy}>{t('action.reject')}</Button>
                <Button size="sm" variant="success" icon="approve" loading={busy} onClick={() => act(api.approveJob, t('chat.approvedDispatching'))}>{t('jobs.approveRun')}</Button>
              </div>
            )}
          </div>
        )}
        {j.status === 'running' && <div className="flex items-center gap-2 text-[12px] text-run"><Spinner size={13} className="text-run" />{t('chat.executing')}</div>}
      </div>
    </div>
  );
}

window.ChatScreen = ChatScreen;
