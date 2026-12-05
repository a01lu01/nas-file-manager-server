import { useEffect, useRef, useState, type FormEvent } from 'react';
import { BookOpen, ChevronDown, Clipboard, KeyRound, Play, Search, Terminal } from 'lucide-react';
import { apiEndpoints, apiGroups, curlExample, javaScriptExample, matchingEndpoints, probeAPI, type ApiEndpoint, type ProbeEndpoint, type ProbeResult } from './api-center-model';
import type { Translate } from './i18n';

export interface ApiRoot { id: string; label: string; sharing_enabled?: boolean }

export function CopyValue({ value, label, t }: { value: string; label: string; t: Translate }) {
  const [status, setStatus] = useState('');
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setStatus('apiClipboardCopied');
    } catch {
      setStatus('apiCopyManual');
    }
  }
  return <div className="api-copy">
    <button type="button" className="button" onClick={() => void copy()}><Clipboard size={15} aria-hidden="true" />{label}</button>
    <span className="api-copy-status" role="status">{status ? t(status) : ''}</span>
  </div>;
}

function ApiProbe({ base, roots, t }: { base: string; roots: ApiRoot[]; t: Translate }) {
  const input = useRef<HTMLInputElement>(null);
  const active = useRef<AbortController>();
  const [operation, setOperation] = useState<ProbeEndpoint>('capabilities');
  const [chosen, setChosen] = useState('');
  const [running, setRunning] = useState(false);
  const [message, setMessage] = useState('');
  const [result, setResult] = useState<ProbeResult>();
  const root = roots.find(item => item.id === chosen)?.id ?? roots[0]?.id ?? '';

  useEffect(() => () => {
    const current = active.current;
    active.current = undefined;
    current?.abort();
  }, []);

  async function run(event: FormEvent) {
    event.preventDefault();
    if (active.current) return;
    const key = input.current?.value.trim() ?? '';
    setResult(undefined);
    if (!/^[\x21-\x7e]{1,256}$/.test(key)) { setMessage('apiProbeInvalidKey'); return; }
    if (operation === 'files' && !root) return;
    setRunning(true);
    setMessage('');
    const controller = new AbortController();
    active.current = controller;
    const timeout = window.setTimeout(() => controller.abort('timeout'), 12000);
    try {
      const value = await probeAPI(base, operation, root, key, controller.signal);
      if (active.current === controller) setResult(value);
    } catch {
      if (active.current === controller) {
        setMessage(controller.signal.reason === 'timeout' ? 'apiProbeTimeout' : controller.signal.aborted ? 'cancelled' : 'network_error');
      }
    } finally {
      window.clearTimeout(timeout);
      if (active.current === controller) {
        active.current = undefined;
        setRunning(false);
      }
    }
  }

  return <section className="api-card api-probe">
    <div className="api-card-heading"><Play size={19} aria-hidden="true" /><h2>{t('apiTry')}</h2></div>
    <p className="api-help">{t('apiProbeHint')}</p>
    <form onSubmit={run}>
      <div className="api-probe-grid">
        <label>{t('apiOperation')}<select value={operation} disabled={running} onChange={event => {
          setOperation(event.target.value as ProbeEndpoint);
          setResult(undefined);
          setMessage('');
        }}>
          <option value="capabilities">{t('apiDoc_capabilities')}</option>
          <option value="roots">{t('apiDoc_roots')}</option>
          {roots.length ? <option value="files">{t('apiDoc_files')}</option> : null}
        </select></label>
        {operation === 'files' ? <label>{t('apiRoot')}<select value={root} disabled={running} onChange={event => {
          setChosen(event.target.value);
          setResult(undefined);
        }}>
          {roots.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
        </select></label> : null}
        <label className="api-probe-key">{t('apiKeyLabel')}<input ref={input} required type="password" autoComplete="off" spellCheck={false} autoCapitalize="none"
          disabled={running} maxLength={256} placeholder={t('apiProbePlaceholder')} /></label>
      </div>
      <div className="api-actions">
        <button type="submit" className="primary" disabled={running}>{t(running ? 'apiRequestPending' : 'apiSendRequest')}</button>
        {running ? <button type="button" className="button" onClick={() => active.current?.abort()}>{t('cancel')}</button> : null}
      </div>
    </form>
    {message ? <p className="api-result api-result-error" role="alert">{t(message)}</p> : null}
    {result ? <div className={'api-result' + (result.status >= 400 || result.body === null ? ' api-result-error' : '')}>
      <p role="status"><strong>{t('apiHTTPStatus', { status: result.status })}</strong>
        {' · '}{t(result.status === 401 ? 'apiProbeUnauthorized' : result.status === 403 ? 'apiProbeForbidden' :
          result.status >= 400 ? 'apiProbeFailed' : result.body === null ? 'apiProbeNonJSON' : 'apiProbeSucceeded')}</p>
      {result.requestId ? <p className="api-help">{t('apiRequestId')} <code>{result.requestId}</code></p> : null}
      {result.body !== null ? <pre tabIndex={0} aria-label={t('apiResult')}><code>{JSON.stringify(result.body, null, 2)}</code></pre> : null}
    </div> : null}
  </section>;
}

export function ApiGettingStarted({ base, roots, onApplications, onReference, t }: {
  base: string;
  roots: ApiRoot[];
  onApplications: () => void;
  onReference: () => void;
  t: Translate;
}) {
  const [language, setLanguage] = useState('curl');
  const snippet = language === 'curl' ? curlExample(base, apiEndpoints[0], 'example-root') : javaScriptExample(base);
  return <>
    <div className="api-start-grid">
      <section className="api-card">
        <div className="api-card-heading"><KeyRound size={19} aria-hidden="true" /><h2>{t('apiAuthentication')}</h2></div>
        <p className="api-help">{t('apiAuthHint')}</p>
        <ol className="api-steps">
          <li><strong>{t('apiStepCreate')}</strong><p>{t('apiStepCreateHint')}</p></li>
          <li><strong>{t('apiStepStore')}</strong><p>{t('apiStepStoreHint')}</p></li>
          <li><strong>{t('apiStepCall')}</strong><p>{t('apiStepCallHint')}</p></li>
        </ol>
        <button type="button" className="primary" onClick={onApplications}>{t('apiApplications')}</button>
      </section>
      <section className="api-card">
        <div className="api-card-heading"><Terminal size={19} aria-hidden="true" /><h2>{t('apiFirstRequest')}</h2></div>
        <p className="api-help">{t('apiExampleKey')}</p>
        <div className="api-actions api-example-controls">
          <select aria-label={t('apiExampleLanguage')} value={language} onChange={event => setLanguage(event.target.value)}>
            <option value="curl">cURL</option><option value="js">{t('apiNodeExample')}</option>
          </select>
          <CopyValue key={language} value={snippet} label={t('apiCopyExample')} t={t} />
        </div>
        <pre tabIndex={0} aria-label={t('apiRequestSample')}><code>{snippet}</code></pre>
        <button className="text-button api-reference-link" type="button" onClick={onReference}><BookOpen size={16} aria-hidden="true" />{t('apiReference')}</button>
      </section>
    </div>
    <ApiProbe base={base} roots={roots} t={t} />
  </>;
}

export function ApiReference({ base, roots, t }: { base: string; roots: ApiRoot[]; t: Translate }) {
  const [search, setSearch] = useState('');
  const [group, setGroup] = useState('all');
  const [chosen, setChosen] = useState('');
  const root = roots.find(item => item.id === chosen)?.id ?? roots[0]?.id ?? 'example-root';
  const matches = matchingEndpoints(group, search, t);
  const byGroup = apiGroups.map(id => ({ id, endpoints: matches.filter(endpoint => endpoint.group === id) }));

  return <section className="api-reference">
    <div className="api-card api-doc-toolbar">
      <div><h2>{t('apiReference')}</h2><p className="api-help">{t('apiReferenceHint')}</p></div>
      <div className="api-control-row">
        <label className="api-search"><span>{t('apiSearchEndpoints')}</span><span><Search size={16} aria-hidden="true" />
          <input type="search" value={search} placeholder={t('apiSearchExample')} onChange={event => setSearch(event.target.value)} /></span></label>
        <label>{t('apiEndpointGroup')}<select value={group} onChange={event => setGroup(event.target.value)}>
          <option value="all">{t('recordAll')}</option>
          {apiGroups.map(id => <option value={id} key={id}>{t('apiGroup_' + id)}</option>)}
        </select></label>
        {roots.length ? <label>{t('apiExampleRoot')}<select value={root} onChange={event => setChosen(event.target.value)}>
          {roots.map(item => <option value={item.id} key={item.id}>{item.label || item.id}</option>)}
        </select></label> : null}
      </div>
    </div>
    {matches.length === 0 ? <div className="api-card api-empty"><p>{t('apiNoEndpoints')}</p>
      <button type="button" className="button" onClick={() => { setGroup('all'); setSearch(''); }}>{t('apiClearFilters')}</button></div> : null}
    {byGroup.map(section => section.endpoints.length ? <div key={section.id} className="api-endpoint-group">
      <h3>{t('apiGroup_' + section.id)}</h3>
      {section.endpoints.map(endpoint => <EndpointCard key={endpoint.key} endpoint={endpoint} base={base} root={root} t={t} />)}
    </div> : null)}
  </section>;
}

function EndpointCard({ endpoint, base, root, t }: { endpoint: ApiEndpoint; base: string; root: string; t: Translate }) {
  const [expanded, setExpanded] = useState(endpoint.key === 'capabilities');
  const example = expanded ? curlExample(base, endpoint, root) : '';
  return <details className="api-endpoint" open={expanded} onToggle={event => setExpanded(event.currentTarget.open)}>
    <summary>
      <span className={'api-method api-method-' + endpoint.method.toLowerCase()}>{endpoint.method}</span>
      <span className="api-endpoint-name"><strong>{t('apiDoc_' + endpoint.key)}</strong><code>{'/api/v1/' + endpoint.path}</code></span>
      <ChevronDown size={18} aria-hidden="true" />
    </summary>
    {expanded ? <div className="api-endpoint-content">
      <p className="api-help">{t('apiAbout_' + endpoint.key)}</p>
      <div className="api-endpoint-tools">
        {endpoint.permissions?.length ? <p className="api-grant-hint"><strong>{t('apiRequiredAccess')}</strong>
          {' '}{endpoint.permissions.map(permission => t('apiPermission_' + permission)).join(' · ')}</p> : null}
        <CopyValue value={base + endpoint.path} label={t('apiCopyEndpoint')} t={t} />
      </div>
      {endpoint.fields?.length ? <div className="api-param-wrap"><table className="api-param-table">
        <caption>{t('apiParameters')}</caption>
        <thead><tr><th scope="col">{t('name')}</th><th scope="col">{t('apiParamLocation')}</th><th scope="col">{t('apiRequired')}</th><th scope="col">{t('apiFieldDescription')}</th></tr></thead>
        <tbody>{endpoint.fields.map(([field, location, required, help]) => <tr key={field}>
          <th scope="row"><code>{field}</code></th><td>{t('apiIn_' + location)}</td><td>{t(required ? 'apiRequired' : 'apiOptional')}</td><td>{t(help)}</td>
        </tr>)}</tbody></table></div> : null}
      <div className="api-code-grid">
        <section><h4>{t('apiRequestSample')}</h4>
          <CopyValue key={root} value={example} label={t('apiCopyExample')} t={t} />
          <pre tabIndex={0} aria-label={t('apiRequestSample')}><code>{example}</code></pre>
          {endpoint.idempotency ? <p className="api-help">{t('apiIdempotencyExample')}</p> : null}
        </section>
        <section><h4>{t('apiResponseSample')} <code>{endpoint.status}</code></h4>
          {endpoint.response ? <pre tabIndex={0} aria-label={t('apiResponseSample')}><code>{JSON.stringify(endpoint.response, null, 2)}</code></pre> :
            <p className="api-help">{t('apiBinaryResponse')}</p>}
        </section>
      </div>
    </div> : null}
  </details>;
}
