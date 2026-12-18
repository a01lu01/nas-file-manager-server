import { useState } from 'react';
import type { Translate } from './i18n';
import { curlExample, javaScriptExample, type ApiEndpoint } from './api-center-model';
import { capability, filledRequest, initialOptions, kinds, validPath, type Choice, type Options } from './api-flow';
import { rootTitle } from './api-scope';
import { CopyValue } from './ApiCopy';

const steps = {
  apiCalendar: ['roots', 'files', 'directories', 'registerUpload', 'uploadChunk', 'getUpload', 'completeUpload', 'stat', 'shareOptions', 'shareFile', 'revokeShare'],
  apiJobFlow: ['files', 'stat', 'copyJob', 'moveJob', 'deleteJob', 'job', 'cancelJob'],
  apiAccountFlow: ['nasPolicy', 'nasGroups', 'nasOpen', 'nasOpenResult', 'nasBatchPreview', 'nasBatchCreate', 'nasBatches', 'nasBatchGet', 'nasBatchRetry', 'nasBatchCancel', 'nasList', 'nasGet', 'nasSetGroup', 'nasState', 'nasPermissions', 'nasSetPermission', 'nasAcl', 'nasSetAcl'],
};
export function GuideSteps({ t, select }: { t: Translate; select: (id: string) => void }) {
  const [flow, setFlow] = useState<keyof typeof steps>('apiCalendar');
  return <details className="api-mount-list">
    <summary>{t('apiFlows')}</summary>
    <div className="api-actions api-crumbs">{(Object.keys(steps) as (keyof typeof steps)[]).map(id =>
      <button className={flow === id ? 'primary' : 'button'} key={id} type="button" onClick={() => setFlow(id)}>{t(id)}</button>)}</div>
    <p className="api-help">{t(flow + 'Help')}</p>
    <ol className="api-workflow">{steps[flow].map(id => <li key={id}>
      <button type="button" className="text-button" onClick={() => select(id)}>{t('apiDoc_' + id)}</button>
      <small>{t(hint(id) || 'apiAbout_' + id)}</small>
    </li>)}</ol>
  </details>;
}

const extraHelp: Record<string, string> = {
  registerUpload: 'apiSizeHelp', directories: 'apiDestination', getUpload: 'apiUploadSource', uploadChunk: 'apiChunkHelp',
  completeUpload: 'apiFinishHelp', listShares: 'apiShareListHelp', shareFile: 'apiRuleCheck', shareAccess: 'apiAccessChange',
  copyJob: 'apiTaskHelp', deleteJob: 'apiTaskHelp', job: 'apiJobSource', moveJob: 'apiMove', nasList: 'apiAccountsPage',
  nasOpenResult: 'apiOpeningHelp', nasPolicy: 'apiAccountFields', nasPermissions: 'apiPermissionRevision', nasSetPermission: 'apiPermissionRevision',
  nasSetAcl: 'apiAclSource', nasGet: 'apiAccountIdentity', nasSetGroup: 'apiAccountIdentity',
};
function hint(id: string) { return extraHelp[id]; }

export function focusFor(selection?: Choice) {
  if (selection?.prepareFolder) return 'directories';
  if (selection?.permissions) return 'nasSetPermission';
  if (selection?.batch) return 'nasBatchGet';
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
      {choice && <div className="api-actions api-crumbs">
        <button type="button" className={showTemplate ? 'button' : 'primary'} onClick={() => { setIntent(''); setShowTemplate(false); }}>{t('apiVerified')}</button>
        <button type="button" className={showTemplate ? 'primary' : 'button'} onClick={() => { setIntent(''); setShowTemplate(true); }}>{t('apiMock')}</button>
      </div>}
      {choice && !showTemplate && <Fields id={id} choice={choice} options={options} change={o => { setOptions(o); setIntent(''); }} t={t} />}
      {choice && !showTemplate && typeof filled === 'string' && <p className="api-inline-note">{t(filled)}</p>}
      {(showTemplate || useFilled) && <div className="api-code-grid">
        <section><h4>{t('apiRequestSample')} · {t(useFilled ? 'apiVerified' : 'apiMock')}</h4>
          <div className="api-actions api-example-controls">
            <select aria-label={t('apiExampleLanguage')} value={language} onChange={event => setLanguage(event.target.value)}>
              <option value="curl">cURL</option><option value="js">Node.js</option>
            </select>
            <CopyValue key={example} value={example} label={t(useFilled ? 'apiCopyFilled' : 'apiCopyTemplate')} t={t} />
          </div>
          <pre tabIndex={0} aria-label={t('apiRequestSample')}><code>{example}</code></pre>
          {taskKey && <p className="api-help">{t('apiIdempotencyExample')}</p>}
          {taskKey && id !== 'nasOpenResult' && <div className="api-actions">
            <button type="button" className="text-button" onClick={() => setIntent(Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, '0')).join(''))}>{t('apiIntent')}</button>
            {intent && <><code>{intent}</code><CopyValue label="NFM_IDEMPOTENCY_KEY" value={intent} t={t} /></>}
          </div>}
        </section>
        <section><h4>{t('apiResponseSample')} · {t('apiMock')} <code>{endpoint.status}</code></h4>
          {endpoint.response ? <pre tabIndex={0} aria-label={t('apiResponseSample')}><code>{JSON.stringify(endpoint.response, null, 2)}</code></pre> :
            <p className="api-help">{t('apiBinaryResponse')}</p>}
        </section>
      </div>}
  </>;
}
