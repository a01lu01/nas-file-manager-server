import { useState } from 'react';
import { BookOpen, ChevronDown, KeyRound, Search, Terminal, X } from 'lucide-react';
import { CardHeading, StatusBadge } from './admin-ui';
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
  const hasFilter = Boolean(search.trim() || group !== 'all');

  return <section className="api-reference">
    <div className="settings-card api-doc-toolbar-card">
      <CardHeading icon={BookOpen} title={t('apiReference')} count={matches.length} description={t('apiReferenceHint')}>
        {hasFilter ? (
          <button type="button" className="button" onClick={() => { setGroup('all'); setSearch(''); }}>
            {t('apiClearFilters')}
          </button>
        ) : null}
      </CardHeading>
      <div className="settings-card-body api-doc-toolbar-body">
        <div className="api-doc-filters">
          <label className="api-doc-field is-search">
            <span>{t('apiSearchEndpoints')}</span>
            <div className="api-search-input">
              <Search size={15} aria-hidden="true" />
              <input
                type="search"
                value={search}
                placeholder={t('apiSearchExample')}
                onChange={event => setSearch(event.target.value)}
              />
              {search ? (
                <button
                  type="button"
                  className="icon-button api-search-clear"
                  aria-label={t('apiClearFilters')}
                  onClick={() => setSearch('')}
                >
                  <X size={14} aria-hidden="true" />
                </button>
              ) : null}
            </div>
          </label>
          <label className="api-doc-field">
            <span>{t('apiEndpointGroup')}</span>
            <select value={group} onChange={event => setGroup(event.target.value)}>
              <option value="all">{t('recordAll')}</option>
              {apiGroups.map(id => <option value={id} key={id}>{t('apiGroup_' + id)}</option>)}
            </select>
          </label>
          {!selection && roots.length ? (
            <label className="api-doc-field">
              <span>{t('apiConfiguredSample')}</span>
              <select value={root} onChange={event => setChosen(event.target.value)}>
                <option value="">{t('apiMock')}</option>
                {roots.map(item => <option value={item.id} key={item.id}>{rootTitle(item)}</option>)}
              </select>
            </label>
          ) : null}
        </div>

        {selection ? (
          <div className="api-selection-banner">
            <div className="api-selection-meta">
              <StatusBadge tone="active">{t('apiVerified')}</StatusBadge>
              <strong>{selection.root && rootTitle(selection.root)}</strong>
              <span>{selection.path || selection.permissions?.share || selection.account?.name || ''}</span>
            </div>
            <div className="api-selection-tags">
              {(selection.root?.permissions ?? []).map(p => <span key={p} className="api-chip-tag">{p}</span>)}
              {(selection.policy?.operations ?? []).map(op => <span key={op} className="api-chip-tag">{op}</span>)}
              {(selection.root?.capabilities ?? []).map(cap => <span key={cap} className="api-chip-tag is-subtle">{cap}</span>)}
              {selection.entry ? <span className="api-chip-tag is-subtle">{selection.entry.size} B · {selection.entry.version}</span> : null}
            </div>
            {selection.root ? <CopyValue label={t('apiCopyId')} t={t} value={selection.root.id} /> : null}
          </div>
        ) : (
          <p className="api-toolbar-note">{t('apiSampleWarning')}</p>
        )}

        <div className="api-doc-accordions">
          <GuideSteps select={agent} t={t} />
          <details className="api-fold-card">
            <summary>
              <ChevronDown size={16} aria-hidden="true" />
              <span>{t('apiExtensions')}</span>
            </summary>
            <div className="api-fold-body">
              <p className="api-fold-desc">{t('apiExtrasHelp')}</p>
              <div className="api-ext-grid">
                {[
                  ['events.uploads', 'upload-events → next_after → after', 'apiEvents'],
                  ['files.monitoring', 'file-monitoring/candidates → next_before → before', 'apiMonitoring'],
                  ['videos.catalog', 'videos → id + mapping_revision', 'apiAdminMedia'],
                  ['galleries', 'galleries → gallery-albums → galleries/{id}/entries', 'apiGalleryHint'],
                  ['files.range', 'files/content · Range', 'apiPlaybackHelp'],
                  ['uploads.http', 'protocol-uploads · media-tasks · admin/settings', 'apiSpecialAccess'],
                ].map(([cap, path, help]) => (
                  <div key={cap} className="api-ext-item">
                    <div className="api-ext-head">
                      <code className="api-ext-path">{path}</code>
                      {!['uploads.http', 'galleries'].includes(cap) ? (
                        <StatusBadge tone={!selection?.root ? '' : selection.root.capabilities?.includes(cap) ? 'ok' : 'warn'}>
                          {cap} · {t(!selection?.root ? 'apiConditional' : selection.root.capabilities?.includes(cap) ? 'apiGranted' : 'apiUnavailable')}
                        </StatusBadge>
                      ) : null}
                    </div>
                    <p className="api-ext-desc">{t(help)}</p>
                  </div>
                ))}
              </div>
            </div>
          </details>
        </div>
      </div>
    </div>

    {matches.length === 0 ? (
      <div className="settings-card api-empty-card">
        <p>{t('apiNoEndpoints')}</p>
        <button type="button" className="button" onClick={() => { setGroup('all'); setSearch(''); }}>
          {t('apiClearFilters')}
        </button>
      </div>
    ) : null}

    {byGroup.map(section => section.endpoints.length ? (
      <div key={section.id} className="api-endpoint-group">
        <div className="api-group-heading">
          <h3>{t('apiGroup_' + section.id)}</h3>
          <span className="settings-count-pill">{section.endpoints.length}</span>
        </div>
        <div className="api-endpoint-list">
          {section.endpoints.map(endpoint => (
            <EndpointCard
              key={root + ':' + endpoint.key}
              choice={selection}
              open={endpoint.key === focused}
              onOpen={setFocused}
              endpoint={endpoint}
              base={base}
              root={root}
              t={t}
            />
          ))}
        </div>
      </div>
    ) : null)}
  </section>;
}

