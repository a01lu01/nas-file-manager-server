import type { Adapter } from './model'

export const tabs = ['connection', 'performance', 'storage'] as const
export type Tab = (typeof tabs)[number]

// Host shortcuts can target a specific card within a tab.
export type Section = Tab | 'compute' | 'acceleration' | 'transfer'
export function tabFor(section: Section): Tab {
  if (section === 'compute' || section === 'acceleration') return 'performance'
  return section === 'transfer' ? 'storage' : section
}

export const kinds = [
  'verification',
  'encoding',
  'assessment',
  'automatic_encoding',
  'preview',
  'heif',
] as const
export type Kind = (typeof kinds)[number]
export type Hours = { start: string; end: string; timezone?: string }
export interface Values {
  name: string
  jobs: Kind[]
  hours: Hours | null
  slots: number
  cpuSet: string
  numa: string
  threads: number
  encodeThreads: number
  maxLoad: number
  memory: number
  timeout: number
  x264: boolean
  x265: boolean
  coordinate: boolean
  gpu: boolean
  device: number
  preset: string
  cq: number
  gpuHold: number
  gpuFree: number
  gpuWait: number
  gpuHours: Hours | null
  disk: string
  quota: number
  reserve: number
  cacheHours: number
  autoClean: boolean
  reuse: boolean
  rate: number
  range: number
  galleryWait: number
}
export interface Policy {
  version: string
  build: string
  revision: number
  values: Values
  defaults: Values
  pending: boolean
  damaged: boolean
  cpuList: string
  maxThreads: number
  affinity: boolean
  shared: boolean
  coordinator: boolean
  acceleration: boolean
  hardware: Adapter[]
  disks: string[]
  heif: boolean
  encoders: string[]
  filter: boolean
  grant: Kind[] | null
  reason: string
}
export const MiB = 1024 ** 2,
  GiB = 1024 ** 3
export function updateKinds(jobs: Kind[], kind: Kind, on: boolean) {
  const set = new Set(jobs)
  if (on) set.add(kind)
  else set.delete(kind)
  if (kind === 'assessment' && !on) set.delete('automatic_encoding')
  if (kind === 'automatic_encoding' && on) set.add('assessment')
  return kinds.filter((item) => set.has(item))
}
export function filterNeeded(jobs: Kind[], heif = true) {
  const has = (kind: Kind) => jobs.includes(kind)
  return (
    (!has('verification') && (has('encoding') || has('assessment'))) ||
    (!has('encoding') && has('assessment')) ||
    (heif && !has('preview') && has('heif'))
  )
}
// Estimate only. The Worker checks the actual CPU set and container limits.
export function cpuLimit(mask: string, maximum: number) {
  if (!mask || mask.length > 256) return maximum
  let total = 0
  for (const range of mask.split(',')) {
    if (!/^\d+(-\d+)?$/.test(range)) return maximum
    const [from, to = from] = range.split('-').map(Number)
    if (!Number.isSafeInteger(to) || to < from) return maximum
    total += to - from + 1
  }
  return Math.min(total, maximum)
}
export const tiers = ['eco', 'balanced', 'performance'] as const
export const allTiers = ['eco', 'balanced', 'performance', 'custom'] as const
export type TierKey = (typeof allTiers)[number]
export interface TierValues {
  threads: number
  encodeThreads: number
  maxLoad: number
}
const TIER_STORAGE_KEY = 'nfm.console.cpuTiers.v1'

export function preset(tier: (typeof tiers)[number], max: number): TierValues {
  const n = Math.max(1, Math.floor(max * { eco: 0.25, balanced: 0.5, performance: 1 }[tier]))
  return { threads: n, encodeThreads: n, maxLoad: { eco: 50, balanced: 75, performance: 0 }[tier] }
}

export function loadTierOverrides(): Partial<Record<TierKey, TierValues>> {
  try {
    const raw = globalThis.localStorage?.getItem(TIER_STORAGE_KEY)
    if (!raw) return {}
    const parsed = JSON.parse(raw) as Record<string, unknown>
    if (!parsed || typeof parsed !== 'object') return {}
    const out: Partial<Record<TierKey, TierValues>> = {}
    for (const k of allTiers) {
      const item = parsed[k] as Record<string, unknown> | undefined
      if (
        item &&
        typeof item === 'object' &&
        typeof item.threads === 'number' &&
        typeof item.encodeThreads === 'number' &&
        typeof item.maxLoad === 'number' &&
        Number.isFinite(item.threads) &&
        Number.isFinite(item.encodeThreads) &&
        Number.isFinite(item.maxLoad)
      ) {
        out[k] = {
          threads: item.threads,
          encodeThreads: item.encodeThreads,
          maxLoad: item.maxLoad,
        }
      }
    }
    return out
  } catch {
    return {}
  }
}

export function saveTierOverrides(overrides: Partial<Record<TierKey, TierValues>>): void {
  try {
    globalThis.localStorage?.setItem(TIER_STORAGE_KEY, JSON.stringify(overrides))
  } catch {
    /* ignore storage errors */
  }
}

export function clearTierOverrides(): void {
  try {
    globalThis.localStorage?.removeItem(TIER_STORAGE_KEY)
  } catch {
    /* ignore storage errors */
  }
}

export function resolveTierPreset(
  tier: TierKey,
  max: number,
  overrides: Partial<Record<TierKey, TierValues>> = {},
): TierValues {
  const saved = overrides[tier]
  if (saved) {
    return {
      threads: Math.max(1, Math.min(max, Math.round(saved.threads))),
      encodeThreads: Math.max(0, Math.min(max, Math.round(saved.encodeThreads))),
      maxLoad: Math.max(0, Math.min(100, Math.round(saved.maxLoad))),
    }
  }
  if (tier === 'custom') return preset('balanced', max)
  return preset(tier, max)
}

