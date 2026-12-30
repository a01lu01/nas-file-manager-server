import { useState } from 'react';
import {
  AlertTriangle,
  ChevronDown,
  ChevronUp,
  Film,
  Filter,
  FolderOpen,
  Lock,
  ShieldCheck,
  SlidersHorizontal,
} from 'lucide-react';
import { CardHeading, StatusBadge } from '../admin-ui';
import { FolderPicker } from './FolderPicker';
import { SizeField } from './SizeField';
import { TagListField } from './TagListField';
import type { Translate } from '../i18n';
import type { ProfileRef, SettingsResponse } from './settings-model';
import {
  DEFAULT_COMPRESSED_SUFFIXES,
  buildAutoRecognizedExamples,
  buildOutputPreviewPath,
  defaults,
  describeCriteriaSummary,
  effectiveOutputSuffix,
  effectiveSaveMode,
  hasCriteriaPresetConflict,
  merge,
  modeKey,
  ownSaveMode,
  pendingSizeKey,
  restoreOptionField,
  saveModeKey,
  supportedTriggerMask,
  toggleTriggerBit,
  updateMatchMode,
  updateRateRole,
  type MatchMode,
  type Options,
  type PendingSizeEntry,
  type RateRole,
  type SaveMode,
} from './media-plan';
import { mergeExcludeTerms, validSaveDirectory, validTermList } from './size-input';

export type RuleSectionProps = {
  t: Translate;
  value: Options;
  parent?: Options;
  config: SettingsResponse;
  change: (options: Options) => void;
  ruleKey?: string;
  rootId?: string;
  rootLabel?: string;
  folderDirectory?: string;
  volumeId?: string;
  pickerRootId?: string;
  compressedSuffixes?: string;
  onCompressedSuffixes?: (next?: string) => void;
  pendingSizes?: Record<string, PendingSizeEntry>;
  onPendingSize?: (key: string, entry: { text: string; error?: string } | null, field: 'min' | 'max') => void;
  onPendingSizeLegacy?: (key: string, pending: boolean) => void;
};

function RevertButton({
  show,
  t,
  onClick,
}: {
  show: boolean;
  t: Translate;
  onClick: () => void;
}) {
  if (!show) return null;
  return (
    <button type="button" className="text-button" onClick={onClick}>
      {t('mpInherit')}
    </button>
  );
}

// ========================= 1. 处理方式 =========================
export function ProcessingSection({ t, value, parent, config, change }: RuleSectionProps) {
  const v = merge(parent || {}, value);
  const profiles = [parent?.profile, v.profile, ...(config.media_presets || []), ...Object.values(config.media_profiles || {})]
    .filter((p): p is ProfileRef => !!p)
    .filter((p, i, all) => all.findIndex(x => x.name === p.name && x.revision === p.revision) === i);
  const currentLimits = config.media_presets?.find(p => p.name === v.profile?.name && p.revision === v.profile?.revision)?.settings;
  const limitsText = [
    currentLimits?.max_short_edge ? `${currentLimits.max_short_edge} px` : t('maPresetNoEdge'),
    currentLimits?.max_fps ? `${currentLimits.max_fps} fps` : t('maPresetNoFps'),
  ].join(' · ');

  const update = (patch: Options) => change({ ...value, ...patch });

  return (
    <section className="settings-card" id="sec-processing">
      <CardHeading icon={Film} title={t('maCatProcessing')} />
      <div className="settings-card-body mf-stack">
        <div className="mf-grid">
          <div className="mf-field-with-revert">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-mode">{t('mfNew')}</label>
              <RevertButton show={Boolean(parent && value.mode !== undefined)} t={t} onClick={() => change(restoreOptionField(value, 'mode'))} />
            </div>
            <select
              id="field-mode"
              data-field-id="field-mode"
              className="mf-control"
              value={value.mode || ''}
              onChange={e => update({ mode: (e.target.value || undefined) as Options['mode'] })}
            >
              {parent && <option value="">{t('mpInherit')} · {t(modeKey(parent.mode))}</option>}
              {['manual', 'assess', 'automatic'].map(m => (
                <option key={m} value={m}>{t(modeKey(m))}</option>
              ))}
            </select>
            <span className="settings-inline-hint mf-size-hint">{t(`maModeDesc_${v.mode ?? 'manual'}`)}</span>
          </div>

          <div className="mf-field-with-revert">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-profile">{t('mcPreset')}</label>
              <RevertButton show={Boolean(parent && value.profile !== undefined)} t={t} onClick={() => change(restoreOptionField(value, 'profile'))} />
            </div>
            <select
              id="field-profile"
              data-field-id="field-profile"
              className="mf-control"
              value={profiles.findIndex(p => p.name === value.profile?.name && p.revision === value.profile?.revision)}
              onChange={e => {
                const p = profiles[Number(e.target.value)];
                update({ profile: p ? { name: p.name, revision: p.revision } : undefined });
              }}
            >
              {parent && <option value={-1}>{t('mpInherit')} · {parent.profile?.name}</option>}
              {profiles.map((p, i) => (
                <option key={i} value={i}>{p.name} · {p.revision.slice(0, 8)}</option>
              ))}
            </select>
            <span className="settings-inline-hint mf-size-hint">{t('maPresetLimits', { limits: limitsText })}</span>
          </div>
        </div>

        <div className="mf-toggle-card">
          <div className="mf-toggle-card-text">
            <strong>{t('mp_history')}</strong>
            <span>{t('mpHint_history')}</span>
          </div>
          {parent ? (
            <select
              id="field-history"
              data-field-id="field-history"
              className="mf-control mf-inline-select"
              value={String(value.history ?? '')}
              onChange={e => update({ history: e.target.value === '' ? undefined : e.target.value === 'true' })}
            >
              <option value="">{t('mpInherit')} · {t(parent.history ? 'mpOn' : 'mpOff')}</option>
              <option value="true">{t('mpOn')}</option>
              <option value="false">{t('mpOff')}</option>
            </select>
          ) : (
            <label className="settings-switch">
              <input
                type="checkbox"
                role="switch"
                aria-label={t('mp_history')}
                checked={Boolean(value.history)}
                onChange={e => update({ history: e.target.checked })}
              />
              <span className="settings-switch-track" aria-hidden="true" />
            </label>
          )}
        </div>
      </div>
    </section>
  );
}

