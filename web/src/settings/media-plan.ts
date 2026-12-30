import type { Translate } from '../i18n';
import type { SettingsResponse, MediaFilter, MediaFilters, ProfileRef } from './settings-model';
import { formatExactSizeInput, validSaveDirectory, validTermList } from './size-input';

type Mode = 'automatic' | 'assess' | 'manual';
export type SaveMode = 'stage' | 'source' | 'directory';
export type RateRole = 'ignore' | 'required' | 'trigger';
export type MatchMode = 'any' | 'all' | 'eligible';
export const DEFAULT_COMPRESSED_SUFFIXES = '_压缩,-压缩,_compressed,-compressed';
export const DEFAULT_OUTPUT_SUFFIX = ' · NFM';

export type Criteria = {
  min_seconds?: number; max_seconds?: number; codec?: string;
  rate: string; match: string; triggers?: number;
};
export type Options = {
  mode?: Mode; profile?: ProfileRef; size?: MediaFilter; extension?: string;
  exclude?: string; exclude_terms?: string;
  criteria?: Criteria; history?: boolean; early?: boolean; saving?: boolean; minimum?: number;
  naming?: boolean; destination?: string; suffix?: string; auto_save_source?: boolean;
  save_mode?: SaveMode; save_directory?: string;
  cleanup?: boolean; hours?: number;
  notify?: boolean; to?: string; notify_only_issues?: boolean;
};
export type Folder = { root: string; directory: string; options: Options };
export type MediaPlan = {
  aggregate?: boolean; adaptive?: boolean; floor?: number; ceiling?: number; busy?: number; cool?: number;
  global: Options; folders?: Folder[];
};
export type PresetLimits = { max_short_edge?: number; max_fps?: number };
export type PendingSizeEntry = { text: string; error?: string; field: 'min' | 'max'; scopeKey: string };
export type InheritanceDiffItem = {
  key: string;
  fieldId: string;
  labelKey: string;
  parentValue: string;
  ownValue: string;
};
export type ScopeValidationIssue = {
  id: string;
  scopeKey: string;
  fieldId: string;
  messageKey: string;
  messageParams?: Record<string, string | number>;
};

export const defaults: Criteria = { match: 'any', rate: 'trigger', triggers: 15 };
export const modeKey = (v?: string) => v === 'automatic' ? 'mfAutomatic' : v === 'assess' ? 'mfAssess' : 'mfHold';
export const modeShortKey = (v?: string) => v === 'automatic' ? 'maModeShort_automatic' : v === 'assess' ? 'maModeShort_assess' : 'maModeShort_manual';
export const saveModeKey = (v?: SaveMode) =>
  v === 'source' ? 'mpSaveMode_source' : v === 'directory' ? 'mpSaveMode_directory' : 'mpSaveMode_stage';
export const saveModeShortKey = (v?: SaveMode) =>
  v === 'source' ? 'maSaveShort_source' : v === 'directory' ? 'maSaveShort_directory' : 'maSaveShort_stage';
export const scope = (c: SettingsResponse, id: string) => c.managed_recordings?.[id] || c.media_bases?.[id]?.directory || '.';
export const inside = (a: string, b: string) => a === '.' || b === a || b.startsWith(a + '/');
export const combine = (a: string, b: string) => !b || b === '.' ? a : a === '.' ? b : a + '/' + b;
const present = <T extends object>(v: T): T => Object.fromEntries(Object.entries(v).filter(([, x]) => x !== undefined)) as T;

export function folderScopeKey(root: string, directory: string): string {
  return JSON.stringify([root, directory]);
}

export function pendingSizeKey(scopeKey: string, field: 'min' | 'max'): string {
  return `${scopeKey}:${field}`;
}

/**
 * 提取单层自身定义的保存方式：先取显式 save_mode，再兼容旧 auto_save_source，均缺省时返回 undefined（继承）。
 * 绝不将旧 destination 静默升级为自动保存目标。
 */
export function ownSaveMode(o?: Options): SaveMode | undefined {
  if (!o) return undefined;
  if (o.save_mode) return o.save_mode;
  if (o.auto_save_source === true) return 'source';
  if (o.auto_save_source === false) return 'stage';
  return undefined;
}

