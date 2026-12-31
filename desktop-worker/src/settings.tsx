import { useEffect, useState, type ReactNode } from "react";
import {
  ChevronDown,
  Cpu,
  Download,
  ExternalLink,
  FolderOpen,
  HardDrive,
  HelpCircle,
  KeyRound,
  Link2,
  LockKeyhole,
  Moon,
  Palette,
  Radio,
  RotateCcw,
  Save,
  ShieldCheck,
  SlidersHorizontal,
  Sun,
  Wrench,
} from "lucide-react";
import { inspectCache, clearCache, runProbe } from "./bridge";
import { bytes, formatUiError, parsePairingUri, stamp, workerVersion } from "./model";
import {
  allCpuTiers,
  clearCpuTierOverrides,
  cpuBudgetOf,
  detectHardwareBackends,
  hardwareBackends,
  loadCpuTierOverrides,
  resolveCpuTierPreset,
  saveCpuTierOverrides,
  selectedCpuTier,
  settingsTabs,
  taskKinds,
  updateTaskKinds,
  validateDesktopSettings,
  type CpuTierKey,
  type CpuTierValues,
  type DesktopFieldKey,
} from "./policy-model";
import { Modal } from "./shell";
import type { T } from "./i18n";
import type {
  BinaryCheckItem,
  DesktopCacheSummary,
  DesktopConfigView,
  DesktopPolicyValues,
  DesktopProbeKey,
  DoctorReport,
  GpuBackendChoice,
  GpuSpeedPreset,
  IntakeMode,
  Locale,
  SettingsTab,
  SidecarStatus,
  Theme,
  TimeWindow,
} from "./types";

const tabIcons = {
  connection: SlidersHorizontal,
  performance: Cpu,
  storage: HardDrive,
} as const;

const probeKeys: readonly DesktopProbeKey[] = ["server", "disk", "tools", "encoders"];

const intakeOptions: [IntakeMode, string][] = [
  ["auto", "intakeAuto"],
  ["manual", "intakeManual"],
  ["paused", "intakePaused"],
];

const intakeStates: Record<string, string> = {
  ready: "nodeReady",
  waiting: "nodeWaiting",
  disabled: "node_disabled",
  paused: "nodePaused",
  expired: "nodeExpired",
  legacy: "nodeLegacy",
};

type ProbeReport = Partial<Record<DesktopProbeKey, { ok: boolean; detail: string }>>;

function formatBinaryTitle(name: string, t: T): string {
  const base = name.replace(/\.exe$/i, "").toLowerCase();
  if (base.includes("nfm-media-worker")) return t("binWorker");
  if (base === "ffmpeg") return t("binFfmpeg");
  if (base === "ffprobe") return t("binFfprobe");
  return name;
}

function parseBinaryVersion(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  if (trimmed.startsWith("{")) {
    try {
      const obj = JSON.parse(trimmed) as Record<string, unknown>;
      const ver = typeof obj.version === "string" ? obj.version.trim() : "";
      const build = typeof obj.build === "string" ? obj.build.trim() : "";
      if (ver) return build ? `${ver} (${build})` : ver;
    } catch {
      /* fall through */
    }
  }
  const m = trimmed.match(/\bversion\s+([^\s]+)/i);
  if (m && m[1]) return m[1];
  const cut = trimmed.split(/\s+Copyright\b/i)[0]?.trim() ?? "";
  return cut.length > 48 ? cut.slice(0, 48) + "…" : cut;
}

function formatBinarySubtitle(b: BinaryCheckItem, t: T): string {
  const ver = parseBinaryVersion(b.version_line || "");
  const state = !b.exists
    ? t("binMissing")
    : !b.checksum_ok
      ? t("binChecksumFailed")
      : t("binVerified");
  return [ver ? t("binVersion", { ver }) : "", state].filter(Boolean).join(" · ");
}

// 严格白名单脱敏导出：不含 Server 地址、节点 ID/名称、本机路径与 API 密钥。
function handleTrend(value: import("./types").HandleTrend | null) {
  if (!value) return null;
  const { first, latest, peak, samples, elapsed_seconds } = value;
  const data = { first, latest, peak, samples, elapsed_seconds };
  return Object.values(data).every((n) => Number.isSafeInteger(n) && n >= 0) ? data : null;
}

export function desktopDiagnostic(
  cfg: DesktopConfigView,
  status: SidecarStatus | null,
  doctor: DoctorReport | null,
  policy?: DesktopPolicyValues,
  probes?: ProbeReport
) {
  const worker = status?.worker ?? null;
  return {
    schema: 1,
    app: "desktop-worker",
    ...workerVersion(worker),
    ...(status?.handles ? {
      handles: {
        desktop: handleTrend(status.handles.desktop),
        worker: handleTrend(status.handles.worker),
      },
    } : {}),
    running: Boolean(status?.running),
    powerState: status?.power_state ?? "normal",
    intakeMode: worker?.intake.mode ?? null,
    threads: cfg.threads,
    quotaGib: cfg.quota_gib,
    autoStart: cfg.auto_start,
    hasApiKey: cfg.has_api_key,
    ...(policy
      ? {
          encodeThreads: policy.encode_threads,
          maxLoad: policy.max_load,
          gpuEnabled: policy.gpu_enabled,
          gpuBackend: policy.gpu_backend,
          gpuFallbackCpu: policy.gpu_fallback_cpu,
          cacheHours: policy.cache_hours,
          rateMibS: policy.rate_mib_s,
        }
      : {}),
    doctorOk: doctor ? doctor.ok : null,
    binaries: (doctor?.binaries ?? []).map((b) => ({
      name: b.name,
      exists: b.exists,
      checksum_ok: b.checksum_ok,
      version_line: b.version_line,
    })),
    ...(probes
      ? {
          probes: Object.fromEntries(
            Object.entries(probes).map(([k, v]) => [k, Boolean(v?.ok)])
          ),
        }
      : {}),
  };
}

function downloadDiagnostic(
  cfg: DesktopConfigView,
  status: SidecarStatus | null,
  doctor: DoctorReport | null,
  policy: DesktopPolicyValues,
  probes: ProbeReport
) {
  const a = document.createElement("a");
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(desktopDiagnostic(cfg, status, doctor, policy, probes), null, 2)], {
      type: "application/json",
    })
  );
  a.href = url;
  a.download = "nfm-desktop-checks.json";
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function HintTip({
  text,
  align = "center",
  down = false,
}: {
  text: string;
  align?: "center" | "start" | "end";
  down?: boolean;
}) {
  const cls =
    "hint-tip" +
    (align === "start" ? " is-start" : align === "end" ? " is-end" : "") +
    (down ? " is-down" : "");
  return (
    <span
      className={cls}
      tabIndex={0}
      role="note"
      aria-label={text}
      onClick={(e) => {
        e.preventDefault();
        e.stopPropagation();
      }}
    >
      <HelpCircle size={13} aria-hidden="true" />
      <span className="hint-tip-bubble" role="tooltip">
        {text}
      </span>
    </span>
  );
}

