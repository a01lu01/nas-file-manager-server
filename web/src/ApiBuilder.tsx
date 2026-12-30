import { useState } from 'react';
import { ChevronDown } from 'lucide-react';
import { StatusBadge } from './admin-ui';
import type { Translate } from './i18n';
import { apiEndpoints, curlExample, javaScriptExample, type ApiEndpoint } from './api-center-model';
import { capability, filledRequest, initialOptions, kinds, validPath, type Choice, type Options } from './api-flow';
import { rootTitle } from './api-scope';
import { CopyValue } from './ApiCopy';

const flowStages = {
  apiCalendar: [
    { key: 'apiStageLocate', ids: ['roots', 'files', 'directories'] },
    { key: 'apiStageUpload', ids: ['registerUpload', 'uploadChunk', 'getUpload', 'completeUpload', 'stat'] },
    { key: 'apiStageShare', ids: ['shareOptions', 'shareFile', 'revokeShare'] },
  ],
  apiJobFlow: [
    { key: 'apiStageJobLocate', ids: ['files', 'stat'] },
    { key: 'apiStageJobSubmit', ids: ['copyJob', 'moveJob', 'deleteJob'] },
    { key: 'apiStageJobTrack', ids: ['job', 'cancelJob'] },
  ],
  apiAccountFlow: [
    { key: 'apiStageAccPolicy', ids: ['nasPolicy', 'nasGroups'] },
    { key: 'apiStageAccOpen', ids: ['nasOpen', 'nasOpenResult'] },
    { key: 'apiStageAccBatch', ids: ['nasBatchPreview', 'nasBatchCreate', 'nasBatches', 'nasBatchGet', 'nasBatchRetry', 'nasBatchCancel'] },
    { key: 'apiStageAccManage', ids: ['nasList', 'nasGet', 'nasSetGroup', 'nasState'] },
    { key: 'apiStageAccAcl', ids: ['nasPermissions', 'nasSetPermission', 'nasAcl', 'nasSetAcl'] },
  ],
} as const;

const endpointMetaMap = new Map(apiEndpoints.map(ep => [ep.key, ep]));

export function GuideSteps({ t, select }: { t: Translate; select: (id: string) => void }) {
  const [flow, setFlow] = useState<keyof typeof flowStages>('apiCalendar');
  const stages = flowStages[flow];
  let stepNo = 0;
  return <details className="api-fold-card">
    <summary>
      <ChevronDown size={16} aria-hidden="true" />
      <span>{t('apiFlows')}</span>
    </summary>
    <div className="api-fold-body">
      <div className="api-segment-bar" role="group" aria-label={t('apiFlows')}>
        {(Object.keys(flowStages) as (keyof typeof flowStages)[]).map(id => (
          <button
            className={flow === id ? 'is-active' : undefined}
            key={id}
            type="button"
            aria-pressed={flow === id}
            onClick={() => setFlow(id)}
          >
            {t(id)}
          </button>
        ))}
      </div>
      <p className="api-fold-desc">{t(flow + 'Help')}</p>
      <div className="api-stage-list">
        {stages.map((stage, stageIdx) => (
          <section key={stage.key} className="api-stage-card">
            <header className="api-stage-head">
              <span className="api-stage-index">{String(stageIdx + 1).padStart(2, '0')}</span>
              <h4>{t(stage.key)}</h4>
              <span className="settings-count-pill">{stage.ids.length}</span>
            </header>
            <ol className="api-workflow">
              {stage.ids.map(id => {
                stepNo += 1;
                const meta = endpointMetaMap.get(id);
                return (
                  <li key={id} className="api-workflow-step">
                    <span className="api-workflow-num" aria-hidden="true">{stepNo}</span>
                    <div className="api-workflow-body">
                      <div className="api-workflow-title">
                        <button type="button" className="text-button" onClick={() => select(id)}>
                          {t('apiDoc_' + id)}
                        </button>
                        {meta ? (
                          <code className="api-workflow-route">
                            <span className={`api-method-inline is-${meta.method.toLowerCase()}`}>{meta.method}</span>
                            {'/api/v1/' + meta.path}
                          </code>
                        ) : null}
                      </div>
                      <p className="api-workflow-desc">{t(hint(id) || 'apiAbout_' + id)}</p>
                    </div>
                  </li>
                );
              })}
            </ol>
          </section>
        ))}
      </div>
    </div>
  </details>;
}

