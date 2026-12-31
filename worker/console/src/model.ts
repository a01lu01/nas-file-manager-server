import { type Verification } from './verification'
import { matchesNumber } from './task-number'
export type Page = 'dashboard' | 'history' | 'host' | 'settings'
export interface Info {
  version: string
  build: string
  ssh: boolean
  linux?: boolean
  paired?: boolean
  pairingSource?: 'env' | 'console' | 'none'
  serverURL?: string
}
export interface Ref {
  name: string
  revision: string
}
export interface Settings {
  encoder: string
  preset: string
  crf: number
  threads: number
  max_short_edge?: number
  max_fps?: number
  keyframe_interval_seconds?: number
}
export interface Preset extends Ref {
  settings: Settings
}
export interface Library {
  remote?: boolean
  items: Preset[]
  baseCount: number
  encoders: string[]
  maxThreads: number
  limit: number
  broken: boolean
}
export interface Task {
  taskNumber?: string
  key: string
  id: string
  kind: string
  node: string
  started: number
  eta?: {low:number; high:number}
  protected?: boolean
  reviewed?: number
  ended?: number
  state: string
  reason?: string
  phase: string
  spent: Record<string, number>
  done: number
  total: number
  source: number
  output?: number
  profile?: Ref
  readback: boolean
  reusedBytes?: number
  execution: {
    original_check?: Verification
    output_check?: Verification
    decoder?: string
    filter?: string
    encoder?: string
    fps?: number
    retry?: string
    first_issue?: string
    first_ms?: number
    retry_ms?: number
    encode_backend?: string
    encode_backend_version?: string
    encode_fallback?: string
    encode_preset?: string
    gpu_cq?: number
  }
}
export interface Adapter {
  index: number
  name: string
  load: number | null
  used: number | null
  total: number | null
  encode: number | null
  decode: number | null
}

export type IntakeMode = 'auto' | 'manual' | 'paused'
export interface Intake {
  mode: IntakeMode
  revision: number
  state: 'ready' | 'waiting' | 'expired' | 'disabled' | 'paused' | 'legacy'
  protocol: 'managed' | 'observe' | 'legacy'
  lastReport?: number
  interval?: number
  rejected: number
  reason?: string
}

interface Resources {
  encodeThreads?: number
  range?: number
  galleryWait?: number
  cacheHours?: number
  cpus?: string
  rate?: number
  container?: boolean
  memoryReserve?: number
  node: string
  running: Task[]
  used: number
  capacity: number
  quota: number
  free: number
  reserve: number
  tool: string
  threads: number
  encoders: string[]
  gpu?: string
  gpuCQ?: number
  heif: boolean
  system: {
    limits?: { cpus?: string; milliCpu?: number; memoryBytes?: number; remainingBytes?: number }
    sampledAt?: number
    cpu: number | null
    ram: number
    available: number
    adapters?: Adapter[]
  }
}

export interface NodeSnapshot extends Resources {
  id: string
  online: boolean
  validUntil?: number
}

export interface View extends Resources {
  secondWait?: string
  policy?: import('./policy-model').Policy
  intake?: Intake
  now: number
  history: Task[]
  summary?: {
    total: number
    running: number
    attention: number
    completed: number
  }
  warnings: string[]
  lastNAS: number
  home: string
  paired?: boolean
  pairingSource?: 'env' | 'console' | 'none'
  serverURL?: string
  nodes?: NodeSnapshot[]
}

export interface PairingPreview {
  url: string
  instanceId?: string
  nodeId?: string
  label?: string
}

export type PairingParseResult =
  | { ok: true; preview: PairingPreview }
  | { ok: false; code: string }

function decodeBase64UrlUTF8(input: string): string {
  const padded = input.replace(/-/g, '+').replace(/_/g, '/')
  const padLen = (4 - (padded.length % 4)) % 4
  const binary = atob(padded + '='.repeat(padLen))
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i)
  return new TextDecoder('utf-8', { fatal: true }).decode(bytes)
}

function isHexToken(value: string, length: number): boolean {
  return value.length === length && /^[0-9a-f]+$/.test(value)
}

export function isValidNodeId(value: string): boolean {
  return isHexToken(value, 32) || /^[a-z0-9][a-z0-9._-]{1,63}$/.test(value)
}