// ========================= 2. 原片筛选 =========================
export function ScreeningSection({
  t,
  value,
  parent,
  change,
  ruleKey = 'global',
  compressedSuffixes,
  onCompressedSuffixes,
  pendingSizes = {},
  onPendingSize,
  onPendingSizeLegacy,
  compact = false,
  excludeExpanded = true,
  onToggleExclude,
}: RuleSectionProps & {
  compact?: boolean;
  excludeExpanded?: boolean;
  onToggleExclude?: () => void;
}) {
  const v = merge(parent || {}, value);
  const update = (patch: Options) => change({ ...value, ...patch });
  const size = (patch: Partial<NonNullable<Options['size']>>) => update({ size: { ...value.size, ...patch } });
  const excludeTermsInvalid = !validTermList(value.exclude_terms);
  const isClearingInheritedTerms = Boolean(parent && value.exclude_terms === '');
  const suffixListInvalid = !parent && !validTermList(compressedSuffixes);
  const displayedCompressedSuffixes = compressedSuffixes === undefined ? DEFAULT_COMPRESSED_SUFFIXES : compressedSuffixes;
  const autoExamples = buildAutoRecognizedExamples(t('mpSavePreviewFile'), v);
  const showExclude = !compact || excludeExpanded;
  const minKey = pendingSizeKey(ruleKey, 'min');
  const maxKey = pendingSizeKey(ruleKey, 'max');

  return (
    <section className="settings-card" id="sec-screening">
      <CardHeading icon={Filter} title={t('mfFilters')}>
        {compact && onToggleExclude ? (
          <button type="button" className="text-button mf-collapse-btn" onClick={onToggleExclude}>
            {excludeExpanded ? t('maExcludeHide') : t('maExcludeShow')}
            {excludeExpanded ? <ChevronUp size={15} /> : <ChevronDown size={15} />}
          </button>
        ) : null}
      </CardHeading>

      <div className="settings-card-body mf-stack">
        <div className="mf-grid-3">
          <div className="mf-field-with-revert">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-extension">{t('mpFormat')}</label>
              <RevertButton show={Boolean(parent && value.extension !== undefined)} t={t} onClick={() => change(restoreOptionField(value, 'extension'))} />
            </div>
            <select
              id="field-extension"
              data-field-id="field-extension"
              className="mf-control"
              value={value.extension ?? (parent ? '-' : '')}
              onChange={e => update({ extension: e.target.value === '-' ? undefined : e.target.value })}
            >
              {parent && <option value="-">{t('mpInherit')} · {parent.extension?.toUpperCase() || 'MOV + MP4'}</option>}
              <option value="">MOV + MP4</option>
              <option value="mov">MOV</option>
              <option value="mp4">MP4</option>
            </select>
          </div>

          <SizeField
            id="field-min-size"
            t={t}
            label={t('mfMin')}
            value={value.size?.min_bytes}
            fallback={v.size?.min_bytes}
            hasParent={Boolean(parent)}
            hint={t('mfSizeUnitHint')}
            pendingEntry={pendingSizes[minKey]}
            onPendingChange={entry => {
              onPendingSize?.(minKey, entry, 'min');
              onPendingSizeLegacy?.(minKey, Boolean(entry));
            }}
            onConfirm={min_bytes => size({ min_bytes })}
            onRestoreInherit={() => change(restoreOptionField(value, 'min_bytes'))}
          />

          <SizeField
            id="field-max-size"
            t={t}
            label={t('mfMax')}
            value={value.size?.max_bytes}
            fallback={parent?.size?.max_bytes ?? (v.size?.max_bytes === 0 ? 0 : v.size?.max_bytes)}
            allowZero
            hasParent={Boolean(parent)}
            minBoundBytes={v.size?.min_bytes}
            hint={t('mfMaxZeroHint')}
            pendingEntry={pendingSizes[maxKey]}
            onPendingChange={entry => {
              onPendingSize?.(maxKey, entry, 'max');
              onPendingSizeLegacy?.(maxKey, Boolean(entry));
            }}
            onConfirm={max_bytes => size({ max_bytes })}
            onRestoreInherit={() => change(restoreOptionField(value, 'max_bytes'))}
          />
        </div>

        {compact && !excludeExpanded ? (
          <div className="mf-summary-strip">
            <span className="settings-inline-hint">{t('maAutoSkipLabel')}</span>
            {autoExamples.slice(0, 2).map(name => (
              <span className="mf-readonly-chip" key={name}>{name}</span>
            ))}
            <span className="settings-inline-hint mf-summary-strip-end">
              {t('maExcludeSummary', {
                terms: v.exclude_terms?.trim() || (parent ? t('mpExcludeClearedPlaceholder') : t('maEmptyValue')),
              })}
            </span>
          </div>
        ) : null}

        {showExclude ? (
          <>
            <div className="mf-terms-field">
              <div className="mf-size-label-row">
                <label className="mf-size-label" htmlFor="field-exclude-terms">{t('mpExcludeTerms')}</label>
                {parent ? (
                  <span className="mf-inline-btns">
                    {value.exclude_terms !== '' ? (
                      <button type="button" className="text-button" onClick={() => update({ exclude_terms: '' })}>
                        {t('mpExcludeClearInherit')}
                      </button>
                    ) : null}
                    {value.exclude_terms !== undefined ? (
                      <button type="button" className="text-button" onClick={() => update({ exclude_terms: undefined })}>
                        {t('mpInherit')}
                      </button>
                    ) : null}
                  </span>
                ) : null}
              </div>
              <TagListField
                id="field-exclude-terms"
                label={t('mpExcludeTerms')}
                value={parent && value.exclude_terms === undefined ? (parent.exclude_terms ?? '') : (value.exclude_terms ?? '')}
                placeholder={isClearingInheritedTerms ? t('mpExcludeClearedPlaceholder') : t('mpExcludeTermsPlaceholder')}
                invalid={excludeTermsInvalid}
                onChange={next => update({ exclude_terms: next })}
              />
              {excludeTermsInvalid ? (
                <p className="mf-size-feedback is-error" role="alert">{t('mpTermListInvalid')}</p>
              ) : isClearingInheritedTerms ? (
                <p className="settings-inline-hint mf-size-hint">{t('mpExcludeClearedHint')}</p>
              ) : (
                <p className="settings-inline-hint mf-size-hint">{t('mpExcludeTermsHint')}</p>
              )}
            </div>

            {value.exclude ? (
              <div className="mp-legacy-box" role="note">
                <div className="mp-legacy-box-body">
                  <strong>{t('mpLegacyExcludeTitle')}</strong>
                  <span>{t('mpLegacyExcludeHint', { value: value.exclude })}</span>
                </div>
                <button
                  type="button"
                  className="button"
                  onClick={() => update({
                    exclude_terms: mergeExcludeTerms(value.exclude_terms, value.exclude),
                    exclude: '',
                  })}
                >
                  {t('mpLegacyExcludeConvert')}
                </button>
              </div>
            ) : null}

            <div className="mf-terms-field">
              <div className="mf-size-label-row">
                <span className="mf-size-label">{t('maAutoRecognizedTitle')}</span>
                <StatusBadge>
                  <Lock size={11} aria-hidden="true" />
                  {t('maReadonlyBadge')}
                </StatusBadge>
              </div>
              <div className="mf-readonly-box">
                {autoExamples.map(name => (
                  <span className="mf-readonly-chip" key={name}>{name}</span>
                ))}
              </div>
              <p className="settings-inline-hint mf-size-hint">{t('maAutoRecognizedHint')}</p>
            </div>

            {!parent && onCompressedSuffixes ? (
              <div className="mf-terms-field mp-compressed-suffixes">
                <div className="mf-size-label-row">
                  <label className="mf-size-label" htmlFor="field-compressed-suffixes">{t('mpCompressedSuffixes')}</label>
                  <span className="mf-inline-btns">
                    {compressedSuffixes !== '' ? (
                      <button type="button" className="text-button" onClick={() => onCompressedSuffixes('')}>
                        {t('mpCompressedSuffixesDisable')}
                      </button>
                    ) : null}
                    {compressedSuffixes !== undefined ? (
                      <button type="button" className="text-button" onClick={() => onCompressedSuffixes(undefined)}>
                        {t('mpCompressedSuffixesReset')}
                      </button>
                    ) : null}
                  </span>
                </div>
                <TagListField
                  id="field-compressed-suffixes"
                  label={t('mpCompressedSuffixes')}
                  value={displayedCompressedSuffixes}
                  placeholder={DEFAULT_COMPRESSED_SUFFIXES}
                  invalid={suffixListInvalid}
                  onChange={next => onCompressedSuffixes(next)}
                />
                {suffixListInvalid ? (
                  <p className="mf-size-feedback is-error" role="alert">{t('mpTermListInvalid')}</p>
                ) : (
                  <p className="settings-inline-hint mf-size-hint">
                    {compressedSuffixes === '' ? t('mpCompressedSuffixesDisabledHint') : t('mpCompressedSuffixesHint')}
                  </p>
                )}
              </div>
            ) : null}
          </>
        ) : null}
      </div>
    </section>
  );
}