export function effectiveSaveMode(o?: Options): SaveMode {
  return ownSaveMode(o) ?? 'stage';
}

export function effectiveOutputSuffix(o?: Options): string {
  return o?.naming && o.suffix ? o.suffix : DEFAULT_OUTPUT_SUFFIX;
}

export function merge(a: Options, b: Options): Options {
  const merged: Options = {
    ...a,
    ...present(b),
    size: { ...a.size, ...present(b.size || {}) },
  };
  const explicitB = ownSaveMode(b);
  const explicitA = ownSaveMode(a);
  if (explicitB !== undefined) {
    merged.save_mode = explicitB;
  } else if (explicitA !== undefined) {
    merged.save_mode = explicitA;
  }
  return merged;
}

export function resolve(plan: MediaPlan, root: string, name: string, except?: Folder) {
  return (plan.folders || []).filter(f => f !== except && f.root === root && inside(f.directory, name))
    .sort((a, b) => (a.directory === '.' ? 0 : a.directory.length) - (b.directory === '.' ? 0 : b.directory.length))
    .reduce((v, item) => merge(v, item.options), plan.global);
}

export function supportedTriggerMask(limits?: PresetLimits): number {
  return 9 | (!limits || limits.max_short_edge ? 2 : 0) | (!limits || limits.max_fps ? 4 : 0);
}

export function hasCriteriaPresetConflict(criteria?: Criteria, limits?: PresetLimits): boolean {
  if (!criteria || criteria.match === 'eligible') return false;
  const supported = supportedTriggerMask(limits);
  return ((criteria.triggers || 0) & ~supported) !== 0;
}

export function updateRateRole(criteria: Criteria, nextRate: RateRole): Criteria {
  const withoutBit1 = (criteria.triggers || 0) & ~1;
  const triggers = nextRate === 'trigger' ? withoutBit1 | 1 : withoutBit1;
  const match = nextRate === 'trigger' && criteria.match === 'eligible' ? 'any' : criteria.match;
  return { ...criteria, rate: nextRate, triggers, match };
}

export function updateMatchMode(criteria: Criteria, nextMatch: MatchMode): Criteria {
  if (nextMatch === 'eligible') {
    return {
      ...criteria,
      match: 'eligible',
      rate: criteria.rate === 'trigger' ? 'ignore' : criteria.rate,
      triggers: 0,
    };
  }
  return { ...criteria, match: nextMatch };
}

export function toggleTriggerBit(criteria: Criteria, bit: number): Criteria {
  const nextTriggers = (criteria.triggers || 0) ^ bit;
  if (bit === 1) {
    return {
      ...criteria,
      triggers: nextTriggers,
      rate: nextTriggers & 1 ? 'trigger' : criteria.rate === 'trigger' ? 'ignore' : criteria.rate,
    };
  }
  return { ...criteria, triggers: nextTriggers };
}

/**
 * 仅依据内置 ` · NFM`（保留中点前空格）与当前生效自定义后缀生成只读示例，
 * 绝不混入全局补充后缀 `compressed_suffixes`。
 */
export function buildAutoRecognizedExamples(sampleSource: string, o?: Options): string[] {
  const stem = sampleSource.replace(/\.[^.]+$/, '');
  const suffixes = [DEFAULT_OUTPUT_SUFFIX];
  const custom = effectiveOutputSuffix(o);
  if (custom && custom !== DEFAULT_OUTPUT_SUFFIX) {
    suffixes.push(custom);
  }
  const seen = new Set<string>();
  const examples: string[] = [];
  for (const s of suffixes) {
    for (const candidate of [`${stem}${s}.mp4`, `${stem}${s} (1).mp4`]) {
      if (seen.has(candidate)) continue;
      seen.add(candidate);
      examples.push(candidate);
    }
  }
  return examples;
}