const extraHelp: Record<string, string> = {
  registerUpload: 'apiSizeHelp', directories: 'apiDestination', getUpload: 'apiUploadSource', uploadChunk: 'apiChunkHelp',
  completeUpload: 'apiFinishHelp', listShares: 'apiShareListHelp', shareFile: 'apiRuleCheck', shareAccess: 'apiAccessChange',
  copyJob: 'apiTaskHelp', deleteJob: 'apiTaskHelp', job: 'apiJobSource', moveJob: 'apiMove', nasList: 'apiAccountsPage',
  nasOpenResult: 'apiOpeningHelp', nasPolicy: 'apiAccountFields', nasPermissions: 'apiPermissionRevision', nasSetPermission: 'apiPermissionRevision',
  nasSetAcl: 'apiAclSource', nasGet: 'apiAccountIdentity', nasSetGroup: 'apiAccountIdentity', nasStatus: 'apiNasStatusHelp',
};
function hint(id: string) { return extraHelp[id]; }

export function focusFor(selection?: Choice) {
  if (selection?.prepareFolder) return 'directories';
  if (selection?.permissions) return 'nasSetPermission';
  if (selection?.batch) return 'nasBatchGet';
  if (selection?.endpoint === 'nas/status') return 'nasStatus';
  if (selection?.endpoint === 'nas/groups') return 'nasGroups';
  if (selection?.account) return 'nasGet';
  if (selection?.acl) return 'nasSetAcl';
  if (selection?.policy) return 'nasPolicy';
  if (selection?.share) return 'shareAccess';
  if (selection?.upload) return 'getUpload';
  if (selection?.job) return 'job';
  if (selection?.endpoint === 'uploads') return 'registerUpload';
  if (selection?.entry?.directory && selection.root?.capabilities?.includes('uploads.http')) return 'registerUpload';
  if (selection?.entry) {
    const caps = selection.root?.capabilities ?? [];
    return caps.includes('shares.create') ? 'shareFile' : caps.includes('files.stat') ? 'stat' :
      caps.includes('jobs.copy') ? 'copyJob' : 'files';
  }
  return 'capabilities';
}

