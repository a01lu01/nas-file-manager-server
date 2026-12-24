import { invoke } from "@tauri-apps/api/core";
import { open as openDialog } from "@tauri-apps/plugin-dialog";
import type {
  DesktopConfigView,
  DoctorReport,
  IntakeMode,
  LogEntry,
  ParsedPairingCode,
  SaveConfigInput,
  SidecarStatus,
} from "./types";

interface DesktopMockBridge {
  getConfig: () => Promise<DesktopConfigView>;
  saveConfig: (input: SaveConfigInput) => Promise<void>;
  parsePairingCode: (code: string) => Promise<ParsedPairingCode>;
  startWorker: () => Promise<void>;
  stopWorker: () => Promise<void>;
  setIntakeMode: (mode: IntakeMode) => Promise<void>;
  runDoctor: () => Promise<DoctorReport>;
  getStatus: () => Promise<SidecarStatus>;
  getLogs: () => Promise<LogEntry[]>;
  clearLogs: () => Promise<void>;
  chooseDirectory: (defaultPath?: string) => Promise<string | null>;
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

export function saveConfig(input: SaveConfigInput): Promise<void> {
  const mock = getMock();
  return mock ? mock.saveConfig(input) : invoke<void>("save_config", { input });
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

export function getStatus(): Promise<SidecarStatus> {
  const mock = getMock();
  return mock ? mock.getStatus() : invoke<SidecarStatus>("get_status");
}

export function getLogs(): Promise<LogEntry[]> {
  const mock = getMock();
  return mock ? mock.getLogs() : invoke<LogEntry[]>("get_logs");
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