export function restoreOptionField(options: Options, key: string): Options {
  const next: Options = { ...options };
  if (key === 'min_bytes' || key === 'max_bytes' || key === 'skip_bitrate_bps') {
    if (next.size) {
      const nextSize = { ...next.size };
      delete nextSize[key];
      if (Object.keys(nextSize).length > 0) next.size = nextSize;
      else delete next.size;
    }
    return next;
  }
  if (key === 'suffix') delete next.naming;
  if (key === 'save_mode' || key === 'save_group') {
    delete next.save_mode;
    delete next.save_directory;
    delete next.auto_save_source;
    return next;
  }
  if (key === 'criteria_group') {
    delete next.criteria;
    if (next.size) {
      const nextSize = { ...next.size };
      delete nextSize.skip_bitrate_bps;
      if (Object.keys(nextSize).length > 0) next.size = nextSize;
      else delete next.size;
    }
    return next;
  }
  delete (next as Record<string, unknown>)[key];
  return next;
}

export function describeSaveTarget(o: Options | undefined, rootLabel: string | undefined, t: Translate): string {
  const mode = effectiveSaveMode(o);
  if (mode === 'stage') return t('maSaveShort_stage');
  if (mode === 'source') return t('maSaveShort_source');
  const dir = (o?.save_directory ?? '').trim() || '.';
  if (!rootLabel) return dir === '.' ? t('maSaveShort_directory') : dir;
  return dir === '.' ? rootLabel : `${rootLabel} / ${dir}`;
}

export function buildOutputPreviewPath(
  o: Options | undefined,
  sampleFile: string,
  t: Translate,
  rootLabel?: string,
  folderDirectory?: string,
): string {
  const suffix = effectiveOutputSuffix(o);
  const fileName = `${sampleFile}${suffix}.mp4`;
  const mode = effectiveSaveMode(o);
  if (mode === 'stage') {
    return t('maPreviewStagePath', { file: fileName });
  }
  if (mode === 'source') {
    if (rootLabel && folderDirectory && folderDirectory !== '.') {
      return `${rootLabel}/${folderDirectory}/${fileName}`;
    }
    if (rootLabel) return `${rootLabel}/${fileName}`;
    return fileName;
  }
  const dir = (o?.save_directory ?? '').trim();
  if (!dir || dir === '.') {
    return rootLabel ? `${rootLabel}/${fileName}` : fileName;
  }
  return rootLabel ? `${rootLabel}/${dir}/${fileName}` : `${dir}/${fileName}`;
}

export function describeCriteriaSummary(
  criteria: Criteria,
  effective: Options,
  limits: PresetLimits | undefined,
  t: Translate,
): string {
  const hardParts: string[] = [];
  if (criteria.min_seconds && criteria.min_seconds > 0) hardParts.push(t('maSentMinSec', { n: criteria.min_seconds }));
  if (criteria.max_seconds && criteria.max_seconds > 0) hardParts.push(t('maSentMaxSec', { n: criteria.max_seconds }));
  if (criteria.codec) hardParts.push(criteria.codec === 'h264' ? 'H.264' : 'HEVC');
  const rateMbps = effective.size?.skip_bitrate_bps ? effective.size.skip_bitrate_bps / 1e6 : 0;
  if (criteria.rate === 'required' && rateMbps > 0) hardParts.push(t('maSentRateReq', { n: rateMbps }));

  const hardText = hardParts.length ? hardParts.join('、') : t('maSentNoHard');
  if (criteria.match === 'eligible') {
    return t('maSentEligible', { hard: hardText });
  }
  const triggerParts: string[] = [];
  const tBits = criteria.triggers || 0;
  if (tBits & 1 && rateMbps > 0) triggerParts.push(t('maTrigBitrate', { n: rateMbps }));
  if (tBits & 2) triggerParts.push(t('maTrigShortEdge', { n: limits?.max_short_edge ?? 1080 }));
  if (tBits & 4) triggerParts.push(t('maTrigFps', { n: limits?.max_fps ?? 30 }));
  if (tBits & 8) triggerParts.push(t('mpBit_8'));
  if (!triggerParts.length) return t('mpNoTrigger');
  const joiner = criteria.match === 'all' ? t('maSentJoinAll') : t('maSentJoinAny');
  return t('maSentTriggers', { hard: hardText, triggers: triggerParts.join(joiner) });
}

