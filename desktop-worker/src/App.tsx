import { useCallback, useEffect, useState, useRef, useMemo } from "react";
import { invoke } from "@tauri-apps/api/core";
import { OfferDialog } from "./intake";
import type { DeskAction } from "./types";
import { manageWindow } from "./window-fit";
import { RecordWriter } from './history'
import { isTauri } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { runtimePoll } from "./runtime-poll";
import {
  chooseDirectory,
  clearLogs,
  getConfig,
  getRuntime,
  parsePairingCode,
  runDoctor,
  saveConfig,
  setIntakeMode,
  startWorker,
  stopWorker,
} from "./bridge";
import { translator } from "./i18n";
import { applyTheme, formatUiError, initialTheme, workerVersion } from "./model";
import {
  clearCpuTierOverrides,
  defaultDesktopPolicy,
  normalizeDesktopPolicy,
} from "./policy-model";
import { NoticeBar, Shell } from "./shell";
import { Dashboard } from "./dashboard";
import { HistoryPage } from "./history";
import { HostPage } from "./host";
import { useWorkerUpdate } from "./updates";
import { SettingsPage } from "./settings";
import type {
  DesktopConfigView,
  DesktopPolicyValues,
  DoctorReport,
  IntakeMode,
  Locale,
  LogEntry,
  Page,
  SettingsTab,
  SidecarStatus,
  Theme,
} from "./types";

const prefPrefix = "nfm.desktop.";

function initialLocale(): Locale {
  try {
    const saved = localStorage.getItem(prefPrefix + "lang");
    if (saved === "zh-CN" || saved === "zh-TW" || saved === "en") return saved;
  } catch {
    /* Optional preference */
  }
  const nav = (typeof navigator !== "undefined" ? navigator.language : "").toLowerCase();
  if (/^zh-(tw|hk|hant|mo)/.test(nav)) return "zh-TW";
  return nav.startsWith("zh") ? "zh-CN" : "en";
}

function loadInitialTheme(): Theme {
  try {
    const saved = localStorage.getItem(prefPrefix + "theme");
    if (saved === "dark" || saved === "light") return saved;
  } catch {
    /* Optional preference */
  }
  return initialTheme();
}

