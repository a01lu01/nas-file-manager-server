export type Locale = "zh-CN" | "zh-TW" | "en";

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

export interface ActivityRow {
  key: string;
  id: string;
  kind: string;
  phase: string;
  done: number;
  total: number;
  result?: string;
  updated?: number;
}

export interface SidecarStatus {
  running: boolean;
  ipc_addr: string | null;
  power_state: "normal" | "sleeping" | "cooldown";
  cooldown_remaining_secs: number;
  last_error: string | null;
  worker: {
    version: string;
    build: string;
    intake: {
      mode: "auto" | "manual" | "paused";
      revision: number;
      protocol: string;
      state: string;
      reason?: string;
      lastReport?: number;
      interval?: number;
    };
    activity: {
      now: number;
      node: string;
      running: ActivityRow[];
      history: ActivityRow[];
      warnings: string[];
      used: number;
      lastNAS: number;
    };
    system: {
      cpu: number | null;
      ram: number;
      available: number;
    };
    free: number;
    quota: number;
    threads: number;
    cpus: string;
    tool: string;
    encoders: string[];
  } | null;
}

export interface LogEntry {
  ts: number;
  stream: "stdout" | "stderr" | "host";
  line: string;
}
