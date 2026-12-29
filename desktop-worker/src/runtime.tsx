import { useMemo, useState } from "react";
import { Trash2 } from "lucide-react";
import { Copy, Empty } from "./shell";
import type { T } from "./i18n";
import type { ActivityRow, LogEntry, SettingsTab } from "./types";
import { validNumber } from "../../worker/console/src/task-number";

type Tone = "normal" | "info" | "attention" | "error";
type Message = [Tone, string, SettingsTab?];
const host = new Map<string, Message>([
  ["started", ["normal", "logStarted"]], ["stopped", ["info", "logStopped"]],
  ["intake_auto", ["normal", "logAuto"]], ["intake_manual", ["info", "logManual"]],
  ["intake_paused", ["info", "logPaused", "connection"]],
  ["policy_applied", ["normal", "logApplied"]], ["policy_pending", ["info", "logPending"]],
  ["wake", ["info", "logWake"]], ["cooldown", ["info", "logCooling"]],
  ["doctor_ok", ["normal", "logDoctor"]], ["verified", ["normal", "logVerified"]],
  ["state_error", ["error", "logStateError"]], ["exited", ["error", "logExit"]],
  ["forced_stop", ["attention", "logForced"]], ["startup_error", ["error", "logStartError", "connection"]],
  ["doctor_error", ["error", "logDoctorError"]],
]);

function describe(status: string, code: string): Message {
  if (status === "encoder_unavailable") return ["attention", "logEncoder", "performance"];
  if (status === "poll_resumed") return ["normal", "logResumed"];
  if (status === "stopped" && !code) return ["info", "logStopped"];
  const stopped = status === "stopped";
  if (!stopped && status !== "task_waiting") return ["info", "logOther"];
  const tone = stopped ? "error" : "attention";
  switch (code) {
    case "workspace_quota": return [tone, "logQuota", "storage"];
    case "workspace_permissions":
    case "workspace_unavailable": return [tone, "logSpace", "storage"];
    case "network_interrupted":
    case "timeout": return [tone, "logNetwork", "connection"];
    case "node_disabled": return [tone, "node_disabled", "connection"];
    case "unauthorized": return ["error", "unauthorized", "connection"];
    default: return [tone, stopped ? "logStartError" : "logWaiting"];
  }
}

function eventFor(entry: LogEntry) {
  let number: string | undefined;
  let message: Message = ["info", "logOther"];
  let detail = entry.stream + " · ";
  if (entry.stream === "host") {
    const [event, ...fields] = entry.line.split(" ");
    message = host.get(event) ?? message;
    const safe = fields.filter(value =>
      /^(?:attempt|pid|ms)=\d{1,12}$|^exit=(?:none|-?\d{1,12})$|^from=(?:manual|auto|wake)$|^reason=(?:ready|start_(?:tools|storage|config|policy|pipe|locked|timeout|read|exit|spawn))$/.test(value)
    );
    detail += host.has(event) ? [event, ...safe].join(" ") : "other";
  } else {
    // Legacy or unrecognised lines must never leak paths, addresses or command output.
    let data;
    try { data = JSON.parse(entry.line); } catch { data = null; }
    const token = (s: unknown) => typeof s === "string" && /^[a-z0-9_]{1,64}$/.test(s) ? s : "";
    number = validNumber({id: "", taskNumber: typeof data?.task_number === "string" ? data.task_number : ""});
    const status = token(data?.status);
    const code = token(data?.code);
    message = describe(status, code);
    detail += [status, code, token(data?.encoder), number].filter(Boolean).join(" · ") || "other";
  }
  const [tone, label, action] = message;
  return { tone, label, action, number, detail, first: entry.ts, last: entry.ts, count: 1 };
}

export function runtimeEvents(logs: LogEntry[]) {
  const result: ReturnType<typeof eventFor>[] = [];
  for (const entry of logs) {
    const next = eventFor(entry);
    const prev = result[result.length - 1];
    if (prev && next.label !== "logOther" && prev.detail === next.detail) {
      prev.count++;
      prev.last = next.last;
    } else result.push(next);
  }
  return result.reverse();
}

const tones = {normal: "status-completed", info: "status-idle", attention: "runtime-attention", error: "status-failed"};
export function RuntimeEvents({logs, t, lang, clear, settings, items, select}: {
  logs: LogEntry[]; t: T; lang: string; clear: () => void; settings?: (tab: SettingsTab) => void;
  items: ActivityRow[]; select: (row: ActivityRow) => void;
}) {
  const [filter, choose] = useState<"all" | "attention" | "error">("all");
  const rows = useMemo(() => runtimeEvents(logs), [logs]);
  const clock = useMemo(() => new Intl.DateTimeFormat(lang, {
    month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false,
  }), [lang]);
  const visible = filter === "all" ? rows : rows.filter(row => row.tone === filter);
  return (
    <section className="settings-card runtime-events" aria-label={t("logsTitle")}>
      <div className="settings-card-header">
        <div className="desktop-kpi-pills" role="group" aria-label={t("logsTitle")}>
          {(["all", "attention", "error"] as const).map(key => (
            <button key={key} type="button" className={"desktop-kpi-pill" + (filter === key ? " is-active" : "")}
              aria-pressed={filter === key} onClick={() => choose(key)}>
              {t("log_" + key)} <strong>{key === "all" ? rows.length : rows.filter(r => r.tone === key).length}</strong>
            </button>
          ))}
        </div>
        <button type="button" className="button" disabled={!logs.length} onClick={clear}>
          <Trash2 size={14} aria-hidden="true" />{t("clearLogs")}
        </button>
      </div>
      {!visible.length && <Empty>{t(logs.length ? "logFiltered" : "logsEmpty")}</Empty>}
      {visible.map((row, i) => {
        const target = row.number ? items.find(r => r.taskNumber === row.number) : undefined;
        const when = clock.format(row.first) + (row.count > 1 ? " – " + clock.format(row.last) : "");
        return (
          <div className="runtime-row" key={row.first + ":" + row.detail + ":" + (visible.length - i)}>
            <span className={"status " + tones[row.tone]}>{t("log_" + row.tone)}</span>
            <div className="runtime-body">
              <strong>{t(row.label)}{row.count > 1 && <span className="runtime-count"> × {row.count}</span>}</strong>
              <details>
                <summary>{t("logTech")}</summary>
                <Copy value={when + " · " + row.detail} t={t} />
              </details>
            </div>
            <div className="runtime-meta">
              <span>{when}</span>
              {row.action && settings && (
                <button type="button" className="button" onClick={() => settings(row.action!)}>
                  {t("settings")} · {t("tab_" + row.action)}
                </button>
              )}
              {target && <button type="button" className="button" onClick={() => select(target)}>{target.taskNumber}</button>}
            </div>
          </div>
        );
      })}
    </section>
  );
}
