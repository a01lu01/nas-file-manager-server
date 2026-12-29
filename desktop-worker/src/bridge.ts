import { invoke } from "@tauri-apps/api/core";
import { open as openDialog } from "@tauri-apps/plugin-dialog";
import type {
  DesktopCacheSummary,
  DesktopConfigView,
  DesktopProbeKey,
  DesktopProbeResult,
  DoctorReport,
  IntakeMode,
  LogEntry,
  ParsedPairingCode,
  RuntimeSnapshot,
  SaveConfigInput,
  SaveConfigResult,
  SidecarStatus,
} from "./types";

interface DesktopMockBridge {
  getConfig: () => Promise<DesktopConfigView>;
  saveConfig: (input: SaveConfigInput) => Promise<SaveConfigResult | void>;
  parsePairingCode: (code: string) => Promise<ParsedPairingCode>;
  startWorker: () => Promise<void>;
  stopWorker: () => Promise<void>;
  setIntakeMode: (mode: IntakeMode) => Promise<void>;
  runDoctor: () => Promise<DoctorReport>;
  getStatus: () => Promise<SidecarStatus>;
  getLogs: () => Promise<LogEntry[]>;
  clearLogs: () => Promise<void>;
  chooseDirectory: (defaultPath?: string) => Promise<string | null>;
  inspectCache?: () => Promise<DesktopCacheSummary>;
  clearCache?: () => Promise<DesktopCacheSummary>;
  runProbe?: (probe: DesktopProbeKey) => Promise<DesktopProbeResult>;
}

declare global {
  interface Window {
    __NFM_DESKTOP_MOCK__?: DesktopMockBridge;
  }
}

function getMock(): DesktopMockBridge | undefined {
  return typeof window !== "undefined" ? window.__NFM_DESKTOP_MOCK__ : undefined;
}

export function getConfig(): Promise<DesktopConfigView> {
  const mock = getMock();
  return mock ? mock.getConfig() : invoke<DesktopConfigView>("get_config");
}

export async function saveConfig(input: SaveConfigInput): Promise<SaveConfigResult> {
  const mock = getMock();
  if (mock) {
    const res = await mock.saveConfig(input);
    return res ?? { applied_live: false, pending: false, restart_required: false };
  }
  return invoke<SaveConfigResult>("save_config", { input });
}

export function parsePairingCode(code: string): Promise<ParsedPairingCode> {
  const mock = getMock();
  return mock
    ? mock.parsePairingCode(code)
    : invoke<ParsedPairingCode>("parse_pairing_code", { code });
}

export function startWorker(): Promise<void> {
  const mock = getMock();
  return mock ? mock.startWorker() : invoke<void>("start_worker");
}

export function stopWorker(): Promise<void> {
  const mock = getMock();
  return mock ? mock.stopWorker() : invoke<void>("stop_worker");
}

export function setIntakeMode(mode: IntakeMode): Promise<void> {
  const mock = getMock();
  return mock ? mock.setIntakeMode(mode) : invoke<void>("set_intake_mode", { mode });
}

export function runDoctor(): Promise<DoctorReport> {
  const mock = getMock();
  return mock ? mock.runDoctor() : invoke<DoctorReport>("run_doctor");
}

export async function getRuntime(known: number | null): Promise<RuntimeSnapshot> {
  const mock = getMock();
  if (!mock) return invoke<RuntimeSnapshot>("runtime_snapshot", { known });
  const [status, logs] = await Promise.all([mock.getStatus(), mock.getLogs()]);
  return { status, logs, log_revision: null };
}

export function clearLogs(): Promise<void> {
  const mock = getMock();
  return mock ? mock.clearLogs() : invoke<void>("clear_logs");
}

export async function chooseDirectory(defaultPath?: string): Promise<string | null> {
  const mock = getMock();
  if (mock) return mock.chooseDirectory(defaultPath);
  const selected = await openDialog({
    directory: true,
    multiple: false,
    defaultPath: defaultPath || undefined,
  });
  return typeof selected === "string" && selected.trim() ? selected.trim() : null;
}

export function inspectCache(): Promise<DesktopCacheSummary> {
  const mock = getMock();
  if (mock?.inspectCache) return mock.inspectCache();
  return invoke<DesktopCacheSummary>("inspect_cache");
}

export function clearCache(): Promise<DesktopCacheSummary> {
  const mock = getMock();
  if (mock?.clearCache) return mock.clearCache();
  return invoke<DesktopCacheSummary>("clear_cache");
}

export function runProbe(probe: DesktopProbeKey): Promise<DesktopProbeResult> {
  const mock = getMock();
  if (mock?.runProbe) return mock.runProbe(probe);
  return invoke<DesktopProbeResult>("run_probe", { probe });
}
