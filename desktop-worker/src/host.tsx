import { useState } from "react";
import { Activity, Cpu, ShieldCheck } from "lucide-react";
import { bytes, counters, displayPercent, meterTone, pickAdapter, stamp } from "./model";
import type { T } from "./i18n";
import type { DesktopConfigView, DoctorReport, SidecarStatus } from "./types";

function Ring({ title, value, detail }: { title: string; value: number | null; detail: string }) {
  const text = displayPercent(value);
  const tone = meterTone(value);
  return (
    <div className={"node-reading" + (tone ? " " + tone : "")}>
      <div
        className="node-ring"
        role={value === null ? "img" : "meter"}
        aria-label={value === null ? title + " · " + detail : title}
        aria-valuemin={value === null ? undefined : 0}
        aria-valuemax={value === null ? undefined : 100}
        aria-valuenow={value ?? undefined}
        aria-valuetext={value === null ? undefined : text}
      >
        <svg viewBox="0 0 100 100" aria-hidden="true" focusable="false">
          <circle className="node-track" cx="50" cy="50" r="46" />
          {value !== null && value > 0 && (
            <circle
              className="node-arc"
              cx="50"
              cy="50"
              r="46"
              pathLength="100"
              strokeLinecap={value < 2.5 || value > 97.5 ? "butt" : "round"}
              strokeDasharray="100 100"
              strokeDashoffset={100 - value}
              transform="rotate(-90 50 50)"
            />
          )}
        </svg>
        <div className="node-ring-text" aria-hidden="true">
          <strong>{text}</strong>
          <span>{title}</span>
        </div>
      </div>
      <span className="settings-card-desc">{detail}</span>
    </div>
  );
}

function EngineBar({ label, value }: { label: string; value: number }) {
  const tone = meterTone(value);
  const width = Math.min(100, Math.max(0, value));
  return (
    <div className={"engine-row" + (tone ? " " + tone : "")}>
      <span className="settings-info-label">{label}</span>
      <svg className="engine-track" viewBox="0 0 100 6" preserveAspectRatio="none" aria-hidden="true">
        {width > 0 && <rect className="engine-fill" x="0" y="0" width={width} height="6" />}
      </svg>
      <span className="settings-info-value">{displayPercent(value)}</span>
    </div>
  );
}

