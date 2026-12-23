/* screens-rmm2.jsx — Part 2: Scripts, Policies, Clients & Sites, Users & Settings */

/* ============================ SCRIPT LIBRARY ============================== */
function ScriptsScreen() {
  const { can } = useAuth();
  const scriptsQ = useQuery(['scripts'], () => api.listScripts(), { invalidateOn: ['scripts'] });
  const categoriesQ = useQuery(['script-cats'], () => api.listScriptCategories(), { invalidateOn: ['scripts'] });
  const [editing, setEditing] = useState(null);
  const [tab, setTab] = useState('library');
  const [managing, setManaging] = useState(false);
  const [q, setQ] = useState('');
  const [cat, setCat] = useState('');
  const categories = categoriesQ.data?.categories || [];
  const allScripts = scriptsQ.data?.scripts || [];
  const needle = q.trim().toLowerCase();
  const scripts = allScripts
    .filter((s) => !cat || s.category === cat)
    .filter((s) => !needle || [s.name, s.category, s.description, s.shell].some((v) => String(v || '').toLowerCase().includes(needle)));
  const paging = useListPaging('rmm-scripts-page-size', cat + '\n' + needle);
  const paged = pageList(scripts, paging.page, paging.pageSize);

  return (
    <Page wide>
      <PageHeader title={t('title.scripts')} subtitle={t('scripts.subtitle')}
        actions={can('scripts.manage') && <div className="flex items-center gap-2">
          <Button variant="ghost" icon="grid" onClick={() => setManaging(true)}>{t('scripts.categories')}</Button>
          <Button variant="primary" icon="plus" onClick={() => setEditing('new')}>{t('scripts.new')}</Button>
        </div>} />
      <window.EditProposalsPanel kind="script" />
      <div role="tablist" aria-label={t('title.scripts')} className="flex gap-2 mb-4">
        {['library', ...(can('scripts.variables') ? ['variables'] : [])].map((key) => <Button key={key} role="tab" id={'scripts-tab-' + key} aria-controls={'scripts-panel-' + key} aria-selected={tab === key} onClick={() => setTab(key)} variant={tab === key ? 'secondary' : 'ghost'}>{t('vars.' + key)}</Button>)}
      </div>
      {tab === 'variables' && can('scripts.variables') ? <div role="tabpanel" id="scripts-panel-variables" aria-labelledby="scripts-tab-variables"><ScriptVariablesPanel /></div> : <div role="tabpanel" id="scripts-panel-library" aria-labelledby="scripts-tab-library">
      <Card className="mb-4"><div className="flex flex-wrap items-center gap-2 p-2.5">
        <div className="relative flex-1 min-w-[200px]"><Icon name="search" size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint" /><Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('scripts.search')} className="pl-9" /></div>
        <Select value={cat} onChange={(e) => setCat(e.target.value)} className="w-auto min-w-[170px]">
          <option value="">{t('scripts.everyCategory')}</option>
          {categories.map((c) => <option key={c.name} value={c.name}>{c.name} ({c.count})</option>)}
        </Select>
        {(q || cat) && <Button variant="ghost" onClick={() => { setQ(''); setCat(''); }}>{t('action.clear')}</Button>}
      </div></Card>
      {scriptsQ.error && allScripts.length > 0 && (
        <div role="alert" className="mb-4 rounded-xl border border-bad/30 bg-badsoft px-4 py-3 text-[12.5px] text-bad flex items-center justify-between gap-3">
          <div><div className="font-medium">{t('dmon.loadFailed')}</div>{scriptsQ.error.message && <div className="text-[12px] opacity-90">{scriptsQ.error.message}</div>}</div>
          <Button size="sm" variant="ghost" onClick={scriptsQ.refetch}>{t('action.retry')}</Button>
        </div>
      )}
      <div className="grid sm:grid-cols-2 lg:grid-cols-3 gap-3">
        {paged.items.map((s) => (
          <button key={s.id} onClick={() => setEditing(s)} className="text-left rounded-2xl border border-line bg-card hover:border-line2 hover:bg-elevated [.light_&]:hover:bg-elevated/40 transition p-4 group">
            <div className="flex items-start justify-between gap-2 mb-2">
              <div className="h-9 w-9 rounded-xl bg-raised border border-line flex items-center justify-center text-muted"><Icon name="script" size={17} /></div>
              <span className="rounded-md bg-raised border border-line text-[10.5px] text-muted px-1.5 py-0.5 mono">{s.shell}</span>
            </div>
            <div className="text-[13.5px] font-semibold text-ink group-hover:text-brandhi transition-colors">{s.name}</div>
            <div className="text-[12px] text-muted mt-1 line-clamp-2 leading-snug">{s.description}</div>
            {(s.variables || []).length > 0 && <div className="text-[11px] text-brandhi mt-1">{t('vars.variables')}</div>}
            {s.pending && <div className="mt-1.5 inline-flex items-center gap-1 rounded-md bg-warn/10 border border-warn/30 text-warn px-1.5 py-0.5 text-[10.5px] font-semibold"><Icon name="sparkle" size={10} />{t('proposal.awaiting')}</div>}
            <div className="text-[11px] text-faint mt-2.5 flex items-center gap-1.5"><Icon name="grid" size={11} />{s.category}
              {s.ai_released && <span className="ml-auto inline-flex items-center gap-1 rounded-md bg-brandsoft border border-brand/25 text-brandhi px-1.5 py-0.5 text-[10px] font-semibold"><Icon name="sparkle" size={10} />{t('script.aiReleasedBadge')}</span>}
            </div>
          </button>
        ))}
      </div>
      {!scriptsQ.loading && scriptsQ.error && allScripts.length === 0 && <Card><EmptyState icon="alert" title={t('dmon.loadFailed')} msg={scriptsQ.error.message} action={<Button variant="secondary" icon="refresh" onClick={scriptsQ.refetch}>{t('action.retry')}</Button>} /></Card>}
      {!scriptsQ.loading && !scriptsQ.error && allScripts.length === 0 && <Card><EmptyState icon="script" title={t('scripts.none')} msg={t('scripts.noneMsg')} /></Card>}
      {!scriptsQ.loading && allScripts.length > 0 && scripts.length === 0 && <Card><EmptyState icon="search" title={t('ui.noMatches')} msg={t('scripts.noMatch')} /></Card>}
      {!scriptsQ.loading && scripts.length > 0 && <ListPager name="scripts" standalone pageSize={paging.pageSize} onPageSize={paging.onPageSize} info={paged} onPage={paging.setPage} />}
      </div>}
      {editing && <ScriptEditor script={editing === 'new' ? null : editing} onClose={() => setEditing(null)} categories={categories} />}
      {managing && <CategoryManager categories={categories} onClose={() => setManaging(false)} />}
    </Page>
  );
}

// Definitions are global; values are scoped and secrets are always write-only.
function ScriptVariablesPanel() {
  const toast = useToast();
  const query = useQuery(['script-variables'], () => api.listScriptVariables(), { invalidateOn: ['scripts'] });
  const targetsQ = useQuery(['script-variable-targets'], async () => {
    const responses = await Promise.allSettled([api.listClients(), api.listSites(), api.listGroups(), api.listDevices()]);
    const names = {};
    ['clients', 'sites', 'groups', 'devices'].forEach((key, i) => {
      if (responses[i].status === 'fulfilled') (responses[i].value[key] || []).forEach((item) => { names[item.id] = item.name || item.hostname; });
    });
    return names;
  });
  const [editing, setEditing] = useState(null);
  const [setting, setSetting] = useState(null);
  const [removing, setRemoving] = useState(null);
  const [q, setQ] = useState('');
  const [kind, setKind] = useState('all');
  const [open, setOpen] = useState(null);
  const all = query.data?.variables || [];
  const needle = q.trim().toLowerCase();
  // Hundreds of variables stay workable: a search, a secret filter and a
  // bounded scroll area; each variable's values open on demand.
  const items = all.filter((v) => (kind === 'all' || (kind === 'pending' ? !!v.pending : (kind === 'secret') === !!v.secret))
    && (!needle || (v.name + ' ' + (v.description || '')).toLowerCase().includes(needle)));
  // Approving a proposed variable is reviewed like every AI proposal.
  const [reviewing, setReviewing] = useState(null);
  const [approving, setApproving] = useState(false);
  const approve = async (v) => {
    setApproving(true);
    try { await api.approveScriptVariable(v.id); toast.success(t('proposal.approved'), v.name); setReviewing(null); }
    catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setApproving(false); }
  };
  const remove = async () => {
    try {
      if (removing.value) await api.clearScriptVariableValue(removing.id, removing.value.scope_type, removing.value.scope_id || '');
      else await api.deleteScriptVariable(removing.id);
      setRemoving(null);
    } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  return <Card><div className="p-4 space-y-4">
    <div className="flex flex-wrap items-center gap-3"><Input aria-label={t('vars.search')} placeholder={t('vars.search')} value={q} onChange={(e) => setQ(e.target.value)} aria-controls="script-variables-list" className="flex-1 min-w-[12rem]" /><Select aria-label={t('vars.filter')} value={kind} onChange={(e) => setKind(e.target.value)} className="w-44"><option value="all">{t('vars.filterAll')}</option><option value="secret">{t('vars.filterSecret')}</option><option value="public">{t('vars.filterPublic')}</option><option value="pending">{t('vars.filterPending')}</option></Select><Button onClick={() => setEditing({})} icon="plus">{t('vars.new')}</Button></div>
    <p className="text-[12px] text-muted">{t('vars.help')}</p>
    <div className="rounded-xl border border-line p-3 text-[12px] space-y-1"><div>{t('vars.builtins')}</div><code className="break-all">{['RMM_AGENT_ID', 'RMM_AGENT_HOSTNAME', 'RMM_CLIENT_ID', 'RMM_CLIENT_NAME', 'RMM_SITE_ID', 'RMM_SITE_NAME'].join(', ')}</code></div>
    {query.error && <div role="alert" className="text-bad">{query.error.message}</div>}
    {all.length > 0 && <div className="text-[11.5px] text-faint" aria-live="polite">{t('vars.count', { shown: items.length, total: all.length })}</div>}
    {items.length > 0 && <div id="script-variables-list" role="region" aria-label={t('vars.variables')} tabIndex={0} className="max-h-[28rem] overflow-y-auto overscroll-contain scroll-area rounded-xl border border-line divide-y divide-line">
    {items.map((v) => <div key={v.id} className="px-3 py-2 space-y-2">
      <div className="flex items-center gap-2 min-h-10"><button type="button" aria-expanded={open === v.id} aria-label={t(open === v.id ? 'vars.hideValues' : 'vars.showValues') + ': ' + v.name} onClick={() => setOpen(open === v.id ? null : v.id)} className="flex-1 min-w-0 text-left"><code className="block truncate text-[12.5px] text-ink" title={v.name}>{v.name}</code>{v.description && <span className="block truncate text-[11.5px] text-muted" title={v.description}>{v.description}</span>}</button>{v.secret && <span className="text-faint text-[12px]">{t('vars.secret')}</span>}{v.pending && <span className="rounded-md bg-warn/10 border border-warn/30 text-warn px-1.5 py-0.5 text-[10.5px] font-semibold whitespace-nowrap" title={t('proposal.by', { who: v.proposed_by })}>{t('proposal.awaiting')}</span>}{v.pending && <Button size="sm" variant="primary" onClick={() => setReviewing(v)}>{t('proposal.approve')}</Button>}<span className="text-faint text-[11.5px] whitespace-nowrap">{t('vars.valuesCount', { count: (v.values || []).length })}</span><Button size="sm" onClick={() => setEditing(v)}>{t('action.edit')}</Button><Button size="sm" onClick={() => setRemoving(v)}>{t('action.delete')}</Button></div>
      {open === v.id && <div className="space-y-2 pb-1">
      {!(v.values || []).length && <p className="text-[12px] text-muted">{t('vars.noValues')}</p>}
      {(v.values || []).map((value) => <div key={value.scope_type + ':' + value.scope_id} className="flex flex-wrap items-center gap-2 text-[12px]"><span>{value.scope_type === 'global' ? t('vars.global') : t('sup.scope.' + value.scope_type)} {targetsQ.data?.[value.scope_id] || value.scope_id}</span><code className="flex-1 break-all">{v.secret ? t('vars.masked') : value.value}</code><Button size="sm" onClick={() => setSetting({ variable: v, value })}>{t('action.edit')}</Button><Button size="sm" onClick={() => setRemoving({ ...v, value })}>{t('action.remove')}</Button></div>)}
      {v.pending ? <p className="text-[12px] text-warn">{t('vars.pendingHint', { who: v.proposed_by })}</p> : <Button size="sm" onClick={() => setSetting({ variable: v })}>{t('vars.setValue')}</Button>}
      </div>}
    </div>)}
    </div>}
    {!query.loading && items.length === 0 && <p className="text-muted text-[12px]">{all.length ? t('vars.noMatches') : t('vars.none')}</p>}
    {editing && <ScriptVariableDefinition variable={editing} onClose={() => setEditing(null)} />}
    {setting && <ScriptVariableValueEditor {...setting} onClose={() => setSetting(null)} />}
    <ConfirmDialog open={!!removing} onClose={() => setRemoving(null)} onConfirm={remove} danger title={t('vars.deleteTitle')} body={t('vars.deleteHint')} confirmLabel={t('action.delete')} />
    <ReviewModal open={!!reviewing} onClose={() => setReviewing(null)} busy={approving} onConfirm={() => approve(reviewing)}
      title={reviewing && t('review.variableTitle', { name: reviewing.name })} intro={t('review.variableIntro')} confirmLabel={t('proposal.approve')}>
      {reviewing && (
        <div className="space-y-2">
          <ReviewRow label={t('review.proposedByLabel')}>{reviewing.proposed_by}</ReviewRow>
          <ReviewRow label={t('common.description')}>{reviewing.description || '—'}</ReviewRow>
          <ReviewRow label={t('vars.secret')}>{reviewing.secret ? t('review.yes') : t('review.no')}</ReviewRow>
        </div>
      )}
    </ReviewModal>
  </div></Card>;
}

function ScriptVariableDefinition({ variable, onClose }) {
  const toast = useToast();
  const [name, setName] = useState(variable.name || '');
  const [description, setDescription] = useState(variable.description || '');
  const [secret, setSecret] = useState(!!variable.secret);
  const [busy, setBusy] = useState(false);
  const save = async () => {
    setBusy(true);
    try {
      if (variable.id) await api.updateScriptVariable(variable.id, { description, secret });
      else await api.createScriptVariable({ name, description, secret });
      onClose();
    } catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); }
  };
  return <Modal open onClose={onClose} width="max-w-lg"><div role="dialog" aria-label={t('vars.variables')} className="p-5 space-y-4">
    <div className="font-semibold">{t('vars.variables')}</div>
    <Field label={t('checks.name')} hint={t('vars.nameHint')}><Input aria-label={t('checks.name')} value={name} disabled={!!variable.id} onChange={(e) => setName(e.target.value)} placeholder="customerKey" /></Field>{/* i18n-ignore: environment variable identifier */}
    <Field label={t('common.description')}><Input value={description} onChange={(e) => setDescription(e.target.value)} maxLength={2000} /></Field>
    <label className="flex items-center gap-2 text-[12px]"><input type="checkbox" checked={secret} disabled={!!variable.secret} onChange={(e) => setSecret(e.target.checked)} />{t('vars.secret')}</label>
    <p className="text-[12px] text-muted">{t('vars.secretHint')}</p>
    <div className="flex justify-end gap-2"><Button onClick={onClose}>{t('action.cancel')}</Button><Button variant="primary" loading={busy} disabled={!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)} onClick={save}>{t('action.save')}</Button></div>
  </div></Modal>;
}

function ScriptVariableValueEditor({ variable, value: existing, onClose }) {
  const toast = useToast();
  const [scope, setScope] = useState(existing?.scope_type || 'global');
  const [scopeTarget, setScopeTarget] = useState(existing?.scope_id || '');
  const [value, setValue] = useState(variable.secret ? '' : existing?.value || '');
  const [busy, setBusy] = useState(false);
  const [options, setOptions] = useState([]);
  const [error, setError] = useState('');
  useEffect(() => {
    let cancelled = false;
    setOptions([]); setError('');
    if (scope !== 'global') {
      const load = { client: () => api.listClients(), site: () => api.listSites(), group: () => api.listGroups(), agent: () => api.listDevices() };
      load[scope]().then((result) => { if (!cancelled) setOptions((result[{ client: 'clients', site: 'sites', group: 'groups', agent: 'devices' }[scope]] || []).map((item) => ({ value: item.id, label: item.name || item.hostname }))); }).catch((e) => { if (!cancelled) setError(e.message); });
    }
    return () => { cancelled = true; };
  }, [scope]);
  const save = async () => {
    setBusy(true);
    try { await api.setScriptVariableValue(variable.id, { scope_type: scope, scope_id: scope === 'global' ? '' : scopeTarget, value }); setValue(''); onClose(); }
    catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); }
  };
  return <Modal open onClose={onClose} width="max-w-lg"><div role="dialog" aria-label={t('vars.value')} className="p-5 space-y-4">
    <code>{variable.name}</code>
    <Field label={t('vars.scope')}><Select aria-label={t('vars.scope')} value={scope} onChange={(e) => { setScope(e.target.value); setScopeTarget(''); }} disabled={!!existing}><option value="global">{t('vars.global')}</option>{['client', 'site', 'group', 'agent'].map((key) => <option key={key} value={key}>{t('sup.scope.' + key)}</option>)}</Select></Field>
    {scope !== 'global' && <Field label={t('vars.target')}><Combobox value={scopeTarget} onChange={setScopeTarget} options={options} disabled={!!existing} placeholder={t('vars.target')} /></Field>}
    {error && <div role="alert" className="text-bad text-[12px]">{error}</div>}
    <Field label={t('vars.value')} hint={variable.secret ? t('vars.secretHint') : undefined}><Input aria-label={t('vars.value')} type={variable.secret ? 'password' : 'text'} value={value} onChange={(e) => setValue(e.target.value)} autoComplete="new-password" /></Field>
    <div className="flex justify-end gap-2"><Button onClick={onClose}>{t('action.cancel')}</Button><Button variant="primary" loading={busy} disabled={!value || (scope !== 'global' && !scopeTarget)} onClick={save}>{t('action.save')}</Button></div>
  </div></Modal>;
}

// Creating, renaming and removing categories. A category is registered in its
// own right, so it can be named here before any script is filed under it —
// naming the filing scheme first is how people actually sort things.
function CategoryManager({ categories, onClose }) {
  const toast = useToast();
  const [editing, setEditing] = useState(null);  // { name, value } being renamed
  const [confirm, setConfirm] = useState(null);  // { kind, from, to, count }
  const [adding, setAdding] = useState(null);    // the name being created
  const [busy, setBusy] = useState(false);

  const create = async () => {
    const name = (adding || '').trim();
    if (!name) { setAdding(null); return; }
    setBusy(true);
    try {
      await api.createScriptCategory(name);
      setAdding(null);
      toast.success(t('cats.created'), t('cats.createdMsg'));
    } catch (e) { toast.error(t('cats.createFailed'), e.message); }
    finally { setBusy(false); }
  };
  const apply = async () => {
    if (!confirm) return;
    setBusy(true);
    try {
      const { scripts } = confirm.kind === 'clear'
        ? await api.deleteScriptCategory(confirm.from)
        : await api.renameScriptCategory(confirm.from, confirm.to);
      setEditing(null); setConfirm(null);
      toast.success(confirm.kind === 'clear' ? t('cats.removed') : confirm.kind === 'merge' ? t('cats.merged') : t('cats.renamed'),
        tn('cats.scriptsUpdated', scripts));
    } catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setBusy(false); }
  };
  const askRename = (c) => {
    const to = (editing?.value || '').trim();
    if (!to || to === c.name) { setEditing(null); return; }
    // Renaming onto a name already in use is a merge, not a rename. The operator
    // has to be told, because the two stop being distinguishable afterwards.
    const merging = categories.some((x) => x.name !== c.name && x.name.toLowerCase() === to.toLowerCase());
    setConfirm({ kind: merging ? 'merge' : 'rename', from: c.name, to, count: c.count });
  };

  return (
    <Modal open onClose={() => { if (!busy) onClose(); }} width="max-w-lg">
      <div className="p-5">
        <div className="flex items-start justify-between gap-3 mb-1">
          <div className="text-[15px] font-semibold text-ink">{t('cats.title')}</div>
          {!adding && <Button size="sm" variant="ghost" icon="plus" onClick={() => setAdding('')}>{t('cats.add')}</Button>}
        </div>
        <div className="text-[12px] text-muted mb-4">{t('cats.help')}</div>
        {adding !== null && (
          <div className="flex items-center gap-2 rounded-xl border border-brand/30 bg-brandsoft px-3 py-2 mb-2">
            <Icon name="grid" size={14} className="text-brandhi shrink-0" />
            <Input value={adding} autoFocus placeholder={t('cats.placeholder')} className="h-8 flex-1"
              onChange={(e) => setAdding(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter') create(); if (e.key === 'Escape') setAdding(null); }} />
            <Button size="sm" variant="ghost" onClick={() => setAdding(null)} disabled={busy}>{t('action.cancel')}</Button>
            <Button size="sm" variant="primary" loading={busy} disabled={!adding.trim()} onClick={create}>{t('action.create')}</Button>
          </div>
        )}
        {categories.length === 0
          ? <EmptyState icon="grid" title={t('cats.none')} msg={t('cats.noneMsg')} />
          : <div className="space-y-1.5 max-h-[380px] overflow-y-auto scroll-area">
            {categories.map((c) => (
              <div key={c.name} className="flex items-center gap-2 rounded-xl border border-line bg-card px-3 py-2">
                {editing?.name === c.name ? (
                  <Input value={editing.value} autoFocus className="h-8 flex-1"
                    onChange={(e) => setEditing({ name: c.name, value: e.target.value })}
                    onKeyDown={(e) => { if (e.key === 'Enter') askRename(c); if (e.key === 'Escape') setEditing(null); }} />
                ) : (
                  <><Icon name="grid" size={14} className="text-muted shrink-0" />
                    <span className="flex-1 text-[13px] text-ink truncate">{c.name}</span>
                    <span className="text-[11.5px] text-faint tabular">{tn('cats.scriptCount', c.count)}</span></>
                )}
                {editing?.name === c.name
                  ? <><Button size="sm" variant="ghost" onClick={() => setEditing(null)}>{t('action.cancel')}</Button><Button size="sm" variant="primary" onClick={() => askRename(c)}>{t('cats.rename')}</Button></>
                  : <><Button size="sm" variant="ghost" icon="edit" onClick={() => setEditing({ name: c.name, value: c.name })} title={t('cats.renameNamed', { name: c.name })} />
                    <Button size="sm" variant="ghost" icon="trash" onClick={() => setConfirm({ kind: 'clear', from: c.name, to: '', count: c.count })} title={t('cats.removeNamed', { name: c.name })} /></>}
              </div>
            ))}
          </div>}
        <div className="flex justify-end mt-5"><Button variant="ghost" onClick={onClose} disabled={busy}>{t('cats.done')}</Button></div>
      </div>
      <ConfirmDialog open={!!confirm} onClose={() => setConfirm(null)} onConfirm={apply} danger={confirm?.kind !== 'rename'}
        title={confirm?.kind === 'clear' ? t('cats.removeTitle') : confirm?.kind === 'merge' ? t('cats.mergeTitle') : t('cats.renameTitle')}
        confirmLabel={confirm?.kind === 'clear' ? t('cats.removeConfirm') : confirm?.kind === 'merge' ? t('cats.merge') : t('cats.rename')}
        body={confirm && (confirm.kind === 'clear'
          ? (confirm.count > 0 ? t('cats.removeBodyUsed', { name: confirm.from, scripts: tn('cats.scriptCount', confirm.count) }) : t('cats.removeBodyEmpty', { name: confirm.from }))
          : confirm.kind === 'merge'
            ? t('cats.mergeBody', { from: confirm.from, to: confirm.to, scripts: tn('cats.scriptCount', confirm.count) })
            : t('cats.renameBody', { from: confirm.from, to: confirm.to, scripts: tn('cats.scriptCount', confirm.count) }))} />
    </Modal>
  );
}

function ScriptEditor({ script, onClose, categories = [] }) {
  const { can } = useAuth();
  const toast = useToast();
  const devMap = useDeviceMap();
  const [name, setName] = useState(script?.name || '');
  const [desc, setDesc] = useState(script?.description || '');
  const [category, setCategory] = useState(script?.category || t('script.defaultCategory'));
  const [shell, setShell] = useState(script?.shell || 'bash');
  const [body, setBody] = useState(script?.body || '');
  const [params, setParams] = useState(script?.params || []);
  const [variables, setVariables] = useState(script?.variables || []);
  const variablesQ = useQuery(['script-variables'], () => api.listScriptVariables(), { invalidateOn: ['scripts'] });
  const [varSearch, setVarSearch] = useState('');
  const availableVars = variablesQ.data?.variables || [];
  const varNeedle = varSearch.trim().toLowerCase();
  const matchingVars = availableVars.filter((v) => !varNeedle || (v.name + ' ' + (v.description || '')).toLowerCase().includes(varNeedle));
  const [busy, setBusy] = useState(false);
  const [runOpen, setRunOpen] = useState(false);
  const readOnly = !can('scripts.manage') || ((script?.variables || []).length > 0 && !can('scripts.variables'));
  const varsLocked = readOnly || shell === 'cmd' || !can('scripts.variables');
  // What the release is bound to: an edit here withdraws it on save, so the
  // drawer says so before the operator saves rather than after.
  const contentChanged = !!script && (shell !== script.shell || body !== script.body || JSON.stringify(params) !== JSON.stringify(script.params || []) || JSON.stringify(variables) !== JSON.stringify(script.variables || []));
  // A run is of the SAVED script: by id when it has variables or parameters
  // (the server reads them from what is stored), as its stored text otherwise.
  // With unsaved changes, what would run is not what the editor shows — a
  // variable just ticked would not go with it — so the run waits for a save.
  const runBlocked = contentChanged && !readOnly;

  const save = async () => {
    setBusy(true);
    try { const b = { name, description: desc, category, shell, body, params, variables }; if (script) await api.updateScript(script.id, b); else await api.createScript(b); toast.success(script ? t('script.saved') : t('script.created')); onClose(); }
    catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); }
  };
  const [confirmDel, setConfirmDel] = useState(false);
  const del = async () => {
    try { await api.deleteScript(script.id); toast.info(t('script.deleted')); onClose(); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const pending = !!script?.pending;
  // Approving is reviewed: the stored script, as it will run, is on screen
  // until the person confirms.
  const [reviewing, setReviewing] = useState(false);
  const [approving, setApproving] = useState(false);
  const approve = async () => {
    setApproving(true);
    try { await api.approveScript(script.id); toast.success(t('proposal.approved'), script.name); setReviewing(false); onClose(); }
    catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setApproving(false); }
  };

  return (
    // Escape reaches the drawer and the dialog over it. While the delete is
    // being confirmed it only closes the dialog, so an unsaved edit is kept.
    <Drawer open onClose={() => { if (!confirmDel) onClose(); }} width="max-w-[760px]">
      <div className="px-5 py-4 border-b border-line flex items-center gap-3">
        <div className="h-9 w-9 rounded-xl bg-raised border border-line flex items-center justify-center text-muted"><Icon name="script" size={17} /></div>
        <div className="flex-1"><div className="text-[15px] font-semibold text-ink">{script ? script.name : t('scripts.new')}</div><div className="text-[12px] text-faint">{readOnly ? t('script.readOnly') : runBlocked && can('jobs.create') && !pending ? t('script.saveBeforeRun') : t('script.editing')}</div></div>
        {pending && !readOnly && <Button variant="primary" icon="check" onClick={() => setReviewing(true)}>{t('proposal.approve')}</Button>}
        {can('jobs.create') && script && !pending && <Button variant="secondary" icon="play" onClick={() => setRunOpen(true)} disabled={runBlocked} title={runBlocked ? t('script.saveBeforeRun') : undefined}>{t('script.runOnDevice')}</Button>}
        <button onClick={onClose} className="text-faint hover:text-ink p-1"><Icon name="close" size={18} /></button>
      </div>
      <div className="flex-1 overflow-y-auto scroll-area p-5 space-y-4">
        <div className="grid grid-cols-2 gap-3">
          <Field label={t('checks.name')}><Input value={name} onChange={(e) => setName(e.target.value)} disabled={readOnly} placeholder={t('script.namePlaceholder')} /></Field>
          {/* Pick an existing category or name a new one. A plain text field was
              how "Networking" and "Netwoking" both came to exist. */}
          <Field label={t('script.category')} hint={readOnly ? undefined : t('script.categoryHint')}>
            {/* The label is the bare name: `creatable` decides whether to offer
                "Create X" by comparing what was typed against these labels, so a
                decorated label would offer to create a category that exists. */}
            <Combobox value={category} onChange={setCategory} disabled={readOnly} creatable placeholder={t('script.uncategorized')}
              options={categories.map((c) => ({ value: c.name, label: c.name }))} />
          </Field>
        </div>
        <Field label={t('common.description')}><Input value={desc} onChange={(e) => setDesc(e.target.value)} disabled={readOnly} /></Field>
        <Field label={t('deploy.shell')} className="w-44"><Select value={shell} onChange={(e) => setShell(e.target.value)} disabled={readOnly}><option value="bash">bash</option><option value="sh">sh</option><option value="powershell">powershell</option><option value="cmd">cmd</option><option value="python">python</option></Select></Field>
        <Field label={t('script.body')}>{readOnly ? <CodeBlock code={body} shell={shell} maxHeight={420} /> : <CodeEditor value={body} onChange={setBody} shell={shell} minHeight={300} />}</Field>
        <ScriptParamsEditor params={params} onChange={setParams} shell={shell} readOnly={readOnly} />
        <div className="rounded-xl border border-line p-3 space-y-2">
          <div className="font-semibold text-[12.5px]">{t('vars.variables')}</div>
          <div className="text-[12px] text-muted">{t('vars.bindHint')}</div>
          {shell === 'cmd' && <div className="text-[12px] text-warn">{t('vars.cmdUnsupported')}</div>}
          {/* Chosen names stay visible above the picker, whatever the search hides. */}
          <div aria-label={t('vars.selected')} className="flex flex-wrap gap-1.5">{variables.length === 0 ? <span className="text-[12px] text-faint">{t('vars.noneSelected')}</span> : variables.map((name) => <span key={name} className="inline-flex items-center gap-1 rounded-md border border-line bg-raised px-1.5 py-0.5 text-[11.5px]"><code>{name}</code>{!varsLocked && <button type="button" aria-label={t('action.remove') + ': ' + name} onClick={() => setVariables(variables.filter((value) => value !== name))} className="text-faint hover:text-ink">×</button>}</span>)}</div>
          {availableVars.length > 0 && <>
            <Input value={varSearch} onChange={(e) => setVarSearch(e.target.value)} placeholder={t('vars.pickerSearch')} aria-label={t('vars.pickerSearch')} aria-controls="script-variable-picker" />
            <div className="text-[11.5px] text-faint" aria-live="polite">{t('vars.count', { shown: matchingVars.length, total: availableVars.length })}</div>
            <div id="script-variable-picker" role="region" aria-label={t('vars.variables')} tabIndex={0} className="max-h-60 overflow-y-auto overscroll-contain scroll-area rounded-lg border border-line">
              {matchingVars.map((v) => <label key={v.id} className="h-12 px-3 flex items-center gap-2 text-[12px] border-b border-line last:border-0"><input type="checkbox" checked={variables.includes(v.name)} disabled={varsLocked || (v.pending && !variables.includes(v.name))} onChange={(e) => setVariables(e.target.checked ? [...new Set([...variables, v.name])].sort() : variables.filter((name) => name !== v.name))} /><span className="min-w-0 flex-1"><code className="block truncate" title={v.name}>{v.name}</code>{v.description && <span className="block truncate text-[11px] text-muted" title={v.description}>{v.description}</span>}</span>{v.pending && <span className="text-warn whitespace-nowrap">{t('proposal.awaiting')}</span>}{v.secret && <span className="text-faint">{t('vars.secret')}</span>}</label>)}
              {!matchingVars.length && <p className="p-3 text-[12px] text-faint">{t('vars.noMatches')}</p>}
            </div>
          </>}
          {variables.filter((name) => !(variablesQ.data?.variables || []).some((v) => v.name === name)).map((name) => <div key={name} className="text-warn">{name}<Button size="sm" disabled={readOnly || shell === 'cmd' || !can('scripts.variables')} onClick={() => setVariables(variables.filter((value) => value !== name))}>{t('action.remove')}</Button></div>)}
        </div>
        {pending && <div role="note" className="rounded-xl border border-warn/30 bg-warn/10 p-3 text-[12px] text-warn">{t('script.pendingHint', { who: script.proposed_by })}</div>}
        {script && !pending && <AIReleasePanel script={script} contentChanged={contentChanged} />}
      </div>
      {!readOnly && (
        <div className="px-5 py-3.5 border-t border-line flex justify-between gap-2">
          {script ? <Button variant="danger" icon="trash" onClick={() => setConfirmDel(true)}>{t('action.delete')}</Button> : <span />}
          <div className="flex gap-2"><Button variant="ghost" onClick={onClose}>{t('action.cancel')}</Button><Button variant="primary" loading={busy} onClick={save} disabled={!name || !body || (shell === 'cmd' && variables.length > 0)}>{script ? t('script.save') : t('script.create')}</Button></div>
        </div>
      )}
      {script && <ConfirmDialog open={confirmDel} onClose={() => setConfirmDel(false)} onConfirm={del} danger
        title={t('script.deleteTitle')} body={t('script.deleteBody', { name: script.name })} confirmLabel={t('action.delete')} />}
      {runOpen && <RunOnDevice script={{ id: script.id, name: script.name, shell: script.shell, body: script.body, params: script.params || [], variables: script.variables || [] }} devMap={devMap} onClose={() => setRunOpen(false)} onDone={onClose} />}
      <ReviewModal open={reviewing} onClose={() => setReviewing(false)} busy={approving} onConfirm={approve}
        title={script && t('review.scriptTitle', { name: script.name })} intro={t('review.scriptIntro')} confirmLabel={t('proposal.approve')}>
        {script && (
          <div className="space-y-2">
            {script.proposed_by && <ReviewRow label={t('review.proposedByLabel')}>{script.proposed_by}</ReviewRow>}
            {script.description && <ReviewRow label={t('common.description')}>{script.description}</ReviewRow>}
            <ReviewRow label={t('review.variables')}>{(script.variables || []).length ? script.variables.join(', ') : '—'}</ReviewRow>
            <CodeBlock code={script.body || ''} shell={script.shell} maxHeight={320} label={script.shell} />
          </div>
        )}
      </ReviewModal>
    </Drawer>
  );
}

