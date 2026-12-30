import { validPlan, type PendingSizeEntry } from './media-plan';
import { validTermList } from './size-input';
import type { Volume, VolumeLocation } from '../api';

export type SettingsSectionId = 'storage' | 'galleries' | 'monitoring' | 'media' | 'status' | 'accounts';
export type ConfigSectionId = Exclude<SettingsSectionId, 'accounts' | 'status'>;

export type NasStatusState = 'available' | 'stale' | 'unavailable';

export interface NasCapacity {
  total_bytes: number;
  used_bytes: number;
  available_bytes: number;
}

export interface NasVolumeReading {
  id: string;
  label?: string;
  status: NasStatusState;
  sampled_ms?: number;
  value?: NasCapacity;
}

export interface NasStatusResponse {
  scope: 'nas_host';
  sample_interval_seconds: number;
  stale_after_seconds: number;
  sampled_ms?: number;
  cpu: {
    status: NasStatusState;
    sampled_ms?: number;
    value?: { usage_percent: number };
  };
  memory: {
    status: NasStatusState;
    sampled_ms?: number;
    value?: NasCapacity & { usage_percent: number };
  };
  storage: {
    status: NasStatusState;
    sampled_ms?: number;
    value?: NasVolumeReading[];
  };
}

export interface Watch {
  mount_id: string;
  directory: string;
}

export interface StorageWatch {
  volume_id: string;
  root_id: string;
  location_directory: string;
  media_directory?: string;
  paused_media_directory?: string;
  media_rules?: { directory: string; disable_heif: boolean; disable_encoding: boolean }[];
  disable_monitoring?: boolean;
  disable_heif?: boolean;
  disable_encoding?: boolean;
  directory: string;
  jobs: boolean;
  finalize: boolean;
  media: boolean;
}

export interface WatchStatus extends StorageWatch {
  resolved_id: string;
  active_jobs: boolean;
  active_finalize: boolean;
  active_media: boolean;
  media_state?: string;
  media_reason?: string;
  finalize_reason?: string;
  binding?: string;
  watch_count?: number;
  watch_limit?: number;
  waiting_directories?:number; previous_count?:number; checked?:number; restored?:number; elapsed_ms?:number; recheck_pending?:boolean; yield_reason?:string;
}

export interface Gallery {
  id: string;
  label: string;
  root_id: string;
  directory: string;
}

export interface DirectoryRule {
  source_directory: string;
  output_directory: string;
}

export interface Registration {
  inherit_suffixes?: boolean;
  output_suffixes?: string[];
  output_directories?: DirectoryRule[];
  automatic_replacements?: DirectoryRule[];
}

export type ProfileRef={name:string;revision:string};
export interface MediaFilter {
  min_bytes?: number;
  max_bytes?: number;
  skip_bitrate_bps?: number;
  assess_manual?: boolean;
}
export interface MediaFilters {
  plan?: import('./media-plan').MediaPlan;
  default: MediaFilter;
  roots?: Record<string, MediaFilter>;
  capacity_bytes?: number;
  retain_hours?: number;
  auto_reclaim?: boolean;
  compressed_suffixes?: string;
}
export type MediaRule = Required<Omit<MediaFilter, 'assess_manual'>> & {
  dispatch?: string;
  directory: string;
  profile: ProfileRef;
};
export type WatchBudgets={root:number;total:number};
export interface SettingsValues {
  watch_budgets?:WatchBudgets;
  media_filters?: MediaFilters;
  media_profiles?: Record<string,ProfileRef>;
  share_base_url?: string;
  recording_suffixes?: string[];
  registration?: Record<string, Registration>;
  galleries?: Gallery[];
  volumes?: Volume[];
  watches?: Watch[];
  storage_watches?: StorageWatch[];
  dispatch?: Record<string, string>;
}

export interface GalleryLocation {
  root_id: string;
  volume_id: string;
  folder_id: string;
  label: string;
  base: string;
  source_base: string;
}