export function HostPage({
  cfg,
  status,
  doctor,
  tab,
  onTab,
  t,
  lang,
  busy,
  onDoctor,
}: {
  cfg: DesktopConfigView;
  status: SidecarStatus | null;
  doctor: DoctorReport | null;
  tab: "telemetry" | "doctor";
  onTab: (next: "telemetry" | "doctor") => void;
  t: T;
  lang: string;
  busy: boolean;
  onDoctor: () => void;
}) {
  const [device, choose] = useState(0);
  const worker = status?.worker ?? null;
  const running = Boolean(status?.running && worker);
  const adapters = worker?.system.adapters ?? [];
  const card = pickAdapter(adapters, device);
  const usedBytes = worker?.activity.used ?? 0;
  const quotaBytes = worker?.quota ?? cfg.quota_gib * 1024 ** 3;
  const metrics = counters(worker?.system, usedBytes, quotaBytes, card);
  const noSample = t("noSample");
  const pair = (used: number, total: number) => bytes(used) + " / " + bytes(total);

  const groups: [string, [string, string][]][] = [
    [
      "capGroupCompute",
      [
        ["FFmpeg", worker?.tool || "—"],
        [t("decoder"), worker ? (worker.threads > 0 ? String(worker.threads) : t("autoThreads")) : cfg.threads > 0 ? String(cfg.threads) : t("autoThreads")],
        [t("processCpu"), worker?.cpus || "—"],
        [t("cpuQuota"), worker?.system.limits?.milliCpu ? String(worker.system.limits.milliCpu / 1000) + " CPU" : "—"],
        [t("encoder"), worker?.encoders?.join(" · ") || "—"],
      ],
    ],
    [
      "capGroupStorage",
      [
        [t("disk"), worker ? bytes(worker.free) : "—"],
        [t("quota"), bytes(quotaBytes)],
      ],
    ],
    [
      "capGroupMemory",
      [
        [t("processRam"), worker ? bytes(worker.system.limits?.memoryBytes ?? worker.system.ram) : "—"],
        [t("ramHeadroom"), worker ? bytes(worker.system.limits?.remainingBytes ?? worker.system.available) : "—"],
      ],
    ],
  ];

  return (
    <div className="settings-page">
      <div className="desktop-tabbar">
        <div className="tasks-tabs" role="tablist" aria-label={t("host")}>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "telemetry"}
            className={"tasks-tab" + (tab === "telemetry" ? " active" : "")}
            onClick={() => onTab("telemetry")}
          >
            <Activity size={15} aria-hidden="true" />
            <span>{t("tabHostTelemetry")}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "doctor"}
            className={"tasks-tab" + (tab === "doctor" ? " active" : "")}
            onClick={() => onTab("doctor")}
          >
            <ShieldCheck size={15} aria-hidden="true" />
            <span>{t("tabHostDoctor")}</span>
            {doctor && <span className="tasks-tab-pill">{doctor.binaries.length}</span>}
          </button>
        </div>
        {worker?.activity.lastNAS ? (
          <div className="desktop-tabbar-right">
            <span className="desktop-topbar-meta">
              {t("lastNAS")} {stamp(worker.activity.lastNAS, lang)}
            </span>
          </div>
        ) : null}
      </div>

      {tab === "telemetry" ? (
        <>
          <section className="settings-card">
            <div className="settings-card-header">
              <div className="settings-card-title">
                <Activity size={18} aria-hidden="true" />
                <div>
                  <h3>{t("utilization")}</h3>
                  <p className="settings-card-desc">{running ? t("nodeMetricsHint") : t("hostStartHint")}</p>
                </div>
              </div>
              {adapters.length > 1 && card && (
                <label className="settings-field">
                  {t("device")}
                  <select value={card.index} onChange={(e) => choose(Number(e.target.value))}>
                    {adapters.map((d) => (
                      <option key={d.index} value={d.index}>
                        GPU {d.index} · {d.name}
                      </option>
                    ))}
                  </select>
                </label>
              )}
            </div>
            <div className="settings-card-body">
              <div className="node-rings">
                <Ring
                  title="CPU"
                  value={running ? metrics.cpu : null}
                  detail={running ? (metrics.cpu === null ? t("loadingSample") : t("wholeHost")) : t("statusStopped")}
                />
                <Ring
                  title={t("ram")}
                  value={running ? metrics.ram : null}
                  detail={
                    running && worker && worker.system.ram > 0 && metrics.ram !== null
                      ? pair(worker.system.ram - worker.system.available, worker.system.ram)
                      : noSample
                  }
                />
                <Ring title="GPU" value={running ? metrics.gpu : null} detail={card?.name || noSample} />
                <Ring
                  title={t("memoryGPU")}
                  value={running ? metrics.vram : null}
                  detail={
                    running && metrics.vram !== null && card?.used != null && card.total != null
                      ? pair(card.used, card.total)
                      : noSample
                  }
                />
                <Ring
                  title={t("workspace")}
                  value={running ? metrics.workspace : null}
                  detail={running && metrics.workspace !== null ? pair(usedBytes, quotaBytes) : t("noEstimate")}
                />
              </div>
              {running && card && (card.encode != null || card.decode != null) && (
                <div className="engine-bars">
                  <span className="engine-title">{t("engineActivity")}</span>
                  {card.encode != null && <EngineBar label={t("driverLoad")} value={card.encode} />}
                  {card.decode != null && <EngineBar label={t("driverDecode")} value={card.decode} />}
                </div>
              )}
            </div>
          </section>

          <section className="settings-card">
            <div className="settings-card-header">
              <div className="settings-card-title">
                <Cpu size={18} aria-hidden="true" />
                <h3>{t("nodeCapacity")}</h3>
              </div>
            </div>
            <div className="settings-card-body cap-groups-grid">
              {groups.map(([groupKey, items]) => (
                <div key={groupKey} className="cap-group">
                  <h4 className="cap-group-title">{t(groupKey)}</h4>
                  <div className="cap-kv-list">
                    {items.map(([key, value]) => (
                      <div key={key} className="settings-info-strip">
                        <span className="settings-info-label">{key}</span>
                        <span className="settings-info-value">{value}</span>
                      </div>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          </section>
        </>
      ) : (
        <section className="settings-card" aria-label={t("doctorTitle")}>
          <div className="settings-card-header">
            <div className="settings-card-title">
              <ShieldCheck size={18} aria-hidden="true" />
              <div>
                <h3>{t("doctorTitle")}</h3>
                <p className="settings-card-desc">{t("licenseNote")}</p>
              </div>
            </div>
            <button type="button" className="button" disabled={busy} onClick={onDoctor}>
              {t("runDoctor")}
            </button>
          </div>
          <div className="settings-card-body">
            {!doctor ? (
              <p className="settings-card-desc">{t("doctorEmpty")}</p>
            ) : (
              <div className="tasks-table-wrap">
                <table className="tasks-table doctor-table">
                  <thead>
                    <tr>
                      <th>{t("doctorBinary")}</th>
                      <th>{t("doctorStatus")}</th>
                      <th>{t("doctorVersion")}</th>
                      <th>SHA-256</th>
                    </tr>
                  </thead>
                  <tbody>
                    {doctor.binaries.map((b) => (
                      <tr key={b.name}>
                        <td>
                          <code>{b.name}</code>
                        </td>
                        <td>
                          <span className={"status " + (b.exists && b.checksum_ok ? "status-completed" : "status-failed")}>
                            {b.exists && b.checksum_ok ? "OK" : "FAIL"}
                          </span>
                        </td>
                        <td>
                          <code>{b.version_line || "—"}</code>
                        </td>
                        <td>
                          <code>{b.sha256 ? b.sha256.slice(0, 16) + "…" : "—"}</code>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </section>
      )}
    </div>
  );
}
