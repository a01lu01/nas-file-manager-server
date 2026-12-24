import { useCallback, useEffect, useState } from "react";
import {
  chooseDirectory,
  clearLogs,
  getConfig,
  getLogs,
  getStatus,
  parsePairingCode,
  runDoctor,
  saveConfig,
  setIntakeMode,
  startWorker,
  stopWorker,
} from "./bridge";
import { translator } from "./i18n";
import { applyTheme, initialTheme } from "./model";
import { NoticeBar, Shell } from "./shell";
import { Dashboard } from "./dashboard";
import { HistoryPage } from "./history";
import { HostPage } from "./host";
import { SettingsPage } from "./settings";
import type {
  DesktopConfigView,
  DoctorReport,
  IntakeMode,
  Locale,
  LogEntry,
  Page,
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
  const [hostTab, setHostTab] = useState<"telemetry" | "doctor">("telemetry");
  const [settingsTab, setSettingsTab] = useState<"conn" | "runtime" | "appearance">("conn");
  const t = translator(locale);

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
    setDirty(false);
  }, []);

  const refreshRuntime = useCallback(async () => {
    try {
      const [s, l] = await Promise.all([getStatus(), getLogs()]);
      setStatus(s);
      setLogs(l);
      setNow(s.worker?.activity.now || Date.now());
    } catch {
      // 忽略瞬时轮询错误
    }
  }, []);

  useEffect(() => {
    void loadCfg();
    void refreshRuntime();
    const timer = window.setInterval(() => {
      void refreshRuntime();
    }, 2000);
    return () => window.clearInterval(timer);
  }, [loadCfg, refreshRuntime]);

  const persistForm = async (override?: { cfg?: DesktopConfigView; apiKey?: string }) => {
    const nextCfg = override?.cfg ?? cfg;
    const nextKey = override?.apiKey !== undefined ? override.apiKey : apiKeyInput;
    await saveConfig({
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
    });
    setApiKeyInput("");
    await loadCfg();
  };

  const updateCfg = (patch: Partial<DesktopConfigView>) => {
    setCfg((prev) => ({ ...prev, ...patch }));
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
      await startWorker();
      await refreshRuntime();
    } catch (err) {
      setNotice({ kind: "err", text: String(err) });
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
      setNotice({ kind: "err", text: String(err) });
    }
  };

  const handleSave = async () => {
    setBusy(true);
    setNotice(null);
    try {
      await persistForm();
      setNotice({ kind: "ok", text: t("savedOk") });
    } catch (err) {
      setNotice({ kind: "err", text: String(err) });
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
      await startWorker();
      await refreshRuntime();
    } catch (err) {
      setNotice({ kind: "err", text: String(err) });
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
      setNotice({ kind: "err", text: String(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleSetIntake = async (mode: IntakeMode) => {
    setBusy(true);
    setNotice(null);
    try {
      await setIntakeMode(mode);
      await refreshRuntime();
    } catch (err) {
      setNotice({ kind: "err", text: String(err) });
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
        setNotice({ kind: "err", text: report.error });
      }
      setHostTab("doctor");
      setPage("host");
    } catch (err) {
      setNotice({ kind: "err", text: String(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleClearLogs = async () => {
    await clearLogs();
    setLogs([]);
  };

  const configured = Boolean(cfg.server_url.trim() && cfg.has_api_key);
  const running = Boolean(status?.running);
  const nodeName = status?.worker?.activity.node || cfg.node_label || "desktop";
  const runningCount = status?.worker?.activity.running.length ?? 0;
  const openSettingsConn = () => {
    setSettingsTab("conn");
    setPage("settings");
    window.scrollTo(0, 0);
  };

  return (
    <Shell
      page={page}
      go={(next) => {
        setPage(next);
        window.scrollTo(0, 0);
      }}
      t={t}
      lang={locale}
      serverUrl={cfg.server_url}
      onOpenConnection={openSettingsConn}
      nodeName={nodeName}
      version={status?.worker ? `${status.worker.version} (${status.worker.build})` : "0.2.0"}
      status={status}
      running={running}
      runningCount={runningCount}
      configured={configured}
      intakeMode={status?.worker?.intake.mode}
      lastError={status?.last_error}
      busy={busy}
      onStart={() => void handleStart()}
      onStop={() => void handleStop()}
    >
      {notice && (
        <NoticeBar kind={notice.kind} text={notice.text} onClose={() => setNotice(null)} />
      )}
      {status?.last_error && <NoticeBar kind="err" text={status.last_error} />}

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
          openSettings={openSettingsConn}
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
        />
      )}

      {page === "host" && (
        <HostPage
          cfg={cfg}
          status={status}
          doctor={doctor}
          tab={hostTab}
          onTab={setHostTab}
          t={t}
          lang={locale}
          busy={busy}
          onDoctor={() => void handleDoctor()}
        />
      )}

      {page === "settings" && (
        <SettingsPage
          cfg={cfg}
          apiKeyInput={apiKeyInput}
          dirty={dirty}
          status={status}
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
          onSave={() => void handleSave()}
          onStart={() => void handleStart()}
          onStop={() => void handleStop()}
          onSetIntake={(mode) => void handleSetIntake(mode)}
        />
      )}
    </Shell>
  );
}