export function newGallery(): Gallery {
  const id = Array.from(crypto.getRandomValues(new Uint8Array(12)), byte => byte.toString(16).padStart(2, '0')).join('');
  return { id: 'g-' + id, label: '', root_id: '', directory: '' };
}

// Old configurations may expose multiple prefixes under the same root.
export function galleryLocation(choices: GalleryLocation[], gallery: Gallery) {
  const path = gallery.directory || '';
  return choices.reduce<GalleryLocation | undefined>((best, location) => {
    const base = location.base;
    if (location.root_id !== gallery.root_id || (base && path !== base && !path.startsWith(base + '/'))) return best;
    return best && best.base.length >= base.length ? best : location;
  }, undefined);
}

export interface SettingsResponse {
  gallery_locations?: GalleryLocation[];
  media_mail?: boolean;
  media_mail_default?: boolean;
  media_bases?: Record<string, MediaRule>;
  output_storage?: { capacity_bytes: number; reserve_bytes: number };
  revision: string;
  needs_restart: boolean;
  restart_available?: boolean;
  mount_sync_needed?: boolean;
  account_management?: boolean;
  settings: SettingsValues;
  share_address?: { candidate: string; active: string };
  share_ddns_available?: boolean;
  volumes: Volume[] | null;
  galleries: Gallery[] | null;
  watches: Watch[];
  roots: { id: string; label: string; path?: string; volume_id?: string }[];
  volume_folders?: Record<string, { id: string; path: string; scoped?: boolean; watchable?: boolean }[]>;
  storage_policy?: {
    can_authorize?:boolean;
    active: WatchStatus[] | null;
    quota?: { root_limit?:number; other?:number; registered:number; limit:number; system_limit:number; recommended:number; can_raise:boolean };
  };
  monitor_mounts: { id: string; root_id: string; prefix: string }[];
  media_presets?: (ProfileRef & {settings?: {max_short_edge?: number; max_fps?: number}})[];
  media_profiles?: Record<string,ProfileRef>;
  media_defaults: Record<string, string>;
  recording_defaults?: string[];
  managed_recordings?: Record<string, string>;
  registration_defaults: Record<string, Registration>;
}

export interface LocationChoice {
  id: string;
  label: string;
  path: string;
  scoped?: boolean;
  discovered?: boolean;
}

export function locationChoices(config: SettingsResponse, volumeID: string): LocationChoice[] {
  const folders = config.volume_folders?.[volumeID] ?? [];
  const choices: LocationChoice[] = folders.map(folder => ({
    ...folder, label: folder.path, discovered: !config.roots.some(root => root.id === folder.id),
  })).sort((a, b) => a.path.localeCompare(b.path, undefined, { numeric: true }));
  const current = config.volumes?.find(v => v.id === volumeID)?.locations ?? [];
  for (const root of config.roots) {
    if (choices.some(choice => choice.id === root.id)) continue;
    const existing = current.find(location => location.root_id === root.id);
    if (!existing && config.storage_policy) continue;
    if (!existing && root.volume_id && root.volume_id !== volumeID) continue;
    if (!existing && folders.length && !root.volume_id) continue;
    const label = root.label || root.id;
    const saved = existing?.directory ? undefined : existing;
    choices.push({ id: root.id, label, path: root.path ?? saved?.path ?? label });
  }
  return choices;
}

export function chooseLocation(choice?: LocationChoice, directory = ''): VolumeLocation {
  if (!choice || choice.scoped) return { root_id: '', path: '' };
  return { root_id: choice.id, directory: directory || undefined, path: [choice.path, directory].filter(Boolean).join('/') };
}

export function watchKey(w: Pick<StorageWatch, 'volume_id' | 'root_id' | 'location_directory'>) {
  return JSON.stringify([w.volume_id, w.root_id, w.location_directory]);
}

