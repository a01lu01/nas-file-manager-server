import { useState, type Dispatch, type SetStateAction } from 'react';
import {
  AlertTriangle,
  ChevronDown,
  ChevronUp,
  Clock3,
  Eye,
  Folder,
  FolderOpen,
  RefreshCw,
  RotateCcw,
} from 'lucide-react';
import { CardHeading } from '../admin-ui';
import { Modal } from '../components';
import type { Translate } from '../i18n';
import {
  buildOutputPreviewPath,
  collectInheritanceDiffs,
  defaults,
  describeSaveTarget,
  folderScopeKey,
  initialPlan,
  inside,
  modeShortKey,
  resolve,
  scope,
  validateScopeIssues,
  type Folder as FolderEntry,
  type MediaPlan,
  type PendingSizeEntry,
} from './media-plan';
import {
  CriteriaSection,
  OutputSaveSection,
  ProcessingSection,
  ReviewCleanupSection,
  ScreeningSection,
  type RuleSectionProps,
} from './RuleFields';
import { FolderRulesView, ResourcesView } from './MediaSubViews';
import type { MediaFilters, ProfileRef, SettingsResponse } from './settings-model';

type SubView = 'editor' | 'applicable_dirs' | 'folder_rules' | 'resources';

interface MediaSectionProps {
  filters?: MediaFilters;
  onFilters?: (value: MediaFilters) => void;
  t: Translate;
  config: SettingsResponse;
  dispatch: Record<string, string>;
  profiles?: Record<string, ProfileRef>;
  onProfile?: (root: string, profile: ProfileRef) => void;
  busy: boolean;
  onChangeDispatch: (root: string, mode: 'automatic' | 'manual') => void;
  pendingSizes?: Record<string, PendingSizeEntry>;
  onPendingSizesChange?: Dispatch<SetStateAction<Record<string, PendingSizeEntry>>>;
  dirty?: boolean;
  initialSubView?: SubView;
  initialScopeKey?: string;
}