// ========================= 3. 压缩条件（默认完整展开） =========================
export function CriteriaSection({ t, value, parent, config, change }: RuleSectionProps) {
  const v = merge(parent || {}, value);
  const settings = config.media_presets?.find(p => p.revision === v.profile?.revision && p.name === v.profile?.name)?.settings;
  const supported = supportedTriggerMask(settings);
  const criteria = v.criteria || { ...defaults, triggers: supported };
  const rateMbps = v.size?.skip_bitrate_bps ? v.size.skip_bitrate_bps / 1e6 : 8;
  const conflict = hasCriteriaPresetConflict(criteria, settings);
  const noTrigger = criteria.match !== 'eligible' && !criteria.triggers;
  const update = (patch: Options) => change({ ...value, ...patch });
  const setCriteria = (next: typeof criteria) => update({ criteria: next });

  return (
    <section className="settings-card" id="sec-criteria">
      <CardHeading
        icon={SlidersHorizontal}
        title={t('mpWhen')}
        description={parent && !value.criteria ? t('mpInherit') : undefined}
      >
        <div className="mf-inline-btns">
          <RevertButton
            show={Boolean(parent && (value.criteria !== undefined || value.size?.skip_bitrate_bps !== undefined))}
            t={t}
            onClick={() => change(restoreOptionField(value, 'criteria_group'))}
          />
          {!parent && value.criteria ? (
            <button type="button" className="text-button" onClick={() => update({ criteria: undefined })}>
              {t('mpOriginal')}
            </button>
          ) : null}
        </div>
      </CardHeading>

      <div className="settings-card-body mf-stack">
        <div className="mf-stack mf-stack-tight">
          <span className="mf-size-label">{t('maCriteriaMustMeet')}</span>
          <div className="mf-grid-3">
            {(['min_seconds', 'max_seconds'] as const).map(key => (
              <div className="mf-field-with-revert" key={key}>
                <label className="settings-inline-hint" htmlFor={`field-${key}`}>{t('mp_' + key)} · s</label>
                <input
                  id={`field-${key}`}
                  data-field-id={`field-${key}`}
                  className="mf-control"
                  type="number"
                  min={0}
                  max={604800}
                  placeholder={t('mfNoLimit')}
                  value={criteria[key] || ''}
                  onChange={e => setCriteria({ ...criteria, [key]: Number(e.target.value) })}
                />
              </div>
            ))}
            <div className="mf-field-with-revert">
              <label className="settings-inline-hint" htmlFor="field-codec">{t('mpCodec')}</label>
              <select
                id="field-codec"
                data-field-id="field-codec"
                className="mf-control"
                value={criteria.codec || ''}
                onChange={e => setCriteria({ ...criteria, codec: e.target.value })}
              >
                <option value="">H.264 + HEVC</option>
                <option value="h264">H.264</option>
                <option value="hevc">HEVC</option>
              </select>
            </div>
          </div>

          <div className="mf-grid">
            <div className="mf-field-with-revert">
              <label className="settings-inline-hint" htmlFor="field-rate-role">{t('mpRate')}</label>
              <select
                id="field-rate-role"
                data-field-id="field-rate-role"
                className="mf-control"
                value={criteria.rate}
                onChange={e => setCriteria(updateRateRole(criteria, e.target.value as RateRole))}
              >
                {(['ignore', 'required', 'trigger'] as RateRole[]).map(x => (
                  <option key={x} value={x}>{t('mpRate_' + x)}</option>
                ))}
              </select>
            </div>
            {criteria.rate !== 'ignore' ? (
              <div className="mf-field-with-revert">
                <label className="settings-inline-hint" htmlFor="field-bitrate">{t('mpThreshold')}</label>
                <div className="mf-composite">
                  <input
                    id="field-bitrate"
                    data-field-id="field-bitrate"
                    type="number"
                    min={0.1}
                    step="any"
                    value={v.size?.skip_bitrate_bps ? v.size.skip_bitrate_bps / 1e6 : ''}
                    placeholder="8"
                    onChange={e => {
                      const raw = e.target.value;
                      const num = Number(raw);
                      update({
                        size: {
                          ...value.size,
                          skip_bitrate_bps: raw === '' ? undefined : num > 0 ? Math.round(num * 1e6) : -1,
                        },
                      });
                    }}
                  />
                  <span className="mf-composite-addon">Mbps</span>
                </div>
              </div>
            ) : null}
          </div>
        </div>

        <div className="mf-stack mf-stack-tight" id="field-criteria" data-field-id="field-criteria">
          <div className="mf-size-label-row">
            <span className="mf-size-label">{t('mpTrigger')}</span>
            <div className="mf-seg" role="radiogroup" aria-label={t('mpTrigger')}>
              {(['any', 'all', 'eligible'] as MatchMode[]).map(mode => (
                <button
                  key={mode}
                  type="button"
                  role="radio"
                  aria-checked={criteria.match === mode}
                  className={criteria.match === mode ? 'active' : ''}
                  onClick={() => setCriteria(updateMatchMode(criteria, mode))}
                >
                  {t('mpMatch_' + mode)}
                </button>
              ))}
            </div>
          </div>

          {criteria.match === 'eligible' ? (
            <p className="settings-inline-hint">{t('maTrigEligibleNote')}</p>
          ) : (
            <>
              <div className="mf-grid" id="field-triggers" data-field-id="field-triggers">
                {criteria.rate === 'trigger' ? (
                  <label className={`mf-check-card${(criteria.triggers || 0) & 1 ? ' is-checked' : ''}`}>
                    <input
                      type="checkbox"
                      checked={Boolean((criteria.triggers || 0) & 1)}
                      onChange={() => setCriteria(toggleTriggerBit(criteria, 1))}
                    />
                    <span>{t('maTrigBitrate', { n: rateMbps })}</span>
                  </label>
                ) : null}
                {(
                  [
                    [2, t('maTrigShortEdge', { n: settings?.max_short_edge ?? 1080 })],
                    [4, t('maTrigFps', { n: settings?.max_fps ?? 30 })],
                    [8, t('mpBit_8')],
                  ] as const
                ).map(([bit, label]) => {
                  const isSupported = Boolean(supported & bit);
                  const checked = Boolean((criteria.triggers || 0) & bit);
                  const disabled = !isSupported && !checked;
                  return (
                    <label
                      key={bit}
                      className={`mf-check-card${checked ? ' is-checked' : ''}${disabled ? ' is-disabled' : ''}`}
                    >
                      <input
                        type="checkbox"
                        disabled={disabled}
                        checked={checked}
                        onChange={() => setCriteria(toggleTriggerBit(criteria, bit))}
                      />
                      <span>{label}</span>
                    </label>
                  );
                })}
              </div>
              {criteria.rate === 'required' ? (
                <p className="settings-inline-hint">{t('maTrigBitrateHardNote')}</p>
              ) : null}
              {conflict ? (
                <div className="mp-legacy-box" role="alert">
                  <div className="mp-legacy-box-body">
                    <span>{t('mpUnavailable')}</span>
                  </div>
                  <button
                    type="button"
                    className="button"
                    onClick={() => setCriteria({ ...criteria, triggers: (criteria.triggers || 0) & supported })}
                  >
                    {t('mpOriginal')}
                  </button>
                </div>
              ) : null}
              {noTrigger ? (
                <p className="mf-size-feedback is-error" role="alert">{t('mpNoTrigger')}</p>
              ) : null}
            </>
          )}
        </div>

        <div className="mf-sentence-box">{describeCriteriaSummary(criteria, v, settings, t)}</div>

        <div className="mf-toggle-card">
          <div className="mf-toggle-card-text">
            <strong>{t('mp_early')}</strong>
            <span>{t('mpHint_early')}</span>
          </div>
          {parent ? (
            <select
              id="field-early"
              data-field-id="field-early"
              className="mf-control mf-inline-select"
              value={String(value.early ?? '')}
              onChange={e => update({ early: e.target.value === '' ? undefined : e.target.value === 'true' })}
            >
              <option value="">{t('mpInherit')} · {t(parent.early ? 'mpOn' : 'mpOff')}</option>
              <option value="true">{t('mpOn')}</option>
              <option value="false">{t('mpOff')}</option>
            </select>
          ) : (
            <label className="settings-switch">
              <input
                type="checkbox"
                role="switch"
                aria-label={t('mp_early')}
                checked={Boolean(value.early)}
                onChange={e => update({ early: e.target.checked })}
              />
              <span className="settings-switch-track" aria-hidden="true" />
            </label>
          )}
        </div>
      </div>
    </section>
  );
}

