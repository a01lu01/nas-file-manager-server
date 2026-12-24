export type Locale = "zh-CN" | "zh-TW" | "en";
export type Page = "dashboard" | "history" | "host" | "settings";
export type Theme = "light" | "dark";
export type IntakeMode = "auto" | "manual" | "paused";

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
  encode_backend?: string;
  encode_backend_version?: string;
  encode_fallback?: string;
  encode_preset?: string;
  gpu_cq?: number;
}

export interface ActivityRow {
  key: string;
  id: string;
  kind: string;
  node?: string;
  started?: number;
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

export interface SidecarWorkerStatus {
  version: string;
  build: string;
  intake: WorkerIntake;
  activity: {
    now: number;
    node: string;
    running: ActivityRow[];
    history: ActivityRow[];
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
}

export interface SidecarStatus {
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
