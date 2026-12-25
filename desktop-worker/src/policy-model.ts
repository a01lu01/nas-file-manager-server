import type {
  DesktopPolicyValues,
  HardwareBackend,
  SettingsTab,
  SidecarWorkerStatus,
  TaskKind,
} from "./types";

export const settingsTabs: readonly SettingsTab[] = ["connection", "performance", "storage"];

export const taskKinds: readonly TaskKind[] = [
  "verification",
  "encoding",
  "assessment",
  "automatic_encoding",
  "preview",
  "heif",
];

export const hardwareBackends: readonly HardwareBackend[] = [
  "videotoolbox",
  "nvenc",
  "qsv",
  "amf",
];

export const cpuTiers = ["eco", "balanced", "performance"] as const;
export type CpuTier = (typeof cpuTiers)[number];

export function defaultDesktopPolicy(): DesktopPolicyValues {
  return {
    jobs: [...taskKinds],
    hours: null,
    encode_threads: 0,
    max_load: 75,
    memory_gib: 4,
    timeout_s: 14400,
    x264: true,
    x265: true,
    gpu_enabled: true,
    gpu_backend: "auto",
    gpu_device: -1,
    gpu_quality: 26,
    gpu_preset: "balanced",
    gpu_min_vram_mib: 0,
    gpu_fallback_cpu: true,
    gpu_hours: null,
    reserve_gib: 8,
    cache_hours: 24,
    reuse: true,
    auto_clean: true,
    rate_mib_s: 24,
    range_kib: 4096,
    gallery_wait_s: 4,
  };
}

export function updateTaskKinds(jobs: TaskKind[], kind: TaskKind, on: boolean): TaskKind[] {
  const set = new Set<TaskKind>(jobs);
  if (on) set.add(kind);
  else set.delete(kind);
  if (kind === "assessment" && !on) set.delete("automatic_encoding");
  if (kind === "automatic_encoding" && on) set.add("assessment");
  return taskKinds.filter((item) => set.has(item));
}

export function cpuBudgetOf(worker: SidecarWorkerStatus | null): number {
  const mask = worker?.cpus?.trim() ?? "";
  if (mask && mask.length <= 256) {
    let total = 0;
    let valid = true;
    for (const part of mask.split(",")) {
      if (!/^\d+(-\d+)?$/.test(part)) {
        valid = false;
        break;
      }
      const [from, to = from] = part.split("-").map(Number);
      if (!Number.isSafeInteger(to) || to < from) {
        valid = false;
        break;
      }
      total += to - from + 1;
    }
    if (valid && total > 0) return Math.min(128, total);
  }
  const nav = typeof navigator !== "undefined" ? navigator.hardwareConcurrency : 0;
  if (Number.isFinite(nav) && nav > 0) return Math.min(128, Math.floor(nav));
  return 16;
}

export function cpuTierPreset(tier: CpuTier, maxThreads: number) {
  const ratio = tier === "eco" ? 0.25 : tier === "balanced" ? 0.5 : 1;
  const n = Math.max(1, Math.floor(maxThreads * ratio));
  return {
    threads: n,
    encode_threads: n,
    max_load: tier === "eco" ? 50 : tier === "balanced" ? 75 : 0,
  };
}

export function selectedCpuTier(
  threads: number,
  encodeThreads: number,
  maxLoad: number,
  maxThreads: number
): CpuTier | "custom" {
  return (
    cpuTiers.find((tier) => {
      const p = cpuTierPreset(tier, maxThreads);
      return p.threads === threads && p.encode_threads === encodeThreads && p.max_load === maxLoad;
    }) ?? "custom"
  );
}

export function detectHardwareBackends(worker: SidecarWorkerStatus | null): HardwareBackend[] {
  const found = new Set<HardwareBackend>();
  for (const b of worker?.hardware_backends ?? []) {
    if (hardwareBackends.includes(b)) found.add(b);
  }
  for (const enc of worker?.encoders ?? []) {
    const lower = enc.toLowerCase();
    if (lower.includes("videotoolbox")) found.add("videotoolbox");
    if (lower.includes("nvenc")) found.add("nvenc");
    if (lower.includes("qsv")) found.add("qsv");
    if (lower.includes("amf")) found.add("amf");
  }
  return hardwareBackends.filter((b) => found.has(b));
}

export function normalizeDesktopPolicy(
  raw?: Partial<DesktopPolicyValues> | null
): DesktopPolicyValues {
  const base = defaultDesktopPolicy();
  if (!raw || typeof raw !== "object") return base;
  const cacheHours =
    typeof raw.cache_hours === "number" && Number.isFinite(raw.cache_hours)
      ? Math.max(0, Math.min(8760, raw.cache_hours))
      : base.cache_hours;
  return {
    ...base,
    ...raw,
    jobs: Array.isArray(raw.jobs)
      ? taskKinds.filter((k) => raw.jobs?.includes(k))
      : base.jobs,
    cache_hours: cacheHours,
    reuse: cacheHours > 0 && Boolean(raw.reuse ?? base.reuse),
    auto_clean: cacheHours > 0 && Boolean(raw.auto_clean ?? base.auto_clean),
  };
}
