import { useState, type FormEvent } from "react";
import {
  Activity,
  AlertTriangle,
  ChevronRight,
  Link2,
  ListTodo,
  Play,
  ShieldCheck,
} from "lucide-react";
import { bytes, counters, displayPercent, matchesGroup, meterTone, parsePairingUri } from "./model";
import { HistoryTable, Running } from "./history";
import type { T } from "./i18n";
import type { DesktopConfigView, SidecarStatus } from "./types";

function MeterBar({ label, value, detail }: { label: string; value: number | null; detail?: string }) {
  const tone = meterTone(value);
  const width = value === null ? 0 : Math.min(100, Math.max(0, value));
  return (
    <div className={"dash-meter-row dash-meter-inline" + (tone ? " " + tone : "")}>
      <span className="dash-meter-label">{label}</span>
      <svg
        className="dash-meter-track"
        viewBox="0 0 100 6"
        preserveAspectRatio="none"
        role={value === null ? "img" : "meter"}
        aria-label={detail ? label + " · " + detail : label}
        aria-valuemin={value === null ? undefined : 0}
        aria-valuemax={value === null ? undefined : 100}
        aria-valuenow={value ?? undefined}
        aria-valuetext={value === null ? undefined : displayPercent(value)}
      >
        {width > 0 && <rect className="dash-meter-fill" x="0" y="0" width={width} height="6" />}
      </svg>
      <span className="dash-meter-value">{displayPercent(value)}</span>
    </div>
  );
}

