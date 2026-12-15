import { useRef, useState } from 'react';
import { Activity, ArrowRight, ChevronDown, Clapperboard, Plus, Trash2 } from 'lucide-react';
import type { Translate } from '../i18n';
import type { Volume } from '../api';
import { StorageWatches } from './StorageWatches';
import {
  registrationSummary,
  type DirectoryRule,
  type Registration,
  type SettingsResponse,
  type ValidationIssue,
  type Watch,
  type StorageWatch,
} from './settings-model';

interface MonitoringVideoSectionProps {
  t: Translate;
  config: SettingsResponse;
  watches: Watch[];
  volumes: Volume[];
  onMount?:()=>void;
  storageWatches: StorageWatch[];
  dirty?: boolean;
  onChangeStorageWatches: (watches: StorageWatch[]) => void;
  recordingSuffixes?: string[];
  onChangeSuffixes?: (values: string[]) => void;
  registration: Record<string, Registration>;
  busy: boolean;
  invalidFieldId?: ValidationIssue['fieldId'];
  onChangeWatches: (watches: Watch[]) => void;
  onChangeRegistration: (root: string, rule: Registration) => void;
}

export function MonitoringVideoSection({
  t,
  config,
  watches,
  volumes,
  storageWatches, onMount, dirty,
  onChangeStorageWatches,
  registration,
  recordingSuffixes = config.settings.recording_suffixes ?? config.recording_defaults ?? [],
  onChangeSuffixes,
  busy,
  invalidFieldId,
  onChangeWatches,
  onChangeRegistration,
}: MonitoringVideoSectionProps) {
  const keyMap = useRef(new WeakMap<object, string>());
  const seq = useRef(0);
  function stableKey(item: object, prefix: string) {
    let key = keyMap.current.get(item);
    if (!key) {
      key = `${prefix}-${++seq.current}`;
      keyMap.current.set(item, key);
    }
    return key;
  }

  const rootEntries = Object.entries(config.registration_defaults).filter(([id]) =>
    !config.storage_policy || volumes.some(v => v.locations.some(l => l.root_id === id)) ||
    config.storage_policy.active?.some(w => w.resolved_id === id));
  const [expanded, setExpanded] = useState<Record<string, boolean>>(() => {
    const initial: Record<string, boolean> = {};
    if (rootEntries.length > 0) initial[rootEntries[0][0]] = true;
    return initial;
  });

  function suffixEditor(root: string, rule: Registration, updateRule: (values: Partial<Registration>) => void) {
    return (
      <div className="settings-rule-block">
        <div className="settings-rule-head">
          <h4>{t(root === '@global' ? 'settingsSuffixGlobal' : 'settingsSuffixes')}</h4>
          <button
            type="button"
            className="button settings-compact-btn"
            disabled={busy || (rule.output_suffixes?.length ?? 0) >= 16}
            onClick={() => updateRule({ output_suffixes: [...(rule.output_suffixes ?? []), ''] })}
          >
            <Plus size={14} aria-hidden="true" />
            {t('settingsSuffixAdd')}
          </button>
        </div>
        {(rule.output_suffixes ?? []).length > 0 ? (
          <div className="settings-suffix-grid">
            {(rule.output_suffixes ?? []).map((suffix, index, values) => {
              const suffixField = `reg-${root}-suffix-${index}`;
              return (
                <div className="settings-suffix-chip" key={`${root}-sfx-${index}`}>
                  <input
                    required
                    aria-label={t('settingsSuffix')}
                    placeholder={t('settingsSuffix')}
                    data-field-id={suffixField}
                    aria-invalid={invalidFieldId === suffixField || undefined}
                    className={invalidFieldId === suffixField ? 'is-invalid' : undefined}
                    disabled={busy}
                    value={suffix}
                    maxLength={64}
                    onChange={event =>
                      updateRule({
                        output_suffixes: values.map((value, row) =>
                          row === index ? event.target.value : value,
                        ),
                      })
                    }
                  />
                  <button
                    type="button"
                    className="icon-button settings-delete-btn"
                    disabled={busy}
                    aria-label={t('delete')}
                    title={t('delete')}
                    onClick={() =>
                      updateRule({
                        output_suffixes: values.filter((_, row) => row !== index),
                      })
                    }
                  >
                    <Trash2 size={15} aria-hidden="true" />
                  </button>
                </div>
              );
            })}
          </div>
        ) : null}
      </div>
    );
  }

  function rootLabel(id: string) {
    return config.roots.find(root => root.id === id)?.label || id;
  }

  function isExpanded(root: string) {
    if (expanded[root] !== undefined) return expanded[root];
    return Boolean(invalidFieldId && invalidFieldId.startsWith(`reg-${root}-`));
  }

  return (
    <div className="settings-stack">
      {config.storage_policy ? (
        <StorageWatches dirty={dirty} onMount={onMount} config={config} volumes={volumes} watches={storageWatches} busy={busy} t={t}
          invalidFieldId={invalidFieldId} onChange={onChangeStorageWatches} />
      ) : <section className="settings-card">
        <div className="settings-card-header">
          <div className="settings-card-title">
            <Activity size={18} aria-hidden="true" />
            <div>
              <h3>
                {t('settingsWatches')}
                <span className="settings-count-pill">{watches.length}</span>
              </h3>
              <p className="settings-card-desc">{t('settingsWatchHint')}</p>
            </div>
          </div>
          {config.monitor_mounts.length > 0 ? (
            <button
              type="button"
              className="button"
              disabled={busy}
              onClick={() => onChangeWatches([...watches, { mount_id: '', directory: '' }])}
            >
              <Plus size={15} aria-hidden="true" />
              {t('settingsAddWatch')}
            </button>
          ) : null}
        </div>

        <div className="settings-card-body">
          {config.monitor_mounts.length === 0 && watches.length === 0 ? (
            <p className="settings-empty-inline">{t('settingsNoWatches')}</p>
          ) : watches.length === 0 ? (
            <p className="settings-empty-inline">{t('settingsEmptyWatches')}</p>
          ) : (
            <div className="settings-watch-list">
              {watches.map((watch, index) => {
                const mountField = `watch-${index}-mount`;
                return (
                  <div className="settings-nested-row" key={stableKey(watch, 'watch')}>
                    <label className="settings-field">
                      <span>{t('locations')}</span>
                      <select
                        required
                        data-field-id={mountField}
                        aria-invalid={invalidFieldId === mountField || undefined}
                        className={invalidFieldId === mountField ? 'is-invalid' : undefined}
                        disabled={busy}
                        value={watch.mount_id}
                        onChange={event =>
                          onChangeWatches(
                            watches.map((item, row) => (row === index ? { ...item, mount_id: event.target.value } : item)),
                          )
                        }
                      >
                        <option value="">{t('settingsChoose')}</option>
                        {config.monitor_mounts.map(mount => (
                          <option key={mount.id} value={mount.id}>
                            {rootLabel(mount.root_id)}
                            {mount.prefix ? ' / ' + mount.prefix : ''}
                          </option>
                        ))}
                      </select>
                    </label>
                    <label className="settings-field">
                      <span>{t('recordDirectory')}</span>
                      <input
                        disabled={busy}
                        value={watch.directory}
                        maxLength={4096}
                        onChange={event =>
                          onChangeWatches(
                            watches.map((item, row) => (row === index ? { ...item, directory: event.target.value } : item)),
                          )
                        }
                      />
                    </label>
                    <button
                      type="button"
                      className="icon-button settings-delete-btn"
                      disabled={busy}
                      aria-label={t('delete')}
                      title={t('delete')}
                      onClick={() => onChangeWatches(watches.filter((_, row) => row !== index))}
                    >
                      <Trash2 size={16} aria-hidden="true" />
                    </button>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </section>}

      {rootEntries.length > 0 ? (
        <section className="settings-card">
          <div className="settings-card-header">
            <div className="settings-card-title">
              <Clapperboard size={18} aria-hidden="true" />
              <div>
                <h3>{t('settingsRegistration')}</h3>
                <p className="settings-card-desc">{t('settingsRegistrationHint')}</p>
              </div>
            </div>
          </div>

          <div className="settings-card-body settings-accordion-list">
            {config.recording_defaults && onChangeSuffixes
              ? suffixEditor('@global', { output_suffixes: recordingSuffixes }, rule => onChangeSuffixes(rule.output_suffixes ?? []))
              : null}
            {rootEntries.map(([root, defaults]) => {
              const rule = registration[root] ?? defaults;
              const summary = registrationSummary(rule);
              const open = isExpanded(root);

              function updateRule(values: Partial<Registration>) {
                onChangeRegistration(root, { ...rule, ...values });
              }

              return (
                <div className={`settings-accordion${open ? ' is-open' : ''}`} key={root}>
                  <button
                    type="button"
                    className="settings-accordion-trigger"
                    aria-expanded={open}
                    onClick={() => setExpanded(prev => ({ ...prev, [root]: !open }))}
                  >
                    <span className="settings-accordion-title">
                      <ChevronDown size={17} aria-hidden="true" />
                      <strong>{rootLabel(root)}</strong>
                    </span>
                    <span className="settings-accordion-badges">
                      <span className="settings-badge">
                        {t('settingsSummarySuffixes', { count: summary.suffixes })}
                      </span>
                      <span className="settings-badge">
                        {t('settingsSummaryManual', { count: summary.manual })}
                      </span>
                      <span className="settings-badge">
                        {config.managed_recordings?.[root] ? t('settingsAutoLocal') : t('settingsSummaryAuto', { count: summary.automatic })}
                      </span>
                    </span>
                  </button>

                  {open ? (
                    <div className="settings-accordion-panel">
                      {config.managed_recordings?.[root] ? (
                        <div className="settings-rule-block">
                          <label className="settings-rule-head">
                            <span>{t('settingsInheritSuffixes')}</span>
                            <input type="checkbox" checked={!!rule.inherit_suffixes} disabled={busy}
                              onChange={e => updateRule({ inherit_suffixes: e.target.checked })} />
                          </label>
                          <p className="settings-card-desc">
                            {t('settingsAutoTree', { path: config.managed_recordings[root] })}
                          </p>
                        </div>
                      ) : null}
                      {!rule.inherit_suffixes ? suffixEditor(root, rule, updateRule) : null}

                      {(['output_directories', 'automatic_replacements'] as const).map(key => {
                        const rules = rule[key] ?? [];
                        return (
                          <div className="settings-rule-block" key={key}>
                            <div className="settings-rule-head">
                              <h4>
                                {t('settingsRule_' + key)}
                                <span className="settings-count-pill">
                                  {t('settingsRuleLimit', { count: rules.length })}
                                </span>
                              </h4>
                              <button
                                type="button"
                                className="button settings-compact-btn"
                                disabled={busy || rules.length >= 16}
                                onClick={() =>
                                  updateRule({
                                    [key]: [...rules, { source_directory: '', output_directory: '' }],
                                  })
                                }
                              >
                                <Plus size={14} aria-hidden="true" />
                                {t('settingsRuleAdd')}
                              </button>
                            </div>
                            {rules.length > 0 ? (
                              <div className="settings-dir-rules">
                                {rules.map((entry, index) => {
                                  const srcField = `reg-${root}-${key}-${index}-src`;
                                  const outField = `reg-${root}-${key}-${index}-out`;
                                  function changeDirectory(fields: Partial<DirectoryRule>) {
                                    updateRule({
                                      [key]: rules.map((item, row) => (row === index ? { ...item, ...fields } : item)),
                                    });
                                  }
                                  return (
                                    <div className="settings-dir-rule-row" key={stableKey(entry, `${root}-${key}`)}>
                                      <label className="settings-field">
                                        <span>{t('settingsSourceDir')}</span>
                                        <input
                                          required
                                          data-field-id={srcField}
                                          aria-invalid={invalidFieldId === srcField || undefined}
                                          className={invalidFieldId === srcField ? 'is-invalid' : undefined}
                                          disabled={busy}
                                          value={entry.source_directory}
                                          onChange={event => changeDirectory({ source_directory: event.target.value })}
                                        />
                                      </label>
                                      <ArrowRight className="settings-rule-arrow" size={16} aria-hidden="true" />
                                      <label className="settings-field">
                                        <span>{t('settingsOutputDir')}</span>
                                        <input
                                          required
                                          data-field-id={outField}
                                          aria-invalid={invalidFieldId === outField || undefined}
                                          className={invalidFieldId === outField ? 'is-invalid' : undefined}
                                          disabled={busy}
                                          value={entry.output_directory}
                                          onChange={event => changeDirectory({ output_directory: event.target.value })}
                                        />
                                      </label>
                                      <button
                                        type="button"
                                        className="icon-button settings-delete-btn"
                                        disabled={busy}
                                        aria-label={t('delete')}
                                        title={t('delete')}
                                        onClick={() =>
                                          updateRule({ [key]: rules.filter((_, row) => row !== index) })
                                        }
                                      >
                                        <Trash2 size={16} aria-hidden="true" />
                                      </button>
                                    </div>
                                  );
                                })}
                              </div>
                            ) : null}
                          </div>
                        );
                      })}
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>
        </section>
      ) : null}
    </div>
  );
}
