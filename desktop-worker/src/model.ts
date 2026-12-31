import { matchesNumber } from '../../worker/console/src/task-number'
import { buildRevision } from "../../worker/console/src/build-label";
import { version as bundledVersion, build as bundledBuild } from "../../worker/release-notes.json";
import type { ActivityRow, Adapter, SidecarWorkerStatus, Theme, WorkerSystem } from "./types";

export function workerVersion(worker?: Pick<SidecarWorkerStatus, "version" | "build"> | null) {
  const version = worker?.version ?? bundledVersion;
  const build = worker?.build ?? String(bundledBuild);
  return { version, build, revision: buildRevision(version, build) };
}

export type Group = "all" | "active" | "checked" | "attention" | "completed";
const warningStates = new Set([
  "failed",
  "input_failed",
  "expired",
  "needs_review",
  "interrupted",
  "local",
]);

export function initialTheme(): Theme {
  if (typeof window !== "undefined" && window.matchMedia?.("(prefers-color-scheme: dark)").matches) {
    return "dark";
  }
  return "light";
}

export function applyTheme(theme: Theme): void {
  if (typeof document === "undefined") return;
  document.documentElement.dataset.theme = theme;
}

export function meterTone(value: number | null): "" | "is-empty" | "is-mid" | "is-warn" | "is-danger" {
  if (value === null) return "is-empty";
  if (value >= 90) return "is-danger";
  if (value >= 75) return "is-warn";
  if (value >= 55) return "is-mid";
  return "";
}

export function reading(value: number | null | undefined): number | null {
  return value != null && Number.isFinite(value) && value >= 0 && value <= 100 ? value : null;
}

export function ratio(used: number | null | undefined, total: number | null | undefined): number | null {
  if (used == null || total == null || !Number.isFinite(total) || total <= 0) return null;
  return reading(100 * (used / total));
}

export function displayPercent(input: number | null | undefined): string {
  const value = reading(input);
  if (value === null) return "—";
  if (value > 0 && value < 0.1) return "<0.1%";
  if (value < 100 && value > 99.9) return ">99.9%";
  return Math.round(value * 10) / 10 + "%";
}

function maxReading(values: (number | null)[]): number | null {
  const known = values.filter((v): v is number => v !== null);
  return known.length ? Math.max(...known) : null;
}

export function pickAdapter(devices: Adapter[], index: number): Adapter | undefined {
  return devices.find((d) => d.index === index) ?? devices[0];
}

export function counters(
  system: WorkerSystem | undefined,
  used: number,
  quota: number,
  selected?: Adapter
) {
  if (!system) {
    return { cpu: null, ram: null, gpu: null, vram: null, workspace: null };
  }
  const devices = selected ? [selected] : (system.adapters ?? []);
  return {
    cpu: reading(system.cpu),
    ram: ratio(system.ram - system.available, system.ram),
    gpu: maxReading(devices.map((d) => reading(d.load))),
    vram: maxReading(devices.map((d) => ratio(d.used, d.total))),
    workspace: ratio(used, quota),
  };
}

export function bytes(size?: number): string {
  if (size == null || !Number.isFinite(size) || size < 0) return "—";
  let unit = 0;
  let val = size;
  while (val >= 1024 && unit < 4) {
    val /= 1024;
    unit++;
  }
  return Number(val.toFixed(2)) + " " + ["B", "KiB", "MiB", "GiB", "TiB"][unit];
}

export function elapsed(ms: number): string {
  const value = Math.max(0, Math.floor(ms / 1000));
  return [Math.floor(value / 3600), Math.floor(value / 60) % 60, value % 60]
    .map((n) => String(n).padStart(2, "0"))
    .join(":");
}

export function shortDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "0s";
  if (ms < 1000) return Math.round(ms) + "ms";
  const sec = Math.round(ms / 1000);
  if (sec < 60) return sec + "s";
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (h > 0) return h + "h" + String(m).padStart(2, "0") + "m";
  return m + "m" + String(s).padStart(2, "0") + "s";
}

