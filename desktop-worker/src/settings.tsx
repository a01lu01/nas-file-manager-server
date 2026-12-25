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
import { bytes, parsePairingUri, stamp } from "./model";
import {
  cpuBudgetOf,
  cpuTierPreset,
  cpuTiers,
  detectHardwareBackends,
  hardwareBackends,
  selectedCpuTier,
  settingsTabs,
  taskKinds,
  updateTaskKinds,
} from "./policy-model";
import { Modal } from "./shell";
import type { T } from "./i18n";
import type {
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

// 严格白名单脱敏导出：不含 Server 地址、节点 ID/名称、本机路径与 API 密钥。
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
    version: worker?.version ?? "0.2.0",
    build: worker?.build ?? "",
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
  disabled,
  onChange,
}: {
  t: T;
  label: string;
  value: TimeWindow | null;
  disabled?: boolean;
  onChange: (next: TimeWindow | null) => void;
}) {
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
        <div className="policy-grid">
          <label className="settings-field">
            <span>{t("window_start")}</span>
            <input
              type="time"
              required
              disabled={disabled}
              value={value.start}
              onChange={(e) => onChange({ ...value, start: e.target.value })}
            />
          </label>
          <label className="settings-field">
            <span>{t("window_end")}</span>
            <input
              type="time"
              required
              disabled={disabled}
              value={value.end}
              onChange={(e) => onChange({ ...value, end: e.target.value })}
            />
          </label>
          <label className="settings-field">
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
  onDoctor,
  onRunProbe,
  onRunAll,
  onReset,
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
  onDoctor: () => void;
  onRunProbe: (key: DesktopProbeKey) => void;
  onRunAll: () => void;
  onReset: () => void;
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
                        <strong>
                          <code>{b.name}</code>
                        </strong>
                        <span>
                          {[
                            b.version_line || "—",
                            b.sha256 ? "SHA-256 " + b.sha256.slice(0, 16) + "…" : "",
                          ]
                            .filter(Boolean)
                            .join(" · ")}
                        </span>
                      </div>
                      <span className={"status " + (ok ? "status-completed" : "status-failed")}>
                        {ok ? "OK" : "FAIL"}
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
                const desc = isRunning
                  ? t("loading")
                  : res
                    ? [t(res.ok ? "probePassed" : "probeFailed"), res.detail].filter(Boolean).join(" · ")
                    : t("notChecked");
                return (
                  <div className="settings-toggle-row" key={k}>
                    <div className="settings-toggle-text">
                      <strong>{t("probe_" + k)}</strong>
                      <span role="status">{desc}</span>
                    </div>
                    <button
                      type="button"
                      className="button"
                      disabled={checking}
                      onClick={() => onRunProbe(k)}
                    >
                      {t("runProbe")}
                    </button>
                  </div>
                );
              })}
            </div>
            <div className="settings-hero-input-row">
              <button
                type="button"
                className="button"
                disabled={checking}
                onClick={() => downloadDiagnostic(cfg, status, doctor, policy, probes)}
              >
                <Download size={15} aria-hidden="true" />
                <span>{t("exportChecks")}</span>
              </button>
              <button
                type="button"
                className="button"
                disabled={checking}
                onClick={onDoctor}
              >
                <ShieldCheck size={14} aria-hidden="true" />
                <span>{t("runDoctor")}</span>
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
  busy,
  t,
  onUpdateCfg,
  onApiKeyChange,
  onParsePair,
}: {
  cfg: DesktopConfigView;
  apiKeyInput: string;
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
        <label className="settings-field">
          <span>{t("pairServerURL")}</span>
          <input
            type="url"
            value={cfg.server_url}
            placeholder="https://nas.example.com:5301/nfm-dev/"
            onChange={(e) => onUpdateCfg({ server_url: e.target.value })}
          />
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

function invalidWindow(w: TimeWindow | null): boolean {
  return Boolean(w && (!w.start || !w.end || w.start === w.end || !w.timezone.trim()));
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
  onDoctor,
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
  onDoctor: () => Promise<void> | void;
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

  useEffect(() => {
    if (initialDialog === "maintenance") setDialog("maintenance");
  }, [initialDialog]);

  const worker = status?.worker ?? null;
  const running = Boolean(status?.running);
  const currentMode: IntakeMode = worker?.intake.mode ?? "auto";
  const serverDisplay = cfg.server_url.trim().replace(/\/+$/, "");
  const configured = Boolean(serverDisplay && cfg.has_api_key);
  const threadLimit = cpuBudgetOf(worker);
  const detectedBackends = detectHardwareBackends(worker);
  const adapters = worker?.system.adapters ?? [];
  const encoders = worker?.encoders ?? [];
  const activeTier = selectedCpuTier(cfg.threads, policy.encode_threads, policy.max_load, threadLimit);

  const invalidUrl =
    Boolean(cfg.server_url.trim()) && !cfg.server_url.trim().startsWith("https://");
  const invalidNumbers =
    !Number.isFinite(cfg.threads) ||
    cfg.threads < 0 ||
    cfg.threads > threadLimit ||
    !Number.isFinite(policy.encode_threads) ||
    policy.encode_threads < 0 ||
    policy.encode_threads > threadLimit ||
    !Number.isFinite(policy.max_load) ||
    policy.max_load < 0 ||
    policy.max_load > 100 ||
    !Number.isFinite(policy.memory_gib) ||
    policy.memory_gib < 0 ||
    policy.memory_gib > 1024 ||
    !Number.isFinite(policy.timeout_s) ||
    policy.timeout_s < 30 ||
    policy.timeout_s > 86400 ||
    !Number.isFinite(policy.gpu_quality) ||
    policy.gpu_quality < 1 ||
    policy.gpu_quality > 51 ||
    !Number.isFinite(policy.gpu_min_vram_mib) ||
    policy.gpu_min_vram_mib < 0 ||
    policy.gpu_min_vram_mib > 8192 ||
    !Number.isFinite(cfg.quota_gib) ||
    cfg.quota_gib < 8 ||
    cfg.quota_gib > 4096 ||
    !Number.isFinite(policy.reserve_gib) ||
    policy.reserve_gib < 1 ||
    policy.reserve_gib > 4096 ||
    !Number.isFinite(policy.cache_hours) ||
    policy.cache_hours < 0 ||
    policy.cache_hours > 8760 ||
    !Number.isFinite(policy.rate_mib_s) ||
    policy.rate_mib_s < 1 ||
    policy.rate_mib_s > 256 ||
    !Number.isFinite(policy.range_kib) ||
    policy.range_kib < 256 ||
    policy.range_kib > 8192 ||
    !Number.isFinite(policy.gallery_wait_s) ||
    policy.gallery_wait_s < 0 ||
    policy.gallery_wait_s > 10;
  const formError =
    invalidUrl || invalidNumbers || invalidWindow(policy.hours) || invalidWindow(policy.gpu_hours);

  const policyMeta = worker?.policy ?? null;
  const policyReason =
    policyMeta?.reason === "policy_filter" || policyMeta?.reason === "policy_damaged"
      ? policyMeta.reason
      : policyMeta?.damaged
        ? "policy_damaged"
        : "";
  const saveStatusText = formError
    ? "saveBarInvalid"
    : dirty
      ? "saveBarDirty"
      : policyMeta?.pending
        ? "policyPending"
        : policyReason
          ? policyReason
          : "saveBarActive";

  async function saveFromPairModal() {
    const ok = await onSave();
    if (ok !== false) setDialog(null);
  }

  async function confirmReset() {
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
      setCacheError(String(err));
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
      setCacheError(String(err));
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
      setProbes((prev) => ({ ...prev, [key]: { ok: false, detail: String(err) } }));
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
        setProbes((prev) => ({ ...prev, [key]: { ok: false, detail: String(err) } }));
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
          busy={busy}
          t={t}
          onUpdateCfg={onUpdateCfg}
          onApiKeyChange={onApiKeyChange}
          onParsePair={onParsePair}
        />
      </div>
    </section>
  );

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
                {[...cpuTiers, "custom" as const].map((k) => (
                  <button
                    key={k}
                    type="button"
                    aria-pressed={activeTier === k}
                    className={activeTier === k ? "primary" : "button"}
                    disabled={k === "custom" || busy}
                    onClick={() => {
                      if (k === "custom") return;
                      const preset = cpuTierPreset(k, threadLimit);
                      onUpdateCfg({ threads: preset.threads });
                      onUpdatePolicy({ encode_threads: preset.encode_threads, max_load: preset.max_load });
                    }}
                  >
                    {t("tier_" + k)}
                  </button>
                ))}
              </div>
              <div className="settings-grid-two">
                <label className="settings-field">
                  <span>{t("decoder")}</span>
                  <input
                    type="number"
                    min={0}
                    max={threadLimit}
                    value={Number.isFinite(cfg.threads) ? cfg.threads : ""}
                    onChange={(e) => onUpdateCfg({ threads: e.target.valueAsNumber })}
                  />
                </label>
                <label className="settings-field">
                  <span className="hint-label">
                    <span>{t("threadCap")}</span>
                    <HintTip text={t("followPreset")} align="start" />
                  </span>
                  <input
                    type="number"
                    min={0}
                    max={threadLimit}
                    value={Number.isFinite(policy.encode_threads) ? policy.encode_threads : ""}
                    onChange={(e) => onUpdatePolicy({ encode_threads: e.target.valueAsNumber })}
                  />
                </label>
                <label className="settings-field">
                  <span className="hint-label">
                    <span>{t("loadCap")} · %</span>
                    <HintTip text={t("loadHint")} align="start" />
                  </span>
                  <input
                    type="number"
                    min={0}
                    max={100}
                    value={Number.isFinite(policy.max_load) ? policy.max_load : ""}
                    onChange={(e) => onUpdatePolicy({ max_load: e.target.valueAsNumber })}
                  />
                </label>
                <label className="settings-field">
                  <span>{t("memoryReserve")} · GiB</span>
                  <input
                    type="number"
                    min={0}
                    max={1024}
                    step="any"
                    value={Number.isFinite(policy.memory_gib) ? policy.memory_gib : ""}
                    onChange={(e) => onUpdatePolicy({ memory_gib: e.target.valueAsNumber })}
                  />
                </label>
              </div>
              <AdvancedSection title={t("cpuAdvanced")}>
                <div className="settings-grid-two">
                  <label className="settings-field">
                    <span>{t("decodeTimeout")} · s</span>
                    <input
                      type="number"
                      min={30}
                      max={86400}
                      value={Number.isFinite(policy.timeout_s) ? policy.timeout_s : ""}
                      onChange={(e) => onUpdatePolicy({ timeout_s: e.target.valueAsNumber })}
                    />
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
                  <label className="settings-field">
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
                  <label className="settings-field">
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
                  <label className="settings-field">
                    <span>{t("quotaGib")}</span>
                    <input
                      type="number"
                      min={8}
                      max={4096}
                      value={Number.isFinite(cfg.quota_gib) ? cfg.quota_gib : ""}
                      onChange={(e) => onUpdateCfg({ quota_gib: e.target.valueAsNumber })}
                    />
                  </label>
                  <label className="settings-field">
                    <span>{t("reserve")} · GiB</span>
                    <input
                      type="number"
                      min={1}
                      max={4096}
                      step="any"
                      value={Number.isFinite(policy.reserve_gib) ? policy.reserve_gib : ""}
                      onChange={(e) => onUpdatePolicy({ reserve_gib: e.target.valueAsNumber })}
                    />
                  </label>
                  <label className="settings-field">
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
                  <label className="settings-field">
                    <span>{t("transferRate")} · MiB/s</span>
                    <input
                      type="number"
                      min={1}
                      max={256}
                      step="any"
                      value={Number.isFinite(policy.rate_mib_s) ? policy.rate_mib_s : ""}
                      onChange={(e) => onUpdatePolicy({ rate_mib_s: e.target.valueAsNumber })}
                    />
                  </label>
                  <label className="settings-field">
                    <span>{t("blockSize")} · KiB</span>
                    <input
                      type="number"
                      min={256}
                      max={8192}
                      value={Number.isFinite(policy.range_kib) ? policy.range_kib : ""}
                      onChange={(e) => onUpdatePolicy({ range_kib: e.target.valueAsNumber })}
                    />
                  </label>
                  <label className="settings-field">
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
              <button
                type="button"
                className="button"
                disabled={busy || cacheBusy || dirty}
                onClick={() => void handleInspectCache()}
              >
                {t(cacheBusy ? "loading" : "inspectCache")}
              </button>
              {cacheError && (
                <span role="status" className="policy-problem">
                  {cacheError}
                </span>
              )}
              {cacheStats && !cacheError && (
                <>
                  <span role="status" className="settings-card-desc">
                    {t(cacheStats.cleared ? "cleaned" : "cleanable", {
                      count: cacheStats.total.files,
                      size: bytes(cacheStats.total.bytes),
                    })}
                  </span>
                  {!cacheStats.cleared && cacheStats.total.files > 0 && (
                    <button
                      type="button"
                      className="button"
                      disabled={busy || cacheBusy || dirty}
                      onClick={() => setDialog("clear")}
                    >
                      {t("clearCache")}
                    </button>
                  )}
                </>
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
              {t(saveStatusText)}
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