export function watchLocations(config: SettingsResponse, volumes: Volume[]) {
  return volumes.flatMap(volume => volume.locations.flatMap(loc => {
    const folder = config.volume_folders?.[volume.id]?.find(f => f.id === loc.root_id);
    if (!folder?.watchable || folder.scoped) return [];
    const source = { volume_id: volume.id, root_id: loc.root_id, location_directory: loc.directory || '' };
    const label = [volume.label || volume.id, loc.path].filter(Boolean).join('/');
    const path = [folder.path, loc.directory].filter(Boolean).join('/');
    return [{key: watchKey(source), source, choice: {id: loc.root_id, label, path}}];
  }));
}

export function activeWatch(config: SettingsResponse, watch: StorageWatch) {
  return config.storage_policy?.active?.find(actual => watchKey(actual) === watchKey(watch) &&
    actual.directory === watch.directory && (actual.media_directory || '') === (watch.media_directory || '') && actual.jobs === watch.jobs &&
    actual.finalize === watch.finalize && actual.media === watch.media &&
    JSON.stringify(actual.media_rules ?? []) === JSON.stringify(watch.media_rules ?? []) &&
    actual.paused_media_directory === watch.paused_media_directory &&
    !!actual.disable_monitoring === !!watch.disable_monitoring &&
    !!actual.disable_heif === !!watch.disable_heif &&
    !!actual.disable_encoding === !!watch.disable_encoding);
}

export function overlaps(a: string, b: string) {
  const first = a.toLowerCase();
  const second = b.toLowerCase();
  return !first || !second || first === second || first.startsWith(second + '/') || second.startsWith(first + '/');
}

export interface ValidationIssue {
  scopeKey?: string;
  section: ConfigSectionId;
  fieldId: string;
  messageKey: string;
}

export interface DirtySummary {
  sections: ConfigSectionId[];
  count: number;
  hasChanges: boolean;
  galleryEdited: boolean;
}

export function availableSections(config: SettingsResponse): SettingsSectionId[] {
  const sections: SettingsSectionId[] = ['storage', 'galleries', 'monitoring'];
  if (Object.keys(config.media_defaults).length > 0) sections.push('media');
  sections.push('status');
  if (config.account_management) sections.push('accounts');
  return sections;
}

export function effectiveSettings(config: SettingsResponse, edited: SettingsValues) {
  const volumes = edited.volumes ?? config.volumes ?? [];
  const galleries = edited.galleries ?? config.galleries ?? [];
  const watches = edited.watches ?? config.watches ?? [];

  const recordingSuffixes = edited.recording_suffixes ?? config.settings.recording_suffixes ?? config.recording_defaults ?? [];
  const registration: Record<string, Registration> = {};
  for (const [root, defaults] of Object.entries(config.registration_defaults)) {
    const rule = edited.registration?.[root]
      ?? config.settings.registration?.[root]
      ?? defaults;
    registration[root] = config.managed_recordings?.[root]
      ? { ...rule, inherit_suffixes: true, output_suffixes: recordingSuffixes } : rule;
  }

  const dispatch: Record<string, string> = {};
  for (const [root, mode] of Object.entries(config.media_defaults)) {
    dispatch[root] = edited.dispatch?.[root]
      ?? config.settings.dispatch?.[root]
      ?? mode;
  }

  const shareBaseUrl = edited.share_base_url
    ?? config.settings.share_base_url
    ?? config.share_address?.candidate
    ?? '';

  const storageWatches = edited.storage_watches ?? config.settings.storage_watches ?? [];
  return { shareBaseUrl, volumes, galleries, watches, storageWatches, recordingSuffixes, registration, dispatch };
}

function stableJson(value: unknown): string {
  if (Array.isArray(value)) {
    return '[' + value.map(stableJson).join(',') + ']';
  }
  if (value && typeof value === 'object') {
    const entries = Object.entries(value as Record<string, unknown>)
      .filter(([, entry]) => entry !== undefined)
      .sort(([a], [b]) => a.localeCompare(b));
    return '{' + entries.map(([key, entry]) => JSON.stringify(key) + ':' + stableJson(entry)).join(',') + '}';
  }
  return JSON.stringify(value);
}

