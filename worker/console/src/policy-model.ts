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
export function preset(tier: (typeof tiers)[number], max: number) {
  const n = Math.max(1, Math.floor(max * { eco: 0.25, balanced: 0.5, performance: 1 }[tier]))
  return { threads: n, encodeThreads: n, maxLoad: { eco: 50, balanced: 75, performance: 0 }[tier] }
}
export function selectedTier(v: Values, max: number) {
  return (
    tiers.find((k) => {
      const p = preset(k, max)
      return p.threads === v.threads && p.encodeThreads === v.encodeThreads && p.maxLoad === v.maxLoad
    }) ?? 'custom'
  )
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