function RunOnDevice({ script, devMap, onClose, onDone }) {
  const toast = useToast();
  const [dev, setDev] = useState('');
  const [timeoutSec, setTimeoutSec] = useState(600);
  const [busy, setBusy] = useState(false);
  const declared = script.params || [];
  const [values, setValues] = useState(() => Object.fromEntries(declared.map((p) => [p.name, p.kind === 'enum' ? (p.values || [])[0] || '' : ''])));
  const devices = Object.values(devMap);
  const missing = declared.some((p) => !values[p.name]);
  const run = async () => {
    setBusy(true);
    try {
      // The default limit is left out, as before limits could be set.
      const timeout = Number(timeoutSec) !== 600 ? { timeout_sec: Number(timeoutSec) } : {};
      // With declared parameters the stored script runs, by id, with the values
      // as data; the server checks them against the declaration.
      if (declared.length > 0 || (script.variables || []).length > 0) await (timeout.timeout_sec ? api.runLibraryScript(dev, script.id, values, timeout) : api.runLibraryScript(dev, script.id, values));
      else await api.runScript(dev, { shell: script.shell, script: script.body, description: t('script.runDesc', { name: script.name }), name: script.name, ...timeout });
      toast.success(t('run.created'), t('script.queuedOn', { host: devMap[dev].hostname })); onClose(); onDone();
    }
    catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); }
  };
  return (
    <Modal open onClose={onClose} width="max-w-md">
      <div className="p-5">
        <div className="text-[15px] font-semibold text-ink mb-1">{t('script.runTitle', { name: script.name })}</div>
        <div className="text-[12.5px] text-muted mb-4">{t('script.runHint')}</div>
        <Field label={t('script.targetDevice')}><Select value={dev} onChange={(e) => setDev(e.target.value)}><option value="">{t('script.chooseDevice')}</option>{devices.map((d) => <option key={d.id} value={d.id}>{t('script.deviceOption', { host: d.hostname, status: statusLabel(d.status) })}</option>)}</Select></Field>
        {declared.map((p) => (
          <Field key={p.name} label={p.name} hint={p.description || undefined} className="mt-3">
            {p.kind === 'enum'
              ? <Select value={values[p.name]} onChange={(e) => setValues((v) => ({ ...v, [p.name]: e.target.value }))}>{(p.values || []).map((v) => <option key={v} value={v}>{v}</option>)}</Select>
              : <Input className="mono" value={values[p.name]} onChange={(e) => setValues((v) => ({ ...v, [p.name]: e.target.value }))} placeholder={p.pattern} />}
          </Field>
        ))}
        <JobTimeoutField value={timeoutSec} onChange={setTimeoutSec} className="mt-3" />
        <div className="flex justify-end gap-2 mt-5"><Button variant="ghost" onClick={onClose}>{t('action.cancel')}</Button><Button variant="primary" icon="plus" loading={busy} disabled={!dev || missing || !jobTimeoutValid(timeoutSec)} onClick={run}>{t('script.createJob')}</Button></div>
      </div>
    </Modal>
  );
}

// A parameter's list of accepted values, typed as "a, b, c". The text is kept
// as typed while it still reads as the list the script holds: rebuilding it
// from the parsed list on every keystroke would drop a comma or a trailing
// space the moment it was typed, so a second value, or a value with a space in
// it, could only be pasted. Leaving the field shows the list tidied.
function parseParamValues(text) {
  return text.split(',').map((v) => v.trim()).filter(Boolean);
}

function ParamValuesInput({ values, disabled, onChange }) {
  const [draft, setDraft] = useState(null);
  const list = values || [];
  const tidy = list.join(', ');
  const same = draft !== null && parseParamValues(draft).join('\n') === list.join('\n');
  return (
    <Input className="mono h-8" value={same ? draft : tidy} disabled={disabled} placeholder={t('script.paramValues')}
      onChange={(e) => { setDraft(e.target.value); onChange(parseParamValues(e.target.value)); }}
      onBlur={() => setDraft(null)} />
  );
}

// The values a script accepts, each with a closed set: a list of values or a
// pattern the whole value must match. They reach the script as environment
// variables (OPENRMM_PARAM_<NAME>), never pasted into its text. cmd takes none:
// it expands variables into its own command line.
function ScriptParamsEditor({ params, onChange, shell, readOnly }) {
  const update = (i, patch) => onChange(params.map((p, j) => (j === i ? { ...p, ...patch } : p)));
  const remove = (i) => onChange(params.filter((_, j) => j !== i));
  const add = () => onChange([...params, { name: '', description: '', kind: 'enum', values: [] }]);
  if (shell === 'cmd') {
    return <div className="text-[11.5px] text-faint flex items-center gap-1.5"><Icon name="info" size={12} />{t('script.paramsNoCmd')}</div>;
  }
  if (readOnly && params.length === 0) return null;
  const example = shell === 'powershell' ? '$env:OPENRMM_PARAM_NAME' : shell === 'python' ? 'os.environ["OPENRMM_PARAM_NAME"]' : '"$OPENRMM_PARAM_NAME"';
  return (
    <div className="rounded-xl border border-line p-3 space-y-2.5">
      <div className="flex items-center justify-between gap-2">
        <div><div className="text-[12.5px] font-semibold text-ink">{t('script.params')}</div><div className="text-[11.5px] text-faint">{t('script.paramsHelp', { example })}</div></div>
        {!readOnly && <Button size="sm" variant="ghost" icon="plus" onClick={add} disabled={params.length >= 8}>{t('script.paramAdd')}</Button>}
      </div>
      {params.map((p, i) => (
        <div key={i} className="grid grid-cols-[1fr_auto] gap-2 rounded-lg border border-line bg-elevated/30 p-2.5">
          <div className="grid sm:grid-cols-3 gap-2">
            <Input className="mono h-8" value={p.name} disabled={readOnly} placeholder={t('script.paramName')} onChange={(e) => update(i, { name: e.target.value.toLowerCase().replace(/[^a-z0-9_]/g, '') })} />
            <Select className="h-8" value={p.kind} disabled={readOnly} onChange={(e) => update(i, e.target.value === 'enum' ? { kind: 'enum', pattern: undefined, values: [] } : { kind: 'pattern', values: undefined, pattern: '' })}>
              <option value="enum">{t('script.paramEnum')}</option><option value="pattern">{t('script.paramPattern')}</option>
            </Select>
            {p.kind === 'enum'
              ? <ParamValuesInput values={p.values} disabled={readOnly} onChange={(values) => update(i, { values })} />
              : <Input className="mono h-8" value={p.pattern || ''} disabled={readOnly} placeholder="[A-Za-z0-9._-]{1,32}" onChange={(e) => update(i, { pattern: e.target.value })} />}{/* i18n-ignore: a regular expression */}
            <Input className="h-8 sm:col-span-3" value={p.description || ''} disabled={readOnly} placeholder={t('script.paramDescription')} onChange={(e) => update(i, { description: e.target.value })} />
          </div>
          {!readOnly && <Button size="sm" variant="ghost" icon="trash" onClick={() => remove(i)} title={t('script.paramRemove')} />}
        </div>
      ))}
    </div>
  );
}

// Releasing a script for the AI (docs/23-ai-autonomy.md). Only for those who
// hold both scripts.manage and ai.autonomy.manage; everyone else sees whether
// it is released. The server decides what can be released, whatever is asked.
function AIReleasePanel({ script, contentChanged }) {
  const { can } = useAuth();
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [current, setCurrent] = useState(script);
  const canRelease = can('scripts.manage') && can('ai.autonomy.manage');
  const released = !!current.ai_released;
  if (!released && !canRelease) return null;
  const toggle = async () => {
    setBusy(true);
    try {
      const out = await api.setScriptAIRelease(current.id, !released, script.content_hash);
      setCurrent(out);
      toast.success(released ? t('script.aiWithdrawn') : t('script.aiReleased'));
    } catch (e) { toast.error(released ? t('script.aiWithdrawFailed') : t('script.aiReleaseFailed'), e.message); }
    finally { setBusy(false); }
  };
  return (
    <div className={cx('rounded-xl border p-3', released ? 'border-brand/30 bg-brandsoft/30' : 'border-line')}>
      <div className="flex items-start gap-3">
        <div className="h-8 w-8 rounded-lg bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi shrink-0"><Icon name="sparkle" size={15} /></div>
        <div className="flex-1 min-w-0">
          <div className="text-[12.5px] font-semibold text-ink">{released ? t('script.aiReleasedTitle') : t('script.aiReleaseTitle')}</div>
          <div className="text-[11.5px] text-muted mt-0.5 leading-relaxed">
            {released
              ? t('script.aiReleasedBy', { who: current.ai_released_by || '?', when: current.ai_released_at ? timeAgo(current.ai_released_at) : '', hash: (current.ai_released_hash || '').slice(0, 12) })
              : t('script.aiReleaseHelp')}
          </div>
          {contentChanged && released && <div className="text-[11.5px] text-warn mt-1.5 flex items-center gap-1.5"><Icon name="alert" size={12} />{t('script.aiEditWithdraws')}</div>}
          {contentChanged && !released && canRelease && <div className="text-[11.5px] text-faint mt-1.5">{t('script.aiSaveFirst')}</div>}
        </div>
        {canRelease && <Button size="sm" variant={released ? 'ghost' : 'secondary'} loading={busy} disabled={!released && contentChanged} onClick={toggle}>{released ? t('script.aiWithdraw') : t('script.aiRelease')}</Button>}
      </div>
    </div>
  );
}

/* ================================ POLICIES ================================ */
function PoliciesScreen() {
  const { can } = useAuth();
  const toast = useToast();
  const policiesQ = useQuery(['policies'], () => api.listPolicies(), { invalidateOn: ['policies'] });
  const [search, setSearch] = useState('');
  const [detail, setDetail] = useState(null);
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  // The API has always accepted a description; the form never sent one, so every
  // policy read "No description" for good — there was no way to set it later.
  const [newDesc, setNewDesc] = useState('');
  const policies = policiesQ.data?.policies || [];
  const needle = search.trim().toLowerCase();
  const filtered = !needle ? policies : policies.filter((p) => [p.name, p.description, p.proposed_by, !p.enabled ? t('pol.inactive') : ''].some((v) => String(v || '').toLowerCase().includes(needle)));
  const paging = useListPaging('rmm-policies-page-size', needle);
  const paged = pageList(filtered, paging.page, paging.pageSize);

  const resetCreate = () => { setCreating(false); setNewName(''); setNewDesc(''); };
  const create = async () => {
    try {
      const p = await api.createPolicy({ name: newName.trim(), description: newDesc.trim() });
      resetCreate(); toast.success(t('pol.created')); setDetail(p);
    } catch (e) { toast.error(t('pol.createFailed'), e.message); }
  };
  // Any non-GET already invalidates every query, so the card list refreshes
  // itself; what it cannot do is update the drawer's own copy of the policy, so
  // a rename has to be handed back or the header keeps the old name.
  const onPolicySaved = (p) => setDetail(p);

  return (
    <Page wide>
      <PageHeader title={t('title.policies')} subtitle={t('pol.subtitle')}
        actions={can('policies.manage') && <Button variant="primary" icon="plus" onClick={() => setCreating(true)}>{t('pol.new')}</Button>} />
      <window.EditProposalsPanel kind="policy" />
      <Card className="mb-4">
        <div className="flex flex-wrap items-center gap-2 p-2.5">
          <div className="relative flex-1 min-w-[200px]">
            <Icon name="search" size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint" />
            <Input value={search} onChange={(e) => setSearch(e.target.value)} placeholder={t('pol.search')} className="pl-9" />
          </div>
          {search && <Button variant="ghost" onClick={() => setSearch('')}>{t('action.clear')}</Button>}
        </div>
      </Card>
      {policiesQ.error && policies.length > 0 && (
        <div role="alert" className="mb-4 rounded-xl border border-bad/30 bg-badsoft px-4 py-3 text-[12.5px] text-bad flex items-center justify-between gap-3">
          <div><div className="font-medium">{t('dmon.loadFailed')}</div>{policiesQ.error.message && <div className="text-[12px] opacity-90">{policiesQ.error.message}</div>}</div>
          <Button size="sm" variant="ghost" onClick={policiesQ.refetch}>{t('action.retry')}</Button>
        </div>
      )}
      {!policiesQ.loading && policiesQ.error && policies.length === 0 && <Card><EmptyState icon="alert" title={t('dmon.loadFailed')} msg={policiesQ.error.message} action={<Button variant="secondary" icon="refresh" onClick={policiesQ.refetch}>{t('action.retry')}</Button>} /></Card>}
      {!policiesQ.loading && !policiesQ.error && policies.length === 0 && <Card><EmptyState icon="policy" title={t('pol.none')} msg={t('pol.noneMsg')} /></Card>}
      {!policiesQ.loading && policies.length > 0 && filtered.length === 0 && <Card><EmptyState icon="search" title={t('ui.noMatches')} msg={t('pol.noMatch')} /></Card>}
      {filtered.length > 0 && (
        <div className="grid sm:grid-cols-2 lg:grid-cols-3 gap-3">
          {paged.items.map((p) => <PolicyCard key={p.id} policy={p} onClick={() => setDetail(p)} />)}
        </div>
      )}
      {!policiesQ.loading && filtered.length > 0 && <ListPager name="policies" standalone pageSize={paging.pageSize} onPageSize={paging.onPageSize} info={paged} onPage={paging.setPage} />}
      {detail && <PolicyDetail policy={detail} onClose={() => setDetail(null)} onSaved={onPolicySaved} />}
      <Modal open={creating} onClose={resetCreate} width="max-w-md">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-4">{t('pol.new')}</div>
          <div className="space-y-3">
            <Field label={t('checks.name')}><Input value={newName} onChange={(e) => setNewName(e.target.value)} placeholder={t('pol.namePlaceholder')} autoFocus /></Field>
            <Field label={t('common.description')} hint={t('pol.descHint')}>
              <Input value={newDesc} onChange={(e) => setNewDesc(e.target.value)} placeholder={t('pol.descPlaceholder')} />
            </Field>
          </div>
          <div className="flex justify-end gap-2 mt-5"><Button variant="ghost" onClick={resetCreate}>{t('action.cancel')}</Button><Button variant="primary" onClick={create} disabled={!newName.trim()}>{t('action.create')}</Button></div>
        </div>
      </Modal>
    </Page>
  );
}

// PolicyOffBadge marks a policy that is switched off and applies nothing.
function PolicyOffBadge() {
  return <span className="inline-flex items-center rounded-sm px-1.5 py-0.5 text-[10.5px] font-semibold uppercase tracking-wide border border-line2 text-faint">{t('pol.inactive')}</span>;
}

// PolicyActivation is the one confirmation that switches a policy on: where it
// applies, every task and check it carries, and which AI proposals the click
// approves. The review is sealed with a fingerprint; if the policy changed
// after it was read (an assistant proposed one more task, a colleague edited a
// script), the server refuses and the review reloads for a second reading.
function PolicyActivation({ policy, scopeName, onClose, onActivated }) {
  const toast = useToast();
  const [review, setReview] = useState(null);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const load = async () => {
    try { setReview(await api.reviewPolicy(policy.id)); }
    catch (e) { setError(e.message); }
  };
  useEffect(() => { load(); }, [policy.id]);
  const activate = async () => {
    if (!review) return;
    setBusy(true); setError('');
    try {
      const out = await api.activatePolicy(policy.id, review.fingerprint);
      toast.success(t('pol.activated'), policy.name);
      onActivated?.(out?.policy || { ...policy, enabled: true });
      onClose();
    } catch (e) {
      if (e.status === 409) { setError(t('review.stale')); await load(); }
      else setError(e.message);
    } finally { setBusy(false); }
  };
  const state = (row) => (awaitingReview(row) ? t('pol.reviewWillApprove') : row.enabled ? t('pol.reviewOn') : t('pol.reviewStaysOff'));
  const tasks = review?.tasks || [], checks = review?.checks || [], cfTasks = review?.check_failure_tasks || [], scopes = review?.assignments || [];
  const reviewCheckNames = {}; checks.forEach((c) => reviewCheckNames[c.id] = c.name);
  return (
    <ReviewModal open onClose={onClose} busy={busy} error={error} confirmDisabled={!review || !review.fingerprint}
      title={t('pol.activateTitle', { name: policy.name })} intro={t('pol.activateIntro')} confirmLabel={t('pol.activate')}
      onConfirm={activate}>
      {!review ? <Skeleton className="h-24 w-full" /> : (
        <>
          <ReviewSection title={t('pol.reviewScopes')}>
            {scopes.length
              ? <ul className="space-y-1">{scopes.map((a) => <li key={a.id} className="text-[12.5px] text-ink flex flex-wrap items-center gap-1.5"><span className="text-faint">{tEnum('pol.scope', a.scope_type)}</span> · {scopeName(a) || a.scope_id}<TargetChips os={a.os} role={a.role} /></li>)}</ul>
              : <p className="text-[12.5px] text-warn">{t('pol.reviewNoScopes')}</p>}
          </ReviewSection>
          {(review.exclusions || []).length > 0 && (
            <ReviewSection title={t('pol.reviewExclusions')}>
              <p className="text-[12.5px] text-ink">{review.exclusions.map((e) => e.hostname || e.agent_id).join(', ')}</p>
            </ReviewSection>
          )}
          <ReviewSection title={t('pol.reviewTasks')}>
            {tasks.length ? <div className="space-y-3">{tasks.map((task) => (
              <div key={task.id} className="rounded-xl border border-line p-3">
                <div className="flex items-center gap-2 mb-1"><span className="text-[13px] font-medium text-ink">{task.name}</span><span className="text-[11px] text-faint">{state(task)}</span></div>
                <TaskReview task={task} target={policy.name} />
              </div>))}</div> : <p className="text-[12.5px] text-faint">{t('pol.reviewNone')}</p>}
          </ReviewSection>
          <ReviewSection title={t('pol.reviewChecks')}>
            {checks.length ? <div className="space-y-3">{checks.map((c) => (
              <div key={c.id} className="rounded-xl border border-line p-3">
                <div className="flex items-center gap-2 mb-1"><span className="text-[13px] font-medium text-ink">{c.name}</span><span className="text-[11px] text-faint">{state(c)}</span></div>
                <CheckReview check={c} target={policy.name} />
              </div>))}</div> : <p className="text-[12.5px] text-faint">{t('pol.reviewNone')}</p>}
          </ReviewSection>
          {cfTasks.length > 0 && (
            <ReviewSection title={t('pol.reviewCheckFailureTasks')}>
              <div className="space-y-3">{cfTasks.map((task) => (
                <div key={task.id} className="rounded-xl border border-line p-3">
                  <div className="flex items-center gap-2 mb-1"><span className="text-[13px] font-medium text-ink">{task.name}</span><span className="text-[11px] text-faint">{state(task)}</span></div>
                  <TaskReview task={task} checkNames={reviewCheckNames} />
                </div>))}</div>
            </ReviewSection>
          )}
        </>
      )}
    </ReviewModal>
  );
}

function PolicyCard({ policy, onClick }) {
  const { can } = useAuth();
  const checksQ = useQuery([policy.id, 'pc'], () => can('checks.view') ? api.listChecks({ policy_id: policy.id }) : Promise.resolve({ checks: [] }), { invalidateOn: ['checks'] });
  const tasksQ = useQuery([policy.id, 'pt'], () => can('tasks.view') ? api.listTasks({ policy_id: policy.id }) : Promise.resolve({ tasks: [] }), { invalidateOn: ['tasks'] });
  const asgQ = useQuery([policy.id, 'pa'], () => api.listAssignments(policy.id), { invalidateOn: ['policies'] });
  return (
    <button onClick={onClick} className="text-left rounded-2xl border border-line bg-card hover:border-line2 hover:bg-elevated [.light_&]:hover:bg-elevated/40 transition p-4 group">
      <div className="flex items-center gap-2.5 mb-2"><div className="h-9 w-9 rounded-xl bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi"><Icon name="policy" size={17} /></div><div><div className="text-[14px] font-semibold text-ink group-hover:text-brandhi transition-colors">{policy.name}</div><div className="mt-1 flex flex-wrap gap-1.5">{!policy.enabled && <PolicyOffBadge />}{awaitingReview(policy) && <ProposalBadge />}</div></div></div>
      <div className="text-[12px] text-muted line-clamp-2 leading-snug min-h-[32px]">{policy.description || t('pol.noDescription')}</div>
      <div className="flex items-center gap-3 mt-3 text-[11.5px] text-faint">
        <span className="flex items-center gap-1"><Icon name="check" size={12} />{t('pol.checks', { n: (checksQ.data?.checks || []).length })}</span>
        <span className="flex items-center gap-1"><Icon name="tasks" size={12} />{t('pol.tasks', { n: (tasksQ.data?.tasks || []).length })}</span>
        <span className="flex items-center gap-1"><Icon name="link" size={12} />{t('pol.assigned', { n: (asgQ.data?.assignments || []).length })}</span>
      </div>
    </button>
  );
}