// 离线解析 nfm-worker://pair?v=1&data=... 仅返回脱敏预览，绝不在预览对象中暴露明文 key。
export function parsePairingUri(raw: string): PairingParseResult {
  const trimmed = raw.trim()
  if (!trimmed || trimmed.length > 2048) return { ok: false, code: 'pair_code_invalid' }
  let uri: URL
  try {
    uri = new URL(trimmed)
  } catch {
    return { ok: false, code: 'pair_code_invalid' }
  }
  if (uri.protocol !== 'nfm-worker:' || uri.hostname !== 'pair' || uri.username || uri.password || uri.hash) {
    return { ok: false, code: 'pair_code_invalid' }
  }
  if (uri.searchParams.get('v') !== '1') return { ok: false, code: 'pair_code_invalid' }
  const data = uri.searchParams.get('data')
  if (!data) return { ok: false, code: 'pair_code_invalid' }
  let payload: Record<string, unknown>
  try {
    payload = JSON.parse(decodeBase64UrlUTF8(data)) as Record<string, unknown>
  } catch {
    return { ok: false, code: 'pair_code_invalid' }
  }
  if (!payload || typeof payload !== 'object' || Array.isArray(payload)) {
    return { ok: false, code: 'pair_code_invalid' }
  }
  const urlText = typeof payload.url === 'string' ? payload.url.trim() : ''
  const keyText = typeof payload.key === 'string' ? payload.key.trim() : ''
  const instanceId = typeof payload.instance_id === 'string' ? payload.instance_id.trim().toLowerCase() : ''
  const nodeId = typeof payload.node_id === 'string' ? payload.node_id.trim().toLowerCase() : ''
  const label = typeof payload.label === 'string' ? payload.label.trim() : ''
  let target: URL
  try {
    target = new URL(urlText)
  } catch {
    return { ok: false, code: 'server_url_invalid' }
  }
  if (
    target.protocol !== 'https:' ||
    !target.hostname ||
    target.username ||
    target.password ||
    target.search ||
    target.hash ||
    urlText.includes('\\')
  ) {
    return { ok: false, code: 'server_url_invalid' }
  }
  if (keyText.length < 32 || keyText.length > 256 || /[\s]/.test(keyText)) {
    return { ok: false, code: 'pair_key_invalid' }
  }
  if (instanceId && !isHexToken(instanceId, 32)) return { ok: false, code: 'node_identity_invalid' }
  if (nodeId && !isValidNodeId(nodeId)) return { ok: false, code: 'node_identity_invalid' }
  return {
    ok: true,
    preview: {
      url: urlText.replace(/\/+$/, ''),
      ...(instanceId ? { instanceId } : {}),
      ...(nodeId ? { nodeId } : {}),
      ...(label ? { label } : {}),
    },
  }
}

export function createSession(info: Info, fields: FormData) {
  if (info.linux) {
    return call<{ token: string }>('session', '', 'POST', {
      username: String(fields.get('username') || '').trim(),
      password: String(fields.get('password') || ''),
    })
  }
  const key = info.ssh ? '' : String(fields.get('key') || '').trim()
  return call<{ token: string }>('session', key, 'POST')
}

export async function call<T>(
  route: string,
  token = '',
  method = 'GET',
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const response = await fetch('/api/' + route, {
    method,
    signal: signal ? AbortSignal.any([signal, AbortSignal.timeout(12000)]) : AbortSignal.timeout(12000),
    redirect: 'error',
    credentials: 'omit',
    cache: 'no-store',
    headers: {
      'X-NFM-Console': '1',
      ...(token ? { Authorization: 'Bearer ' + token } : {}),
      ...(body ? { 'Content-Type': 'application/json' } : {}),
    },
    body: body ? JSON.stringify(body) : undefined,
  })
  if (response.status === 204) return undefined as T
  const data = await response.json()
  if (!response.ok) throw new Error(data.error || 'offline')
  return data as T
}

export function bytes(size?: number) {
  if (size == null || size < 0) return '—'
  let unit = 0
  while (size >= 1024 && unit < 4) {
    size /= 1024
    unit++
  }
  return Number(size.toFixed(2)) + ' ' + ['B', 'KiB', 'MiB', 'GiB', 'TiB'][unit]
}