function normalizeRegistration(rule: Registration | undefined, managed: boolean): Registration {
  const inherit = managed || !!rule?.inherit_suffixes;
  return {
    inherit_suffixes: inherit,
    output_suffixes: inherit ? [] : rule?.output_suffixes ?? [],
    output_directories: rule?.output_directories ?? [],
    automatic_replacements: rule?.automatic_replacements ?? [],
  };
}

export function registrationSummary(rule: Registration): { suffixes: number; manual: number; automatic: number } {
  return {
    suffixes: rule.output_suffixes?.length ?? 0,
    manual: rule.output_directories?.length ?? 0,
    automatic: rule.automatic_replacements?.length ?? 0,
  };
}

export function isShareAddressDirty(config: SettingsResponse, edited: SettingsValues): boolean {
  const baseShareUrl = config.settings.share_base_url ?? config.share_address?.candidate ?? '';
  return edited.share_base_url !== undefined && edited.share_base_url !== baseShareUrl;
}

export function isVolumesDirty(config: SettingsResponse, edited: SettingsValues): boolean {
  const baseVolumes = config.volumes ?? [];
  return edited.volumes !== undefined && stableJson(edited.volumes) !== stableJson(baseVolumes);
}

export function dirtySummary(config: SettingsResponse, edited: SettingsValues, pendingSizes: Record<string, PendingSizeEntry> = {}): DirtySummary {
  const sections = new Set<ConfigSectionId>();
  let count = 0;

  if (isShareAddressDirty(config, edited)) {
    sections.add('storage');
    count += 1;
  }

  if (isVolumesDirty(config, edited)) {
    sections.add('storage');
    count += 1;
  }

  const baseGalleries = config.galleries ?? [];
  const galleryEdited = edited.galleries !== undefined && stableJson(edited.galleries) !== stableJson(baseGalleries);
  if (galleryEdited) {
    sections.add('galleries');
    count += 1;
  }

  const watchesChanged = edited.watches !== undefined && stableJson(edited.watches) !== stableJson(config.watches);
  const storageWatchesChanged = edited.storage_watches !== undefined &&
    stableJson(edited.storage_watches) !== stableJson(config.settings.storage_watches ?? []);
  if (watchesChanged || storageWatchesChanged || (edited.watch_budgets && stableJson(edited.watch_budgets)!==stableJson(config.settings.watch_budgets))) {
    sections.add('monitoring');
    count += 1;
  }

  let registrationChanged = edited.recording_suffixes !== undefined &&
    stableJson(edited.recording_suffixes) !== stableJson(config.settings.recording_suffixes ?? config.recording_defaults ?? []);
  if (edited.registration) {
    for (const [root, defaults] of Object.entries(config.registration_defaults)) {
      if (edited.registration[root] === undefined) continue;
      const baseline = config.settings.registration?.[root] ?? defaults;
      const managed = !!config.managed_recordings?.[root];
      if (stableJson(normalizeRegistration(edited.registration[root], managed)) !== stableJson(normalizeRegistration(baseline, managed))) {
        registrationChanged = true;
        break;
      }
    }
  }
  if (registrationChanged) {
    sections.add('monitoring');
    count += 1;
  }

  let dispatchChanged = Object.entries(edited.media_profiles??{}).some(([id,p])=>{
    const ref=config.settings.media_profiles?.[id]??config.media_profiles?.[id];
    return p.name!==ref?.name||p.revision!==ref?.revision;
  });
  if (edited.dispatch) {
    for (const [root, mode] of Object.entries(config.media_defaults)) {
      if (edited.dispatch[root] === undefined) continue;
      const baseline = config.settings.dispatch?.[root] ?? mode;
      if (edited.dispatch[root] !== baseline) {
        dispatchChanged = true;
        break;
      }
    }
  }
  if (Object.keys(pendingSizes).length || dispatchChanged || edited.media_filters && stableJson(edited.media_filters) !== stableJson(config.settings.media_filters ?? { default: {} })) {
    sections.add('media');
    count += 1;
  }

  return {
    sections: Array.from(sections),
    count,
    hasChanges: count > 0,
    galleryEdited,
  };
}

