import type { MediaRule, ProfileRef } from './settings/settings-model';
export const kinds = {
  verification: 'mcVerification',
  encoding: 'mcEncoding',
  assessment: 'mcAssessment',
  automatic_encoding: 'mcAuto',
  preview: 'mcPreview',
  heif: 'mcHEIF',
};
export const phases: Record<string, string> = {
  assess: 'mcAssessment',
  convert: 'mcHEIF',
  encode: 'mcEncodingNow',
  inspect: 'mcProbing',
  readback: 'mcReadBack',
  report: 'mcReporting',
  source: 'mcSource',
  upload: 'mcReceiving',
  verify: 'mcVerification',
  wait_cpu: 'mcNoSlot',
  wait_transfer: 'mcNoTransfer',
  wait_yunlong: 'mcWaitGPU',
  queued: 'mcQueued',
  leased: 'mcLeased',
  reported: 'mcReported',
  cancelled: 'cancelled',
  invalidated: 'mcInvalid',
  attempts_exhausted: 'mcExhausted',
  expired: 'mcExpired',
  yielded: 'mcYield',
  receiving: 'mcReceiving',
  ready: 'mcReadyOutput',
  verified: 'mcVerified',
  input_failed: 'mcFailed',
  decoded: 'mcDecoded',
  skip: 'mcSkipped',
  encode_recommended: 'mcRecommended',
  needs_review: 'mcReview',
};
export type Kind = keyof typeof kinds;
export interface Policy {
  label?: string;
  node_id?: string;
  roots: string[];
  allow: Kind[];
  gpu: boolean;
  mode: string;
  state: string;
}
type Card = {
  index: number;
  name: string;
  total?: number;
  used?: number;
  load?: number;
  encode?: number;
  decode?: number;
};
type Sample = {
  name: string;
  version: string;
  build: string;
  system: {
    sampledAt: number;
    cpu?: number;
    ram: number;
    available: number;
    adapters?: Card[];
    limits?: { cpus?: string; milliCpu?: number; memoryBytes?: number; remainingBytes?: number };
  };
  running: { task_id: string; phase: string; done: number; total: number }[];
  slots: number;
  free_slots: number;
  work_available_bytes?: number;
  disk_free_bytes?: number;
  quota_bytes: number;
  profiles?: ProfileRef[];
  rejected?: ProfileRef[];
  intake: string;
  encoders?: string[];
  nvenc: boolean;
  hardware_backends?: ('nvenc' | 'amf' | 'qsv')[];
};
export type NodeInfo = {
  principal: string;
  rotatable: boolean;
  policy: Policy;
  allowed_roots: string[];
  online: boolean;
  available: boolean;
  snapshot?: { received_ms: number; report: Sample };
};
export type Task = {
  execution_backend?: 'cpu' | 'nvdec-nvenc' | 'amf' | 'qsv';
  failure_code?: string;
  id: string;
  root: string;
  video_id: string;
  kind: Kind;
  worker: string;
  state: string;
  priority: number;
  profile?: ProfileRef;
  updated_ms: number;
  created_ms: number;
  output: string;
  outcome: string;
  attempts?: { id: string; started_ms: number; ended_ms: number; worker: string; state: string }[];
};
export interface PresetSettings {
  encoder: string;
  preset: string;
  threads?: number;
  crf: number;
  max_short_edge: number;
  max_fps: number;
  keyframe_interval_seconds: number;
}
export const defaults: Omit<PresetSettings, 'threads'> = {
  encoder: 'libx264',
  preset: 'fast',
  crf: 27,
  max_short_edge: 1080,
  max_fps: 30,
  keyframe_interval_seconds: 2,
};
export type Preset = ProfileRef & { settings: PresetSettings };
export function editablePreset(initial?: Preset): Omit<PresetSettings, 'threads'> {
  if (!initial) return { ...defaults };
  // 零值可选约束在线上序列化时会被省略；旧预设中的 threads 不再在表单中暴露。
  const s = initial.settings;
  return {
    encoder: s.encoder,
    preset: s.preset,
    crf: s.crf,
    max_fps: s.max_fps ?? 0,
    max_short_edge: s.max_short_edge ?? 0,
    keyframe_interval_seconds: s.keyframe_interval_seconds ?? 0,
  };
}
export interface PairingPayload {
  url: string;
  instance_id: string;
  node_id: string;
  key: string;
  label: string;
}
/** 生成桌面端 NFM Media Worker 一键配对码（nfm-worker://pair?v=1&data=<base64url(JSON)>）。 */
export function buildPairingCode(payload: PairingPayload): string {
  const normalized: PairingPayload = {
    url: payload.url.trim().replace(/\/+$/, ''),
    instance_id: payload.instance_id.trim(),
    node_id: payload.node_id.trim(),
    key: payload.key.trim(),
    label: payload.label.trim() || payload.node_id.trim(),
  };
  const bytes = new TextEncoder().encode(JSON.stringify(normalized));
  let binary = '';
  for (let i = 0; i < bytes.length; i += 1) {
    binary += String.fromCharCode(bytes[i]);
  }
  const encoded = btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  return `nfm-worker://pair?v=1&data=${encoded}`;
}
/** 格式化任务实际执行后端（兼容 CPU、NVIDIA NVENC、AMD AMF、Intel QSV）。 */
export function formatExecutionBackend(backend?: string): string | null {
  if (backend === 'cpu') return 'CPU';
  if (backend === 'nvdec-nvenc') return 'GPU · NVDEC / NVENC';
  if (backend === 'amf') return 'GPU · AMD AMF';
  if (backend === 'qsv') return 'GPU · Intel QSV';
  return null;
}
export type Dashboard = {
  server_instance?: string;
  public_url?: string;
  rules?: Record<string, MediaRule>;
  effective_rules?: Record<string, {rule:MediaRule;manual:boolean;history:boolean;early:boolean}[]>;
  assess_manual?: Record<string, boolean>;
  needs_restart?: boolean;
  revision: string;
  nodes: NodeInfo[];
  tasks: Task[];
  presets: Preset[];
  roots: string[];
  watch_prefixes?: Record<string, string>;
  transfers: number;
  active_transfers: number;
  max_transfers: number;
  output_enabled: boolean;
  has_rules: boolean;
};
export function nodeName(n: NodeInfo) {
  return n.policy.label || n.snapshot?.report.name || n.principal;
}
export function nodeState(n: NodeInfo) {
  if (n.policy.mode === 'legacy') return 'mcLegacy';
  if (n.policy.state === 'disabled') return 'mcDisabled';
  if (n.policy.state === 'paused') return 'mcPaused';
  if (!n.online) return n.policy.node_id ? 'mcOffline' : 'mcUnbound';
  if (n.snapshot?.report.intake === 'paused') return 'mcPaused';
  return n.available ? 'mcFree' : 'mcBusy';
}
export function waitingReason(task: Task, d: Dashboard) {
  const nodes = d.nodes.filter((n) => n.policy.roots.includes(task.root) && n.policy.allow.includes(task.kind));
  if (nodes.some((n) => n.policy.mode === 'legacy')) return 'mcWaiting';
  const online = nodes.filter(
    (n) =>
      n.online &&
      n.policy.state === 'ready' &&
      (!['automatic_encoding', 'assessment'].includes(task.kind) || n.snapshot?.report.intake === 'auto'),
  );
  if (!online.length) return 'mcNoNode';
  const compatible = online.filter(
    (n) =>
      !task.profile ||
      n.snapshot?.report.profiles?.some(
        (p) => p.name === task.profile?.name && p.revision === task.profile.revision,
      ),
  );
  if (!compatible.length) return 'mcNoProfile';
  if (!compatible.some((n) => n.available)) return 'mcNoSlot';
  return 'mcWaiting';
}
export function nextAllow(value: Kind[], kind: Kind, checked: boolean) {
  const result = new Set(value);
  if (checked) {
    result.add(kind);
    if (kind === 'automatic_encoding') result.add('assessment');
  } else {
    result.delete(kind);
    if (kind === 'assessment') result.delete('automatic_encoding');
  }
  return [...result];
}
