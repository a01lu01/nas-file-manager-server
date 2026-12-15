import type { SettingsResponse, MediaFilter, MediaFilters, ProfileRef } from './settings-model';

type Mode = 'automatic' | 'assess' | 'manual';
export type Criteria = {
  min_seconds?: number; max_seconds?: number; codec?: string;
  rate: string; match: string; triggers?: number;
};
export type Options = {
  mode?: Mode; profile?: ProfileRef; size?: MediaFilter; extension?: string; exclude?: string;
  criteria?: Criteria; history?: boolean; early?: boolean; saving?: boolean; minimum?: number;
  naming?: boolean; destination?: string; suffix?: string; cleanup?: boolean; hours?: number;
  notify?: boolean; to?: string; notify_only_issues?: boolean;
};
export type Folder = {root: string; directory: string; options: Options};
export type MediaPlan = {
  aggregate?: boolean; adaptive?: boolean; floor?: number; ceiling?: number; busy?: number; cool?: number;
  global: Options; folders?: Folder[];
};
export const defaults: Criteria = { match: 'any', rate: 'trigger', triggers: 15 };
export const modeKey = (v?: string) => v === 'automatic' ? 'mfAutomatic' : v === 'assess' ? 'mfAssess' : 'mfHold';
export const scope = (c: SettingsResponse, id: string) => c.managed_recordings?.[id] || c.media_bases?.[id]?.directory || '.';
export const inside = (a: string, b: string) => a === '.' || b === a || b.startsWith(a + '/');
export const combine = (a: string, b: string) => !b || b === '.' ? a : a === '.' ? b : a + '/' + b;
const present = <T extends object>(v: T): T => Object.fromEntries(Object.entries(v).filter(([, x]) => x !== undefined)) as T;
export function merge(a: Options, b: Options): Options {
  return { ...a, ...present(b), size: { ...a.size, ...present(b.size || {}) } };
}
export function resolve(plan: MediaPlan, root: string, name: string, except?: Folder) {
  return (plan.folders || []).filter(f => f !== except && f.root === root && inside(f.directory, name))
    .sort((a,b) => (a.directory === '.' ? 0 : a.directory.length) - (b.directory === '.' ? 0 : b.directory.length))
    .reduce((v, item) => merge(v, item.options), plan.global);
}
export function initialPlan(c: SettingsResponse, value: MediaFilters): MediaPlan {
  if (value.plan) return value.plan;
  // A legacy automatic root must never enable new watches by implication.
  const ids = Object.keys(c.media_defaults);
  const base = Object.values(c.media_bases || {})[0];
  const size = {min_bytes: base?.min_bytes, max_bytes: base?.max_bytes ?? 0, skip_bitrate_bps: base?.skip_bitrate_bps, ...value.default};
  delete size.assess_manual;
  const global: Options = { mode: value.default.assess_manual ? 'assess' : 'manual',
    profile: base?.profile, size, history: true, notify: !!c.media_mail_default, cleanup: false };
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
    for (const key of ['min_bytes','max_bytes','skip_bitrate_bps'] as const) {
      const n = old?.[key] ?? value.default[key] ?? r?.[key] ?? (key === 'max_bytes' ? 0 : undefined);
      if (n !== undefined && (n !== size[key] || old?.[key] !== undefined)) (o.size ??= {})[key] = n;
    }
    if (Object.keys(o).length) folders.push({root:id, directory:scope(c,id), options:o});
  }
  return {global, folders, aggregate:true};
}
export function validPlan(c: SettingsResponse, p?: MediaPlan) {
  if (!p) return true;
  const seen = new Set<string>();
  const range = (v: number, lo:number, hi:number) => Number.isSafeInteger(v) && v>=lo && v<=hi;
  if (p.adaptive && (!range(p.floor || 0,1,p.ceiling || 0) || !range(p.ceiling || 0,1,4096)
      || !range(p.busy || 0,1,256) || !range(p.cool || 0,1,600))) return false;
  const valid = (v: Options) => {
    const s = v.size, a = v.criteria;
    if ((s?.min_bytes ?? 1) <= 0 || (s?.skip_bitrate_bps ?? 1) <= 0 ||
        (s?.max_bytes && s.max_bytes < (s.min_bytes || 1))) return false;
    const limits=c.media_presets?.find(x=>x.name===v.profile?.name && x.revision===v.profile?.revision)?.settings;
    if (limits && ((a?.triggers || 0) & 2 && !limits.max_short_edge || (a?.triggers || 0) & 4 && !limits.max_fps)) return false;
    if (v.notify && (!c.media_mail || (!v.to && !c.media_mail_default))) return false;
    if (v.cleanup && !range(v.hours ?? 24,1,8760) || v.saving && !range(v.minimum ?? 15,0,100)) return false;
    if (a && ((a.max_seconds && a.max_seconds < (a.min_seconds || 0)) ||
        (a.match !== 'eligible' && !a.triggers) || (a.rate === 'trigger') !== !!((a.triggers || 0)&1))) return false;
    return true;
  };
  if (!valid(p.global)) return false;
  for (const f of p.folders ?? []) {
    const k = JSON.stringify([f.root, f.directory]);
    if (seen.has(k) || !valid(resolve(p,f.root,f.directory))) return false;
    seen.add(k);
  }
  return true;
}