function EndpointCard({ endpoint, base, root, choice, open, onOpen, t }: {
  endpoint: ApiEndpoint; base: string; root: string; choice?: Choice; open: boolean; onOpen: (id: string) => void; t: Translate;
}) {
  const permSummary = endpoint.permissions?.length
    ? endpoint.permissions.map(permission => t('apiPermission_' + permission)).join(' · ')
    : '';
  return (
    <details className={`api-endpoint${open ? ' is-open' : ''}`} open={open}>
      <summary id={'api-doc-' + endpoint.key} onClick={event => { event.preventDefault(); onOpen(open ? '' : endpoint.key); }}>
        <span className={'api-method api-method-' + endpoint.method.toLowerCase()}>{endpoint.method}</span>
        <span className="api-endpoint-name">
          <strong>{t('apiDoc_' + endpoint.key)}</strong>
          <code>{'/api/v1/' + endpoint.path}</code>
        </span>
        {permSummary ? <span className="api-endpoint-perm">{permSummary}</span> : null}
        <ChevronDown className="api-endpoint-chevron" size={17} aria-hidden="true" />
      </summary>
      {open ? (
        <div className="api-endpoint-content">
          <div className="api-endpoint-overview">
            <div className="api-endpoint-overview-text">
              <p className="api-help">{t('apiAbout_' + endpoint.key)}</p>
              {permSummary ? (
                <p className="api-grant-hint">
                  <strong>{t('apiRequiredAccess')}</strong> {permSummary}
                </p>
              ) : null}
            </div>
            <CopyValue value={base + endpoint.path} label={t('apiCopyEndpoint')} t={t} />
          </div>

          {endpoint.fields?.length ? (
            <div className="api-param-card">
              <div className="api-param-card-head">
                <h4>{t('apiParameters')}</h4>
                <span className="settings-count-pill">{endpoint.fields.length}</span>
              </div>
              <div className="monitor-table-wrap">
                <table className="monitor-data-table api-param-table">
                  <thead>
                    <tr>
                      <th scope="col">{t('name')}</th>
                      <th scope="col">{t('apiParamLocation')}</th>
                      <th scope="col" className="monitor-col-center">{t('apiRequired')}</th>
                      <th scope="col">{t('apiFieldDescription')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {endpoint.fields.map(([field, location, required, help, choices]) => {
                      const isConditional = (required && field.includes('.'))
                        || (!required && ((field === 'version' && endpoint.group === 'shares') || (field === 'Idempotency-Key' && endpoint.key === 'shareFile')));
                      const tone = isConditional ? 'warn' : required ? 'danger' : '';
                      const labelKey = isConditional ? 'apiConditional' : required ? 'apiRequired' : 'apiOptional';
                      return (
                        <tr key={field}>
                          <td data-label={t('name')}><code className="api-param-name">{field}</code></td>
                          <td data-label={t('apiParamLocation')}><span className="api-chip-tag is-subtle">{t('apiIn_' + location)}</span></td>
                          <td data-label={t('apiRequired')} className="monitor-col-center">
                            <StatusBadge tone={tone}>{t(labelKey)}</StatusBadge>
                          </td>
                          <td data-label={t('apiFieldDescription')}>
                            <span>{t(help)}</span>
                            {choices.length > 0 ? <small className="api-param-choices">{choices.join(' · ')}</small> : null}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            </div>
          ) : null}

          <ApiBuilder endpoint={endpoint} base={base} root={root} choice={choice} t={t} />
        </div>
      ) : null}
    </details>
  );
}
