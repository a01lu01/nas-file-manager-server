import { useEffect, useId, useRef, useState } from 'react';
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
  type Watch, type WatchBudgets,
  type StorageWatch,
} from './settings-model';

interface MonitoringVideoSectionProps {
  budgets?: WatchBudgets; onBudget?:(value:WatchBudgets)=>void;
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
  storageWatches, onMount, dirty,budgets,onBudget,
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

  function rootLabel(id: string) {
    return config.roots.find(root => root.id === id)?.label || id;
  }

  const roots = Object.keys(config.registration_defaults).filter(id =>
    !config.storage_policy || !!config.managed_recordings?.[id],
  );
  const choices = roots.map(id => {
    const rule = registration[id] ?? config.registration_defaults[id];
    const { manual, automatic } = registrationSummary(rule);
    const scope = config.managed_recordings?.[id];
    const path = config.roots.find(item => item.id === id)?.path || rootLabel(id);
    const label = scope && scope !== '.' ? `${path} / ${scope}` : path;
    return { id, label, manual, automatic, rule };
  });
  const invalidRoot = roots.find(id => ['output_directories', 'automatic_replacements'].some(key =>
    invalidFieldId?.startsWith(`reg-${id}-${key}-`),
  ));
  const initial = choices.find(item => item.manual || item.automatic) ?? choices[0];
  const [selection, setSelection] = useState(invalidRoot ?? initial?.id);
  const [expanded, setExpanded] = useState(!!invalidRoot);
  const panelId = useId();
  const example = recordingSuffixes.find(value => value.trim());
  const newSuffix = useRef<HTMLInputElement>(null);
  const focusSuffix = useRef(false);
  useEffect(() => {
    if (focusSuffix.current) {
      focusSuffix.current = false;
      newSuffix.current?.focus();
    }
  }, [recordingSuffixes.length]);
  useEffect(() => {
    if (invalidRoot) {
      setExpanded(true);
      setSelection(invalidRoot);
    }
  }, [invalidRoot]);
  const selected = choices.find(item => item.id === selection) ?? initial;
  const root = selected?.id;
  const rule = selected?.rule;
  const manual = choices.reduce((sum, item) => sum + item.manual, 0);
  const automatic = choices.reduce((sum, item) => sum + item.automatic, 0);
  function updateRule(values: Partial<Registration>) {
    onChangeRegistration(root, { ...rule, ...values });
  }

  return (
    <div className="settings-stack">
      {config.storage_policy ? (
        <StorageWatches budgets={budgets} onBudget={onBudget} dirty={dirty} onMount={onMount} config={config} volumes={volumes} watches={storageWatches} busy={busy} t={t}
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

      {config.recording_defaults || selected ? (
        <section className="settings-card settings-recording">
          <div className="settings-card-header">
            <div className="settings-card-title">
              <Clapperboard size={18} aria-hidden="true" />
              <div>
                <h3>{t('settingsRegistration')}</h3>
                <p className="settings-card-desc">{t('settingsRegistrationHint')}</p>
              </div>
            </div>
          </div>
          <div className="settings-card-body">
            {config.recording_defaults && onChangeSuffixes ? (
              <div className="settings-rule-block">
                <div className="settings-rule-head">
                  <h4>
                    {t('settingsSuffixGlobal')}
                    <span className="settings-count-pill">{t('settingsRuleLimit', { count: recordingSuffixes.length })}</span>
                  </h4>
                </div>
                <div className="settings-suffix-grid">
                  {recordingSuffixes.map((suffix, index, values) => {
                    const field = `reg-@global-suffix-${index}`;
                    return (
                      <div className="settings-suffix-chip" key={index}>
                        <input
                          required
                          ref={index === values.length - 1 ? newSuffix : undefined}
                          aria-label={`${t('settingsSuffix')} ${index + 1}`}
                          placeholder={t('settingsSuffix')}
                          data-field-id={field}
                          aria-invalid={invalidFieldId === field || undefined}
                          className={invalidFieldId === field ? 'is-invalid' : undefined}
                          disabled={busy}
                          value={suffix}
                          maxLength={128}
                          onChange={event => onChangeSuffixes(values.map((item, row) => row === index ? event.target.value : item))}
                        />
                        <button
                          type="button"
                          className="icon-button settings-delete-btn"
                          disabled={busy}
                          aria-label={`${t('delete')} ${t('settingsSuffix')} ${suffix || index + 1}`}
                          title={t('delete')}
                          onClick={() => onChangeSuffixes(values.filter((_, row) => row !== index))}
                        >
                          <Trash2 size={15} aria-hidden="true" />
                        </button>
                      </div>
                    );
                  })}
                  <button
                    type="button"
                    className="button settings-compact-btn"
                    disabled={busy || recordingSuffixes.length >= 16}
                    onClick={() => {
                      focusSuffix.current = true;
                      onChangeSuffixes([...recordingSuffixes, '']);
                    }}
                  >
                    <Plus size={14} aria-hidden="true" />
                    {t('settingsSuffixAdd')}
                  </button>
                </div>
                <p className="settings-card-desc">
                  {example
                    ? t('settingsSuffixExample', { suffix: example })
                    : t('settingsSuffixExact')}
                </p>
              </div>
            ) : null}
            {selected ? (
              <div className={`settings-accordion${expanded ? ' is-open' : ''}`}>
                <button
                  type="button"
                  className="settings-accordion-trigger"
                  aria-expanded={expanded}
                  aria-controls={expanded ? panelId : undefined}
                  onClick={() => setExpanded(!expanded)}
                >
                  <span className="settings-accordion-title">
                    <ChevronDown size={17} aria-hidden="true" />
                    <strong>{t('settingsCrossRules')}</strong>
                  </span>
                  <span className="settings-accordion-badges">
                    <span className="settings-badge">{t('settingsSummaryManual', { count: manual })}</span>
                    <span className="settings-badge">{t('settingsSummaryAuto', { count: automatic })}</span>
                  </span>
                </button>
                {expanded ? (
                  <div className="settings-accordion-panel" id={panelId}>
                    <div className="settings-rule-block">
                      <label className="settings-field">
                        <span>{t('settingsRecordingScope')}</span>
                        <select value={root} onChange={event => setSelection(event.target.value)} disabled={busy}>
                          {choices.map(item => (
                            <option key={item.id} value={item.id}>
                              {item.label}{item.manual + item.automatic ? ` (${item.manual + item.automatic})` : ''}
                            </option>
                          ))}
                        </select>
                      </label>
                      <p className="settings-card-desc">
                        {config.managed_recordings?.[root] && config.managed_recordings[root] !== '.'
                          ? t('settingsAutoTree', { path: config.managed_recordings[root] })
                          : t('settingsRelativeFolders')}
                      </p>
                    </div>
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
                          <p className="settings-card-desc">
                            {t(key === 'output_directories' ? 'settingsManualMatchHint' : 'settingsAutomaticMatchHint')}
                          </p>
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
                                  <div className="settings-dir-rule-row" key={`${root}-${key}-${index}`}>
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
            ) : null}
          </div>
        </section>
      ) : null}
    </div>
  );
}
