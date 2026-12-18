import { useEffect, useRef, useState } from 'react';
import { Activity, BookOpen, ExternalLink, KeyRound, Plus, RefreshCw, Terminal } from 'lucide-react';
import { post, reason, request } from './api';
import { apiBaseURL, appPermissions, validApplicationID, type AppPermission } from './api-center-model';
import { ApiCalls } from './ApiCalls';
import { ApiGettingStarted, ApiReference, CopyValue, type ApiRoot } from './ApiGuide';
import { apiCenterMessages } from './api-center-messages';
import { Empty, ErrorMessage, Modal } from './components';
import { translator, type Language, type Translate } from './i18n';
import './api-center.css';

import type { Choice } from './api-flow';
import { ApiMountPolicy } from './ApiMountPolicy';
import { normalizeRegistry, grantIssue, grantOptions, reviewDraft, rights, rootTitle, type Registry, type Application, type Change } from './api-scope';
interface Draft extends Application { existing: boolean }
type Section = 'start' | 'reference' | 'apps' | 'calls';

const sections = [
  { id: 'start', label: 'apiQuickStart', Icon: Terminal },
  { id: 'reference', label: 'apiReference', Icon: BookOpen },
  { id: 'apps', label: 'apiApplications', Icon: KeyRound },
  { id: 'calls', label: 'apiCalls', Icon: Activity },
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
  const labels = new Map(registry?.roots.map(root => [root.id, rootTitle(root)]));
  const disabled = loading || busy;

  return <section className="api-card">
    <div className="api-applications-header">
      <div><h2>{t('apiApplications')}</h2><p className="api-help">{t('apiAccessHelp')}</p></div>
      <div className="api-actions">
        <button className="button" type="button" disabled={disabled} onClick={onRefresh}><RefreshCw size={16} aria-hidden="true" />{t('refresh')}</button>
        <button className="primary" type="button" disabled={disabled || (!registry?.roots.length && !registry?.account_management_enabled)} onClick={onAdd}><Plus size={16} aria-hidden="true" />{t('apiAdd')}</button>
      </div>
    </div>
    {registry && !registry.roots.length && !registry.account_management_enabled ? <p className="api-inline-note">{t('apiNoRoots')}</p> : null}
    {registry ? <details className="api-mount-list">
      <summary>{t('apiReadonlyMounts')} · {registry.roots.length}</summary>
      <p className="api-help">{t('apiScopeHelp')}</p>
      {registry.roots.map(root => <div key={root.id} className="api-scope-row">
        <span>{rootTitle(root)}<small>{t(root.available === false ? (root.mounted ? 'apiMountInactive' : 'apiUnavailableRoot') : root.read_only ? 'apiReadOnly' : 'apiReadyRoot')}</small></span>
        <CopyValue value={root.id} label={t('apiCopyId')} t={t} />
      </div>)}
      {registry.browse_only?.map(root => <div key={root.id} className="api-scope-row">
        <span>{rootTitle(root)}</span><span className="api-app-state">{t('apiBrowseOnly')}</span>
      </div>)}
    </details> : null}
    {loading && !registry ? <Empty loading>{t('loading')}</Empty> : null}
    {registry && !registry.applications.length ? <div className="api-empty"><p>{t('apiNoApplications')}</p></div> : null}
    {registry?.applications.length ? <>
      <label className="api-application-search">{t('apiSearchApps')}<input type="search" value={search} onChange={event => setSearch(event.target.value)} /></label>
      {apps.length ? <ul className="api-application-list">
        {apps.map(app => {
          const accountOps = app.account_operations?.length ? app.account_operations : (registry.account_operations?.[app.id] ?? []);
          const hasFileGrants = !!(app.grants?.length || app.show_mounts || app.mount_policy?.permissions.length || app.mount_policy?.overrides.length);
          const accountOnly = accountOps.length > 0 && !hasFileGrants;
          return <li key={app.id}>
            <div className="api-app-summary">
              <div><h3>{app.label}</h3><code>{app.id}</code></div>
              <div className="api-actions">
                {accountOnly && <span className="api-app-state">{t('apiAccountOnly')}</span>}
                <span className={'api-app-state' + (app.enabled ? ' api-app-enabled' : '')}>{t(app.enabled ? 'apiEnabled' : 'apiDisabled')}</span>
              </div>
            </div>
            {app.show_mounts && <p className="api-help">{t('apiShowMounts')}</p>}
            {app.mount_policy && !accountOnly && <dl className="api-app-grants">
              <div><dt>{t('apiGlobalRights')}</dt><dd>{app.mount_policy.permissions.length ?
                app.mount_policy.permissions.map(right => <span key={right}>{t('apiPermission_' + right)}</span>) :
                <span>{t('apiNoDefault')}</span>}</dd></div>
              {app.mount_policy.overrides.map(g => <div key={g.root_id}>
                <dt>{t('apiException')} · {labels.get(g.root_id) ?? g.root_id}</dt>
                <dd>{g.permissions.length ? g.permissions.map(item => <span key={item}>{t('apiPermission_' + item)}</span>) :
                  <span>{t('apiBlocked')}</span>}</dd>
              </div>)}
            </dl>}
            {app.grants?.length ? <dl className="api-app-grants">
              {app.grants.map(grant => <div key={grant.root_id}>
                <dt>{labels.get(grant.root_id) ?? grant.root_id}</dt>
                <dd>{grant.permissions.map(permission => <span key={permission}>{appPermissions.some(item => item === permission)
                  ? t('apiPermission_' + permission) : permission}</span>)}</dd>
                <GrantNote issue={grantIssue(registry.roots.find(r => r.id === grant.root_id), grant.permissions)} t={t} />
              </div>)}
            </dl> : null}
            <p className="api-help">{t(app.account_operations?.length ? 'apiAccountOpsTitle' : 'apiAccountOps')} · {accountOps.length ? accountOps.map(op => t('apiAccountOp_' + op)).join(', ') : '—'}</p>
            {app.managed ? <div className="api-actions">
              <button type="button" className="button" disabled={disabled} onClick={() => onEdit(app)}>{t('apiEditAccess')}</button>
              <button type="button" className="text-button" disabled={disabled} onClick={() => onRotate(app)}>{t('apiRotate')}</button>
            </div> : <p className="api-help">{t('apiConfigured')} · {t('apiAdminSource')}</p>}
          </li>;
        })}
      </ul> : <p className="api-empty">{t('noMatch')}</p>}
    </> : null}
  </section>;
}