export function collectInheritanceDiffs(
  parent: Options,
  effective: Options,
  own: Options,
  ctx: { t: Translate; rootLabel?: string; presets?: (ProfileRef & { settings?: PresetLimits })[] },
): InheritanceDiffItem[] {
  const { t, rootLabel, presets } = ctx;
  const diffs: InheritanceDiffItem[] = [];
  const presetName = (ref?: ProfileRef) => {
    if (!ref) return '—';
    const found = presets?.find(p => p.name === ref.name && p.revision === ref.revision);
    if (!found) return ref.name;
    const parts = [ref.name];
    if (found.settings?.max_short_edge) parts.push(`${found.settings.max_short_edge} px`);
    if (found.settings?.max_fps) parts.push(`${found.settings.max_fps} fps`);
    return parts.join(' · ');
  };

  if (own.mode !== undefined && own.mode !== parent.mode) {
    diffs.push({
      key: 'mode',
      fieldId: 'field-mode',
      labelKey: 'mfNew',
      parentValue: t(modeShortKey(parent.mode)),
      ownValue: t(modeShortKey(effective.mode)),
    });
  }
  if (
    own.profile !== undefined &&
    (own.profile.name !== parent.profile?.name || own.profile.revision !== parent.profile?.revision)
  ) {
    diffs.push({
      key: 'profile',
      fieldId: 'field-profile',
      labelKey: 'mcPreset',
      parentValue: presetName(parent.profile),
      ownValue: presetName(effective.profile),
    });
  }
  if (own.history !== undefined && own.history !== parent.history) {
    diffs.push({
      key: 'history',
      fieldId: 'field-history',
      labelKey: 'mp_history',
      parentValue: t(parent.history ? 'mpOn' : 'mpOff'),
      ownValue: t(effective.history ? 'mpOn' : 'mpOff'),
    });
  }
  if (own.extension !== undefined && own.extension !== parent.extension) {
    diffs.push({
      key: 'extension',
      fieldId: 'field-extension',
      labelKey: 'mpFormat',
      parentValue: parent.extension?.toUpperCase() || 'MOV + MP4',
      ownValue: effective.extension?.toUpperCase() || 'MOV + MP4',
    });
  }
  if (own.size?.min_bytes !== undefined && own.size.min_bytes !== parent.size?.min_bytes) {
    diffs.push({
      key: 'min_bytes',
      fieldId: 'field-min-size',
      labelKey: 'mfMin',
      parentValue: parent.size?.min_bytes !== undefined ? formatExactSizeInput(parent.size.min_bytes) : '—',
      ownValue: formatExactSizeInput(effective.size?.min_bytes),
    });
  }
  if (own.size?.max_bytes !== undefined && own.size.max_bytes !== parent.size?.max_bytes) {
    diffs.push({
      key: 'max_bytes',
      fieldId: 'field-max-size',
      labelKey: 'mfMax',
      parentValue: !parent.size?.max_bytes ? t('mfNoLimit') : formatExactSizeInput(parent.size.max_bytes),
      ownValue: !effective.size?.max_bytes ? t('mfNoLimit') : formatExactSizeInput(effective.size.max_bytes),
    });
  }
  if (own.exclude_terms !== undefined && own.exclude_terms !== parent.exclude_terms) {
    diffs.push({
      key: 'exclude_terms',
      fieldId: 'field-exclude-terms',
      labelKey: 'mpExcludeTerms',
      parentValue: parent.exclude_terms?.trim() || t('maEmptyValue'),
      ownValue: effective.exclude_terms?.trim() || t('mpExcludeClearedPlaceholder'),
    });
  }
  if (own.criteria !== undefined && JSON.stringify(own.criteria) !== JSON.stringify(parent.criteria)) {
    diffs.push({
      key: 'criteria',
      fieldId: 'field-criteria',
      labelKey: 'mpWhen',
      parentValue: t(`mpMatch_${parent.criteria?.match ?? 'any'}`),
      ownValue: t(`mpMatch_${effective.criteria?.match ?? 'any'}`),
    });
  }
  if (own.size?.skip_bitrate_bps !== undefined && own.size.skip_bitrate_bps !== parent.size?.skip_bitrate_bps) {
    diffs.push({
      key: 'skip_bitrate_bps',
      fieldId: 'field-bitrate',
      labelKey: 'mpThreshold',
      parentValue: parent.size?.skip_bitrate_bps ? `${parent.size.skip_bitrate_bps / 1e6} Mbps` : '—',
      ownValue: effective.size?.skip_bitrate_bps ? `${effective.size.skip_bitrate_bps / 1e6} Mbps` : '—',
    });
  }
  if (own.early !== undefined && own.early !== parent.early) {
    diffs.push({
      key: 'early',
      fieldId: 'field-early',
      labelKey: 'mp_early',
      parentValue: t(parent.early ? 'mpOn' : 'mpOff'),
      ownValue: t(effective.early ? 'mpOn' : 'mpOff'),
    });
  }
  const ownMode = ownSaveMode(own);
  if (
    (ownMode !== undefined && ownMode !== effectiveSaveMode(parent)) ||
    (own.save_directory !== undefined && own.save_directory !== parent.save_directory)
  ) {
    diffs.push({
      key: 'save_mode',
      fieldId: 'field-save-mode',
      labelKey: 'mpSaveMode',
      parentValue: describeSaveTarget(parent, rootLabel, t),
      ownValue: describeSaveTarget(effective, rootLabel, t),
    });
  }
  if (effectiveOutputSuffix(effective) !== effectiveOutputSuffix(parent)) {
    diffs.push({
      key: 'suffix',
      fieldId: 'field-suffix',
      labelKey: 'mpSuffix',
      parentValue: effectiveOutputSuffix(parent),
      ownValue: effectiveOutputSuffix(effective),
    });
  }
  if (own.saving !== undefined && own.saving !== parent.saving) {
    diffs.push({
      key: 'saving',
      fieldId: 'field-saving',
      labelKey: 'mp_saving',
      parentValue: t(parent.saving ? 'mpOn' : 'mpOff'),
      ownValue: t(effective.saving ? 'mpOn' : 'mpOff'),
    });
  }
  if (own.minimum !== undefined && own.minimum !== parent.minimum) {
    diffs.push({
      key: 'minimum',
      fieldId: 'field-minimum',
      labelKey: 'mpMinimum',
      parentValue: `${parent.minimum ?? 15}%`,
      ownValue: `${effective.minimum ?? 15}%`,
    });
  }
  if (own.notify !== undefined && own.notify !== parent.notify) {
    diffs.push({
      key: 'notify',
      fieldId: 'field-notify',
      labelKey: 'mp_notify',
      parentValue: t(parent.notify ? 'mpOn' : 'mpOff'),
      ownValue: t(effective.notify ? 'mpOn' : 'mpOff'),
    });
  }
  if (own.cleanup !== undefined && own.cleanup !== parent.cleanup) {
    diffs.push({
      key: 'cleanup',
      fieldId: 'field-cleanup',
      labelKey: 'mp_cleanup',
      parentValue: t(parent.cleanup ? 'mpOn' : 'mpOff'),
      ownValue: t(effective.cleanup ? 'mpOn' : 'mpOff'),
    });
  }
  if (own.hours !== undefined && own.hours !== parent.hours) {
    diffs.push({
      key: 'hours',
      fieldId: 'field-hours',
      labelKey: 'mpRetention',
      parentValue: `${parent.hours ?? 24} h`,
      ownValue: `${effective.hours ?? 24} h`,
    });
  }
  return diffs;
}

