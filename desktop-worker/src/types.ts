import { type Verification } from '../../worker/console/src/verification'
export type Locale = "zh-CN" | "zh-TW" | "en";
export type Page = "dashboard" | "history" | "host" | "settings";
export type Theme = "light" | "dark";
export type IntakeMode = "auto" | "manual" | "paused";
export type SettingsTab = "connection" | "performance" | "storage";
export type TaskKind =
  | "verification"
  | "encoding"
  | "assessment"
  | "automatic_encoding"
  | "preview"
  | "heif";
export type HardwareBackend = "videotoolbox" | "nvenc" | "qsv" | "amf";
export type GpuBackendChoice = "auto" | HardwareBackend;
export type GpuSpeedPreset = "fast" | "balanced" | "quality";

export interface TimeWindow {
  start: string;
  end: string;
  timezone: string;
}

export interface DesktopPolicyValues {
  jobs: TaskKind[];
  hours: TimeWindow | null;
  encode_threads: number;
  max_load: number;
  memory_gib: number;
  timeout_s: number;
  x264: boolean;
  x265: boolean;
  gpu_enabled: boolean;
  gpu_backend: GpuBackendChoice;
  gpu_device: number;
  gpu_quality: number;
  gpu_preset: GpuSpeedPreset;
  gpu_min_vram_mib: number;
  gpu_fallback_cpu: boolean;
  gpu_hours: TimeWindow | null;
  reserve_gib: number;
  cache_hours: number;
  reuse: boolean;
  auto_clean: boolean;
  rate_mib_s: number;
  range_kib: number;
  gallery_wait_s: number;
}

export interface DesktopCacheSummary {
  files: number;
  bytes: number;
}

export type DesktopProbeKey = "server" | "disk" | "tools" | "encoders";

export interface DesktopProbeResult {
  ok: boolean;
  details?: string[];
}

export interface DesktopPolicyMeta {
  revision: number;
  pending: boolean;
  damaged: boolean;
  filter: boolean;
  grant?: string[];
  reason?: string;
}

export interface SaveConfigResult {
  applied_live: boolean;
  pending: boolean;
  restart_required: boolean;
}

export interface DesktopConfigView {
  server_url: string;
  server_instance: string;
  node_id: string;
  node_label: string;
  work_dir: string;
  threads: number;
  quota_gib: number;
  auto_start: boolean;
  has_api_key: boolean;
  custom_ffmpeg: string;
  custom_ffprobe: string;
  policy?: DesktopPolicyValues;
}

export interface SaveConfigInput {
  server_url: string;
  server_instance: string;
  node_id: string;
  node_label: string;
  work_dir: string;
  threads: number;
  quota_gib: number;
  auto_start: boolean;
  api_key?: string;
  custom_ffmpeg: string;
  custom_ffprobe: string;
  policy?: DesktopPolicyValues;
}

export interface ParsedPairingCode {
  url: string;
  instance_id: string;
  node_id: string;
  key: string;
  label: string;
}

export interface BinaryCheckItem {
  name: string;
  path: string;
  exists: boolean;
  sha256: string;
  expected_sha256: string;
  checksum_ok: boolean;
  version_line: string;
}

export interface DoctorReport {
  ok: boolean;
  binaries: BinaryCheckItem[];
  worker_doctor: Record<string, unknown> | null;
  error: string | null;
}

export interface Adapter {
  index: number;
  name: string;
  load: number | null;
  used: number | null;
  total: number | null;
  encode: number | null;
  decode: number | null;
}

export interface SystemLimits {
  cpus?: string;
  milliCpu?: number;
  memoryBytes?: number;
  remainingBytes?: number;
}

export interface ProfileRef {
  name: string;
  revision: string;
}

export interface ExecutionInfo {
  original_check?: Verification
  output_check?: Verification
  decoder?: string;
  filter?: string;
  encoder?: string;
  fps?: number;
  retry?: string;
  first_issue?: string;
  first_ms?: number;
  retry_ms?: number;
  encode_backend?: string;
  encode_backend_version?: string;
  encode_fallback?: string;
  encode_preset?: string;
  gpu_cq?: number;
}

export interface ActivityRow {
  canYield?: boolean;
  taskNumber?: string;
  key: string;
  id: string;
  kind: string;
  node?: string;
  started?: number;
  eta?: {low:number; high:number}
  protected?: boolean
  reviewed?: number
  ended?: number;
  state?: string;
  reason?: string;
  phase: string;
  spent?: Record<string, number>;
  done: number;
  total: number;
  source?: number;
  output?: number;
  profile?: ProfileRef;
  readback?: boolean;
  reusedBytes?: number;
  execution?: ExecutionInfo;
  result?: string;
  updated?: number;
}

export interface WorkerIntake {
  mode: IntakeMode;
  revision: number;
  protocol: string;
  state: string;
  reason?: string;
  lastReport?: number;
  interval?: number;
  validUntil?: number;
  rejected?: number;
}

export interface WorkerSystem {
  sampledAt?: number;
  cpu: number | null;
  ram: number;
  available: number;
  limits?: SystemLimits;
  adapters?: Adapter[];
}

export type IntakeRules = {ask: boolean; acOnly: boolean; yieldOnBattery: boolean}
export type DesktopDecision = IntakeRules & {
  block?: string
  notice?: string
  until: number
  offer?: { token: string; kind: string; bytes: number; processor: string; eta?: {low: number; high: number}; expires: number }
}
export type DeskAction = {action: "accept" | "skip" | "yield"; token: string}
  | {action: "settings"; rules: IntakeRules}
  | {action: "hour" | "resume" | "dismiss"}

export interface SidecarWorkerStatus {
  capacity?: number;
  decision?: DesktopDecision;
  version: string;
  build: string;
  intake: WorkerIntake;
  activity: {
    secondWait?: string
    now: number;
    node: string;
    running: ActivityRow[];
    history: ActivityRow[];
    summary?: {
      total: number;
      running: number;
      attention: number;
      completed: number;
    };
    warnings: string[];
    used: number;
    lastNAS: number;
  };
  system: WorkerSystem;
  free: number;
  quota: number;
  threads: number;
  cpus: string;
  tool: string;
  encoders: string[];
  hardware_backends?: HardwareBackend[];
  policy?: DesktopPolicyMeta;
}

export interface HandleTrend {
  first: number;
  latest: number;
  peak: number;
  samples: number;
  elapsed_seconds: number;
}

export interface RuntimeSnapshot {
  status: SidecarStatus;
  log_revision: number | null;
  logs: LogEntry[] | null;
  handles?: { desktop: HandleTrend | null; worker: HandleTrend | null };
}

export interface SidecarStatus {
  handles?: RuntimeSnapshot["handles"];
  running: boolean;
  ipc_addr: string | null;
  power_state: "normal" | "sleeping" | "cooldown";
  cooldown_remaining_secs: number;
  last_error: string | null;
  worker: SidecarWorkerStatus | null;
}

export interface LogEntry {
  ts: number;
  stream: "stdout" | "stderr" | "host";
  line: string;
}
