import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  ChevronRight,
  Clipboard,
  History,
  LayoutDashboard,
  Link2,
  Play,
  Server,
  Settings,
  Square,
  X,
} from "lucide-react";
import { stamp } from "./model";
import type { T } from "./i18n";
import type { Page, SidecarStatus } from "./types";

const tabs: Record<Page, typeof LayoutDashboard> = {
  dashboard: LayoutDashboard,
  history: History,
  host: Server,
  settings: Settings,
};

export function Empty({ children }: { children: ReactNode }) {
  return (
    <div className="empty">
      <p>{children}</p>
    </div>
  );
}

export function NoticeBar({ kind, text, onClose }: { kind: "ok" | "err"; text: string; onClose?: () => void }) {
  return (
    <div className={"desktop-notice is-" + kind} role={kind === "err" ? "alert" : "status"}>
      <div className="dash-alert-content">
        {kind === "ok" ? <CheckCircle2 size={16} aria-hidden="true" /> : <AlertTriangle size={16} aria-hidden="true" />}
        <span>{text}</span>
      </div>
      {onClose && (
        <button type="button" className="icon-button" aria-label="Close" onClick={onClose}>
          <X size={14} />
        </button>
      )}
    </div>
  );
}

export function Modal({
  title,
  t,
  onClose,
  children,
}: {
  title: string;
  t: T;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current;
    dialog?.showModal?.();
    return () => {
      if (dialog?.open) dialog.close();
    };
  }, []);
  return (
    <dialog
      ref={ref}
      aria-label={title}
      onCancel={(e) => {
        e.preventDefault();
        onClose();
      }}
    >
      <div className="modal-title">
        <h2>{title}</h2>
        <button autoFocus type="button" className="icon-button" aria-label={t("close")} onClick={onClose}>
          <X size={19} />
        </button>
      </div>
      {children}
    </dialog>
  );
}

export function Copy({ value, t }: { value: string; t: T }) {
  const [notice, set] = useState("");
  const timer = useRef<number>();
  useEffect(() => () => window.clearTimeout(timer.current), []);
  return (
    <span className="tasks-detail-id-row">
      <code>{value}</code>
      <button
        type="button"
        className="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value);
            set("copied");
          } catch {
            set("copyFailed");
          }
          window.clearTimeout(timer.current);
          timer.current = window.setTimeout(() => set(""), 2000);
        }}
      >
        {notice === "copied" ? <Check size={14} /> : <Clipboard size={14} />}
        <span role="status">{t(notice || "copy")}</span>
      </button>
    </span>
  );
}

export function connBadge(
  status: SidecarStatus | null,
  configured: boolean
): { key: string; tone: string; params?: Record<string, string | number> } {
  if (!configured) return { key: "unpaired", tone: "status-needs_verification" };
  if (status?.power_state === "sleeping") return { key: "statusSleeping", tone: "status-needs_verification" };
  if (status?.power_state === "cooldown") {
    return {
      key: "statusCooldown",
      tone: "status-needs_verification",
      params: { seconds: status.cooldown_remaining_secs },
    };
  }
  if (!status?.running) {
    return status?.last_error
      ? { key: "statusStopped", tone: "status-failed" }
      : { key: "statusStopped", tone: "status-needs_verification" };
  }
  const intake = status.worker?.intake;
  if (intake?.mode === "paused") return { key: "statusPaused", tone: "status-needs_verification" };
  if (intake?.state === "ready") return { key: "nodeReady", tone: "status-completed" };
  if (intake?.state === "paused") return { key: "nodePaused", tone: "status-needs_verification" };
  if (intake?.state === "disabled") return { key: "node_disabled", tone: "status-failed" };
  if (intake?.state === "expired") return { key: "nodeExpired", tone: "status-failed" };
  return { key: "statusRunning", tone: "status-completed" };
}

interface ShellProps {
  page: Page;
  go: (next: Page) => void;
  t: T;
  lang: string;
  serverUrl: string;
  onOpenConnection: () => void;
  nodeName: string;
  version?: string;
  status: SidecarStatus | null;
  running: boolean;
  runningCount: number;
  configured: boolean;
  intakeMode?: "auto" | "manual" | "paused";
  lastError?: string | null;
  busy: boolean;
  onStart: () => void;
  onStop: () => void;
  children: ReactNode;
}