// ========================= 4. 成品保存 =========================
export function OutputSaveSection({
  t,
  value,
  parent,
  change,
  rootId,
  rootLabel,
  folderDirectory,
  volumeId,
  pickerRootId,
}: RuleSectionProps) {
  const [pickingDir, setPickingDir] = useState(false);
  const v = merge(parent || {}, value);
  const update = (patch: Options) => change({ ...value, ...patch });
  const currentOwnMode = ownSaveMode(value);
  const parentEffectiveMode = parent ? effectiveSaveMode(parent) : undefined;
  const activeSaveMode = effectiveSaveMode(v);
  const activeSaveDir = value.save_directory !== undefined ? value.save_directory : parent?.save_directory;
  const saveDirInvalid = activeSaveMode === 'directory' && !validSaveDirectory(activeSaveDir);
  const canBrowseSaveDir = Boolean(volumeId && (pickerRootId || rootId));
  const previewFull = buildOutputPreviewPath(v, t('mpSavePreviewFile'), t, rootLabel, folderDirectory);

  function setSaveModeSelection(raw: string) {
    if (raw === '') {
      change(restoreOptionField(value, 'save_group'));
      return;
    }
    update({ save_mode: raw as SaveMode, auto_save_source: undefined });
  }

  return (
    <section className="settings-card" id="sec-output">
      <CardHeading icon={FolderOpen} title={t('mpSaveSection')} description={t('mpSaveSectionHint')} />
      <div className="settings-card-body mf-stack">
        <div className="mf-grid">
          <div className="mf-field-with-revert">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-save-mode">{t('mpSaveMode')}</label>
              <RevertButton
                show={Boolean(parent && (value.save_mode !== undefined || value.auto_save_source !== undefined || value.save_directory !== undefined))}
                t={t}
                onClick={() => change(restoreOptionField(value, 'save_group'))}
              />
            </div>
            <select
              id="field-save-mode"
              data-field-id="field-save-mode"
              className="mf-control"
              aria-label={t('mpSaveMode')}
              value={parent ? (currentOwnMode ?? '') : activeSaveMode}
              onChange={e => setSaveModeSelection(e.target.value)}
            >
              {parent ? (
                <option value="">{t('mpInherit')} · {t(saveModeKey(parentEffectiveMode))}</option>
              ) : null}
              <option value="stage">{t('mpSaveMode_stage')}</option>
              <option value="source">{t('mpSaveMode_source')}</option>
              <option value="directory">{t('mpSaveMode_directory')}</option>
            </select>
          </div>

          <div className="mf-field-with-revert">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-suffix">{t('mpSuffix')}</label>
              <RevertButton show={Boolean(parent && (value.suffix !== undefined || value.naming !== undefined))} t={t} onClick={() => change(restoreOptionField(value, 'suffix'))} />
            </div>
            <input
              id="field-suffix"
              data-field-id="field-suffix"
              className="mf-control"
              type="text"
              value={value.suffix ?? ''}
              placeholder={effectiveOutputSuffix(v)}
              onChange={e => {
                const raw = e.target.value;
                update({ suffix: raw, naming: raw.trim() ? true : value.naming });
              }}
            />
          </div>
        </div>

        {activeSaveMode === 'directory' ? (
          <div className="mf-terms-field">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-save-dir">{t('mpSaveDir')}</label>
              <RevertButton show={Boolean(parent && value.save_directory !== undefined)} t={t} onClick={() => update({ save_directory: undefined })} />
            </div>
            <div className="mf-save-dir-row">
              <input
                id="field-save-dir"
                data-field-id="field-save-dir"
                className="mf-control"
                type="text"
                aria-label={t('mpSaveDir')}
                aria-invalid={saveDirInvalid || undefined}
                value={value.save_directory ?? ''}
                placeholder={parent?.save_directory || '.'}
                onChange={e => update({ save_directory: e.target.value })}
              />
              {canBrowseSaveDir ? (
                <button type="button" className="button" onClick={() => setPickingDir(true)}>
                  <FolderOpen size={15} aria-hidden="true" />
                  {t('settingsBrowseFolders')}
                </button>
              ) : null}
            </div>
            {saveDirInvalid ? (
              <p className="mf-size-feedback is-error" role="alert">{t('mpSaveDirInvalid')}</p>
            ) : (
              <p className="settings-inline-hint mf-size-hint">{t('mpSaveDirHint')}</p>
            )}
            {pickingDir && canBrowseSaveDir && volumeId ? (
              <FolderPicker
                t={t}
                volume={volumeId}
                choice={{ id: pickerRootId || rootId || '', label: rootLabel || rootId || '', path: rootLabel || rootId || '' }}
                sourceBase="."
                initial={validSaveDirectory(value.save_directory) ? value.save_directory : '.'}
                onSelect={loc => {
                  update({ save_directory: loc.directory || '.' });
                  setPickingDir(false);
                }}
                onClose={() => setPickingDir(false)}
              />
            ) : null}
          </div>
        ) : null}

        <div className="mp-save-preview" role="status">
          <strong>{t('mpSavePreviewLabel')}</strong>
          <code>{previewFull}</code>
          <span>{t('mpSaveNoApproveHint')}</span>
        </div>

        {value.destination ? (
          <div className="mp-legacy-box" role="note">
            <div className="mp-legacy-box-body">
              <strong>{t('mpLegacyDestinationTitle')}</strong>
              <span>{t('mpLegacyDestinationHint', { value: value.destination })}</span>
            </div>
          </div>
        ) : null}

        <div className="mf-toggle-card">
          <div className="mf-toggle-card-text">
            <strong>{t('mp_saving')}</strong>
            <span>{t('mpHint_saving')}</span>
          </div>
          {parent ? (
            <select
              id="field-saving"
              data-field-id="field-saving"
              className="mf-control mf-inline-select"
              value={String(value.saving ?? '')}
              onChange={e => update({ saving: e.target.value === '' ? undefined : e.target.value === 'true' })}
            >
              <option value="">{t('mpInherit')} · {t(parent.saving ? 'mpOn' : 'mpOff')}</option>
              <option value="true">{t('mpOn')}</option>
              <option value="false">{t('mpOff')}</option>
            </select>
          ) : (
            <label className="settings-switch">
              <input
                type="checkbox"
                role="switch"
                aria-label={t('mp_saving')}
                checked={Boolean(value.saving)}
                onChange={e => update({ saving: e.target.checked })}
              />
              <span className="settings-switch-track" aria-hidden="true" />
            </label>
          )}
        </div>

        {v.saving ? (
          <div className="mf-field-with-revert mf-narrow-field">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-minimum">{t('mpMinimum')}</label>
              <RevertButton show={Boolean(parent && value.minimum !== undefined)} t={t} onClick={() => change(restoreOptionField(value, 'minimum'))} />
            </div>
            <div className="mf-composite">
              <input
                id="field-minimum"
                data-field-id="field-minimum"
                type="number"
                min={0}
                max={100}
                value={value.minimum ?? ''}
                placeholder={String(parent?.minimum ?? 15)}
                onChange={e => update({ minimum: e.target.value === '' ? undefined : Number(e.target.value) })}
              />
              <span className="mf-composite-addon">%</span>
            </div>
          </div>
        ) : null}
      </div>
    </section>
  );
}