function PolicyDetail({ policy, onClose, onSaved }) {
  const { can } = useAuth();
  const toast = useToast();
  const [tab, setTab] = useState('checks');
  const [editing, setEditing] = useState(null); // { name, description } while renaming
  const [savingEdit, setSavingEdit] = useState(false);
  const checksQ = useQuery([policy.id, 'pcd'], () => can('checks.view') ? api.listChecks({ policy_id: policy.id }) : Promise.resolve({ checks: [] }), { invalidateOn: ['checks'] });
  const tasksQ = useQuery([policy.id, 'ptd'], () => can('tasks.view') ? api.listTasks({ policy_id: policy.id }) : Promise.resolve({ tasks: [] }), { invalidateOn: ['tasks'] });
  const asgQ = useQuery([policy.id, 'pad'], () => api.listAssignments(policy.id), { invalidateOn: ['policies'] });
  const clientsQ = useQuery(['cl-pol'], () => can('clients.view') ? api.listClients() : Promise.resolve({ clients: [] }), { invalidateOn: ['org'] });
  const sitesQ = useQuery(['st-pol'], () => can('clients.view') ? api.listSites() : Promise.resolve({ sites: [] }), { invalidateOn: ['org'] });
  const groupsQ = useQuery(['gr-pol'], () => can('clients.view') ? api.listGroups() : Promise.resolve({ groups: [] }), { invalidateOn: ['groups', 'org'] });
  const devMap = useDeviceMap();
  const [addScope, setAddScope] = useState('');
  // Narrow the next assignment to one OS and/or role (empty = any).
  const [addOs, setAddOs] = useState('');
  const [addRole, setAddRole] = useState('');
  const [addExcluded, setAddExcluded] = useState('');
  const exclQ = useQuery([policy.id, 'pex'], () => api.listPolicyExclusions(policy.id), { invalidateOn: ['policies'] });
  const exclusions = exclQ.data?.exclusions || [];
  // Editing a policy's checks and tasks in place. The editors come from
  // screens-rmm.jsx via window (each source file is its own block scope), so the
  // forms here are the same ones the Checks and Scheduled tasks screens use
  // rather than a second copy that would drift.
  const scriptsQ = useQuery(['scripts-pol'], () => can('scripts.view') ? api.listScripts() : Promise.resolve({ scripts: [] }), { invalidateOn: ['scripts'] });
  const policiesQ = useQuery(['pols-pol'], () => api.listPolicies(), { invalidateOn: ['policies'] });
  const [editCheck, setEditCheck] = useState(null); // check object, or 'new'
  const [editTask, setEditTask] = useState(null);   // task object, or 'new'
  const [confirmToggleTask, setConfirmToggleTask] = useState(null);
  const [reviewTask, setReviewTask] = useState(null);
  const [reviewBusy, setReviewBusy] = useState(false);
  const [activating, setActivating] = useState(false);
  const [confirmOff, setConfirmOff] = useState(false);
  const canChecks = can('checks.manage'), canTasks = can('tasks.manage');
  // Checks and tasks this policy can include: the ones it does not have yet.
  // An AI proposal awaiting review stays where it was proposed.
  const allChecksQ = useQuery(['checks-attachable'], () => canChecks ? api.listChecks() : Promise.resolve({ checks: [] }), { invalidateOn: ['checks'] });
  const allTasksQ = useQuery(['tasks-attachable'], () => canTasks ? api.listTasks() : Promise.resolve({ tasks: [] }), { invalidateOn: ['tasks'] });
  // A task that runs on check failure has no targets, so a policy cannot include it.
  const attachable = (items) => (items || []).filter((x) => !awaitingReview(x) && x.schedule_kind !== 'on_check_failure' && !(x.attachments || []).some((a) => a.policy_id === policy.id));
  const includeExisting = async (kind, id) => {
    if (!id) return;
    try {
      if (kind === 'check') await api.attachCheck(id, { policy_id: policy.id }); else await api.attachTask(id, { policy_id: policy.id });
      window.dataBus.emit(kind === 'check' ? 'checks' : 'tasks');
      toast.success(t('attach.added'));
    } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const sharedBadge = (item) => ((item.attachments || []).length > 1
    ? <span className="rounded-md border border-line bg-raised px-1.5 py-0.5 text-[10.5px] text-muted" title={(item.attachments || []).map((a) => a.name).filter(Boolean).join(', ')}>{t('attach.shared', { n: item.attachments.length })}</span>
    : null);

  // Task updates go through PUT, so the server revalidates the whole schedule;
  // resend the task unchanged apart from the flag being flipped. Where it
  // applies changes through its attachments, so those stay out.
  const toggleTask = async (task) => {
    try {
      const { attachments, agent_id, policy_id, ...fields } = task;
      await api.updateTask(task.id, { ...fields, enabled: !task.enabled });
      toast.success(task.enabled ? t('tasks.disabled') : t('tasks.enabled'), task.name);
    } catch (e) { toast.error(t('tasks.updateFailed'), e.message); }
    finally { setConfirmToggleTask(null); }
  };

  const checks = checksQ.data?.checks || [], tasks = tasksQ.data?.tasks || [], asg = asgQ.data?.assignments || [];
  const clients = clientsQ.data?.clients || [], sites = sitesQ.data?.sites || [], groups = groupsQ.data?.groups || [];
  // Two sites may each have a department of the same name, so a department is
  // shown with its site.
  const groupLabel = (g) => { const site = sites.find((s) => s.id === g.site_id); return site ? t('pol.groupInSite', { name: g.name, site: site.name }) : g.name; };
  const scopeName = (a) => {
    if (a.scope_type === 'global') return t('pol.globalName');
    if (a.scope_type === 'agent') return devMap[a.scope_id]?.hostname;
    if (a.scope_type === 'group') { const g = groups.find((x) => x.id === a.scope_id); return g && groupLabel(g); }
    if (a.scope_type === 'site') return sites.find((s) => s.id === a.scope_id)?.name;
    return clients.find((c) => c.id === a.scope_id)?.name;
  };

  const addAssignment = async () => {
    if (!addScope) return;
    const [type, id] = addScope.split(':');
    try {
      await api.createAssignment(policy.id, { scope_type: type, scope_id: id || '', os: addOs, role: addRole });
      setAddScope(''); setAddOs(''); setAddRole('');
      toast.success(t('pol.assignedToast'), t('pol.assignedToastMsg'));
    } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const exclude = async () => {
    if (!addExcluded) return;
    try { await api.addPolicyExclusion(policy.id, addExcluded); setAddExcluded(''); toast.info(t('pol.excluded')); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const include = async (agentId) => {
    try { await api.removePolicyExclusion(policy.id, agentId); toast.info(t('pol.included')); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const removeAssignment = async (aid) => { await api.deleteAssignment(aid); toast.info(t('pol.assignmentRemoved')); };
  const deactivate = async () => {
    try { const p = await api.deactivatePolicy(policy.id); onSaved?.(p); toast.info(t('pol.deactivated'), policy.name); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const [confirmDel, setConfirmDel] = useState(false);
  const del = async () => { try { await api.deletePolicy(policy.id); toast.info(t('pol.deleted')); onClose(); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const saveEdit = async () => {
    if (!editing?.name.trim()) return;
    setSavingEdit(true);
    try {
      const updated = await api.updatePolicy(policy.id, { name: editing.name.trim(), description: editing.description.trim() });
      setEditing(null);
      onSaved?.(updated);
      toast.success(t('pol.updated'), t('pol.updatedMsg'));
    } catch (e) { toast.error(t('pol.updateFailed'), e.message); }
    finally { setSavingEdit(false); }
  };

  return (
    <Drawer open onClose={onClose} width="max-w-[720px]">
      <div className="px-5 py-4 border-b border-line flex items-center gap-3">
        <div className="h-10 w-10 rounded-xl bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi"><Icon name="policy" size={19} /></div>
        <div className="flex-1 min-w-0"><h2 className="text-[16px] font-semibold text-ink truncate">{policy.name}</h2><div className="text-[12px] text-muted truncate">{policy.description || t('pol.noDescription')}</div></div>
        {can('policies.manage') && (policy.enabled
          ? <Button size="sm" variant="ghost" icon="reject" onClick={() => setConfirmOff(true)}>{t('pol.deactivate')}</Button>
          // Activating needs to read what it switches on, as the server requires.
          : can('tasks.view') && can('checks.view') && <Button size="sm" variant="primary" icon="check" onClick={() => setActivating(true)}>{t('pol.activate')}</Button>)}
        {can('policies.manage') && <Button size="sm" variant="ghost" icon="edit" onClick={() => setEditing({ name: policy.name, description: policy.description || '' })}>{t('action.edit')}</Button>}
        <button onClick={onClose} className="text-faint hover:text-ink p-1"><Icon name="close" size={18} /></button>
      </div>
      {!policy.enabled && (
        <div role="note" className="mx-5 mt-3 rounded-xl border border-warn/30 bg-warn/10 px-3.5 py-2.5 text-[12.5px] text-warn">
          {awaitingReview(policy) ? t('pol.pendingHint', { who: policy.proposed_by }) : t('pol.offHint')}
        </div>
      )}
      <Tabs className="px-5" value={tab} onChange={setTab} tabs={[{ value: 'checks', label: t('pol.tab.checks'), count: checks.length }, { value: 'tasks', label: t('pol.tab.tasks'), count: tasks.length }, { value: 'assign', label: t('pol.tab.assign'), count: asg.length }, { value: 'exclusions', label: t('pol.tab.exclusions'), count: exclusions.length }]} />
      <div className="flex-1 overflow-y-auto scroll-area p-5">
        {tab === 'checks' && (
          <div className="space-y-3">
            {canChecks && <div className="flex flex-wrap items-center justify-end gap-2">
              <Combobox value="" onChange={(id) => includeExisting('check', id)} className="flex-1 min-w-[200px]" placeholder={t('attach.addExistingCheck')}
                options={attachable(allChecksQ.data?.checks).map((c) => ({ value: c.id, label: c.name || checkType(c.type).label, group: checkType(c.type).label }))} />
              <Button size="sm" variant="ghost" icon="plus" onClick={() => setEditCheck('new')}>{t('pol.addCheck')}</Button>
            </div>}
            {checks.length ? <div className="space-y-2">{checks.map((c) => { const ct = checkType(c.type); return (
              <div key={c.id} className="flex items-center gap-3 rounded-xl border border-line bg-card px-3.5 py-3">
                <Icon name={ct.icon} size={15} className="text-muted" />
                <div className="flex-1 min-w-0"><div className="flex items-center gap-2"><span className="text-[13px] text-ink font-medium truncate">{c.name}</span>{sharedBadge(c)}</div><div className="text-[11px] text-faint">{ct.label} · {c.warn_threshold != null ? t('pol.thresholdsShort', { warn: c.warn_threshold, err: c.err_threshold }) : ''}</div></div>
                <StatusPill status={c.latest?.status || 'passing'} size="sm" />
                {canChecks && <Button size="sm" variant="ghost" icon="edit" onClick={() => setEditCheck(c)}>{t('action.edit')}</Button>}
              </div>); })}</div>
              : <EmptyState icon="check" title={t('pol.noChecks')} msg={canChecks ? t('pol.noChecksMsg') : undefined} />}
          </div>
        )}
        {tab === 'tasks' && (
          <div className="space-y-3">
            {canTasks && <div className="flex flex-wrap items-center justify-end gap-2">
              <Combobox value="" onChange={(id) => includeExisting('task', id)} className="flex-1 min-w-[200px]" placeholder={t('attach.addExistingTask')}
                options={attachable(allTasksQ.data?.tasks).map((x) => ({ value: x.id, label: x.name }))} />
              <Button size="sm" variant="ghost" icon="plus" onClick={() => setEditTask('new')}>{t('pol.addTask')}</Button>
            </div>}
            {tasks.length ? <div className="space-y-2">{tasks.map((task) => (
              <div key={task.id} className="flex items-center gap-3 rounded-xl border border-line bg-card px-3.5 py-3">
                <Icon name="tasks" size={15} className="text-muted" />
                <div className="flex-1 min-w-0"><div className="flex items-center gap-2"><span className="text-[13px] text-ink font-medium truncate">{task.name}</span>{sharedBadge(task)}</div><div className="text-[11px] text-faint">{window.taskSchedule(task)}{task.timeout_sec && task.timeout_sec !== 600 ? ' · ' + t('jobs.timeoutValue', { duration: fmtDuration(task.timeout_sec) }) : ''}</div></div>
                <Toggle checked={task.enabled} onChange={() => (!task.enabled && awaitingReview(task) ? setReviewTask(task) : setConfirmToggleTask(task))} disabled={!canTasks} />
                {canTasks && <Button size="sm" variant="ghost" icon="edit" onClick={() => setEditTask(task)}>{t('action.edit')}</Button>}
              </div>))}</div>
              : <EmptyState icon="tasks" title={t('pol.noTasks')} msg={canTasks ? t('pol.noTasksMsg') : undefined} />}
          </div>
        )}
        {tab === 'assign' && (
          <div className="space-y-4">
            <div className="flex items-start gap-2.5 rounded-xl border border-brand/25 bg-brandsoft px-3.5 py-3"><Icon name="info" size={16} className="text-brandhi mt-0.5 shrink-0" /><div className="text-[12.5px] text-ink leading-relaxed">{t('pol.assignInfo')}</div></div>
            {can('policies.manage') && (
              <div className="flex flex-wrap items-center gap-2">
                <Combobox value={addScope} onChange={setAddScope} className="flex-1 min-w-[220px]" placeholder={t('pol.addAssignment')}
                  options={[
                    { value: 'global:', label: t('pol.globalOption'), group: t('pol.group.global') },
                    ...clients.map((c) => ({ value: 'client:' + c.id, label: t('pol.clientAllSites', { name: c.name }), group: t('pol.group.clients') })),
                    ...sites.map((s) => ({ value: 'site:' + s.id, label: s.name, group: t('pol.group.sites') })),
                    ...groups.map((g) => ({ value: 'group:' + g.id, label: groupLabel(g), group: t('pol.group.groups') })),
                    ...Object.values(devMap).map((d) => ({ value: 'agent:' + d.id, label: d.hostname, group: t('pol.group.agents') })),
                  ]} />
                <TargetSelects os={addOs} role={addRole} onOs={setAddOs} onRole={setAddRole} />
                <Button variant="primary" icon="plus" onClick={addAssignment} disabled={!addScope}>{t('pol.assign')}</Button>
              </div>
            )}
            <div className="space-y-2">
              {asg.map((a) => (
                <div key={a.id} className="flex items-center gap-3 rounded-xl border border-line bg-card px-3.5 py-2.5">
                  <span className={cx('inline-flex items-center gap-1.5 rounded-md border px-1.5 py-0.5 text-[10.5px] font-semibold uppercase', a.scope_type === 'agent' ? 'text-run bg-runsoft border-run/25' : a.scope_type === 'group' ? 'text-ok bg-oksoft border-ok/25' : a.scope_type === 'site' ? 'text-warn bg-warnsoft border-warn/25' : 'text-brandhi bg-brandsoft border-brand/25')}>{tEnum('pol.scope', a.scope_type)}</span>
                  <span className="flex-1 text-[13px] text-ink flex flex-wrap items-center gap-2">{scopeName(a) || a.scope_id}<TargetChips os={a.os} role={a.role} /></span>
                  {can('policies.manage') && <button onClick={() => removeAssignment(a.id)} aria-label={t('action.delete')} className="text-faint hover:text-bad p-1"><Icon name="trash" size={15} /></button>}
                </div>
              ))}
              {asg.length === 0 && <div className="text-center text-[12.5px] text-faint py-4">{t('pol.notAssigned')}</div>}
            </div>
          </div>
        )}
        {tab === 'exclusions' && (
          <div className="space-y-4">
            <div className="flex items-start gap-2.5 rounded-xl border border-brand/25 bg-brandsoft px-3.5 py-3"><Icon name="info" size={16} className="text-brandhi mt-0.5 shrink-0" /><div className="text-[12.5px] text-ink leading-relaxed">{t('pol.exclusionsInfo')}</div></div>
            {can('policies.manage') && (
              <div className="flex items-center gap-2">
                <Combobox value={addExcluded} onChange={setAddExcluded} className="flex-1" placeholder={t('pol.addExclusion')}
                  options={Object.values(devMap).filter((d) => !exclusions.some((e) => e.agent_id === d.id)).map((d) => ({ value: d.id, label: d.hostname, group: t('pol.group.agents') }))} />
                <Button variant="secondary" icon="close" onClick={exclude} disabled={!addExcluded}>{t('pol.exclude')}</Button>
              </div>
            )}
            <div className="space-y-2">
              {exclusions.map((e) => (
                <div key={e.agent_id} className="flex items-center gap-3 rounded-xl border border-line bg-card px-3.5 py-2.5">
                  <span className="flex-1 text-[13px] text-ink">{e.hostname || devMap[e.agent_id]?.hostname || e.agent_id}</span>
                  {can('policies.manage') && <button onClick={() => include(e.agent_id)} aria-label={t('pol.includeBack')} className="text-faint hover:text-ink p-1"><Icon name="close" size={15} /></button>}
                </div>
              ))}
              {exclusions.length === 0 && <div className="text-center text-[12.5px] text-faint py-4">{t('pol.noExclusions')}</div>}
            </div>
          </div>
        )}
      </div>
      {can('policies.manage') && (
        <div className="px-5 py-3.5 border-t border-line flex justify-end">
          <Button variant="danger" icon="trash" onClick={() => setConfirmDel(true)}>{t('pol.delete')}</Button>
        </div>
      )}
      <ConfirmDialog open={confirmDel} onClose={() => setConfirmDel(false)} onConfirm={del} danger title={t('pol.deleteTitle')} body={t('pol.deleteBody', { name: policy.name })} confirmLabel={t('pol.delete')} />
      <ConfirmDialog open={confirmOff} onClose={() => setConfirmOff(false)} onConfirm={deactivate} danger
        title={t('pol.deactivateTitle', { name: policy.name })} body={t('pol.deactivateBody')} confirmLabel={t('pol.deactivate')} />
      {activating && <PolicyActivation policy={policy} scopeName={scopeName} onClose={() => setActivating(false)} onActivated={(p) => onSaved?.(p)} />}
      <ReviewModal open={!!reviewTask} onClose={() => setReviewTask(null)} busy={reviewBusy}
        title={reviewTask && t('review.taskTitle', { name: reviewTask.name })} intro={t('review.taskIntro')} confirmLabel={t('review.approve')}
        onConfirm={async () => { setReviewBusy(true); try { await toggleTask(reviewTask); setReviewTask(null); } finally { setReviewBusy(false); } }}>
        {reviewTask && <TaskReview task={reviewTask} target={policy.name} scriptName={(scriptsQ.data?.scripts || []).find((x) => x.id === reviewTask.script_id)?.name} />}
      </ReviewModal>
      {editCheck && <CheckEditor check={editCheck === 'new' ? null : editCheck} onClose={() => setEditCheck(null)}
        devMap={devMap} policies={policiesQ.data?.policies || []} defaultPolicyId={policy.id} />}
      {editTask && <TaskEditor task={editTask === 'new' ? null : editTask} onClose={() => setEditTask(null)}
        devMap={devMap} policies={policiesQ.data?.policies || []} scripts={scriptsQ.data?.scripts || []} defaultPolicyId={policy.id} />}
      <ConfirmDialog open={!!confirmToggleTask} onClose={() => setConfirmToggleTask(null)} onConfirm={() => toggleTask(confirmToggleTask)}
        title={confirmToggleTask?.enabled ? t('tasks.disableTitle') : t('tasks.enableTitle')}
        confirmLabel={confirmToggleTask?.enabled ? t('action.disable') : t('action.enable')} danger={!!confirmToggleTask?.enabled}
        body={confirmToggleTask && (confirmToggleTask.enabled
          ? t('pol.taskDisableBody', { name: confirmToggleTask.name })
          : t('pol.taskEnableBody', { name: confirmToggleTask.name }))} />
      <Modal open={!!editing} onClose={() => { if (!savingEdit) setEditing(null); }} width="max-w-md">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-1">{t('pol.editTitle')}</div>
          <div className="text-[12px] text-muted mb-4">{t('pol.editHint')}</div>
          <div className="space-y-3">
            <Field label={t('checks.name')}>
              <Input value={editing?.name || ''} autoFocus onChange={(e) => setEditing((s) => ({ ...s, name: e.target.value }))}
                onKeyDown={(e) => { if (e.key === 'Enter') saveEdit(); }} />
            </Field>
            <Field label={t('common.description')} hint={t('pol.editDescHint')}>
              <Input value={editing?.description || ''} placeholder={t('pol.descPlaceholder')}
                onChange={(e) => setEditing((s) => ({ ...s, description: e.target.value }))}
                onKeyDown={(e) => { if (e.key === 'Enter') saveEdit(); }} />
            </Field>
          </div>
          <div className="flex justify-end gap-2 mt-5">
            <Button variant="ghost" onClick={() => setEditing(null)} disabled={savingEdit}>{t('action.cancel')}</Button>
            <Button variant="primary" loading={savingEdit} disabled={!editing?.name.trim()} onClick={saveEdit}>{t('pol.saveChanges')}</Button>
          </div>
        </div>
      </Modal>
    </Drawer>
  );
}

/* ============================ CLIENTS & SITES ============================= */
function ClientsScreen() {
  const { can } = useAuth();
  const toast = useToast();
  const clientsQ = useQuery(['clients'], () => api.listClients(), { invalidateOn: ['org'] });
  const sitesQ = useQuery(['sites'], () => api.listSites(), { invalidateOn: ['org'] });
  // Poll so newly-enrolled devices (a server-side event, not a UI mutation) show
  // up without a manual page refresh.
  const devicesQ = useQuery(['cl-dev'], () => can('devices.view') ? api.listDevices() : Promise.resolve({ devices: [] }), { invalidateOn: ['devices'], poll: can('devices.view') ? 8000 : 0 });
  const groupsQ = useQuery(['groups'], () => api.listGroups(), { invalidateOn: ['groups'], poll: 12000 });
  const groups = groupsQ.data?.groups || [];
  const [sel, setSel] = useState(null); // site id
  const [selDept, setSelDept] = useState(null); // department id within the selected site
  const [creatingClient, setCreatingClient] = useState(false);
  const [name, setName] = useState('');
  const [q, setQ] = useState('');

  const clients = clientsQ.data?.clients || [], sites = sitesQ.data?.sites || [], devices = devicesQ.data?.devices || [];
  const siteCount = (siteId) => devices.filter((d) => d.site_id === siteId).length;
  const clientCount = (cid) => devices.filter((d) => sites.find((s) => s.id === d.site_id && s.client_id === cid)).length;
  const selSite = sites.find((s) => s.id === sel);

  const ql = q.trim().toLowerCase();
  const devMatch = (d) => !ql || (d.hostname || '').toLowerCase().includes(ql) || (d.description || '').toLowerCase().includes(ql);
  const siteMatch = (s) => !ql || s.name.toLowerCase().includes(ql) || devices.some((d) => d.site_id === s.id && devMatch(d));
  const sitesFor = (c) => {
    const all = sites.filter((s) => s.client_id === c.id);
    return !ql || c.name.toLowerCase().includes(ql) ? all : all.filter(siteMatch);
  };
  const visibleClients = clients.filter((c) => !ql || c.name.toLowerCase().includes(ql) || sitesFor(c).length > 0);
  // Devices shown in the selected site: all of them, unless the query only matched
  // a device (then narrow to the matching ones); a client/site name hit shows all.
  const selClient = selSite && clients.find((c) => c.id === selSite.client_id);
  const nameHit = !!ql && ((selSite && selSite.name.toLowerCase().includes(ql)) || (selClient && selClient.name.toLowerCase().includes(ql)));
  const selDevices = devices.filter((d) => d.site_id === sel && (!ql || nameHit || devMatch(d)));
  // When searching by device, auto-focus the match: keep the current site if it
  // already has a match, otherwise jump to the first matching device's site/dept.
  useEffect(() => {
    if (!ql) return;
    if (sel && devices.some((d) => d.site_id === sel && devMatch(d))) return;
    const hit = devices.find((d) => d.site_id && devMatch(d));
    if (hit) { setSel(hit.site_id); setSelDept(hit.group_id || null); }
  }, [ql]);

  const addClient = async () => { await api.createClient(name); setName(''); setCreatingClient(false); toast.success(t('clients.created')); };

  return (
      <Page wide>
        <PageHeader title={t('title.clients')} subtitle={t('clients.subtitle')}
        actions={can('clients.manage') && <Button variant="primary" icon="plus" onClick={() => setCreatingClient(true)}>{t('clients.new')}</Button>} />
      <RemoteApprovalProposalsPanel />
      <div className="grid lg:grid-cols-[360px_1fr] gap-5">
        <div className="space-y-3">
          <div className="relative">
            <Icon name="search" size={14} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint" />
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('clients.search')} className="pl-9 h-9" />
          </div>
          {visibleClients.map((c) => <ClientNode key={c.id} client={c} sites={sitesFor(c)} groups={groups} devices={devices} sel={sel} setSel={setSel} selDept={selDept} setSelDept={setSelDept} siteCount={siteCount} clientCount={clientCount} />)}
          {visibleClients.length === 0 && <Card><EmptyState icon="building" title={ql ? t('clients.noMatches') : t('clients.none')} /></Card>}
        </div>
        <div>{selSite ? <SiteDetail site={selSite} client={selClient} devices={selDevices} siteDeviceTotal={window.DeviceBulk.siteDeviceCount(devices, sel)} clients={clients} sites={sites} query={ql} focusDept={selDept} /> : <Card className="h-full"><EmptyState icon="pin" title={t('clients.selectSite')} msg={t('clients.selectSiteMsg')} /></Card>}</div>
      </div>
      <Modal open={creatingClient} onClose={() => setCreatingClient(false)} width="max-w-md"><div className="p-5"><div className="text-[15px] font-semibold text-ink mb-4">{t('clients.new')}</div><Field label={t('clients.name')}><Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('clients.namePlaceholder')} autoFocus /></Field><div className="flex justify-end gap-2 mt-5"><Button variant="ghost" onClick={() => setCreatingClient(false)}>{t('action.cancel')}</Button><Button variant="primary" onClick={addClient} disabled={!name}>{t('action.create')}</Button></div></div></Modal>
    </Page>
  );
}

function approvalPolicyLabel(scopeType, required) {
  if (required === true) return t('approval.required');
  if (required === false) return t('approval.notRequired');
  return scopeType === 'client' ? t('approval.offDefault') : t('approval.inherit');
}

function ApprovalRequiredIcon({ size = 14, source }) {
  const tip = t('approval.badgeRequired') + (source ? ' (' + tEnum('approval.source', source) + ')' : '');
  return (
    <span
      role="img"
      title={tip}
      aria-label={tip}
      data-approval-required-icon=""
      className="inline-flex items-center justify-center rounded-sm bg-warnsoft text-warn p-0.5 shrink-0 cursor-help"
    >
      <Icon name="consentAsk" size={size} />
    </span>
  );
}

function RemoteApprovalProposalsPanel() {
  const { can } = useAuth();
  const q = useQuery(
    ['remote-approval-proposals'],
    () => (api.listRemoteApprovalProposals ? api.listRemoteApprovalProposals('awaiting_approval').catch(() => ({ proposals: [] })) : Promise.resolve({ proposals: [] })),
    { invalidateOn: ['remote-approval-proposals', 'org', 'groups', 'devices'], poll: 15000 },
  );
  const [reviewId, setReviewId] = useState(null);
  const pending = (q.data?.proposals || []).filter((p) => p.status === 'awaiting_approval');
  const review = reviewId ? pending.find((p) => p.id === reviewId) || null : null;
  if (!pending.length) return null;
  const targetLabel = (p) => {
    if (p.scope_type === 'agent') {
      return window.DeviceBulk ? window.DeviceBulk.countLabel((p.agent_ids || []).length) : String((p.agent_ids || []).length);
    }
    const kind = t('approval.scope.' + p.scope_type);
    return kind + ': ' + (p.target_name || p.target_id || '');
  };
  return (
    <Card className="mb-4 border-warn/40" data-remote-approval-proposals="">
      <div className="px-4 py-2.5 border-b border-line flex items-center gap-2 flex-wrap">
        <Icon name="consentAsk" size={15} className="text-warn" />
        <span className="text-[13px] font-semibold text-ink">{t('approval.proposals.title')}</span>
        <span className="text-[12px] text-muted">{t('approval.proposals.hint')}</span>
      </div>
      <div className="divide-y divide-line">
        {pending.map((p) => (
          <div key={p.id} className="flex items-center gap-3 px-4 py-2.5">
            <Icon name="consentAsk" size={15} className={p.required === true ? 'text-brandhi shrink-0' : 'text-warn shrink-0'} />
            <div className="flex-1 min-w-0">
              <div className="text-[13px] text-ink truncate">
                {targetLabel(p)} → <span className="font-medium">{approvalPolicyLabel(p.scope_type, p.required)}</span>
              </div>
              <div className="text-[11.5px] text-faint truncate">
                {(window.DeviceBulk ? window.DeviceBulk.proposer(p.proposed_by) : p.proposed_by)} · {timeAgo(p.created_at)}{p.reason ? ' · ' + p.reason : ''}
              </div>
            </div>
            <Button size="sm" onClick={() => setReviewId(p.id)}>{t('action.review')}</Button>
          </div>
        ))}
      </div>
      <RemoteApprovalProposalReview proposal={review} onClose={() => setReviewId(null)} canDecide={can('devices.remote.approval')} />
    </Card>
  );
}

function RemoteApprovalProposalReview({ proposal, onClose, canDecide }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  if (!proposal) return null;
  const effectiveProposed = proposal.required === true || (proposal.required == null && !!proposal.ancestor_required);
  const weakens = !effectiveProposed;
  const targetTitle = proposal.scope_type === 'agent'
    ? (window.DeviceBulk ? window.DeviceBulk.countLabel((proposal.agent_ids || []).length) : String((proposal.agent_ids || []).length))
    : (t('approval.scope.' + proposal.scope_type) + ': ' + (proposal.target_name || proposal.target_id || ''));
  const agentRows = proposal.agents && proposal.agents.length
    ? proposal.agents
    : (proposal.agent_ids || []).map((id, i) => ({
      id,
      hostname: (proposal.agent_names && proposal.agent_names[i]) || id,
      site_name: '',
      effective_remote_approval: false,
      missing: false,
    }));
  const decide = async (approve) => {
    setBusy(true);
    try {
      if (approve) {
        await api.approveRemoteApprovalProposal(proposal.id);
        toast.success(t('approval.proposals.approved'));
      } else {
        await api.rejectRemoteApprovalProposal(proposal.id);
        toast.info(t('approval.proposals.rejected'));
      }
      window.dataBus.emit('remote-approval-proposals');
      window.dataBus.emit('org');
      window.dataBus.emit('groups');
      window.dataBus.emit('devices');
      onClose();
    } catch (e) {
      toast.error(t('common.failed'), e.message);
      window.dataBus.emit('remote-approval-proposals');
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open={!!proposal} onClose={onClose} width="max-w-lg">
      <div className="p-5 space-y-4">
        <div className="flex items-start gap-3">
          <div className={cx('h-9 w-9 rounded-xl flex items-center justify-center shrink-0', weakens ? 'bg-warnsoft text-warn' : 'bg-brandsoft text-brandhi')}><Icon name="consentAsk" size={18} /></div>
          <div className="min-w-0">
            <div className="text-[15px] font-semibold text-ink">{t('approval.label')} · {targetTitle}</div>
            <div className="text-[12.5px] text-muted">{(window.DeviceBulk ? window.DeviceBulk.proposer(proposal.proposed_by) : proposal.proposed_by)} · {timeAgo(proposal.created_at)}</div>
          </div>
        </div>
        {proposal.reason && (
          <div className="rounded-lg border border-line bg-raised px-3 py-2 space-y-0.5">
            <div className="text-[11px] font-medium text-faint">{t('approval.proposals.reasonLabel')}</div>
            <div className="text-[12.5px] text-ink">{proposal.reason}</div>
          </div>
        )}
        <div className="rounded-lg border border-line bg-raised px-3 py-2.5 text-[12.5px] space-y-1">
          {proposal.scope_type !== 'agent' && (
            <div className="text-muted">{t('approval.proposals.current')}: <span className="text-ink font-medium">{approvalPolicyLabel(proposal.scope_type, proposal.current_required)}</span></div>
          )}
          <div className="text-muted">{t('approval.proposals.proposed')}: <span className="text-ink font-semibold">{approvalPolicyLabel(proposal.scope_type, proposal.required)}</span></div>
          {proposal.scope_type !== 'agent' && typeof proposal.affected_devices === 'number' && (
            <div className="text-muted">{t('approval.proposals.affected', { n: proposal.affected_devices })}</div>
          )}
        </div>
        {proposal.scope_type === 'agent' && agentRows.length > 0 && (
          <div className="rounded-xl border border-line max-h-48 overflow-y-auto scroll-area divide-y divide-line">
            {agentRows.map((a) => (
              <div key={a.id} className="flex items-center gap-2 px-3 py-1.5 text-[12.5px]">
                <div className="min-w-0 flex-1">
                  <div className="text-ink truncate">{a.hostname || a.id}</div>
                  {a.site_name && <div className="text-[11px] text-faint truncate">{a.site_name}</div>}
                </div>
                {a.missing
                  ? <span className="text-[10.5px] px-1.5 py-0.5 rounded-sm bg-badsoft text-bad font-medium shrink-0">{t('approval.proposals.deviceMissing')}</span>
                  : (a.effective_remote_approval
                    ? <ApprovalRequiredIcon size={14} />
                    : <span className="text-[10.5px] px-1.5 py-0.5 rounded-sm bg-raised text-muted shrink-0">{t('approval.offDefault')}</span>)}
              </div>
            ))}
          </div>
        )}
        {weakens ? (
          <div className="flex items-start gap-2 rounded-xl border border-warn/25 bg-warnsoft px-3 py-2.5 text-[12px] text-ink">
            <Icon name="info" size={14} className="mt-0.5 shrink-0 text-warn" />
            <span>{t('approval.proposals.weakenWarn')}</span>
          </div>
        ) : (
          <div className="flex items-start gap-2 rounded-xl border border-brand/25 bg-brandsoft px-3 py-2.5 text-[12px] text-ink">
            <Icon name="info" size={14} className="mt-0.5 shrink-0 text-brandhi" />
            <span>{t('approval.proposals.enableWarn')}</span>
          </div>
        )}
        {!weakens && proposal.lower_level_off > 0 && (
          <div className="flex items-start gap-2 rounded-xl border border-warn/25 bg-warnsoft px-3 py-2.5 text-[12px] text-ink">
            <Icon name="info" size={14} className="mt-0.5 shrink-0 text-warn" />
            <span>{t('approval.proposals.lowerOffNote', { n: proposal.lower_level_off })}</span>
          </div>
        )}
        {!canDecide && <div className="text-[12.5px] text-warn">{t('devices.review.needsPerm', { perm: 'devices.remote.approval' })}</div>}
        <div className="flex items-center justify-end gap-2">
          <Button variant="ghost" onClick={onClose} disabled={busy}>{t('action.close')}</Button>
          {canDecide && <Button variant="ghost" onClick={() => decide(false)} disabled={busy}>{t('action.reject')}</Button>}
          {canDecide && <Button variant="primary" loading={busy} onClick={() => decide(true)}>{t('approval.proposals.approveBtn')}</Button>}
        </div>
      </div>
    </Modal>
  );
}

window.RemoteApprovalProposalsPanel = RemoteApprovalProposalsPanel;

function RemoteApprovalSelect({ scopeType, scopeId, value, inheritedEffective, canEdit, compact, onUpdated }) {
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const encoded = value === true ? 'true' : value === false ? 'false' : '';
  const effective = value === null || value === undefined ? !!inheritedEffective : !!value;
  const save = async (next) => {
    const required = next === 'true' ? true : next === 'false' ? false : null;
    setBusy(true);
    try {
      const r = await api.setRemoteApproval(scopeType, scopeId, required);
      window.dataBus.emit('org');
      window.dataBus.emit('groups');
      window.dataBus.emit('devices');
      if (onUpdated) onUpdated();
      toast.success(t('approval.saved'), r?.lower_level_off > 0 ? t('approval.proposals.lowerOffNote', { n: r.lower_level_off }) : undefined);
    } catch (e) {
      toast.error(t('common.failed'), e.message);
    } finally {
      setBusy(false);
    }
  };
  if (!canEdit) {
    if (compact) {
      return effective ? <ApprovalRequiredIcon size={14} /> : null;
    }
    return <span className="text-ink">{effective ? t('approval.required') : t('approval.offDefault')}</span>;
  }
  const inheritedLabel = inheritedEffective ? t('approval.inheritRequired') : t('approval.inheritOff');
  return (
    <Select aria-label={t('approval.label')} value={encoded} disabled={busy} onChange={(e) => save(e.target.value)} className={cx('w-auto', compact ? 'h-7 text-[11px] py-0' : '')}>
      {scopeType === 'client' ? (
        <>
          <option value="">{t('approval.offDefault')}</option>
          <option value="true">{t('approval.required')}</option>
        </>
      ) : (
        <>
          <option value="">{inheritedLabel}</option>
          <option value="true">{t('approval.required')}</option>
          <option value="false">{t('approval.notRequired')}</option>
        </>
      )}
    </Select>
  );
}

function ClientNode({ client, sites, groups, devices, sel, setSel, selDept, setSelDept, siteCount, clientCount }) {
  const { can } = useAuth();
  const toast = useToast();
  const [open, setOpen] = useState(true);
  const [routing, setRouting] = useState(false);
  const [approvalOpen, setApprovalOpen] = useState(false);
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState('');
  const [renaming, setRenaming] = useState(false);
  const [rename, setRename] = useState(client.name);
  const [confirmDel, setConfirmDel] = useState(false);
  const addSite = async () => { await api.createSite(client.id, name); setName(''); setAdding(false); toast.success(t('clients.siteCreated')); };
  const saveRename = async () => { const n = rename.trim(); if (!n || n === client.name) { setRenaming(false); return; } try { await api.updateClient(client.id, n); window.dataBus.emit('org'); toast.success(t('clients.renamed')); setRenaming(false); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const delClient = async () => { try { await api.deleteClient(client.id); window.dataBus.emit('org'); window.dataBus.emit('devices'); window.dataBus.emit('groups'); toast.info(t('clients.deleted')); } catch (e) { toast.error(t('common.failed'), e.message); } };
  return (
    <Card className="overflow-hidden">
      <Modal open={routing} onClose={() => setRouting(false)} width="max-w-xl"><div className="p-5 space-y-4"><div className="flex items-center justify-between"><h2 className="font-semibold">{t('routing.title')} · {client.name}</h2><Button variant="ghost" onClick={() => setRouting(false)}>{t('action.close')}</Button></div>{routing && <window.NotificationRoutingPanel key={'client:' + client.id} scopeType="client" scopeId={client.id} />}</div></Modal>
      <Modal open={approvalOpen} onClose={() => setApprovalOpen(false)} width="max-w-md"><div className="p-5 space-y-4"><div className="flex items-center justify-between"><h2 className="font-semibold">{t('approval.label')} · {client.name}</h2><Button variant="ghost" onClick={() => setApprovalOpen(false)}>{t('action.close')}</Button></div><p className="text-[12.5px] text-muted">{t('approval.clientHint')}</p><Field label={t('approval.label')}><RemoteApprovalSelect scopeType="client" scopeId={client.id} value={client.remote_approval_required} inheritedEffective={false} canEdit={can('devices.remote.approval')} onUpdated={() => setApprovalOpen(false)} /></Field></div></Modal>
      <div className="flex items-center gap-2 px-3.5 py-3">
        <button onClick={() => setOpen((o) => !o)} className="text-faint hover:text-ink"><Icon name={open ? 'chevdown' : 'chevright'} size={15} /></button>
        <Icon name="building" size={16} className="text-muted" />
        <div className="flex-1 min-w-0">
          {renaming
            ? <div className="flex items-center gap-1.5"><Input value={rename} onChange={(e) => setRename(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') saveRename(); if (e.key === 'Escape') setRenaming(false); }} className="h-7" autoFocus /><Button size="sm" variant="primary" onClick={saveRename}>{t('action.save')}</Button><Button size="sm" variant="ghost" onClick={() => setRenaming(false)}>{t('action.cancel')}</Button></div>
            : <div className="flex items-center gap-2 min-w-0"><span className="text-[13.5px] font-semibold text-ink truncate">{client.name}</span>{client.remote_approval_required === true && <ApprovalRequiredIcon size={14} />}</div>}
        </div>
        {!renaming && <span className="text-[11px] text-faint">{t('clients.devices', { n: clientCount(client.id) })}</span>}
        {(can('clients.manage') || can('devices.remote.approval')) && !renaming && (
          <Dropdown align="right" width="w-60" trigger={<button data-routing-actions={'client:' + client.id} className="text-faint hover:text-ink p-1 rounded-lg hover:bg-elevated"><Icon name="dots" size={16} fill /></button>}>
            {can('devices.remote.approval') && <MenuItem icon="consentAsk" onClick={() => setApprovalOpen(true)}>{t('approval.label')}</MenuItem>}
            {can('clients.manage') && can('alerts.manage') && <MenuItem icon="mail" onClick={() => setRouting(true)}>{t('routing.title')}</MenuItem>}
            {can('clients.manage') && <MenuItem icon="edit" onClick={() => { setRename(client.name); setRenaming(true); }}>{t('clients.rename')}</MenuItem>}
            {can('clients.manage') && <div className="my-1 border-t border-line" />}
            {can('clients.manage') && <MenuItem icon="trash" onClick={() => setConfirmDel(true)}>{t('clients.delete')}</MenuItem>}
          </Dropdown>
        )}
      </div>
      {open && (
        <div className="border-t border-line">
          {sites.map((s) => {
            const siteDepts = (groups || []).filter((g) => g.site_id === s.id);
            return (
              <div key={s.id} className="border-b border-line last:border-0">
                <button onClick={() => { setSel(s.id); setSelDept && setSelDept(null); }} className={cx('w-full flex items-center gap-2.5 pl-10 pr-3.5 py-2.5 transition text-left', sel === s.id && !selDept ? 'bg-brandsoft' : 'hover:bg-elevated/40')}>
                  <Icon name="pin" size={13} className={sel === s.id && !selDept ? 'text-brandhi' : 'text-faint'} />
                  <span className={cx('flex-1 text-[12.5px]', sel === s.id && !selDept ? 'text-ink font-medium' : 'text-muted')}>{s.name}</span>
                  <span className="text-[11px] text-faint tabular">{siteCount(s.id)}</span>
                </button>
                {siteDepts.map((g) => {
                  const active = sel === s.id && selDept === g.id;
                  return (
                    <button key={g.id} onClick={() => { setSel(s.id); setSelDept && setSelDept(g.id); }} className={cx('w-full flex items-center gap-2 pl-[3.4rem] pr-3.5 py-1.5 transition text-left', active ? 'bg-brandsoft' : 'hover:bg-elevated/30')}>
                      <Icon name="building" size={11} className={active ? 'text-brandhi' : 'text-faint/70'} />
                      <span className={cx('flex-1 text-[11.5px] truncate', active ? 'text-ink font-medium' : 'text-faint')}>{g.name}</span>
                      <span className="text-[10.5px] text-faint/70 tabular">{(devices || []).filter((d) => d.group_id === g.id).length}</span>
                    </button>
                  );
                })}
              </div>
            );
          })}
          {can('clients.manage') && (adding ? (
            <div className="flex items-center gap-2 pl-10 pr-3 py-2"><Input value={name} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') addSite(); if (e.key === 'Escape') { setAdding(false); setName(''); } }} onBlur={() => { setAdding(false); setName(''); }} placeholder={t('clients.siteName')} className="h-8" autoFocus /><Button size="sm" variant="primary" onMouseDown={(e) => e.preventDefault()} onClick={addSite} disabled={!name}>{t('action.add')}</Button></div>
          ) : <button onClick={() => setAdding(true)} className="w-full flex items-center gap-2 pl-10 pr-3.5 py-2 text-[12px] text-faint hover:text-muted transition"><Icon name="plus" size={13} />{t('clients.addSite')}</button>)}
        </div>
      )}
      <ConfirmDialog open={confirmDel} onClose={() => setConfirmDel(false)} onConfirm={delClient} danger title={t('clients.deleteTitle')} body={t('clients.deleteBody', { name: client.name })} confirmLabel={t('clients.delete')} />
    </Card>
  );
}

// Cross-platform install commands for an enrollment token. Linux & macOS share
// the bash install.sh (it auto-detects via uname); Windows uses install.ps1.
function shellQuote(value) {
  return "'" + String(value).replace(/'/g, "'\"'\"'") + "'";
}
function EnrollCommands({ token, site }) {
  const [os, setOs] = useState('linux');
  // Which remote-desktop bundle a Mac installs. Signed keeps privacy grants
  // across updates; ad-hoc depends on no certificate but asks again after each
  // one. Signed is the installer's own default, so it adds nothing to the
  // command — only the opt-out is spelled out.
  const [macBundle, setMacBundle] = useState('signed');
  const configQ = useQuery(['config'], () => api.getConfig(), {});
  // Enrollment, updates, and the agent-side relay live on the agents origin in
  // split ingress, not on the console origin serving this screen.
  if (configQ.loading) return <div className="text-[12px] text-faint py-2">{t('enroll.loadingUrl')}</div>;
  const base = configQ.data?.server?.base_url;
  if (!base) return <div className="text-[12px] text-bad py-2">{t('enroll.urlFailed')}</div>;
  const agentsBase = base.replace(/\/$/, '');
  // The installers refuse an HTTPS install without an update key to pin, so a
  // command without one fails on every endpoint it is pasted into. The server
  // publishes its keys (RMM_UPDATE_PUBLIC_KEY); a rotation carries two.
  const keyList = (configQ.data?.server?.update_public_keys || []).join(',');
  const missingKey = /^https:\/\//i.test(agentsBase) && !keyList;
  const keyArg = keyList ? ` \\\n  --update-public-key ${shellQuote(keyList)}` : '';
  const winKeyArg = keyList ? ` -UpdatePublicKey '${keyList}'` : '';
  // The manifest's P-256 key (RMM_MANIFEST_PUBLIC_KEY): with it, a stock macOS
  // (LibreSSL) or OpenSSL 1.1 can check the download, since only OpenSSL 3
  // checks Ed25519. Windows checks Ed25519 itself and needs none. Only next to
  // an update key, which the agent pins for every later update either way.
  const manifestList = (configQ.data?.server?.manifest_public_keys || []).join(',');
  const manifestArg = keyList && manifestList ? ` \\\n  --manifest-public-key ${shellQuote(manifestList)}` : '';
  const siteArg = site ? ` \\\n  --site ${shellQuote(site.name)}` : '';
  // A managed service whose Macs all take the signed bundle does not offer the
  // ad-hoc one (RMM_MACOS_ADHOC_BUNDLE=false); an older server says nothing,
  // and the choice stays.
  const adhocOffered = configQ.data?.server?.macos_adhoc_bundle !== false;
  const bundleArg = os === 'macos' && adhocOffered && macBundle === 'adhoc' ? ' \\\n  --macos-bundle adhoc' : '';
  const nixCmd = `curl -fsSL ${agentsBase}/install.sh | sudo bash -s -- \\\n  --server ${agentsBase} \\\n  --token ${token}${keyArg}${manifestArg}${siteArg}${bundleArg}`;
  const winCmd = `${t('enroll.psComment')}\n& ([scriptblock]::Create((iwr -useb ${agentsBase}/install.ps1))) -Server ${agentsBase} -Token ${token}${winKeyArg}`;
  const isWin = os === 'windows';
  const cmd = isWin ? winCmd : nixCmd;
  const OSES = [{ v: 'linux', l: 'Linux' }, { v: 'macos', l: 'macOS' }, { v: 'windows', l: 'Windows' }];
  return (
    <div>
      <div className="flex items-center justify-between mb-2 gap-2">
        <div className="inline-flex rounded-lg border border-line bg-raised p-0.5">
          {OSES.map((o) => (
            <button key={o.v} onClick={() => setOs(o.v)}
              className={cx('px-3 h-7 rounded-md text-[12px] font-medium transition-colors', os === o.v ? 'bg-card text-ink shadow-xs' : 'text-faint hover:text-muted')}>{o.l}</button>
          ))}
        </div>
        <CopyButton value={cmd} label={t('enroll.copyCommand')} size="sm" variant="ghost" />
      </div>
      {/* Wrapped: the Windows one-liner carries the server URL and the token on a
          single line and ran off the right edge, so it had to be scrolled to be
          read — and this is a command people run as Administrator. */}
      <CodeBlock code={cmd} shell={isWin ? 'powershell' : 'bash'} label={t('enroll.installAgent')} showCopy={false} maxHeight={180} wrap />
      {missingKey && (
        <div className="text-[11.5px] text-bad mt-2">{t('enroll.missingKey')}</div>
      )}
      {isWin && <div className="text-[11.5px] text-faint mt-2">{t('enroll.runElevated')}</div>}
      {os === 'macos' && <div className="text-[11.5px] text-faint mt-2">{t('enroll.macSame')}</div>}
      {os === 'macos' && adhocOffered && (
        <div className="mt-3">
          <div className="text-[11.5px] text-muted mb-1.5">{t('enroll.bundle')}</div>
          <div className="inline-flex rounded-lg border border-line bg-raised p-0.5">
            {[{ v: 'signed', l: t('enroll.signed') }, { v: 'adhoc', l: t('enroll.adhoc') }].map((o) => (
              <button key={o.v} onClick={() => setMacBundle(o.v)}
                className={cx('px-3 h-7 rounded-md text-[12px] font-medium transition-colors', macBundle === o.v ? 'bg-card text-ink shadow-xs' : 'text-faint hover:text-muted')}>{o.l}</button>
            ))}
          </div>
          <div className="text-[11.5px] text-faint mt-1.5">
            {macBundle === 'signed' ? t('enroll.signedHint') : t('enroll.adhocHint')}
            {' '}{t('enroll.choiceStays')}
          </div>
        </div>
      )}
    </div>
  );
}

// The install tokens that can still enrol a computer into this site. A mass
// deployment's token stays usable for weeks, so it has to be findable and
// revocable; the token itself cannot be shown again (only its hash is kept).
function SiteEnrollTokens({ site, depts }) {
  const toast = useToast();
  const q = useQuery(['enroll-tokens', site.id], () => api.listEnrollTokens(site.id), { invalidateOn: ['enroll-tokens'] });
  const [confirm, setConfirm] = useState(null);
  const tokens = q.data || [];
  if (!tokens.length) return null;
  const deptName = (id) => depts.find((g) => g.id === id)?.name;
  const revoke = async () => {
    const tok = confirm; if (!tok) return;
    try { await api.revokeEnrollToken(tok.id); toast.info(t('site.tokenRevoked'), tok.description); window.dataBus.emit('enroll-tokens'); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  return (
    <div className="mt-3">
      <div className="text-[11.5px] font-semibold text-muted mb-1.5">{t('site.activeTokens')}</div>
      <div className="space-y-1.5">
        {tokens.map((tok) => (
          <div key={tok.id} className="flex items-center gap-2.5 rounded-lg border border-line bg-card px-3 py-2">
            <Icon name="key" size={13} className="text-faint shrink-0" />
            <div className="min-w-0 flex-1">
              <div className="text-[12.5px] text-ink truncate">
                {tok.description || t('site.tokenUnnamed')}
                {tok.group_id && deptName(tok.group_id) ? <span className="text-faint"> · {deptName(tok.group_id)}</span> : null}
              </div>
              <div className="text-[11.5px] text-faint tabular">
                {t('site.tokenUsage', { used: tok.uses_total - tok.uses_left, total: tok.uses_total })}
                {' · '}{t('site.tokenExpires', { date: fmtTime(tok.expires_at) })}
                {tok.created_by_name ? <>{' · '}{t('site.tokenBy', { who: tok.created_by_name })}</> : null}
              </div>
            </div>
            <Button size="sm" variant="ghost" icon="trash" onClick={() => setConfirm(tok)}>{t('tok.revoke')}</Button>
          </div>
        ))}
      </div>
      <ConfirmDialog open={!!confirm} onClose={() => setConfirm(null)} onConfirm={revoke} danger title={t('site.revokeTitle')}
        body={t('site.revokeBody', { name: (confirm && confirm.description) || t('site.tokenUnnamed') })} confirmLabel={t('tok.revoke')} />
    </div>
  );
}

// siteDeviceTotal counts every device in the site; `devices` is narrowed by the
// search box and must not decide whether the site can be deleted.
function SiteDetail({ site, client, devices, siteDeviceTotal, clients, sites, query, focusDept }) {
  const { can } = useAuth();
  const toast = useToast();
  const [enrollToken, setEnrollToken] = useState(null);
  const [routing, setRouting] = useState(false);
  const [siteApprovalOpen, setSiteApprovalOpen] = useState(false);
  const [deptApprovalId, setDeptApprovalId] = useState(null);
  const [busy, setBusy] = useState(false);
  const groupsQ = useQuery(['groups'], () => api.listGroups(), { invalidateOn: ['groups'] });
  const depts = (groupsQ.data?.groups || []).filter((g) => g.site_id === site.id);
  const deptCount = (gid) => devices.filter((d) => d.group_id === gid).length;
  const [renaming, setRenaming] = useState(false);
  const [rename, setRename] = useState(site.name);
  const [creatingDept, setCreatingDept] = useState(false);
  const [newDept, setNewDept] = useState('');
  const [confirmDelSite, setConfirmDelSite] = useState(false);
  const [confirmDelDept, setConfirmDelDept] = useState(null);
  const [renamingDept, setRenamingDept] = useState(null); // { id, value } while renaming
  const [enrollDept, setEnrollDept] = useState('');       // department the token binds to, '' = the site
  // One computer (one use, 24 hours) or a mass deployment (many uses, for days).
  // The token carries both bounds, so they are chosen before it is minted.
  const [enrollMode, setEnrollMode] = useState('one');
  const [enrollUses, setEnrollUses] = useState('100');
  const [enrollDays, setEnrollDays] = useState('30');
  const [enrollMinted, setEnrollMinted] = useState(null); // the minted token's record: its bounds
  const [selected, setSelected] = useState(null); // device id -> open the full detail drawer (same as the Devices tab)
  useEffect(() => { setRenaming(false); setRename(site.name); setCreatingDept(false); setNewDept(''); setRenamingDept(null); setEnrollDept(''); setSiteApprovalOpen(false); setDeptApprovalId(null); setBulkApprovalOpen(false); }, [site.id]);
  // Clear a generated enrollment command when the selected site/department changes.
  useEffect(() => { setEnrollToken(null); setEnrollMinted(null); }, [site.id, focusDept]);
  // Move / delete of this site's devices, one or many: tick them, and the two
  // buttons appear. The checkboxes replace the per-device menu that did the
  // same for a single device.
  const canMoveDevices = can('clients.manage');
  const canDeleteDevices = can('devices.delete');
  const canRemoteApproval = can('devices.remote.approval');
  const canBulk = canMoveDevices || canDeleteDevices || canRemoteApproval;
  const [picked, setPicked] = useState([]);
  const [bulkMoveOpen, setBulkMoveOpen] = useState(false);
  const [bulkDeleteOpen, setBulkDeleteOpen] = useState(false);
  const [bulkApprovalOpen, setBulkApprovalOpen] = useState(false);
  const [bulkApprovalChoice, setBulkApprovalChoice] = useState('true');
  const [bulkApprovalBusy, setBulkApprovalBusy] = useState(false);
  useEffect(() => { setPicked([]); }, [site.id]);
  const deptIds = new Set(depts.map((g) => g.id));
  const filtering = !!query;
  const unassigned = devices.filter((d) => !d.group_id || !deptIds.has(d.group_id));
  // Focus a single department when one is clicked in the tree; otherwise
  // show all. When filtering by device, hide departments with no match.
  const groupsToShow = focusDept ? depts.filter((g) => g.id === focusDept) : depts;
  const visibleDepts = groupsToShow.filter((g) => focusDept || !filtering || devices.some((d) => d.group_id === g.id));
  const showUnassigned = !focusDept && (!filtering || unassigned.length > 0);
  const deptItemsMap = new Map(visibleDepts.map((g) => [g.id, devices.filter((d) => d.group_id === g.id)]));
  const orderedDevices = [
    ...(showUnassigned ? unassigned : []),
    ...visibleDepts.flatMap((g) => deptItemsMap.get(g.id) || []),
  ];
  const orderedIds = orderedDevices.map((d) => d.id);
  // Keep bulk selection scoped to the active site/department/search filter so
  // filtered-out devices cannot linger silently into a bulk move or delete.
  useEffect(() => { setPicked((cur) => window.DeviceBulk.prune(cur, orderedIds)); }, [devices, focusDept, groupsQ.data]);
  const activePicked = window.DeviceBulk.prune(picked, orderedIds);
  const paging = useListPaging('rmm-site-devices-page-size', site.id + '\n' + (focusDept || '') + '\n' + (query || ''));
  const paged = pageList(orderedDevices, paging.page, paging.pageSize);
  const pageSet = new Set(paged.items.map((d) => d.id));
  const visibleIds = paged.items.map((d) => d.id);
  const pickedDevices = orderedDevices.filter((d) => activePicked.includes(d.id));
  const tooMany = activePicked.length > window.DeviceBulk.LIMIT;
  const moveSelected = async (target) => {
    try {
      const r = await api.bulkMoveDevices(activePicked, target.siteId, target.groupId || null);
      const dest = sites.find((x) => x.id === target.siteId)?.name || t('site.theSite');
      toast.success(t('site.moved'), t('site.nowIn', { devices: window.DeviceBulk.countLabel(r.moved), dest }));
      setBulkMoveOpen(false); setPicked([]);
      window.dataBus.emit('devices'); window.dataBus.emit('org');
    } catch (e) { toast.error(t('site.nothingMoved'), e.message); }
  };
  const deleteSelected = async () => {
    try {
      const r = await api.bulkDeleteDevices(activePicked, activePicked.length);
      if (r.failed && r.failed.length) toast.error(t('site.notDeleted'), formatList(r.failed.map((f) => f.hostname || f.agent_id)));
      else toast.success(t('site.devicesDeleted'), window.DeviceBulk.countLabel(r.deleted));
      setPicked([]); window.dataBus.emit('devices'); window.dataBus.emit('org');
    } catch (e) { toast.error(t('site.nothingDeleted'), e.message); }
  };
  const applyBulkApproval = async () => {
    setBulkApprovalBusy(true);
    try {
      const required = bulkApprovalChoice === 'true' ? true : bulkApprovalChoice === 'false' ? false : null;
      const r = await api.bulkSetRemoteApproval(activePicked, required);
      toast.success(t('approval.saved'), window.DeviceBulk.countLabel(r.updated));
      setBulkApprovalOpen(false);
      setPicked([]);
      window.dataBus.emit('devices');
    } catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setBulkApprovalBusy(false); }
  };

  const saveRename = async () => { const n = rename.trim(); if (!n || n === site.name) { setRenaming(false); return; } try { await api.updateSite(site.id, n); window.dataBus.emit('org'); toast.success(t('site.renamed')); setRenaming(false); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const addDept = async () => { if (!newDept.trim()) return; try { await api.createGroup({ name: newDept.trim(), site_id: site.id }); setNewDept(''); setCreatingDept(false); window.dataBus.emit('groups'); toast.success(t('site.deptCreated')); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const renameDept = async () => {
    const d = renamingDept; if (!d) return;
    const name = d.value.trim();
    if (!name || name === d.name) { setRenamingDept(null); return; }
    try { await api.renameGroup(d.id, name); setRenamingDept(null); window.dataBus.emit('groups'); toast.success(t('site.deptRenamed')); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const delDept = async () => { const g = confirmDelDept; if (!g) return; try { await api.deleteGroup(g.id); window.dataBus.emit('groups'); window.dataBus.emit('devices'); toast.info(t('site.deptDeleted')); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const delSite = async () => { try { await api.deleteSite(site.id); window.dataBus.emit('org'); window.dataBus.emit('devices'); window.dataBus.emit('groups'); toast.info(t('site.deleted')); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const genEnroll = async () => {
    const many = enrollMode === 'many';
    const uses = many ? Number(enrollUses) : 1;
    if (many && !(Number.isInteger(uses) && uses >= 2 && uses <= 10000)) { toast.error(t('site.massUsesInvalid')); return; }
    setBusy(true);
    const dept = depts.find((g) => g.id === enrollDept);
    try {
      const minted = await api.createEnrollToken({
        description: t(many ? 'site.massFor' : 'site.enrollFor', { place: site.name + (dept ? ' / ' + dept.name : '') }),
        site_id: site.id, group_id: enrollDept || undefined, uses, ttl_hours: many ? Number(enrollDays) * 24 : 24,
      });
      setEnrollToken(minted.token);
      setEnrollMinted(minted);
      window.dataBus.emit('enroll-tokens');
      toast.success(t('site.tokenCreated'), t('site.agentsLand', { place: dept ? dept.name : site.name }));
    } catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setBusy(false); }
  };

  const renderDevice = (d) => (
    <div key={d.id} onClick={() => setSelected(d.id)} title={t('site.openDevice')}
      className={cx(canBulk ? 'grid-cols-[auto_auto_minmax(0,1fr)_minmax(0,1fr)_auto]' : 'grid-cols-[auto_minmax(0,1fr)_minmax(0,1fr)_auto]',
        'grid items-center gap-2.5 rounded-lg border px-3 py-2 cursor-pointer hover:border-line2 hover:bg-elevated/40 transition',
        activePicked.includes(d.id) ? 'border-brand/40 bg-brandsoft/30' : 'border-line bg-card')}>
      {canBulk && <input type="checkbox" aria-label={t('site.selectDevice', { host: d.hostname })} className="h-4 w-4 accent-brand cursor-pointer"
        checked={activePicked.includes(d.id)} onClick={(e) => e.stopPropagation()} onChange={() => setPicked((cur) => window.DeviceBulk.toggle(window.DeviceBulk.prune(cur, orderedIds), d.id))} />}
      <span className={cx('h-2 w-2 rounded-full', d.status === 'online' ? 'bg-ok' : 'bg-bad')} />
      <div className="min-w-0 flex items-center gap-2"><OsIcon os={d.os} size={14} className="text-muted shrink-0" /><span className="text-[12.5px] text-ink truncate">{d.hostname}</span>{d.effective_remote_approval && <ApprovalRequiredIcon size={14} source={d.remote_approval_source && d.remote_approval_source !== 'agent' && d.remote_approval_source !== 'default' ? d.remote_approval_source : null} />}</div>
      <div className="text-[12px] text-muted truncate">{d.description || <span className="text-faint">{t('site.noDescription')}</span>}</div>
      <span className="text-[11px] text-faint whitespace-nowrap">{timeAgo(d.last_seen)}</span>
    </div>
  );
  const approvalDept = deptApprovalId ? depts.find((g) => g.id === deptApprovalId) || null : null;
  const siteEffectiveApproval = site.remote_approval_required != null ? !!site.remote_approval_required : !!client?.remote_approval_required;
  return (
    <>
    <Modal open={routing} onClose={() => setRouting(false)} width="max-w-xl"><div className="p-5 space-y-4"><div className="flex items-center justify-between"><h2 className="font-semibold">{t('routing.title')} · {site.name}</h2><Button variant="ghost" onClick={() => setRouting(false)}>{t('action.close')}</Button></div>{routing && <window.NotificationRoutingPanel key={'site:' + site.id} scopeType="site" scopeId={site.id} />}</div></Modal>
    <Modal open={siteApprovalOpen} onClose={() => setSiteApprovalOpen(false)} width="max-w-md"><div className="p-5 space-y-4"><div className="flex items-center justify-between"><h2 className="font-semibold">{t('approval.label')} · {site.name}</h2><Button variant="ghost" onClick={() => setSiteApprovalOpen(false)}>{t('action.close')}</Button></div><p className="text-[12.5px] text-muted">{t('approval.siteHint')}</p><Field label={t('approval.label')}><RemoteApprovalSelect scopeType="site" scopeId={site.id} value={site.remote_approval_required} inheritedEffective={!!client?.remote_approval_required} canEdit={can('devices.remote.approval')} onUpdated={() => setSiteApprovalOpen(false)} /></Field></div></Modal>
    <Modal open={!!approvalDept} onClose={() => setDeptApprovalId(null)} width="max-w-md">{approvalDept && <div className="p-5 space-y-4"><div className="flex items-center justify-between"><h2 className="font-semibold">{t('approval.label')} · {approvalDept.name}</h2><Button variant="ghost" onClick={() => setDeptApprovalId(null)}>{t('action.close')}</Button></div><p className="text-[12.5px] text-muted">{t('approval.deptHint')}</p><Field label={t('approval.label')}><RemoteApprovalSelect scopeType="group" scopeId={approvalDept.id} value={approvalDept.remote_approval_required} inheritedEffective={siteEffectiveApproval} canEdit={can('devices.remote.approval')} onUpdated={() => setDeptApprovalId(null)} /></Field></div>}</Modal>
    <Card className="p-5">
      <div className="flex items-start gap-3 mb-4">
        <div className="h-10 w-10 rounded-xl bg-raised border border-line flex items-center justify-center text-muted"><Icon name="pin" size={19} /></div>
        <div className="flex-1 min-w-0">
          {renaming
            ? <div className="flex items-center gap-2"><Input value={rename} onChange={(e) => setRename(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') saveRename(); if (e.key === 'Escape') setRenaming(false); }} className="h-8" autoFocus /><Button size="sm" variant="primary" onClick={saveRename}>{t('action.save')}</Button><Button size="sm" variant="ghost" onClick={() => setRenaming(false)}>{t('action.cancel')}</Button></div>
            : <div className="flex items-center gap-2 min-w-0 flex-wrap"><h2 className="text-[16px] font-semibold text-ink truncate">{site.name}</h2>{siteEffectiveApproval && <ApprovalRequiredIcon size={14} source={site.remote_approval_required == null ? 'client' : null} />}</div>}
          <div className="text-[12px] text-muted">{t('site.summary', { client: client?.name || '—', n: devices.length })}</div>
        </div>
        {(can('clients.manage') || can('devices.remote.approval')) && !renaming && (
          <Dropdown align="right" width="w-60" trigger={<button data-routing-actions={'site:' + site.id} className="text-faint hover:text-ink p-1.5 -mr-1 rounded-lg hover:bg-elevated"><Icon name="dots" size={18} fill /></button>}>
            {can('devices.remote.approval') && <MenuItem icon="consentAsk" onClick={() => setSiteApprovalOpen(true)}>{t('approval.label')}</MenuItem>}
            {can('clients.manage') && can('alerts.manage') && <MenuItem icon="mail" onClick={() => setRouting(true)}>{t('routing.title')}</MenuItem>}
            {can('clients.manage') && <MenuItem icon="edit" onClick={() => { setRename(site.name); setRenaming(true); }}>{t('site.rename')}</MenuItem>}
            {can('clients.manage') && <MenuItem icon="building" onClick={() => setCreatingDept(true)}>{t('site.createDept')}</MenuItem>}
            {can('clients.manage') && <div className="my-1 border-t border-line" />}
            {can('clients.manage') && <MenuItem icon="trash" onClick={() => setConfirmDelSite(true)}>{t('site.delete')}</MenuItem>}
          </Dropdown>
        )}
      </div>
      <div className="mb-5">
        <div className="flex flex-wrap items-center gap-2 mb-2">
          {canBulk && visibleIds.length > 0 && <input type="checkbox" aria-label={t('site.selectAllShown')} title={t('site.selectAllShown')} className="h-4 w-4 accent-brand cursor-pointer"
            checked={window.DeviceBulk.allVisibleSelected(activePicked, visibleIds)} onChange={() => setPicked((cur) => window.DeviceBulk.toggleAllVisible(window.DeviceBulk.prune(cur, orderedIds), visibleIds))} />}
          <div className="text-[12px] font-semibold text-muted">{t('site.devices')} <span className="text-faint font-normal">· {focusDept ? orderedDevices.length : devices.length}</span>
            {canBulk && activePicked.length > 0 && <span className="text-ink font-normal"> · {t('site.selected', { n: activePicked.length })} <button onClick={() => setPicked([])} className="text-faint hover:text-ink underline-offset-2 hover:underline">{t('site.clear')}</button></span>}
          </div>
          <div className="flex-1" />
          {canRemoteApproval && activePicked.length > 0 && <Button size="sm" icon="consentAsk" disabled={tooMany} onClick={() => { setBulkApprovalChoice('true'); setBulkApprovalOpen(true); }}>{t('site.approvalN', { n: activePicked.length })}</Button>}
          {canMoveDevices && activePicked.length > 0 && <Button size="sm" icon="pin" disabled={tooMany} onClick={() => setBulkMoveOpen(true)}>{t('site.moveN', { n: activePicked.length })}</Button>}
          {canDeleteDevices && activePicked.length > 0 && <Button size="sm" variant="danger" icon="trash" disabled={tooMany} onClick={() => setBulkDeleteOpen(true)}>{t('site.deleteN', { n: activePicked.length })}</Button>}
          {can('clients.manage') && !creatingDept && <button onClick={() => setCreatingDept(true)} className="text-[11.5px] text-faint hover:text-ink flex items-center gap-1"><Icon name="plus" size={12} />{t('site.department')}</button>}
        </div>
        {tooMany && <div className="text-[12px] text-bad mb-2">{t('site.tooMany', { limit: window.DeviceBulk.LIMIT })}</div>}
        {creatingDept && (
          <div className="flex items-center gap-2 mb-2.5">
            <Input value={newDept} onChange={(e) => setNewDept(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') addDept(); if (e.key === 'Escape') { setCreatingDept(false); setNewDept(''); } }} placeholder={t('site.deptPlaceholder')} className="h-8" autoFocus />
            <Button size="sm" variant="primary" onClick={addDept} disabled={!newDept.trim()}>{t('action.add')}</Button>
            <Button size="sm" variant="ghost" onClick={() => { setCreatingDept(false); setNewDept(''); }}>{t('action.cancel')}</Button>
          </div>
        )}
        {(() => {
          if (!showUnassigned && visibleDepts.length === 0) {
            return <div className="text-[12.5px] text-faint py-3 text-center">{filtering || focusDept ? t('site.noDevicesHere') : t('site.noDevicesYet')}</div>;
          }
          const onLastPage = paged.current === paged.pageCount - 1;
          const unassignedPage = unassigned.filter((d) => pageSet.has(d.id));
          const renderUnassigned = showUnassigned && (unassignedPage.length > 0 || (unassigned.length === 0 && onLastPage));
          return (
            <div className="space-y-3.5">
              {renderUnassigned && (
                <div className="space-y-1.5">
                  <div className="text-[11px] uppercase tracking-wide text-faint font-semibold px-0.5">{t('site.noDepartment')} <span className="font-normal text-faint/70">· {unassigned.length}</span></div>
                  {unassignedPage.length ? unassignedPage.map(renderDevice) : <div className="text-[12px] text-faint px-0.5 py-1">—</div>}
                </div>
              )}
              {visibleDepts.map((g) => {
                const items = deptItemsMap.get(g.id) || [];
                const pageItems = items.filter((d) => pageSet.has(d.id));
                if (pageItems.length === 0 && !(items.length === 0 && onLastPage)) return null;
                const deptEffectiveApproval = g.remote_approval_required != null ? !!g.remote_approval_required : siteEffectiveApproval;
                return (
                  <div key={g.id} className="space-y-1.5">
                    <div className="flex items-center gap-1.5 px-0.5">
                      <Icon name="building" size={12} className="text-faint" />
                      {renamingDept?.id === g.id ? (
                        <Input value={renamingDept.value} autoFocus className="h-7 flex-1 max-w-[260px]"
                          onChange={(e) => setRenamingDept({ ...renamingDept, value: e.target.value })}
                          onKeyDown={(e) => { if (e.key === 'Enter') renameDept(); if (e.key === 'Escape') setRenamingDept(null); }}
                          onBlur={renameDept} />
                      ) : (
                        <div className="flex items-center gap-2 flex-1 min-w-0">
                          <span className="text-[11px] uppercase tracking-wide text-faint font-semibold truncate">{g.name} <span className="font-normal text-faint/70">· {items.length}</span></span>
                          {deptEffectiveApproval && <ApprovalRequiredIcon size={14} source={g.remote_approval_required == null ? (site.remote_approval_required != null ? 'site' : 'client') : null} />}
                        </div>
                      )}
                      {/* Renaming used to mean deleting and rebuilding, which unfiles
                          every device under it. Only the label moves now. */}
                      {(can('clients.manage') || can('devices.remote.approval')) && renamingDept?.id !== g.id && (
                        <Dropdown align="right" width="w-60" trigger={<button data-dept-actions={g.id} title={g.name} className="text-faint hover:text-ink p-1 rounded-lg hover:bg-elevated"><Icon name="dots" size={16} fill /></button>}>
                          {can('devices.remote.approval') && <MenuItem icon="consentAsk" onClick={() => setDeptApprovalId(g.id)}>{t('approval.label')}</MenuItem>}
                          {can('clients.manage') && <MenuItem icon="edit" onClick={() => setRenamingDept({ id: g.id, name: g.name, value: g.name })}>{t('action.edit')}</MenuItem>}
                          {can('clients.manage') && <div className="my-1 border-t border-line" />}
                          {can('clients.manage') && <MenuItem icon="trash" onClick={() => setConfirmDelDept(g)}>{t('action.delete')}</MenuItem>}
                        </Dropdown>
                      )}
                    </div>
                    {pageItems.length ? pageItems.map(renderDevice) : <div className="text-[12px] text-faint px-0.5 py-1">{t('site.noDevicesDept')}</div>}
                  </div>
                );
              })}
              <ListPager name="site-devices" standalone pageSize={paging.pageSize} onPageSize={paging.onPageSize} info={paged} onPage={paging.setPage} />
            </div>
          );
        })()}
      </div>
      {can('enrollment.manage') && (
        <div>
          <div className="flex items-center justify-between mb-2">
            <div className="text-[12px] font-semibold text-muted">{t('site.enrollTitle')}</div>
            {enrollToken && <button onClick={() => { setEnrollToken(null); setEnrollMinted(null); }} className="text-[11.5px] text-faint hover:text-ink inline-flex items-center gap-1"><Icon name="close" size={12} />{t('site.hide')}</button>}
          </div>
          {enrollToken ? (
            <div>
              {enrollMinted && (
                <div className="text-[11.5px] text-muted mb-2 flex items-start gap-1.5">
                  <Icon name="info" size={13} className="mt-0.5 shrink-0" />
                  <span>{enrollMinted.uses_total > 1
                    ? t('site.massSummary', { uses: enrollMinted.uses_total, date: fmtTime(enrollMinted.expires_at) })
                    : t('site.oneSummary', { date: fmtTime(enrollMinted.expires_at) })}</span>
                </div>
              )}
              <EnrollCommands token={enrollToken} site={site} />
            </div>
          ) : (
            <div className="flex items-center gap-2 flex-wrap">
              {/* The command does not describe the placement — the token does — so
                  the department has to be chosen before the token is minted. */}
              {depts.length > 0 && (
                <Select value={enrollDept} onChange={(e) => setEnrollDept(e.target.value)} className="h-9 w-auto min-w-[190px]">
                  <option value="">{t('site.landIn', { place: site.name })}</option>
                  {depts.map((g) => <option key={g.id} value={g.id}>{t('site.landIn', { place: g.name })}</option>)}
                </Select>
              )}
              <Select aria-label={t('site.enrollModeLabel')} value={enrollMode} onChange={(e) => setEnrollMode(e.target.value)} className="h-9 w-auto min-w-[170px]">
                <option value="one">{t('site.enrollOne')}</option>
                <option value="many">{t('site.enrollMany')}</option>
              </Select>
              {enrollMode === 'many' && (
                <>
                  <Input type="number" min="2" max="10000" step="1" value={enrollUses} onChange={(e) => setEnrollUses(e.target.value)}
                    aria-label={t('site.massUsesLabel')} title={t('site.massUsesLabel')} className="h-9 w-[110px]" />
                  <Select aria-label={t('site.massDaysLabel')} value={enrollDays} onChange={(e) => setEnrollDays(e.target.value)} className="h-9 w-auto">
                    {['7', '30', '90'].map((d) => <option key={d} value={d}>{t('site.massDays', { days: d })}</option>)}
                  </Select>
                </>
              )}
              <Button variant="secondary" icon="key" loading={busy} onClick={genEnroll}>{t('site.generate')}</Button>
            </div>
          )}
          {enrollMode === 'many' && !enrollToken && <div className="text-[11.5px] text-faint mt-1.5">{t('site.massHint')}</div>}
          <SiteEnrollTokens site={site} depts={depts} />
        </div>
      )}
      {/* A site with devices is refused by the server; say so here, before the
          click, instead of letting it come back as an error. */}
      <ConfirmDialog open={confirmDelSite} onClose={() => setConfirmDelSite(false)} onConfirm={delSite} danger title={t('site.deleteTitle')}
        blocked={siteDeviceTotal > 0}
        body={siteDeviceTotal > 0
          ? t(siteDeviceTotal === 1 ? 'site.stillHasOne' : 'site.stillHasMany', { site: site.name, devices: window.DeviceBulk.countLabel(siteDeviceTotal) })
          : t('site.deleteBody', { site: site.name })}
        confirmLabel={t('site.delete')} />
      <ConfirmDialog open={!!confirmDelDept} onClose={() => setConfirmDelDept(null)} onConfirm={delDept} danger title={t('site.deleteDeptTitle')} body={t('site.deleteDeptBody', { name: confirmDelDept?.name || '' })} confirmLabel={t('site.deleteDept')} />
      <Modal open={bulkApprovalOpen} onClose={() => setBulkApprovalOpen(false)} width="max-w-md">
        <div className="p-5 space-y-4">
          <div className="flex items-center justify-between">
            <h2 className="font-semibold">{t('approval.label')} · {window.DeviceBulk.countLabel(pickedDevices.length)}</h2>
            <Button variant="ghost" onClick={() => setBulkApprovalOpen(false)}>{t('action.close')}</Button>
          </div>
          <p className="text-[12.5px] text-muted">{t('approval.bulkHint')}</p>
          <div data-bulk-approval-devices className="rounded-lg border border-line bg-raised px-3 py-2 text-[12px] text-muted max-h-32 overflow-y-auto scroll-area">
            {pickedDevices.slice(0, 12).map((d) => d.hostname).join(', ')}{pickedDevices.length > 12 ? ' +' + (pickedDevices.length - 12) : ''}
          </div>
          <Field label={t('approval.label')}>
            <Select aria-label={t('approval.label')} value={bulkApprovalChoice} disabled={bulkApprovalBusy} onChange={(e) => setBulkApprovalChoice(e.target.value)}>
              <option value="true">{t('approval.required')}</option>
              <option value="false">{t('approval.notRequired')}</option>
              <option value="">{t('approval.inherit')}</option>
            </Select>
          </Field>
          <div className="flex justify-end gap-2">
            <Button variant="ghost" onClick={() => setBulkApprovalOpen(false)} disabled={bulkApprovalBusy}>{t('action.cancel')}</Button>
            <Button variant="primary" loading={bulkApprovalBusy} disabled={activePicked.length === 0 || tooMany} onClick={applyBulkApproval}>{t('action.save')}</Button>
          </div>
        </div>
      </Modal>
      <DeviceMoveModal open={bulkMoveOpen} onClose={() => setBulkMoveOpen(false)} bulkCount={activePicked.length} bulkDevices={pickedDevices}
        device={{ id: 'bulk', hostname: window.DeviceBulk.countLabel(activePicked.length), site_id: '', group_id: '' }}
        clients={clients} sites={sites} groups={groupsQ.data?.groups || []} onSave={moveSelected} />
      <ConfirmDialog open={bulkDeleteOpen} onClose={() => setBulkDeleteOpen(false)} onConfirm={deleteSelected} danger
        title={t('site.bulkDeleteTitle', { devices: window.DeviceBulk.countLabel(activePicked.length) })}
        body={<>
          <span>{pickedDevices.length > 8 ? t('site.andMore', { list: pickedDevices.slice(0, 8).map((d) => d.hostname).join(', '), n: pickedDevices.length - 8 }) : formatList(pickedDevices.map((d) => d.hostname))}.</span>
          <span className="block mt-2">{t('site.bulkDeleteWarning')}</span>
        </>}
        requireType={String(activePicked.length)} confirmLabel={t('site.deleteDevicesConfirm', { devices: window.DeviceBulk.countLabel(activePicked.length) })} />
    </Card>
    <DeviceDetail id={selected} onClose={() => setSelected(null)} sites={sites} clients={clients} />
    </>
  );
}

// bulkCount > 0 moves several devices at once: there is no current placement to
// compare with, and "Unassigned" is not offered — a bulk move names a site.
function DeviceMoveModal({ open, onClose, device, clients, sites, groups, onSave, bulkCount = 0, bulkDevices = [] }) {
  const [q, setQ] = useState('');
  const [siteId, setSiteId] = useState('');
  const [groupId, setGroupId] = useState('');
  const [busy, setBusy] = useState(false);
  useEffect(() => { if (open && device) { setQ(''); setSiteId(device.site_id || ''); setGroupId(device.group_id || ''); } }, [open, device?.id]);
  if (!device) return null;
  const query = q.trim().toLowerCase();
  const matches = (v) => !query || (v || '').toLowerCase().includes(query);
  const groupsForSite = (sid) => groups.filter((g) => g.site_id === sid);
  const visibleClients = clients.filter((c) => matches(c.name) || sites.some((s) => s.client_id === c.id && (matches(s.name) || groupsForSite(s.id).some((g) => matches(g.name)))));
  const chooseSite = (sid) => { setSiteId(sid); setGroupId(''); };
  const chooseGroup = (sid, gid) => { setSiteId(sid); setGroupId(gid); };
  const changed = bulkCount > 0 ? !!siteId : (siteId || '') !== (device.site_id || '') || (groupId || '') !== (device.group_id || '');
  const save = async () => { setBusy(true); try { await onSave({ siteId, groupId }); } finally { setBusy(false); } };

  return (
    <Modal open={open} onClose={onClose} width="max-w-2xl">
      <div className="p-5 space-y-4">
        <div className="flex items-start gap-3">
          <div className="h-9 w-9 rounded-xl bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi"><Icon name="pin" size={18} /></div>
          <div><div className="text-[15px] font-semibold text-ink">{bulkCount > 0 ? t('move.moveBulk', { devices: device.hostname }) : t('move.moveDevice')}</div><div className="text-[12.5px] text-muted">{bulkCount > 0 ? t('move.bulkHint', { devices: device.hostname }) : t('move.hint', { host: device.hostname })}</div></div>
        </div>
        {bulkCount > 0 && bulkDevices.length > 0 && (
          <div data-bulk-move-devices className="rounded-lg border border-line bg-elevated/50 px-3 py-2 text-[12px] text-muted">
            {bulkDevices.length > 8
              ? t('site.andMore', { list: bulkDevices.slice(0, 8).map((d) => d.hostname).join(', '), n: bulkDevices.length - 8 })
              : formatList(bulkDevices.map((d) => d.hostname))}
          </div>
        )}
        <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('org.search')} autoFocus />
        <div className="rounded-xl border border-line max-h-80 overflow-y-auto scroll-area p-1">
          {bulkCount === 0 && <button onClick={() => chooseSite('')} className={cx('w-full flex items-center gap-2 rounded-lg px-3 py-2 text-left text-[12.5px] transition', !siteId ? 'bg-brandsoft text-ink' : 'text-muted hover:bg-elevated/50')}><Icon name="close" size={13} />{t('devices.unassignedTitle')}</button>}
          {visibleClients.map((c) => {
            const clientSites = sites.filter((s) => s.client_id === c.id && (matches(c.name) || matches(s.name) || groupsForSite(s.id).some((g) => matches(g.name))));
            return <div key={c.id} className="mt-1"><div className="px-3 py-1.5 text-[10.5px] uppercase tracking-wide text-faint font-semibold flex items-center gap-1.5"><Icon name="building" size={12} />{c.name}</div>{clientSites.map((s) => {
              const siteGroups = groupsForSite(s.id).filter((g) => matches(c.name) || matches(s.name) || matches(g.name));
              return <div key={s.id}><button onClick={() => chooseSite(s.id)} className={cx('w-full flex items-center gap-2 rounded-lg pl-6 pr-3 py-2 text-left text-[12.5px] transition', siteId === s.id && !groupId ? 'bg-brandsoft text-ink' : 'text-muted hover:bg-elevated/50')}><Icon name="pin" size={13} /><span className="flex-1 truncate">{s.name}</span><span className="text-[10.5px] text-faint">{t('org.site')}</span></button>{siteGroups.map((g) => <button key={g.id} onClick={() => chooseGroup(s.id, g.id)} className={cx('w-full flex items-center gap-2 rounded-lg pl-11 pr-3 py-1.5 text-left text-[12.5px] transition', groupId === g.id ? 'bg-brandsoft text-ink' : 'text-muted hover:bg-elevated/50')}><Icon name="building" size={12} /><span className="flex-1 truncate">{g.name}</span><span className="text-[10.5px] text-faint">{t('org.department')}</span></button>)}</div>;
            })}</div>;
          })}
          {visibleClients.length === 0 && <div className="px-3 py-8 text-center text-[12px] text-faint">{t('org.noMatches')}</div>}
        </div>
        <div className="flex items-center justify-end gap-2"><Button variant="ghost" onClick={onClose} disabled={busy}>{t('action.cancel')}</Button><Button variant="primary" loading={busy} disabled={!changed} onClick={save}>{bulkCount > 0 ? t('move.moveBulk', { devices: device.hostname }) : t('move.moveDevice')}</Button></div>
      </div>
    </Modal>
  );
}

window.ScriptsScreen = ScriptsScreen;
window.PoliciesScreen = PoliciesScreen;
window.ClientsScreen = ClientsScreen;

/* ============================ USERS & SETTINGS =========================== */

// APITokensPanel manages bearer tokens for integrations and MCP connectors
// (Claude, ChatGPT…). Gated by api_tokens.manage. The secret is returned by the
// backend only once, so it is shown in the create modal for a one-time copy.
function APITokensPanel() {
  const toast = useToast();
  const tokensQ = useQuery(['apitokens'], () => api.listAPITokens(), { invalidateOn: ['apitokens'] });
  const rolesQ = useQuery(['roles'], () => api.listRoles(), { invalidateOn: ['roles'] });
  const usersQ = useQuery(['users'], () => api.listUsers(), { invalidateOn: ['users'] });
  const [creating, setCreating] = useState(false);
  const [name, setName] = useState('');
  const [role, setRole] = useState('tech');
  const [userId, setUserId] = useState('');
  const [expiresDays, setExpiresDays] = useState('0'); // '0' = never
  const [busy, setBusy] = useState(false);
  const [created, setCreated] = useState(null); // { token, name, role } — shown once
  const [confirmDel, setConfirmDel] = useState(null);

  const tokens = tokensQ.data?.tokens || [];
  const roles = rolesQ.data?.roles || [{ key: 'tech', name: t('tok.technician') }, { key: 'admin', name: t('tok.administrator') }];
  const users = usersQ.data?.users || [];
  const roleLabel = (r) => (r.name ? `${r.key} — ${r.name}` : r.key);
  const expLabel = (tok) => {
    if (!tok.expires_at) return <span className="text-faint">{t('tok.never')}</span>;
    if (new Date(tok.expires_at) <= new Date()) return <span className="text-bad font-medium">{t('tok.expired')}</span>;
    return <span className="text-muted tabular">{fmtTime(tok.expires_at)}</span>;
  };
  const EXPIRY_OPTIONS = [['0', t('tok.never')], ['30', t('tok.days30')], ['90', t('tok.days90')], ['365', t('tok.year1')]];
  const selRole = roles.find((r) => r.key === role);
  const mcpMissing = selRole && Array.isArray(selRole.permissions) && !selRole.permissions.includes('mcp.use');

  const openCreate = () => { setName(''); setRole('tech'); setUserId(''); setExpiresDays('0'); setCreated(null); setCreating(true); };
  const closeModal = () => { if (!busy) { setCreating(false); setCreated(null); } };
  const create = async () => {
    setBusy(true);
    try {
      const r = await api.createAPIToken({ name: name.trim(), role, user_id: userId || undefined, expires_in_days: Number(expiresDays) || 0 });
      setCreated(r); // token shown once
      tokensQ.refetch();
      toast.success(t('tok.created'), t('tok.createdMsg'));
    } catch (e) { toast.error(t('tok.createFailed'), e.message); }
    finally { setBusy(false); }
  };
  const del = async (tok) => { try { await api.deleteAPIToken(tok.id); toast.info(t('tok.revoked'), tok.name); tokensQ.refetch(); } catch (e) { toast.error(t('common.failed'), e.message); } };

  return (
    <Card className="overflow-hidden">
      <div className="flex items-center justify-between px-4 h-12 border-b border-line">
        <div className="text-[13px] font-semibold text-ink">{t('tok.title')} <span className="text-faint font-normal">({tokens.length})</span></div>
        <Button size="sm" variant="primary" icon="plus" onClick={openCreate}>{t('tok.new')}</Button>
      </div>
      <div className="px-4 py-2.5 text-[12px] text-muted bg-elevated/30 border-b border-line flex items-start gap-1.5">
        <Icon name="info" size={13} className="mt-0.5 shrink-0" />
        <span>{t('tok.info')}</span>
      </div>
      {tokens.length === 0
        ? <div className="px-4 py-10 text-center text-[12.5px] text-faint">{t('tok.none')}</div>
        : (
          <table className="w-full text-left">
            <thead><tr className="text-[11px] uppercase tracking-wide text-faint border-b border-line"><th className="font-semibold px-4 py-2.5">{t('tok.col.name')}</th><th className="font-semibold px-3 py-2.5">{t('tok.col.role')}</th><th className="font-semibold px-3 py-2.5">{t('tok.col.created')}</th><th className="font-semibold px-3 py-2.5">{t('tok.col.expires')}</th><th className="font-semibold px-4 py-2.5 text-right">{t('alerts.col.actions')}</th></tr></thead>
            <tbody className="divide-y divide-line">
              {tokens.map((tok) => (
                <tr key={tok.id} className="hover:bg-elevated/40 transition">
                  <td className="px-4 py-3"><div className="flex items-center gap-2.5"><div className="h-7 w-7 rounded-lg bg-raised border border-line flex items-center justify-center text-faint"><Icon name="key" size={14} /></div><span className="text-[13px] text-ink font-medium">{tok.name || <span className="text-faint">{t('tok.unnamed')}</span>}</span></div></td>
                  <td className="px-3 py-3"><RoleBadge role={tok.role} /></td>
                  <td className="px-3 py-3 text-[12px] text-muted tabular">{fmtTime(tok.created_at)}</td>
                  <td className="px-3 py-3 text-[12px]">{expLabel(tok)}</td>
                  <td className="px-4 py-3 text-right"><Button size="sm" variant="ghost" icon="trash" onClick={() => setConfirmDel(tok)}>{t('tok.revoke')}</Button></td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      <Modal open={creating} onClose={closeModal} width="max-w-lg">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-4">{created ? t('tok.created') : t('tok.newTitle')}</div>
          {created ? (
            <div className="space-y-3">
              <div className="text-[12.5px] text-muted">{t('tok.copyNow')}</div>
              <div className="flex items-center gap-2 rounded-lg border border-warn/25 bg-warnsoft px-3 py-2"><Icon name="key" size={14} className="text-warn shrink-0" /><span className="text-[12.5px] mono text-ink flex-1 break-all">{created.token}</span><CopyButton value={created.token} /></div>
              <div className="text-[11.5px] text-faint">{t('tok.createdSummary', { name: created.name || t('tok.unnamed'), role: created.role, expires: created.expires_at ? fmtTime(created.expires_at) : t('tok.neverLower') })}</div>
              <div className="flex justify-end mt-2"><Button variant="primary" onClick={closeModal}>{t('cats.done')}</Button></div>
            </div>
          ) : (
            <div className="space-y-3">
              <Field label={t('tok.col.name')} hint={t('tok.nameHint')}><Input value={name} onChange={(e) => setName(e.target.value)} placeholder="claude-desktop" autoFocus /></Field>{/* i18n-ignore: an example identifier */}
              <Field label={t('tok.col.role')}><Select value={role} onChange={(e) => setRole(e.target.value)}>{roles.map((r) => <option key={r.key} value={r.key}>{roleLabel(r)}</option>)}</Select></Field>
              {mcpMissing && <div className="text-[11.5px] text-warn flex items-start gap-1.5"><Icon name="alert" size={13} className="mt-0.5 shrink-0" />{t('tok.noMcp')}</div>}
              <Field label={t('tok.bindUser')} hint={t('tok.bindHint')}>
                <Select value={userId} onChange={(e) => setUserId(e.target.value)}>
                  <option value="">{t('tok.none2')}</option>
                  {users.map((u) => <option key={u.id} value={u.id}>{u.username}</option>)}
                </Select>
              </Field>
              <Field label={t('tok.expires')} hint={t('tok.expiresHint')}>
                <Select value={expiresDays} onChange={(e) => setExpiresDays(e.target.value)}>
                  {EXPIRY_OPTIONS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
                </Select>
              </Field>
              <div className="flex justify-end gap-2 mt-2"><Button variant="ghost" onClick={closeModal} disabled={busy}>{t('action.cancel')}</Button><Button variant="primary" loading={busy} disabled={!name.trim()} onClick={create}>{t('tok.create')}</Button></div>
            </div>
          )}
        </div>
      </Modal>
      <ConfirmDialog open={!!confirmDel} onClose={() => setConfirmDel(null)} onConfirm={() => { del(confirmDel); setConfirmDel(null); }} danger title={t('tok.revokeTitle')} body={t('tok.revokeBody', { name: confirmDel?.name || t('tok.thisToken') })} confirmLabel={t('tok.revokeConfirm')} />
    </Card>
  );
}

// OAuthAppsPanel lists the MCP applications that registered themselves
// (Dynamic Client Registration) and lets an administrator approve or revoke
// them, and set which may register: any, or only those on listed hosts, with or
// without approval. Revoking kills the application's tokens at once.
function OAuthAppsPanel() {
  const toast = useToast();
  const appsQ = useQuery(['oauthapps'], () => api.listOAuthApps(), { invalidateOn: ['oauthapps'] });
  const data = appsQ.data || {};
  const apps = data.apps || [];
  const known = data.known_hosts || [];
  const [policy, setPolicy] = useState(null);
  const [hostsText, setHostsText] = useState('');
  const [saving, setSaving] = useState(false);
  const [confirmRevoke, setConfirmRevoke] = useState(null);

  useEffect(() => {
    if (!data.policy) return;
    setPolicy(data.policy);
    setHostsText((data.policy.allowed_hosts || []).join('\n'));
  }, [appsQ.data]);

  const parseHosts = (txt) => txt.split(/[\s,]+/).map((h) => h.trim()).filter(Boolean);
  const hostOf = (uri) => { try { return new URL(uri).host; } catch (e) { return uri; } };
  const matches = (host, list) => list.some((e) => e.startsWith('*.') ? (host.endsWith(e.slice(1)) && host.length > e.length - 1) : host === e);
  const isKnown = (host) => matches(host, known) || matches(host, policy?.allowed_hosts || []);

  const savePolicy = async () => {
    setSaving(true);
    try {
      await api.updateMCPOAuthPolicy({ ...policy, allowed_hosts: parseHosts(hostsText) });
      toast.success(t('oauthApps.policySaved'));
      appsQ.refetch();
    } catch (e) { toast.error(t('oauthApps.policyFailed'), e.code === 'invalid_host' ? t('oauthApps.invalidHost') : e.message); }
    finally { setSaving(false); }
  };
  const approve = async (app) => {
    try { await api.approveOAuthApp(app.client_id); toast.success(t('oauthApps.approved'), app.name || app.client_id); appsQ.refetch(); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const revoke = async (app) => {
    try { await api.revokeOAuthApp(app.client_id); toast.info(t('oauthApps.revoked'), app.name || app.client_id); appsQ.refetch(); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };

  return (
    <Card className="overflow-hidden mt-4">
      <div className="flex items-center justify-between px-4 h-12 border-b border-line">
        <div className="text-[13px] font-semibold text-ink">{t('oauthApps.title')} <span className="text-faint font-normal">({apps.length})</span></div>
      </div>
      <div className="px-4 py-2.5 text-[12px] text-muted bg-elevated/30 border-b border-line flex items-start gap-1.5">
        <Icon name="info" size={13} className="mt-0.5 shrink-0" />
        <span>{t('oauthApps.info')}</span>
      </div>

      {policy && (
        <div className="px-4 py-4 border-b border-line grid md:grid-cols-2 gap-4">
          <div className="space-y-3">
            <Field label={t('oauthApps.registration')}>
              <Select value={policy.registration} onChange={(e) => setPolicy({ ...policy, registration: e.target.value })}>
                <option value="open">{t('oauthApps.regOpen')}</option>
                <option value="allowlist">{t('oauthApps.regAllowlist')}</option>
              </Select>
            </Field>
            <div className="flex items-start gap-3">
              <Toggle checked={!!policy.require_approval} onChange={(v) => setPolicy({ ...policy, require_approval: v })} />
              <div>
                <div className="text-[12.5px] text-ink font-medium">{t('oauthApps.requireApproval')}</div>
                <div className="text-[11.5px] text-faint">{t('oauthApps.requireApprovalHint')}</div>
              </div>
            </div>
          </div>
          <div className="space-y-2">
            <Field label={t('oauthApps.allowedHosts')} hint={t('oauthApps.allowedHostsHint', { known: known.join(', ') })}>
              <Textarea rows={4} className="mono text-[12px]" value={hostsText} onChange={(e) => setHostsText(e.target.value)} placeholder={'claude.ai\n*.example.com'} />
            </Field>
            {policy.registration === 'allowlist' && parseHosts(hostsText).length === 0 && (
              <div className="text-[11.5px] text-warn flex items-start gap-1.5"><Icon name="alert" size={13} className="mt-0.5 shrink-0" />{t('oauthApps.emptyAllowlist')}</div>
            )}
            <div className="flex justify-end"><Button size="sm" variant="primary" icon="check" loading={saving} onClick={savePolicy}>{t('oauthApps.savePolicy')}</Button></div>
          </div>
        </div>
      )}

      {apps.length === 0
        ? <div className="px-4 py-10 text-center text-[12.5px] text-faint">{t('oauthApps.none')}</div>
        : (
          <table className="w-full text-left">
            <thead><tr className="text-[11px] uppercase tracking-wide text-faint border-b border-line">
              <th className="font-semibold px-4 py-2.5">{t('oauthApps.col.app')}</th>
              <th className="font-semibold px-3 py-2.5">{t('oauthApps.col.returnsTo')}</th>
              <th className="font-semibold px-3 py-2.5">{t('oauthApps.col.status')}</th>
              <th className="font-semibold px-3 py-2.5">{t('oauthApps.col.tokens')}</th>
              <th className="font-semibold px-3 py-2.5">{t('oauthApps.col.lastUsed')}</th>
              <th className="font-semibold px-4 py-2.5 text-right">{t('alerts.col.actions')}</th>
            </tr></thead>
            <tbody className="divide-y divide-line">
              {apps.map((app) => {
                const hosts = [...new Set((app.redirect_uris || []).map(hostOf))];
                return (
                  <tr key={app.client_id} className="hover:bg-elevated/40 transition">
                    <td className="px-4 py-3">
                      <div className="text-[13px] text-ink font-medium">{app.name || <span className="text-faint">{t('oauthApps.unnamed')}</span>}</div>
                      <div className="text-[11px] text-faint">{t('oauthApps.registered', { when: fmtTime(app.created_at) })}</div>
                    </td>
                    <td className="px-3 py-3">
                      {hosts.map((h) => (
                        <div key={h} className="flex items-center gap-1.5 text-[12px] mono text-muted">
                          {h}
                          {!isKnown(h) && <span className="text-[10.5px] px-1.5 py-0.5 rounded-sm bg-warnsoft text-warn font-sans" title={t('oauthApps.unknownHostHint')}>{t('oauthApps.unknownHost')}</span>}
                        </div>
                      ))}
                    </td>
                    <td className="px-3 py-3">
                      <StatusPill status={app.status === 'approved' ? 'online' : 'warning'} label={app.status === 'approved' ? t('oauthApps.statusApproved') : t('oauthApps.statusPending')} size="sm" />
                    </td>
                    <td className="px-3 py-3 text-[12px] text-muted tabular">{app.active_tokens}</td>
                    <td className="px-3 py-3 text-[12px] text-muted tabular">{app.last_used_at ? fmtTime(app.last_used_at) : <span className="text-faint">{t('oauthApps.never')}</span>}</td>
                    <td className="px-4 py-3 text-right whitespace-nowrap">
                      {app.status !== 'approved' && <Button size="sm" variant="primary" icon="check" onClick={() => approve(app)}>{t('oauthApps.approve')}</Button>}
                      <Button size="sm" variant="ghost" icon="trash" onClick={() => setConfirmRevoke(app)}>{t('oauthApps.revoke')}</Button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      <ConfirmDialog open={!!confirmRevoke} onClose={() => setConfirmRevoke(null)} onConfirm={() => { revoke(confirmRevoke); setConfirmRevoke(null); }} danger
        title={t('oauthApps.revokeTitle')}
        body={t('oauthApps.revokeBody', { name: confirmRevoke?.name || t('oauthApps.unnamed'), tokens: tn('oauthApps.tokens', confirmRevoke?.active_tokens || 0) })}
        confirmLabel={t('oauthApps.revokeConfirm')} />
    </Card>
  );
}

function SettingsScreen() {
  const { can } = useAuth();
  const [tab, setTab] = useState('users');
  const tabs = [
    { value: 'users', label: t('settings.tab.users') },
    ...(can('roles.manage') ? [{ value: 'roles', label: t('settings.tab.roles') }] : []),
    ...(can('api_tokens.manage') ? [{ value: 'tokens', label: t('settings.tab.tokens') }] : []),
    ...(can('settings.manage') ? [{ value: 'config', label: t('settings.tab.config') }] : []),
    ...(can('settings.manage') ? [{ value: 'email', label: t('settings.tab.email') }] : []),
    ...(can('enrollment.manage') ? [{ value: 'enroll', label: t('settings.tab.enroll') }] : []),
    ...(can('settings.manage') ? [{ value: 'support', label: t('settings.tab.support') }] : []),
  ];
  return (
    <Page>
      <PageHeader title={t('title.settings')} subtitle={t('settings.subtitle')} />
      <Tabs className="mb-5" value={tab} onChange={setTab} tabs={tabs} />
      <ErrorBoundary key={tab}>
      {tab === 'users' && <><LanguagePicker /><ChangePasswordCard /><TwoFactorCard /><NotificationsCard />{can('users.manage') && <UsersPanel canAdmin />}</>}
      {tab === 'roles' && can('roles.manage') && <RolesPanel />}
      {tab === 'tokens' && can('api_tokens.manage') && <><APITokensPanel /><OAuthAppsPanel /></>}
      {tab === 'config' && can('settings.manage') && <ConfigPanel />}
      {tab === 'email' && can('settings.manage') && <SMTPPanel />}
      {tab === 'enroll' && can('enrollment.manage') && <EnrollPanel canAdmin={can('enrollment.manage')} />}
      {tab === 'support' && can('settings.manage') && <SupportPanel />}
      </ErrorBoundary>
    </Page>
  );
}

// LanguagePicker sits on the personal tab, next to the password and 2FA cards,
// because language is a property of the person reading — not of the instance.
// The choice lives in this browser's localStorage: it follows the operator to
// every tenant they administer, and does not change what a colleague sees.
function LanguagePicker() {
  const current = getLocale();
  const chosen = LOCALES.find((l) => l.code === current);
  return (
    <Card className="p-4 mb-4">
      <div className="flex items-center gap-2 mb-3">
        <Icon name="settings" size={15} className="text-muted" />
        <div className="text-[14px] font-semibold text-ink">{t('lang.label')}</div>
      </div>
      <Field hint={t('lang.hint')}>
        <Select value={current} onChange={(e) => setLocale(e.target.value)}>
          {LOCALES.map((l) => (
            <option key={l.code} value={l.code}>
              {l.nativeName}
            </option>
          ))}
        </Select>
      </Field>
      {chosen && !chosen.nativeReviewed && (
        <div className="mt-2 text-[11.5px] text-faint flex items-start gap-1.5">
          <Icon name="info" size={13} className="mt-0.5 shrink-0" />
          {t('lang.reviewHint')}
        </div>
      )}
    </Card>
  );
}

// PasswordFieldLabel is the label of a new-password field, with "Meets the
// requirements." beside it once the password passes every rule.
function PasswordFieldLabel({ children, met }) {
  return (
    <span className="flex items-center gap-1">
      {children}
      {met && <span className="ml-auto inline-flex items-center gap-1 text-[11px] font-medium text-ok"><Icon name="approve" size={11} strokeWidth={2.3} />{t('pw.ok')}</span>}
    </span>
  );
}

// PasswordRules lists the server's password rules under a new-password field:
// grey while the field is empty, then a tick or a cross on each. The rules few
// passwords break (the username, a common password) appear only when broken.
// Creating a user, changing your own password and the signed-out reset screen
// all use it, so the three forms ask for the same thing in the same words.
function PasswordRules({ id, password, username = '', active }) {
  const sameAsUser = !!password && !!username && password.toLowerCase() === username.toLowerCase();
  const common = !!password && isCommonPassword(password);
  return (
    <ul id={id} aria-live="polite" className="mt-1.5 space-y-1 text-[11.5px]">
      {passwordChecks(password).map((rule) => (
        <li key={rule.key} className={cx('flex items-center gap-1.5', !active ? 'text-muted' : (rule.ok ? 'text-ok' : 'text-bad'))}>
          <Icon name={!active ? 'dot' : (rule.ok ? 'approve' : 'close')} size={12} strokeWidth={active ? 2.2 : 1.7} className="shrink-0" />
          <span>{rule.label}</span>
          {rule.key === 'min' && password.length > 0 && !rule.ok && <span className="tabular">({[...password].length}/12)</span>}
        </li>
      ))}
      {sameAsUser && <li className="flex items-center gap-1.5 text-bad"><Icon name="alert" size={12} className="shrink-0" /><span>{t('pw.notUsername')}</span></li>}
      {common && <li className="flex items-center gap-1.5 text-bad"><Icon name="alert" size={12} className="shrink-0" /><span>{t('pw.common')}</span></li>}
    </ul>
  );
}

// ChangePasswordCard lets the CURRENT user change their own password (self-service,
// any role). The server verifies the current password and holds the new one to
// the same rules as a new account's, without the username rule
// (changePassword in internal/api/api_auth.go), so the form lists them as you
// type instead of failing on submit.
function ChangePasswordCard() {
  const toast = useToast();
  const [cur, setCur] = useState('');
  const [next, setNext] = useState('');
  const [confirm, setConfirm] = useState('');
  const [busy, setBusy] = useState(false);
  const nextErr = passwordProblem(next);
  // An empty field is not an error: the rules turn red or green only once
  // something is typed, and the button stays off until they all pass.
  const nextActive = next.length > 0;
  const mismatch = confirm.length > 0 && next !== confirm;
  const canSubmit = cur && !nextErr && next === confirm && !busy;

  const submit = async () => {
    if (!canSubmit) return;
    setBusy(true);
    try {
      await api.changePassword(cur, next);
      setCur(''); setNext(''); setConfirm('');
      toast.success(t('pwd.changed'), t('pwd.otherSessions'));
    } catch (e) { toast.error(t('pwd.failed'), e.message); }
    finally { setBusy(false); }
  };

  return (
    <Card className="p-5 mb-5 max-w-2xl">
      <div className="flex items-center gap-2.5 mb-1">
        <Icon name="key" size={16} className="text-muted" />
        <div className="text-[14px] font-semibold text-ink">{t('pwd.title')}</div>
      </div>
      <div className="text-[12.5px] text-muted mb-3">{t('pwd.hint')}</div>
      <div className="space-y-2.5 max-w-md">
        <Field label={t('pwd.current')}><Input type="password" value={cur} onChange={(e) => setCur(e.target.value)} autoComplete="current-password" placeholder="••••••••" /></Field>
        <Field label={<PasswordFieldLabel met={next.length > 0 && !nextErr}><span>{t('auth.new.password')}</span></PasswordFieldLabel>}>
          <Input type="password" value={next} onChange={(e) => setNext(e.target.value)} autoComplete="new-password" placeholder="••••••••"
            aria-invalid={!!nextErr && nextActive} aria-describedby="change-password-rules" />
          <PasswordRules id="change-password-rules" password={next} active={nextActive} />
        </Field>
        <Field label={t('auth.new.confirm')}>
          <Input type="password" value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="new-password" placeholder="••••••••"
            aria-invalid={mismatch} aria-describedby={mismatch ? 'change-password-mismatch' : undefined}
            onKeyDown={(e) => { if (e.key === 'Enter') submit(); }} />
          {mismatch && <div id="change-password-mismatch" aria-live="polite" className="mt-1.5 flex items-center gap-1.5 text-[11.5px] text-bad"><Icon name="alert" size={12} className="shrink-0" /><span>{t('pwd.mismatch')}</span></div>}
        </Field>
        <Button variant="primary" icon="key" loading={busy} disabled={!canSubmit} onClick={submit}>{t('pwd.title')}</Button>
      </div>
    </Card>
  );
}

// TwoFactorCard manages the CURRENT user's TOTP 2FA (self-service, any role).
function TwoFactorCard() {
  const toast = useToast();
  const meQ = useQuery(['me'], () => api.me(), { invalidateOn: ['me'] });
  const enabled = !!meQ.data?.totp_enabled;
  const [setup, setSetup] = useState(null); // { secret, uri } during enrollment
  const [code, setCode] = useState('');
  const [pw, setPw] = useState(''); // current password — required to enable or disable 2FA
  const [busy, setBusy] = useState(false);
  const [recovery, setRecovery] = useState(null); // string[] shown once after enable/regen
  const qrRef = useRef(null);

  useEffect(() => {
    if (setup && qrRef.current && window.QRCode) {
      qrRef.current.innerHTML = '';
      try { new window.QRCode(qrRef.current, { text: setup.uri, width: 168, height: 168, correctLevel: window.QRCode.CorrectLevel.M }); } catch (e) {}
    }
  }, [setup]);

  const start = async () => { setBusy(true); try { setSetup(await api.setup2FA(pw)); setPw(''); setCode(''); } catch (e) { toast.error(t('common.failed'), e.message); } finally { setBusy(false); } };
  const activate = async () => { setBusy(true); try { const r = await api.enable2FA(code.trim()); setSetup(null); setCode(''); meQ.refetch(); setRecovery(r.recovery_codes || []); toast.success(t('tfa.enabledToast')); } catch (e) { toast.error(t('tfa.enableFailed'), e.message); } finally { setBusy(false); } };
  const disable = async () => { setBusy(true); try { await api.disable2FA(pw, code.trim()); setPw(''); setCode(''); meQ.refetch(); toast.info(t('tfa.disabledToast')); } catch (e) { toast.error(t('tfa.disableFailed'), e.message); } finally { setBusy(false); } };
  const regen = async () => { setBusy(true); try { const r = await api.regenRecoveryCodes(code.trim()); setCode(''); setRecovery(r.recovery_codes || []); toast.success(t('tfa.regenerated')); } catch (e) { toast.error(t('tfa.regenFailed'), e.message); } finally { setBusy(false); } };

  // downloadCodes saves the recovery codes as a text file (client-side).
  const downloadCodes = () => {
    const text = t('tfa.fileHeader') + '\n' + t('tfa.fileNote') + '\n\n' + (recovery || []).join('\n') + '\n';
    const url = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
    const a = document.createElement('a'); a.href = url; a.download = 'rmm-ai-recovery-codes.txt';
    document.body.appendChild(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000);
  };

  return (
    <Card className="p-5 mb-5 max-w-2xl">
      <div className="flex items-center gap-2.5 mb-1">
        <Icon name="shield" size={16} className="text-muted" />
        <div className="text-[14px] font-semibold text-ink">{t('tfa.title')}</div>
        <span className={cx('text-[11px] px-2 py-0.5 rounded-md ml-auto', enabled ? 'bg-oksoft text-ok' : 'bg-elevated text-faint')}>{enabled ? t('tfa.on') : t('tfa.off')}</span>
      </div>
      <div className="text-[12.5px] text-muted mb-3">{t('tfa.intro')}</div>

      {recovery && (
        <div className="mb-4 rounded-xl border border-warn/40 bg-warn/[0.04] p-3.5 animate-scale-in">
          <div className="flex items-center gap-2 mb-1.5"><Icon name="key" size={14} className="text-warn" /><span className="text-[12.5px] font-semibold text-ink">{t('tfa.recoveryCodes')}</span></div>
          <div className="text-[11.5px] text-muted mb-2.5">{t('tfa.saveNow')}</div>
          <div className="grid grid-cols-2 gap-x-6 gap-y-1 rounded-lg border border-line bg-app px-3 py-2.5 mono text-[12.5px] text-ink">
            {recovery.map((c, i) => <div key={i} className="tracking-wide">{c}</div>)}
          </div>
          <div className="flex items-center gap-2 mt-3">
            <Button size="sm" variant="secondary" icon="download" onClick={downloadCodes}>{t('action.download')}</Button>
            <CopyButton value={recovery.join('\n')} size="sm" variant="ghost" />
            <Button size="sm" variant="primary" className="ml-auto" onClick={() => setRecovery(null)}>{t('tfa.savedThem')}</Button>
          </div>
        </div>
      )}

      {enabled && !setup && (
        <div className="space-y-2">
          <div className="flex items-end gap-2">
            <Field label={t('tfa.currentCode')} className="flex-1"><Input value={code} onChange={(e) => setCode(e.target.value)} placeholder="123456" inputMode="numeric" className="mono tracking-widest" /></Field>
            <Button variant="secondary" icon="refresh" loading={busy} disabled={code.trim().length !== 6} onClick={regen} title={t('tfa.newCodesHint')}>{t('tfa.newCodes')}</Button>
          </div>
          <div className="flex items-end gap-2">
            <Field label={t('tfa.accountPassword')} className="flex-1"><Input type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="current-password" placeholder="••••••••" /></Field>
            <Button variant="danger" loading={busy} disabled={code.trim().length !== 6 || !pw} onClick={disable}>{t('tfa.disable')}</Button>
          </div>
          <div className="text-[11px] text-faint">{t('tfa.enabledHelp')}</div>
        </div>
      )}

      {!enabled && !setup && (
        <div className="flex items-end gap-2 max-w-md">
          <Field label={t('tfa.accountPassword')} className="flex-1"><Input type="password" value={pw} onChange={(e) => setPw(e.target.value)} autoComplete="current-password" placeholder="••••••••" /></Field>
          <Button variant="primary" icon="shield" loading={busy} disabled={!pw} onClick={start}>{t('tfa.enable')}</Button>
        </div>
      )}

      {setup && (
        <div className="space-y-3 animate-fade-in">
          <div className="flex gap-4 flex-wrap">
            <div className="rounded-xl border border-line bg-white p-2 shrink-0" ref={qrRef} />
            <div className="min-w-0 flex-1">
              <div className="text-[12px] text-muted mb-1">{t('tfa.step1')}</div>
              <div className="flex items-center gap-2 rounded-lg border border-line bg-raised px-2.5 py-1.5"><span className="text-[12.5px] mono text-ink break-all flex-1">{String(setup.secret || '').replace(/(.{4})(?=.)/g, '$1 ')}</span><CopyButton value={setup.secret} size="sm" variant="ghost" /></div>
              <div className="text-[11px] text-faint mt-1.5">{t('tfa.issuer')}</div>
            </div>
          </div>
          <div className="flex items-end gap-2">
            <Field label={t('tfa.step2')} className="flex-1"><Input value={code} onChange={(e) => setCode(e.target.value)} placeholder="123456" inputMode="numeric" autoFocus className="mono tracking-widest" /></Field>
            <Button variant="ghost" onClick={() => { setSetup(null); setCode(''); }}>{t('action.cancel')}</Button>
            <Button variant="primary" loading={busy} disabled={code.trim().length !== 6} onClick={activate}>{t('tfa.activate')}</Button>
          </div>
        </div>
      )}
    </Card>
  );
}

// Event labels shared by the self-service card and the admin panel, so a rename
// lands in both places at once.
// Labels are t('notify.<event>.title|msg'); an event this build does not know
// shows its raw name and no description.
function notifyLabel(eventType) {
  const title = tEnum('notify', eventType + '.title');
  const known = title !== eventType + '.title';
  return { title: known ? title : eventType, msg: known ? t('notify.' + eventType + '.msg') : '' };
}

// NotificationsCard manages what the CURRENT user is notified about. The address
// is shown but not editable: it is also the address a password reset resolves,
// so changing it takes users.email.manage. Which events you receive carries no
// such risk and stays self-service for any role.
function NotificationsCard() {
  const toast = useToast();
  const prefsQ = useQuery(['my-notifications'], () => api.getMyNotifications(), { invalidateOn: ['my-notifications'] });
  const [rulePrefs, setRulePrefs] = useState(null);
  const [subs, setSubs] = useState(null);   // null until loaded: event_type -> enabled
  const [busy, setBusy] = useState(false);
  const [ruleSearch, setRuleSearch] = useState('');
  const data = prefsQ.data;
  const email = data?.email || '';
  const [sending, setSending] = useState(false);
  // Through the shared alert service, an unconfirmed address receives nothing.
  const needsConfirm = !!(data?.verification_required && email && !data?.email_verified);
  const sendConfirmation = async () => {
    setSending(true);
    try { await api.requestMyEmailVerification(); toast.success(t('notify.confirmSent'), t('notify.confirmSentTo', { email })); }
    catch (e) { toast.error(t('notify.confirmFailed'), e.message); }
    finally { setSending(false); }
  };

  useEffect(() => {
    if (!data) return;
    const next = {};
    (data.subscriptions || []).forEach((s) => { next[s.event_type] = s.enabled; });
    setSubs(next);
    setRulePrefs(data.rules || { mode: 'all', include_defaults: true, check_ids: [] });
  }, [data]);

  const save = async () => {
    setBusy(true);
    try {
      await api.updateMyNotifications({ subscriptions: subs, rules: rulePrefs });
      prefsQ.refetch();
      toast.success(t('notify.saved'), email ? t('notify.goesTo', { email }) : t('notify.noAddress'));
    } catch (e) { toast.error(t('notify.saveFailed'), e.message); }
    finally { setBusy(false); }
  };

  const availableRules = data?.available_rules || [];
  const query = ruleSearch.trim().toLocaleLowerCase();
  const matchingRules = availableRules.filter((item) => !query || (item.name + ' ' + window.checkType(item.type).label).toLocaleLowerCase().includes(query));

  if (!data || subs === null || rulePrefs === null) return <Skeleton className="h-56 w-full max-w-2xl rounded-2xl mb-5" />;
  return (
    <Card className="p-5 mb-5 max-w-2xl">
      <div className="flex items-center gap-2.5 mb-1">
        <Icon name="bell" size={16} className="text-muted" />
        <div className="text-[14px] font-semibold text-ink">{t('notify.title')}</div>
        <span className={cx('text-[11px] px-2 py-0.5 rounded-md ml-auto', email ? 'bg-oksoft text-ok' : 'bg-elevated text-faint')}>{email ? t('notify.on') : t('notify.noAddressBadge')}</span>
      </div>
      <div className="text-[12.5px] text-muted mb-3">{t('notify.scopeNote')}</div>

      {/* Preferences are pointless while nothing can be delivered, so say so up front. */}
      {!data.delivery_configured && (
        <div className="mb-3 flex items-start gap-2 rounded-lg border border-warn/25 bg-warnsoft px-3 py-2">
          <Icon name="info" size={14} className="text-warn mt-0.5 shrink-0" />
          <div className="text-[11.5px] text-muted">{t('notify.noMailServer')}</div>
        </div>
      )}

      {needsConfirm && (
        <div className="mb-3 flex items-start gap-2 rounded-lg border border-warn/25 bg-warnsoft px-3 py-2">
          <Icon name="alert" size={14} className="text-warn mt-0.5 shrink-0" />
          <div className="text-[11.5px] text-muted flex-1">{t('notify.unconfirmed')}</div>
          <Button size="sm" variant="secondary" icon="send" loading={sending} onClick={sendConfirmation}>{t('notify.sendConfirmation')}</Button>
        </div>
      )}

      <div className="space-y-3 max-w-md">
        <Field label={t('notify.yourAddress')} hint={t('notify.yourAddressHint')}>
          <div className="flex items-center gap-2 rounded-lg border border-line bg-app px-3 py-2">
            <Icon name="send" size={14} className="text-faint shrink-0" />
            <span className={cx('text-[12.5px] truncate', email ? 'text-ink mono' : 'text-faint')}>{email || t('notify.noAddress')}</span>
          </div>
        </Field>
      </div>

      <div className="mt-4 rounded-xl border border-line p-3 space-y-3">
        <div className="text-[13px] font-semibold text-ink">{t('notify.rulesTitle')}</div>
        <Select value={rulePrefs.mode} onChange={(e) => setRulePrefs((prev) => ({ ...prev, mode: e.target.value }))}><option value="all">{t('notify.rulesAll')}</option><option value="selected">{t('notify.rulesSelected')}</option></Select>
        <p className="text-[11.5px] text-muted">{t('notify.rulesHint')}</p>
        {rulePrefs.mode === 'selected' && <div className="space-y-3">
          <label className="flex items-center gap-2 text-[12px]"><Toggle checked={rulePrefs.include_defaults} disabled={!email} onChange={(value) => setRulePrefs((prev) => ({ ...prev, include_defaults: value }))} />{t('notify.rulesDefaults')}</label>
          {availableRules.length > 0 && <>
            <div className="relative"><Icon name="search" size={14} className="absolute left-3 top-1/2 -translate-y-1/2 text-faint pointer-events-none" /><Input value={ruleSearch} onChange={(e) => setRuleSearch(e.target.value)} placeholder={t('notify.rulesSearch')} aria-label={t('notify.rulesSearch')} aria-controls="notification-custom-rules" className="pl-9" /></div>
            <div className="text-[11.5px] text-faint" aria-live="polite">{t('notify.rulesCount', { shown: matchingRules.length, total: availableRules.length })}</div>
            <div id="notification-custom-rules" role="region" aria-label={t('notify.rulesTitle')} tabIndex={0} className="max-h-60 overflow-y-auto overscroll-contain scroll-area rounded-lg border border-line">
              {matchingRules.map((item) => <label key={item.id} className="h-12 px-3 flex items-center gap-3 text-[12px] border-b border-line last:border-0"><Toggle checked={(rulePrefs.check_ids || []).includes(item.id)} disabled={!email} onChange={(value) => setRulePrefs((prev) => ({ ...prev, check_ids: value ? [...new Set([...(prev.check_ids || []), item.id])] : (prev.check_ids || []).filter((id) => id !== item.id) }))} /><span className="min-w-0 flex-1"><span className="block truncate text-ink" title={item.name}>{item.name}</span><span className="block truncate text-[11px] text-muted">{window.checkType(item.type).label}</span></span></label>)}
              {!matchingRules.length && <p className="p-3 text-[11.5px] text-faint">{t('notify.rulesNoMatches')}</p>}
            </div>
          </>}
          {!availableRules.length && <p className="text-[11.5px] text-faint">{t('notify.rulesNone')}</p>}
        </div>}
      </div>
      <div className="mt-4 space-y-1.5">
        {(data.subscriptions || []).map((s) => (
          <div key={s.event_type} className="flex items-start gap-3 rounded-lg border border-line bg-app px-3 py-2.5">
            <div className="min-w-0 flex-1">
              <div className="text-[12.5px] font-medium text-ink">{notifyLabel(s.event_type).title}</div>
              <div className="text-[11.5px] text-muted">{notifyLabel(s.event_type).msg}</div>
            </div>
            <div className="pt-0.5"><Toggle checked={!!subs[s.event_type]} disabled={!email} onChange={(v) => setSubs((p) => ({ ...p, [s.event_type]: v }))} /></div>
          </div>
        ))}
      </div>

      <div className="flex items-center justify-between gap-3 mt-4">
        <div className="text-[11px] text-faint">{t('notify.recoveryNote')}</div>
        <Button variant="primary" icon="check" loading={busy} onClick={save}>{t('action.save')}</Button>
      </div>
    </Card>
  );
}

// Mirrors passwordProblem in internal/api/api_auth.go. The server is the
// authority; this exists so the form can say what is missing instead of leaving
// a grey button with no explanation, which is what operators hit.
function isCommonPassword(pw) {
  return ['passwordpassword', '123456789012', 'qwertyuiop12'].includes((pw || '').toLowerCase());
}
// A symbol is anything that is not a letter, a digit or a space — defined by
// exclusion so accented and non-Latin keyboards are accepted. The classes match
// Go's IsLetter, IsDigit and IsSpace: \p{N} would also leave out ² and ³, which
// the server counts as symbols.
function hasPasswordSymbol(pw) { return /[^\p{L}\p{Nd}\p{White_Space}]/u.test(pw); }
function passwordChecks(pw) {
  const value = pw || '';
  return [
    { key: 'min', label: t('pw.min'), ok: [...value].length >= 12 },
    { key: 'upper', label: t('pw.reqUpper'), ok: /\p{Lu}/u.test(value) },
    { key: 'symbol', label: t('pw.reqSymbol'), ok: hasPasswordSymbol(value) },
  ];
}
function passwordProblem(pw, username = '') {
  if (!pw) return t('pw.enter');
  if ([...pw].length < 12) return t('pw.min');
  if (!/\p{Lu}/u.test(pw)) return t('pw.upper');
  if (!hasPasswordSymbol(pw)) return t('pw.symbol');
  const lower = pw.toLowerCase();
  if (username && lower === username.toLowerCase()) return t('pw.notUsername');
  if (isCommonPassword(pw)) return t('pw.common');
  return '';
}
// Mirrors validEmail in internal/api/api_notifications.go (deliberately shallow).
// A domain without a dot passes, as it does there: a self-hosted install may use
// an internal mail server (admin@mailserver). The characters refused below are
// ones mail.ParseAddress does not take in a bare address, so one pasted with a
// port (ops@example.com:443) is caught here.
function emailProblem(raw) {
  const v = (raw || '').trim();
  if (!v) return '';
  if (v.length > 254 || /[\s<>()[\]:;,\\"]/.test(v)) return t('users.invalidEmail');
  const parts = v.split('@');
  if (parts.length !== 2) return t('users.invalidEmail');
  const [local, domain] = parts;
  if (!local || local.length > 64 || local.startsWith('.') || local.endsWith('.') || local.includes('..')) return t('users.invalidEmail');
  if (!domain || domain.startsWith('.') || domain.endsWith('.') || domain.includes('..')) return t('users.invalidEmail');
  return '';
}

function UsersPanel({ canAdmin }) {
  const toast = useToast();
  const { can } = useAuth();
  // Setting an address is its own permission on top of users.manage: it is where
  // a password reset lands, so it can hand over an account that has no 2FA.
  const canEmail = can('users.email.manage');
  const usersQ = useQuery(['users'], () => api.listUsers(), { invalidateOn: ['users'] });
  const rolesQ = useQuery(['roles'], () => api.listRoles(), { invalidateOn: ['roles'] });
  const [creating, setCreating] = useState(false);
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [newRole, setNewRole] = useState('tech');
  const [scopes, setScopes] = useState([]); // [] = full access
  const [scopeMode, setScopeMode] = useState('full');     // new user's picker mode
  const [editScopeMode, setEditScopeMode] = useState('full'); // edited user's picker mode
  const [confirmDel, setConfirmDel] = useState(null);
  const [confirmReset, setConfirmReset] = useState(null);
  const [editUser, setEditUser] = useState(null);   // user whose scope is being edited
  const [editScopes, setEditScopes] = useState([]);
  const [editLoading, setEditLoading] = useState(false);
  const [editSaving, setEditSaving] = useState(false);
  const [roleBusy, setRoleBusy] = useState('');
  const [pendingRole, setPendingRole] = useState(null);
  const [confirmScopeSave, setConfirmScopeSave] = useState(false);
  const [newEmail, setNewEmail] = useState('');
  const [createTouched, setCreateTouched] = useState({ username: false, password: false, email: false });
  const [createError, setCreateError] = useState('');
  const [createBusy, setCreateBusy] = useState(false);
  const [editEmail, setEditEmail] = useState(null); // { user, value } while editing an address
  // Through the shared alert service, alerts reach only confirmed addresses.
  const resendConfirmation = async (u) => {
    try { await api.requestUserEmailVerification(u.id); toast.success(t('users.confirmationSent'), u.email); }
    catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const [emailBusy, setEmailBusy] = useState(false);
  const [confirmDisable, setConfirmDisable] = useState(null);
  // A user's own MeshCentral account matters only when the server signs them
  // in with a login token; without one, MeshCentral asks for its own sign-in.
  const cfgQ = useQuery(['config'], () => api.getConfig(), {});
  // Naming one takes settings.manage as well, as naming the shared one does.
  const meshTokens = !!(cfgQ.data?.remote?.meshcentral_enabled && cfgQ.data?.remote?.meshcentral_token_set);
  const canMesh = meshTokens && can('settings.manage');
  const [editMesh, setEditMesh] = useState(null); // { user, value } while editing a MeshCentral account
  const [meshBusy, setMeshBusy] = useState(false);
  const saveMesh = async () => {
    if (!editMesh) return;
    setMeshBusy(true);
    try {
      const r = await api.setUserMeshCentral(editMesh.user.id, editMesh.value.trim());
      const account = r?.meshcentral_user || '';
      setEditMesh(null); usersQ.refetch();
      toast.success(t('users.meshAccountSaved'), account ? t('users.meshAccountNow', { user: editMesh.user.username, account }) : t('users.meshAccountNone', { user: editMesh.user.username }));
    } catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setMeshBusy(false); }
  };
  const users = usersQ.data?.users || [];
  const roles = rolesQ.data?.roles || [{ key: 'readonly', name: t('users.roleReadonly') }, { key: 'tech', name: t('tok.technician') }, { key: 'admin', name: t('tok.administrator') }];
  const roleLabel = (r) => r.name ? `${r.key} — ${r.name}` : r.key;

  const reset = () => { setUsername(''); setPassword(''); setNewRole('tech'); setScopes([]); setScopeMode('full'); setNewEmail(''); setCreateTouched({ username: false, password: false, email: false }); setCreateError(''); setCreateBusy(false); setCreating(false); };
  const touchCreate = (field) => setCreateTouched((prev) => (prev[field] ? prev : { ...prev, [field]: true }));
  const clearCreateError = () => { if (createError) setCreateError(''); };
  // "Restricted to…" with nothing selected sends the same empty list as full
  // access, so saving it would quietly grant the fleet. Both forms refuse it.
  const scopeIncomplete = (mode, list) => mode === 'restricted' && list.length === 0;
  const trimmedUsername = username.trim();
  const trimmedEmail = newEmail.trim();
  const usernameTaken = !!trimmedUsername && users.some((u) => u.username === trimmedUsername);
  const usernameErr = !trimmedUsername ? t('users.enterUsername') : (usernameTaken ? t('users.usernameTaken') : '');
  const pwErr = passwordProblem(password, trimmedUsername);
  const emailTaken = canEmail && !!trimmedEmail && users.some((u) => (u.email || '').toLowerCase() === trimmedEmail.toLowerCase());
  const emailErr = canEmail ? (emailProblem(trimmedEmail) || (emailTaken ? t('users.emailTaken') : '')) : '';
  const createScopeMissing = newRole !== 'admin' && scopeIncomplete(scopeMode, scopes);
  const createBlockReason = usernameErr || pwErr || emailErr || (createScopeMissing ? t('users.selectScope') : '');
  const showUsernameErr = !!usernameErr && (createTouched.username || usernameTaken);
  // Leaving the password field empty is not an error; trying to create the
  // user with it empty is (create() marks every field).
  const pwActive = password.length > 0 || createTouched.password;
  const showPasswordErr = !!pwErr && pwActive;
  const showEmailErr = !!emailErr && (createTouched.email || emailTaken);
  const create = async () => {
    setCreateTouched({ username: true, password: true, email: true });
    if (createBlockReason || createBusy) return;
    setCreateBusy(true);
    setCreateError('');
    try {
      await api.createUser({ username: trimmedUsername, password, role: newRole, email: trimmedEmail, scopes: scopes.map((s) => ({ scope_type: s.scope_type, scope_id: s.scope_id })) });
      reset(); toast.success(t('users.created'), scopes.length ? t('users.scopes', { n: scopes.length }) : t('users.fullAccess'));
    } catch (e) {
      setCreateError(e.message || t('common.failed'));
      toast.error(t('common.failed'), e.message);
      // createUser writes the account before applying the optional email, so a
      // failing email step can still leave the new user in the database.
      usersQ.refetch();
      setCreateBusy(false);
    }
  };
  // Setting someone else's address is an onboarding convenience: a technician
  // should hear about their devices before their first sign-in. A new address
  // is checked as on the create form: blank turns their email off, anything
  // else must look like an address that no other user already has. The address
  // they already have is left alone, even one the stricter console check would
  // refuse (an address literal, ana@[192.0.2.1], which the server accepts).
  const editEmailValue = (editEmail?.value || '').trim();
  const editEmailChanged = !!editEmail && editEmailValue.toLowerCase() !== (editEmail.user?.email || '').toLowerCase();
  const editEmailTaken = editEmailChanged && !!editEmailValue && users.some((u) => u.id !== editEmail.user.id && (u.email || '').toLowerCase() === editEmailValue.toLowerCase());
  const editEmailErr = editEmailChanged ? (emailProblem(editEmailValue) || (editEmailTaken ? t('users.emailTaken') : '')) : '';
  const showEditEmailErr = !!editEmailErr && (!!editEmail?.touched || editEmailTaken);
  const saveEmail = async () => {
    if (!editEmail || emailBusy) return;
    if (editEmailErr) { setEditEmail((s) => ({ ...s, touched: true })); return; }
    setEmailBusy(true);
    try {
      await api.setUserEmail(editEmail.user.id, editEmail.value.trim());
      setEditEmail(null); usersQ.refetch();
      toast.success(t('users.addressUpdated'), editEmail.value.trim() ? t('users.nowReceives', { user: editEmail.user.username }) : t('users.alertsOff', { user: editEmail.user.username }));
    } catch (e) { toast.error(t('users.addressFailed'), e.message); }
    finally { setEmailBusy(false); }
  };
  const toggleDisabled = async (u) => {
    try {
      await api.setUserDisabled(u.id, !u.disabled_at);
      setConfirmDisable(null);
      usersQ.refetch();
      toast.success(u.disabled_at ? t('users.enabled') : t('users.disabled'),
        u.disabled_at ? t('users.canSignIn', { user: u.username }) : t('users.signedOut', { user: u.username }));
    } catch (e) { toast.error(t('common.failed'), e.message); }
  };
  const del = async (id) => { try { await api.deleteUser(id); toast.info(t('users.removed')); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const reset2fa = async (u) => { try { await api.reset2FA(u.id); toast.info(t('users.tfaReset'), t('users.tfaResetMsg', { user: u.username })); usersQ.refetch(); } catch (e) { toast.error(t('common.failed'), e.message); } };
  const changeRole = async () => {
    const u = pendingRole?.user, role = pendingRole?.role;
    if (!u || !role || role === u.role) { setPendingRole(null); return; }
    setRoleBusy(u.id);
    try {
      await api.updateUserRole(u.id, role);
      toast.success(t('users.roleUpdated'), t('users.isNow', { user: u.username, role }));
      setPendingRole(null);
      usersQ.refetch();
    } catch (e) { toast.error(t('users.roleFailed'), e.message); }
    finally { setRoleBusy(''); }
  };

  // Open the scope editor: fetch the user's current scopes first, then render the
  // picker (so its mode initializes from the loaded selection).
  const openEdit = async (u) => {
    setEditUser(u); setEditLoading(true); setEditScopes([]); setEditScopeMode('full');
    try {
      const r = await api.getUserScopes(u.id);
      const loaded = (r.scopes || []).map((s) => ({ scope_type: s.scope_type, scope_id: s.scope_id }));
      setEditScopes(loaded);
      setEditScopeMode(loaded.length ? 'restricted' : 'full');
    } catch (e) {
      // Opening the picker on a failed load would show an empty selection that
      // looks like "full access", and saving it would grant exactly that.
      toast.error(t('users.scopeLoadFailed'), e.message);
      setEditUser(null);
    }
    finally { setEditLoading(false); }
  };
  const saveEdit = async () => {
    setEditSaving(true);
    try {
      await api.setUserScopes(editUser.id, editScopes.map((s) => ({ scope_type: s.scope_type, scope_id: s.scope_id })));
      toast.success(t('users.scopeUpdated'), editScopes.length ? t('users.scopes', { n: editScopes.length }) : t('users.fullAccess'));
      setConfirmScopeSave(false);
      setEditUser(null);
    } catch (e) { toast.error(t('common.failed'), e.message); }
    finally { setConfirmScopeSave(false); setEditSaving(false); }
  };

  return (
    <Card className="overflow-hidden">
      <div className="flex items-center justify-between px-4 h-12 border-b border-line">
        <div className="text-[13px] font-semibold text-ink">{t('users.title')} <span className="text-faint font-normal">({users.length})</span></div>
        {canAdmin && <Button size="sm" variant="primary" icon="plus" onClick={() => setCreating(true)}>{t('users.add')}</Button>}
      </div>
      {!canAdmin && <div className="px-4 py-2.5 text-[12px] text-faint bg-elevated/30 border-b border-line flex items-center gap-1.5"><Icon name="info" size={13} />{t('users.needPerm')}</div>}
      <table className="w-full text-left">
        <thead><tr className="text-[11px] uppercase tracking-wide text-faint border-b border-line"><th className="font-semibold px-4 py-2.5">{t('users.col.user')}</th><th className="font-semibold px-3 py-2.5">{t('users.col.alertsTo')}</th><th className="font-semibold px-3 py-2.5">{t('users.col.role')}</th><th className="font-semibold px-3 py-2.5">{t('users.col.created')}</th><th className="font-semibold px-4 py-2.5 text-right">{t('alerts.col.actions')}</th></tr></thead>
        <tbody className="divide-y divide-line">
          {users.map((u) => (
            <tr key={u.id} className="hover:bg-elevated/40 transition">
              <td className="px-4 py-3"><div className="flex items-center gap-2.5">
                <Avatar name={u.username} size={28} />
                <span className={cx('text-[13px] font-medium', u.disabled_at ? 'text-faint line-through' : 'text-ink')}>{u.username}</span>
                {u.disabled_at && <span className="text-[10.5px] px-1.5 py-0.5 rounded-sm bg-elevated text-faint" title={t('users.disabledAt', { when: fmtTime(u.disabled_at) })}>{t('users.disabledBadge')}</span>}
                {meshTokens && u.meshcentral_user && <span className="text-[10.5px] mono px-1.5 py-0.5 rounded-sm bg-elevated text-muted" title={t('users.meshAccount')}>{u.meshcentral_user}</span>}
              </div></td>
              <td className="px-3 py-3 text-[12px] mono">
                {u.email ? <span className="text-muted">{u.email}</span> : <span className="text-faint">{t('users.noAlerts')}</span>}
                {u.email && (u.email_verified_at
                  ? <span className="ml-1.5 font-sans text-[10.5px] px-1.5 py-0.5 rounded-sm bg-oksoft text-ok" title={t('users.confirmedAt', { when: fmtTime(u.email_verified_at) })}>{t('users.confirmed')}</span>
                  : <span className="ml-1.5 font-sans text-[10.5px] px-1.5 py-0.5 rounded-sm bg-warnsoft text-warn" title={t('users.unconfirmedHint')}>{t('users.unconfirmed')}</span>)}
              </td>
              <td className="px-3 py-3">
                {canAdmin && u.username !== 'admin'
                  ? <Select value={u.role} disabled={roleBusy === u.id} onChange={(e) => setPendingRole({ user: u, role: e.target.value })} className="h-8 min-w-28">{roles.map((r) => <option key={r.key} value={r.key}>{r.key}</option>)}</Select>
                  : <RoleBadge role={u.role} />}
              </td>
              <td className="px-3 py-3 text-[12px] text-muted tabular">{fmtTime(u.created_at)}</td>
              <td className="px-4 py-3 text-right">
                {/* One kebab per row rather than a row of buttons: the actions
                    are per-user and mostly rare, and Remove sat one slip away
                    from Disable. Same Dropdown/MenuItem the device and site rows
                    use. The built-in admin keeps only the actions it may have,
                    so the menu is omitted entirely when nothing is left. */}
                {canAdmin && (canEmail || canMesh || u.role !== 'admin' || u.totp_enabled || u.username !== 'admin') && (
                  <div className="flex items-center justify-end">
                    <Dropdown align="right" width="w-56" trigger={
                      <button className="text-faint hover:text-ink p-1.5 -mr-1 rounded-lg hover:bg-elevated" title={t('users.actionsFor', { user: u.username })} aria-label={t('users.actionsFor', { user: u.username })}>
                        <Icon name="dots" size={16} fill />
                      </button>}>
                      {canEmail && <MenuItem icon="send" onClick={() => setEditEmail({ user: u, value: u.email || '' })} hint={u.email ? undefined : t('users.unset')}>{t('users.emailAddress')}</MenuItem>}
                      {canEmail && u.email && !u.email_verified_at && <MenuItem icon="send" onClick={() => resendConfirmation(u)}>{t('users.resendConfirmation')}</MenuItem>}
                      {u.role !== 'admin' && <MenuItem icon="shield" onClick={() => openEdit(u)}>{t('users.accessScope')}</MenuItem>}
                      {canMesh && <MenuItem icon="external" onClick={() => setEditMesh({ user: u, value: u.meshcentral_user || '' })} hint={u.meshcentral_user ? undefined : t('users.unset')}>{t('users.meshAccount')}</MenuItem>}
                      {u.totp_enabled && <MenuItem icon="key" onClick={() => setConfirmReset(u)}>{t('users.reset2fa')}</MenuItem>}
                      {/* Withdrawing and deleting access are separated from the
                          rest: they are the two that are painful to undo. */}
                      {u.username !== 'admin' && <div className="my-1 border-t border-line" />}
                      {u.username !== 'admin' && (u.disabled_at
                        ? <MenuItem icon="check" onClick={() => toggleDisabled(u)}>{t('users.enableSignIn')}</MenuItem>
                        : <MenuItem icon="lock" onClick={() => setConfirmDisable(u)}>{t('users.disableSignIn')}</MenuItem>)}
                      {u.username !== 'admin' && <MenuItem icon="trash" danger onClick={() => setConfirmDel(u)}>{t('users.remove')}</MenuItem>}
                    </Dropdown>
                  </div>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <Modal open={creating} onClose={() => { if (!createBusy) reset(); }} width="max-w-lg">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-4">{t('users.add')}</div>
          {createError && (
            <div role="alert" className="mb-4 flex items-start gap-2 rounded-xl border border-bad/30 bg-badsoft px-3 py-2.5 text-[12px] text-bad">
              <Icon name="alert" size={14} className="mt-0.5 shrink-0" />
              <span>{createError}</span>
            </div>
          )}
          <div className="space-y-3.5">
            <Field label={<span>{t('users.username')}<span className="text-bad ml-0.5" aria-hidden="true">*</span></span>}>
              <Input value={username} required autoFocus autoComplete="username"
                placeholder="tech@company" // i18n-ignore: an example identifier
                aria-invalid={showUsernameErr} aria-describedby="create-user-username-hint"
                onChange={(e) => { setUsername(e.target.value); clearCreateError(); }}
                onBlur={() => touchCreate('username')}
                onKeyDown={(e) => { if (e.key === 'Enter') create(); }}
                className={showUsernameErr ? 'border-bad' : ''} />
              <div id="create-user-username-hint" aria-live="polite" className={cx('mt-1.5 text-[11.5px]', showUsernameErr ? 'flex items-center gap-1.5 text-bad' : 'text-muted')}>
                {showUsernameErr && <Icon name="alert" size={12} className="shrink-0" />}
                <span>{showUsernameErr ? usernameErr : t('users.usernameHint')}</span>
              </div>
            </Field>
            <Field label={
              <PasswordFieldLabel met={password.length > 0 && !pwErr}>
                <span>{t('users.password')}<span className="text-bad ml-0.5" aria-hidden="true">*</span></span>
              </PasswordFieldLabel>
            }>
              <Input type="password" value={password} required autoComplete="new-password"
                placeholder={t('users.passwordPlaceholder')}
                aria-invalid={showPasswordErr} aria-describedby="create-user-password-hint"
                onChange={(e) => { setPassword(e.target.value); clearCreateError(); }}
                onKeyDown={(e) => { if (e.key === 'Enter') create(); }}
                className={showPasswordErr ? 'border-bad' : ''} />
              <PasswordRules id="create-user-password-hint" password={password} username={trimmedUsername} active={pwActive} />
            </Field>
            {/* Offered only to operators who may set it — the backend rejects an
                address from anyone without users.email.manage. */}
            {canEmail && (
              <Field label={<span>{t('users.emailAddress')}<span className="ml-1.5 text-[11px] font-normal text-muted">({t('users.optional')})</span></span>}>
                <Input type="email" value={newEmail} placeholder="tech@company.com" autoComplete="off"
                  aria-invalid={showEmailErr} aria-describedby="create-user-email-hint"
                  onChange={(e) => { setNewEmail(e.target.value); clearCreateError(); }}
                  onBlur={() => touchCreate('email')}
                  onKeyDown={(e) => { if (e.key === 'Enter') create(); }}
                  className={showEmailErr ? 'border-bad' : ''} />
                <div id="create-user-email-hint" aria-live="polite" className={cx('mt-1.5 text-[11.5px]', showEmailErr ? 'flex items-center gap-1.5 text-bad' : 'text-muted')}>
                  {showEmailErr && <Icon name="alert" size={12} className="shrink-0" />}
                  <span>{showEmailErr ? emailErr : t('users.emailHint')}</span>
                </div>
              </Field>
            )}
            <Field label={t('users.col.role')}><Select value={newRole} onChange={(e) => { setNewRole(e.target.value); clearCreateError(); }}>{roles.map((r) => <option key={r.key} value={r.key}>{roleLabel(r)}</option>)}</Select></Field>
            {newRole === 'admin'
              ? <div className="text-[11.5px] text-muted flex items-center gap-1.5"><Icon name="info" size={13} className="shrink-0" />{t('users.adminsFull')}</div>
              : <Field label={t('users.accessScope')}><ScopePicker scopes={scopes} setScopes={setScopes} mode={scopeMode} setMode={setScopeMode} /></Field>}
          </div>
          <div className="flex justify-end gap-2 mt-5"><Button variant="ghost" onClick={reset} disabled={createBusy}>{t('action.cancel')}</Button><Button variant="primary" loading={createBusy} onClick={create}
            disabled={createBusy || !!usernameErr || !!pwErr || !!emailErr || (newRole !== 'admin' && scopeIncomplete(scopeMode, scopes))}
            title={createBlockReason || undefined}>{t('users.create')}</Button></div>
        </div>
      </Modal>
      <ConfirmDialog open={!!confirmDel} onClose={() => setConfirmDel(null)} onConfirm={() => del(confirmDel.id)} danger title={t('users.removeTitle')} body={t('users.removeBody', { user: confirmDel?.username || '' })} confirmLabel={t('users.remove')} />
      <Modal open={!!editEmail} onClose={() => { if (!emailBusy) setEditEmail(null); }} width="max-w-md">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-1">{t('users.emailAddress')}</div>
          <div className="text-[12px] text-muted mb-4">{t('users.emailFor', { user: editEmail?.user?.username || '' })}</div>
          <Field label={t('users.emailAddress')}>
            <Input type="email" value={editEmail?.value || ''} autoFocus autoComplete="off" placeholder="tech@company.com"
              aria-invalid={showEditEmailErr} aria-describedby="edit-user-email-hint"
              onChange={(e) => setEditEmail((s) => ({ ...s, value: e.target.value }))}
              onBlur={() => setEditEmail((s) => (s && !s.touched ? { ...s, touched: true } : s))}
              onKeyDown={(e) => { if (e.key === 'Enter') saveEmail(); }} />
            <div id="edit-user-email-hint" aria-live="polite" className={cx('mt-1.5 text-[11.5px]', showEditEmailErr ? 'flex items-center gap-1.5 text-bad' : 'text-muted')}>
              {showEditEmailErr && <Icon name="alert" size={12} className="shrink-0" />}
              <span>{showEditEmailErr ? editEmailErr : t('users.emailResetHint')}</span>
            </div>
          </Field>
          {/* The reset destination is an authentication factor, so a change to an
              address that already exists is worth a beat of hesitation. */}
          {editEmail && (editEmail.value || '').trim() !== (editEmail.user?.email || '') && (editEmail.user?.email || '') !== '' && (
            <div className="mt-3 flex items-start gap-2 rounded-lg border border-warn/25 bg-warnsoft px-3 py-2">
              <Icon name="info" size={14} className="text-warn mt-0.5 shrink-0" />
              <div className="text-[11.5px] text-muted">{t('users.emailMoveWarning')}</div>
            </div>
          )}
          <div className="flex justify-end gap-2 mt-5"><Button variant="ghost" onClick={() => setEditEmail(null)} disabled={emailBusy}>{t('action.cancel')}</Button><Button variant="primary" loading={emailBusy} onClick={saveEmail} disabled={emailBusy || showEditEmailErr}>{t('users.saveAddress')}</Button></div>
        </div>
      </Modal>
      <Modal open={!!editMesh} onClose={() => { if (!meshBusy) setEditMesh(null); }} width="max-w-md">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-1">{t('users.meshAccount')}</div>
          <div className="text-[12px] text-muted mb-4">{t('users.meshAccountFor', { user: editMesh?.user?.username || '' })}</div>
          <Field label={t('users.meshAccount')} hint={t('users.meshAccountHint')}>
            <Input className="mono" value={editMesh?.value || ''} autoFocus autoComplete="off" placeholder="tech1" /* i18n-ignore: an example account name */
              onChange={(e) => setEditMesh((s) => ({ ...s, value: e.target.value }))}
              onKeyDown={(e) => { if (e.key === 'Enter') saveMesh(); }} />
          </Field>
          <div className="flex justify-end gap-2 mt-5"><Button variant="ghost" onClick={() => setEditMesh(null)} disabled={meshBusy}>{t('action.cancel')}</Button><Button variant="primary" loading={meshBusy} onClick={saveMesh}>{t('users.saveMeshAccount')}</Button></div>
        </div>
      </Modal>
      <Modal open={!!editUser} onClose={() => { if (!editSaving) { setConfirmScopeSave(false); setEditUser(null); } }} width="max-w-lg">
        <div className="p-5">
          <div className="text-[15px] font-semibold text-ink mb-1">{t('users.accessScope')}</div>
          <div className="text-[12px] text-muted mb-4">{t('users.scopeHint', { user: editUser?.username || '' })}</div>
          {editLoading
            ? <div className="py-8 flex items-center justify-center gap-2 text-faint text-[12.5px]"><Spinner size={14} />{t('users.loadingScope')}</div>
            : <ScopePicker key={editUser?.id} scopes={editScopes} setScopes={setEditScopes} mode={editScopeMode} setMode={setEditScopeMode} />}
          <div className="flex justify-end gap-2 mt-5"><Button variant="ghost" onClick={() => setEditUser(null)} disabled={editSaving}>{t('action.cancel')}</Button><Button variant="primary" loading={editSaving}
            disabled={editLoading || scopeIncomplete(editScopeMode, editScopes)}
            title={scopeIncomplete(editScopeMode, editScopes) ? t('users.selectScope') : undefined}
            onClick={() => setConfirmScopeSave(true)}>{t('users.saveScope')}</Button></div>
        </div>
      </Modal>
      <ConfirmDialog open={!!confirmReset} onClose={() => setConfirmReset(null)} onConfirm={() => reset2fa(confirmReset)} danger title={t('users.reset2faTitle')} body={t('users.reset2faBody', { user: confirmReset?.username || '' })} confirmLabel={t('users.reset2fa')} />
      <ConfirmDialog open={!!pendingRole} onClose={() => setPendingRole(null)} onConfirm={changeRole} title={t('users.changeRoleTitle')} body={t('users.changeRoleBody', { user: pendingRole?.user?.username || '', from: pendingRole?.user?.role || '', to: pendingRole?.role || '' })} confirmLabel={t('users.changeRole')} />
      <ConfirmDialog open={confirmScopeSave} onClose={() => setConfirmScopeSave(false)} onConfirm={saveEdit} title={t('users.saveScopeTitle')} body={t('users.saveScopeBody', { user: editUser?.username || '', scope: editScopes.length ? t('users.selectedScopes', { n: editScopes.length }) : t('users.fullAccess') })} confirmLabel={t('users.saveScope')} />
      <ConfirmDialog open={!!confirmDisable} onClose={() => setConfirmDisable(null)} onConfirm={() => toggleDisabled(confirmDisable)}
        title={t('users.disableTitle')} confirmLabel={t('users.disableConfirm')}
        body={t('users.disableBody', { user: confirmDisable?.username || '' })} />
    </Card>
  );
}

function RolesPanel() {
  const toast = useToast();
  const rolesQ = useQuery(['roles'], () => api.listRoles(), { invalidateOn: ['roles'] });
  const permsQ = useQuery(['permissions'], () => api.listPermissions(), { invalidateOn: ['roles'] });
  const [editing, setEditing] = useState(null);
  const [confirmDel, setConfirmDel] = useState(null);
  const roles = rolesQ.data?.roles || [];
  const permissions = permsQ.data?.permissions || [];

  const cloneRole = (r) => setEditing({ key: '', name: t('roles.copyName', { name: r.name }), description: r.description || '', permissions: r.permissions || [], system: false, _new: true });
  const del = async () => {
    if (!confirmDel) return;
    try { await api.deleteRole(confirmDel.key); window.dataBus.emit('roles'); toast.info(t('roles.deleted')); }
    catch (e) { toast.error(t('roles.deleteFailed'), e.message); }
    finally { setConfirmDel(null); }
  };

  return (
    <Card className="overflow-hidden">
      <div className="flex items-center justify-between px-4 h-12 border-b border-line">
        <div className="text-[13px] font-semibold text-ink">{t('roles.title')} <span className="text-faint font-normal">({roles.length})</span></div>
        <Button size="sm" variant="primary" icon="plus" onClick={() => setEditing({ key: '', name: '', description: '', permissions: [], _new: true })}>{t('roles.new')}</Button>
      </div>
      <div className="divide-y divide-line">
        {roles.map((r) => (
          <div key={r.key} className="px-4 py-3 flex items-center gap-3 hover:bg-elevated/30 transition">
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2"><RoleBadge role={r.key} /><span className="text-[13px] font-semibold text-ink truncate">{r.name}</span>{r.system && <span className="text-[10.5px] uppercase text-faint border border-line2 rounded-sm px-1.5 py-0.5">{t('roles.system')}</span>}</div>
              <div className="text-[12px] text-muted mt-1 truncate">{r.description || t('pol.noDescription')}</div>
            </div>
            <div className="text-[11.5px] text-faint tabular hidden sm:block">{t('roles.permCount', { n: (r.permissions || []).length })}</div>
            <Button size="sm" variant="ghost" icon="eye" onClick={() => setEditing(r)}>{r.system ? t('roles.view') : t('action.edit')}</Button>
            <Button size="sm" variant="ghost" icon="copy" onClick={() => cloneRole(r)}>{t('roles.clone')}</Button>
            {!r.system && <Button size="sm" variant="ghost" icon="trash" onClick={() => setConfirmDel(r)} />}
          </div>
        ))}
        {!rolesQ.loading && roles.length === 0 && <EmptyState icon="shield" title={t('roles.none')} msg={t('roles.noneMsg')} />}
      </div>
      {editing && <RoleEditor role={editing} roles={roles} permissions={permissions} onClose={() => setEditing(null)} />}
      <ConfirmDialog open={!!confirmDel} onClose={() => setConfirmDel(null)} onConfirm={del} danger title={t('roles.deleteTitle')} body={t('roles.deleteBody', { role: confirmDel?.key || '' })} confirmLabel={t('roles.deleteConfirm')} />
    </Card>
  );
}

// A permission's label and description arrive from the server in English; the
// console shows its own translation when it has one for that permission key, and
// the server's text for a permission this build does not know yet.
function permText(p, field) {
  const key = 'perm.' + p.key + '.' + field;
  const s = t(key);
  return s === key ? (field === 'label' ? p.label : p.description) : s;
}

function RoleEditor({ role, roles, permissions, onClose }) {
  const toast = useToast();
  const isNew = !!role._new;
  const readOnly = role.system && !isNew;
  const [name, setName] = useState(role.name || '');
  const [description, setDescription] = useState(role.description || '');
  const [selected, setSelected] = useState(new Set(role.permissions || []));
  const [busy, setBusy] = useState(false);
  const groups = permissions.reduce((acc, p) => { (acc[p.group] = acc[p.group] || []).push(p); return acc; }, {});
  const toggle = (p) => setSelected((prev) => { const next = new Set(prev); next.has(p) ? next.delete(p) : next.add(p); return next; });
  const slug = (v) => (v || '')
    .normalize('NFKD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9_.-]+/g, '-')
    .replace(/^[^a-z0-9]+|[^a-z0-9]+$/g, '')
    .slice(0, 64)
    .replace(/[^a-z0-9]+$/g, '');
  const existingKeys = new Set((roles || []).map((r) => r.key).filter((k) => !(!isNew && k === role.key)));
  const makeKey = () => {
    const base = slug(name) || 'role';
    let key = base.length >= 2 ? base : base + '-role';
    let i = 2;
    while (existingKeys.has(key)) {
      const suffix = '-' + i++;
      key = base.slice(0, 64 - suffix.length) + suffix;
    }
    return key;
  };
  const generatedKey = isNew ? makeKey() : role.key;
  const save = async () => {
    setBusy(true);
    const body = { name, description, permissions: Array.from(selected).sort() };
    if (isNew) body.key = generatedKey;
    try {
      if (isNew) await api.createRole(body); else await api.updateRole(role.key, body);
      window.dataBus.emit('roles'); toast.success(isNew ? t('roles.created') : t('roles.saved')); onClose();
    } catch (e) { toast.error(t('roles.saveFailed'), e.message); }
    finally { setBusy(false); }
  };

  return (
    <Drawer open onClose={onClose} width="max-w-[760px]">
      <div className="px-5 py-4 border-b border-line flex items-center gap-3">
        <div className="h-9 w-9 rounded-xl bg-raised border border-line flex items-center justify-center text-muted"><Icon name="shield" size={17} /></div>
        <div className="flex-1"><div className="text-[15px] font-semibold text-ink">{isNew ? t('roles.new') : role.name}</div><div className="text-[12px] text-faint">{readOnly ? t('roles.systemRole') : t('roles.customRole')}</div></div>
        <button onClick={onClose} className="text-faint hover:text-ink p-1"><Icon name="close" size={18} /></button>
      </div>
      <div className="flex-1 overflow-y-auto scroll-area p-5 space-y-4">
        <Field label={t('checks.name')} hint={isNew ? t('roles.keyGenerated', { key: generatedKey }) : t('roles.key', { key: role.key })}><Input value={name} onChange={(e) => setName(e.target.value)} disabled={readOnly} placeholder={t('roles.namePlaceholder')} /></Field>
        <Field label={t('common.description')}><Input value={description} onChange={(e) => setDescription(e.target.value)} disabled={readOnly} placeholder={t('roles.descPlaceholder')} /></Field>
        {Object.entries(groups).map(([group, items]) => (
          <div key={group} className="rounded-xl border border-line bg-card overflow-hidden">
            <div className="px-3.5 py-2.5 border-b border-line text-[12.5px] font-semibold text-ink">{tEnum('perm.group', group)}</div>
            <div className="grid sm:grid-cols-2 gap-0 divide-y sm:divide-y-0 sm:divide-x divide-line">
              {items.map((p) => (
                <label key={p.key} className={cx('flex gap-2.5 px-3.5 py-3 cursor-pointer hover:bg-elevated/30', readOnly && 'cursor-default opacity-75')}>
                  <input type="checkbox" checked={selected.has(p.key)} disabled={readOnly} onChange={() => toggle(p.key)} className="mt-0.5 h-4 w-4 accent-brand" />
                  <span className="min-w-0"><span className="block text-[12.5px] text-ink font-medium">{permText(p, 'label')}</span><span className="block text-[11.5px] text-faint leading-snug">{permText(p, 'desc')}</span><span className="block text-[10.5px] text-faint mono mt-1">{p.key}</span></span>
                </label>
              ))}
            </div>
          </div>
        ))}
      </div>
      {!readOnly && <div className="px-5 py-3.5 border-t border-line flex justify-end gap-2"><Button variant="ghost" onClick={onClose}>{t('action.cancel')}</Button><Button variant="primary" icon="check" loading={busy} onClick={save} disabled={!slug(name) || !name}>{t('roles.save')}</Button></div>}
    </Drawer>
  );
}

// ScopePicker builds a user's access scope as a lazy-loaded, searchable tree
// (Company -> Site -> Department -> Machine). Scales to thousands of machines:
// sites load when a company is expanded, machines when a site is expanded.
// Empty = full access. Machines without a department stay directly under the
// site. scopes is [{scope_type, scope_id}]; selection keys are "type:id".
// mode/setMode are owned by the caller: "Restricted to…" with nothing selected
// is indistinguishable from full access in the payload (both send []), so the
// caller has to see the mode to refuse that save rather than silently widening
// the user's access. See the callers' scopeIncomplete.
function ScopePicker({ scopes, setScopes, mode, setMode }) {
  const [clients, setClients] = useState(null);
  const [sitesBy, setSitesBy] = useState({});   // clientId -> [sites]
  const [devsBy, setDevsBy] = useState({});      // siteId -> [devices]
  const [groups, setGroups] = useState(null);    // departments across all sites
  const [expC, setExpC] = useState({});          // expanded clients
  const [expS, setExpS] = useState({});          // expanded sites
  const [q, setQ] = useState('');
  const [allSites, setAllSites] = useState(null); // every site (for search + parent lookup)
  const [found, setFound] = useState([]);          // device search results
  // Mode is independent of the selection so "Restricted" works before any node is
  // picked; the caller refuses to save that state rather than reading it as full
  // access.
  const restricted = mode === 'restricted';
  const searching = q.trim().length > 0;
  const scopeKey = scopes.map((s) => s.scope_type + ':' + s.scope_id).sort().join('|');
  const sel = new Set(scopes.map((s) => s.scope_type + ':' + s.scope_id));

  const loadClients = async () => { try { const r = await api.listClients(); setClients(r.clients || []); return r.clients || []; } catch (e) { setClients([]); return []; } };
  const loadGroups = async () => { try { const r = await api.listGroups(); setGroups(r.groups || []); return r.groups || []; } catch (e) { setGroups([]); return []; } };
  const loadSites = async (cid) => { if (sitesBy[cid]) return sitesBy[cid]; try { const r = await api.listSites(cid); const sites = r.sites || []; setSitesBy((m) => ({ ...m, [cid]: sites })); return sites; } catch (e) { return []; } };
  const loadDevs = async (sid) => { if (devsBy[sid]) return devsBy[sid]; try { const r = await api.listDevices({ site_id: sid }); const devs = r.devices || []; setDevsBy((m) => ({ ...m, [sid]: devs })); return devs; } catch (e) { return []; } };

  useEffect(() => { if (restricted) { if (clients === null) loadClients(); if (groups === null) loadGroups(); } }, [mode]);

  // When editing an existing user, expand the tree down to the saved scopes so
  // the admin immediately sees the selected company/site/department/device.
  useEffect(() => {
    if (!restricted || !scopeKey) return;
    let cancelled = false;
    (async () => {
      const [cr, sr, gr, dr] = await Promise.all([api.listClients(), api.listSites(), api.listGroups(), api.listDevices()]);
      if (cancelled) return;
      const cs = cr.clients || [], ss = sr.sites || [], gs = gr.groups || [], ds = dr.devices || [];
      const siteByID = {}; ss.forEach((s) => { siteByID[s.id] = s; });
      const groupByID = {}; gs.forEach((g) => { groupByID[g.id] = g; });
      const devByID = {}; ds.forEach((d) => { devByID[d.id] = d; });
      const nextC = {}, nextS = {};
      const includeSite = (sid) => { const st = siteByID[sid]; if (!st) return; nextC[st.client_id] = true; nextS[st.id] = true; };
      scopes.forEach((sc) => {
        if (sc.scope_type === 'client') nextC[sc.scope_id] = true;
        if (sc.scope_type === 'site') includeSite(sc.scope_id);
        if (sc.scope_type === 'group') includeSite(groupByID[sc.scope_id]?.site_id);
        if (sc.scope_type === 'agent') includeSite(devByID[sc.scope_id]?.site_id);
      });
      const nextSitesBy = {}; Object.keys(nextC).forEach((cid) => { nextSitesBy[cid] = ss.filter((s) => s.client_id === cid); });
      const nextDevsBy = {}; Object.keys(nextS).forEach((sid) => { nextDevsBy[sid] = ds.filter((d) => d.site_id === sid); });
      setClients(cs); setAllSites(ss); setGroups(gs);
      setExpC((m) => ({ ...m, ...nextC })); setExpS((m) => ({ ...m, ...nextS }));
      setSitesBy((m) => ({ ...m, ...nextSitesBy })); setDevsBy((m) => ({ ...m, ...nextDevsBy }));
    })();
    return () => { cancelled = true; };
  }, [restricted, scopeKey]);

  // Search across the whole org (not just loaded/expanded nodes): devices via the
  // server (?q=), companies/sites/departments client-side. Debounced.
  useEffect(() => {
    if (!searching) { setFound([]); return; }
    if (allSites === null) api.listSites().then((r) => setAllSites(r.sites || [])).catch(() => setAllSites([]));
    if (groups === null) api.listGroups().then((r) => setGroups(r.groups || [])).catch(() => setGroups([]));
    const timer = setTimeout(() => { api.listDevices({ q: q.trim() }).then((r) => setFound(r.devices || [])).catch(() => setFound([])); }, 250);
    return () => clearTimeout(timer);
  }, [q]);

  const toggle = (type, id) => {
    const k = type + ':' + id;
    setScopes(sel.has(k) ? scopes.filter((s) => s.scope_type + ':' + s.scope_id !== k) : [...scopes, { scope_type: type, scope_id: id }]);
  };
  const match = (name) => !q || (name || '').toLowerCase().includes(q.toLowerCase());
  const groupsForSite = (sid) => (groups || []).filter((g) => g.site_id === sid);
  const deviceCovered = (siteCovered, d) => siteCovered || (d.group_id && sel.has('group:' + d.group_id));

  const Row = ({ depth, icon, name, checked, disabled, onCheck, expandable, expanded, onExpand, hint }) => (
    <div className={cx('flex items-center gap-1.5 py-1 hover:bg-elevated rounded-sm', `tree-depth-${depth}`)}>
      {expandable
        ? <button onClick={onExpand} className="text-faint hover:text-ink w-4"><Icon name={expanded ? 'chevdown' : 'chevright'} size={14} /></button>
        : <span className="w-4" />}
      <input type="checkbox" checked={checked} disabled={disabled} onChange={onCheck} className="h-3.5 w-3.5 accent-brand disabled:opacity-50" />
      <Icon name={icon} size={13} className="text-muted shrink-0" />
      <span className={cx('text-[12.5px] truncate', disabled ? 'text-faint' : 'text-ink')}>{name}</span>
      {hint && <span className="text-[10.5px] text-faint">· {hint}</span>}
    </div>
  );

  return (
    <div className="space-y-2">
      <div className="flex gap-4 text-[12px]">
        <label className="flex items-center gap-1.5 cursor-pointer"><input type="radio" checked={!restricted} onChange={() => { setMode('full'); setScopes([]); }} className="accent-brand" />{t('scope.full')}</label>
        <label className="flex items-center gap-1.5 cursor-pointer"><input type="radio" checked={restricted} onChange={() => { setMode('restricted'); if (clients === null) loadClients(); if (groups === null) loadGroups(); }} className="accent-brand" />{t('scope.restricted')}</label>
        {restricted && <span className="ml-auto text-[11px] text-muted tabular">{t('scope.selected', { n: scopes.length })}</span>}
      </div>
      {restricted && (
        <div className="rounded-xl border border-line overflow-hidden">
          <div className="p-2 border-b border-line"><Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('scope.search')} className="text-[12px] h-8" /></div>
          <div className="max-h-72 overflow-y-auto p-1">
            {searching ? (() => {
              if (allSites === null || clients === null || groups === null) return <div className="p-3 text-center text-faint text-[12px]">{t('scope.searching')}</div>;
              const m = (n) => (n || '').toLowerCase().includes(q.trim().toLowerCase());
              const siteObj = {}; allSites.forEach((s) => { siteObj[s.id] = s; });
              const clientObj = {}; clients.forEach((c) => { clientObj[c.id] = c; });
              const devBySite = {}; found.forEach((d) => { (devBySite[d.site_id] = devBySite[d.site_id] || []).push(d); });
              const groupBySite = {}; groups.forEach((g) => { (groupBySite[g.site_id] = groupBySite[g.site_id] || []).push(g); });
              const siteIds = new Set([...Object.keys(devBySite), ...allSites.filter((s) => m(s.name)).map((s) => s.id), ...groups.filter((g) => m(g.name)).map((g) => g.site_id)]);
              const clientIds = new Set(clients.filter((c) => m(c.name)).map((c) => c.id));
              siteIds.forEach((sid) => { const s = siteObj[sid]; if (s) clientIds.add(s.client_id); });
              if (clientIds.size === 0) return <div className="p-3 text-center text-faint text-[12px]">{t('scope.noResults', { q })}</div>;
              return [...clientIds].map((cid) => {
                const c = clientObj[cid]; if (!c) return null;
                const clientCov = sel.has('client:' + cid);
                const sitesUnder = [...siteIds].map((id) => siteObj[id]).filter((s) => s && s.client_id === cid);
                return (
                  <div key={cid}>
                    <Row depth={0} icon="building" name={c.name} checked={clientCov} onCheck={() => toggle('client', cid)} />
                    {sitesUnder.map((s) => {
                      const siteCov = clientCov || sel.has('site:' + s.id);
                      const siteDevices = devBySite[s.id] || [];
                      const siteGroups = (groupBySite[s.id] || []).filter((g) => m(g.name) || siteDevices.some((d) => d.group_id === g.id));
                      const ungroupedDevices = siteDevices.filter((d) => !d.group_id || !siteGroups.some((g) => g.id === d.group_id));
                      return (
                        <div key={s.id}>
                          <Row depth={1} icon="pin" name={s.name} checked={siteCov} disabled={clientCov} onCheck={() => toggle('site', s.id)} />
                          {siteGroups.map((g) => {
                            const groupDevices = siteDevices.filter((d) => d.group_id === g.id);
                            return <div key={g.id}><Row depth={2} icon="building" name={g.name} hint={t('org.department')} checked={siteCov || sel.has('group:' + g.id)} disabled={siteCov} onCheck={() => toggle('group', g.id)} />{groupDevices.map((d) => { const cov = deviceCovered(siteCov, d); return <Row key={d.id} depth={3} icon="devices" name={d.hostname} hint={statusLabel(d.status)} checked={cov || sel.has('agent:' + d.id)} disabled={cov} onCheck={() => toggle('agent', d.id)} />; })}</div>;
                          })}
                          {ungroupedDevices.map((d) => { const cov = deviceCovered(siteCov, d); return <Row key={d.id} depth={2} icon="devices" name={d.hostname} hint={statusLabel(d.status || '') + ' · ' + t('scope.noDepartment')} checked={cov || sel.has('agent:' + d.id)} disabled={cov} onCheck={() => toggle('agent', d.id)} />; })}
                        </div>
                      );
                    })}
                  </div>
                );
              });
            })() : <>
            {clients === null && <div className="p-3 text-center text-faint text-[12px]">{t('common.loading')}</div>}
            {clients && clients.length === 0 && <div className="p-3 text-center text-faint text-[12px]">{t('scope.noCompanies')}</div>}
            {(clients || []).filter((c) => match(c.name) || expC[c.id]).map((c) => (
              <div key={c.id}>
                <Row depth={0} icon="building" name={c.name} checked={sel.has('client:' + c.id)} onCheck={() => toggle('client', c.id)}
                  expandable expanded={!!expC[c.id]} onExpand={() => { setExpC((m) => ({ ...m, [c.id]: !m[c.id] })); loadSites(c.id); }} />
                {expC[c.id] && (sitesBy[c.id] || []).filter((st) => match(st.name)).map((st) => {
                  const siteCovered = sel.has('client:' + c.id) || sel.has('site:' + st.id);
                  const siteDevices = (devsBy[st.id] || []).filter((d) => match(d.hostname));
                  const siteGroups = groupsForSite(st.id).filter((g) => match(g.name) || siteDevices.some((d) => d.group_id === g.id));
                  const ungroupedDevices = siteDevices.filter((d) => !d.group_id || !siteGroups.some((g) => g.id === d.group_id));
                  return (
                    <div key={st.id}>
                      <Row depth={1} icon="pin" name={st.name} checked={siteCovered} disabled={sel.has('client:' + c.id)} onCheck={() => toggle('site', st.id)}
                        expandable expanded={!!expS[st.id]} onExpand={() => { setExpS((m) => ({ ...m, [st.id]: !m[st.id] })); loadDevs(st.id); }} />
                      {expS[st.id] && siteGroups.map((g) => {
                        const groupDevices = siteDevices.filter((d) => d.group_id === g.id);
                        return <div key={g.id}><Row depth={2} icon="building" name={g.name} hint={t('org.department')} checked={siteCovered || sel.has('group:' + g.id)} disabled={siteCovered} onCheck={() => toggle('group', g.id)} />{groupDevices.map((d) => { const covered = deviceCovered(siteCovered, d); return <Row key={d.id} depth={3} icon="devices" name={d.hostname} hint={statusLabel(d.status)} checked={covered || sel.has('agent:' + d.id)} disabled={covered} onCheck={() => toggle('agent', d.id)} />; })}</div>;
                      })}
                      {expS[st.id] && ungroupedDevices.map((d) => {
                        const covered = deviceCovered(siteCovered, d);
                        return <Row key={d.id} depth={2} icon="devices" name={d.hostname} hint={statusLabel(d.status || '') + ' · ' + t('scope.noDepartment')} checked={covered || sel.has('agent:' + d.id)} disabled={covered} onCheck={() => toggle('agent', d.id)} />;
                      })}
                      {expS[st.id] && siteGroups.length === 0 && siteDevices.length === 0 && <div className="tree-empty-depth-2 text-[11px] text-faint py-1">{t('scope.nothingUnder')}</div>}
                    </div>
                  );
                })}
                {expC[c.id] && (sitesBy[c.id] || []).length === 0 && <div className="tree-empty-depth-1 text-[11px] text-faint py-1">{t('scope.noSites')}</div>}
              </div>
            ))}
            </>}
          </div>
        </div>
      )}
      {restricted && scopes.length === 0
        ? <div className="text-[11.5px] text-bad flex items-start gap-1.5"><Icon name="alert" size={14} className="mt-0.5 shrink-0" /><span>{t('scope.mustSelect')}</span></div>
        : <div className="text-[11.5px] text-muted">{t('scope.union')}</div>}
    </div>
  );
}

function ConfigItem({ label, value, mono }) {
  return <div className="flex items-center justify-between py-2.5 border-b border-line last:border-0"><span className="text-[12.5px] text-muted">{label}</span><span className={cx('text-[12.5px] text-ink font-medium', mono && 'mono')}>{value}</span></div>;
}
// RustDesk can be the default only while it is on: the server refuses the
// combination, since every session started without a provider would fail.
const rustdeskDefaultDisabled = (form) => form.remote_default === 'rustdesk' && !form.rustdesk_enabled;
// Form values belong to ConfigPanel so changing the visible provider never
// discards unsaved settings (including the write-only token).
function RemoteChatLogoControl({ remote, canManage }) {
  const toast = useToast();
  const [previewUrl, setPreviewUrl] = useState(null);
  const [busy, setBusy] = useState(false);
  const [confirmReset, setConfirmReset] = useState(false);
  const sha = remote?.chat_logo_sha256 || '';
  const logoSet = !!remote?.chat_logo_set;
  useEffect(() => {
    if (!logoSet || !api.getRemoteLogoBlob || typeof URL === 'undefined') { setPreviewUrl(null); return; }
    let active = true;
    let objUrl = null;
    api.getRemoteLogoBlob().then((blob) => {
      if (!active) return;
      if (blob) { objUrl = URL.createObjectURL(blob); setPreviewUrl(objUrl); }
      else setPreviewUrl(null);
    }).catch(() => { if (active) setPreviewUrl(null); });
    return () => { active = false; if (objUrl) URL.revokeObjectURL(objUrl); };
  }, [logoSet, sha]);
  const onFile = async (e) => {
    const file = e.target.files?.[0];
    if (e.target) e.target.value = '';
    if (!file) return;
    if (file.size > 512 * 1024) { toast.error(t('cfg.remoteLogoFailed'), t('cfg.remoteLogoTooLarge')); return; }
    setBusy(true);
    try {
      await api.uploadRemoteLogo(file);
      toast.success(t('cfg.remoteLogoSaved'));
    } catch (err) {
      toast.error(t('cfg.remoteLogoFailed'), err.message);
    } finally {
      setBusy(false);
    }
  };
  const onReset = async () => {
    setBusy(true);
    try {
      await api.deleteRemoteLogo();
      toast.info(t('cfg.remoteLogoRemoved'));
    } catch (err) {
      toast.error(t('cfg.remoteLogoFailed'), err.message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      <Field label={t('cfg.remoteChatLogo')} hint={t('cfg.remoteChatLogoHint')}>
        <div className="flex items-center gap-3 flex-wrap">
          <div className="h-11 w-11 rounded-xl border border-line bg-raised flex items-center justify-center overflow-hidden shrink-0">
            {previewUrl
              ? <img src={previewUrl} alt={t('cfg.remoteChatLogo')} className="max-h-9 max-w-9 object-contain" />
              : <Icon name="remote" size={18} className="text-brandhi" />}
          </div>
          <div className="text-[12px] text-muted min-w-[140px]">
            {logoSet ? t('cfg.remoteLogoCustom') : t('cfg.remoteLogoDefault')}
          </div>
          {canManage && (
            <div className="flex items-center gap-2">
              <input id="remote-chat-logo-input" type="file" accept="image/png,image/jpeg" className="hidden" onChange={onFile} />
              <Button size="sm" variant="secondary" icon="upload" loading={busy} onClick={() => { if (typeof document !== 'undefined') document.getElementById('remote-chat-logo-input')?.click(); }}>{t('cfg.remoteLogoUpload')}</Button>
              {logoSet && <Button size="sm" variant="ghost" icon="trash" disabled={busy} onClick={() => setConfirmReset(true)}>{t('cfg.remoteLogoReset')}</Button>}
            </div>
          )}
        </div>
      </Field>
      {/* Outside the Field: it is a label, and a click in it opens the file picker. */}
      <ConfirmDialog open={confirmReset} onClose={() => setConfirmReset(false)} onConfirm={onReset} danger
        title={t('cfg.remoteLogoResetTitle')} body={t('cfg.remoteLogoResetBody')} confirmLabel={t('cfg.remoteLogoReset')} />
    </>
  );
}

function RemoteProviderSettings({ form, onChange, remote, canManage }) {
  // The default provider comes first: it is the choice that matters most, and
  // the one an operator comes here to change.
  const [tab, setTab] = useState('default');
  const tabs = [
    { key: 'default', label: t('cfg.defaultProvider') },
    { key: 'native', label: t('cfg.remoteNative') },
    { key: 'meshcentral', label: 'MeshCentral' },
    { key: 'rustdesk', label: 'RustDesk' },
  ];
  const providerLabel = (key) => tabs.find((item) => item.key === key)?.label || key;
  const navigate = (event) => {
    const index = tabs.findIndex((item) => item.key === tab);
    let next;
    if (event.key === 'ArrowRight') next = (index + 1) % tabs.length;
    else if (event.key === 'ArrowLeft') next = (index + tabs.length - 1) % tabs.length;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = tabs.length - 1;
    else return;
    event.preventDefault();
    setTab(tabs[next].key);
    event.currentTarget.parentElement.querySelectorAll('[role="tab"]')[next]?.focus();
  };
  return (
    <Card className="p-4 md:col-span-2">
      <div className="flex items-center gap-2 mb-4"><div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="remote" size={15} /></div><div className="text-[13px] font-semibold text-ink">{t('cfg.remote')}</div></div>
      <div role="tablist" aria-label={t('cfg.remote')} className="grid grid-cols-2 sm:grid-cols-4 gap-1 rounded-xl border border-line bg-elevated/50 p-1 mb-4">
        {tabs.map((item) => <button key={item.key} type="button" role="tab" id={'remote-config-tab-' + item.key} aria-controls={'remote-config-panel-' + item.key} aria-selected={tab === item.key} tabIndex={tab === item.key ? 0 : -1} onClick={() => setTab(item.key)} onKeyDown={navigate} className={cx('rounded-lg px-3 py-2 text-[12.5px] font-medium transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-brand', tab === item.key ? 'bg-card text-brandhi shadow-xs' : 'text-muted hover:text-ink hover:bg-card/50')}>{item.label}</button>)}
      </div>
      {tabs.map((item) => <div key={item.key} role="tabpanel" id={'remote-config-panel-' + item.key} aria-labelledby={'remote-config-tab-' + item.key} hidden={tab !== item.key} tabIndex={0} className="space-y-3">
        {item.key === 'native' && <>
          <p className="text-[12px] text-muted">{t('cfg.nativeHint')}</p>
          <Field label={t('cfg.remoteEncryption')}><Select value={form.e2e_policy} disabled={!canManage} onChange={(e) => onChange('e2e_policy', e.target.value)}><option value="preferred">{t('cfg.remoteEncryptionPreferred')}</option><option value="required">{t('cfg.remoteEncryptionRequired')}</option></Select></Field>
          <Field label={t('cfg.guestAccess')} hint={t('cfg.guestAccessHint')}><Select value={form.guest_access ? 'on' : 'off'} disabled={!canManage} onChange={(e) => onChange('guest_access', e.target.value === 'on')}><option value="off">{t('cfg.disabled')}</option><option value="on">{t('cfg.enabled')}</option></Select></Field>
          <Field label={t('cfg.showTechnicianName')} hint={t('cfg.showTechnicianNameHint')}><Select value={form.show_technician_name ? 'on' : 'off'} disabled={!canManage} onChange={(e) => onChange('show_technician_name', e.target.value === 'on')}><option value="off">{t('cfg.disabled')}</option><option value="on">{t('cfg.enabled')}</option></Select></Field>
          <RemoteChatLogoControl remote={remote} canManage={canManage} />
          <Field label={t('cfg.remoteCompanyName')} hint={t('cfg.remoteCompanyNameHint')}><Input value={form.company_name} disabled={!canManage} maxLength={60} onChange={(e) => onChange('company_name', e.target.value)} placeholder={t('cfg.remoteCompanyNamePlaceholder')} /></Field>
        </>}
        {item.key === 'meshcentral' && <div className="grid sm:grid-cols-2 gap-4">
          <Field label="MeshCentral" hint={t('cfg.meshHint')}><Select value={form.meshcentral_enabled ? 'on' : 'off'} disabled={!canManage} onChange={(e) => onChange('meshcentral_enabled', e.target.value === 'on')}><option value="on">{t('cfg.enabled')}</option><option value="off">{t('cfg.disabled')}</option></Select></Field>
          <Field label={t('cfg.meshUrl')}><Input className="mono" value={form.meshcentral_url} disabled={!canManage} onChange={(e) => onChange('meshcentral_url', e.target.value)} placeholder="https://mesh.example.com" /></Field>
          <Field label={t('cfg.meshUser')} hint={t('cfg.meshUserHint')}><Input value={form.meshcentral_user} disabled={!canManage} onChange={(e) => onChange('meshcentral_user', e.target.value)} placeholder="admin" /></Field>{/* i18n-ignore: an account name */}
          <Field label={t('cfg.meshToken')} hint={remote.meshcentral_token_set ? t('cfg.meshTokenSet') : t('cfg.meshTokenHint')}><Input type="password" value={form.meshcentral_token_key} disabled={!canManage} onChange={(e) => onChange('meshcentral_token_key', e.target.value)} placeholder={remote.meshcentral_token_set ? '••••••••••••••••' : 'hex loginTokenKey'} autoComplete="new-password" /></Field>{/* i18n-ignore: MeshCentral's own field name */}
          <Field label={t('cfg.meshSharedAccount')} hint={t('cfg.meshSharedAccountHint')}><Select value={form.meshcentral_shared_account ? 'on' : 'off'} disabled={!canManage} onChange={(e) => onChange('meshcentral_shared_account', e.target.value === 'on')}><option value="on">{t('cfg.enabled')}</option><option value="off">{t('cfg.disabled')}</option></Select></Field>
          <Field label={t('cfg.meshMatchHostname')} hint={t('cfg.meshMatchHostnameHint')}><Select value={form.meshcentral_match_hostname ? 'on' : 'off'} disabled={!canManage} onChange={(e) => onChange('meshcentral_match_hostname', e.target.value === 'on')}><option value="off">{t('cfg.disabled')}</option><option value="on">{t('cfg.enabled')}</option></Select></Field>
        </div>}
        {item.key === 'rustdesk' && <>
          <Field label="RustDesk" hint={t('cfg.rustdeskHint')}><Select value={form.rustdesk_enabled ? 'on' : 'off'} disabled={!canManage} onChange={(e) => onChange('rustdesk_enabled', e.target.value === 'on')}><option value="off">{t('cfg.disabled')}</option><option value="on">{t('cfg.enabled')}</option></Select></Field>
        </>}
        {item.key === 'default' && <>
          <Field label={t('cfg.defaultProvider')}><Select value={form.remote_default} disabled={!canManage} onChange={(e) => onChange('remote_default', e.target.value)}>{(remote.providers || []).map((p) => <option key={p} value={p}>{providerLabel(p)}</option>)}</Select></Field>
          {rustdeskDefaultDisabled(form) && <p role="alert" className="text-[12px] text-bad">{t('cfg.rustdeskDefaultNeedsEnabled')}</p>}
        </>}
      </div>)}
      <p className="mt-4 pt-3 border-t border-line text-[11.5px] text-faint">{t('cfg.remoteSaveHint', { action: t('cfg.save') })}</p>
    </Card>
  );
}

function ConfigPanel() {
  const { can } = useAuth();
  const toast = useToast();
  const cfgQ = useQuery(['config'], () => api.getConfig(), {});
  const c = cfgQ.data;
  const [form, setForm] = useState(null);
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    if (!c) return;
    setForm({
      ai_provider: c.ai.provider || 'openai-compatible',
      ai_base_url: c.ai.base_url || '',
      ai_model: c.ai.model || '',
      ai_api_key: '',
      remote_default: c.remote.default || 'native',
      meshcentral_url: c.remote.meshcentral_url || '',
      meshcentral_user: c.remote.meshcentral_user || 'admin',
      meshcentral_token_key: '',
      meshcentral_enabled: c.remote.meshcentral_enabled !== false,
      meshcentral_match_hostname: !!c.remote.meshcentral_match_hostname,
      // An older server has no switch, and always uses the shared account.
      meshcentral_shared_account: c.remote.meshcentral_shared_account !== false,
      rustdesk_enabled: !!c.remote.rustdesk_enabled,
      guest_access: !!c.remote.guest_access,
      e2e_policy: c.remote.e2e_policy || 'preferred',
      show_technician_name: !!c.remote.show_technician_name,
      company_name: c.remote.company_name || '',
      autonomy_paused: !!c.ai.autonomy_paused,
      // An older server sends only server.allow_unapproved_jobs.
      allow_unapproved: !!(c.jobs ? c.jobs.allow_unapproved : c.server?.allow_unapproved_jobs),
      // An older server has no option and names every Mac by its hostname.
      macos_name: c.devices?.macos_name || 'hostname',
    });
  }, [c]);
  const set = (k, v) => setForm((f) => ({ ...f, [k]: v }));
  const save = async () => {
    if (rustdeskDefaultDisabled(form)) { toast.error(t('cfg.saveFailed'), t('cfg.rustdeskDefaultNeedsEnabled')); return; }
    setSaving(true);
    try {
      await api.updateConfig({
        ai: { provider: form.ai_provider, base_url: form.ai_base_url, model: form.ai_model, api_key: form.ai_api_key, autonomy_paused: form.autonomy_paused },
        remote: { default: form.remote_default, meshcentral_url: form.meshcentral_url, meshcentral_user: form.meshcentral_user, meshcentral_token_key: form.meshcentral_token_key, meshcentral_enabled: form.meshcentral_enabled, meshcentral_match_hostname: form.meshcentral_match_hostname, meshcentral_shared_account: form.meshcentral_shared_account, rustdesk_enabled: form.rustdesk_enabled, guest_access: form.guest_access, e2e_policy: form.e2e_policy, show_technician_name: form.show_technician_name, company_name: form.company_name.trim() },
        jobs: { allow_unapproved: form.allow_unapproved },
        ...(c.devices ? { devices: { macos_name: form.macos_name } } : {}),
      });
      set('ai_api_key', ''); set('meshcentral_token_key', '');
      toast.success(t('cfg.saved'), t('cfg.savedMsg'));
    } catch (e) { toast.error(t('cfg.saveFailed'), e.message); }
    finally { setSaving(false); }
  };
  if (!c) return <div className="space-y-3">{Array.from({ length: 3 }).map((_, i) => <Skeleton key={i} className="h-32 w-full rounded-2xl" />)}</div>;
  if (!form) return null;
  return (
    <div className="grid md:grid-cols-2 gap-4">
      <Card className="p-4">
        <div className="flex items-center gap-2 mb-3"><div className="h-8 w-8 rounded-lg bg-brandsoft border border-brand/25 flex items-center justify-center text-brandhi"><Icon name="sparkle" size={15} /></div><div className="text-[13px] font-semibold text-ink">{t('cfg.aiProvider')}</div><span className="ml-auto"><StatusPill status={c.ai.configured ? 'online' : 'warning'} label={c.ai.configured ? t('cfg.configured') : t('cfg.missingKey')} size="sm" /></span></div>
        <div className="space-y-3">
          <Field label={t('cfg.provider')}><Input value={form.ai_provider} disabled={!can('settings.manage')} onChange={(e) => set('ai_provider', e.target.value)} placeholder="openai-compatible" /></Field>{/* i18n-ignore: a provider identifier */}
          <Field label={t('cfg.baseUrl')}><Input className="mono" value={form.ai_base_url} disabled={!can('settings.manage')} onChange={(e) => set('ai_base_url', e.target.value)} placeholder="https://api.openai.com/v1" /></Field>
          <Field label={t('cfg.model')}><Input className="mono" value={form.ai_model} disabled={!can('settings.manage')} onChange={(e) => set('ai_model', e.target.value)} placeholder="gpt-4o-mini" /></Field>{/* i18n-ignore: a model identifier */}
          <Field label={t('cfg.apiKey')} hint={c.ai.api_key_set ? t('cfg.keySet') : t('cfg.writeOnly')}><Input type="password" value={form.ai_api_key} disabled={!can('settings.manage')} onChange={(e) => set('ai_api_key', e.target.value)} placeholder={c.ai.api_key_set ? '••••••••••••••••' : 'sk-...'} autoComplete="new-password" /></Field>
          {/* Everything the AI may do without approval, off at once for every
              role: for an incident or a suspicion. */}
          <Field label={t('cfg.autonomy')} hint={t('cfg.autonomyHint')}><Select value={form.autonomy_paused ? 'paused' : 'allowed'} disabled={!can('settings.manage')} onChange={(e) => set('autonomy_paused', e.target.value === 'paused')}><option value="allowed">{t('cfg.autonomyAllowed')}</option><option value="paused">{t('cfg.autonomyPaused')}</option></Select></Field>
        </div>
      </Card>
      <Card className="p-4">
        <div className="flex items-center gap-2 mb-3"><div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="play" size={15} /></div><div className="text-[13px] font-semibold text-ink">{t('cfg.jobs')}</div></div>
        <Field label={t('cfg.unapprovedJobs')} hint={t('cfg.unapprovedJobsHint')}><Select value={form.allow_unapproved ? 'on' : 'off'} disabled={!can('settings.manage')} onChange={(e) => set('allow_unapproved', e.target.value === 'on')}><option value="off">{t('cfg.disabled')}</option><option value="on">{t('cfg.enabled')}</option></Select></Field>
        {form.allow_unapproved && <div className="mt-3 flex items-start gap-2 rounded-xl border border-bad/25 bg-badsoft px-3 py-2.5 text-[12px] text-ink"><Icon name="info" size={14} className="mt-0.5 shrink-0 text-bad" />{t('cfg.unapprovedJobsWarn')}</div>}
      </Card>
      {/* How the console names a Mac: the hostname its OS reports (on some
          networks a name the network gives it) or the Computer Name set on
          the Mac. */}
      {c.devices && <Card className="p-4">
        <div className="flex items-center gap-2 mb-3"><div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="devices" size={15} /></div><div className="text-[13px] font-semibold text-ink">{t('cfg.devices')}</div></div>
        <Field label={t('cfg.macosName')} hint={t('cfg.macosNameHint')}><Select value={form.macos_name} disabled={!can('settings.manage')} onChange={(e) => set('macos_name', e.target.value)}><option value="hostname">{t('cfg.macosNameHostname')}</option><option value="computer_name">{t('cfg.macosNameComputer')}</option></Select></Field>
      </Card>}
      <RemoteProviderSettings form={form} onChange={set} remote={c.remote} canManage={can('settings.manage')} />
      <Card className="p-4 md:col-span-2">
        <div className="flex items-center gap-2 mb-3"><div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="shield" size={15} /></div><div className="text-[13px] font-semibold text-ink">{t('cfg.server')}</div></div>
        <ConfigItem label={t('cfg.version')} value={c.server.version} mono /><ConfigItem label={t('cfg.agentsUrl')} value={c.server.base_url} mono />
        <div className="flex items-center justify-between gap-3 mt-4">
          <div className="text-[11.5px] text-faint flex items-center gap-1.5"><Icon name="info" size={13} />{t('cfg.secretsNote')}</div>
          {can('settings.manage') && <Button variant="primary" icon="check" loading={saving} onClick={save}>{t('cfg.save')}</Button>}
        </div>
      </Card>
    </div>
  );
}

// SMTPPanel configures the alert mail transport. Separate from the Configuration
// tab because it carries its own save and a test send: proving delivery works is
// the whole point, and it should not wait on an unrelated form.
//
// Only one transport is editable here. Account mail — password resets — is set
// with RMM_SMTP_* in the server environment and has no form, so a settings
// administrator cannot repoint authentication mail. Alerts are the tenant's own:
// they leave only through the server set here, never the account transport, and
// with no server alert mail is off.
// SupportPanel links a self-hosted console to an OpenRMM support plan. With a
// key the console reports its device count and version to the portal every
// six hours; without one it sends nothing. A Cloud console has support in its
// plan and nothing to configure here.
function SupportPanel() {
  const toast = useToast();
  const [key, setKey] = useState('');
  const [busy, setBusy] = useState(false);
  const q = useQuery(['support'], () => api.support(), { invalidateOn: ['support'] });
  const d = q.data;
  const save = async () => {
    setBusy(true);
    try { await api.setSupportKey(key.trim()); setKey(''); q.refetch(); toast.success(t('support.saved')); }
    catch (e) { toast.error(t('support.saveFailed'), e.message); }
    finally { setBusy(false); }
  };
  const remove = async () => {
    setBusy(true);
    try { await api.removeSupportKey(); q.refetch(); toast.success(t('support.removed')); }
    catch (e) { toast.error(t('support.saveFailed'), e.message); }
    finally { setBusy(false); }
  };
  const day = (v) => v ? new Date(v).toLocaleDateString(getLocale()) : '';
  if (!d) return q.loading ? <Skeleton className="h-48 w-full rounded-2xl" /> : null;
  const st = d.state;
  return (
    <Card className="p-4 max-w-2xl">
      <div className="flex items-center gap-2 mb-3">
        <div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="info" size={15} /></div>
        <div className="text-[13px] font-semibold text-ink">{t('support.title')}</div>
        {st && <span className="ml-auto"><StatusPill status={st.status === 'active' ? 'online' : st.status === 'ending' ? 'warning' : 'offline'} label={t('support.status.' + st.status)} size="sm" /></span>}
      </div>
      {d.cloud ? (
        <div className="text-[12.5px] text-muted">{t('support.cloud')}</div>
      ) : (
        <>
          <div className="text-[12px] text-muted mb-3">{t('support.intro')}</div>
          {st && (
            <div className="rounded-lg border border-line bg-elevated/40 px-3 py-2.5 mb-3 text-[12.5px] text-ink space-y-1">
              <div>{t('support.plan', { devices: st.plan_devices, interval: t('support.' + st.billing_interval) })}</div>
              <div className={cx(st.over_limit && 'text-warn font-medium')}>{t('support.usage', { used: st.devices_used, limit: st.plan_devices })}</div>
              {st.over_limit && <div className="text-warn">{st.action_required_by ? t('support.overBy', { used: st.devices_used, limit: st.plan_devices, date: day(st.action_required_by) }) : t('support.over', { used: st.devices_used, limit: st.plan_devices })}</div>}
              {st.paid_through && <div className="text-muted">{t('support.paidThrough', { date: day(st.paid_through) })}</div>}
              {st.checked_at && <div className="text-muted">{t('support.checked', { date: new Date(st.checked_at).toLocaleString(getLocale()) })}</div>}
              {st.last_error && <div className="text-bad">{t('support.lastError', { error: st.last_error })}</div>}
              {st.portal_url && <a href={st.portal_url} target="_blank" rel="noopener noreferrer" className="inline-block mt-1 font-semibold text-brand hover:underline">{t('support.portal')}</a>}
            </div>
          )}
          {!d.configured && <div className="text-[12px] text-muted mb-3">{t('support.notConfigured')}</div>}
          <Field label={t('support.keyLabel')} hint={t('support.keyHint')}>
            <Input type="password" autoComplete="off" spellCheck={false} value={key} onChange={(e) => setKey(e.target.value)} />
          </Field>
          <div className="flex gap-2 mt-3">
            <Button variant="primary" onClick={save} disabled={busy || !key.trim()}>{t('support.save')}</Button>
            {d.configured && <Button variant="ghost" onClick={remove} disabled={busy}>{t('support.remove')}</Button>}
          </div>
        </>
      )}
    </Card>
  );
}

function SMTPPanel() {
  return <div className="space-y-4"><SMTPProfilePanel /><AlertTemplatePanel /></div>;
}

function AlertTemplatePanel() {
  const toast = useToast();
  const q = useQuery(['mail-templates'], () => api.getAlertTemplates());
  const [form, setForm] = useState(null);
  const [saved, setSaved] = useState(null);
  const [event, setEvent] = useState('alert');
  const [preview, setPreview] = useState(null);
  const [busy, setBusy] = useState(false);
  const [mailField, setMailField] = useState('subject');
  const subjectRef = useRef(null), bodyRef = useRef(null), revision = useRef(0);
  useEffect(() => {
    if (q.data && form === null) { setForm(q.data.config); setSaved(q.data.config); setPreview(null); revision.current++; }
  }, [q.data]);
  const change = (next) => { revision.current++; setForm(next); setPreview(null); };
  const edit = (field, value) => change({ ...form, [event]: { ...form[event], [field]: value } });
  const insert = (variable) => {
    const el = (mailField === 'subject' ? subjectRef : bodyRef).current;
    const value = form[event][mailField];
    const start = el?.selectionStart ?? value.length, end = el?.selectionEnd ?? start;
    edit(mailField, value.slice(0, start) + '{{' + variable + '}}' + value.slice(end));
    el?.focus();
  };
  const showPreview = async () => {
    const current = revision.current;
    setBusy(true);
    try {
      const result = await api.previewAlertTemplates(form, event);
      if (revision.current === current) setPreview(result);
    } catch (e) { toast.error(t('mailtpl.preview'), e.message); }
    finally { setBusy(false); }
  };
  const save = async () => {
    setBusy(true);
    try {
      const result = await api.updateAlertTemplates(form);
      setForm(result); setSaved(result);
      toast.success(t('mailtpl.saved'));
    } catch (e) { toast.error(t('mail.saveFailed'), e.message); }
    finally { setBusy(false); }
  };
  const send = async () => {
    setBusy(true);
    try {
      const result = await api.testAlertSMTP('', event);
      toast.success(t('mail.testSent'), t('mail.deliveredTo', { to: result.to }));
    } catch (e) { toast.error(t('mail.testFailed'), e.code === 'shared_alert_test_limit' ? t('mailtpl.sharedTestLimit') : e.message); }
    finally { setBusy(false); }
  };
  if (q.error) return <Card className="p-4"><p role="alert">{q.error.message}</p><Button onClick={() => q.refetch()}>{t('action.retry')}</Button></Card>;
  if (!form) return <Skeleton className="h-72 w-full rounded-2xl" />;
  const dirty = JSON.stringify(form) !== JSON.stringify(saved);
  return <Card className="p-4">
    <h2 className="text-[14px] font-semibold text-ink">{t('mailtpl.title')}</h2>
    <p className="text-[12px] text-muted mt-1 mb-4">{t('mailtpl.scope')}</p>
    <fieldset disabled={busy} className="space-y-4">
      <Field label={t('mailtpl.device')} hint={t('mailtpl.fallback')}>
        <Select aria-label={t('mailtpl.device')} value={form.device_name} onChange={(e) => change({ ...form, device_name: e.target.value })}>
          <option value="description">{t('mailtpl.description')}</option>
          <option value="hostname">{t('mailtpl.hostname')}</option>
          <option value="both">{t('mailtpl.both')}</option>
        </Select>
      </Field>
      <Field label={t('mailtpl.kind')}>
        <Select aria-label={t('mailtpl.kind')} value={event} onChange={(e) => { revision.current++; setEvent(e.target.value); setPreview(null); }}>
          <option value="alert">{t('mailtpl.alert')}</option>
          <option value="recovery">{t('mailtpl.recovery')}</option>
        </Select>
      </Field>
      <Field label={t('mailtpl.subject')}>
        <input ref={subjectRef} className={inputCls} aria-label={t('mailtpl.subject')} value={form[event].subject} maxLength={512} onFocus={() => setMailField('subject')} onChange={(e) => edit('subject', e.target.value)} />
      </Field>
      <Field label={t('mailtpl.body')}>
        <textarea ref={bodyRef} className={cx(inputCls, 'mono min-h-[220px]')} aria-label={t('mailtpl.body')} value={form[event].body} maxLength={16384} onFocus={() => setMailField('body')} onChange={(e) => edit('body', e.target.value)} rows={9} />
      </Field>
      <div><p className="text-[12px] text-muted mb-2">{t('mailtpl.variables')}</p>
        <div className="flex gap-2 flex-wrap">{q.data.variables.map((v) => <Button key={v} variant="ghost" onClick={() => insert(v)}>{'{{' + v + '}}'}</Button>)}</div>
      </div>
      <div className="flex gap-2 flex-wrap">
        <Button variant="secondary" onClick={showPreview}>{t('mailtpl.preview')}</Button>
        <Button variant="ghost" onClick={() => change(q.data.defaults)}>{t('mailtpl.reset')}</Button>
        <Button variant="primary" disabled={!dirty || busy} onClick={save}>{t('mail.save')}</Button>
        <Button variant="secondary" disabled={dirty || busy} title={dirty ? t('mail.saveFirst') : undefined} onClick={send}>{t('mailtpl.send')}</Button>
      </div>
      <p className="text-[11.5px] text-muted">{dirty ? t('mail.saveFirst') : t('mailtpl.testHint')}</p>
    </fieldset>
    {preview && <div className="mt-4 rounded-lg border border-line bg-elevated/40 p-4" aria-live="polite">
      <h3 className="text-[13px] font-semibold mb-2">{t('mailtpl.preview')}</h3>
      <p className="text-[11.5px] text-muted mb-3">{t('mailtpl.example')}</p>
      <div className="font-semibold break-words">{preview.subject}</div>
      <pre className="whitespace-pre-wrap break-words text-[12px] mt-3">{preview.body}</pre>
    </div>}
  </Card>;
}

function SMTPProfilePanel() {
  const toast = useToast();
  const cfgQ = useQuery(['smtp', 'alerts'], () => api.getAlertSMTPConfig(), { invalidateOn: ['smtp'] });
  const c = cfgQ.data;
  const [form, setForm] = useState(null);
  const [testTo, setTestTo] = useState('');
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);

  useEffect(() => {
    if (!c) return;
    setForm({
      host: c.host || '', port: c.port || 587, username: c.username || '', password: '',
      from: c.from || '', from_name: c.from_name || '', tls_mode: c.tls_mode || 'starttls',
      skip_verify: !!c.skip_verify,
    });
  }, [c]);
  const set = (k, v) => setForm((f) => ({ ...f, [k]: v }));

  const save = async () => {
    setSaving(true);
    try {
      const body = { ...form, port: Number(form.port) || 587 };
      await api.updateAlertSMTPConfig(body);
      set('password', ''); cfgQ.refetch();
      toast.success(t('mail.saved'), body.host ? t('mail.ownRelay') : t('mail.alertsOffSaved'));
    } catch (e) { toast.error(t('mail.saveFailed'), e.code === 'alerts_need_own_server' ? t('mail.needOwnServer') : e.message); }
    finally { setSaving(false); }
  };
  // The test sends with the STORED settings, so unsaved edits are not covered.
  const test = async () => {
    setTesting(true);
    try {
      const r = await api.testAlertSMTP(testTo.trim());
      toast.success(t('mail.testSent'), t('mail.deliveredTo', { to: r.to }));
    } catch (e) { toast.error(t('mail.testFailed'), e.code === 'shared_alert_test_limit' ? t('mailtpl.sharedTestLimit') : e.message); }
    finally { setTesting(false); }
  };

  // Without a relay of its own, the instance's alerts go through the operator's
  // shared service when there is one: its sender is fixed, and recipients must
  // confirm their address first.
  const service = (c && c.service) || {};
  const viaService = !!(c && !c.enabled && service.enabled);
  if (!c || !form) return <div className="grid md:grid-cols-2 gap-4">{Array.from({ length: 2 }).map((_, i) => <Skeleton key={i} className="h-72 w-full rounded-2xl" />)}</div>;
  const dirty = form.host !== (c.host || '') || form.from !== (c.from || '') || form.tls_mode !== (c.tls_mode || 'starttls')
    || Number(form.port) !== c.port || form.username !== (c.username || '') || form.password !== ''
    || form.from_name !== (c.from_name || '') || form.skip_verify !== !!c.skip_verify;

  return (
    <div className="grid md:grid-cols-2 gap-4">
      {
        <div className="md:col-span-2 flex items-start gap-2 rounded-lg border border-line bg-elevated/40 px-3 py-2.5">
          <Icon name="info" size={14} className="text-muted mt-0.5 shrink-0" />
          <div className="text-[11.5px] text-muted">
            {t('mail.ownInfo')}
            {c.enabled ? <> {t('mail.sendingAs', { from: c.from })}</>
              : viaService ? <> {t('mail.serviceInfo', { from: `${service.from_name} <${service.from}>` })}</>
              : <> {t('mail.alertsOff')}</>}
          </div>
        </div>
      }
      <Card className="p-4">
        <div className="flex items-center gap-2 mb-3">
          <div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="send" size={15} /></div>
          <div className="text-[13px] font-semibold text-ink">{t('mail.server')}</div>
          <span className="ml-auto"><StatusPill status={c.enabled || viaService ? 'online' : 'warning'} label={c.enabled ? t('cfg.configured') : viaService ? t('mail.serviceActive') : t('mail.notConfigured')} size="sm" /></span>
        </div>
        <div className="space-y-3">
          <Field label={t('mail.host')} hint={t('mail.hostHint')}>
            <Input className="mono" value={form.host} onChange={(e) => set('host', e.target.value)} placeholder={t('mail.hostPlaceholder')} />
          </Field>
          <Field label={t('mail.port')}><Input className="mono" type="number" value={form.port} onChange={(e) => set('port', e.target.value)} placeholder="587" /></Field>
          <Field label={t('mail.encryption')} hint={t('mail.encryptionHint')}>
            <Select value={form.tls_mode} onChange={(e) => set('tls_mode', e.target.value)}>
              <option value="starttls">STARTTLS</option>
              <option value="tls">{t('mail.tlsImplicit')}</option>
              <option value="none">{t('mail.none')}</option>
            </Select>
          </Field>
          <Field label={t('mail.certCheck')} hint={t('mail.certHint')}>
            <Select value={form.skip_verify ? 'skip' : 'verify'} onChange={(e) => set('skip_verify', e.target.value === 'skip')}>
              <option value="verify">{t('mail.verify')}</option>
              <option value="skip">{t('mail.skip')}</option>
            </Select>
          </Field>
        </div>
      </Card>

      <Card className="p-4">
        <div className="flex items-center gap-2 mb-3">
          <div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="user" size={15} /></div>
          <div className="text-[13px] font-semibold text-ink">{t('mail.sender')}</div>
        </div>
        <div className="space-y-3">
          <Field label={t('mail.from')} hint={t('mail.fromHint')}>
            <Input className="mono" type="email" value={form.from} onChange={(e) => set('from', e.target.value)} placeholder="alerts@example.com" />
          </Field>
          <Field label={t('mail.fromName')}><Input value={form.from_name} onChange={(e) => set('from_name', e.target.value)} placeholder={t('mail.fromNamePlaceholder')} /></Field>
          <Field label={t('mail.username')} hint={t('mail.usernameHint')}><Input className="mono" value={form.username} onChange={(e) => set('username', e.target.value)} placeholder="rmm@example.com" autoComplete="off" /></Field>
          <Field label={t('mail.password')} hint={c.password_set ? t('mail.passwordSet') : t('cfg.writeOnly')}>
            <Input type="password" value={form.password} onChange={(e) => set('password', e.target.value)} placeholder={c.password_set ? '••••••••••••••••' : ''} autoComplete="new-password" />
          </Field>
        </div>
      </Card>

      <Card className="p-4 md:col-span-2">
        <div className="flex items-center gap-2 mb-3">
          <div className="h-8 w-8 rounded-lg bg-raised border border-line flex items-center justify-center text-muted"><Icon name="bell" size={15} /></div>
          <div className="text-[13px] font-semibold text-ink">{t('mail.test')}</div>
        </div>
        <div className="flex items-end gap-2 flex-wrap">
          <Field label={t('mail.testTo')} className="flex-1 min-w-[240px]" hint={t('mail.testToHint')}>
            <Input type="email" value={testTo} onChange={(e) => setTestTo(e.target.value)} placeholder="you@example.com" />
          </Field>
          <Button variant="secondary" icon="send" loading={testing} disabled={!(c.enabled || viaService) || dirty} onClick={test}
            title={dirty ? t('mail.saveFirst') : undefined}>{t('mail.sendTest')}</Button>
        </div>
        <div className="flex items-center justify-between gap-3 mt-4">
          <div className="text-[11.5px] text-faint flex items-center gap-1.5"><Icon name="info" size={13} />{t('mail.queueNote')}</div>
          <Button variant="primary" icon="check" loading={saving} onClick={save}>{t('mail.save')}</Button>
        </div>
      </Card>
    </div>
  );
}

function EnrollPanel({ canAdmin }) {
  const toast = useToast();
  const [token, setToken] = useState(null);
  const [busy, setBusy] = useState(false);
  const gen = async () => { setBusy(true); try { const minted = await api.createEnrollToken({ description: t('enrollp.manual'), uses: 1, ttl_hours: 24 }); setToken(minted); toast.success(t('site.tokenCreated'), t('enrollp.shownOnce')); } finally { setBusy(false); } };
  if (!canAdmin) return <Card><EmptyState icon="shield" title={t('app.denied')} msg={t('enrollp.needPerm')} /></Card>;
  return (
    <Card className="p-5 max-w-2xl">
      <div className="text-[14px] font-semibold text-ink mb-1">{t('enrollp.title')}</div>
      <div className="text-[12.5px] text-muted mb-4">{t('enrollp.intro')}</div>
      <Button variant="primary" icon="key" loading={busy} onClick={gen}>{t('enrollp.create')}</Button>
      {token && (
        <div className="mt-4 space-y-3 animate-fade-in">
          <div className="flex items-center gap-2 rounded-lg border border-warn/25 bg-warnsoft px-3 py-2"><Icon name="key" size={14} className="text-warn" /><span className="text-[12.5px] mono text-ink flex-1 truncate">{token.token}</span><CopyButton value={token.token} /></div>
          <div><div className="text-[12px] font-semibold text-muted mb-2">{t('enrollp.installCommand')}</div>
            <EnrollCommands token={token.token} />
          </div>
          <div className="text-[11.5px] text-faint">{t('enrollp.validity', { hours: token.ttl_hours, uses: token.uses })}</div>
        </div>
      )}
    </Card>
  );
}

window.SettingsScreen = SettingsScreen;
// The signed-out reset screen (app.jsx) asks for a new password too.
window.passwordProblem = passwordProblem;
window.PasswordFieldLabel = PasswordFieldLabel;
window.PasswordRules = PasswordRules;
