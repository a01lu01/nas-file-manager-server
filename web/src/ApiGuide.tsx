import { useState } from 'react';
import { BookOpen, ChevronDown, KeyRound, Search, Terminal } from 'lucide-react';
import { apiEndpoints, apiGroups, curlExample, javaScriptExample, matchingEndpoints, type ApiEndpoint } from './api-center-model';
import type { Translate } from './i18n';

import { rootTitle, type ApiRoot } from './api-scope';
import { ApiBuilder, focusFor, GuideSteps } from './ApiBuilder';
import type { Choice } from './api-flow';
import { ApiProbe } from './ApiProbe';
import { CopyValue } from './ApiCopy';
export { CopyValue };
export type { ApiRoot };

export function ApiGettingStarted({ base, roots, onApplications, onReference, t }: {
  base: string;
  roots: ApiRoot[];
  onApplications: () => void;
  onReference: (pick?: Choice) => void;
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
        <button className="text-button api-reference-link" type="button" onClick={() => onReference()}><BookOpen size={16} aria-hidden="true" />{t('apiReference')}</button>
      </section>
    </div>
    <ApiProbe base={base} onUse={onReference} t={t} />
  </>;
}

export function ApiReference({ base, roots, selection, t }: { base: string; roots: ApiRoot[]; selection?: Choice; t: Translate }) {
  const [search, setSearch] = useState('');
  const [group, setGroup] = useState(selection ? apiEndpoints.find(e => e.key === focusFor(selection))?.group ?? 'all' : 'all');
  const [chosen, setChosen] = useState('');
  const [focused, setFocused] = useState(() => focusFor(selection));
  const root = selection?.root?.id || roots.find(item => item.id === chosen)?.id || 'example-root';
  const agent = (id: string) => {
    setSearch('');
    setGroup(apiEndpoints.find(item => item.key === id)?.group ?? 'all');
    setFocused(id);
    window.requestAnimationFrame(() => document.getElementById('api-doc-' + id)?.focus());
  };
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
        {!selection && roots.length ? <label>{t('apiConfiguredSample')}<select value={root} onChange={event => setChosen(event.target.value)}>
          <option value="">{t('apiMock')}</option>
          {roots.map(item => <option value={item.id} key={item.id}>{rootTitle(item)}</option>)}
        </select></label> : null}
      </div>
      {selection ? <div className="api-scope-row">
        <span><strong>{t('apiVerified')}</strong> · {selection.root && rootTitle(selection.root)} {selection.path || selection.permissions?.share || selection.account?.name || ''}
          <small>{selection.root?.permissions?.join(' · ')} {selection.policy?.operations?.join(' · ')}</small>
          <small>{selection.root?.capabilities?.join(' · ')}</small>
          {selection.entry && <small>{selection.entry.size} B · {selection.entry.version}</small>}
        </span>
        {selection.root && <CopyValue label={t('apiCopyId')} t={t} value={selection.root.id} />}
      </div> : <p className="api-help">{t('apiSampleWarning')}</p>}
      <GuideSteps select={agent} t={t} />
      <details className="api-mount-list"><summary>{t('apiExtensions')}</summary>
        <p className="api-help">{t('apiExtrasHelp')}</p>
        {[
          ['events.uploads', 'upload-events → next_after → after', 'apiEvents'],
          ['files.monitoring', 'file-monitoring/candidates → next_before → before', 'apiMonitoring'],
          ['videos.catalog', 'videos → id + mapping_revision', 'apiAdminMedia'],
          ['galleries', 'galleries → gallery-albums → galleries/{id}/entries', 'apiGalleryHint'],
          ['files.range', 'files/content · Range', 'apiPlaybackHelp'],
          ['uploads.http', 'protocol-uploads · media-tasks · admin/settings', 'apiSpecialAccess'],
        ].map(([cap, path, help]) => <div key={cap} className="api-scope-row"><span>
          <code>{path}</code><small>{t(help)}</small></span>{!['uploads.http','galleries'].includes(cap) && <span className="api-app-state">
            {cap} · {t(!selection?.root ? 'apiConditional' : selection.root.capabilities?.includes(cap) ? 'apiGranted' : 'apiUnavailable')}</span>}
        </div>)}
      </details>
    </div>
    {matches.length === 0 ? <div className="api-card api-empty"><p>{t('apiNoEndpoints')}</p>
      <button type="button" className="button" onClick={() => { setGroup('all'); setSearch(''); }}>{t('apiClearFilters')}</button></div> : null}
    {byGroup.map(section => section.endpoints.length ? <div key={section.id} className="api-endpoint-group">
      <h3>{t('apiGroup_' + section.id)}</h3>
      {section.endpoints.map(endpoint => <EndpointCard key={root + ':' + endpoint.key} choice={selection} open={endpoint.key === focused} onOpen={setFocused} endpoint={endpoint} base={base} root={root} t={t} />)}
    </div> : null)}
  </section>;
}

function EndpointCard({ endpoint, base, root, choice, open, onOpen, t }: {
  endpoint: ApiEndpoint; base: string; root: string; choice?: Choice; open: boolean; onOpen: (id: string) => void; t: Translate;
}) {
  return <details className="api-endpoint" open={open}>
    <summary id={'api-doc-' + endpoint.key} onClick={event => { event.preventDefault(); onOpen(open ? '' : endpoint.key); }}>
      <span className={'api-method api-method-' + endpoint.method.toLowerCase()}>{endpoint.method}</span>
      <span className="api-endpoint-name"><strong>{t('apiDoc_' + endpoint.key)}</strong><code>{'/api/v1/' + endpoint.path}</code></span>
      <ChevronDown size={18} aria-hidden="true" />
    </summary>
    {open ? <div className="api-endpoint-content">
      <p className="api-help">{t('apiAbout_' + endpoint.key)}</p>
      <div className="api-endpoint-tools">
        {endpoint.permissions?.length ? <p className="api-grant-hint"><strong>{t('apiRequiredAccess')}</strong>
          {' '}{endpoint.permissions.map(permission => t('apiPermission_' + permission)).join(' · ')}</p> : null}
        <CopyValue value={base + endpoint.path} label={t('apiCopyEndpoint')} t={t} />
      </div>
      {endpoint.fields?.length ? <div className="api-param-wrap"><table className="api-param-table">
        <caption>{t('apiParameters')}</caption>
        <thead><tr><th scope="col">{t('name')}</th><th scope="col">{t('apiParamLocation')}</th><th scope="col">{t('apiRequired')}</th><th scope="col">{t('apiFieldDescription')}</th></tr></thead>
        <tbody>{endpoint.fields.map(([field, location, required, help, choices]) => <tr key={field}>
          <th scope="row"><code>{field}</code></th><td>{t('apiIn_' + location)}</td><td>{t(required && field.includes('.') ? 'apiConditional' : required ? 'apiRequired' :
            (field === 'version' && endpoint.group === 'shares') || (field === 'Idempotency-Key' && endpoint.key === 'shareFile') ? 'apiConditional' : 'apiOptional')}</td>
            <td>{t(help)}{choices.length > 0 && <small>{choices.join(' · ')}</small>}</td>
        </tr>)}</tbody></table></div> : null}
      <ApiBuilder endpoint={endpoint} base={base} root={root} choice={choice} t={t} />
    </div> : null}
  </details>;
}
