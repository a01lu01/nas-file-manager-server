import { useEffect, useRef, useState } from 'react';
import { ChevronRight, File, Folder, Play } from 'lucide-react';
import { bytes, parentOf, type ManagedShare } from './api';
import { apiEndpoints, probeAPI, type ProbeEndpoint, type ProbeResult } from './api-center-model';
import { advice, child, chunkPlan, RequestGate, rootForOperation, safeDiagnostic, shareKind, validPath,
  type Choice, type Entry, type Policy } from './api-flow';
import { rootTitle, type ApiRoot } from './api-scope';
import { CopyValue } from './ApiCopy';
import type { Translate } from './i18n';

type Page = {
  items?: Entry[];
  uploads?: NonNullable<Choice['upload']>[];
  jobs?: NonNullable<Choice['job']>[];
  next_after?: string;
  next_offset?: number;
};

const operations = ['files', 'files/stat', 'upload', 'files/share', 'uploads', 'jobs', 'shares',
  'nas/status', 'nas/accounts/capabilities', 'nas/groups', 'nas/accounts', 'nas/account-batches', 'nas/shares/{share}/permissions', 'nas/files/acl', 'roots', 'capabilities'] as const;
type Operation = typeof operations[number];
type Request = { endpoint: ProbeEndpoint; segment?: string; params?: Record<string, string>; checkParent?: boolean; item?: Choice };
type Session = { roots: ApiRoot[]; limit: number; version: string; instance_id: string; capabilities?: string[] };