export function validateScopeIssues(
  config: SettingsResponse,
  plan: MediaPlan,
  scopeKey: string,
  effective: Options,
  own: Options,
  pendingSizes: Record<string, PendingSizeEntry>,
  compressedSuffixes?: string,
): ScopeValidationIssue[] {
  const issues: ScopeValidationIssue[] = [];
  for (const entry of Object.values(pendingSizes)) {
    if (entry.scopeKey !== scopeKey) continue;
    issues.push({
      id: `${scopeKey}-pending-${entry.field}`,
      scopeKey,
      fieldId: entry.field === 'min' ? 'field-min-size' : 'field-max-size',
      messageKey: entry.error ? (entry.error === 'max_lt_min' ? 'maErrMaxLtMin' : `mfSizeErr_${entry.error}`) : 'mfSizeUnconfirmed',
      messageParams: entry.error === 'max_lt_min' && effective.size?.min_bytes !== undefined
        ? { min: formatExactSizeInput(effective.size.min_bytes) }
        : undefined,
    });
  }

  const s = effective.size;
  if (s?.min_bytes !== undefined && (!Number.isSafeInteger(s.min_bytes) || s.min_bytes <= 0)) {
    issues.push({ id: `${scopeKey}-min`, scopeKey, fieldId: 'field-min-size', messageKey: 'mfSizeErr_must_be_positive' });
  }
  if (s?.max_bytes && s.max_bytes < (s.min_bytes || 1)) {
    issues.push({
      id: `${scopeKey}-max`,
      scopeKey,
      fieldId: 'field-max-size',
      messageKey: 'maErrMaxLtMin',
      messageParams: { min: formatExactSizeInput(s.min_bytes || 1) },
    });
  }
  if (!validTermList(own.exclude_terms)) {
    issues.push({ id: `${scopeKey}-terms`, scopeKey, fieldId: 'field-exclude-terms', messageKey: 'mpTermListInvalid' });
  }
  if (scopeKey === 'global' && !validTermList(compressedSuffixes)) {
    issues.push({ id: 'global-common', scopeKey, fieldId: 'field-compressed-suffixes', messageKey: 'mpTermListInvalid' });
  }
  const limits = config.media_presets?.find(x => x.name === effective.profile?.name && x.revision === effective.profile?.revision)?.settings;
  const a = effective.criteria;
  if (a) {
    if (a.max_seconds && a.max_seconds < (a.min_seconds || 0)) {
      issues.push({ id: `${scopeKey}-dur`, scopeKey, fieldId: 'field-max-seconds', messageKey: 'mfInvalid' });
    }
    if (a.rate !== 'ignore' && (!s?.skip_bitrate_bps || s.skip_bitrate_bps <= 0)) {
      issues.push({ id: `${scopeKey}-bps`, scopeKey, fieldId: 'field-bitrate', messageKey: 'mfInvalid' });
    }
    if (a.match !== 'eligible' && !a.triggers) {
      issues.push({ id: `${scopeKey}-trig`, scopeKey, fieldId: 'field-triggers', messageKey: 'mpNoTrigger' });
    }
    if (hasCriteriaPresetConflict(a, limits)) {
      issues.push({ id: `${scopeKey}-conflict`, scopeKey, fieldId: 'field-triggers', messageKey: 'mpUnavailable' });
    }
  }
  if (effectiveSaveMode(effective) === 'directory' && !validSaveDirectory(effective.save_directory)) {
    issues.push({ id: `${scopeKey}-dir`, scopeKey, fieldId: 'field-save-dir', messageKey: 'mpSaveDirInvalid' });
  }
  if (effective.saving && (!Number.isSafeInteger(effective.minimum ?? 15) || (effective.minimum ?? 15) < 0 || (effective.minimum ?? 15) > 100)) {
    issues.push({ id: `${scopeKey}-minpct`, scopeKey, fieldId: 'field-minimum', messageKey: 'mfInvalid' });
  }
  if (effective.cleanup && (!Number.isSafeInteger(effective.hours ?? 24) || (effective.hours ?? 24) < 1 || (effective.hours ?? 24) > 8760)) {
    issues.push({ id: `${scopeKey}-hours`, scopeKey, fieldId: 'field-hours', messageKey: 'mfInvalid' });
  }
  void plan;
  return issues;
}

