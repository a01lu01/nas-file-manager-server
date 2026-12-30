import { lazy, Suspense, useEffect, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Film,
  HardDrive,
  Images,
  RefreshCw,
  RotateCcw,
  Save,
  Server,
  Users,
  type LucideIcon,
} from 'lucide-react';
import { post, reason, request, type Volume } from './api';
import { Empty, ErrorMessage } from './components';
import type { Translate } from './i18n';
import { GalleriesSection } from './settings/GalleriesSection';
import type { PendingSizeEntry } from './settings/media-plan';
import { MediaSection } from './settings/MediaSection';
import { MonitoringVideoSection } from './settings/MonitoringVideoSection';
import { NasStatusSection } from './settings/NasStatusSection';
import { ShareAddressHero } from './settings/ShareAddressHero';
import { RestartButton } from './settings/RestartButton';
import { StorageSection } from './settings/StorageSection';
import {
  availableSections,
  buildSavePayload,
  dirtySummary,
  effectiveSettings,
  isShareAddressDirty,
  isVolumesDirty,
  validateSettings,
  type ConfigSectionId,
  type Gallery,
  type Registration,
  type SettingsResponse,
  type SettingsSectionId,
  type SettingsValues,
  type ValidationIssue,
  type Watch,
} from './settings/settings-model';

const NasAccounts = lazy(() => import('./NasAccounts'));

interface SectionMeta {
  id: SettingsSectionId;
  icon: LucideIcon;
  titleKey: string;
  descKey: string;
  immediate?: boolean;
}

const SECTION_META: Record<SettingsSectionId, SectionMeta> = {
  storage: {
    id: 'storage',
    icon: HardDrive,
    titleKey: 'settingsNavStorage',
    descKey: 'settingsNavStorageDesc',
  },
  galleries: {
    id: 'galleries',
    icon: Images,
    titleKey: 'settingsNavGalleries',
    descKey: 'settingsNavGalleriesDesc',
  },
  monitoring: {
    id: 'monitoring',
    icon: Activity,
    titleKey: 'settingsNavMonitoring',
    descKey: 'settingsNavMonitoringDesc',
  },
  media: {
    id: 'media',
    icon: Film,
    titleKey: 'settingsNavMedia',
    descKey: 'settingsNavMediaDesc',
  },
  status: {
    id: 'status',
    icon: Server,
    titleKey: 'settingsNavStatus',
    descKey: 'settingsNavStatusDesc',
    immediate: true,
  },
  accounts: {
    id: 'accounts',
    icon: Users,
    titleKey: 'settingsNavAccounts',
    descKey: 'settingsNavAccountsDesc',
    immediate: true,
  },
};

