import { useEffect, useRef, useState } from 'react';
import { BookOpen, ExternalLink, KeyRound, Plus, RefreshCw, Terminal } from 'lucide-react';
import { post, reason, request } from './api';
import { apiBaseURL, appPermissions, validApplicationID, type AppPermission } from './api-center-model';
import { ApiGettingStarted, ApiReference, CopyValue, type ApiRoot } from './ApiGuide';
import { apiCenterMessages } from './api-center-messages';
import { Empty, ErrorMessage, Modal } from './components';
import { translator, type Language, type Translate } from './i18n';
import './api-center.css';

interface Grant { root_id: string; permissions: string[] }
interface Application { id: string; label: string; enabled: boolean; managed: boolean; grants: Grant[] | null }
interface Registry { applications: Application[]; roots: ApiRoot[]; revision: string }
interface Draft extends Application { existing: boolean }
type Section = 'start' | 'reference' | 'apps';

const sections = [
  { id: 'start', label: 'apiQuickStart', Icon: Terminal },
  { id: 'reference', label: 'apiReference', Icon: BookOpen },
  { id: 'apps', label: 'apiApplications', Icon: KeyRound },
] as const;

function ApplicationList({ registry, loading, busy, onAdd, onEdit, onRotate, onRefresh, t }: {
  registry?: Registry;
  loading: boolean;
  busy: boolean;
  onAdd: () => void;
  onEdit: (app: Application) => void;
  onRotate: (app: Application) => void;
  onRefresh: () => void;
  t: Translate;
}) {
  const [search, setSearch] = useState('');
  const phrase = search.trim().toLowerCase();
  const apps = (registry?.applications ?? []).filter(app => (app.label + ' ' + app.id).toLowerCase().includes(phrase));
  const labels = new Map(registry?.roots.map(root => [root.id, root.label || root.id]));
  const disabled = loading || busy;

  return <section className="api-card">
    <div className="api-applications-header">
      <div><h2>{t('apiApplications')}</h2><p className="api-help">{t('apiApplicationsHint')}</p></div>
      <div className="api-actions">
        <button className="button" type="button" disabled={disabled} onClick={onRefresh}><RefreshCw size={16} aria-hidden="true" />{t('refresh')}</button>
        <button className="primary" type="button" disabled={disabled || !registry?.roots.length} onClick={onAdd}><Plus size={16} aria-hidden="true" />{t('apiAdd')}</button>
      </div>
    </div>
    {registry && !registry.roots.length ? <p className="api-inline-note">{t('apiNoRoots')}</p> : null}
    {loading && !registry ? <Empty loading>{t('loading')}</Empty> : null}
    {registry && !registry.applications.length ? <div className="api-empty"><p>{t('apiNoApplications')}</p></div> : null}
    {registry?.applications.length ? <>
      <label className="api-application-search">{t('apiSearchApps')}<input type="search" value={search} onChange={event => setSearch(event.target.value)} /></label>
      {apps.length ? <ul className="api-application-list">
        {apps.map(app => <li key={app.id}>
          <div className="api-app-summary">
            <div><h3>{app.label}</h3><code>{app.id}</code></div>
            <span className={'api-app-state' + (app.enabled ? ' api-app-enabled' : '')}>{t(app.enabled ? 'apiEnabled' : 'apiDisabled')}</span>
          </div>
          {app.grants?.length ? <dl className="api-app-grants">
            {app.grants.map(grant => <div key={grant.root_id}>
              <dt>{labels.get(grant.root_id) ?? grant.root_id}</dt>
              <dd>{grant.permissions.map(permission => <span key={permission}>{appPermissions.some(item => item === permission)
                ? t('apiPermission_' + permission) : permission}</span>)}</dd>
            </div>)}
          </dl> : null}
          {app.managed ? <div className="api-actions">
            <button type="button" className="button" disabled={disabled} onClick={() => onEdit(app)}>{t('apiEditAccess')}</button>
            <button type="button" className="text-button" disabled={disabled} onClick={() => onRotate(app)}>{t('apiRotate')}</button>
          </div> : <p className="api-help">{t('apiConfigured')} · {t('apiConfiguredHint')}</p>}
        </li>)}
      </ul> : <p className="api-empty">{t('noMatch')}</p>}
    </> : null}
  </section>;
}