export function buildSavePayload(config: SettingsResponse, edited: SettingsValues): SettingsValues {
  const payload: SettingsValues = { ...config.settings };

  if (edited.share_base_url !== undefined) {
    payload.share_base_url = edited.share_base_url;
  }
  if (edited.volumes !== undefined) {
    payload.volumes = edited.volumes.map(volume => ({
      id: volume.id,
      label: volume.label,
      locations: volume.locations.map(location => ({
        root_id: location.root_id,
        path: location.path,
        ...(location.directory ? { directory: location.directory } : {}),
      })),
    }));
  }
  if (edited.galleries !== undefined) {
    payload.galleries = edited.galleries.map(gallery => ({
      id: gallery.id,
      label: gallery.label,
      root_id: gallery.root_id,
      directory: gallery.directory,
    }));
  }
  if (edited.watches !== undefined) {
    payload.watches = edited.watches.map(watch => ({
      mount_id: watch.mount_id,
      directory: watch.directory,
    }));
  }

  if (edited.storage_watches !== undefined) payload.storage_watches = edited.storage_watches;

  const globalSuffixes = edited.recording_suffixes ?? config.settings.recording_suffixes;
  if (globalSuffixes !== undefined) payload.recording_suffixes = [...globalSuffixes];
  const mergedRegistration = { ...config.settings.registration, ...edited.registration };
  if (Object.keys(mergedRegistration).length > 0) {
    payload.registration = {};
    for (const [root, rule] of Object.entries(mergedRegistration)) {
      // Preserve dormant/legacy values until the administrator actually edits that rule.
      const inherit = rule.inherit_suffixes || (config.managed_recordings?.[root] && edited.registration?.[root]);
      payload.registration[root] = {
        ...(inherit ? { inherit_suffixes: true } : { output_suffixes: [...(rule.output_suffixes ?? [])] }),
        output_directories: (rule.output_directories ?? []).map(entry => ({
          source_directory: entry.source_directory,
          output_directory: entry.output_directory,
        })),
        automatic_replacements: (rule.automatic_replacements ?? []).map(entry => ({
          source_directory: entry.source_directory,
          output_directory: entry.output_directory,
        })),
      };
    }
  }

  const budgets=edited.watch_budgets??config.settings.watch_budgets;
  if(budgets)payload.watch_budgets=budgets;
  const filters = edited.media_filters ?? config.settings.media_filters;
  if (filters) payload.media_filters = filters;
  const profiles={...config.settings.media_profiles,...edited.media_profiles};
  if(Object.keys(profiles).length)payload.media_profiles=profiles;
  const mergedDispatch = { ...config.settings.dispatch, ...edited.dispatch };
  if (Object.keys(mergedDispatch).length > 0) {
    payload.dispatch = { ...mergedDispatch };
  }

  return payload;
}

