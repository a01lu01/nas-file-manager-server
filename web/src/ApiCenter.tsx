import { useEffect, useRef, useState } from 'react';
import { Activity, BookOpen, ChevronDown, ExternalLink, FolderOpen, KeyRound, Pencil, Plus, RefreshCw, ShieldCheck, Terminal } from 'lucide-react';
import { CardHeading, ListSearch, OptionSwitch, StatusBadge } from './admin-ui';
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
import { normalizeRegistry, grantIssue, grantOptions, togglePermission, reviewDraft, rights, rootTitle, type Registry, type Application, type Change } from './api-scope';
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
  const [statusFilter, setStatusFilter] = useState<'all' | 'enabled' | 'disabled'>('all');
  const phrase = search.trim().toLowerCase();
  const totalApps = registry?.applications.length ?? 0;
  const apps = (registry?.applications ?? []).filter(app => {
    const matchQuery = !phrase || (app.label + ' ' + app.id).toLowerCase().includes(phrase);
    const matchState = statusFilter === 'all' || (statusFilter === 'enabled' ? app.enabled : !app.enabled);
    return matchQuery && matchState;
  });
  const labels = new Map(registry?.roots.map(root => [root.id, rootTitle(root)]));
  const disabled = loading || busy;

  return (
    <section className="settings-card api-apps-card">
      <CardHeading icon={KeyRound} title={t('apiApplications')} count={totalApps} description={t('apiAccessHelp')}>
        <div className="api-actions">
          <button className="button" type="button" disabled={disabled} onClick={onRefresh}>
            <RefreshCw size={15} className={loading ? 'spin' : undefined} aria-hidden="true" />
            {t('refresh')}
          </button>
          <button className="primary" type="button" disabled={disabled || !registry} onClick={onAdd}>
            <Plus size={15} aria-hidden="true" />
            {t('apiAdd')}
          </button>
        </div>
      </CardHeading>

      <div className="settings-card-body api-apps-body">
        {registry && !registry.roots.length && !registry.account_management_enabled ? (
          <p className="api-inline-note">{t('apiNoRoots')}</p>
        ) : null}

        {registry ? (
          <details className="api-fold-card">
            <summary>
              <ChevronDown size={15} aria-hidden="true" />
              <span>{t('apiReadonlyMounts')}</span>
              <span className="settings-count-pill">{registry.roots.length}</span>
            </summary>
            <div className="api-fold-body">
              <p className="api-help">{t('apiScopeHelp')}</p>
              <div className="api-ext-list">
                {registry.roots.map(root => (
                  <div key={root.id} className="api-scope-row">
                    <span>
                      <strong>{rootTitle(root)}</strong>
                      <small>{t(root.available === false ? (root.mounted ? 'apiMountInactive' : 'apiUnavailableRoot') : root.read_only ? 'apiReadOnly' : 'apiReadyRoot')}</small>
                    </span>
                    <CopyValue value={root.id} label={t('apiCopyId')} t={t} />
                  </div>
                ))}
                {registry.browse_only?.map(root => (
                  <div key={root.id} className="api-scope-row">
                    <span><strong>{rootTitle(root)}</strong></span>
                    <StatusBadge>{t('apiBrowseOnly')}</StatusBadge>
                  </div>
                ))}
              </div>
            </div>
          </details>
        ) : null}

        {loading && !registry ? <Empty loading>{t('loading')}</Empty> : null}
        {registry && !registry.applications.length ? <Empty>{t('apiNoApplications')}</Empty> : null}

        {registry?.applications.length ? (
          <>
            <div className="api-apps-toolbar">
              <ListSearch label={t('apiSearchApps')} value={search} change={setSearch} />
              <div className="api-segment-bar" role="group">
                {(['all', 'enabled', 'disabled'] as const).map(value => (
                  <button
                    key={value}
                    type="button"
                    className={statusFilter === value ? 'is-active' : undefined}
                    aria-pressed={statusFilter === value}
                    onClick={() => setStatusFilter(value)}
                  >
                    {t(value === 'all' ? 'recordAll' : value === 'enabled' ? 'apiEnabled' : 'apiDisabled')}
                  </button>
                ))}
              </div>
            </div>

            {apps.length ? (
              <ul className="api-application-list">
                {apps.map(app => {
                  const accountOps = app.account_operations?.length ? app.account_operations : (registry.account_operations?.[app.id] ?? []);
                  const hasFileGrants = !!(app.grants?.length || app.show_mounts || app.mount_policy?.permissions.length || app.mount_policy?.overrides.length);
                  const hasStatusRead = Boolean(app.nas_status_read);
                  const accountOnly = accountOps.length > 0 && !hasFileGrants && !hasStatusRead;
                  const statusOnly = hasStatusRead && !hasFileGrants && !accountOps.length;
                  return (
                    <li key={app.id} className={`api-app-card${app.enabled ? '' : ' is-disabled'}`}>
                      <div className="api-app-card-head">
                        <span className={`api-app-icon${accountOnly ? ' is-account' : statusOnly ? ' is-status' : ''}`} aria-hidden="true">
                          {accountOnly ? <ShieldCheck size={17} /> : statusOnly ? <Activity size={17} /> : <KeyRound size={17} />}
                        </span>
                        <div className="api-app-identity">
                          <h3>{app.label}</h3>
                          <code className="api-app-id">{app.id}</code>
                        </div>
                        <div className="api-app-badges">
                          {accountOnly ? <StatusBadge tone="active">{t('apiAccountOnly')}</StatusBadge> : null}
                          {statusOnly ? <StatusBadge tone="active">{t('apiStatusOnly')}</StatusBadge> : null}
                          <StatusBadge tone={app.enabled ? 'ok' : ''}>{t(app.enabled ? 'apiEnabled' : 'apiDisabled')}</StatusBadge>
                        </div>
                      </div>

                      <div className="api-app-card-body">
                        {app.show_mounts ? (
                          <div className="api-app-meta-line">
                            <FolderOpen size={13} aria-hidden="true" />
                            <span>{t('apiShowMounts')}</span>
                          </div>
                        ) : null}

                        {app.mount_policy && !accountOnly ? (
                          <div className="api-app-section-box">
                            <span className="api-app-section-label">{t('apiGlobalRights')}</span>
                            <div className="api-chip-row">
                              {app.mount_policy.permissions.length ? (
                                app.mount_policy.permissions.map(right => (
                                  <span key={right} className="api-chip-tag">{t('apiPermission_' + right)}</span>
                                ))
                              ) : (
                                <span className="api-chip-tag is-subtle">{t('apiNoDefault')}</span>
                              )}
                            </div>
                            {app.mount_policy.overrides.map(g => (
                              <div key={g.root_id} className="api-app-override">
                                <span className="api-app-section-label">{t('apiException')} · {labels.get(g.root_id) ?? g.root_id}</span>
                                <div className="api-chip-row">
                                  {g.permissions.length ? (
                                    g.permissions.map(item => <span key={item} className="api-chip-tag is-subtle">{t('apiPermission_' + item)}</span>)
                                  ) : (
                                    <StatusBadge tone="warn">{t('apiBlocked')}</StatusBadge>
                                  )}
                                </div>
                              </div>
                            ))}
                          </div>
                        ) : null}

                        {app.grants?.length ? (
                          <div className="api-app-section-box">
                            {app.grants.map(grant => (
                              <div key={grant.root_id} className="api-app-override">
                                <span className="api-app-section-label">{labels.get(grant.root_id) ?? grant.root_id}</span>
                                <div className="api-chip-row">
                                  {grant.permissions.map(permission => (
                                    <span key={permission} className="api-chip-tag">
                                      {appPermissions.some(item => item === permission) ? t('apiPermission_' + permission) : permission}
                                    </span>
                                  ))}
                                </div>
                                <GrantNote issue={grantIssue(registry.roots.find(r => r.id === grant.root_id), grant.permissions)} t={t} />
                              </div>
                            ))}
                          </div>
                        ) : null}

                        {hasStatusRead ? (
                          <div className="api-app-section-box">
                            <span className="api-app-section-label">
                              <Activity size={13} aria-hidden="true" />
                              {t('apiNasStatusSectionTitle')}
                            </span>
                            <div className="api-chip-row">
                              <span className="api-chip-tag is-brand">{t('apiNasStatusRead')}</span>
                            </div>
                          </div>
                        ) : null}

                        {accountOps.length ? (
                          <div className="api-app-section-box">
                            <span className="api-app-section-label">
                              <ShieldCheck size={13} aria-hidden="true" />
                              {t(app.account_operations?.length ? 'apiAccountOpsTitle' : 'apiAccountOps')}
                            </span>
                            <div className="api-chip-row">
                              {accountOps.map(op => (
                                <span key={op} className="api-chip-tag is-brand">{t('apiAccountOp_' + op)}</span>
                              ))}
                            </div>
                          </div>
                        ) : null}
                      </div>

                      <footer className="api-app-card-foot">
                        {app.managed ? (
                          <div className="api-actions">
                            <button type="button" className="button api-card-btn" disabled={disabled} onClick={() => onEdit(app)}>
                              <Pencil size={13} aria-hidden="true" />
                              {t('apiEditAccess')}
                            </button>
                            <button type="button" className="button api-card-btn" disabled={disabled} onClick={() => onRotate(app)}>
                              <KeyRound size={13} aria-hidden="true" />
                              {t('apiRotate')}
                            </button>
                          </div>
                        ) : (
                          <StatusBadge>{t('apiConfigured')} · {t('apiAdminSource')}</StatusBadge>
                        )}
                      </footer>
                    </li>
                  );
                })}
              </ul>
            ) : (
              <div className="api-empty">
                <p>{t('noMatch')}</p>
                <button type="button" className="button" onClick={() => { setSearch(''); setStatusFilter('all'); }}>
                  {t('apiClearFilters')}
                </button>
              </div>
            )}
          </>
        ) : null}
      </div>
    </section>
  );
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
  const draftValid = (!invalid || disabling) && !!draft && validApplicationID(draft.id) && !duplicate && labelValid && (!!draft.grants?.length || !!draft.show_mounts || !!draft.mount_policy?.permissions.length || !!draft.mount_policy?.overrides.some(g => g.permissions.length) || !!draft.account_operations?.length || !!draft.nas_status_read || draft.existing);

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
    setDraft(app ? { ...app, grants: app.grants ?? [], account_operations: app.account_operations ?? [], nas_status_read: Boolean(app.nas_status_read), existing: true } :
      { id: '', label: '', enabled: true, show_mounts: false, mount_policy: { permissions: [], overrides: [] }, managed: true, grants: [], account_operations: [], nas_status_read: false, existing: false });
  }

  function toggle(root: string, permission: string) {
    setDraft(previous => {
      if (!previous) return previous;
      const grants = previous.grants ?? [];
      const current = grants.find(grant => grant.root_id === root)?.permissions ?? [];
      const permissions = appPermissions.includes(permission as AppPermission)
        ? [...togglePermission(current, permission as AppPermission), ...current.filter(value => !appPermissions.includes(value as AppPermission))]
        : current.filter(value => value !== permission);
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
      const nas_status_read = Boolean(app.nas_status_read);
      const account_operations = app.account_operations ?? [];
      const hasMountPolicy = !!(app.mount_policy && (app.mount_policy.permissions.length || app.mount_policy.overrides.length));
      const mount_policy = !hasMountPolicy && (account_operations.length > 0 || nas_status_read) && !grants?.length && !show_mounts ? undefined : app.mount_policy;
      const label = app.label.trim();
      const result = await post<{ revision: string; key?: string }>('admin/applications',
        { revision: registry.revision, id, label, enabled, grants, mount_policy, show_mounts, account_operations, nas_status_read, rotate, existing }, controller.signal);
      if (controller.signal.aborted) return;
      const next: Application = { id, label, enabled, grants, mount_policy, show_mounts, account_operations, nas_status_read, managed: true };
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
          <strong>{change.field === 'label' ? t('settingsLabel') : change.field === 'enabled' ? t('apiEnableApplication') : change.field === 'show_mounts' ? t('apiShowMounts') : change.field === 'nas_status_read' ? t('apiNasStatusRead') : change.field === 'mount_policy' ? t('apiGlobalRights') : change.field === 'account_operations' ? t('apiAccountOpsTitle') : change.field}</strong>
          <p>{t('apiPrevious')} · {change.before || '—'}</p>
          <div className="api-actions">
            <button className="button" type="button" onClick={() => setChanges(changes.filter(c => c !== change))}>{t('apiUseServer')} · {change.remote || '—'}</button>
            <button className="text-button" type="button" onClick={() => {
              setDraft({ ...change.chooseLocal(draft), existing: true });
              setChanges(changes.filter(c => c !== change));
            }}>{t('apiUseMine')} · {change.local || '—'}</button>
          </div>
        </div>)}
        <div className="api-editor-body">
          <fieldset disabled={saveBlocked} className="api-editor-content">
            <section className="api-panel-section">
              <header className="api-panel-section-head">
                <h4>{t('apiEditorBasic')}</h4>
              </header>
              <div className="settings-grid-two">
                <label className="settings-field">
                  <span>{t('apiAppId')}</span>
                  <input
                    required
                    maxLength={64}
                    readOnly={draft.existing}
                    value={draft.id}
                    placeholder="office-tool"
                    onChange={event => setDraft({ ...draft, id: event.target.value })}
                    aria-describedby="api-id-help"
                    aria-invalid={duplicate || (draft.id !== '' && !validApplicationID(draft.id))}
                  />
                  <small id="api-id-help" className="api-field-help">{t(duplicate ? 'apiDuplicateId' : 'apiIdHint')}</small>
                </label>
                <label className="settings-field">
                  <span>{t('settingsLabel')}</span>
                  <input
                    required
                    maxLength={256}
                    value={draft.label}
                    placeholder={t('apiDisplayExample')}
                    onChange={event => setDraft({ ...draft, label: event.target.value })}
                    aria-invalid={draft.label !== '' && !labelValid}
                  />
                  {draft.label !== '' && !labelValid ? <small className="api-field-help is-error">{t('apiLabelLimit')}</small> : null}
                </label>
              </div>
              <div className="api-editor-switch-row">
                <OptionSwitch
                  label={t('apiEnableApplication')}
                  checked={draft.enabled}
                  disabled={saveBlocked}
                  change={enabled => setDraft({ ...draft, enabled })}
                />
              </div>
            </section>

            {(mounted.length > 0 || !!draft.mount_policy?.overrides.length || !!draft.mount_policy?.permissions.length) && draft.mount_policy && (
              <ApiMountPolicy
                roots={mounted}
                policy={draft.mount_policy}
                t={t}
                onChange={mount_policy => setDraft({ ...draft, mount_policy })}
                extraFooter={
                  <div className="api-editor-switch-row">
                    <OptionSwitch
                      label={t('apiShowMounts')}
                      checked={!!draft.show_mounts}
                      disabled={saveBlocked}
                      change={show_mounts => setDraft({ ...draft, show_mounts })}
                    />
                    <p className="api-help">{t('apiMountInfo')}</p>
                  </div>
                }
              />
            )}

            {(standalone.length > 0 || missing.length > 0) && (
              <section className="api-panel-section">
                <header className="api-panel-section-head">
                  <h4>{t('apiStandalone')}</h4>
                </header>
                <label className="settings-field">
                  <select aria-label={t('apiStandalone')} value={picker} onChange={event => setPicker(event.target.value)}>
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
                  {standalone.filter(root => !picker || picker === root.id).map(root => (
                    <div key={root.id} className="api-policy-rule-card">
                      <header className="api-panel-section-head">
                        <h5>{rootTitle(root)}</h5>
                        <CopyValue value={root.id} label={t('apiCopyId')} t={t} />
                      </header>
                      <small className="api-help">{t(root.available === false ? (root.mounted ? 'apiMountInactive' : 'apiUnavailableRoot') : rights(draft, root.id).length ? 'apiGranted' : 'apiReadyRoot')} {root.available !== false && root.read_only && t('apiReadOnly')}</small>
                      <div className="api-chip-grid">
                        {[...new Set([...grantOptions(root), ...rights(draft, root.id)])].map(permission => {
                          const checked = draft.grants?.some(grant => grant.root_id === root.id && grant.permissions.includes(permission)) ?? false;
                          const blocked = !grantOptions(root).includes(permission as AppPermission) || root.available === false || (['video_share', 'training_read', 'training_progress'].includes(permission) && !root.sharing_enabled) ||
                            (root.read_only && ['upload', 'copy', 'delete'].includes(permission));
                          return (
                            <label key={permission} className={`settings-check-chip api-chip${checked ? ' is-selected' : ''}`}>
                              <input type="checkbox" checked={checked} disabled={!!blocked && !checked}
                                onChange={() => toggle(root.id, permission)} />
                              <span>{appPermissions.includes(permission as AppPermission) ? t('apiPermission_' + permission) : permission}</span>
                            </label>
                          );
                        })}
                      </div>
                      {rights(draft, root.id).length > 0 && <GrantNote issue={grantIssue(root, rights(draft, root.id))} t={t} />}
                      {!root.mounted && !root.sharing_enabled && <p className="api-help">{t('apiSharingOff')}</p>}
                    </div>
                  ))}
                </div>
              </section>
            )}

            <section className="api-panel-section">
              <header className="api-panel-section-head">
                <div className="api-panel-section-title">
                  <Activity size={15} aria-hidden="true" />
                  <h4>{t('apiNasStatusSectionTitle')}</h4>
                </div>
              </header>
              <p className="api-help">{t('apiNasStatusHint')}</p>
              <OptionSwitch
                label={t('apiNasStatusRead')}
                checked={Boolean(draft.nas_status_read)}
                disabled={saveBlocked}
                change={nas_status_read => setDraft({ ...draft, nas_status_read })}
              />
            </section>

            {(registry?.account_management_enabled || !!draft.account_operations?.length) && (() => {
              const allOps = [...new Set([...(registry?.allowed_account_operations ?? []), ...(draft.account_operations ?? [])])];
              const allowedOps = registry?.allowed_account_operations ?? [];
              const allSelected = allowedOps.length > 0 && allowedOps.every(op => draft.account_operations?.includes(op));
              return (
                <section className="api-panel-section">
                  <header className="api-panel-section-head">
                    <div className="api-panel-section-title">
                      <ShieldCheck size={15} aria-hidden="true" />
                      <h4>{t('apiAccountOpsTitle')}</h4>
                      <span className="settings-count-pill">{draft.account_operations?.length ?? 0} / {allOps.length}</span>
                    </div>
                    {allowedOps.length > 1 ? (
                      <button
                        type="button"
                        className="text-button"
                        disabled={saveBlocked}
                        onClick={() => setDraft({
                          ...draft,
                          account_operations: allSelected ? [] : [...allowedOps],
                        })}
                      >
                        {t(allSelected ? 'apiClearAllOps' : 'apiSelectAllOps')}
                      </button>
                    ) : null}
                  </header>
                  <p className="api-help">{t('apiAccountOpsHint')}</p>
                  <div className="api-chip-grid">
                    {allOps.map(op => {
                      const checked = draft.account_operations?.includes(op) ?? false;
                      const allowed = allowedOps.includes(op);
                      return (
                        <label key={op} className={`settings-check-chip api-chip${checked ? ' is-selected' : ''}`}>
                          <input type="checkbox" checked={checked} disabled={!allowed && !checked}
                            onChange={() => toggleAccountOp(op)} />
                          <span>{t('apiAccountOp_' + op)}</span>
                        </label>
                      );
                    })}
                  </div>
                </section>
              );
            })()}
          </fieldset>
          {invalid && !disabling && picker && <GrantNote issue="apiFixGrants" t={t} />}
          {formError ? <ErrorMessage code={formError} t={t} /> : null}
          {refreshAfterConflict ? <button className="button" type="button" disabled={loading} onClick={refreshEditor}>{t('refresh')}</button> : null}
        </div>
        <div className="modal-actions api-editor-footer">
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
    {issued ? (
      <Modal title={t('apiKeyReady')} t={t} onClose={() => setIssued(undefined)}>
        <div className="api-key-dialog">
          <div className="mc-secret-banner">
            <KeyRound size={16} aria-hidden="true" />
            <span>{t('apiKeyOnce')} {t('apiStepStoreHint')}</span>
          </div>
          <p className="api-target-name">{issued.label}</p>
          <div className="mc-secret-box is-primary">
            <div className="mc-secret-head">
              <span>{t('apiKeyLabel')}</span>
              <CopyValue value={issued.value} label={t('apiCopyKey')} t={t} />
            </div>
            <input readOnly aria-label={t('apiKeyLabel')} value={issued.value} spellCheck={false} autoComplete="off" onFocus={event => event.currentTarget.select()} />
          </div>
          <div className="modal-actions mc-node-form-footer">
            <button className="primary" type="button" onClick={() => setIssued(undefined)}>{t('apiKeySaved')}</button>
          </div>
        </div>
      </Modal>
    ) : null}
  </section>;
}