export function ApiCenter({ language }: { language: Language }) {
  const t = translator(language, apiCenterMessages[language]);
  const base = apiBaseURL(window.location.href);
  const [section, setSection] = useState<Section>('start');
  const [registry, setRegistry] = useState<Registry>();
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [saveError, setSaveError] = useState('');
  const [generation, setGeneration] = useState(0);
  const [draft, setDraft] = useState<Draft>();
  const [rotateId, setRotateId] = useState('');
  const [issued, setIssued] = useState<{ value: string; label: string }>();
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const mutation = useRef<AbortController>();
  const roots = registry?.roots ?? [];
  const rotation = registry?.applications.find(app => app.id === rotateId && app.managed);
  const duplicate = !!draft && !draft.existing && !!registry?.applications.some(app => app.id === draft.id);
  const labelValid = !!draft && draft.label.trim().length > 0 && new TextEncoder().encode(draft.label.trim()).length <= 256 && !/[\u0000\r\n]/.test(draft.label);
  const draftValid = !!draft && validApplicationID(draft.id) && !duplicate && labelValid && !!draft.grants?.length;

  useEffect(() => {
    const controller = new AbortController();
    request<Registry>('admin/applications', { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) { setRegistry(value); setLoadError(''); } })
      .catch(failure => { if (!controller.signal.aborted) setLoadError(reason(failure)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [generation]);

  useEffect(() => () => {
    const current = mutation.current;
    mutation.current = undefined;
    current?.abort();
  }, []);

  function refresh() {
    setLoading(true);
    setLoadError('');
    setGeneration(value => value + 1);
  }

  function edit(app?: Application) {
    setSaveError('');
    setNotice('');
    setDraft(app ? { ...app, grants: app.grants ?? [], existing: true } :
      { id: '', label: '', enabled: true, managed: true, grants: [], existing: false });
  }

  function toggle(root: string, permission: AppPermission) {
    setDraft(previous => {
      if (!previous) return previous;
      const grants = previous.grants ?? [];
      const current = grants.find(grant => grant.root_id === root)?.permissions ?? [];
      const permissions = current.includes(permission) ? current.filter(value => value !== permission) : [...current, permission];
      const updated = grants.filter(grant => grant.root_id !== root);
      if (permissions.length) updated.push({ root_id: root, permissions });
      return { ...previous, grants: updated };
    });
  }

  async function save(app: Application, existing: boolean, rotate = false) {
    if (!registry || loading || mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    setBusy(true);
    setSaveError('');
    try {
      const { id, enabled, grants } = app;
      const label = app.label.trim();
      const result = await post<{ revision: string; key?: string }>('admin/applications',
        { revision: registry.revision, id, label, enabled, grants, rotate, existing }, controller.signal);
      if (controller.signal.aborted) return;
      const next = { id, label, enabled, grants, managed: true };
      setRegistry({ ...registry, revision: result.revision, applications: existing ?
        registry.applications.map(current => current.id === id ? next : current) : [...registry.applications, next] });
      setDraft(undefined);
      setRotateId('');
      if (result.key) setIssued({ value: result.key, label });
      else setNotice('apiApplicationSaved');
    } catch (failure) {
      if (!controller.signal.aborted) {
        const code = reason(failure);
        setSaveError(code === 'precondition_failed' ? 'apiRegistryChanged' : code === 'conflict' ? 'apiDuplicateId' : code);
      }
    } finally {
      if (mutation.current === controller) {
        mutation.current = undefined;
        setBusy(false);
      }
    }
  }

  function closeEditor() {
    setDraft(undefined);
    setRotateId('');
    setSaveError('');
  }

  const formError = saveError || loadError;
  const saveBlocked = busy || loading || !!loadError || saveError === 'apiRegistryChanged';
  const refreshAfterConflict = formError === 'apiRegistryChanged' || !!loadError;
  function refreshEditor() {
    setSaveError('');
    refresh();
  }

  return <section className="api-center" aria-label={t('apiCenter')}>
    <div className="api-intro">
      <div><p>{t('apiIntro')}</p>
        <div className="api-base"><span>{t('apiBase')}</span><code>{base.slice(0, -1)}</code></div></div>
      <div className="api-actions">
        <CopyValue value={base.slice(0, -1)} label={t('apiCopyBase')} t={t} />
        <a className="button" href={base + 'openapi.json'} target="_blank" rel="noopener noreferrer">OpenAPI JSON <ExternalLink size={15} aria-hidden="true" /></a>
      </div>
    </div>
    <nav className="api-section-nav" aria-label={t('apiSectionNav')}>
      {sections.map(({ id, label, Icon }) => <button type="button" aria-current={section === id ? 'page' : undefined} key={id}
        onClick={() => setSection(id)}><Icon size={17} aria-hidden="true" />{t(label)}</button>)}
    </nav>
    {section === 'start' ? <ApiGettingStarted base={base} roots={roots} onApplications={() => setSection('apps')} onReference={() => setSection('reference')} t={t} /> : null}
    {section === 'reference' ? <ApiReference base={base} roots={roots} t={t} /> : null}
    {section === 'apps' ? <>
      {loadError ? <ErrorMessage code={loadError} t={t} /> : null}
      {notice ? <p className="api-inline-note api-success" role="status">{t(notice)}</p> : null}
      <ApplicationList registry={registry} loading={loading} busy={busy || !!loadError} onRefresh={refresh} onAdd={() => edit()}
        onEdit={edit} onRotate={app => { setSaveError(''); setNotice(''); setRotateId(app.id); }} t={t} />
      {loadError ? <button className="button" onClick={refresh} type="button">{t('retry')}</button> : null}
    </> : null}
    {draft ? <Modal title={t(draft.existing ? 'apiEditAccess' : 'apiAdd')} busy={busy} t={t} onClose={closeEditor}>
      <form className="api-editor" onSubmit={event => { event.preventDefault(); if (draftValid && !saveBlocked) void save(draft, draft.existing); }}>
        <fieldset disabled={busy} className="api-editor-content">
          <div className="api-editor-fields">
            <label>{t('apiAppId')}<input required maxLength={64} readOnly={draft.existing} value={draft.id} placeholder="office-tool"
              onChange={event => setDraft({ ...draft, id: event.target.value })} aria-describedby="api-id-help"
              aria-invalid={duplicate || (draft.id !== '' && !validApplicationID(draft.id))} />
              <small id="api-id-help">{t(duplicate ? 'apiDuplicateId' : 'apiIdHint')}</small>
            </label>
            <label>{t('settingsLabel')}<input required maxLength={256} value={draft.label} placeholder={t('apiDisplayExample')}
              onChange={event => setDraft({ ...draft, label: event.target.value })} aria-invalid={draft.label !== '' && !labelValid} />
              {draft.label !== '' && !labelValid ? <small>{t('apiLabelLimit')}</small> : null}
            </label>
          </div>
          <label className="api-check"><input type="checkbox" checked={draft.enabled} onChange={event => setDraft({ ...draft, enabled: event.target.checked })} />{t('apiEnableApplication')}</label>
          <p className="api-help">{t('apiPermissionsHint')}</p>
          <div className="api-editor-roots">
            {roots.map(root => <fieldset key={root.id}>
              <legend>{root.label || root.id} <code>{root.id}</code></legend>
              <div className="api-permissions">{appPermissions.map(permission => {
                const checked = draft.grants?.some(grant => grant.root_id === root.id && grant.permissions.includes(permission)) ?? false;
                if (permission === 'video_share' && !root.sharing_enabled && !checked) return null;
                return <label key={permission} className="api-check"><input type="checkbox" checked={checked}
                  onChange={() => toggle(root.id, permission)} />{t('apiPermission_' + permission)}</label>;
              })}</div>
              {root.sharing_enabled ? <p className="api-help">{t('apiShareGrantHint')}</p> : null}
            </fieldset>)}
          </div>
        </fieldset>
        {formError ? <ErrorMessage code={formError} t={t} /> : null}
        {refreshAfterConflict ? <button className="button" type="button" disabled={loading} onClick={refreshEditor}>{t('refresh')}</button> : null}
        <div className="modal-actions">
          <button type="button" className="button" disabled={busy} onClick={closeEditor}>{t('cancel')}</button>
          <button className="primary" type="submit" disabled={!draftValid || saveBlocked}>{t(busy ? 'busy' : draft.existing ? 'apiSaveApplication' : 'apiCreateKey')}</button>
        </div>
      </form>
    </Modal> : null}
    {rotateId ? <Modal title={t('apiRotate')} busy={busy} t={t} onClose={closeEditor}>
      {rotation ? <><p className="api-target-name">{rotation.label}</p><p className="modal-description">{t('apiRotateHint')}</p></> :
        <p className="modal-description">{t('apiRotationUnavailable')}</p>}
      {formError ? <ErrorMessage code={formError} t={t} /> : null}
      {refreshAfterConflict ? <button className="button" type="button" disabled={loading} onClick={refreshEditor}>{t('refresh')}</button> : null}
      <div className="modal-actions">
        <button className="button" type="button" disabled={busy} onClick={closeEditor}>{t('cancel')}</button>
        <button className="primary" type="button" disabled={saveBlocked || !rotation}
          onClick={() => { if (rotation) void save(rotation, true, true); }}>{t(busy ? 'busy' : 'apiConfirmRotate')}</button>
      </div>
    </Modal> : null}
    {issued ? <Modal title={t('apiKeyReady')} t={t} onClose={() => setIssued(undefined)}>
      <div className="api-key-dialog">
        <p className="api-target-name">{issued.label}</p>
        <p className="modal-description">{t('apiKeyOnce')} {t('apiStepStoreHint')}</p>
        <label className="field">{t('apiKeyLabel')}<input readOnly value={issued.value} spellCheck={false} autoComplete="off" onFocus={event => event.currentTarget.select()} /></label>
        <CopyValue value={issued.value} label={t('apiCopyKey')} t={t} />
        <div className="modal-actions"><button className="primary" type="button" onClick={() => setIssued(undefined)}>{t('apiKeySaved')}</button></div>
      </div>
    </Modal> : null}
  </section>;
}