function GrantNote({ issue, t }: { issue: string; t: Translate }) {
  return issue ? <p role="status" className="api-result api-result-error">{t(issue)}</p> : null;
}

export function ApiCenter({ language }: { language: Language }) {
  const t = translator(language, apiCenterMessages[language]);
  const base = apiBaseURL(window.location.href);
  const [section, setSection] = useState<Section>('start');
  const [selection, setSelection] = useState<Choice>();
  const [registry, setRegistry] = useState<Registry>();
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [saveError, setSaveError] = useState('');
  const [generation, setGeneration] = useState(0);
  const [picker, setPicker] = useState('');
  const [draft, setDraft] = useState<Draft>();
  const original = useRef<Application>();
  const [changes, setChanges] = useState<Change[]>([]);
  const [rotateId, setRotateId] = useState('');
  const [issued, setIssued] = useState<{ value: string; label: string }>();
  const [notice, setNotice] = useState('');
  const [busy, setBusy] = useState(false);
  const mutation = useRef<AbortController>();
  const roots = registry?.roots ?? [];
  const rotation = registry?.applications.find(app => app.id === rotateId && app.managed);
  const duplicate = !!draft && !draft.existing && !!registry?.applications.some(app => app.id === draft.id);
  const labelValid = !!draft && draft.label.trim().length > 0 && new TextEncoder().encode(draft.label.trim()).length <= 256 && !/[\u0000\r\n]/.test(draft.label);
  const invalid = draft?.grants?.some(g => !!grantIssue(roots.find(r => r.id === g.root_id), g.permissions));
  const missing = draft?.grants?.filter(g => !roots.some(r => r.id === g.root_id)) ?? [];
  const mounted = roots.filter(root => root.mounted);
  const standalone = roots.filter(root => !root.mounted);
  const disabling = draft?.existing && !draft.enabled && JSON.stringify(draft.grants) === JSON.stringify(original.current?.grants);
  const draftValid = (!invalid || disabling) && !!draft && validApplicationID(draft.id) && !duplicate && labelValid && (!!draft.grants?.length || !!draft.show_mounts || !!draft.mount_policy?.permissions.length || !!draft.mount_policy?.overrides.some(g => g.permissions.length) || !!draft.account_operations?.length || draft.existing);

  useEffect(() => {
    const controller = new AbortController();
    request<Registry>('admin/applications', { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) { setRegistry(normalizeRegistry(value)); setLoadError(''); } })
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
    setPicker('');
    original.current = app;
    setChanges([]);
    setDraft(app ? { ...app, grants: app.grants ?? [], account_operations: app.account_operations ?? [], existing: true } :
      { id: '', label: '', enabled: true, show_mounts: false, mount_policy: { permissions: [], overrides: [] }, managed: true, grants: [], account_operations: [], existing: false });
  }

  function toggle(root: string, permission: string) {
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

  function toggleAccountOp(operation: string) {
    setDraft(previous => {
      if (!previous) return previous;
      const current = previous.account_operations ?? [];
      const nextSet = new Set(current);
      if (nextSet.has(operation)) nextSet.delete(operation); else nextSet.add(operation);
      const ordered = (registry?.allowed_account_operations ?? []).filter(item => nextSet.has(item));
      for (const item of nextSet) { if (!ordered.includes(item)) ordered.push(item); }
      return { ...previous, account_operations: ordered };
    });
  }

  async function save(app: Application, existing: boolean, rotate = false) {
    if (!registry || loading || mutation.current || changes.length) return;
    const controller = new AbortController();
    mutation.current = controller;
    setBusy(true);
    setSaveError('');
    try {
      const { id, enabled, grants, show_mounts = false } = app;
      const account_operations = app.account_operations ?? [];
      const hasMountPolicy = !!(app.mount_policy && (app.mount_policy.permissions.length || app.mount_policy.overrides.length));
      const mount_policy = !hasMountPolicy && account_operations.length > 0 && !grants?.length && !show_mounts ? undefined : app.mount_policy;
      const label = app.label.trim();
      const result = await post<{ revision: string; key?: string }>('admin/applications',
        { revision: registry.revision, id, label, enabled, grants, mount_policy, show_mounts, account_operations, rotate, existing }, controller.signal);
      if (controller.signal.aborted) return;
      const next: Application = { id, label, enabled, grants, mount_policy, show_mounts, account_operations, managed: true };
      const nextAccountOps = { ...(registry.account_operations ?? {}) };
      if (account_operations.length) nextAccountOps[id] = account_operations; else delete nextAccountOps[id];
      setRegistry({ ...registry, revision: result.revision, account_operations: nextAccountOps, applications: existing ?
        registry.applications.map(current => current.id === id ? next : current) : [...registry.applications, next] });
      setDraft(undefined);
      setRotateId('');
      if (result.key) setIssued({ value: result.key, label: label + ' · ' + id + ' · ' + base });
      else setNotice('apiApplicationSaved');
    } catch (failure) {
      if (!controller.signal.aborted) {
        const code = reason(failure);
        setSaveError(code === 'precondition_failed' ? 'apiRegistryChanged' : code === 'conflict' ? 'apiDuplicateId' : ['network_error', 'storage_failure', 'timeout'].includes(code) ? 'apiOutcome' : code);
      }
    } finally {
      if (mutation.current === controller) {
        mutation.current = undefined;
        setBusy(false);
      }
    }
  }

  function closeEditor() {
    setChanges([]);
    setDraft(undefined);
    setRotateId('');
    setSaveError('');
  }

  const formError = saveError || loadError;
  const refreshAfterConflict = ['apiRegistryChanged', 'apiOutcome'].includes(saveError) || !!loadError;
  const saveBlocked = busy || loading || refreshAfterConflict || saveError === 'apiStale' || changes.length > 0;
  async function refreshEditor() {
    if (mutation.current) return;
    const controller = new AbortController();
    mutation.current = controller;
    setBusy(true);
    try {
      const fresh = normalizeRegistry(await request<Registry>('admin/applications', { signal: controller.signal }));
      if (controller.signal.aborted) return;
      setRegistry(fresh);
      setLoadError('');
      if (rotateId || saveError === 'apiOutcome') {
        if (saveError === 'apiOutcome') setNotice('apiOutcome');
        closeEditor();
        return;
      }
      if (draft?.existing && original.current) {
        const remote = fresh.applications.find(app => app.id === draft.id);
        const review = reviewDraft(original.current, draft, remote);
        if (!review || fresh.instance_id !== registry?.instance_id) { setSaveError('apiStale'); return; }
        original.current = remote;
        setDraft({ ...review.merged, existing: true });
        setChanges(review.changes);
      }
      setSaveError('');
    } catch (error) {
      if (!controller.signal.aborted) setLoadError(reason(error));
    } finally {
      if (mutation.current === controller) { mutation.current = undefined; setBusy(false); }
    }
  }

  return <section className="api-center" aria-label={t('apiCenter')}>
    <div className="api-intro">
      <div><p>{t('apiIntro')}</p>
        <div className="api-base"><span>{t('apiBase')}</span><code>{base}</code></div>
        <small className="api-help">{registry && `v${registry.version} · ${registry.build} · `}{t('apiBaseHint')}</small></div>
      <div className="api-actions">
        <CopyValue value={base} label={t('apiCopyBase')} t={t} />
        <a className="button" href={base + 'openapi.json'} target="_blank" rel="noopener noreferrer">OpenAPI JSON <ExternalLink size={15} aria-hidden="true" /></a>
      </div>
    </div>
    <nav className="api-section-nav" aria-label={t('apiSectionNav')}>
      {sections.map(({ id, label, Icon }) => <button type="button" aria-current={section === id ? 'page' : undefined} key={id}
        onClick={() => { if (id !== section) { setSelection(undefined); setSection(id); } }}><Icon size={17} aria-hidden="true" />{t(label)}</button>)}
    </nav>
    {loading && section !== 'apps' && section !== 'calls' && <p role="status" className="api-help">{t('loading')}</p>}
    {loadError ? <div className="api-actions"><ErrorMessage code={loadError} t={t} />
      <button className="button" onClick={refresh} type="button" disabled={loading}>{t('retry')}</button></div> : null}
    {section === 'start' ? <ApiGettingStarted base={base} roots={roots} onApplications={() => setSection('apps')} onReference={value => { setSelection(value); setSection('reference'); }} t={t} /> : null}
    {section === 'reference' ? <ApiReference base={base} selection={selection} roots={roots} t={t} /> : null}
    {section === 'apps' ? <>
      {notice ? <p className={notice === 'apiOutcome' ? 'api-result api-result-error' : 'api-inline-note api-success'} role="status">{t(notice)}</p> : null}
      <ApplicationList registry={registry} loading={loading} busy={busy || !!loadError} onRefresh={refresh} onAdd={() => edit()}
        onEdit={edit} onRotate={app => { setSaveError(''); setNotice(''); setRotateId(app.id); }} t={t} />
    </> : null}
    {section === 'calls' ? <ApiCalls applications={registry?.applications ?? []} t={t} language={language} /> : null}
    {draft ? <Modal title={t(draft.existing ? 'apiEditAccess' : 'apiAdd')} busy={busy} t={t} onClose={closeEditor}>
      <form className="api-editor" onSubmit={event => { event.preventDefault(); if (draftValid && !saveBlocked) void save(draft, draft.existing); }}>
        {changes.map(change => <div key={change.field} className="api-result">
          <strong>{change.field === 'label' ? t('settingsLabel') : change.field === 'enabled' ? t('apiEnableApplication') : change.field === 'show_mounts' ? t('apiShowMounts') : change.field === 'mount_policy' ? t('apiGlobalRights') : change.field === 'account_operations' ? t('apiAccountOpsTitle') : change.field}</strong>
          <p>{t('apiPrevious')} · {change.before || '—'}</p>
          <div className="api-actions">
            <button className="button" type="button" onClick={() => setChanges(changes.filter(c => c !== change))}>{t('apiUseServer')} · {change.remote || '—'}</button>
            <button className="text-button" type="button" onClick={() => {
              setDraft({ ...change.chooseLocal(draft), existing: true });
              setChanges(changes.filter(c => c !== change));
            }}>{t('apiUseMine')} · {change.local || '—'}</button>
          </div>
        </div>)}
        <fieldset disabled={saveBlocked} className="api-editor-content">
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
          {(mounted.length > 0 || !!draft.mount_policy?.overrides.length || !!draft.mount_policy?.permissions.length) && draft.mount_policy && <>
          <ApiMountPolicy roots={mounted} policy={draft.mount_policy} t={t}
            onChange={mount_policy => setDraft({ ...draft, mount_policy })} />
          <label className="api-check"><input type="checkbox" checked={!!draft.show_mounts}
            onChange={event => setDraft({ ...draft, show_mounts: event.target.checked })} />{t('apiShowMounts')}</label>
          <p className="api-help">{t('apiMountInfo')}</p>
          </>}
          {(standalone.length > 0 || missing.length > 0) && <>
          <label className="api-application-search">{t('apiStandalone')}
            <select value={picker} onChange={event => setPicker(event.target.value)}>
              <option value="">{t('apiAllRoots')}</option>
              {standalone.map(root => <option key={root.id} value={root.id}>{rootTitle(root)}</option>)}
            </select>
          </label>
          {picker && <p className="api-help">{t('apiRetainGrants')} · {draft.grants?.map(grant => { const item = roots.find(r => r.id === grant.root_id); return item ? rootTitle(item) : grant.root_id; }).join(', ') || '—'}</p>}
          {missing.map(grant => <div key={grant.root_id} className="api-result api-result-error">
            {grant.root_id} · {t('apiUnavailableRoot')}
            <button type="button" className="text-button" onClick={() => setDraft({ ...draft, grants: draft.grants?.filter(g => g !== grant) ?? [] })}>{t('apiRemoveGrant')}</button>
          </div>)}
          <div className="api-editor-roots">
            {standalone.filter(root => !picker || picker === root.id).map(root => <fieldset key={root.id}>
              <legend>{rootTitle(root)}</legend>
              <CopyValue value={root.id} label={t('apiCopyId')} t={t} />
              <small className="api-help">{t(root.available === false ? (root.mounted ? 'apiMountInactive' : 'apiUnavailableRoot') : rights(draft, root.id).length ? 'apiGranted' : 'apiReadyRoot')} {root.available !== false && root.read_only && t('apiReadOnly')}</small>
              <div className="api-permissions">{[...new Set([...grantOptions(root), ...rights(draft, root.id)])].map(permission => {
                const checked = draft.grants?.some(grant => grant.root_id === root.id && grant.permissions.includes(permission)) ?? false;
                const blocked = !grantOptions(root).includes(permission as AppPermission) || root.available === false || (permission === 'video_share' && !root.sharing_enabled) ||
                  (root.read_only && ['upload', 'copy', 'delete'].includes(permission));
                return <label key={permission} className="api-check"><input type="checkbox" checked={checked} disabled={!!blocked && !checked}
                  onChange={() => toggle(root.id, permission)} />{appPermissions.includes(permission as AppPermission) ? t('apiPermission_' + permission) : permission}</label>;
              })}</div>
              {rights(draft, root.id).length > 0 && <GrantNote issue={grantIssue(root, rights(draft, root.id))} t={t} />}
              {!root.mounted && !root.sharing_enabled && <p className="api-help">{t('apiSharingOff')}</p>}
            </fieldset>)}
          </div>
          </>}
          {(registry?.account_management_enabled || !!draft.account_operations?.length) && <fieldset className="api-editor-account-ops">
            <legend>{t('apiAccountOpsTitle')}</legend>
            <p className="api-help">{t('apiAccountOpsHint')}</p>
            <div className="api-permissions">{[...new Set([...(registry?.allowed_account_operations ?? []), ...(draft.account_operations ?? [])])].map(op => {
              const checked = draft.account_operations?.includes(op) ?? false;
              const allowed = (registry?.allowed_account_operations ?? []).includes(op);
              return <label key={op} className="api-check"><input type="checkbox" checked={checked} disabled={!allowed && !checked}
                onChange={() => toggleAccountOp(op)} />{t('apiAccountOp_' + op)}</label>;
            })}</div>
          </fieldset>}
        </fieldset>
        {invalid && !disabling && picker && <GrantNote issue="apiFixGrants" t={t} />}
        {formError ? <ErrorMessage code={formError} t={t} /> : null}
        {refreshAfterConflict ? <button className="button" type="button" disabled={loading} onClick={refreshEditor}>{t('refresh')}</button> : null}
        <div className="modal-actions">
          <button type="button" className="button" disabled={busy} onClick={closeEditor}>{t('cancel')}</button>
          <button className="primary" type="submit" disabled={!draftValid || saveBlocked}>{t(busy ? 'busy' : draft.existing ? 'apiSaveApplication' : 'apiCreateKey')}</button>
        </div>
      </form>
    </Modal> : null}
    {rotateId ? <Modal title={t('apiRotate')} busy={busy} t={t} onClose={closeEditor}>
      {rotation ? <><p className="api-target-name">{rotation.label} · {rotation.id}</p><p className="api-help">{base} {rotation.mount_policy && ' · ' + t('apiGlobalRights') + ' · ' + rotation.mount_policy.permissions.length} {rotation.grants?.map(g => g.root_id).join(', ')}</p><p className="modal-description">{t('apiRotateHint')}</p></> :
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