export function Settings({ t, mediaRules = false }: { t: Translate;mediaRules?:boolean }) {
  const [config, setConfig] = useState<SettingsResponse>();
  const [edited, setEdited] = useState<SettingsValues>({});
  const [activeSection, setActiveSection] = useState<SettingsSectionId>(mediaRules?'media':'storage');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const [scanningId, setScanningId] = useState('');
  const [scanFeedback, setScanFeedback] = useState<{ id: string; code: string } | null>(null);
  const [validationIssue, setValidationIssue] = useState<ValidationIssue | null>(null);
  // Drafts belong to the settings form. Changing tabs unmounts the editor.
  const [pendingSizes, setPendingSizes] = useState<Record<string, PendingSizeEntry>>({});
  const [mediaEditor, setMediaEditor] = useState({ key: 0, scope: 'global' });

  function resetMediaEditor(scope = 'global') {
    setMediaEditor(prev => ({ key: prev.key + 1, scope }));
  }

  useEffect(() => {
    const controller = new AbortController();
    request<SettingsResponse>('admin/settings', { signal: controller.signal })
      .then(result => {
        if (!controller.signal.aborted) {
          setConfig(result);
          setPendingSizes({});
          resetMediaEditor();
          setEdited({});
          setValidationIssue(null);
        }
      })
      .catch(failure => {
        if (!controller.signal.aborted) setError(reason(failure));
      });
    return () => controller.abort();
  }, [refresh]);

  useEffect(() => {
    if (!validationIssue) return;
    const frame = requestAnimationFrame(() => {
      const target = document.querySelector<HTMLElement>(`[data-field-id="${validationIssue.fieldId}"]`);
      if (target) {
        target.scrollIntoView({ behavior: 'smooth', block: 'center' });
        target.focus();
      }
    });
    return () => cancelAnimationFrame(frame);
  }, [validationIssue, activeSection]);

  const watchPanel = activeSection === 'monitoring' && !!config?.storage_policy;
  useEffect(() => {
    if (!watchPanel) return;
    const controller = new AbortController();
    let timer: number;
    let active=false;
    async function tick() {
      if(document.hidden || active || controller.signal.aborted) return;
      active=true;
      let delay=15000;
      try {
        const policy = await request<NonNullable<SettingsResponse['storage_policy']>>('admin/settings?section=watch_status',{signal:controller.signal});
        if(policy.active?.some(w=>w.media_state==='initializing'||w.media_state==='reconciling'))delay=2000;
        if(!controller.signal.aborted)setConfig(old=>old?{...old,storage_policy:policy}:old);
      } catch {
        // Preserve unsaved edits on a missed sample.
      } finally {
        active=false;
        if(!document.hidden&&!controller.signal.aborted)timer=window.setTimeout(tick,delay);
      }
    }
    function visibility(){window.clearTimeout(timer);void tick()}
    document.addEventListener('visibilitychange',visibility);
    void tick();
    return ()=>{controller.abort();window.clearTimeout(timer);document.removeEventListener('visibilitychange',visibility)};
  }, [watchPanel]);

  if (!config) {
    return error ? <ErrorMessage code={error} t={t} /> : <Empty loading>{t('loading')}</Empty>;
  }

  const sections = availableSections(config);
  const currentSection = sections.includes(activeSection) ? activeSection : sections[0];
  const currentMeta = SECTION_META[currentSection];
  const values = effectiveSettings(config, edited);
  const dirty = dirtySummary(config, edited, pendingSizes);
  const shareDirty = isShareAddressDirty(config, edited);
  const volumesDirty = isVolumesDirty(config, edited);
  const pendingRestart = config.needs_restart || !!config.mount_sync_needed;
  const restartButton = <RestartButton t={t} config={config} busy={busy} dirty={dirty.hasChanges} pending={pendingRestart} />;
  const scanDisabled = dirty.galleryEdited || config.needs_restart;
  const shareInvalid = validationIssue?.fieldId === 'share-base-url';
  const activeFieldError =
    !shareInvalid && validationIssue?.section === currentSection ? validationIssue.fieldId : undefined;

  function change(patch: SettingsValues) {
    setSaved(false);
    setValidationIssue(null);
    setEdited(previous => ({ ...previous, ...patch }));
  }

  function discardChanges() {
    setEdited({});
    setValidationIssue(null);
    setPendingSizes({});
    resetMediaEditor();
    setError('');
    setSaved(false);
  }

  async function scanGallery(id: string) {
    if (busy || !id.trim()) return;
    setBusy(true);
    setScanningId(id);
    setError('');
    setScanFeedback(null);
    try {
      const result = await post<{ state: string }>('galleries/' + encodeURIComponent(id) + '/scan', {});
      setScanFeedback({
        id,
        code: result.state === 'waiting' ? 'galleryScanWaiting' : 'galleryScanQueued',
      });
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setBusy(false);
      setScanningId('');
    }
  }

  async function save() {
    if (busy || !config) return;
    const issue = validateSettings(config, edited, pendingSizes);
    if (issue) {
      if (issue.scopeKey) resetMediaEditor(issue.scopeKey);
      if (issue.fieldId !== 'share-base-url') {
        setActiveSection(issue.section);
      }
      setValidationIssue(issue);
      return;
    }

    setBusy(true);
    setError('');
    setSaved(false);
    setValidationIssue(null);

    const payload = buildSavePayload(config, edited);
    try {
      const result = await post<{ revision: string; needs_restart: boolean }>('admin/settings', {
        revision: config.revision,
        settings: payload,
      });
      setConfig({
        ...config,
        ...result,
        settings: payload,
        volumes: payload.volumes ?? config.volumes,
        watches: payload.watches ?? config.watches,
        galleries: payload.galleries ?? config.galleries,
      });
      setEdited({});
      setPendingSizes({});
      setSaved(true);
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setBusy(false);
    }
  }

  const configSections = sections.filter((id): id is ConfigSectionId => id !== 'accounts' && id !== 'status');
  const hasStatus = sections.includes('status');
  const hasAccounts = sections.includes('accounts');
  const dirtyLabels: string[] = [];
  if (shareDirty) dirtyLabels.push(t('settingsShareAddress'));
  for (const id of dirty.sections) {
    if (id === 'storage') {
      if (volumesDirty) dirtyLabels.push(t(SECTION_META.storage.titleKey));
    } else {
      dirtyLabels.push(t(SECTION_META[id].titleKey));
    }
  }
  const dirtySectionLabels = dirtyLabels.join(' · ');

  return (
    <div className="settings-page">
      {config.share_address ? (
        <ShareAddressHero
          t={t}
          activeAddress={config.share_address.active}
          ddnsAvailable={config.share_ddns_available}
          candidateAddress={config.share_address.candidate}
          value={values.shareBaseUrl}
          busy={busy}
          invalid={shareInvalid}
          onChange={value => change({ share_base_url: value })}
          onReset={() => change({ share_base_url: '' })}
          onSubmit={() => void save()}
        />
      ) : null}

      <nav className="settings-tabs" aria-label={t('settings')}>
        <div className="settings-tabs-group" role="tablist">
          {configSections.map(id => {
            const meta = SECTION_META[id];
            const Icon = meta.icon;
            const isDirty = id === 'storage' ? volumesDirty : dirty.sections.includes(id);
            const isCurrent = currentSection === id;
            return (
              <button
                key={id}
                type="button"
                role="tab"
                aria-selected={isCurrent}
                className={`settings-tab${isCurrent ? ' active' : ''}`}
                onClick={() => setActiveSection(id)}
              >
                <Icon size={16} aria-hidden="true" />
                <span className="settings-tab-label">{t(meta.titleKey)}</span>
                {isDirty ? <span className="settings-nav-dot" aria-hidden="true" /> : null}
              </button>
            );
          })}
        </div>

        {hasStatus || hasAccounts ? (
          <div className="settings-tabs-group settings-tabs-divider" role="tablist">
            {hasStatus ? (
              <button
                type="button"
                role="tab"
                aria-selected={currentSection === 'status'}
                className={`settings-tab${currentSection === 'status' ? ' active' : ''}`}
                onClick={() => setActiveSection('status')}
              >
                <Server size={16} aria-hidden="true" />
                <span className="settings-tab-label">{t(SECTION_META.status.titleKey)}</span>
              </button>
            ) : null}
            {hasAccounts ? (
              <button
                type="button"
                role="tab"
                aria-selected={currentSection === 'accounts'}
                className={`settings-tab${currentSection === 'accounts' ? ' active' : ''}`}
                onClick={() => setActiveSection('accounts')}
              >
                <Users size={16} aria-hidden="true" />
                <span className="settings-tab-label">{t(SECTION_META.accounts.titleKey)}</span>
                <span className="settings-nav-tag">{t('settingsAppliesImmediate')}</span>
              </button>
            ) : null}
          </div>
        ) : null}
      </nav>

      {error ? (
        <div className="settings-error-bar">
          <ErrorMessage code={error} t={t} />
          <button
            type="button"
            className="button"
            disabled={busy}
            onClick={() => {
              setError('');
              setRefresh(value => value + 1);
            }}
          >
            <RefreshCw size={15} aria-hidden="true" />
            {t('refresh')}
          </button>
        </div>
      ) : null}

      {pendingRestart ? (
        <div className="settings-banner settings-banner-warning settings-restart-banner" role="status">
          <AlertTriangle size={18} aria-hidden="true" />
          <span>{t(config.needs_restart ? 'settingsRestart' : 'restartMountsPending')}</span>
          {restartButton}
        </div>
      ) : saved ? (
        <div className="settings-banner settings-banner-success" role="status">
          <CheckCircle2 size={18} aria-hidden="true" />
          <span>{t('settingsSaved')}</span>
        </div>
      ) : null}

      {validationIssue ? (
        <div className="error" role="alert">
          <AlertTriangle size={18} aria-hidden="true" />
          <span>{t(validationIssue.messageKey)}</span>
        </div>
      ) : null}

      <div className="settings-content" role="tabpanel">
        <div className="settings-section-header">
          <div>
            <h2>{t(currentMeta.titleKey)}</h2>
            <p>{t(currentMeta.descKey)}</p>
          </div>
          <div className="settings-section-actions">
            <span className={`settings-apply-badge${currentMeta.immediate ? ' is-immediate' : ''}`}>
              {t(currentMeta.immediate ? 'settingsAppliesImmediate' : 'settingsAppliesRestart')}
            </span>
            {!pendingRestart && currentSection === 'storage' && restartButton}
          </div>
        </div>

          {currentSection === 'status' ? (
            <NasStatusSection t={t} />
          ) : currentSection === 'accounts' ? (
            <Suspense fallback={<Empty loading>{t('loading')}</Empty>}>
              <NasAccounts t={t} />
            </Suspense>
          ) : (
            <form
              noValidate
              onSubmit={event => {
                event.preventDefault();
                void save();
              }}
            >
              {currentSection === 'storage' ? (
                <StorageSection
                  t={t}
                  config={config}
                  volumes={values.volumes}
                  busy={busy}
                  invalidFieldId={activeFieldError}
                  watches={values.storageWatches}
                  onWatches={storage_watches=>{change({storage_watches});setActiveSection('monitoring')}}
                  onChangeVolumes={(volumes: Volume[]) => change({ volumes })}
                />
              ) : null}

              {currentSection === 'galleries' ? (
                <GalleriesSection
                  t={t}
                  config={config}
                  galleries={values.galleries}
                  busy={busy}
                  scanDisabled={scanDisabled}
                  scanningId={scanningId}
                  scanFeedback={scanFeedback}
                  invalidFieldId={activeFieldError}
                  onChangeGalleries={(galleries: Gallery[]) => change({ galleries })}
                  onScanGallery={id => void scanGallery(id)}
                />
              ) : null}

              {currentSection === 'monitoring' ? (
                <MonitoringVideoSection
                  budgets={edited.watch_budgets??config.settings.watch_budgets} onBudget={watch_budgets=>change({watch_budgets})}
                  t={t}
                  config={config}
                  watches={values.watches}
                  volumes={values.volumes}
                  onMount={()=>setActiveSection('storage')}
                  storageWatches={values.storageWatches}
                  dirty={dirty.hasChanges}
                  onChangeStorageWatches={storage_watches => change({ storage_watches })}
                  registration={values.registration}
                  recordingSuffixes={values.recordingSuffixes}
                  onChangeSuffixes={recording_suffixes => change({ recording_suffixes })}
                  busy={busy}
                  invalidFieldId={activeFieldError}
                  onChangeWatches={(watches: Watch[]) => change({ watches })}
                  onChangeRegistration={(root: string, rule: Registration) =>
                    change({ registration: { ...edited.registration, [root]: rule } })
                  }
                />
              ) : null}

              {currentSection === 'media' ? (
                <MediaSection
                  t={t}
                  config={config}
                  dispatch={values.dispatch}
                  filters={edited.media_filters}
                  onFilters={(media_filters) => change({ media_filters })}
                  profiles={edited.media_profiles}
                  onProfile={(root,profile)=>change({media_profiles:{...edited.media_profiles,[root]:profile}})}
                  busy={busy}
                  dirty={dirty.hasChanges}
                  key={mediaEditor.key}
                  initialScopeKey={mediaEditor.scope}
                  pendingSizes={pendingSizes}
                  onPendingSizesChange={update => {
                    setSaved(false);
                    setValidationIssue(null);
                    setPendingSizes(update);
                  }}
                  onChangeDispatch={(root: string, mode: 'automatic' | 'manual') =>
                    change({ dispatch: { ...values.dispatch, [root]: mode } })
                  }
                />
              ) : null}
            </form>
          )}

          {dirty.hasChanges ? (
            <div className="settings-save-bar" role="region" aria-label={t('settingsSave')}>
              <div className="settings-save-info">
                <strong>{t('settingsUnsavedCount', { count: dirty.count })}</strong>
                {dirtySectionLabels ? <span>{dirtySectionLabels}</span> : null}
              </div>
              <div className="settings-save-actions">
                <button type="button" className="button" disabled={busy} onClick={discardChanges}>
                  <RotateCcw size={15} aria-hidden="true" />
                  {t('settingsDiscard')}
                </button>
                <button type="button" className="primary" disabled={busy} onClick={() => void save()}>
                  <Save size={16} aria-hidden="true" />
                  {t(busy ? 'busy' : 'settingsSave')}
                </button>
              </div>
            </div>
          ) : null}
      </div>
    </div>
  );
}