// ========================= 5. 核查与发布 =========================
export function ReviewCleanupSection({ t, value, parent, config, change }: RuleSectionProps) {
  const v = merge(parent || {}, value);
  const update = (patch: Options) => change({ ...value, ...patch });

  return (
    <section className="settings-card" id="sec-review">
      <CardHeading icon={ShieldCheck} title={t('maCatReview')} />
      <div className="settings-card-body mf-stack">
        <div className="mf-toggle-card">
          <div className="mf-toggle-card-text">
            <strong>{t('mp_notify')}</strong>
            <span>{config.media_mail ? t('mpHint_notify') : t('mpNoMail')}</span>
          </div>
          {parent ? (
            <select
              id="field-notify"
              data-field-id="field-notify"
              className="mf-control mf-inline-select"
              value={String(value.notify ?? '')}
              onChange={e => update({ notify: e.target.value === '' ? undefined : e.target.value === 'true' })}
            >
              <option value="">{t('mpInherit')} · {t(parent.notify ? 'mpOn' : 'mpOff')}</option>
              <option value="true" disabled={!config.media_mail}>{t('mpOn')}</option>
              <option value="false">{t('mpOff')}</option>
            </select>
          ) : (
            <label className="settings-switch">
              <input
                type="checkbox"
                role="switch"
                aria-label={t('mp_notify')}
                checked={Boolean(value.notify)}
                disabled={!config.media_mail && !value.notify}
                onChange={e => update({ notify: e.target.checked })}
              />
              <span className="settings-switch-track" aria-hidden="true" />
            </label>
          )}
        </div>

        {config.media_mail && v.notify ? (
          <div className="mf-grid">
            <div className="mf-field-with-revert">
              <div className="mf-size-label-row">
                <label className="mf-size-label" htmlFor="field-to">{t('mpRecipient')}</label>
                <RevertButton show={Boolean(parent && value.to !== undefined)} t={t} onClick={() => change(restoreOptionField(value, 'to'))} />
              </div>
              <input
                id="field-to"
                data-field-id="field-to"
                className="mf-control"
                type="email"
                value={v.to ?? ''}
                placeholder={config.media_mail_default ? t('mpInherit') : 'review@example.org'}
                onChange={e => update({ to: e.target.value })}
              />
            </div>
            <div className="mf-field-with-revert">
              <div className="mf-size-label-row">
                <label className="mf-size-label" htmlFor="field-events">{t('mpEvents')}</label>
                <RevertButton show={Boolean(parent && value.notify_only_issues !== undefined)} t={t} onClick={() => change(restoreOptionField(value, 'notify_only_issues'))} />
              </div>
              <select
                id="field-events"
                className="mf-control"
                value={String(Boolean(v.notify_only_issues))}
                onChange={e => update({ notify_only_issues: e.target.value === 'true' })}
              >
                <option value="false">{t('mpReady')}</option>
                <option value="true">{t('mpIssues')}</option>
              </select>
            </div>
          </div>
        ) : null}

        <div className="mf-toggle-card">
          <div className="mf-toggle-card-text">
            <strong>{t('mp_cleanup')}</strong>
            <span>{t('mpHint_cleanup')}</span>
          </div>
          {parent ? (
            <select
              id="field-cleanup"
              data-field-id="field-cleanup"
              className="mf-control mf-inline-select"
              value={String(value.cleanup ?? '')}
              onChange={e => update({ cleanup: e.target.value === '' ? undefined : e.target.value === 'true' })}
            >
              <option value="">{t('mpInherit')} · {t(parent.cleanup ? 'mpOn' : 'mpOff')}</option>
              <option value="true">{t('mpOn')}</option>
              <option value="false">{t('mpOff')}</option>
            </select>
          ) : (
            <label className="settings-switch">
              <input
                type="checkbox"
                role="switch"
                aria-label={t('mp_cleanup')}
                checked={Boolean(value.cleanup)}
                onChange={e => update({ cleanup: e.target.checked })}
              />
              <span className="settings-switch-track" aria-hidden="true" />
            </label>
          )}
        </div>

        <div className="mp-legacy-box" role="note">
          <AlertTriangle size={16} aria-hidden="true" />
          <div className="mp-legacy-box-body">
            <span>{t('maCleanupRiskNote')}</span>
          </div>
        </div>

        {v.cleanup ? (
          <div className="mf-field-with-revert mf-narrow-field">
            <div className="mf-size-label-row">
              <label className="mf-size-label" htmlFor="field-hours">{t('mpRetention')}</label>
              <RevertButton show={Boolean(parent && value.hours !== undefined)} t={t} onClick={() => change(restoreOptionField(value, 'hours'))} />
            </div>
            <div className="mf-composite">
              <input
                id="field-hours"
                data-field-id="field-hours"
                type="number"
                min={1}
                max={8760}
                value={value.hours ?? ''}
                placeholder={String(parent?.hours ?? 24)}
                onChange={e => update({ hours: e.target.value === '' ? undefined : Number(e.target.value) })}
              />
              <span className="mf-composite-addon">h</span>
            </div>
          </div>
        ) : null}
      </div>
    </section>
  );
}

/**
 * 组合导出：保留给既有单元测试直接渲染全部规则分区。
 */
export function RuleFields(props: RuleSectionProps) {
  return (
    <div className="mf-stack">
      <ProcessingSection {...props} />
      <ScreeningSection {...props} />
      <CriteriaSection {...props} />
      <OutputSaveSection {...props} />
      <ReviewCleanupSection {...props} />
    </div>
  );
}
