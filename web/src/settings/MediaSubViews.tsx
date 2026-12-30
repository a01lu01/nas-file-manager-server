import { useState } from 'react';
import { ArrowLeft, FolderPlus, Plus, SlidersHorizontal, Trash2 } from 'lucide-react';
import { CardHeading, FolderGroup, ListSearch, StatusBadge } from '../admin-ui';
import { Modal } from '../components';
import type { Translate } from '../i18n';
import { FilterEditor } from './FilterEditor';
import { FolderPicker } from './FolderPicker';
import type { MediaFilters, SettingsResponse } from './settings-model';
import {
  combine,
  describeSaveTarget,
  inside,
  modeShortKey,
  resolve,
  scope,
  type Folder,
  type MediaPlan,
} from './media-plan';

export function FolderRulesView({
  t,
  config,
  plan,
  onlyOverrides,
  search,
  disabled,
  onSearch,
  onOpenGlobal,
  onOpenFolder,
  onCreateFolder,
  onRemoveFolder,
  onBack,
}: {
  t: Translate;
  config: SettingsResponse;
  plan: MediaPlan;
  onlyOverrides: boolean;
  search: string;
  disabled: boolean;
  onSearch: (q: string) => void;
  onOpenGlobal: () => void;
  onOpenFolder: (folder: Folder) => void;
  onCreateFolder: (root: string, directory: string) => void;
  onRemoveFolder: (folder: Folder) => void;
  onBack: () => void;
}) {
  const ids = Object.keys(config.media_defaults);
  const entries = plan.folders || [];
  const [closed, setClosed] = useState<Record<string, boolean>>({});
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [adding, setAdding] = useState(false);
  const [target, setTarget] = useState(ids[0] ?? '');
  const [subDir, setSubDir] = useState('');
  const [picking, setPicking] = useState(false);
  const [removing, setRemoving] = useState<{ folder: Folder; parentLabel: string } | null>(null);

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

  const q = search.trim().toLowerCase();
  const activeTarget = ids.includes(target) ? target : ids[0] ?? '';
  const prefix = activeTarget ? scope(config, activeTarget) : '.';
  const candidatePath = combine(prefix, subDir);
  const candidateValid = !subDir || subDir === '.' || subDir.split('/').every(n => !!n && n !== '.' && n !== '..' && !/[\\\r\n]/.test(n));
  const duplicate = entries.some(f => f.root === activeTarget && f.directory === candidatePath);
  const activeMeta = activeTarget ? rootMeta(activeTarget) : { volumeId: undefined, pickerRootId: '', label: '' };

  const rootGroups = [...new Set([...ids, ...entries.map(e => e.root)])].map(rootId => {
    const rootName = label(rootId);
    const baseDir = ids.includes(rootId) ? scope(config, rootId) : '.';
    const overrideDirs = entries.filter(f => f.root === rootId).map(f => f.directory);
    const allDirs = onlyOverrides
      ? overrideDirs
      : [...new Set([baseDir, ...overrideDirs])];
    const filtered = allDirs.filter(dir =>
      !q || rootName.toLowerCase().includes(q) || dir.toLowerCase().includes(q),
    );
    return { rootId, rootName, baseDir, dirs: filtered };
  });

  const totalShown = rootGroups.reduce((acc, g) => acc + g.dirs.length, 0);

  return (
    <div className="settings-stack">
      <div className="ma-context-bar">
        <div className="ma-context-left">
          <button type="button" className="button" onClick={onBack}>
            <ArrowLeft size={15} aria-hidden="true" />
            {t('maBackToEditor')}
          </button>
          <strong>{t(onlyOverrides ? 'mpExceptions' : 'maApplicableDirs')}</strong>
          <span className="settings-count-pill">{totalShown}</span>
        </div>
        <div className="ma-context-right">
          <ListSearch label={t('search')} value={search} change={onSearch} />
          <button
            type="button"
            className="primary"
            disabled={disabled || !activeTarget || entries.length >= 128}
            onClick={() => setAdding(true)}
          >
            <Plus size={15} aria-hidden="true" />
            {t('mpAdd')}
          </button>
        </div>
      </div>

      {!onlyOverrides && !q ? (
        <div className="ma-context-bar">
          <div className="ma-context-left">
            <strong>{t('mfGlobal')}</strong>
            <span className="settings-inline-hint">
              {t(modeShortKey(plan.global.mode))} · {describeSaveTarget(plan.global, undefined, t)}
            </span>
          </div>
          <button type="button" className="button" onClick={onOpenGlobal}>
            {t('maEditRule')}
          </button>
        </div>
      ) : null}

      {rootGroups.map(({ rootId, rootName, dirs }) => {
        if (onlyOverrides && dirs.length === 0 && q) return null;
        return (
          <FolderGroup
            key={rootId}
            label={rootName}
            count={dirs.length}
            closed={Boolean(closed[rootId])}
            toggle={() => setClosed(prev => ({ ...prev, [rootId]: !prev[rootId] }))}
          >
            {dirs.length === 0 ? (
              <div className="settings-card-body">
                <p className="settings-inline-hint">{t('maTableEmpty')}</p>
              </div>
            ) : (
              <div className="monitor-table-wrap">
                <table className="monitor-data-table ma-rules-table">
                  <thead>
                    <tr>
                      <th>{t('maColDir')}</th>
                      <th>{t('maColParent')}</th>
                      <th>{t('maColMode')}</th>
                      <th>{t('maColSave')}</th>
                      <th>{t('monitor_col_actions')}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {dirs.map(dir => {
                      const existing = entries.find(f => f.root === rootId && f.directory === dir);
                      const inactive = !ids.includes(rootId) || !inside(scope(config, rootId), dir);
                      const effective = resolve(plan, rootId, dir);
                      const parentOpt = existing ? resolve(plan, rootId, dir, existing) : effective;
                      const ancestors = entries
                        .filter(f => f.root === rootId && f.directory !== dir && inside(f.directory, dir))
                        .sort((a, b) => b.directory.length - a.directory.length);
                      const parentLabel = ancestors[0] ? `${rootName} / ${ancestors[0].directory}` : t('mfGlobal');
                      const rowKey = `${rootId}:${dir}`;
                      const isExpanded = Boolean(expanded[rowKey]);
                      void parentOpt;

                      return (
                        <tr key={rowKey}>
                          <td data-label={t('maColDir')}>
                            <div className="ma-path-cell-wrap">
                              <button
                                type="button"
                                className={`ma-path-btn${isExpanded ? ' is-expanded' : ''}`}
                                title={`${rootName} / ${dir}`}
                                onClick={() => setExpanded(prev => ({ ...prev, [rowKey]: !prev[rowKey] }))}
                              >
                                {dir}
                              </button>
                              {inactive ? (
                                <StatusBadge tone="warn">{t('settingsFolderUnavailable')}</StatusBadge>
                              ) : existing ? (
                                <StatusBadge tone="active">{t('maOverrideBadge')}</StatusBadge>
                              ) : (
                                <StatusBadge>{t('mpInherit')}</StatusBadge>
                              )}
                            </div>
                          </td>
                          <td data-label={t('maColParent')}>{parentLabel}</td>
                          <td data-label={t('maColMode')}>{t(modeShortKey(effective.mode))}</td>
                          <td data-label={t('maColSave')}>{describeSaveTarget(effective, rootName, t)}</td>
                          <td data-label={t('monitor_col_actions')}>
                            <div className="mf-inline-btns">
                              <button
                                type="button"
                                className="button"
                                disabled={disabled}
                                onClick={() => (existing ? onOpenFolder(existing) : onCreateFolder(rootId, dir))}
                              >
                                {t(existing ? 'maEditRule' : 'mpAdd')}
                              </button>
                              {existing ? (
                                <button
                                  type="button"
                                  className="text-button danger-text"
                                  disabled={disabled}
                                  onClick={() => setRemoving({ folder: existing, parentLabel })}
                                >
                                  <Trash2 size={14} aria-hidden="true" />
                                  {t('mpRemove')}
                                </button>
                              ) : null}
                            </div>
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </FolderGroup>
        );
      })}

      {adding ? (
        <Modal title={t('mpAdd')} t={t} onClose={() => setAdding(false)}>
          <div className="mf-stack">
            <div className="mf-grid">
              <div className="mf-field-with-revert">
                <label className="mf-size-label" htmlFor="ma-add-root">{t('mfScope')}</label>
                <select
                  id="ma-add-root"
                  className="mf-control"
                  value={activeTarget}
                  onChange={e => { setTarget(e.target.value); setSubDir(''); }}
                >
                  {ids.map(id => (
                    <option key={id} value={id}>{label(id)} / {scope(config, id)}</option>
                  ))}
                </select>
              </div>
              <div className="mf-field-with-revert">
                <label className="mf-size-label" htmlFor="ma-add-dir">{t('mfRelative')}</label>
                <input
                  id="ma-add-dir"
                  className="mf-control"
                  value={subDir}
                  onChange={e => setSubDir(e.target.value)}
                  placeholder="."
                />
              </div>
            </div>
            {activeMeta.volumeId && picking ? (
              <FolderPicker
                t={t}
                volume={activeMeta.volumeId}
                choice={{ id: activeMeta.pickerRootId, label: activeMeta.label, path: prefix }}
                sourceBase={prefix}
                initial={candidateValid ? subDir : ''}
                onSelect={loc => { setSubDir(loc.directory || ''); setPicking(false); }}
                onClose={() => setPicking(false)}
              />
            ) : null}
            {duplicate ? (
              <div className="mp-legacy-box" role="status">
                <FolderPlus size={15} aria-hidden="true" />
                <span>{t('mpDuplicate')}</span>
              </div>
            ) : null}
            <div className="modal-actions">
              {activeMeta.volumeId ? (
                <button type="button" className="button" onClick={() => setPicking(true)}>
                  {t('settingsBrowseFolders')}
                </button>
              ) : null}
              <button type="button" className="button" onClick={() => setAdding(false)}>
                {t('cancel')}
              </button>
              <button
                type="button"
                className="primary"
                disabled={!candidateValid || !activeTarget}
                onClick={() => {
                  const existing = entries.find(f => f.root === activeTarget && f.directory === candidatePath);
                  if (existing) onOpenFolder(existing);
                  else onCreateFolder(activeTarget, candidatePath);
                  setAdding(false);
                  setSubDir('');
                }}
              >
                {t(duplicate ? 'maEditRule' : 'mpAdd')}
              </button>
            </div>
          </div>
        </Modal>
      ) : null}

      {removing ? (
        <Modal title={t('mpRemove')} t={t} onClose={() => setRemoving(null)}>
          <div className="mf-stack">
            <p>{t('maRemoveRuleConfirm', { scope: `${label(removing.folder.root)} / ${removing.folder.directory}`, parent: removing.parentLabel })}</p>
            <div className="modal-actions">
              <button type="button" className="button" onClick={() => setRemoving(null)}>
                {t('cancel')}
              </button>
              <button
                type="button"
                className="danger"
                onClick={() => {
                  onRemoveFolder(removing.folder);
                  setRemoving(null);
                }}
              >
                {t('mpRemove')}
              </button>
            </div>
          </div>
        </Modal>
      ) : null}
    </div>
  );
}

export function ResourcesView({
  t,
  config,
  value,
  plan,
  disabled,
  onChangeValue,
  onSavePlan,
  onBack,
}: {
  t: Translate;
  config: SettingsResponse;
  value: MediaFilters;
  plan: MediaPlan;
  disabled: boolean;
  onChangeValue: (next: MediaFilters) => void;
  onSavePlan: (patch: Partial<MediaPlan>) => void;
  onBack: () => void;
}) {
  const speed = { ceiling: 32, floor: 4, busy: 1, cool: 10, ...plan };

  return (
    <div className="settings-stack">
      <div className="ma-context-bar">
        <div className="ma-context-left">
          <button type="button" className="button" onClick={onBack}>
            <ArrowLeft size={15} aria-hidden="true" />
            {t('maBackToEditor')}
          </button>
          <strong>{t('maNavResources')}</strong>
        </div>
        <StatusBadge tone="active">{t('mpScope')}</StatusBadge>
      </div>

      {config.output_storage ? (
        <FilterEditor
          t={t}
          config={config}
          disabled={disabled}
          value={value}
          change={onChangeValue}
        />
      ) : null}

      <section className="settings-card">
        <CardHeading icon={SlidersHorizontal} title={t('mpService')} description={t('mpScope')} />
        <fieldset className="settings-card-body mf-fields" disabled={disabled}>
          {(['aggregate', 'adaptive'] as const).map(k => (
            <label key={k} className="settings-toggle-row">
              <span className="settings-toggle-text">
                <strong>{t('mp_' + k)}</strong>
                <span>{t('mpHint_' + k)}</span>
                {k === 'adaptive' ? <span>{t('mpBypass')}</span> : null}
              </span>
              <span className="settings-switch">
                <input
                  type="checkbox"
                  role="switch"
                  checked={plan[k] ?? k === 'aggregate'}
                  onChange={e => onSavePlan(k === 'adaptive' ? { ...speed, adaptive: e.target.checked } : { aggregate: e.target.checked })}
                />
                <span className="settings-switch-track" aria-hidden="true" />
              </span>
            </label>
          ))}
          {plan.adaptive ? (
            <div className="mf-grid">
              {(['ceiling', 'floor', 'busy', 'cool'] as const).map(k => (
                <div className="mf-field-with-revert" key={k}>
                  <label className="mf-size-label" htmlFor={`res-${k}`}>{t('mp_' + k)}</label>
                  <input
                    id={`res-${k}`}
                    className="mf-control"
                    type="number"
                    min={1}
                    max={k === 'busy' ? 256 : k === 'cool' ? 600 : 4096}
                    value={speed[k] || ''}
                    onChange={e => onSavePlan({ [k]: Number(e.target.value) })}
                  />
                </div>
              ))}
            </div>
          ) : null}
        </fieldset>
      </section>
    </div>
  );
}