export function initialPlan(c: SettingsResponse, value: MediaFilters): MediaPlan {
  if (value.plan) return value.plan;
  // A legacy automatic root must never enable new watches by implication.
  const ids = Object.keys(c.media_defaults);
  const base = Object.values(c.media_bases || {})[0];
  const size = { min_bytes: base?.min_bytes, max_bytes: base?.max_bytes ?? 0, skip_bitrate_bps: base?.skip_bitrate_bps, ...value.default };
  delete size.assess_manual;
  const global: Options = {
    mode: value.default.assess_manual ? 'assess' : 'manual',
    profile: base?.profile,
    size,
    history: true,
    notify: !!c.media_mail_default,
    cleanup: false,
  };
  const folders: Folder[] = [];
  for (const id of ids) {
    const o: Options = {};
    const old = value.roots?.[id];
    const r = c.media_bases?.[id];
    const mode = (c.settings.dispatch?.[id] || c.media_defaults[id]) === 'automatic' ? 'automatic' :
      (old?.assess_manual ?? value.default.assess_manual) ? 'assess' : 'manual';
    if (mode !== global.mode || c.settings.dispatch?.[id] || old?.assess_manual !== undefined) o.mode = mode;
    const p = c.settings.media_profiles?.[id] || r?.profile || c.media_profiles?.[id];
    if (p && (c.settings.media_profiles?.[id] || p.revision !== global.profile?.revision || p.name !== global.profile?.name)) o.profile = p;
    for (const key of ['min_bytes', 'max_bytes', 'skip_bitrate_bps'] as const) {
      const n = old?.[key] ?? value.default[key] ?? r?.[key] ?? (key === 'max_bytes' ? 0 : undefined);
      if (n !== undefined && (n !== size[key] || old?.[key] !== undefined)) (o.size ??= {})[key] = n;
    }
    if (Object.keys(o).length) folders.push({ root: id, directory: scope(c, id), options: o });
  }
  return { global, folders, aggregate: true };
}

