import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { open as openDialog } from "@tauri-apps/plugin-dialog";
import { t } from "./i18n";
import type {
  DesktopConfigView,
  DoctorReport,
  Locale,
  LogEntry,
  ParsedPairingCode,
  SidecarStatus,
} from "./types";

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return "-";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx++;
  }
  return `${value.toFixed(value >= 100 || idx === 0 ? 0 : 1)} ${units[idx]}`;
}

export default function App() {
  const [locale, setLocale] = useState<Locale>("zh-CN");
  const ui = t(locale);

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
  const [pairInput, setPairInput] = useState("");
  const [dirty, setDirty] = useState(false);
  const [status, setStatus] = useState<SidecarStatus | null>(null);
  const [doctor, setDoctor] = useState<DoctorReport | null>(null);
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [busy, setBusy] = useState(false);
  const [banner, setBanner] = useState<{ kind: "ok" | "err"; text: string } | null>(null);

  const updateCfg = (patch: Partial<DesktopConfigView>) => {
    setCfg((prev) => ({ ...prev, ...patch }));
    setDirty(true);
  };

  const loadConfig = async () => {
    const data = await invoke<DesktopConfigView>("get_config");
    setCfg(data);
    setDirty(false);
  };

  const refreshRuntime = async () => {
    try {
      const [s, l] = await Promise.all([
        invoke<SidecarStatus>("get_status"),
        invoke<LogEntry[]>("get_logs"),
      ]);
      setStatus(s);
      setLogs(l);
    } catch {
      // 忽略瞬时轮询错误
    }
  };

  useEffect(() => {
    void loadConfig();
    void refreshRuntime();
    const timer = window.setInterval(() => {
      void refreshRuntime();
    }, 2000);
    return () => window.clearInterval(timer);
  }, []);

  const persistCurrentForm = async () => {
    await invoke("save_config", {
      input: {
        server_url: cfg.server_url.trim(),
        server_instance: cfg.server_instance.trim(),
        node_id: cfg.node_id.trim(),
        node_label: cfg.node_label.trim(),
        work_dir: cfg.work_dir.trim(),
        threads: Number(cfg.threads) || 0,
        quota_gib: Math.max(8, Number(cfg.quota_gib) || 64),
        auto_start: cfg.auto_start,
        api_key: apiKeyInput.trim() ? apiKeyInput.trim() : undefined,
        custom_ffmpeg: cfg.custom_ffmpeg.trim(),
        custom_ffprobe: cfg.custom_ffprobe.trim(),
      },
    });
    setApiKeyInput("");
    await loadConfig();
  };

  const handleParsePair = async () => {
    if (!pairInput.trim()) return;
    setBanner(null);
    try {
      const parsed = await invoke<ParsedPairingCode>("parse_pairing_code", {
        code: pairInput.trim(),
      });
      setCfg((prev) => ({
        ...prev,
        server_url: parsed.url,
        server_instance: parsed.instance_id,
        node_id: parsed.node_id,
        node_label: parsed.label || prev.node_label,
      }));
      setApiKeyInput(parsed.key);
      setPairInput("");
      setDirty(true);
      setBanner({ kind: "ok", text: ui.pairOk });
    } catch (err) {
      setBanner({ kind: "err", text: String(err) });
    }
  };

  const handleChooseWorkDir = async () => {
    setBanner(null);
    try {
      const selected = await openDialog({
        directory: true,
        multiple: false,
        defaultPath: cfg.work_dir.trim() || undefined,
      });
      if (typeof selected === "string" && selected.trim()) {
        updateCfg({ work_dir: selected.trim() });
      }
    } catch (err) {
      setBanner({ kind: "err", text: String(err) });
    }
  };

  const handleSave = async () => {
    setBusy(true);
    setBanner(null);
    try {
      await persistCurrentForm();
      setBanner({ kind: "ok", text: ui.savedOk });
    } catch (err) {
      setBanner({ kind: "err", text: String(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleStart = async () => {
    setBusy(true);
    setBanner(null);
    try {
      // UX-1：点击启动前自动校验并保存当前表单与凭据，避免直接读取磁盘旧配置报错。
      if (dirty || apiKeyInput.trim() !== "" || !cfg.has_api_key) {
        await persistCurrentForm();
      }
      await invoke("start_worker");
      await refreshRuntime();
    } catch (err) {
      setBanner({ kind: "err", text: String(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleStop = async () => {
    setBusy(true);
    setBanner(null);
    try {
      await invoke("stop_worker");
      await refreshRuntime();
    } catch (err) {
      setBanner({ kind: "err", text: String(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleToggleIntake = async () => {
    const mode = status?.worker?.intake.mode === "paused" ? "auto" : "paused";
    setBusy(true);
    setBanner(null);
    try {
      await invoke("set_intake_mode", { mode });
      await refreshRuntime();
    } catch (err) {
      setBanner({ kind: "err", text: String(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleDoctor = async () => {
    setBusy(true);
    setBanner(null);
    try {
      // UX-1：若表单已填写 NAS 地址且存在未保存改动，先自动落盘再执行自检。
      if (cfg.server_url.trim() && (dirty || apiKeyInput.trim() !== "")) {
        await persistCurrentForm();
      }
      const report = await invoke<DoctorReport>("run_doctor");
      setDoctor(report);
      if (!report.ok && report.error) {
        setBanner({ kind: "err", text: report.error });
      }
    } catch (err) {
      setBanner({ kind: "err", text: String(err) });
    } finally {
      setBusy(false);
    }
  };

  const handleClearLogs = async () => {
    await invoke("clear_logs");
    setLogs([]);
  };

  const isRunning = Boolean(status?.running);
  const isPaused = status?.worker?.intake.mode === "paused";
  let badgeClass = "badge";
  let badgeText: string = ui.statusStopped;
  if (status?.power_state === "sleeping") {
    badgeClass = "badge warn";
    badgeText = ui.statusSleeping;
  } else if (status?.power_state === "cooldown") {
    badgeClass = "badge warn";
    badgeText = `${ui.statusCooldown} (${status.cooldown_remaining_secs}s)`;
  } else if (isRunning && isPaused) {
    badgeClass = "badge warn";
    badgeText = ui.statusPaused;
  } else if (isRunning) {
    badgeClass = "badge ok";
    badgeText = ui.statusRunning;
  } else if (status?.last_error) {
    badgeClass = "badge err";
  }

  const activeJobs = status?.worker?.activity.running ?? [];
  const historyJobs = status?.worker?.activity.history ?? [];
  const cpuVal = status?.worker?.system.cpu;
  const cpuText = typeof cpuVal === "number" && Number.isFinite(cpuVal) ? `${cpuVal.toFixed(1)}%` : "-";
  const connectedNodeName = status?.worker?.activity.node || "";

  return (
    <div className="shell">
      <header className="topbar">
        <div>
          <h1 className="brand-title">{ui.appTitle}</h1>
          <p className="brand-sub">{ui.subtitle}</p>
        </div>
        <div className="topbar-right">
          <span className={badgeClass}>{badgeText}</span>
          <select
            aria-label="Language"
            value={locale}
            onChange={(e) => setLocale(e.target.value as Locale)}
            style={{ width: "auto" }}
          >
            <option value="zh-CN">简体中文</option>
            <option value="zh-TW">繁體中文</option>
            <option value="en">English</option>
          </select>
        </div>
      </header>

      {banner && <div className={`notice ${banner.kind}`}>{banner.text}</div>}
      {status?.last_error && <div className="notice err">{status.last_error}</div>}

      <section className="card">
        <h2>{ui.configTitle}</h2>
        <div className="grid-2">
          <div className="field full">
            <label>{ui.pairLabel}</label>
            <div className="row">
              <input
                type="text"
                style={{ flex: 1 }}
                placeholder={ui.pairPlaceholder}
                value={pairInput}
                onChange={(e) => setPairInput(e.target.value)}
              />
              <button className="btn" type="button" onClick={handleParsePair}>
                {ui.pairApply}
              </button>
            </div>
          </div>

          <div className="field">
            <label>{ui.serverUrl}</label>
            <input
              type="text"
              placeholder={ui.serverUrlPlaceholder}
              value={cfg.server_url}
              onChange={(e) => updateCfg({ server_url: e.target.value })}
            />
          </div>

          <div className="field">
            <label>{ui.apiKey}</label>
            <input
              type="password"
              placeholder={cfg.has_api_key ? ui.apiKeySaved : ui.apiKeyPlaceholder}
              value={apiKeyInput}
              onChange={(e) => {
                setApiKeyInput(e.target.value);
                setDirty(true);
              }}
            />
          </div>

          <div className="field full">
            <label>{ui.workDir}</label>
            <div className="row">
              <input
                type="text"
                readOnly
                style={{ flex: 1 }}
                value={cfg.work_dir || ui.workDirDefault}
              />
              <button className="btn" type="button" disabled={busy} onClick={handleChooseWorkDir}>
                {ui.chooseFolder}
              </button>
              <button
                className="btn"
                type="button"
                disabled={busy || !cfg.work_dir}
                onClick={() => updateCfg({ work_dir: "" })}
              >
                {ui.resetDefault}
              </button>
            </div>
          </div>

          <div className="field">
            <label>{ui.threads}</label>
            <input
              type="number"
              min={0}
              max={64}
              value={cfg.threads}
              onChange={(e) => updateCfg({ threads: Number(e.target.value) })}
            />
          </div>

          <div className="field">
            <label>{ui.quotaGib}</label>
            <input
              type="number"
              min={8}
              max={4096}
              value={cfg.quota_gib}
              onChange={(e) => updateCfg({ quota_gib: Number(e.target.value) })}
            />
          </div>
        </div>

        <div className="row" style={{ marginTop: 14, justifyContent: "space-between" }}>
          <label className="row" style={{ cursor: "pointer", fontSize: 13 }}>
            <input
              type="checkbox"
              checked={cfg.auto_start}
              onChange={(e) => updateCfg({ auto_start: e.target.checked })}
            />
            {ui.autoStart}
          </label>

          <div className="row">
            <button className="btn" disabled={busy} onClick={handleDoctor}>
              {ui.runDoctor}
            </button>
            <button className="btn primary" disabled={busy} onClick={handleSave}>
              {ui.saveConfig}
            </button>
            {!isRunning ? (
              <button className="btn primary" disabled={busy} onClick={handleStart}>
                {ui.startWorker}
              </button>
            ) : (
              <>
                <button className="btn" disabled={busy} onClick={handleToggleIntake}>
                  {isPaused ? ui.resumeIntake : ui.pauseIntake}
                </button>
                <button className="btn danger" disabled={busy} onClick={handleStop}>
                  {ui.stopWorker}
                </button>
              </>
            )}
          </div>
        </div>
      </section>

      <section className="card">
        <h2>{ui.taskTitle}</h2>
        <div className="stats">
          <div className="stat-box">
            <div className="stat-label">{ui.nodeState}</div>
            <div className="stat-val">
              {status?.worker ? `${status.worker.intake.state}${status.worker.intake.reason ? ` (${status.worker.intake.reason})` : ""}` : "-"}
            </div>
          </div>
          <div className="stat-box">
            <div className="stat-label">{ui.intakeMode}</div>
            <div className="stat-val">{status?.worker?.intake.mode ?? "-"}</div>
          </div>
          <div className="stat-box">
            <div className="stat-label">{ui.cpuUsage}</div>
            <div className="stat-val">{cpuText}</div>
          </div>
          <div className="stat-box">
            <div className="stat-label">{ui.diskSpace}</div>
            <div className="stat-val">
              {status?.worker ? `${formatBytes(status.worker.free)} / ${formatBytes(status.worker.quota)}` : "-"}
            </div>
          </div>
          <div className="stat-box">
            <div className="stat-label">{ui.memoryUsage}</div>
            <div className="stat-val">
              {status?.worker ? `${formatBytes(status.worker.system.available)} / ${formatBytes(status.worker.system.ram)}` : "-"}
            </div>
          </div>
        </div>

        {connectedNodeName ? (
          <p className="brand-sub" style={{ marginBottom: 6 }}>
            {ui.connectedNode}: <span className="mono">{connectedNodeName}</span>
          </p>
        ) : null}

        {status?.worker?.encoders?.length ? (
          <p className="brand-sub" style={{ marginBottom: 10 }}>
            {ui.encoders}: <span className="mono">{status.worker.encoders.join(", ")}</span>
          </p>
        ) : null}

        {activeJobs.length === 0 ? (
          <p className="brand-sub">{ui.noRunningTask}</p>
        ) : (
          activeJobs.map((job) => {
            const pct = job.total > 0 ? Math.min(100, Math.round((job.done / job.total) * 100)) : 0;
            return (
              <div key={job.key} style={{ marginTop: 8 }}>
                <div className="row" style={{ justifyContent: "space-between" }}>
                  <span className="mono">
                    {job.id.slice(0, 12)} · {job.kind} · {job.phase}
                  </span>
                  <span>{pct}%</span>
                </div>
                <div className="progress-bar">
                  <div className="progress-fill" style={{ width: `${pct}%` }} />
                </div>
              </div>
            );
          })
        )}
      </section>

      <section className="card">
        <h2>{ui.doctorTitle}</h2>
        {!doctor ? (
          <p className="brand-sub">{ui.doctorEmpty}</p>
        ) : (
          <table className="table">
            <thead>
              <tr>
                <th>Binary</th>
                <th>Status</th>
                <th>Version</th>
                <th>SHA-256</th>
              </tr>
            </thead>
            <tbody>
              {doctor.binaries.map((b) => (
                <tr key={b.name}>
                  <td className="mono">{b.name}</td>
                  <td>{b.exists && b.checksum_ok ? "OK" : "FAIL"}</td>
                  <td className="mono">{b.version_line || "-"}</td>
                  <td className="mono">{b.sha256 ? b.sha256.slice(0, 16) + "…" : "-"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        <p className="brand-sub" style={{ marginTop: 10 }}>
          {ui.licenseNote}
        </p>
      </section>

      <section className="card">
        <h2>{ui.historyTitle}</h2>
        {historyJobs.length === 0 ? (
          <p className="brand-sub">{ui.historyEmpty}</p>
        ) : (
          <table className="table">
            <thead>
              <tr>
                <th>ID</th>
                <th>Kind</th>
                <th>Phase</th>
                <th>Result</th>
              </tr>
            </thead>
            <tbody>
              {historyJobs.slice(0, 10).map((row) => (
                <tr key={row.key}>
                  <td className="mono">{row.id.slice(0, 12)}</td>
                  <td>{row.kind}</td>
                  <td>{row.phase}</td>
                  <td>{row.result ?? "-"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>

      <section className="card">
        <div className="row" style={{ justifyContent: "space-between", marginBottom: 8 }}>
          <h2 style={{ margin: 0 }}>{ui.logsTitle}</h2>
          <button className="btn" type="button" onClick={handleClearLogs}>
            {ui.clearLogs}
          </button>
        </div>
        <div className="log-box">
          {logs.length === 0
            ? "-"
            : logs
                .map((entry) => `[${new Date(entry.ts).toLocaleTimeString()}] [${entry.stream}] ${entry.line}`)
                .join("\n")}
        </div>
      </section>
    </div>
  );
}
