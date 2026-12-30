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
  reclaimed: 'mcOutputReclaimed',
  discarded: 'mcOutputDiscarded',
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
  os?: string;
  arch?: string;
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
  hardware_backends?: ('nvenc' | 'amf' | 'qsv' | 'videotoolbox')[];
};
export type NodeInfo = {
  principal: string;
  rotatable: boolean;
  policy: Policy;
  allowed_roots: string[];
  online: boolean;
  available: boolean;
  active_tasks?: number;
  draining?: boolean;
  snapshot?: { received_ms: number; report: Sample };
};
export type Task = {
  target_nodes?: string[];
  waiting_for_targets?: boolean;
  task_number?: string;
  execution_backend?: 'cpu' | 'nvdec-nvenc' | 'amf' | 'qsv' | 'videotoolbox';
  failure_code?: string;
  reviewable?: boolean;
  saved_output?: boolean;
  id: string;
  root: string;
  video_id: string;
  file_name?: string;
  source_bytes?: number;
  output_bytes?: number;
  kind: Kind;
  worker: string;
  state: string;
  priority: number;
  profile?: ProfileRef;
  updated_ms: number;
  created_ms: number;
  started_ms?: number;
  duration_ms?: number;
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
/** 格式化任务实际执行后端（兼容 CPU、NVIDIA NVENC、AMD AMF、Intel QSV、Apple VideoToolbox）。 */
export function formatExecutionBackend(backend?: string): string | null {
  if (backend === 'cpu') return 'CPU';
  if (backend === 'nvdec-nvenc') return 'GPU · NVDEC / NVENC';
  if (backend === 'amf') return 'GPU · AMD AMF';
  if (backend === 'videotoolbox') return 'GPU · Apple VideoToolbox';
  if (backend === 'qsv') return 'GPU · Intel QSV';
  return null;
}
/** 格式化任务耗时（毫秒 → 简洁人类可读字符串）。 */
export function formatDuration(ms?: number): string | null {
  if (ms == null || !Number.isFinite(ms) || ms <= 0) return null;
  const totalSeconds = Math.round(ms / 1000);
  if (totalSeconds < 60) return `${totalSeconds} s`;
  const hours = Math.floor(totalSeconds / 3600);
  const minutes = Math.floor((totalSeconds % 3600) / 60);
  const seconds = totalSeconds % 60;
  if (hours > 0) return `${hours}h ${String(minutes).padStart(2, '0')}m`;
  return `${minutes}m ${String(seconds).padStart(2, '0')}s`;
}
/** 计算体积节省字节数与百分比，仅当成品严格小于原片时返回。 */
export function formatSavings(
  source?: number,
  output?: number,
): { savedBytes: number; percent: number } | null {
  if (
    source == null ||
    output == null ||
    !Number.isFinite(source) ||
    !Number.isFinite(output) ||
    source <= 0 ||
    output <= 0 ||
    output >= source
  ) {
    return null;
  }
  const savedBytes = source - output;
  return {
    savedBytes,
    percent: Math.round(((savedBytes / source) * 1000)) / 10,
  };
}
/** 汇总节点真实可用的编码路径（CPU 与硬件后端）。 */
export function nodeHardwareSummary(n: NodeInfo): string[] {
  const report = n.snapshot?.report;
  const out = ['CPU'];
  if (!report) return out;
  const hw = new Set<string>(report.hardware_backends ?? []);
  if (report.nvenc) hw.add('nvenc');
  if (hw.has('nvenc')) out.push('NVENC');
  if (hw.has('amf')) out.push('AMF');
  if (hw.has('videotoolbox')) out.push('Apple VideoToolbox');
  if (hw.has('qsv')) out.push('QSV');
  return out;
}
/** 统计某条预设修订被在线节点支持与拒绝的情况。 */
export function presetSupportStats(
  preset: Pick<Preset, 'name' | 'revision'>,
  nodes: NodeInfo[],
): { online: number; supported: number; rejected: number } {
  const onlineNodes = nodes.filter((n) => n.online && !n.draining && n.policy.state !== 'disabled');
  let supported = 0;
  let rejected = 0;
  for (const n of onlineNodes) {
    const r = n.snapshot?.report;
    if (r?.profiles?.some((p) => p.name === preset.name && p.revision === preset.revision)) {
      supported += 1;
    } else if (r?.rejected?.some((p) => p.name === preset.name && p.revision === preset.revision)) {
      rejected += 1;
    }
  }
  return { online: onlineNodes.length, supported, rejected };
}
/** 统计某个预设修订当前被监控规则与目录覆盖规则引用的次数。 */
export function presetRuleUsageCount(preset: Pick<Preset, 'name' | 'revision'>, d: Dashboard): number {
  let count = 0;
  if (d.rules) {
    for (const r of Object.values(d.rules)) {
      if (r.profile?.name === preset.name && r.profile?.revision === preset.revision) {
        count += 1;
      }
    }
  }
  if (d.effective_rules) {
    for (const list of Object.values(d.effective_rules)) {
      for (const entry of list) {
        const p = entry.rule.profile;
        if (p?.name === preset.name && p?.revision === preset.revision) {
          count += 1;
        }
      }
    }
  }
  return count;
}
/** 判断预设是否属于历史遗留含 threads 字段的旧修订。 */
export function isLegacyThreadedPreset(preset: Preset): boolean {
  return Boolean(preset.settings.threads && preset.settings.threads > 0);
}
export type PresetTemplate = {
  id: 'course' | 'archive' | 'quick';
  name: string;
  labelKey: string;
  hintKey: string;
  settings: Omit<PresetSettings, 'threads'>;
};
export const PRESET_TEMPLATES: PresetTemplate[] = [
  {
    id: 'course',
    name: 'course-avc',
    labelKey: 'mcPresetTplCourse',
    hintKey: 'mcPresetTplCourseHint',
    settings: {
      encoder: 'libx264',
      preset: 'fast',
      crf: 27,
      max_short_edge: 1080,
      max_fps: 30,
      keyframe_interval_seconds: 2,
    },
  },
  {
    id: 'archive',
    name: 'archive-hevc',
    labelKey: 'mcPresetTplArchive',
    hintKey: 'mcPresetTplArchiveHint',
    settings: {
      encoder: 'libx265',
      preset: 'medium',
      crf: 25,
      max_short_edge: 1080,
      max_fps: 30,
      keyframe_interval_seconds: 4,
    },
  },
  {
    id: 'quick',
    name: 'quick-720p',
    labelKey: 'mcPresetTplQuick',
    hintKey: 'mcPresetTplQuickHint',
    settings: {
      encoder: 'libx264',
      preset: 'veryfast',
      crf: 28,
      max_short_edge: 720,
      max_fps: 30,
      keyframe_interval_seconds: 2,
    },
  },
];
export type WaitingDetail = {
  key: string;
  params?: Record<string, string | number>;
};
/** 返回排队任务的精确诊断原因与插值参数，供队列行直接展示可行动提示。 */
export function waitingDetail(
  task: Pick<Task, 'root' | 'kind' | 'profile' | 'target_nodes' | 'waiting_for_targets'>,
  d: Dashboard,
  rootLabel: string,
  kindLabel: string,
): WaitingDetail {
  if (task.waiting_for_targets) return { key: 'dispatchWaiting' };
  const rootNodes = d.nodes.filter((n) => n.policy.roots.includes(task.root) &&
    (!task.target_nodes?.length || task.target_nodes.includes(n.policy.node_id ?? '')));
  if (!rootNodes.length) {
    return { key: 'mcNoNodeRoot', params: { root: rootLabel } };
  }
  const kindNodes = rootNodes.filter((n) => n.policy.allow.includes(task.kind));
  if (!kindNodes.length) {
    return { key: 'mcNoNodeKind', params: { kind: kindLabel } };
  }
  const activeNodes = kindNodes.filter((n) => !n.draining);
  if (!activeNodes.length) {
    return { key: 'mcNoNodeDraining', params: { n: kindNodes.length } };
  }
  if (activeNodes.some((n) => n.policy.mode === 'legacy')) {
    return { key: 'mcWaiting' };
  }
  const onlineNodes = activeNodes.filter((n) => n.online);
  if (!onlineNodes.length) {
    return { key: 'mcNoNodeOffline', params: { n: activeNodes.length } };
  }
  const readyNodes = onlineNodes.filter(
    (n) =>
      n.policy.state === 'ready' &&
      (!['automatic_encoding', 'assessment'].includes(task.kind) || n.snapshot?.report.intake === 'auto'),
  );
  if (!readyNodes.length) {
    return { key: 'mcNoNodePaused', params: { n: onlineNodes.length } };
  }
  const compatible = readyNodes.filter(
    (n) =>
      !task.profile ||
      n.snapshot?.report.profiles?.some(
        (p) => p.name === task.profile?.name && p.revision === task.profile.revision,
      ),
  );
  if (!compatible.length) {
    return task.profile
      ? { key: 'mcNoProfileNamed', params: { preset: task.profile.name } }
      : { key: 'mcNoProfile' };
  }
  if (!compatible.some((n) => n.available)) {
    return { key: 'mcNoSlot' };
  }
  return { key: 'mcWaiting' };
}
export type EffectiveRuleEntry = {
  rule: Partial<MediaRule> & { directory: string };
  manual: boolean;
  history: boolean;
  early: boolean;
  save_mode?: 'stage' | 'source' | 'directory';
  save_directory?: string;
  exclude_terms?: string;
};
export type Dashboard = {
  server_instance?: string;
  public_url?: string;
  rules?: Record<string, MediaRule>;
  effective_rules?: Record<string, EffectiveRuleEntry[]>;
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
export function isTaskOutputReviewable(task: Pick<Task, 'reviewable' | 'output'>): boolean {
  return Boolean(task.reviewable) && task.output !== 'reclaimed' && task.output !== 'discarded';
}
export function nodeName(n: NodeInfo) {
  return n.policy.label || n.snapshot?.report.name || n.principal;
}
export function nodeState(n: NodeInfo) {
  if (n.draining) return 'mcDraining';
  if (n.policy.mode === 'legacy') return 'mcLegacy';
  if (n.policy.state === 'disabled') return 'mcDisabled';
  if (n.policy.state === 'paused') return 'mcPaused';
  if (!n.online) return n.policy.node_id ? 'mcOffline' : 'mcUnbound';
  if (n.snapshot?.report.intake === 'paused') return 'mcPaused';
  return n.available ? 'mcFree' : 'mcBusy';
}
export function waitingReason(task: Task, d: Dashboard) {
  const nodes = d.nodes.filter((n) => !n.draining && n.policy.roots.includes(task.root) && n.policy.allow.includes(task.kind));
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