export function selectedTier(
  v: Values,
  max: number,
  overrides: Partial<Record<TierKey, TierValues>> = {},
): TierKey {
  return (
    tiers.find((k) => {
      const p = resolveTierPreset(k, max, overrides)
      return p.threads === v.threads && p.encodeThreads === v.encodeThreads && p.maxLoad === v.maxLoad
    }) ?? 'custom'
  )
}

export type PolicyFieldKey =
  | 'name'
  | 'hours'
  | 'threads'
  | 'encodeThreads'
  | 'maxLoad'
  | 'memory'
  | 'timeout'
  | 'cq'
  | 'gpuFree'
  | 'gpuHold'
  | 'gpuWait'
  | 'gpuHours'
  | 'quota'
  | 'reserve'
  | 'cacheHours'
  | 'rate'
  | 'range'
  | 'galleryWait'

export function validatePolicyForm(
  p: Policy,
  v: Values,
  stale: boolean,
  t: (key: string, params?: Record<string, string | number>) => string,
): { errors: Partial<Record<PolicyFieldKey, string>>; summary: string; code: string } {
  if (p.damaged) return { errors: {}, summary: t('policy_damaged'), code: 'policy_damaged' }
  if (stale) return { errors: {}, summary: t('policy_changed'), code: 'policy_changed' }
  if (!p.filter && filterNeeded(v.jobs, p.heif)) {
    return { errors: {}, summary: t('policy_filter'), code: 'policy_filter' }
  }
  const errors: Partial<Record<PolicyFieldKey, string>> = {}
  const limit = cpuLimit(v.cpuSet, p.maxThreads)
  const checkRange = (
    key: PolicyFieldKey,
    val: number,
    min: number,
    max: number,
    labelKey: string,
    unit = '',
  ) => {
    if (!Number.isFinite(val) || val < min || val > max) {
      const label = unit ? `${t(labelKey)} (${unit})` : t(labelKey)
      errors[key] = t('valRange', { label, min, max })
    }
  }
  if (!v.name.trim()) errors.name = t('valNameRequired')
  if (v.hours && (!v.hours.start || !v.hours.end || v.hours.start === v.hours.end || !v.hours.timezone?.trim())) {
    errors.hours = t('valWindow', { label: t('workHours') })
  }
  checkRange('threads', v.threads, 1, limit, 'decoder')
  checkRange('encodeThreads', v.encodeThreads, 0, limit, 'threadCap')
  checkRange('maxLoad', v.maxLoad, 0, 100, 'loadCap', '%')
  checkRange('memory', v.memory / GiB, 0, 1024, 'memoryReserve', 'GiB')
  checkRange('timeout', v.timeout, 30, 86400, 'decodeTimeout', 's')
  if (v.gpu) {
    checkRange('cq', v.cq, 1, 51, 'gpuQuality', 'CQ')
    checkRange('gpuFree', v.gpuFree, 0, 8192, 'minVRAM', 'MiB')
    checkRange('gpuHold', v.gpuHold, 1, 900, 'holdLimit', 's')
    checkRange('gpuWait', v.gpuWait, 0, 300, 'busyWait', 's')
    if (
      v.gpuHours &&
      (!v.gpuHours.start || !v.gpuHours.end || v.gpuHours.start === v.gpuHours.end || !v.gpuHours.timezone?.trim())
    ) {
      errors.gpuHours = t('valWindow', { label: t('gpuHours') })
    }
  }
  checkRange('quota', v.quota / GiB, 1 / GiB, 4096, 'quota', 'GiB')
  checkRange('reserve', v.reserve / GiB, 1, 2 ** 22, 'reserve', 'GiB')
  checkRange('cacheHours', v.cacheHours, 0, 8760, 'retention', 'h')
  if (!v.cacheHours && (v.autoClean || v.reuse)) {
    errors.cacheHours = t('policy_storage')
  }
  checkRange('rate', v.rate / MiB, 1, 256, 'transferRate', 'MiB/s')
  checkRange('range', v.range / 1024, 256, 8192, 'blockSize', 'KiB')
  checkRange('galleryWait', v.galleryWait, 0, 10, 'pollTime', 's')
  const list = Object.values(errors)
  if (list.length === 0) return { errors, summary: '', code: '' }
  const summary = list.length === 1 ? list[0] : t('valSummary', { count: list.length, first: list[0] })
  return { errors, summary, code: 'policy_invalid' }
}
export type Checks = Partial<Record<'server' | 'disk' | 'tools' | 'encoders' | 'gpu', boolean>>
// Export only explicitly selected limits and booleans. Excludes aliases, IDs,
// paths, credentials, server addresses, task data, raw errors and device names.
export function diagnostic(p: Policy, checks: Checks) {
  const v = p.values
  return {
    schema: 1,
    version: p.version,
    build: p.build,
    revision: p.revision,
    pending: p.pending,
    damaged: p.damaged,
    shared: p.shared,
    acceleration: p.acceleration,
    heif: p.heif,
    filter: p.filter,
    slots: v.slots,
    threads: v.threads,
    encodeThreads: v.encodeThreads,
    maxLoad: v.maxLoad,
    quota: v.quota,
    reserve: v.reserve,
    rate: v.rate,
    range: v.range,
    gpu: v.gpu,
    checks,
  }
}