export function MediaSection({
  t,
  config,
  busy,
  filters,
  onFilters,
  pendingSizes = {},
  onPendingSizesChange,
  dirty = false,
  initialSubView = 'editor',
  initialScopeKey = 'global',
}: MediaSectionProps) {
  const value = filters ?? config.settings.media_filters ?? { default: {} };
  const plan = initialPlan(config, value);
  const entries = plan.folders || [];
  const ids = Object.keys(config.media_defaults);

  const [subView, setSubView] = useState<SubView>(initialSubView);
  const [activeScopeKey, setActiveScopeKey] = useState<string>(initialScopeKey);
  const [returnScopeKey, setReturnScopeKey] = useState<string>(initialScopeKey);
  const [tableSearch, setTableSearch] = useState('');
  const [excludeExpanded, setExcludeExpanded] = useState(false);
  const [mobilePreviewOpen, setMobilePreviewOpen] = useState(false);
  const [confirmRestoreAll, setConfirmRestoreAll] = useState(false);
  const label = (id: string) => config.roots.find(r => r.id === id)?.label || id;
  const rootMeta = (id: string) => {
    const w = config.storage_policy?.active?.find(x => x.resolved_id === id);
    const choice = config.roots.find(r => r.id === id);
    return {
      volumeId: w?.volume_id || choice?.volume_id,
      pickerRootId: w?.root_id || id,
      label: choice?.label || id,
    };
  };

  const activeFolder = activeScopeKey === 'global'
    ? undefined
    : entries.find(f => folderScopeKey(f.root, f.directory) === activeScopeKey);
  const isGlobal = !activeFolder;
  const currentScopeKey = activeFolder ? folderScopeKey(activeFolder.root, activeFolder.directory) : 'global';
  const currentOptions = activeFolder ? activeFolder.options : plan.global;
  const parentOptions = activeFolder ? resolve(plan, activeFolder.root, activeFolder.directory, activeFolder) : undefined;
  const effective = activeFolder ? resolve(plan, activeFolder.root, activeFolder.directory) : plan.global;
  const inactive = activeFolder ? (!ids.includes(activeFolder.root) || !inside(scope(config, activeFolder.root), activeFolder.directory)) : false;
  const activeMeta = activeFolder ? rootMeta(activeFolder.root) : undefined;
  const scopeTitle = activeFolder ? `${label(activeFolder.root)} / ${activeFolder.directory}` : t('mfGlobal');

  const ancestorLabel = (() => {
    if (!activeFolder) return '';
    const ancestors = entries
      .filter(f => f !== activeFolder && f.root === activeFolder.root && inside(f.directory, activeFolder.directory))
      .sort((a, b) => b.directory.length - a.directory.length);
    return ancestors[0] ? `${label(ancestors[0].root)} / ${ancestors[0].directory}` : t('mfGlobal');
  })();

  const disabled = busy || !onFilters;
  const savePlan = (patch: Partial<MediaPlan>) => onFilters?.({ ...value, plan: { ...plan, ...patch } });
  const updateOptions = (nextOptions: typeof currentOptions) => {
    if (!activeFolder) {
      savePlan({ global: nextOptions });
      return;
    }
    savePlan({
      folders: entries.map(f => (f === activeFolder ? { ...f, options: nextOptions } : f)),
    });
  };

  const handlePendingSize = (key: string, entry: { text: string; error?: string } | null, field: 'min' | 'max') => {
    onPendingSizesChange?.(previous => {
      const next = { ...previous };
      if (!entry) delete next[key];
      else next[key] = { ...entry, field, scopeKey: currentScopeKey };
      return next;
    });
  };

  const clearScopePending = (scopeKeyToClear: string) => {
    onPendingSizesChange?.(previous => Object.fromEntries(
      Object.entries(previous).filter(([, entry]) => entry.scopeKey !== scopeKeyToClear),
    ));
  };

  const jumpToField = (fieldId: string) => {
    if (fieldId === 'field-exclude-terms' || fieldId === 'field-compressed-suffixes') {
      setExcludeExpanded(true);
    }
    window.setTimeout(() => {
      const target = document.querySelector<HTMLElement>(`[data-field-id="${fieldId}"]`);
      if (target) {
        target.scrollIntoView({ behavior: 'smooth', block: 'center' });
        target.focus();
      }
    }, 50);
  };

  const diffs = activeFolder && parentOptions
    ? collectInheritanceDiffs(parentOptions, effective, activeFolder.options, {
        t,
        rootLabel: activeMeta?.label,
        presets: config.media_presets,
      })
    : [];

  const scopeIssues = validateScopeIssues(
    config,
    plan,
    currentScopeKey,
    effective,
    currentOptions,
    pendingSizes,
    value.compressed_suffixes,
  );

  const previewPath = buildOutputPreviewPath(
    effective,
    t('mpSavePreviewFile'),
    t,
    activeMeta?.label,
    activeFolder?.directory,
  );

  const criteria = effective.criteria || defaults;
  const sharedRuleProps: RuleSectionProps = {
    t,
    value: currentOptions,
    parent: parentOptions,
    config,
    change: updateOptions,
    ruleKey: currentScopeKey,
    rootId: activeFolder?.root,
    rootLabel: activeMeta?.label,
    folderDirectory: activeFolder?.directory,
    volumeId: activeMeta?.volumeId,
    pickerRootId: activeMeta?.pickerRootId,
    compressedSuffixes: value.compressed_suffixes,
    onCompressedSuffixes: next => onFilters?.({ ...value, compressed_suffixes: next }),
    pendingSizes,
    onPendingSize: handlePendingSize,
  };

  const renderPreviewBody = () => (
    <div className="settings-card-body mf-stack">
      {scopeIssues.length > 0 ? (
        <div className="mp-legacy-box" role="alert">
          <AlertTriangle size={16} aria-hidden="true" />
          <div className="mp-legacy-box-body">
            <span>{t('maPreviewNeedsFix', { n: scopeIssues.length })}</span>
          </div>
          <button type="button" className="text-button" onClick={() => jumpToField(scopeIssues[0].fieldId)}>
            {t('maJumpFix')}
          </button>
        </div>
      ) : (
        <>
          <dl className="ma-preview-kv">
            <button type="button" onClick={() => jumpToField('field-mode')}>
              <dt>{t('maPreviewScope')}</dt>
              <dd>{scopeTitle}</dd>
            </button>
            <button type="button" onClick={() => jumpToField('field-mode')}>
              <dt>{t('maPreviewNew')}</dt>
              <dd>{t(modeShortKey(effective.mode))}</dd>
            </button>
            <button type="button" onClick={() => jumpToField('field-criteria')}>
              <dt>{t('mpTrigger')}</dt>
              <dd>{t(`mpMatch_${criteria.match}`)}</dd>
            </button>
            <button type="button" onClick={() => jumpToField('field-save-mode')}>
              <dt>{t('mpSaveMode')}</dt>
              <dd>{describeSaveTarget(effective, activeMeta?.label, t)}</dd>
            </button>
            <button type="button" onClick={() => jumpToField('field-minimum')}>
              <dt>{t('mpMinimum')}</dt>
              <dd>{effective.saving ? `${effective.minimum ?? 15}%` : t('mpOff')}</dd>
            </button>
          </dl>

          {!isGlobal ? (
            <div className="mf-terms-field">
              <span className="mf-size-label">{t('maFolderDiffs')}</span>
              {diffs.length > 0 ? (
                <div className="ma-diff-list">
                  {diffs.map(d => (
                    <button key={d.key} type="button" className="ma-diff-row" onClick={() => jumpToField(d.fieldId)}>
                      <strong>{t(d.labelKey)}</strong>
                      <span>{d.parentValue} → {d.ownValue}</span>
                    </button>
                  ))}
                </div>
              ) : (
                <span className="settings-inline-hint">{t('maNoDiffs')}</span>
              )}
            </div>
          ) : null}

          <div className="mp-save-preview">
            <strong>{t('mpSavePreviewLabel')}</strong>
            <code>{previewPath}</code>
          </div>

          <button type="button" className="text-button ma-preview-link" onClick={() => jumpToField('field-save-mode')}>
            {t('maJumpEdit')}
          </button>
        </>
      )}

      {dirty || config.needs_restart ? (
        <div className="settings-inline-hint ma-preview-restart">
          <Clock3 size={14} aria-hidden="true" />
          <span>{t('maPendingRestartHint')}</span>
        </div>
      ) : null}
    </div>
  );

  const openSubView = (next: SubView) => {
    if (subView === 'editor') setReturnScopeKey(currentScopeKey);
    setSubView(next);
  };

  return (
    <div className="settings-stack" id="filter-root" data-field-id="filter-root" tabIndex={-1}>
      {/* 顶部范围选择器与子视图切换条（复用 Settings.tsx 唯一主标题） */}
      <div className="ma-top-bar">
        <div className="ma-top-left">
          <select
            className="mf-control ma-scope-select"
            aria-label={t('maPreviewScope')}
            value={currentScopeKey}
            disabled={disabled}
            onChange={e => {
              setActiveScopeKey(e.target.value);
              setSubView('editor');
            }}
          >
            <option value="global">{t('mfGlobal')}</option>
            {entries.map(f => {
              const key = folderScopeKey(f.root, f.directory);
              return (
                <option key={key} value={key}>
                  {label(f.root)} / {f.directory}
                </option>
              );
            })}
          </select>
          <button
            type="button"
            className="text-button"
            onClick={() => openSubView('applicable_dirs')}
          >
            {t('maApplicableDirs')}
          </button>
        </div>

        <div className="ma-top-right">
          <button
            type="button"
            className={`button${subView === 'folder_rules' ? ' ma-btn-active' : ''}`}
            onClick={() => openSubView(subView === 'folder_rules' ? 'editor' : 'folder_rules')}
          >
            <Folder size={15} aria-hidden="true" />
            {t('mpExceptions')}
            <span className="settings-count-pill">{entries.length}</span>
          </button>
          <button
            type="button"
            className={`button${subView === 'resources' ? ' ma-btn-active' : ''}`}
            onClick={() => openSubView(subView === 'resources' ? 'editor' : 'resources')}
          >
            <RefreshCw size={15} aria-hidden="true" />
            {t('maNavResources')}
          </button>
        </div>
      </div>

      {subView === 'applicable_dirs' || subView === 'folder_rules' ? (
        <FolderRulesView
          t={t}
          config={config}
          plan={plan}
          onlyOverrides={subView === 'folder_rules'}
          search={tableSearch}
          disabled={disabled}
          onSearch={setTableSearch}
          onOpenGlobal={() => {
            setActiveScopeKey('global');
            setSubView('editor');
          }}
          onOpenFolder={(folder: FolderEntry) => {
            setActiveScopeKey(folderScopeKey(folder.root, folder.directory));
            setSubView('editor');
          }}
          onCreateFolder={(root, directory) => {
            const key = folderScopeKey(root, directory);
            savePlan({ folders: [...entries, { root, directory, options: {} }] });
            setActiveScopeKey(key);
            setSubView('editor');
          }}
          onRemoveFolder={folder => {
            const removedKey = folderScopeKey(folder.root, folder.directory);
            clearScopePending(removedKey);
            savePlan({ folders: entries.filter(x => x !== folder) });
            if (currentScopeKey === removedKey) setActiveScopeKey('global');
          }}
          onBack={() => {
            setActiveScopeKey(returnScopeKey);
            setSubView('editor');
          }}
        />
      ) : subView === 'resources' ? (
        <ResourcesView
          t={t}
          config={config}
          value={value}
          plan={plan}
          disabled={disabled}
          onChangeValue={next => onFilters?.(next)}
          onSavePlan={savePlan}
          onBack={() => {
            setActiveScopeKey(returnScopeKey);
            setSubView('editor');
          }}
        />
      ) : (
        <>
          {!isGlobal ? (
            <div className="ma-context-bar">
              <div className="ma-context-left">
                <FolderOpen size={15} aria-hidden="true" />
                <span>{t('maInheritFrom', { parent: ancestorLabel })}</span>
              </div>
              <div className="ma-context-right">
                <span className="settings-inline-hint">{t('maOverrideCount', { n: diffs.length })}</span>
                {diffs.length > 0 ? (
                  <button type="button" className="text-button" onClick={() => setConfirmRestoreAll(true)}>
                    <RotateCcw size={14} aria-hidden="true" />
                    {t('maRestoreAllInherit')}
                  </button>
                ) : null}
              </div>
            </div>
          ) : null}

          {inactive ? (
            <div className="mp-legacy-box" role="alert">
              <AlertTriangle size={16} aria-hidden="true" />
              <span>{t('settingsFolderUnavailable')}</span>
            </div>
          ) : null}

          {/* 窄屏顶部可展开预览摘要 */}
          <div className="ma-mobile-preview settings-card">
            <button
              type="button"
              className="ma-mobile-preview-trigger"
              aria-expanded={mobilePreviewOpen}
              onClick={() => setMobilePreviewOpen(prev => !prev)}
            >
              <span className="ma-mobile-preview-label">
                <Eye size={16} aria-hidden="true" />
                <span>
                  {t('maMobileSummary')} · {t(modeShortKey(effective.mode))} · {describeSaveTarget(effective, activeMeta?.label, t)}
                </span>
              </span>
              {mobilePreviewOpen ? <ChevronUp size={16} /> : <ChevronDown size={16} />}
            </button>
            {mobilePreviewOpen ? renderPreviewBody() : null}
          </div>

          {/* 方案 A 双栏主体：左 70% 连续表单 + 右 30% 吸附预览 */}
          <div className="ma-layout">
            <fieldset key={currentScopeKey} className="ma-form-col mf-fields" disabled={disabled || inactive}>
              <ProcessingSection {...sharedRuleProps} />
              <ScreeningSection
                {...sharedRuleProps}
                compact
                excludeExpanded={excludeExpanded}
                onToggleExclude={() => setExcludeExpanded(prev => !prev)}
              />
              <CriteriaSection {...sharedRuleProps} />
              <OutputSaveSection {...sharedRuleProps} />
              <ReviewCleanupSection {...sharedRuleProps} />
            </fieldset>

            <aside className="ma-preview-col" aria-label={t('maPreviewTitle')}>
              <section className="settings-card">
                <CardHeading icon={Eye} title={t('maPreviewTitle')} />
                {renderPreviewBody()}
              </section>
              <section className="settings-card">
                <div className="settings-card-body ma-resource-hint">
                  <span className="settings-inline-hint">{t('maPreviewResourceHint')}</span>
                  <button type="button" className="text-button" onClick={() => openSubView('resources')}>
                    {t('maPreviewResourceLink')}
                  </button>
                </div>
              </section>
            </aside>
          </div>
        </>
      )}

      {confirmRestoreAll && activeFolder ? (
        <Modal title={t('maRestoreAllInherit')} t={t} onClose={() => setConfirmRestoreAll(false)}>
          <div className="mf-stack">
            <p>{t('maRestoreAllConfirm', { scope: scopeTitle, n: diffs.length, parent: ancestorLabel })}</p>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setConfirmRestoreAll(false)}>
                {t('cancel')}
              </button>
              <button
                type="button"
                className="danger"
                onClick={() => {
                  clearScopePending(currentScopeKey);
                  updateOptions({});
                  setConfirmRestoreAll(false);
                }}
              >
                {t('maRestoreAllInherit')}
              </button>
            </div>
          </div>
        </Modal>
      ) : null}
    </div>
  );
}