function ToggleRow({
  label,
  hint,
  status,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  hint?: string;
  status?: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <label className="settings-toggle-row">
      <span className="settings-toggle-text">
        <strong className="hint-label">
          <span>{label}</span>
          {hint && <HintTip text={hint} align="start" />}
        </strong>
        {status && <span>{status}</span>}
      </span>
      <span className="settings-switch">
        <input
          type="checkbox"
          disabled={disabled}
          checked={checked}
          onChange={(e) => onChange(e.target.checked)}
        />
        <span className="settings-switch-track" />
      </span>
    </label>
  );
}

function ScheduleBlock({
  t,
  label,
  value,
  error,
  disabled,
  onChange,
}: {
  t: T;
  label: string;
  value: TimeWindow | null;
  error?: string;
  disabled?: boolean;
  onChange: (next: TimeWindow | null) => void;
}) {
  const fieldCls = "settings-field" + (error ? " is-invalid" : "");
  return (
    <div className="settings-stack">
      <ToggleRow
        label={label}
        hint={t("windowHint")}
        checked={Boolean(value)}
        disabled={disabled}
        onChange={(on) =>
          onChange(on ? { start: "22:00", end: "08:00", timezone: "Asia/Shanghai" } : null)
        }
      />
      {value && (
        <>
          <div className="policy-grid">
            <label className={fieldCls}>
              <span>{t("window_start")}</span>
              <input
                type="time"
                required
                disabled={disabled}
                value={value.start}
                onChange={(e) => onChange({ ...value, start: e.target.value })}
              />
            </label>
            <label className={fieldCls}>
              <span>{t("window_end")}</span>
              <input
                type="time"
                required
                disabled={disabled}
                value={value.end}
                onChange={(e) => onChange({ ...value, end: e.target.value })}
              />
            </label>
            <label className={fieldCls}>
              <span>{t("timezone")}</span>
              <input
                type="text"
                required
                maxLength={80}
                disabled={disabled}
                value={value.timezone}
                onChange={(e) => onChange({ ...value, timezone: e.target.value })}
              />
            </label>
          </div>
          {error && <small className="field-error">{error}</small>}
        </>
      )}
    </div>
  );
}

function AdvancedSection({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <details className="settings-accordion policy-advanced" open>
      <summary className="settings-accordion-trigger">
        <span className="settings-accordion-title">
          <ChevronDown size={16} aria-hidden="true" />
          <span>{title}</span>
        </span>
      </summary>
      <div className="settings-accordion-panel">{children}</div>
    </details>
  );
}

