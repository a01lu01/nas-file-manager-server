import type {
  DesktopConfigView,
  DesktopPolicyValues,
  HardwareBackend,
  SettingsTab,
  SidecarWorkerStatus,
  TaskKind,
  TimeWindow,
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
export type CpuTierKey = CpuTier | "custom";
export const allCpuTiers: readonly CpuTierKey[] = ["eco", "balanced", "performance", "custom"];

export interface CpuTierValues {
  threads: number;
  encode_threads: number;
  max_load: number;
}

const cpuTierStorageKey = "nfm.desktop.cpuTiers.v1";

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

export function cpuTierPreset(tier: CpuTier, maxThreads: number): CpuTierValues {
  const ratio = tier === "eco" ? 0.25 : tier === "balanced" ? 0.5 : 1;
  const n = Math.max(1, Math.floor(maxThreads * ratio));
  return {
    threads: n,
    encode_threads: n,
    max_load: tier === "eco" ? 50 : tier === "balanced" ? 75 : 0,
  };
}

export function defaultCpuTierPreset(tier: CpuTierKey, maxThreads: number): CpuTierValues {
  if (tier === "custom") {
    const n = Math.max(1, Math.floor(maxThreads * 0.5));
    return { threads: n, encode_threads: 0, max_load: 75 };
  }
  return cpuTierPreset(tier, maxThreads);
}

export function loadCpuTierOverrides(): Partial<Record<CpuTierKey, CpuTierValues>> {
  try {
    if (typeof localStorage === "undefined") return {};
    const raw = localStorage.getItem(cpuTierStorageKey);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (!parsed || typeof parsed !== "object") return {};
    const out: Partial<Record<CpuTierKey, CpuTierValues>> = {};
    for (const key of allCpuTiers) {
      const item = parsed[key] as Partial<CpuTierValues> | undefined;
      if (
        item &&
        typeof item.threads === "number" &&
        Number.isFinite(item.threads) &&
        typeof item.encode_threads === "number" &&
        Number.isFinite(item.encode_threads) &&
        typeof item.max_load === "number" &&
        Number.isFinite(item.max_load)
      ) {
        out[key] = {
          threads: item.threads,
          encode_threads: item.encode_threads,
          max_load: item.max_load,
        };
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function saveCpuTierOverrides(overrides: Partial<Record<CpuTierKey, CpuTierValues>>): void {
  try {
    if (typeof localStorage === "undefined") return;
    localStorage.setItem(cpuTierStorageKey, JSON.stringify(overrides));
  } catch {
    /* Optional preference */
  }
}

export function clearCpuTierOverrides(): void {
  try {
    if (typeof localStorage === "undefined") return;
    localStorage.removeItem(cpuTierStorageKey);
  } catch {
    /* Optional preference */
  }
}

export function resolveCpuTierPreset(
  tier: CpuTierKey,
  maxThreads: number,
  overrides?: Partial<Record<CpuTierKey, CpuTierValues>>
): CpuTierValues {
  const custom = overrides?.[tier];
  if (custom) {
    return {
      threads: Math.max(0, Math.min(maxThreads, Math.round(custom.threads))),
      encode_threads: Math.max(0, Math.min(maxThreads, Math.round(custom.encode_threads))),
      max_load: Math.max(0, Math.min(100, Math.round(custom.max_load))),
    };
  }
  return defaultCpuTierPreset(tier, maxThreads);
}

export function selectedCpuTier(
  threads: number,
  encodeThreads: number,
  maxLoad: number,
  maxThreads: number,
  overrides?: Partial<Record<CpuTierKey, CpuTierValues>>
): CpuTierKey {
  return (
    allCpuTiers.find((tier) => {
      const p = resolveCpuTierPreset(tier, maxThreads, overrides);
      return p.threads === threads && p.encode_threads === encodeThreads && p.max_load === maxLoad;
    }) ?? "custom"
  );
}

export type DesktopFieldKey =
  | "server_url"
  | "threads"
  | "encode_threads"
  | "max_load"
  | "memory_gib"
  | "timeout_s"
  | "gpu_quality"
  | "gpu_min_vram_mib"
  | "quota_gib"
  | "reserve_gib"
  | "cache_hours"
  | "rate_mib_s"
  | "range_kib"
  | "gallery_wait_s"
  | "hours"
  | "gpu_hours";

function isInvalidWindow(w: TimeWindow | null): boolean {
  return Boolean(w && (!w.start || !w.end || w.start === w.end || !w.timezone.trim()));
}

export function validateDesktopSettings(
  cfg: DesktopConfigView,
  policy: DesktopPolicyValues,
  maxThreads: number,
  t: (key: string, params?: Record<string, string | number>) => string
): Partial<Record<DesktopFieldKey, string>> {
  const errs: Partial<Record<DesktopFieldKey, string>> = {};
  const url = cfg.server_url.trim();
  if (url && !url.startsWith("https://")) {
    errs.server_url = t("valServerUrl");
  }
  const check = (key: DesktopFieldKey, val: number, min: number, max: number, labelKey: string) => {
    if (!Number.isFinite(val) || val < min || val > max) {
      errs[key] = t("valRange", { field: t(labelKey), min, max });
    }
  };
  check("threads", cfg.threads, 0, maxThreads, "decoder");
  check("encode_threads", policy.encode_threads, 0, maxThreads, "threadCap");
  check("max_load", policy.max_load, 0, 100, "loadCap");
  check("memory_gib", policy.memory_gib, 0, 1024, "memoryReserve");
  check("timeout_s", policy.timeout_s, 30, 86400, "decodeTimeout");
  check("gpu_quality", policy.gpu_quality, 1, 51, "gpuQuality");
  check("gpu_min_vram_mib", policy.gpu_min_vram_mib, 0, 8192, "minVRAM");
  check("quota_gib", cfg.quota_gib, 8, 4096, "quotaGib");
  check("reserve_gib", policy.reserve_gib, 1, 4096, "reserve");
  check("cache_hours", policy.cache_hours, 0, 8760, "retention");
  check("rate_mib_s", policy.rate_mib_s, 1, 256, "transferRate");
  check("range_kib", policy.range_kib, 256, 8192, "blockSize");
  check("gallery_wait_s", policy.gallery_wait_s, 0, 10, "pollTime");
  if (isInvalidWindow(policy.hours)) errs.hours = t("valWindow");
  if (isInvalidWindow(policy.gpu_hours)) errs.gpu_hours = t("valWindow");
  return errs;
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