function Fields({ id, choice, options: o, change, t }: {
  id: string; choice: Choice; options: Options; change: (value: Options) => void; t: Translate;
}) {
  const set = (patch: Partial<Options>) => change({ ...o, ...patch });
  const options = (values: string[]) => values.map(v => <option key={v}>{v}</option>);
  const modes = <label>{id === 'shareAccess' ? 'mode' : 'access_mode'}<select value={o.mode} onChange={e => set({ mode: e.target.value })}>
    {options(['anonymous', 'registered', 'account'])}</select></label>;
  const selectAction = (values: string[]) => <label>{t('apiAction')}<select value={o.permission} onChange={e => set({ permission: e.target.value, confirmed: false })}>
    <option value="">{t('apiChoose')}</option>{options(values)}</select></label>;
  if (id === 'shareAccess') return <div className="api-control-row">{modes}</div>;
  if (id === 'shareFile' || id === 'shareOptions') return <>
    <div className="api-control-row">
      <label>kind<select value={o.kind} onChange={e => set({ kind: e.target.value })}>{options(kinds)}</select></label>
      {id === 'shareFile' && <label>{t('apiLinkRules')}<select value={o.reuse ? 'reuse' : 'new'} onChange={e => set({ reuse: e.target.value === 'reuse' })}>
        <option value="new">{t('apiNewLink')}</option><option value="reuse">{t('apiReuse')}</option>
      </select></label>}
      {id === 'shareFile' && !o.reuse && <>{modes}
        <label>{t('apiExpiry')}<input type="datetime-local" value={o.expires} onChange={e => set({ expires: e.target.value })} />
          {Number.isFinite(Date.parse(o.expires)) && <small>expires_ms · {Date.parse(o.expires)}</small>}</label>
      </>}
    </div>
    {id === 'shareFile' && !o.reuse && <label className="api-check"><input type="checkbox" checked={o.download}
      onChange={e => set({ download: e.target.checked })} />allow_download</label>}
  </>;
  if (['copyJob', 'moveJob', 'registerUpload', 'directories', 'nasProfile'].includes(id)) {
    const parts = o.target.split('/');
    const name = parts.pop();
    return <>
      <div className="api-control-row">
        <label>{id === 'nasProfile' ? 'description' : t('apiRelative')}<input value={o.target} onChange={e => set({ target: e.target.value })} /></label>
        {id === 'registerUpload' && <label>size_bytes<input inputMode="numeric" value={o.size} onChange={e => set({ size: e.target.value })} /></label>}
      </div>
      {id !== 'nasProfile' && validPath(o.target) && choice.root && <p className="api-inline-note">
        {rootTitle(choice.root)} → {parts.join('/') || '.'} → <strong>{name}</strong>
      </p>}
    </>;
  }
  if (id === 'nasSetPermission') return <div className="api-control-row">
    <label>{choice.permissions?.share} · entry<select value={o.entry} onChange={e => set({ entry: e.target.value, permission: '' })}>
      <option value="">{t('apiChoose')}</option>{choice.permissions?.entries?.map((v,i) =>
        <option value={i} key={i}>{v.type} · {v.name} · {v.permission}</option>)}</select></label>
    {selectAction(['ro', 'rw', 'na'])}
  </div>;
  if (['nasSetAcl', 'nasSetGroup', 'nasState'].includes(id)) return <>
    <div className="api-control-row">
      {id !== 'nasState' && <label>group<select value={o.entry} onChange={e => set({ entry: e.target.value, confirmed: false })}>
        <option value="">{t('apiChoose')}</option>{options(choice.policy?.groups ?? [])}</select></label>}
      {selectAction(id === 'nasSetAcl' ? ['read','modify','deny','remove'] : ['true','false'])}
    </div>
    {id === 'nasSetAcl' && <label className="api-check"><input type="checkbox" checked={o.recursive}
      onChange={e => set({ recursive: e.target.checked, confirmed: false })} />recursive</label>}
    {o.recursive && <label className="api-check"><input type="checkbox" checked={o.confirmed}
      onChange={e => set({ confirmed: e.target.checked })} />{t('apiAclConfirm')}</label>}
  </>;
  return null;
}