export function elapsed(ms: number) {
  const value = Math.max(0, Math.floor(ms / 1000))
  return [Math.floor(value / 3600), Math.floor(value / 60) % 60, value % 60]
    .map((n) => String(n).padStart(2, '0'))
    .join(':')
}
export function stamp(ms: number, language: string) {
  return ms
    ? new Date(ms).toLocaleString(language, {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      })
    : '—'
}
export function savings(row: Task) {
  if (row.kind !== 'encoding' || !row.readback || !row.output || row.source <= 0) return null
  return ((row.source - row.output) / row.source) * 100
}
export function percent(row: Task) {
  return row.total > 0 ? Math.max(0, Math.min(100, Math.floor((100 * row.done) / row.total))) : null
}
export function phases(row: Task) {
  const route =
    row.kind === 'encoding'
      ? ['source', 'inspect', 'encode', 'verify', 'upload', 'readback', 'report']
      : row.kind === 'assessment'
        ? ['source', 'assess', 'report']
        : row.kind === 'verification'
          ? ['source', 'candidate', 'verify', 'report']
          : ['source', 'convert', 'upload']
  return route
}
export function filterHistory(
  items: Task[],
  q: string,
  status: string,
  node: string,
  days: number,
  now: number,
  t?: Parameters<typeof matchesNumber>[2],
) {
  const needle = q.trim().toLowerCase()
  return items.filter(
    (r) =>
      (!status || (r.reviewed ? 'reviewedLocal' : r.state) === status) &&
      (!node || r.node === node) &&
      (!days || (r.ended ?? 0) >= now - days * 86400000) &&
      (!needle || [r.id, r.profile?.name, r.profile?.revision].some((s) => s?.toLowerCase().includes(needle)) || matchesNumber(r, needle, t)),
  )
}
export function latest(items: Preset[], name: string) {
  return [...items].reverse().find((p) => p.name === name)
}
export const speeds = [
  'ultrafast',
  'superfast',
  'veryfast',
  'faster',
  'fast',
  'medium',
  'slow',
  'slower',
  'veryslow',
  'placebo',
]
export function canSave(name: string, s: Settings, lib: Library) {
  const bounds = (n: number, min: number, max: number) => Number.isInteger(n) && n >= min && n <= max
  return (
    !lib.remote &&
    !lib.broken &&
    lib.items.length < lib.limit &&
    /^[a-z0-9][a-z0-9-]{0,35}$/.test(name) &&
    !name.endsWith('-') &&
    speeds.includes(s.preset) &&
    lib.encoders.includes(s.encoder) &&
    bounds(s.crf, 0, 51) &&
    bounds(s.threads, 1, lib.maxThreads) &&
    bounds(s.max_short_edge ?? 0, 0, 8192) &&
    (s.max_short_edge ?? 0) % 2 === 0 &&
    bounds(s.max_fps ?? 0, 0, 240) &&
    bounds(s.keyframe_interval_seconds ?? 0, 0, 60)
  )
}
export function shortDuration(ms: number) {
  if (!Number.isFinite(ms) || ms <= 0) return '0s'
  if (ms < 1000) return Math.round(ms) + 'ms'
  const sec = Math.round(ms / 1000)
  if (sec < 60) return sec + 's'
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = sec % 60
  if (h > 0) return h + 'h' + String(m).padStart(2, '0') + 'm'
  return m + 'm' + String(s).padStart(2, '0') + 's'
}
export interface PhaseSegment {
  phase: string
  ms: number
  pct: number
  x: number
}
export function phaseBreakdown(spent: Record<string, number>): PhaseSegment[] {
  const entries = Object.entries(spent).filter(([, ms]) => Number.isFinite(ms) && ms > 0)
  const total = entries.reduce((sum, [, ms]) => sum + ms, 0)
  if (total <= 0) return []
  let offset = 0
  return entries.map(([phase, ms]) => {
    const pct = (ms / total) * 100
    const seg: PhaseSegment = { phase, ms, pct, x: offset }
    offset += pct
    return seg
  })
}
export function meterTone(value: number | null) {
  if (value === null) return 'is-empty'
  if (value >= 90) return 'is-danger'
  if (value >= 75) return 'is-warn'
  if (value >= 55) return 'is-mid'
  return ''
}
export interface PresetTemplate {
  id: 'course' | 'archive' | 'quick'
  name: string
  labelKey: string
  hintKey: string
  encoder: string
  preset: string
  crf: number
  max_short_edge: number
  max_fps: number
  keyframe_interval_seconds: number
}
export const PRESET_TEMPLATES: PresetTemplate[] = [
  {
    id: 'course',
    name: 'course-avc',
    labelKey: 'tplCourse',
    hintKey: 'tplCourseHint',
    encoder: 'libx264',
    preset: 'fast',
    crf: 27,
    max_short_edge: 1080,
    max_fps: 30,
    keyframe_interval_seconds: 2,
  },
  {
    id: 'archive',
    name: 'archive-hevc',
    labelKey: 'tplArchive',
    hintKey: 'tplArchiveHint',
    encoder: 'libx265',
    preset: 'medium',
    crf: 25,
    max_short_edge: 1080,
    max_fps: 30,
    keyframe_interval_seconds: 4,
  },
  {
    id: 'quick',
    name: 'quick-720p',
    labelKey: 'tplQuick',
    hintKey: 'tplQuickHint',
    encoder: 'libx264',
    preset: 'veryfast',
    crf: 28,
    max_short_edge: 720,
    max_fps: 30,
    keyframe_interval_seconds: 2,
  },
]