export function stamp(ms: number | undefined, language: string): string {
  if (!ms) return "—";
  return new Date(ms).toLocaleString(language, {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

export function rowState(row: ActivityRow): string {
  if (row.reviewed) return "reviewedLocal";
  return row.state || row.result || "decoded";
}

export function isAttention(row: ActivityRow): boolean {
  return warningStates.has(rowState(row));
}

export function matchesGroup(row: ActivityRow, group: Group): boolean {
  const st = rowState(row);
  switch (group) {
    case "active":
      return st === "running";
    case "attention":
      return isAttention(row);
    case "completed":
      return st !== "running" && !isAttention(row);
    case "checked":
      return Boolean(row.readback);
    default:
      return true;
  }
}

export function savings(row: ActivityRow): number | null {
  if (row.kind !== "encoding" || !row.readback || !row.output || !row.source || row.source <= 0) {
    return null;
  }
  return ((row.source - row.output) / row.source) * 100;
}

export function percent(row: ActivityRow): number | null {
  return row.total > 0 ? Math.max(0, Math.min(100, Math.floor((100 * row.done) / row.total))) : null;
}

export function phases(row: ActivityRow): string[] {
  if (row.kind === "encoding") return ["source", "inspect", "encode", "verify", "upload", "readback", "report"];
  if (row.kind === "assessment") return ["source", "assess", "report"];
  if (row.kind === "verification") return ["source", "candidate", "verify", "report"];
  return ["source", "convert", "upload"];
}

export interface PhaseSegment {
  phase: string;
  ms: number;
  pct: number;
  x: number;
}

export function phaseBreakdown(spent: Record<string, number> | undefined): PhaseSegment[] {
  if (!spent) return [];
  const entries = Object.entries(spent).filter(([, ms]) => Number.isFinite(ms) && ms > 0);
  const total = entries.reduce((sum, [, ms]) => sum + ms, 0);
  if (total <= 0) return [];
  let offset = 0;
  return entries.map(([phase, ms]) => {
    const pct = (ms / total) * 100;
    const seg: PhaseSegment = { phase, ms, pct, x: offset };
    offset += pct;
    return seg;
  });
}

export function filterHistory(
  items: ActivityRow[],
  q: string,
  status: string,
  days: number,
  now: number,
  t?: Parameters<typeof matchesNumber>[2],
): ActivityRow[] {
  const needle = q.trim().toLowerCase();
  return items.filter(
    (r) =>
      (!status || rowState(r) === status) &&
      (!days || (r.ended ?? r.updated ?? 0) >= now - days * 86400000) &&
      (!needle || [r.id, r.profile?.name, r.profile?.revision].some((s) => s?.toLowerCase().includes(needle)) || matchesNumber(r, needle, t))
  );
}

export interface PairingPreview {
  url: string;
  instanceId?: string;
  nodeId?: string;
  label?: string;
}

export type PairingParseResult =
  | { ok: true; preview: PairingPreview }
  | { ok: false; code: string };

function decodeBase64UrlUTF8(input: string): string {
  const padded = input.replace(/-/g, "+").replace(/_/g, "/");
  const padLen = (4 - (padded.length % 4)) % 4;
  const binary = atob(padded + "=".repeat(padLen));
  const raw = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) raw[i] = binary.charCodeAt(i);
  return new TextDecoder("utf-8", { fatal: true }).decode(raw);
}

function isHexToken(value: string, length: number): boolean {
  return value.length === length && /^[0-9a-f]+$/.test(value);
}

export function isValidNodeId(value: string): boolean {
  return isHexToken(value, 32) || /^[a-z0-9][a-z0-9._-]{1,63}$/.test(value);
}

const knownErrorCodes = new Set([
  "start_config", "start_tools", "start_spawn", "start_pipe", "start_read", "start_timeout",
  "start_exit", "start_locked", "start_storage", "start_policy", "worker_exited",
  "workspace_busy",
  "policy_busy",
  "policy_invalid",
  "policy_changed",
  "policy_damaged",
  "policy_identity",
  "policy_write",
  "unpaired",
  "encoder_unavailable",
  "policy_gpu",
  "gpu_busy",
  "gpu_encode_failed",
  "source_changed",
  "unauthorized",
]);

export function formatUiError(
  err: unknown,
  t: (key: string, params?: Record<string, string | number>) => string
): string {
  const raw = String(err ?? "")
    .replace(/^Error:\s*/i, "")
    .trim();
  if (!raw) return "";
  const mapCode = (code: string): string => {
    if (!knownErrorCodes.has(code)) return code;
    const direct =
      code === "gpu_busy" ||
      code === "source_changed" ||
      code === "unauthorized" ||
      code === "unpaired" ||
      code === "policy_damaged";
    return t(direct ? code : "err_" + code);
  };
  const tryJson = (text: string): string | null => {
    try {
      const obj = JSON.parse(text) as Record<string, unknown>;
      const code =
        typeof obj?.code === "string"
          ? obj.code
          : typeof obj?.error === "string"
            ? obj.error
            : "";
      return code ? mapCode(code) : null;
    } catch {
      return null;
    }
  };
  if (raw.startsWith("{")) {
    const mapped = tryJson(raw);
    if (mapped) return mapped;
  }
  const jsonStart = raw.indexOf("{");
  if (jsonStart > 0) {
    const prefix = raw.slice(0, jsonStart).replace(/[:：\s]+$/, "");
    const mapped = tryJson(raw.slice(jsonStart));
    if (mapped) return prefix ? `${prefix}: ${mapped}` : mapped;
  }
  if (knownErrorCodes.has(raw)) return mapCode(raw);
  return raw;
}

// 离线解析 nfm-worker://pair?v=1&data=... 仅返回脱敏预览，绝不在预览对象中暴露明文 key。
export function parsePairingUri(raw: string): PairingParseResult {
  const trimmed = raw.trim();
  if (!trimmed || trimmed.length > 2048) return { ok: false, code: "pair_code_invalid" };
  let uri: URL;
  try {
    uri = new URL(trimmed);
  } catch {
    return { ok: false, code: "pair_code_invalid" };
  }
  if (uri.protocol !== "nfm-worker:" || uri.hostname !== "pair" || uri.username || uri.password || uri.hash) {
    return { ok: false, code: "pair_code_invalid" };
  }
  if (uri.searchParams.get("v") !== "1") return { ok: false, code: "pair_code_invalid" };
  const data = uri.searchParams.get("data");
  if (!data) return { ok: false, code: "pair_code_invalid" };
  let payload: Record<string, unknown>;
  try {
    payload = JSON.parse(decodeBase64UrlUTF8(data)) as Record<string, unknown>;
  } catch {
    return { ok: false, code: "pair_code_invalid" };
  }
  if (!payload || typeof payload !== "object" || Array.isArray(payload)) {
    return { ok: false, code: "pair_code_invalid" };
  }
  const urlText = typeof payload.url === "string" ? payload.url.trim() : "";
  const keyText = typeof payload.key === "string" ? payload.key.trim() : "";
  const instanceId = typeof payload.instance_id === "string" ? payload.instance_id.trim().toLowerCase() : "";
  const nodeId = typeof payload.node_id === "string" ? payload.node_id.trim().toLowerCase() : "";
  const label = typeof payload.label === "string" ? payload.label.trim() : "";
  let target: URL;
  try {
    target = new URL(urlText);
  } catch {
    return { ok: false, code: "server_url_invalid" };
  }
  if (
    target.protocol !== "https:" ||
    !target.hostname ||
    target.username ||
    target.password ||
    target.search ||
    target.hash ||
    urlText.includes("\\")
  ) {
    return { ok: false, code: "server_url_invalid" };
  }
  if (keyText.length < 32 || keyText.length > 256 || /[\s]/.test(keyText)) {
    return { ok: false, code: "pair_key_invalid" };
  }
  if (instanceId && !isHexToken(instanceId, 32)) return { ok: false, code: "node_identity_invalid" };
  if (nodeId && !isValidNodeId(nodeId)) return { ok: false, code: "node_identity_invalid" };
  return {
    ok: true,
    preview: {
      url: urlText.replace(/\/+$/, ""),
      ...(instanceId ? { instanceId } : {}),
      ...(nodeId ? { nodeId } : {}),
      ...(label ? { label } : {}),
    },
  };
}