export function ApiBuilder({ endpoint, base, root, choice, t }: {
  endpoint: ApiEndpoint; base: string; root: string; choice?: Choice; t: Translate;
}) {
  const id = endpoint.key;
  const [options, setOptions] = useState(() => {
    const defaults = initialOptions(choice ?? {});
    if (['registerUpload', 'directories'].includes(id) && choice?.entry?.directory) defaults.target = choice.path + '/';
    if (id === 'nasProfile' || (id === 'registerUpload' && choice?.prepareFolder)) defaults.target = '';
    if (choice?.endpoint === 'uploads' && id === 'directories') defaults.target = choice.path?.split('/').slice(0, -1).join('/') ?? '';

    return defaults;
  });
  const [language, setLanguage] = useState('curl');
  const [showTemplate, setShowTemplate] = useState(!choice);
  const [intent, setIntent] = useState('');
  const filled = choice ? filledRequest(endpoint, choice, options) : 'apiTemplateOnly';
  const useFilled = !showTemplate && typeof filled !== 'string';
  const request = useFilled ? filled : undefined;
  const example = (!showTemplate && !useFilled) ? '' : (language === 'curl' ? curlExample : javaScriptExample)(base, endpoint, showTemplate && choice ? 'example-root' : root, request);
  const taskKey = endpoint.idempotency || !!request?.body?.rules || (showTemplate && id === 'shareFile');
  const cap = capability(endpoint);
  return <>
    {id === 'shareFile' && <p className="api-help">{t('apiExamplesKinds')} · <code>MP4 → video · JPG → image · XLSX → office · ZIP → file</code></p>}
    {id.startsWith('revoke') && id !== 'revokeShare' && <p className="api-inline-note">{t('apiLegacyRevoke')}</p>}
    <p className="api-help">{t(id === 'moveJob' ? 'apiMove' : 'apiCaller')} {endpoint.access && ' · ' + endpoint.access}
      {cap && <> · <code>{cap}</code></>}</p>
    {hint(id) && id !== 'moveJob' && <p className="api-help">{t(hint(id))}</p>}
      {choice && (
        <div className="api-segment-bar" role="group">
          <button type="button" className={!showTemplate ? 'is-active' : undefined} aria-pressed={!showTemplate} onClick={() => { setIntent(''); setShowTemplate(false); }}>{t('apiVerified')}</button>
          <button type="button" className={showTemplate ? 'is-active' : undefined} aria-pressed={showTemplate} onClick={() => { setIntent(''); setShowTemplate(true); }}>{t('apiMock')}</button>
        </div>
      )}
      {choice && !showTemplate && <Fields id={id} choice={choice} options={options} change={o => { setOptions(o); setIntent(''); }} t={t} />}
      {choice && !showTemplate && typeof filled === 'string' && <p className="api-inline-note">{t(filled)}</p>}
      {(showTemplate || useFilled) && (
        <div className="api-code-grid">
          <section className="api-code-panel">
            <header className="api-code-panel-head">
              <h4>{t('apiRequestSample')} · {t(useFilled ? 'apiVerified' : 'apiMock')}</h4>
              <div className="api-code-panel-tools">
                <select aria-label={t('apiExampleLanguage')} value={language} onChange={event => setLanguage(event.target.value)}>
                  <option value="curl">cURL</option><option value="js">Node.js</option>
                </select>
                <CopyValue key={example} value={example} label={t(useFilled ? 'apiCopyFilled' : 'apiCopyTemplate')} t={t} />
              </div>
            </header>
            <pre tabIndex={0} aria-label={t('apiRequestSample')}><code>{example}</code></pre>
            {taskKey ? (
              <div className="api-code-panel-foot">
                <p className="api-help">{t('apiIdempotencyExample')}</p>
                {id !== 'nasOpenResult' ? (
                  <div className="api-actions">
                    <button type="button" className="text-button" onClick={() => setIntent(Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, '0')).join(''))}>{t('apiIntent')}</button>
                    {intent ? <><code>{intent}</code><CopyValue label="NFM_IDEMPOTENCY_KEY" value={intent} t={t} /></> : null}
                  </div>
                ) : null}
              </div>
            ) : null}
          </section>
          <section className="api-code-panel">
            <header className="api-code-panel-head">
              <h4>{t('apiResponseSample')} · {t('apiMock')}</h4>
              <StatusBadge tone={/^[45]/.test(endpoint.status) ? 'danger' : 'ok'}>{endpoint.status}</StatusBadge>
            </header>
            {endpoint.response ? (
              <pre tabIndex={0} aria-label={t('apiResponseSample')}><code>{JSON.stringify(endpoint.response, null, 2)}</code></pre>
            ) : (
              <p className="api-code-empty">{t('apiBinaryResponse')}</p>
            )}
          </section>
        </div>
      )}
  </>;
}