export function Shell(props: ShellProps) {
  const {
    page,
    go,
    t,
    lang,
    serverUrl,
    onOpenConnection,
    nodeName,
    version,
    status,
    running,
    runningCount,
    configured,
    intakeMode,
    lastError,
    busy,
    onStart,
    onStop,
    children,
  } = props;
  const hostDot = lastError ? "is-danger" : !running || intakeMode === "paused" ? "is-warn" : "is-ok";
  const badge = connBadge(status, configured);
  const worker = status?.worker ?? null;
  const serverText = serverUrl.trim().replace(/\/+$/, "");
  const intakeLabel = !configured
    ? ""
    : !running
      ? ""
      : t(intakeMode === "paused" ? "intakePaused" : intakeMode === "manual" ? "intakeManual" : "intakeAuto");
  const lastReportText = worker?.intake.lastReport
    ? stamp(worker.intake.lastReport, lang)
    : running
      ? t("nodeWaiting")
      : t("statusStopped");

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand">
          <img className="brand-symbol" src="/icon.png" alt="" aria-hidden="true" width={38} height={38} />
          <div className="brand-caption">
            <span>
              NFM <strong>Media</strong>
            </span>
            <small className="brand-version">
              {t("desktopBadge")} {version ? "v" + version : ""}
            </small>
          </div>
        </div>

        <nav className="main-nav">
          {(Object.keys(tabs) as Page[]).map((key) => {
            const Icon = tabs[key];
            return (
              <button
                key={key}
                type="button"
                className={page === key ? "active" : ""}
                aria-current={page === key ? "page" : undefined}
                onClick={() => go(key)}
              >
                <Icon size={19} />
                <span>{t(key)}</span>
                {key === "dashboard" && runningCount > 0 && (
                  <span className="nav-pill" aria-label={t("running")}>
                    {runningCount}
                  </span>
                )}
                {key === "host" && <span className={"nav-dot " + hostDot} aria-hidden="true" />}
                {key === "settings" && !configured && (
                  <span className="nav-dot is-warn" aria-hidden="true" />
                )}
              </button>
            );
          })}
        </nav>

        <div className="sidebar-footer">
          <div className="sidebar-conn-wrap">
            <button
              type="button"
              className="sidebar-conn-card"
              onClick={onOpenConnection}
            >
              <div className="sidebar-conn-row">
                <span className={"nav-dot " + hostDot} aria-hidden="true" />
                <span className="sidebar-conn-title">{t(badge.key, badge.params)}</span>
                <ChevronRight size={13} className="sidebar-conn-chevron" aria-hidden="true" />
              </div>
              {(nodeName || intakeLabel) && (
                <span className="sidebar-conn-sub">
                  {[nodeName, intakeLabel].filter(Boolean).join(" · ")}
                </span>
              )}
            </button>
            <div className="sidebar-conn-popover" role="region" aria-label={t("dashConn")}>
              <div className="sidebar-conn-pop-head">
                <span className="sidebar-conn-pop-title">
                  <Link2 size={14} aria-hidden="true" />
                  <strong>{t("dashConn")}</strong>
                </span>
                <span className={"status " + badge.tone}>{t(badge.key, badge.params)}</span>
              </div>
              <code className="sidebar-conn-pop-url">{serverText || "—"}</code>
              <dl className="sidebar-conn-pop-grid">
                <div>
                  <dt>{t("node")}</dt>
                  <dd>{nodeName || "—"}</dd>
                </div>
                <div>
                  <dt>{t("intakeMode")}</dt>
                  <dd>{intakeLabel || "—"}</dd>
                </div>
                <div>
                  <dt>{t("reportInterval")}</dt>
                  <dd>{worker?.intake.interval ? t("beatPeriod", { seconds: String(worker.intake.interval) }) : "—"}</dd>
                </div>
                <div>
                  <dt>{t("lastReport")}</dt>
                  <dd>{lastReportText}</dd>
                </div>
              </dl>
              <button
                type="button"
                className="sidebar-conn-pop-foot"
                onClick={onOpenConnection}
              >
                <span>{t("connOpenSettings")}</span>
                <ChevronRight size={13} aria-hidden="true" />
              </button>
            </div>
          </div>
          {!running ? (
            <button
              type="button"
              className="sidebar-power-btn is-start"
              disabled={busy || !configured}
              onClick={onStart}
            >
              <Play size={14} aria-hidden="true" />
              <span>{t("startWorker")}</span>
            </button>
          ) : (
            <button
              type="button"
              className="sidebar-power-btn is-stop"
              disabled={busy}
              onClick={onStop}
            >
              <Square size={13} aria-hidden="true" />
              <span>{t("stopWorker")}</span>
            </button>
          )}
        </div>
      </aside>
      <div className="workspace">
        <main className="main-content">
          {children}
        </main>
      </div>
    </div>
  );
}