export default function App() {
  const [locale, setLocale] = useState<Locale>(initialLocale);
  const [theme, setTheme] = useState<Theme>(loadInitialTheme);
  const [page, setPage] = useState<Page>("dashboard");
  const [settingsTab, setSettingsTab] = useState<SettingsTab>("connection");
  const [settingsDialog, setSettingsDialog] = useState<"maintenance" | null>(null);
  const [policy, setPolicy] = useState<DesktopPolicyValues>(defaultDesktopPolicy);
  const t = useMemo(() => translator(locale), [locale]);

  const [cfg, setCfg] = useState<DesktopConfigView>({
    server_url: "",
    server_instance: "",
    node_id: "",
    node_label: "",
    work_dir: "",
    threads: 0,
    quota_gib: 64,
    auto_start: false,
    has_api_key: false,
    custom_ffmpeg: "",
    custom_ffprobe: "",
  });
  const [apiKeyInput, setApiKeyInput] = useState("");
  const [dirty, setDirty] = useState(false);
  const [status, setStatus] = useState<SidecarStatus | null>(null);
  const [doctor, setDoctor] = useState<DoctorReport | null>(null);
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<{ kind: "ok" | "err"; text: string } | null>(null);
  const updates = useWorkerUpdate(
    locale,
    t,
    dirty || !!apiKeyInput.trim(),
    status?.running ?? false,
    !!status?.worker?.activity.running.length
  );
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    document.documentElement.lang = locale;
    applyTheme(theme);
    document.title = t(page) + " · NFM Media";
    try {
      localStorage.setItem(prefPrefix + "lang", locale);
      localStorage.setItem(prefPrefix + "theme", theme);
    } catch {
      /* Optional preference */
    }
  }, [locale, theme, page, t]);

  const loadCfg = useCallback(async () => {
    const data = await getConfig();
    setCfg(data);
    setPolicy(normalizeDesktopPolicy(data.policy));
    setDirty(false);
  }, []);

  const runtime = useRef<ReturnType<typeof runtimePoll> | null>(null);
  const refreshRuntime = useCallback(() => runtime.current?.refresh(), []);

  useEffect(() => {
    void loadCfg();
    const poll = runtimePoll(getRuntime, ({ status: next, logs: rows, handles }) => {
      setStatus({ ...next, handles });
      if (rows !== null) setLogs(rows);
      setNow(next.worker?.activity.now || Date.now());
    });
    runtime.current = poll;
    let inTray = false;
    const sync = () => poll.show(!inTray && !document.hidden);
    const subscription = isTauri()
      ? listen<boolean>("nfm-window-visible", ({ payload }) => {
          inTray = !payload;
          sync();
        }).catch(() => undefined)
      : undefined;
    document.addEventListener("visibilitychange", sync);
    sync();
    return () => {
      runtime.current = null;
      poll.dispose();
      document.removeEventListener("visibilitychange", sync);
      void subscription?.then((off) => off?.());
    };
  }, [loadCfg]);

  const [fitError, setFitError] = useState(false);
  const windowReady = status !== null;
  useEffect(() => {
    if (windowReady) return manageWindow(() => setFitError(true));
  }, [windowReady]);

  const persistForm = async (override?: {
    cfg?: DesktopConfigView;
    policy?: DesktopPolicyValues;
    apiKey?: string;
  }) => {
    const nextCfg = override?.cfg ?? cfg;
    const nextPolicy = override?.policy ?? policy;
    const nextKey = override?.apiKey !== undefined ? override.apiKey : apiKeyInput;
    const result = await saveConfig({
      server_url: nextCfg.server_url.trim(),
      server_instance: nextCfg.server_instance.trim(),
      node_id: nextCfg.node_id.trim(),
      node_label: nextCfg.node_label.trim(),
      work_dir: nextCfg.work_dir.trim(),
      threads: Number(nextCfg.threads) || 0,
      quota_gib: Math.max(8, Number(nextCfg.quota_gib) || 64),
      auto_start: nextCfg.auto_start,
      api_key: nextKey.trim() ? nextKey.trim() : undefined,
      custom_ffmpeg: nextCfg.custom_ffmpeg.trim(),
      custom_ffprobe: nextCfg.custom_ffprobe.trim(),
      policy: nextPolicy,
    });
    setApiKeyInput("");
    await loadCfg();
    return result;
  };

  const updateCfg = (patch: Partial<DesktopConfigView>) => {
    setCfg((prev) => ({ ...prev, ...patch }));
    setDirty(true);
  };

  const updatePolicy = (patch: Partial<DesktopPolicyValues>) => {
    setPolicy((prev) => {
      const next = { ...prev, ...patch };
      if (patch.cache_hours === 0) {
        next.reuse = false;
        next.auto_clean = false;
      }
      return next;
    });
    setDirty(true);
  };

  const handleParsePair = async (code: string) => {
    setNotice(null);
    const parsed = await parsePairingCode(code);
    setCfg((prev) => ({
      ...prev,
      server_url: parsed.url,
      server_instance: parsed.instance_id,
      node_id: parsed.node_id,
      node_label: parsed.label || prev.node_label,
    }));
    setApiKeyInput(parsed.key);
    setDirty(true);
    setNotice({ kind: "ok", text: t("pairOk") });
  };

  const handleQuickPairAndStart = async (code: string) => {
    setBusy(true);
    setNotice(null);
    try {
      const parsed = await parsePairingCode(code);
      const nextCfg: DesktopConfigView = {
        ...cfg,
        server_url: parsed.url,
        server_instance: parsed.instance_id,
        node_id: parsed.node_id,
        node_label: parsed.label || cfg.node_label,
      };
      await persistForm({ cfg: nextCfg, apiKey: parsed.key });
      // Startup errors are owned by the node. Do not copy them to the action toast.
      try {
        await startWorker();
      } catch (err) {
        if (!String(err).startsWith("start_")) throw err;
      }
      await refreshRuntime();
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
      throw err;
    } finally {
      setBusy(false);
    }
  };

  const handleChooseWorkDir = async () => {
    setNotice(null);
    try {
      const selected = await chooseDirectory(cfg.work_dir.trim() || undefined);
      if (selected) updateCfg({ work_dir: selected });
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
    }
  };

  const handleSave = async (): Promise<boolean> => {
    setBusy(true);
    setNotice(null);
    try {
      const result = await persistForm();
      const text = result.restart_required
        ? t("savedRestartRequired")
        : result.pending
          ? t("savedPendingDrain")
          : result.applied_live
            ? t("savedAppliedLive")
            : t("savedOk");
      setNotice({ kind: "ok", text });
      return true;
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
      return false;
    } finally {
      setBusy(false);
    }
  };

  const handleDiscard = async () => {
    setBusy(true);
    setNotice(null);
    try {
      setApiKeyInput("");
      await loadCfg();
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
    } finally {
      setBusy(false);
    }
  };

  const handleResetDefaults = async () => {
    setBusy(true);
    setNotice(null);
    try {
      clearCpuTierOverrides();
      const resetCfg: DesktopConfigView = {
        ...cfg,
        work_dir: "",
        threads: 0,
        quota_gib: 64,
        auto_start: false,
      };
      const resetPolicy = defaultDesktopPolicy();
      await persistForm({ cfg: resetCfg, policy: resetPolicy, apiKey: "" });
      setNotice({ kind: "ok", text: t("resetSettingsDone") });
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
    } finally {
      setBusy(false);
    }
  };

  const handleStart = async () => {
    setBusy(true);
    setNotice(null);
    try {
      // UX-1：启动前自动校验并保存表单与钥匙串凭据，避免读磁盘旧配置报错。
      if (dirty || apiKeyInput.trim() !== "" || !cfg.has_api_key) {
        await persistForm();
      }
      // Startup errors are owned by the node. Do not copy them to the action toast.
      try {
        await startWorker();
      } catch (err) {
        if (!String(err).startsWith("start_")) throw err;
      }
      await refreshRuntime();
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
    } finally {
      setBusy(false);
    }
  };

  const handleStop = async () => {
    setBusy(true);
    setNotice(null);
    try {
      await stopWorker();
      await refreshRuntime();
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
    } finally {
      setBusy(false);
    }
  };

  const handleDesk = async (action: DeskAction) => {
    if (busy) return;
    setBusy(true);
    try {
      await invoke("desktop_control", { action });
    } catch (e) {
      const key = String(e);
      setNotice({ kind: "err", text: t(["offerGone", "yieldClosed"].includes(key) ? key : "controlFailed") });
    } finally {
      await refreshRuntime();
      setBusy(false);
    }
  };
  const decision = status?.worker?.decision;

  const handleSetIntake = async (mode: IntakeMode) => {
    setBusy(true);
    setNotice(null);
    try {
      await setIntakeMode(mode);
      await refreshRuntime();
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
    } finally {
      setBusy(false);
    }
  };

  const handleDoctor = async () => {
    setBusy(true);
    setNotice(null);
    try {
      // UX-1：若已填写 NAS 地址且存在未保存改动，先自动落盘再执行自检。
      if (cfg.server_url.trim() && (dirty || apiKeyInput.trim() !== "")) {
        await persistForm();
      }
      const report = await runDoctor();
      setDoctor(report);
      if (!report.ok && report.error) {
        setNotice({ kind: "err", text: formatUiError(report.error, t) });
      }
    } catch (err) {
      setNotice({ kind: "err", text: formatUiError(err, t) });
    } finally {
      setBusy(false);
    }
  };

  const handleClearLogs = async () => {
    await clearLogs();
    setLogs([]);
    await refreshRuntime();
  };

  const { version, build, revision } = workerVersion(status?.worker);
  const configured = Boolean(cfg.server_url.trim() && cfg.has_api_key);
  const running = Boolean(status?.running);
  const nodeName = status?.worker?.activity.node || cfg.node_label || "desktop";
  const runningCount = status?.worker?.activity.running.length ?? 0;
  const openSettings = (target: SettingsTab | "maintenance" | null) => {
    if (target && target !== "maintenance") setSettingsTab(target);
    setSettingsDialog(target === "maintenance" ? "maintenance" : null);
    setPage("settings");
    window.scrollTo(0, 0);
  };

  return (
    <RecordWriter.Provider value={async edit => {
      try { await invoke("edit_history", { edit }) } finally { await refreshRuntime() }
    }}>
    <Shell
      page={page}
      go={(next) => {
        if (next !== "settings") setSettingsDialog(null);
        setPage(next);
        window.scrollTo(0, 0);
      }}
      t={t}
      lang={locale}
      serverUrl={cfg.server_url}
      onOpenConnection={() => openSettings("connection")}
      nodeName={nodeName}
      version={`${version} (${build}${revision ? " " + revision : ""})`}
      status={status}
      running={running}
      runningCount={runningCount}
      configured={configured}
      intakeMode={decision?.block ? "paused" : status?.worker?.intake.mode}
      lastError={status?.running ? null : status?.last_error}
      busy={busy}
      onStart={() => void handleStart()}
      onStop={() => void handleStop()}
    >
      {decision?.offer && <OfferDialog key={decision.offer.token} offer={decision.offer} t={t} busy={busy} onDesk={handleDesk} />}
      {decision?.notice && <NoticeBar kind={decision.notice === "yieldConfirmed" ? "ok" : "err"}
        text={t(decision.notice)} onClose={() => void handleDesk({action:"dismiss"})} />}
      {fitError && <NoticeBar kind="err" text={t("fitError")} onClose={() => setFitError(false)} />}
      {notice && (
        <NoticeBar kind={notice.kind} text={notice.text} onClose={() => setNotice(null)} />
      )}
      {!status?.running && status?.last_error && <NoticeBar kind="err" text={formatUiError(status.last_error, t)} />}

      {page === "dashboard" && (
        <Dashboard
          cfg={cfg}
          status={status}
          now={now}
          t={t}
          lang={locale}
          busy={busy}
          onQuickPair={handleQuickPairAndStart}
          openHistory={() => setPage("history")}
          openHost={() => setPage("host")}
          openSettings={() => openSettings("connection")}
        />
      )}

      {page === "history" && (
        <HistoryPage
          status={status}
          logs={logs}
          now={now}
          t={t}
          lang={locale}
          onClearLogs={() => void handleClearLogs()}
          onOpenSettings={openSettings}
        />
      )}

      {page === "host" && (
        <HostPage
          cfg={cfg}
          status={status}
          t={t}
          lang={locale}
          busy={busy}
          onOpenSettings={() => openSettings(null)}
          onOpenMaintenance={() => openSettings("maintenance")}
        />
      )}

      {page === "settings" && (
        <SettingsPage
          cfg={cfg}
          policy={policy}
          apiKeyInput={apiKeyInput}
          dirty={dirty}
          status={status}
          doctor={doctor}
          tab={settingsTab}
          onTab={setSettingsTab}
          t={t}
          lang={locale}
          locale={locale}
          setLocale={setLocale}
          theme={theme}
          setTheme={setTheme}
          busy={busy}
          onUpdateCfg={updateCfg}
          onUpdatePolicy={updatePolicy}
          onApiKeyChange={(val) => {
            setApiKeyInput(val);
            setDirty(true);
          }}
          onParsePair={async (code) => {
            try {
              await handleParsePair(code);
            } catch (err) {
              setNotice({ kind: "err", text: String(err) });
            }
          }}
          onChooseWorkDir={() => void handleChooseWorkDir()}
          onSave={handleSave}
          onDiscard={() => void handleDiscard()}
          onResetDefaults={handleResetDefaults}
          onDesk={handleDesk}
          onSetIntake={(mode) => void handleSetIntake(mode)}
          onDoctor={handleDoctor}
          onUpdate={updates.open}
          initialDialog={settingsDialog}
        />
      )}
      {updates.dialog}
    </Shell>
    </RecordWriter.Provider>
  );
}