export function validPlan(c: SettingsResponse, p?: MediaPlan) {
  if (!p) return true;
  const seen = new Set<string>();
  const range = (v: number, lo: number, hi: number) => Number.isSafeInteger(v) && v >= lo && v <= hi;
  if (p.adaptive && (!range(p.floor || 0, 1, p.ceiling || 0) || !range(p.ceiling || 0, 1, 4096)
    || !range(p.busy || 0, 1, 256) || !range(p.cool || 0, 1, 600))) return false;
  const valid = (v: Options) => {
    const s = v.size, a = v.criteria;
    if ((s?.min_bytes !== undefined && (!Number.isSafeInteger(s.min_bytes) || s.min_bytes <= 0)) ||
      (s?.skip_bitrate_bps !== undefined && (!Number.isSafeInteger(s.skip_bitrate_bps) || s.skip_bitrate_bps <= 0)) ||
      (s?.max_bytes !== undefined && (!Number.isSafeInteger(s.max_bytes) || s.max_bytes < 0)) ||
      (s?.max_bytes && s.max_bytes < (s.min_bytes || 1))) return false;
    if (!validTermList(v.exclude_terms)) return false;
    if (effectiveSaveMode(v) === 'directory' && !validSaveDirectory(v.save_directory)) return false;
    const limits = c.media_presets?.find(x => x.name === v.profile?.name && x.revision === v.profile?.revision)?.settings;
    if (limits && ((a?.triggers || 0) & 2 && !limits.max_short_edge || (a?.triggers || 0) & 4 && !limits.max_fps)) return false;
    if (v.notify && (!c.media_mail || (!v.to && !c.media_mail_default))) return false;
    if (v.cleanup && !range(v.hours ?? 24, 1, 8760) || v.saving && !range(v.minimum ?? 15, 0, 100)) return false;
    if (a && ((a.max_seconds && a.max_seconds < (a.min_seconds || 0)) ||
      (a.match !== 'eligible' && !a.triggers) || (a.rate === 'trigger') !== !!((a.triggers || 0) & 1))) return false;
    return true;
  };
  if (!valid(p.global)) return false;
  for (const f of p.folders ?? []) {
    const k = JSON.stringify([f.root, f.directory]);
    if (seen.has(k) || !validTermList(f.options.exclude_terms) || !valid(resolve(p, f.root, f.directory))) return false;
    if (ownSaveMode(f.options) === 'directory' && f.options.save_directory !== undefined && !validSaveDirectory(f.options.save_directory)) return false;
    seen.add(k);
  }
  return true;
}