export function ApiProbe({ base, onUse, t }: { base: string; onUse: (choice: Choice) => void; t: Translate }) {
  const input = useRef<HTMLInputElement>(null);
  const [gate] = useState(() => new RequestGate());
  const [session, setSession] = useState<Session>();
  const [operation, setOperation] = useState<Operation>('files');
  const [chosen, setChosen] = useState('');
  const [folder, setFolder] = useState('.');
  const [path, setPath] = useState('');
  const [selected, setSelected] = useState<Choice>();
  const [checkedParent, setCheckedParent] = useState('');
  const [policy, setPolicy] = useState<Policy>();
  const [previous, setPrevious] = useState<Choice['permissions']>();
  const [running, setRunning] = useState(false);
  const [message, setMessage] = useState('');
  const [result, setResult] = useState<ProbeResult>();
  const [last, setLast] = useState<ProbeEndpoint>();
  const roots = rootForOperation(session?.roots ?? [], operation).filter(r =>
    operation !== 'nas/files/acl' || policy?.acl_roots?.some(a => r.id === a.id));
  const root = roots.find(r => r.id === chosen);
  const needsRoot = ['files', 'files/stat', 'files/share', 'upload', 'nas/files/acl'].includes(operation);
  const requiresPolicy = operation.startsWith('nas/') && operation !== 'nas/accounts/capabilities' && operation !== 'nas/status';
  const needPolicy = requiresPolicy && !policy;
  const folderPath = folder === '.' ? [] : folder.split('/');
  const page = (result && result.status === 200 ? result.body as Page : undefined) ?? {};
  const plan = selected?.upload && chunkPlan(selected.upload.expected_size, selected.upload.received_bytes);
  useEffect(() => () => gate.cancel(), [gate]);

  function clear(all = false) {
    gate.cancel();
    setRunning(false);
    setMessage('');
    setPrevious(undefined);
    setCheckedParent('');
    setSelected(undefined);
    setLast(undefined);
    setResult(undefined);
    if (all) { setSession(undefined); setPolicy(undefined); setChosen(''); setPath(''); setFolder('.'); }
  }

  async function run(action?: Request) {
    const key = input.current?.value.trim() ?? '';
    const old = selected?.permissions;
    clear(!action);
    if (action?.endpoint === 'nas/accounts/capabilities') setPolicy(undefined);
    if (!/^[\x21-\x7e]{1,256}$/.test(key)) { setMessage('apiProbeInvalidKey'); return; }
    const controller = gate.start();
    setRunning(true);
    const timeout = window.setTimeout(() => controller.abort('timeout'), 12000);
    async function get(endpoint: ProbeEndpoint, options?: Request) {
      const response = await probeAPI(base, endpoint, chosen, key, controller.signal, options);
      if (!gate.current(controller) || controller.signal.aborted) throw Error('cancelled');
      if (response.status === 401 || response.status === 403 && endpoint === 'roots') { setSession(undefined); setPolicy(undefined); setChosen(''); setPath(''); setFolder('.'); }
      setLast(endpoint);
      setResult(response);
      return response.status === 200 ? response.body : undefined;
    }
    try {
      if (!action) {
        const data = await get('roots') as { roots: ApiRoot[] } | undefined;
        if (!Array.isArray(data?.roots) || !gate.current(controller)) return;
        const caps = await get('capabilities') as Session & { max_upload_bytes: number };
        if (!caps || !gate.current(controller)) return;
        setSession({ roots: data.roots, limit: caps.max_upload_bytes, version: caps.version, instance_id: caps.instance_id, capabilities: caps.capabilities });
        setOperation(data.roots.some(r => r.capabilities?.includes('files.list')) ? 'files' : caps.capabilities?.includes('nas.status.read') ? 'nas/status' : 'upload');
        return;
      }
      const { endpoint, params, item } = action;
      const body = await get(endpoint, action);
      if (!body || !gate.current(controller)) return;
      const scope = { root, policy, limit: session?.limit, endpoint, capabilities: session?.capabilities };
      if (endpoint === 'files') {
        setFolder(params?.path || '.');
        if (params?.path && params.path !== '.') setPath(params.path);
        else setPath('');
      }
      if (endpoint === 'files/stat' && action.checkParent) {
        if ((body as Entry).directory) setCheckedParent(params?.path ?? '.');
        else setMessage('apiParentConflict');
        return;
      }
      if (endpoint === 'files/stat') setSelected({ ...scope, entry: body as Entry, path: params?.path });
      if (endpoint === 'files/share') setSelected({ ...scope, ...item });
      if (endpoint === 'jobs/{id}') setSelected({ ...scope, job: { id: action.segment! } });
      if (endpoint === 'uploads/{id}') {
        const upload = body as NonNullable<Choice['upload']>;
        const target = session?.roots.find(r => r.id === upload.root_id);
        if (target && upload.id === action.segment) {
          setChosen(target.id);
          setSelected({ ...scope, root: target, upload, path: upload.state === 'completed' ? upload.final_path : undefined });
        }
      }
      if (endpoint === 'nas/accounts/capabilities') {
        const rights = body as Policy;
        setPolicy(rights);
        setSelected({ ...scope, policy: rights });
      }
      if (endpoint === 'nas/status') setSelected({ ...scope });
      if (endpoint === 'nas/groups') setSelected({ ...scope });
      if (endpoint === 'nas/accounts/{name}') {
        const account = body as NonNullable<Choice['account']>;
        setSelected({ ...scope, account: { name: account.name, id: account.id } });
      }
      if (endpoint === 'nas/account-batches/{id}') {
        const batch = body as { id: string; items?: { id: string; state?: string }[] };
        const failed = batch.items?.find(it => it.state === 'failed');
        setSelected({ ...scope, batch: { id: batch.id, itemId: failed?.id } });
      }
      if (endpoint === 'nas/shares/{share}/permissions') {
        const permissions = body as NonNullable<Choice['permissions']>;
        if (permissions.share !== action.segment) throw Error('invalid_request');
        if (old?.share === permissions.share && old.revision !== permissions.revision) setPrevious(old);
        setSelected({ ...scope, permissions });
      }
      if (endpoint === 'nas/files/acl') setSelected({ ...scope, path: params?.path, acl: body as Choice['acl'] });
    } catch {
      if (gate.current(controller)) setMessage(controller.signal.aborted ? 'apiProbeTimeout' : 'network_error');
    } finally {
      window.clearTimeout(timeout);
      if (gate.current(controller)) setRunning(false);
    }
  }

  function browse(name: string, after = '') {
    void run({ endpoint: 'files', params: { path: name, root: chosen, limit: '20', ...(after ? { after } : {}) } });
  }
  function stat(name: string) {
    void run({ endpoint: 'files/stat', params: { root: chosen, path: name } });
  }
  function submit(cursor = '') {
    if (!session) return void run();
    if (needPolicy) return void run({ endpoint: 'nas/accounts/capabilities' });
    if (needsRoot && !root) return;
    if (operation === 'files' || operation === 'files/share') return browse(folder, cursor);
    if (operation === 'upload') {
      if (validPath(path) && root?.capabilities?.includes('files.stat') && checkedParent !== parentOf(path)) {
        return void run({ endpoint: 'files/stat', checkParent: true, params: { root: chosen, path: parentOf(path) } });
      }
      if (validPath(path)) onUse({ root, path, limit: session.limit, endpoint: 'uploads' });
      return;
    }
    if (operation === 'nas/shares/{share}/permissions') return void run({ endpoint: operation, segment: path });
    if (operation === 'nas/accounts') return void run({ endpoint: operation, params: { q: path, offset: cursor || '0' } });
    if (operation === 'shares') return void run({ endpoint: operation, params: { status: 'active', ...(cursor ? { after: cursor } : {}) } });
    if (operation === 'files/stat' || operation === 'nas/files/acl') return void run({ endpoint: operation, params: { root: chosen, path } });
    void run({ endpoint: operation });
  }

  const fields = ['files/stat', 'nas/files/acl', 'upload', 'nas/accounts'].includes(operation);
  const permission = operation === 'nas/shares/{share}/permissions';
  const blocked = !needPolicy && ((needsRoot && !root) || (permission && !path) ||
    (fields && operation !== 'nas/accounts' && !validPath(path) && !(operation === 'files/stat' && path === '.')));
  const diagnostic = result && last && safeDiagnostic(last, result);
  const next = page.next_after ?? page.next_offset;
  const file = selected?.entry;
  return <section className="api-card api-probe">
    <div className="api-card-heading"><Play size={19} aria-hidden="true" /><h2>{t('apiTry')}</h2></div>
    <p className="api-help">{t('apiProbeHint')}</p>
    <form onSubmit={event => { event.preventDefault(); submit(); }}>
      <div className="api-probe-grid">
        <label>{t('apiKeyLabel')}<input ref={input} type="password" autoCapitalize="none" spellCheck={false} autoComplete="off" required
          placeholder={t('apiProbePlaceholder')} onChange={() => clear(true)} /></label>
        {session && <label>{t('apiOperation')}<select value={operation} onChange={event => {
          clear(); setOperation(event.target.value as Operation); setChosen(''); setFolder('.'); setPath('');
        }}>{operations.map(op => <option key={op} value={op}>{t('apiDoc_' + (op === 'upload' ? 'registerUpload' :
          apiEndpoints.find(e => e.path === op && e.method === 'GET')?.key))}</option>)}</select></label>}
      </div>
      {session && <p className="api-help">{t('apiVerified')} · v{session.version} · {session.instance_id} · max_upload_bytes {session.limit}</p>}
      {session && !needPolicy && <div className="api-control-row">
        {needsRoot && <label>{t('apiExampleRoot')}<select value={chosen} required onChange={e => {
          clear(); setChosen(e.target.value); setFolder('.'); setPath('');
        }}><option value="">{t(roots.length ? 'apiChoose' : 'apiCheckScope')}</option>
          {roots.map(r => <option key={r.id} value={r.id}>{rootTitle(r)}</option>)}</select></label>}
        {fields && <label>{operation === 'nas/accounts' ? 'q' : t('apiRelative')}<input value={path} placeholder="Archive/2027.xlsx"
          onChange={e => { clear(); setPath(e.target.value); }} /></label>}
        {permission && <label>{t('apiNasShare')}<select value={path} onChange={e => { clear(); setPath(e.target.value); }}>
          <option value="">{t('apiChoose')}</option>{policy?.shares?.map(name => <option key={name}>{name}</option>)}</select></label>}
      </div>}
      {session && needsRoot && !needPolicy && !roots.length && <p className="api-inline-note">{t('apiCheckScope')}</p>}
      {root && <div className="api-scope-row"><span>{rootTitle(root)}<small>{root.permissions?.join(' · ')}<br />{root.capabilities?.join(' · ')}</small></span>
        <CopyValue label={t('apiCopyId')} t={t} value={root.id} /></div>}
      {operation === 'upload' && root && validPath(path) && <p className="api-help">
        {checkedParent ? t('apiChecked') : t('apiDestination')} · {parentOf(path)} → <strong>{path.split('/').at(-1)}</strong>
      </p>}
      <div className="api-actions">
        <button className="primary" type="submit" disabled={running || (!!session && blocked)}>{t(running ? 'busy' : !session ? 'apiVerifyKey' :
          needPolicy ? 'apiDoc_nasPolicy' : operation === 'upload' ?
            root?.capabilities?.includes('files.stat') && !checkedParent ? 'apiCheckParent' : 'apiUse' : 'apiSendRequest')}</button>
        {operation === 'upload' && validPath(path) && root && result?.status === 404 && parentOf(path) !== '.' &&
          <button type="button" className="button" onClick={() => onUse({ root, path: parentOf(path), endpoint: 'files/stat', prepareFolder: true })}>{t('apiDoc_directories')}</button>}
        {running && <button type="button" className="button" onClick={() => clear()}>{t('cancel')}</button>}
        {session && <button type="button" className="text-button" onClick={() => { if (input.current) input.current.value = ''; clear(true); }}>{t('apiClearKey')}</button>}
      </div>
    </form>
    {message && <p className="api-result api-result-error" role="alert">{t(message)}</p>}
    {session && root && ['files', 'files/share'].includes(operation) && <nav className="api-actions api-crumbs" aria-label={t('apiRelative')}>
      <button type="button" onClick={() => browse('.')}>{root.label || root.id}</button>
      {folderPath.map((part, i) => <button key={i} type="button" onClick={() => browse(folderPath.slice(0, i + 1).join('/'))}><ChevronRight size={14}/>{part}</button>)}
    </nav>}
    {last === 'files' && page.items?.map(entry => {
      const name = child(folder, entry.name);
      const Icon = entry.directory ? Folder : File;
      const item = { root, entry, path: name, limit: session?.limit };
      return <div key={name} className="api-scope-row">
        <button type="button" className="text-button" onClick={() => entry.directory ? browse(name) : setSelected(item)}>
          <Icon size={16}/>{entry.name}</button>
        <div className="api-actions">
          {!entry.directory && <small>{bytes(entry.size)}</small>}
          {root?.capabilities?.includes('files.stat') && <button className="text-button" type="button" onClick={() => stat(name)}>stat</button>}
          {operation === 'files/share' && <button type="button" className="button" onClick={() => void run({ endpoint: 'files/share', item,
            params: { root: chosen, path: name, kind: shareKind(name, entry), version: entry.version } })}>{t('apiDoc_shareOptions')}</button>}
          <button type="button" className="button" onClick={() => onUse(item)}>{t('apiUse')}</button>
        </div>
      </div>;
    })}
    {last === 'uploads' && page.uploads?.map(u => <div key={u.id} className="api-scope-row">
      <span>{u.root_id} / {u.path}<small>{u.id} · {bytes(u.expected_size)} · {u.state}</small></span>
      <button type="button" className="button" onClick={() => void run({ endpoint: 'uploads/{id}', segment: u.id })}>{t('apiDoc_getUpload')}</button>
    </div>)}
    {last === 'jobs' && page.jobs?.map(j => <button key={j.id} type="button" className="text-button" onClick={() => void run({ endpoint: 'jobs/{id}', segment: j.id })}>{j.id}</button>)}
    {last === 'nas/accounts' && (page.items ?? []).map(row => <button key={row.name} type="button" className="text-button"
      onClick={() => void run({ endpoint: 'nas/accounts/{name}', segment: row.name })}>{row.name}</button>)}
    {last === 'nas/account-batches' && ((result?.body as { items?: { id: string; state?: string; total_items?: number }[] } | null)?.items ?? []).map(b => b && <div key={b.id} className="api-scope-row">
      <span>{b.id}<small>{b.state} · {b.total_items ?? 0}</small></span>
      <button type="button" className="button" onClick={() => void run({ endpoint: 'nas/account-batches/{id}', segment: b.id })}>{t('apiDoc_nasBatchGet')}</button>
    </div>)}
    {last === 'shares' && ((result?.body as { items?: ManagedShare[] } | null)?.items ?? []).map(s => s && <div key={s.id} className="api-scope-row">
      <span>{s.name || s.path || s.kind}<small>{s.root_id} · {s.kind} · {s.id}</small></span><div className="api-actions">
        <button type="button" className="button" onClick={() => void run({ endpoint: 'shares/{id}/statistics', segment: s.id })}>{t('apiDoc_shareStats')}</button>
        <button type="button" className="button" onClick={() => onUse({ share: { id: s.id, root_id: s.root_id, kind: s.kind, status: s.status },
          root: session?.roots.find(r => r.id === s.root_id) })}>{t('apiUse')}</button>
      </div></div>)}
    {next != null && next !== '' && <button type="button" className="button" onClick={() => submit(String(next))}>{t('apiNext')}</button>}
    {previous && <div className="api-inline-note">{t('apiPrevious')} · {previous.revision}
      <pre>{JSON.stringify(previous.entries, null, 2)}</pre><pre>{JSON.stringify(selected?.permissions?.entries, null, 2)}</pre></div>}
    {selected && <div className="api-scope-row">
      <span>{selected.path || selected.permissions?.share || selected.account?.name || selected.batch?.id || selected.job?.id || last}
        {file && <small>{bytes(file.size)} · {file.version}</small>}
        {plan && <small>{plan.received} / {plan.size} B · {t('apiRemaining')} {plan.remaining} B · {t('apiPart')} {plan.length} B</small>}</span>
      <div className="api-actions">
        {selected.upload?.state === 'completed' && selected.path && root?.capabilities?.includes('files.stat') &&
          <button className="button" type="button" onClick={() => stat(selected.path!)}>stat · final_path</button>}
        <button type="button" className="button" onClick={() => onUse(selected)}>{t('apiUse')}</button>
      </div></div>}
    {result && diagnostic && <div className={'api-result' + (result.status >= 400 || result.body === null ? ' api-result-error' : '')}>
      <p role="status"><strong>GET {last} · HTTP {result.status}</strong> · {t(advice(result))}{result.retryAfter && <> · Retry-After {result.retryAfter}</>}</p>
      <div className="api-actions"><code>{result.requestId} {diagnostic.code} {diagnostic.field}</code>
        <CopyValue label={t('apiDiagnostic')} t={t} value={JSON.stringify(diagnostic)} /></div>
      {result.body != null && <details open={result.status >= 400 || ['files/stat','nas/status','nas/shares/{share}/permissions','shares/{id}/statistics','files/share'].includes(last!)}>
        <summary>{t('apiResult')}</summary><pre tabIndex={0}>{JSON.stringify(result.body, null, 2)}</pre>
      </details>}
    </div>}
  </section>;
}