export function Dashboard({
  cfg,
  status,
  now,
  t,
  lang,
  busy,
  onQuickPair,
  openHistory,
  openHost,
  openSettings,
}: {
  cfg: DesktopConfigView;
  status: SidecarStatus | null;
  now: number;
  t: T;
  lang: string;
  busy: boolean;
  onQuickPair: (code: string) => Promise<void>;
  openHistory: () => void;
  openHost: () => void;
  openSettings: () => void;
}) {
  const [pairCode, setPairCode] = useState("");
  const [pairErr, setPairErr] = useState("");
  const configured = Boolean(cfg.server_url.trim() && cfg.has_api_key);
  const worker = status?.worker ?? null;
  const running = Boolean(status?.running);
  const hostLive = running && Boolean(worker);
  const usedBytes = worker ? worker.activity.used : 0;
  const quotaBytes = worker ? worker.quota : cfg.quota_gib * 1024 ** 3;
  const metrics = counters(worker?.system, usedBytes, quotaBytes);
  const gpuName = worker?.system.adapters?.[0]?.name;
  const runningRows = worker?.activity.running ?? [];
  const historyRows = worker?.activity.history ?? [];
  const allRecords = [...runningRows, ...historyRows];
  const summary = worker?.activity.summary;
  const activeCount = summary
    ? summary.running
    : allRecords.filter((r) => matchesGroup(r, "active")).length;
  const attentionCount = summary
    ? summary.attention
    : allRecords.filter((r) => matchesGroup(r, "attention")).length;
  const doneCount = summary
    ? summary.completed
    : allRecords.filter((r) => matchesGroup(r, "completed")).length;
  const intakeMode = worker?.intake.mode;
  const decision = worker?.decision;
  const intakeLabel = decision?.block && intakeMode !== "paused"
    ? t(decision.block) + (decision.until ? " " + new Date(decision.until).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "")
    : intakeMode
    ? t(intakeMode === "paused" ? "intakePaused" : intakeMode === "manual" ? "intakeManual" : "intakeAuto")
    : null;
  const rejectedCount = worker?.intake.rejected ?? 0;

  const trimmedPair = pairCode.trim();
  const parsedPreview = trimmedPair ? parsePairingUri(trimmedPair) : null;

  async function submitQuickPair(e: FormEvent) {
    e.preventDefault();
    if (!trimmedPair || !parsedPreview?.ok || busy) return;
    setPairErr("");
    try {
      await onQuickPair(trimmedPair);
      setPairCode("");
    } catch (err) {
      setPairErr(String(err));
    }
  }

  return (
    <section className="tasks-page" aria-label={t("dashboard")}>
      {rejectedCount > 0 && (
        <div className="dash-alert-bar" role="status">
          <div className="dash-alert-content">
            <AlertTriangle size={16} aria-hidden="true" />
            <span>{t("unsupportedProfiles", { count: String(rejectedCount) })}</span>
          </div>
          <button type="button" className="button" onClick={openHost}>
            {t("dashViewHost")}
            <ChevronRight size={14} aria-hidden="true" />
          </button>
        </div>
      )}

      {!configured && (
        <section className="settings-card pair-card is-unpaired" aria-label={t("pairTitle")}>
          <div className="settings-card-header">
            <div className="settings-card-title">
              <Link2 size={18} aria-hidden="true" />
              <div>
                <h3>{t("pairTitle")}</h3>
                <p className="settings-card-desc">{t("pairDesc")}</p>
              </div>
            </div>
            <span className="status status-needs_verification">{t("unpaired")}</span>
          </div>
          <div className="settings-card-body">
            <form className="pair-form" onSubmit={submitQuickPair}>
              <label className="settings-field">
                <span className="pair-label">{t("pairCodeLabel")}</span>
                <textarea
                  className="pair-code-input"
                  rows={3}
                  value={pairCode}
                  autoComplete="off"
                  spellCheck={false}
                  disabled={busy}
                  placeholder="nfm-worker://pair?v=1&data=..."
                  onChange={(e) => {
                    setPairCode(e.target.value);
                    if (pairErr) setPairErr("");
                  }}
                />
              </label>
              {parsedPreview?.ok && (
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
                        <code>{parsedPreview.preview.url}</code>
                      </dd>
                    </div>
                    {parsedPreview.preview.label && (
                      <div>
                        <dt>{t("pairNodeLabel")}</dt>
                        <dd>{parsedPreview.preview.label}</dd>
                      </div>
                    )}
                    {parsedPreview.preview.instanceId && (
                      <div>
                        <dt>{t("pairInstanceID")}</dt>
                        <dd>
                          <code>{parsedPreview.preview.instanceId.slice(0, 12)}</code>
                        </dd>
                      </div>
                    )}
                  </dl>
                </div>
              )}
              {parsedPreview && !parsedPreview.ok && (
                <div className="desktop-notice is-err" role="alert">
                  <span>{t(parsedPreview.code)}</span>
                </div>
              )}
              {pairErr && (
                <div className="desktop-notice is-err" role="alert">
                  <span>{pairErr}</span>
                </div>
              )}
              <div className="pair-actions">
                <button type="button" className="button" onClick={openSettings}>
                  {t("dashManageConn")}
                </button>
                <button type="submit" className="primary" disabled={busy || !parsedPreview?.ok}>
                  <Play size={14} aria-hidden="true" />
                  {t("pairAndStart")}
                </button>
              </div>
            </form>
          </div>
        </section>
      )}

      <div className="dash-status-grid" aria-label={t("dashOverviewLabel")}>
        <button type="button" className="dash-card dash-card-btn" onClick={openHost}>
          <div className="dash-card-head">
            <div className="dash-card-title">
              <Activity size={16} aria-hidden="true" />
              <span className="dash-card-heading">{t("dashHardware")}</span>
            </div>
            <div className="dash-card-head-right">
              <span className={"status " + (hostLive ? "status-completed" : "status-needs_verification")}>
                {t(hostLive ? "online" : "offline")}
              </span>
              <ChevronRight size={15} className="dash-card-chevron" aria-hidden="true" />
            </div>
          </div>
          <div className="dash-card-body">
            <MeterBar
              label="CPU"
              value={hostLive ? metrics.cpu : null}
              detail={hostLive ? t("wholeHost") : t("statusStopped")}
            />
            <MeterBar
              label={t("ram")}
              value={hostLive ? metrics.ram : null}
              detail={
                hostLive && worker && worker.system.ram > 0
                  ? bytes(worker.system.ram - worker.system.available) + " / " + bytes(worker.system.ram)
                  : undefined
              }
            />
            <MeterBar label="GPU" value={hostLive ? metrics.gpu : null} detail={gpuName} />
            <MeterBar
              label={t("workspace")}
              value={hostLive ? metrics.workspace : null}
              detail={hostLive ? bytes(usedBytes) + " / " + bytes(quotaBytes) : undefined}
            />
          </div>
        </button>

        <button type="button" className="dash-card dash-card-btn" onClick={openSettings}>
          <div className="dash-card-head">
            <div className="dash-card-title">
              <ListTodo size={16} aria-hidden="true" />
              <span className="dash-card-heading">{t("dashTasks")}</span>
            </div>
            <div className="dash-card-head-right">
              {intakeLabel && (
                <span
                  className={
                    "status " +
                    (intakeMode === "paused" || decision?.block
                      ? "status-needs_verification"
                      : intakeMode === "manual"
                        ? "status-running"
                        : "status-completed")
                  }
                >
                  {intakeLabel}
                </span>
              )}
              <ChevronRight size={15} className="dash-card-chevron" aria-hidden="true" />
            </div>
          </div>
          <div className="dash-card-body">
            <div className="dash-slot-line">
              <span className="dash-kv-label">{t("usedSlots")}</span>
              <strong className="dash-slot-num">{runningRows.length} / {worker?.activity.secondWait || runningRows.length > 1 ? 2 : 1}</strong>
            </div>
            {worker?.activity.secondWait && <span className="muted">{t(worker.activity.secondWait)}</span>}
            <div className="dash-stat-row">
              <div className="dash-stat-box is-running">
                <span>{t("running")}</span>
                <strong>{activeCount}</strong>
              </div>
              <div className="dash-stat-box is-attention">
                <span>{t("attention")}</span>
                <strong>{attentionCount}</strong>
              </div>
              <div className="dash-stat-box is-done">
                <span>{t("completed")}</span>
                <strong>{doneCount}</strong>
              </div>
            </div>
          </div>
        </button>
      </div>

      <Running status={status} now={now} t={t} openSettings={openSettings} />
      <HistoryTable items={historyRows} now={now} t={t} lang={lang} all={openHistory} />
    </section>
  );
}