export function MaintenanceDialog({
  cfg,
  status,
  doctor,
  policy,
  probes = {},
  activeProbe = "",
  busy,
  t,
  onRunProbe,
  onRunAll,
  onReset,
  onUpdate,
  onClose,
}: {
  cfg: DesktopConfigView;
  status: SidecarStatus | null;
  doctor: DoctorReport | null;
  policy: DesktopPolicyValues;
  probes?: ProbeReport;
  activeProbe?: string;
  busy: boolean;
  t: T;
  onDoctor?: () => void;
  onRunProbe: (key: DesktopProbeKey) => void;
  onRunAll: () => void;
  onReset: () => void;
  onUpdate?: () => void;
  onClose: () => void;
}) {
  const checking = busy || Boolean(activeProbe);
  return (
    <Modal title={t("maintenance")} t={t} onClose={onClose}>
      <div className="settings-stack policy-maintenance">
        <section className="settings-card" aria-label={t("probeTitle")}>
          <div className="settings-card-header">
            <div className="settings-card-title">
              <div>
                <h3>
                  {t("probeTitle")}
                  <HintTip text={t("probeHint")} align="start" down />
                </h3>
              </div>
            </div>
            <button type="button" className="primary" disabled={checking} onClick={onRunAll}>
              <ShieldCheck size={15} aria-hidden="true" />
              <span>{t(checking ? "loading" : "runAllProbes")}</span>
            </button>
          </div>
          <div className="settings-card-body">
            {doctor && (
              <div className="settings-toggle-list">
                {doctor.binaries.map((b) => {
                  const ok = b.exists && b.checksum_ok;
                  return (
                    <div className="settings-toggle-row" key={b.name}>
                      <div className="settings-toggle-text">
                        <strong>{formatBinaryTitle(b.name, t)}</strong>
                        <span>{formatBinarySubtitle(b, t)}</span>
                      </div>
                      <span className={"status " + (ok ? "status-completed" : "status-failed")}>
                        {t(ok ? "probePassed" : "probeFailed")}
                      </span>
                    </div>
                  );
                })}
              </div>
            )}
            <div className="settings-toggle-list">
              {probeKeys.map((k) => {
                const res = probes[k];
                const isRunning = activeProbe === k;
                const badgeTone = isRunning ? "status-running" : res?.ok ? "status-completed" : "status-failed";
                const badgeText = t(isRunning ? "loading" : res?.ok ? "probePassed" : "probeFailed");
                return (
                  <div className="settings-toggle-row" key={k}>
                    <div className="settings-toggle-text">
                      <strong>{t("probe_" + k)}</strong>
                      {!isRunning && res?.detail && <span>{res.detail}</span>}
                    </div>
                    <div className="probe-row-actions">
                      {isRunning || res ? (
                        <span role="status" className={"status " + badgeTone}>{badgeText}</span>
                      ) : (
                        <button
                          type="button"
                          className="button"
                          aria-label={t("runProbe") + " " + t("probe_" + k)}
                          disabled={checking}
                          onClick={() => onRunProbe(k)}
                        >
                          {t("runProbe")}
                        </button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
            <div className="maintenance-footer-row">
              <button type="button" className="button" onClick={onUpdate} disabled={checking || !onUpdate}>
                <RotateCcw size={15} aria-hidden="true" />{t("updateCheck")}
              </button>
              <button
                type="button"
                className="button"
                disabled={checking}
                onClick={() => downloadDiagnostic(cfg, status, doctor, policy, probes)}
              >
                <Download size={15} aria-hidden="true" />
                <span>{t("exportChecks")}</span>
              </button>
              <HintTip text={t("reportHint")} />
            </div>
          </div>
        </section>

        <section className="settings-card" aria-label={t("resetSettingsTitle")}>
          <div className="settings-card-header">
            <div className="settings-card-title">
              <div>
                <h3>
                  {t("resetSettingsTitle")}
                  <HintTip text={t("resetSettingsHint")} align="start" down />
                </h3>
              </div>
            </div>
          </div>
          <div className="settings-card-body">
            <div>
              <button
                type="button"
                className="button"
                aria-haspopup="dialog"
                disabled={checking}
                onClick={onReset}
              >
                <RotateCcw size={14} aria-hidden="true" />
                <span>{t("resetDefault")}</span>
              </button>
            </div>
          </div>
        </section>
      </div>
    </Modal>
  );
}

function PairFields({
  cfg,
  apiKeyInput,
  urlError,
  busy,
  t,
  onUpdateCfg,
  onApiKeyChange,
  onParsePair,
}: {
  cfg: DesktopConfigView;
  apiKeyInput: string;
  urlError?: string;
  busy: boolean;
  t: T;
  onUpdateCfg: (patch: Partial<DesktopConfigView>) => void;
  onApiKeyChange: (value: string) => void;
  onParsePair: (code: string) => Promise<void>;
}) {
  const [pairInput, setPairInput] = useState("");
  const trimmedPair = pairInput.trim();
  const preview = trimmedPair ? parsePairingUri(trimmedPair) : null;

  async function applyPair() {
    if (!trimmedPair) return;
    await onParsePair(trimmedPair);
    setPairInput("");
  }

  return (
    <div className="desktop-stack">
      <label className="settings-field">
        <span className="pair-label">{t("pairCodeLabel")}</span>
        <div className="desktop-inline-row">
          <textarea
            className="pair-code-input"
            rows={2}
            value={pairInput}
            autoComplete="off"
            spellCheck={false}
            placeholder="nfm-worker://pair?v=1&data=..."
            onChange={(e) => setPairInput(e.target.value)}
          />
          <button type="button" className="button" disabled={busy || !trimmedPair} onClick={applyPair}>
            {t("pairApply")}
          </button>
        </div>
      </label>
      {preview?.ok && (
        <div className="pair-preview" role="status">
          <div className="pair-preview-head">
            <ShieldCheck size={15} aria-hidden="true" />
            <strong>{t("pairPreviewTitle")}</strong>
            <span className="task-chip is-ok">{t("pairKeyIncluded")}</span>
          </div>
          <dl className="pair-preview-grid">
            <div>
              <dt>{t("pairServerURL")}</dt>
              <dd>
                <code>{preview.preview.url}</code>
              </dd>
            </div>
            {preview.preview.label && (
              <div>
                <dt>{t("pairNodeLabel")}</dt>
                <dd>{preview.preview.label}</dd>
              </div>
            )}
          </dl>
        </div>
      )}
      {preview && !preview.ok && (
        <p className="field-hint-warn" role="alert">
          {t(preview.code)}
        </p>
      )}
      <div className="settings-grid-two">
        <label className={"settings-field" + (urlError ? " is-invalid" : "")}>
          <span>{t("pairServerURL")}</span>
          <input
            type="url"
            value={cfg.server_url}
            placeholder="https://nas.example.com:5301/nfm-dev/"
            onChange={(e) => onUpdateCfg({ server_url: e.target.value })}
          />
          {urlError && <small className="field-error">{urlError}</small>}
        </label>
        <label className="settings-field">
          <span>{t("pairApiKey")}</span>
          <input
            type="password"
            autoComplete="new-password"
            placeholder={cfg.has_api_key ? t("apiKeySaved") : t("apiKeyPlaceholder")}
            value={apiKeyInput}
            onChange={(e) => onApiKeyChange(e.target.value)}
          />
        </label>
      </div>
    </div>
  );
}

export function SettingsPage({
  cfg,
  policy,
  apiKeyInput,
  dirty,
  status,
  doctor,
  tab,
  onTab,
  t,
  lang,
  locale,
  setLocale,
  theme,
  setTheme,
  busy,
  onUpdateCfg,
  onUpdatePolicy,
  onApiKeyChange,
  onParsePair,
  onChooseWorkDir,
  onSave,
  onDiscard,
  onResetDefaults,
  onSetIntake,
  onDesk,
  onDoctor,
  onUpdate,
  initialDialog,
}: {
  cfg: DesktopConfigView;
  policy: DesktopPolicyValues;
  apiKeyInput: string;
  dirty: boolean;
  status: SidecarStatus | null;
  doctor: DoctorReport | null;
  tab: SettingsTab;
  onTab: (next: SettingsTab) => void;
  t: T;
  lang: string;
  locale: Locale;
  setLocale: (l: Locale) => void;
  theme: Theme;
  setTheme: (next: Theme) => void;
  busy: boolean;
  onUpdateCfg: (patch: Partial<DesktopConfigView>) => void;
  onUpdatePolicy: (patch: Partial<DesktopPolicyValues>) => void;
  onApiKeyChange: (value: string) => void;
  onParsePair: (code: string) => Promise<void>;
  onChooseWorkDir: () => void;
  onSave: () => Promise<boolean> | void;
  onDiscard: () => void;
  onResetDefaults: () => Promise<void> | void;
  onSetIntake: (mode: IntakeMode) => void;
  onDesk?: (action: import("./types").DeskAction) => void;
  onDoctor: () => Promise<void> | void;
  onUpdate?: () => void;
  initialDialog?: "maintenance" | null;
}) {
  const [dialog, setDialog] = useState<"maintenance" | "pair" | "reset" | "clear" | null>(
    initialDialog ?? null
  );
  const [cacheBusy, setCacheBusy] = useState(false);
  const [cacheStats, setCacheStats] = useState<{ total: DesktopCacheSummary; cleared: boolean } | null>(
    null
  );
  const [cacheError, setCacheError] = useState("");
  const [probes, setProbes] = useState<ProbeReport>({});
  const [activeProbe, setActiveProbe] = useState("");
  const [tierOverrides, setTierOverrides] = useState<Partial<Record<CpuTierKey, CpuTierValues>>>(() =>
    loadCpuTierOverrides()
  );
  const [selectedTier, setSelectedTier] = useState<CpuTierKey | null>(null);

  useEffect(() => {
    if (initialDialog === "maintenance") setDialog("maintenance");
  }, [initialDialog]);

  const worker = status?.worker ?? null;
  const running = Boolean(status?.running);
  useEffect(() => {
    setProbes({});
  }, [running, status?.ipc_addr, worker?.policy?.revision]);
  const currentMode: IntakeMode = worker?.intake.mode ?? "auto";
  const serverDisplay = cfg.server_url.trim().replace(/\/+$/, "");
  const configured = Boolean(serverDisplay && cfg.has_api_key);
  const threadLimit = cpuBudgetOf(worker);
  const detectedBackends = detectHardwareBackends(worker);
  const adapters = worker?.system.adapters ?? [];
  const encoders = worker?.encoders ?? [];
  const activeTier: CpuTierKey =
    selectedTier ??
    selectedCpuTier(cfg.threads, policy.encode_threads, policy.max_load, threadLimit, tierOverrides);

  function rememberTierEdit(nextThreads: number, nextEncode: number, nextLoad: number) {
    const target = activeTier;
    if (!Number.isFinite(nextThreads) || !Number.isFinite(nextEncode) || !Number.isFinite(nextLoad)) {
      return;
    }
    const nextOverrides: Partial<Record<CpuTierKey, CpuTierValues>> = {
      ...tierOverrides,
      [target]: {
        threads: nextThreads,
        encode_threads: nextEncode,
        max_load: nextLoad,
      },
    };
    setTierOverrides(nextOverrides);
    saveCpuTierOverrides(nextOverrides);
  }

  const fieldErrors = validateDesktopSettings(cfg, policy, threadLimit, t);
  const errorList = Object.values(fieldErrors).filter((x): x is string => Boolean(x));
  const formError = errorList.length > 0;
  const validationSummary =
    errorList.length === 1
      ? errorList[0]
      : errorList.length > 1
        ? t("valSummary", { count: errorList.length, first: errorList[0] })
        : "";

  const policyMeta = worker?.policy ?? null;
  const policyReason =
    policyMeta?.reason === "policy_filter" || policyMeta?.reason === "policy_damaged"
      ? policyMeta.reason
      : policyMeta?.damaged
        ? "policy_damaged"
        : "";
  const saveStatusText = formError
    ? validationSummary
    : dirty
      ? t("saveBarDirty")
      : policyMeta?.pending
        ? t("policyPending")
        : policyReason
          ? t(policyReason)
          : t("saveBarActive");

  function fieldClass(key: DesktopFieldKey): string {
    return "settings-field" + (fieldErrors[key] ? " is-invalid" : "");
  }

  async function saveFromPairModal() {
    const ok = await onSave();
    if (ok !== false) setDialog(null);
  }

  async function confirmReset() {
    clearCpuTierOverrides();
    setTierOverrides({});
    setSelectedTier(null);
    await onResetDefaults();
    setCacheStats(null);
    setCacheError("");
    setDialog(null);
  }

  async function handleInspectCache() {
    if (!running) {
      setCacheError(t("workerNotRunningForAction"));
      return;
    }
    setCacheBusy(true);
    setCacheError("");
    try {
      const total = await inspectCache();
      setCacheStats({ total, cleared: false });
    } catch (err) {
      setCacheError(formatUiError(err, t));
    } finally {
      setCacheBusy(false);
    }
  }

  async function handleClearCache() {
    if (!running) {
      setCacheError(t("workerNotRunningForAction"));
      setDialog(null);
      return;
    }
    setCacheBusy(true);
    setCacheError("");
    try {
      const total = await clearCache();
      setCacheStats({ total, cleared: true });
      setDialog(null);
    } catch (err) {
      setCacheError(formatUiError(err, t));
      setDialog(null);
    } finally {
      setCacheBusy(false);
    }
  }

  async function handleSingleProbe(key: DesktopProbeKey) {
    if (!running) {
      setProbes((prev) => ({
        ...prev,
        [key]: { ok: false, detail: t("workerNotRunningForAction") },
      }));
      return;
    }
    setActiveProbe(key);
    try {
      const res = await runProbe(key);
      setProbes((prev) => ({
        ...prev,
        [key]: { ok: res.ok, detail: res.details?.join(" · ") ?? "" },
      }));
    } catch (err) {
      setProbes((prev) => ({ ...prev, [key]: { ok: false, detail: formatUiError(err, t) } }));
    } finally {
      setActiveProbe("");
    }
  }

  async function handleRunAllChecks() {
    await onDoctor();
    if (!running) {
      setProbes((prev) => {
        const next = { ...prev };
        for (const key of probeKeys) {
          next[key] = { ok: false, detail: t("workerNotRunningForAction") };
        }
        return next;
      });
      return;
    }
    for (const key of probeKeys) {
      setActiveProbe(key);
      try {
        const res = await runProbe(key);
        setProbes((prev) => ({
          ...prev,
          [key]: { ok: res.ok, detail: res.details?.join(" · ") ?? "" },
        }));
      } catch (err) {
        setProbes((prev) => ({ ...prev, [key]: { ok: false, detail: formatUiError(err, t) } }));
      }
    }
    setActiveProbe("");
  }

  const pairCard = configured ? (
    <section className="settings-card pair-card" aria-label={t("pairConnTitle")}>
      <div className="settings-card-header">
        <div className="settings-card-title">
          <LockKeyhole size={18} aria-hidden="true" />
          <div>
            <h3>{t("pairConnTitle")}</h3>
          </div>
        </div>
        <span className="task-chip is-ok">{t("dashKeychainTag")}</span>
      </div>
      <div className="settings-card-body pair-bound-body">
        <div className="pair-endpoint">
          <span className="intake-meta-label">{t("pairServerURL")}</span>
          <code className="pair-endpoint-url">{serverDisplay}</code>
        </div>
        <div className="pair-bound-actions">
          <button
            type="button"
            className="button"
            disabled={busy}
            onClick={() => setDialog("pair")}
          >
            <KeyRound size={14} aria-hidden="true" />
            <span>{t("pairRotateBtn")}</span>
          </button>
          <a className="button" href={serverDisplay} target="_blank" rel="noreferrer">
            <ExternalLink size={14} aria-hidden="true" />
            <span>{t("openNAS")}</span>
          </a>
        </div>
      </div>
    </section>
  ) : (
    <section className="settings-card pair-card is-unpaired" aria-label={t("pairTitle")}>
      <div className="settings-card-header">
        <div className="settings-card-title">
          <Link2 size={18} aria-hidden="true" />
          <div>
            <h3>
              {t("pairTitle")}
              <HintTip text={t("pairDesc")} align="start" />
            </h3>
          </div>
        </div>
        <span className="status status-needs_verification">{t("unpaired")}</span>
      </div>
      <div className="settings-card-body">
        <PairFields
          cfg={cfg}
          apiKeyInput={apiKeyInput}
          urlError={fieldErrors.server_url}
          busy={busy}
          t={t}
          onUpdateCfg={onUpdateCfg}
          onApiKeyChange={onApiKeyChange}
          onParsePair={onParsePair}
        />
      </div>
    </section>
  );

  const choice = worker?.decision;
  function changeRule(key: keyof import("./types").IntakeRules, value: boolean) {
    if (!choice || !onDesk) return;
    const { ask, acOnly, yieldOnBattery } = choice;
    onDesk({ action: "settings", rules: { ask, acOnly, yieldOnBattery, [key]: value } });
  }
  const intakeCard = (
    <section className="settings-card" aria-label={t("localIntake")}>
      <div className="settings-card-header">
        <div className="settings-card-title">
          <Radio size={18} aria-hidden="true" />
          <div>
            <h3>
              {t("localIntake")}
              <HintTip
                align="start"
                text={
                  !running
                    ? t("intakeStartHint")
                    : t(
                        currentMode === "paused"
                          ? "pausedHint"
                          : currentMode === "manual"
                            ? "manualHint"
                            : "automaticHint"
                      )
                }
              />
            </h3>
          </div>
        </div>
        <div className="intake-segment" role="radiogroup" aria-label={t("intakeMode")} aria-busy={busy}>
          {intakeOptions.map(([key, label]) => {
            const active = running && currentMode === key;
            const tone = active && key === "paused" ? " is-paused" : active ? " is-active" : "";
            return (
              <button
                key={key}
                type="button"
                role="radio"
                aria-checked={active}
                disabled={!running || busy}
                className={"intake-segment-btn" + tone}
                onClick={() => onSetIntake(key)}
              >
                {t(label)}
              </button>
            );
          })}
        </div>
      </div>
      {running && worker && (
        <div className="settings-card-body">
          {choice && <>
            <ToggleRow label={t("askEach")} hint={t("askHelp")} status={choice.ask ? t("imagesHeld") : undefined}
              checked={choice.ask} disabled={busy} onChange={on => changeRule("ask", on)} />
            <ToggleRow label={t("acOnly")} checked={choice.acOnly} disabled={busy} onChange={on => changeRule("acOnly", on)} />
            {choice.acOnly && <ToggleRow label={t("batteryYield")} hint={t("batteryHelp")}
              checked={choice.yieldOnBattery} disabled={busy} onChange={on => changeRule("yieldOnBattery", on)} />}
            {currentMode !== "paused" && <div className="desktop-power-row">
              <span>{choice.block ? t(choice.block) : t("localIntake")}{choice.until > 0 && " " + stamp(choice.until, lang)}</span>
              <button type="button" className="button" disabled={busy} onClick={() => onDesk?.({action: choice.until ? "resume" : "hour"})}>
                {t(choice.until ? "trayResume" : "pauseHour")}
              </button>
            </div>}
          </>}
          <dl className="intake-meta-grid">
            <div className="intake-meta-item">
              <dt className="intake-meta-label">{t("dispatchMode")}</dt>
              <dd className="intake-meta-value">
                {t(worker.intake.protocol === "managed" ? "managedMode" : "observeMode")}
              </dd>
            </div>
            <div className="intake-meta-item">
              <dt className="intake-meta-label">{t("nodeStatus")}</dt>
              <dd className="intake-meta-value">
                {t(intakeStates[worker.intake.state] || "nodeWaiting")}
              </dd>
            </div>
            <div className="intake-meta-item">
              <dt className="intake-meta-label">{t("lastReport")}</dt>
              <dd className="intake-meta-value">{stamp(worker.intake.lastReport, lang)}</dd>
            </div>
            {!!worker.intake.interval && (
              <div className="intake-meta-item">
                <dt className="intake-meta-label">{t("reportInterval")}</dt>
                <dd className="intake-meta-value">
                  {t("beatPeriod", { seconds: String(worker.intake.interval) })}
                </dd>
              </div>
            )}
          </dl>
          {(worker.intake.rejected ?? 0) > 0 && (
            <p className="settings-card-desc" role="status">
              {t("unsupportedProfiles", { count: String(worker.intake.rejected ?? 0) })}
            </p>
          )}
        </div>
      )}
    </section>
  );

  const scopeCard = (
    <section className="settings-card desktop-runtime-card" aria-label={t("policyTasks")}>
      <div className="settings-card-header">
        <div className="settings-card-title">
          <SlidersHorizontal size={18} aria-hidden="true" />
          <div>
            <h3>
              {t("policyTasks")}
              <HintTip text={t("tasksHint")} align="start" />
            </h3>
          </div>
        </div>
        {dirty && <span className="task-chip is-warn">{t("saveBarDirty")}</span>}
      </div>
      <div className="settings-card-body">
        <div className="settings-grid-two">
          {taskKinds.map((kind) => (
            <ToggleRow
              key={kind}
              label={t(kind)}
              disabled={busy}
              checked={policy.jobs.includes(kind)}
              onChange={(on) => onUpdatePolicy({ jobs: updateTaskKinds(policy.jobs, kind, on) })}
            />
          ))}
        </div>
        <ScheduleBlock
          t={t}
          label={t("workHours")}
          value={policy.hours}
          error={fieldErrors.hours}
          disabled={busy}
          onChange={(hours) => onUpdatePolicy({ hours })}
        />
        <ToggleRow
          label={t("autoStart")}
          hint={t("autoStartHint")}
          disabled={busy}
          checked={cfg.auto_start}
          onChange={(auto_start) => onUpdateCfg({ auto_start })}
        />
        <div className="desktop-power-row">
          <span className="hint-label">
            <span className="intake-meta-label">{t("powerGuardTitle")}</span>
            <HintTip text={t("powerGuardHint")} align="start" />
          </span>
          <span className="status status-completed">60s</span>
        </div>
      </div>
    </section>
  );

  const selectedMissingBackend =
    policy.gpu_enabled &&
    policy.gpu_backend !== "auto" &&
    !detectedBackends.includes(policy.gpu_backend);

  const hasCleanableFiles = Boolean(
    cacheStats && !cacheError && !cacheStats.cleared && cacheStats.total.files > 0
  );

  return (
    <div className="settings-page">
      <div className="policy-navigation">
        <nav className="settings-tabs" aria-label={t("settings")}>
          {settingsTabs.map((key) => {
            const Icon = tabIcons[key];
            const active = key === tab;
            return (
              <button
                key={key}
                type="button"
                className={"settings-tab" + (active ? " active" : "")}
                aria-pressed={active}
                onClick={() => onTab(key)}
              >
                <Icon size={16} aria-hidden="true" />
                <span>{t("tab_" + key)}</span>
              </button>
            );
          })}
        </nav>
        <button
          type="button"
          className="button policy-maintain"
          aria-haspopup="dialog"
          disabled={busy || Boolean(activeProbe)}
          onClick={() => setDialog("maintenance")}
        >
          <Wrench size={15} aria-hidden="true" />
          <span>{t("maintenance")}</span>
        </button>
      </div>

      {tab === "connection" && (
        <div className="policy-general-layout">
          <div className="desktop-settings-top">
            {configured ? (
              <>
                <div className="policy-col policy-general-left">
                  {pairCard}
                  {intakeCard}
                </div>
                {scopeCard}
              </>
            ) : (
              <>
                {pairCard}
                {intakeCard}
                {scopeCard}
              </>
            )}
          </div>

          <section className="settings-card settings-appearance-card" aria-label={t("appearanceTitle")}>
            <div className="settings-card-header">
              <div className="settings-card-title">
                <Palette size={18} aria-hidden="true" />
                <div>
                  <h3>
                    {t("appearanceTitle")}
                    <HintTip text={t("appearanceDesc")} align="start" />
                  </h3>
                </div>
              </div>
            </div>
            <div className="settings-card-body">
              <div className="settings-grid-two settings-appearance-grid">
                <label className="settings-field">
                  <span>{t("language")}</span>
                  <select className="language" value={locale} onChange={(e) => setLocale(e.target.value as Locale)}>
                    <option value="zh-CN">简体中文</option>
                    <option value="zh-TW">繁體中文</option>
                    <option value="en">English</option>
                  </select>
                </label>
                <div className="settings-field">
                  <span>{t("themeLabel")}</span>
                  <div className="intake-segment" role="radiogroup" aria-label={t("themeLabel")}>
                    <button
                      type="button"
                      role="radio"
                      aria-checked={theme === "light"}
                      className={"intake-segment-btn desktop-theme-opt" + (theme === "light" ? " is-active" : "")}
                      onClick={() => setTheme("light")}
                    >
                      <Sun size={14} aria-hidden="true" />
                      <span>{t("themeLight")}</span>
                    </button>
                    <button
                      type="button"
                      role="radio"
                      aria-checked={theme === "dark"}
                      className={"intake-segment-btn desktop-theme-opt" + (theme === "dark" ? " is-active" : "")}
                      onClick={() => setTheme("dark")}
                    >
                      <Moon size={14} aria-hidden="true" />
                      <span>{t("themeDark")}</span>
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </section>
        </div>
      )}

      {tab === "performance" && (
        <div className="policy-split">
          <section className="settings-card desktop-runtime-card" aria-label={t("policyThreads")}>
            <div className="settings-card-header">
              <div className="settings-card-title">
                <Cpu size={18} aria-hidden="true" />
                <div>
                  <h3>
                    {t("policyThreads")}
                    <HintTip text={t("threadHint", { count: threadLimit })} align="start" />
                  </h3>
                </div>
              </div>
            </div>
            <div className="settings-card-body">
              <div className="settings-hero-input-row" role="group" aria-label={t("tier")}>
                {allCpuTiers.map((k) => (
                  <button
                    key={k}
                    type="button"
                    aria-pressed={activeTier === k}
                    className={activeTier === k ? "primary" : "button"}
                    disabled={busy}
                    onClick={() => {
                      setSelectedTier(k);
                      const preset = resolveCpuTierPreset(k, threadLimit, tierOverrides);
                      onUpdateCfg({ threads: preset.threads });
                      onUpdatePolicy({ encode_threads: preset.encode_threads, max_load: preset.max_load });
                    }}
                  >
                    {t("tier_" + k)}
                  </button>
                ))}
              </div>
              <div className="settings-grid-two">
                <label className={fieldClass("threads")}>
                  <span>{t("decoder")}</span>
                  <input
                    type="number"
                    min={0}
                    max={threadLimit}
                    value={Number.isFinite(cfg.threads) ? cfg.threads : ""}
                    onChange={(e) => {
                      const next = e.target.valueAsNumber;
                      onUpdateCfg({ threads: next });
                      rememberTierEdit(next, policy.encode_threads, policy.max_load);
                    }}
                  />
                  {fieldErrors.threads && <small className="field-error">{fieldErrors.threads}</small>}
                </label>
                <label className={fieldClass("encode_threads")}>
                  <span className="hint-label">
                    <span>{t("threadCap")}</span>
                    <HintTip text={t("followPreset")} align="start" />
                  </span>
                  <input
                    type="number"
                    min={0}
                    max={threadLimit}
                    value={Number.isFinite(policy.encode_threads) ? policy.encode_threads : ""}
                    onChange={(e) => {
                      const next = e.target.valueAsNumber;
                      onUpdatePolicy({ encode_threads: next });
                      rememberTierEdit(cfg.threads, next, policy.max_load);
                    }}
                  />
                  {fieldErrors.encode_threads && (
                    <small className="field-error">{fieldErrors.encode_threads}</small>
                  )}
                </label>
                <label className={fieldClass("max_load")}>
                  <span className="hint-label">
                    <span>{t("loadCap")} · %</span>
                    <HintTip text={t("loadHint")} align="start" />
                  </span>
                  <input
                    type="number"
                    min={0}
                    max={100}
                    value={Number.isFinite(policy.max_load) ? policy.max_load : ""}
                    onChange={(e) => {
                      const next = e.target.valueAsNumber;
                      onUpdatePolicy({ max_load: next });
                      rememberTierEdit(cfg.threads, policy.encode_threads, next);
                    }}
                  />
                  {fieldErrors.max_load && <small className="field-error">{fieldErrors.max_load}</small>}
                </label>
                <label className={fieldClass("memory_gib")}>
                  <span>{t("memoryReserve")} · GiB</span>
                  <input
                    type="number"
                    min={0}
                    max={1024}
                    step="any"
                    value={Number.isFinite(policy.memory_gib) ? policy.memory_gib : ""}
                    onChange={(e) => onUpdatePolicy({ memory_gib: e.target.valueAsNumber })}
                  />
                  {fieldErrors.memory_gib && <small className="field-error">{fieldErrors.memory_gib}</small>}
                </label>
              </div>
              <AdvancedSection title={t("cpuAdvanced")}>
                <div className="settings-grid-two">
                  <label className={fieldClass("timeout_s")}>
                    <span>{t("decodeTimeout")} · s</span>
                    <input
                      type="number"
                      min={30}
                      max={86400}
                      value={Number.isFinite(policy.timeout_s) ? policy.timeout_s : ""}
                      onChange={(e) => onUpdatePolicy({ timeout_s: e.target.valueAsNumber })}
                    />
                    {fieldErrors.timeout_s && <small className="field-error">{fieldErrors.timeout_s}</small>}
                  </label>
                </div>
                <div className="hint-label">
                  <strong>{t("encoder")}</strong>
                  <HintTip text={t("codecHint")} align="start" />
                </div>
                <div className="settings-grid-two">
                  {(["x264", "x265"] as const).map((k) => {
                    const avail = encoders.length === 0 || encoders.includes("lib" + k);
                    return (
                      <ToggleRow
                        key={k}
                        label={k === "x264" ? "H.264 · libx264" : "H.265 · libx265"}
                        status={t(avail ? "enabled" : "noTool")}
                        disabled={busy || !avail}
                        checked={avail && policy[k]}
                        onChange={(on) => onUpdatePolicy({ [k]: on })}
                      />
                    );
                  })}
                </div>
              </AdvancedSection>
            </div>
          </section>

          <section className="settings-card desktop-runtime-card" aria-label={t("gpuPolicy")}>
            <div className="settings-card-header">
              <div className="settings-card-title">
                <ShieldCheck size={18} aria-hidden="true" />
                <div>
                  <h3>
                    {t("gpuPolicy")}
                    <HintTip text={t("gpuHint")} align="start" />
                  </h3>
                </div>
              </div>
            </div>
            <div className="settings-card-body">
              <ToggleRow
                label={t("gpuPrefer")}
                hint={t("gpuPreferHint")}
                disabled={busy}
                checked={policy.gpu_enabled}
                onChange={(gpu_enabled) => onUpdatePolicy({ gpu_enabled })}
              />
              <div className="desktop-hw-strip">
                <span className="intake-meta-label">{t("gpuDetected")}</span>
                <div className="desktop-hw-tags">
                  {detectedBackends.length > 0 ? (
                    detectedBackends.map((b) => (
                      <span key={b} className="task-chip is-ok">
                        {t("gpuBackend_" + b)}
                      </span>
                    ))
                  ) : (
                    <span className="settings-card-desc">{t("gpuNoneDetected")}</span>
                  )}
                </div>
              </div>
              <fieldset disabled={!policy.gpu_enabled || busy} className="policy-controls">
                <div className="settings-grid-two">
                  <label className="settings-field">
                    <span>{t("gpuBackend")}</span>
                    <select
                      value={policy.gpu_backend}
                      onChange={(e) =>
                        onUpdatePolicy({ gpu_backend: e.target.value as GpuBackendChoice })
                      }
                    >
                      <option value="auto">{t("gpuBackendAuto")}</option>
                      {hardwareBackends.map((b) => (
                        <option key={b} value={b}>
                          {t("gpuBackend_" + b)}
                        </option>
                      ))}
                    </select>
                    {selectedMissingBackend && (
                      <small className="field-hint-warn">{t("gpuNotDetectedHint")}</small>
                    )}
                  </label>
                  <label className="settings-field">
                    <span>{t("whichGPU")}</span>
                    <select
                      value={policy.gpu_device}
                      onChange={(e) => onUpdatePolicy({ gpu_device: Number(e.target.value) })}
                    >
                      <option value={-1}>{t("gpuAuto")}</option>
                      {adapters.map((g) => (
                        <option key={g.index} value={g.index}>
                          GPU {g.index} · {g.name}
                        </option>
                      ))}
                    </select>
                  </label>
                  <label className={fieldClass("gpu_quality")}>
                    <span className="hint-label">
                      <span>{t("gpuQuality")}</span>
                      <HintTip text={t("gpuQualityHint")} align="start" />
                    </span>
                    <input
                      type="number"
                      min={1}
                      max={51}
                      step="any"
                      value={Number.isFinite(policy.gpu_quality) ? policy.gpu_quality : ""}
                      onChange={(e) => onUpdatePolicy({ gpu_quality: e.target.valueAsNumber })}
                    />
                    {fieldErrors.gpu_quality && (
                      <small className="field-error">{fieldErrors.gpu_quality}</small>
                    )}
                  </label>
                  <label className="settings-field">
                    <span>{t("gpuSpeed")}</span>
                    <select
                      value={policy.gpu_preset}
                      onChange={(e) =>
                        onUpdatePolicy({ gpu_preset: e.target.value as GpuSpeedPreset })
                      }
                    >
                      <option value="fast">{t("gpuSpeed_fast")}</option>
                      <option value="balanced">{t("gpuSpeed_balanced")}</option>
                      <option value="quality">{t("gpuSpeed_quality")}</option>
                    </select>
                  </label>
                </div>
                <AdvancedSection title={t("gpuAdvanced")}>
                  <label className={fieldClass("gpu_min_vram_mib")}>
                    <span className="hint-label">
                      <span>{t("minVRAM")} · MiB</span>
                      <HintTip text={t("minVRAMHint")} align="start" />
                    </span>
                    <input
                      type="number"
                      min={0}
                      max={8192}
                      value={Number.isFinite(policy.gpu_min_vram_mib) ? policy.gpu_min_vram_mib : ""}
                      onChange={(e) =>
                        onUpdatePolicy({ gpu_min_vram_mib: e.target.valueAsNumber })
                      }
                    />
                    {fieldErrors.gpu_min_vram_mib && (
                      <small className="field-error">{fieldErrors.gpu_min_vram_mib}</small>
                    )}
                  </label>
                  <ToggleRow
                    label={t("gpuFallback")}
                    hint={t("gpuFallbackHint")}
                    checked={policy.gpu_fallback_cpu}
                    onChange={(gpu_fallback_cpu) => onUpdatePolicy({ gpu_fallback_cpu })}
                  />
                  <ScheduleBlock
                    t={t}
                    label={t("gpuHours")}
                    value={policy.gpu_hours}
                    error={fieldErrors.gpu_hours}
                    disabled={!policy.gpu_enabled || busy}
                    onChange={(gpu_hours) => onUpdatePolicy({ gpu_hours })}
                  />
                </AdvancedSection>
              </fieldset>
            </div>
          </section>
        </div>
      )}

      {tab === "storage" && (
        <div className="settings-stack">
          <div className="policy-split">
            <section className="settings-card desktop-runtime-card" aria-label={t("diskPolicy")}>
              <div className="settings-card-header">
                <div className="settings-card-title">
                  <HardDrive size={18} aria-hidden="true" />
                  <div>
                    <h3>
                      {t("diskPolicy")}
                      <HintTip text={t("diskHint")} align="start" />
                    </h3>
                  </div>
                </div>
              </div>
              <div className="settings-card-body">
                <div className="settings-field">
                  <span>{t("workDir")}</span>
                  <input type="text" readOnly value={cfg.work_dir || t("workDirDefault")} />
                  <div className="desktop-dir-actions">
                    <button type="button" className="button" disabled={busy} onClick={onChooseWorkDir}>
                      <FolderOpen size={14} aria-hidden="true" />
                      <span>{t("chooseFolder")}</span>
                    </button>
                    <button
                      type="button"
                      className="button"
                      disabled={busy || !cfg.work_dir}
                      onClick={() => onUpdateCfg({ work_dir: "" })}
                    >
                      <RotateCcw size={14} aria-hidden="true" />
                      <span>{t("resetDefault")}</span>
                    </button>
                  </div>
                </div>
                <div className="settings-grid-two">
                  <label className={fieldClass("quota_gib")}>
                    <span>{t("quotaGib")}</span>
                    <input
                      type="number"
                      min={8}
                      max={4096}
                      value={Number.isFinite(cfg.quota_gib) ? cfg.quota_gib : ""}
                      onChange={(e) => onUpdateCfg({ quota_gib: e.target.valueAsNumber })}
                    />
                    {fieldErrors.quota_gib && <small className="field-error">{fieldErrors.quota_gib}</small>}
                  </label>
                  <label className={fieldClass("reserve_gib")}>
                    <span>{t("reserve")} · GiB</span>
                    <input
                      type="number"
                      min={1}
                      max={4096}
                      step="any"
                      value={Number.isFinite(policy.reserve_gib) ? policy.reserve_gib : ""}
                      onChange={(e) => onUpdatePolicy({ reserve_gib: e.target.valueAsNumber })}
                    />
                    {fieldErrors.reserve_gib && (
                      <small className="field-error">{fieldErrors.reserve_gib}</small>
                    )}
                  </label>
                  <label className={fieldClass("cache_hours")}>
                    <span className="hint-label">
                      <span>{t("retention")} · h</span>
                      <HintTip text={t("retentionHint")} align="start" />
                    </span>
                    <input
                      type="number"
                      min={0}
                      max={8760}
                      value={Number.isFinite(policy.cache_hours) ? policy.cache_hours : ""}
                      onChange={(e) => onUpdatePolicy({ cache_hours: e.target.valueAsNumber })}
                    />
                    {fieldErrors.cache_hours && (
                      <small className="field-error">{fieldErrors.cache_hours}</small>
                    )}
                  </label>
                </div>
                <div className="settings-grid-two">
                  <ToggleRow
                    label={t("reusable")}
                    disabled={busy || !policy.cache_hours}
                    checked={Boolean(policy.cache_hours) && policy.reuse}
                    onChange={(reuse) => onUpdatePolicy({ reuse })}
                  />
                  <ToggleRow
                    label={t("autoClean")}
                    disabled={busy || !policy.cache_hours}
                    checked={Boolean(policy.cache_hours) && policy.auto_clean}
                    onChange={(auto_clean) => onUpdatePolicy({ auto_clean })}
                  />
                </div>
              </div>
            </section>

            <section className="settings-card desktop-runtime-card" aria-label={t("policyTraffic")}>
              <div className="settings-card-header">
                <div className="settings-card-title">
                  <SlidersHorizontal size={18} aria-hidden="true" />
                  <div>
                    <h3>
                      {t("policyTraffic")}
                      <HintTip text={t("transferHint")} align="start" />
                    </h3>
                  </div>
                </div>
              </div>
              <div className="settings-card-body">
                <div className="settings-grid-two">
                  <label className={fieldClass("rate_mib_s")}>
                    <span>{t("transferRate")} · MiB/s</span>
                    <input
                      type="number"
                      min={1}
                      max={256}
                      step="any"
                      value={Number.isFinite(policy.rate_mib_s) ? policy.rate_mib_s : ""}
                      onChange={(e) => onUpdatePolicy({ rate_mib_s: e.target.valueAsNumber })}
                    />
                    {fieldErrors.rate_mib_s && (
                      <small className="field-error">{fieldErrors.rate_mib_s}</small>
                    )}
                  </label>
                  <label className={fieldClass("range_kib")}>
                    <span>{t("blockSize")} · KiB</span>
                    <input
                      type="number"
                      min={256}
                      max={8192}
                      value={Number.isFinite(policy.range_kib) ? policy.range_kib : ""}
                      onChange={(e) => onUpdatePolicy({ range_kib: e.target.valueAsNumber })}
                    />
                    {fieldErrors.range_kib && <small className="field-error">{fieldErrors.range_kib}</small>}
                  </label>
                  <label className={fieldClass("gallery_wait_s")}>
                    <span className="hint-label">
                      <span>{t("pollTime")} · s</span>
                      <HintTip text={t("pollHint")} align="start" />
                    </span>
                    <input
                      type="number"
                      min={0}
                      max={10}
                      value={Number.isFinite(policy.gallery_wait_s) ? policy.gallery_wait_s : ""}
                      onChange={(e) => onUpdatePolicy({ gallery_wait_s: e.target.valueAsNumber })}
                    />
                    {fieldErrors.gallery_wait_s && (
                      <small className="field-error">{fieldErrors.gallery_wait_s}</small>
                    )}
                  </label>
                </div>
                <div className="settings-hero-input-row policy-quick-actions">
                  <button
                    type="button"
                    className="button"
                    disabled={busy}
                    onClick={() => onUpdatePolicy({ gallery_wait_s: 8 })}
                  >
                    {t("quickGallery")}
                  </button>
                  <button
                    type="button"
                    className="text-button"
                    disabled={busy}
                    onClick={() =>
                      onUpdatePolicy({ rate_mib_s: 24, range_kib: 4096, gallery_wait_s: 4 })
                    }
                  >
                    {t("trafficDefault", { rate: bytes(24 * 1024 * 1024) })}
                  </button>
                </div>
              </div>
            </section>
          </div>

          <section className="settings-card policy-inline-card" aria-label={t("cleanTitle")}>
            <div className="settings-card-header">
              <div className="settings-card-title">
                <div>
                  <h3>
                    {t("cleanTitle")}
                    <HintTip text={t("cleanHint")} align="start" />
                  </h3>
                </div>
              </div>
            </div>
            <div className="settings-card-body">
              <div className="policy-clean-info">
                {cacheError && (
                  <span role="status" className="policy-problem">
                    {cacheError}
                  </span>
                )}
                {cacheStats && !cacheError && (
                  <span role="status" className="settings-card-desc">
                    {cacheStats.cleared
                      ? t("cleaned", {
                          count: cacheStats.total.files,
                          size: bytes(cacheStats.total.bytes),
                        })
                      : cacheStats.total.files > 0
                        ? t("cleanable", {
                            count: cacheStats.total.files,
                            size: bytes(cacheStats.total.bytes),
                          })
                        : t("cleanableEmpty")}
                  </span>
                )}
              </div>
              {hasCleanableFiles ? (
                <button
                  type="button"
                  className="button policy-danger-btn"
                  disabled={busy || cacheBusy || dirty}
                  onClick={() => setDialog("clear")}
                >
                  {t(cacheBusy ? "loading" : "clearCache")}
                </button>
              ) : (
                <button
                  type="button"
                  className="button"
                  disabled={busy || cacheBusy || dirty}
                  onClick={() => void handleInspectCache()}
                >
                  {t(cacheBusy ? "loading" : "inspectCache")}
                </button>
              )}
            </div>
          </section>
        </div>
      )}

      <div
        className={
          "settings-save-bar" +
          (formError || (!dirty && policyReason) ? " is-problem" : dirty || policyMeta?.pending ? " is-dirty" : "")
        }
      >
        <div className="settings-save-info" role="status">
          <div className="settings-save-info-row">
            <strong className={formError || (!dirty && policyReason) ? "policy-problem" : ""}>
              {saveStatusText}
            </strong>
            <HintTip text={t(running ? "saveBarTabsApplyRunning" : "saveBarTabsApplyStopped")} align="start" />
          </div>
        </div>
        <div className="settings-save-actions">
          {dirty && (
            <button type="button" className="button" disabled={busy} onClick={onDiscard}>
              <span>{t("policyDiscard")}</span>
            </button>
          )}
          <button
            type="button"
            className="primary"
            disabled={busy || !dirty || formError}
            onClick={() => void onSave()}
          >
            <Save size={14} aria-hidden="true" />
            <span>{t("saveConfig")}</span>
          </button>
        </div>
      </div>

      {dialog === "pair" && (
        <Modal title={t("pairRotateTitle")} t={t} onClose={() => setDialog(null)}>
          <p className="pair-modal-desc">{t("pairRotateDesc")}</p>
          <PairFields
            cfg={cfg}
            apiKeyInput={apiKeyInput}
            urlError={fieldErrors.server_url}
            busy={busy}
            t={t}
            onUpdateCfg={onUpdateCfg}
            onApiKeyChange={onApiKeyChange}
            onParsePair={onParsePair}
          />
          <div className="modal-actions">
            <button type="button" className="button" disabled={busy} onClick={() => setDialog(null)}>
              {t("close")}
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy || formError}
              onClick={() => void saveFromPairModal()}
            >
              <Save size={14} aria-hidden="true" />
              <span>{t("saveConfig")}</span>
            </button>
          </div>
        </Modal>
      )}

      {dialog === "maintenance" && (
        <MaintenanceDialog
          cfg={cfg}
          status={status}
          doctor={doctor}
          policy={policy}
          probes={probes}
          activeProbe={activeProbe}
          busy={busy}
          t={t}
          onDoctor={() => void onDoctor()}
          onRunProbe={(k) => void handleSingleProbe(k)}
          onRunAll={() => void handleRunAllChecks()}
          onUpdate={onUpdate}
          onReset={() => setDialog("reset")}
          onClose={() => setDialog(null)}
        />
      )}

      {dialog === "reset" && (
        <Modal title={t("resetSettingsTitle")} t={t} onClose={() => setDialog("maintenance")}>
          <p className="pair-modal-desc">{t("resetSettingsConfirm")}</p>
          <div className="modal-actions">
            <button
              type="button"
              className="button"
              disabled={busy}
              onClick={() => setDialog("maintenance")}
            >
              {t("close")}
            </button>
            <button
              type="button"
              className="primary"
              disabled={busy}
              onClick={() => void confirmReset()}
            >
              <RotateCcw size={14} aria-hidden="true" />
              <span>{t("resetDefault")}</span>
            </button>
          </div>
        </Modal>
      )}

      {dialog === "clear" && (
        <Modal title={t("clearCache")} t={t} onClose={() => setDialog(null)}>
          <p className="pair-modal-desc">{t("clearConfirm")}</p>
          <div className="modal-actions">
            <button type="button" className="button" disabled={cacheBusy} onClick={() => setDialog(null)}>
              {t("close")}
            </button>
            <button
              type="button"
              className="primary"
              disabled={cacheBusy}
              onClick={() => void handleClearCache()}
            >
              <span>{t("clearCache")}</span>
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