export function validateSettings(config: SettingsResponse, edited: SettingsValues, pendingSizes: Record<string, PendingSizeEntry> = {}): ValidationIssue | null {
  const pending = Object.values(pendingSizes)[0];
  if (pending) {
    return {
      section: 'media',
      scopeKey: pending.scopeKey,
      fieldId: pending.field === 'min' ? 'field-min-size' : 'field-max-size',
      messageKey: 'mfSizeUnconfirmed',
    };
  }
  if (edited.media_filters) {
    const f = edited.media_filters;
    const positive = (n?: number) => n === undefined || Number.isSafeInteger(n) && n > 0;
    const valid = (r: MediaFilter) => positive(r.min_bytes) && positive(r.skip_bitrate_bps) &&
      (r.max_bytes === 0 || positive(r.max_bytes) && (r.max_bytes ?? Infinity) >= (r.min_bytes ?? 1));
    if (!validPlan(config, f.plan) || !validTermList(f.compressed_suffixes) || !positive(f.capacity_bytes) || !positive(f.retain_hours) || (f.retain_hours ?? 24) > 8760 ||
        !valid(f.default) || Object.entries(config.media_bases ?? {}).some(([id, base]) =>
         !valid({ ...base, ...f.default, ...f.roots?.[id] }))) {
      return { section: 'media', fieldId: 'filter-root', messageKey: 'mfInvalid' };
    }
  }
  if (edited.share_base_url !== undefined && edited.share_base_url !== '') {
    let validHttps = false;
    try {
      const parsed = new URL(edited.share_base_url);
      validHttps = parsed.protocol === 'https:';
    } catch {
      validHttps = false;
    }
    if (!validHttps) {
      return { section: 'storage', fieldId: 'share-base-url', messageKey: 'invalid_share_address' };
    }
  }

  if (edited.volumes !== undefined) {
    const used: VolumeLocation[] = [];
    for (let i = 0; i < edited.volumes.length; i++) {
      const volume = edited.volumes[i];
      if (!volume.id.trim()) {
        return { section: 'storage', fieldId: `volume-${i}-id`, messageKey: 'settingsFieldRequired' };
      }
      if (!volume.label.trim()) {
        return { section: 'storage', fieldId: `volume-${i}-label`, messageKey: 'settingsFieldRequired' };
      }
      if (!volume.locations.length) {
        return { section: 'storage', fieldId: 'volume-' + i + '-locations', messageKey: 'settingsFieldRequired' };
      }
      for (let j = 0; j < volume.locations.length; j++) {
        if (!volume.locations[j].root_id) {
          return { section: 'storage', fieldId: `volume-${i}-loc-${j}-root`, messageKey: 'settingsFieldRequired' };
        }
        const entry = volume.locations[j];
        const pathField = 'volume-' + i + '-loc-' + j + '-path';
        if (entry.path && (/[\\\r\n\0]/.test(entry.path) || entry.path.split('/').some(part => !part || part === '.' || part === '..'))) {
          return { section: 'storage', fieldId: pathField, messageKey: 'invalid_path' };
        }
        if (used.some(other => other.root_id === entry.root_id && overlaps(other.directory ?? '', entry.directory ?? '')) ||
            volume.locations.slice(0, j).some(other => overlaps(other.path, entry.path))) {
          return { section: 'storage', fieldId: pathField, messageKey: 'settingsFolderOverlap' };
        }
        used.push(entry);
      }
    }
  }

  if (edited.galleries !== undefined) {
    for (let i = 0; i < edited.galleries.length; i++) {
      const gallery = edited.galleries[i];
      if (!gallery.id.trim()) {
        return { section: 'galleries', fieldId: `gallery-${i}-id`, messageKey: 'settingsFieldRequired' };
      }
      if (!gallery.label.trim()) {
        return { section: 'galleries', fieldId: `gallery-${i}-label`, messageKey: 'settingsFieldRequired' };
      }
      if (!gallery.root_id) {
        return { section: 'galleries', fieldId: `gallery-${i}-root`, messageKey: 'settingsFieldRequired' };
      }
    }
  }

  if (edited.watches !== undefined) {
    for (let i = 0; i < edited.watches.length; i++) {
      if (!edited.watches[i].mount_id) {
        return { section: 'monitoring', fieldId: `watch-${i}-mount`, messageKey: 'settingsFieldRequired' };
      }
    }
  }

  if (config.storage_policy && (edited.storage_watches !== undefined || edited.volumes !== undefined)) {
    const { storageWatches, volumes } = effectiveSettings(config, edited);
    const choices = watchLocations(config, volumes);
    if(storageWatches.length>128)return {section:"monitoring",fieldId:"storage-watch-128",messageKey:"watchQuota"};
    for (let i = 0; i < storageWatches.length; i++) {
      const w = storageWatches[i];
      const issue = (messageKey: string): ValidationIssue =>
        ({ section: 'monitoring', fieldId: 'storage-watch-' + i, messageKey });
      if (!choices.some(item => item.key === watchKey(w))) return issue('settingsWatchSourceMissing');
      if (!w.jobs && !w.finalize && !w.media) return issue('settingsWatchEmptyFlags');
      if(w.media_directory && (!w.media || /[\\\r\n\0]/.test(w.media_directory) || w.media_directory.split('/').some(p=>!p||p==="."||p===".."||/^(@|#recycle$|\.nfm-)/i.test(p))))return issue('invalid_path');
      if (w.directory && (/[\\\r\n\0]/.test(w.directory) || w.directory.split('/').some(part =>
        !part || part === '.' || part === '..' || /^(@|#recycle$|\.nfm-)/i.test(part)))) return issue('invalid_path');
      if (storageWatches.slice(0, i).some(prev => watchKey(prev) === watchKey(w) &&
        overlaps(prev.directory, w.directory))) return issue('settingsFolderOverlap');
    }
  }

  if (edited.registration || edited.recording_suffixes) {
    const rules: Record<string, Registration> = { ...edited.registration };
    if (edited.recording_suffixes) rules['@global'] = { output_suffixes: edited.recording_suffixes };
    for (const [root, rule] of Object.entries(rules)) {
      const suffixes = rule.inherit_suffixes || config.managed_recordings?.[root] ? [] : rule.output_suffixes ?? [];
      for (let i = 0; i < suffixes.length; i++) {
        const suffix = suffixes[i];
        const fieldId = `reg-${root}-suffix-${i}`;
        if (!suffix.trim()) {
          return { section: 'monitoring', fieldId, messageKey: 'settingsFieldRequired' };
        }
        if (i >= 16 || new TextEncoder().encode(suffix).length > 128 ||
            /[\\/\u0000-\u001f\u007f-\u009f]/.test(suffix) || suffixes.indexOf(suffix) !== i) {
          return { section: 'monitoring', fieldId, messageKey: 'settingsSuffixInvalid' };
        }
      }
      for (const key of ['output_directories', 'automatic_replacements'] as const) {
        const rules = rule[key] ?? [];
        for (let i = 0; i < rules.length; i++) {
          const scope = config.managed_recordings?.[root];
          if (scope && scope !== '.') {
            for (const [field, dir] of [['src', rules[i].source_directory], ['out', rules[i].output_directory]]) {
              if (dir && dir !== scope && !dir.startsWith(scope + '/')) {
                return { section: 'monitoring', fieldId: `reg-${root}-${key}-${i}-${field}`, messageKey: 'settingsOutsideRecording' };
              }
            }
          }
          if (!rules[i].source_directory.trim()) {
            return { section: 'monitoring', fieldId: `reg-${root}-${key}-${i}-src`, messageKey: 'settingsFieldRequired' };
          }
          if (!rules[i].output_directory.trim()) {
            return { section: 'monitoring', fieldId: `reg-${root}-${key}-${i}-out`, messageKey: 'settingsFieldRequired' };
          }
        }
      }
    }
  }

  return null;
}

export function createStableKeyFactory() {
  let seq = 0;
  return (prefix: string) => `${prefix}-${++seq}`;
}

export function withWatches(config: SettingsResponse, volumes: Volume[], previous: StorageWatch[], additions: StorageWatch[]) {
  const watches = [...previous, ...additions];
  return validateSettings(config,{volumes,storage_watches:watches}) ? null : watches;
}

export function watchReason(code?: string) {
  const labels: Record<string,string> = {
    missing:'watchNoBind', readonly:'watchRO', write_denied:'watchWriteDenied',
    read_denied:'watchReadDenied',watch_denied:'watchChildDenied',directory_unavailable:'monitor_directory_unavailable',scan_budget:'monitor_scan_budget',source_unavailable:'monitor_source_unavailable',storage_failure:'storage_failure',watch_limit:'watchDirBudget',
    watch_system_limit:'watchSysLimit',watch_total_limit:'watchTotalLimit',watch_queue_limit:'watchQueueLimit',
  };
  return labels[code||''] || 'watchFailure';
}
