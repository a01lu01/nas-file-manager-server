import { editable, type Edit } from '../../worker/console/src/record-actions'
import { verificationText } from '../../worker/console/src/verification'
import { mixedNumbers, taskLabel, validNumber } from '../../worker/console/src/task-number'
import { createContext, useContext, useEffect, useState, type ReactNode } from "react";
import {
  Check,
  ChevronRight,
  FileCheck2,
  History as HistoryIcon,
  Image,
  ListTodo,
  Search,
  ListFilter,
  Video,
  X,
} from "lucide-react";
import {
  bytes,
  elapsed,
  filterHistory,
  isAttention,
  matchesGroup,
  percent,
  phaseBreakdown,
  phases,
  rowState,
  savings,
  shortDuration,
  stamp,
  type Group,
} from "./model";
import { Copy, Empty, Modal } from "./shell";
import type { T } from "./i18n";
import { RuntimeEvents } from "./runtime";
import type { ActivityRow, LogEntry, SettingsTab, SidecarStatus } from "./types";

export const RecordWriter = createContext<(edit: Edit) => Promise<void>>(async () => { throw new Error('history_changed') })

const recentLimit = 3;

function kindIcon(row: ActivityRow) {
  return row.kind === "encoding" ? Video : ["preview", "heif"].includes(row.kind) ? Image : FileCheck2;
}

function TaskStatus({ row, t, showHint = false }: { row: ActivityRow; t: T; showHint?: boolean }) {
  const st = rowState(row);
  const label = st === "decoded" && row.readback ? "returned" : st;
  const tone = isAttention(row) ? "failed" : st === "running" ? "running" : "completed";
  return (
    <span className={"status status-" + tone} title={showHint && row.reason ? t(row.reason) : undefined}>
      {t(label)}
    </span>
  );
}

function Savings({ row, t, compact = false }: { row: ActivityRow; t: T; compact?: boolean }) {
  const value = savings(row);
  if (value === null) return <>—</>;
  const full = `${bytes(row.source)} → ${bytes(row.output)}`;
  const badge = (
    <span className={value < 0 ? "tasks-row-error" : "tasks-savings-badge"} title={compact ? full : undefined}>
      {t(value < 0 ? "increase" : "savedAmount")} {Math.abs(value).toFixed(1)}%
    </span>
  );
  if (compact) return badge;
  return (
    <>
      {full} {badge}
    </>
  );
}

export function Running({
  status,
  now,
  t,
  openSettings,
}: {
  status: SidecarStatus | null;
  now: number;
  t: T;
  openSettings?: () => void;
}) {
  const rows = status?.worker?.activity.running ?? [];
  const mixed = mixedNumbers(rows);
  const running = Boolean(status?.running);
  const paused = running && (status?.worker?.intake.mode === "paused" || Boolean(status?.worker?.decision?.block));
  const ready = running && status?.worker?.intake.state === "ready" && !paused;

  return (
    <section className="tasks-card" aria-label={t("current")}>
      <div className="tasks-toolbar">
        <div className="tasks-type-cell">
          <ListTodo size={17} aria-hidden="true" />
          <div className="tasks-type-meta">
            <strong>{t("current")}</strong>
          </div>
        </div>
      </div>

      {!rows.length && (
        <div className="idle-panel">
          <Empty>{t("idle")}</Empty>
          {!running ? (
            <div className="idle-status is-paused">
              <span>{t("idleStopped")}</span>
            </div>
          ) : paused ? (
            <div className="idle-status is-paused">
              <span>{t(status?.worker?.decision?.block || "idlePaused")}</span>
              {openSettings && (
                <button type="button" className="button" onClick={openSettings}>
                  {t("openIntake")}
                </button>
              )}
            </div>
          ) : ready ? (
            <p className="idle-status">{t("idleReady")}</p>
          ) : null}
        </div>
      )}

      {status?.worker?.activity.secondWait && <p className="muted">{t(status?.worker?.activity.secondWait)}</p>}
      {rows.map((row) => {
        const Icon = kindIcon(row);
        const pct = percent(row);
        const exec = row.execution;
        const mode = exec?.encode_backend;
        const modeText = mode
          ? mode === "cpu"
            ? "CPU"
            : mode + (exec?.gpu_cq != null ? " CQ " + exec.gpu_cq : "")
          : null;
        return (
          <article key={row.key} className="task-row">
            <div className="task-icon">
              <Icon size={21} aria-hidden="true" />
            </div>
            <div className="task-body">
              <div className="task-heading">
                <strong>
                  {t(row.kind)} · {taskLabel(row, t, mixed)}
                </strong>
                <span className="status status-running">
                  {t(row.phase)}
                  {pct !== null ? " " + pct + "%" : ""}
                </span>
                {row.started ? (
                  <span className="tasks-time-cell">
                    {t("elapsed")} {elapsed(now - row.started)}
                  </span>
                ) : null}
              </div>
              {row.eta && <span className="tasks-time-cell">{t("remainingTime")} {shortDuration(row.eta.low*1000)} – {shortDuration(row.eta.high*1000)}</span>}
              <p className="task-path">
                {[row.node, row.source && row.source > 0 ? bytes(row.source) : null, row.profile?.name, modeText]
                  .filter(Boolean)
                  .join(" · ")}
              </p>
              <progress aria-label={t(row.phase)} max={100} value={pct ?? undefined} />
              <div className="task-details">
                {phases(row).map((step, i) => {
                  const current = step === row.phase;
                  const spent = row.spent ?? {};
                  const done = Object.hasOwn(spent, step) && !current;
                  const spentMs = spent[step];
                  return (
                    <span key={step}>
                      {i > 0 ? " → " : ""}
                      <span
                        aria-current={current ? "step" : undefined}
                        className={current ? "status status-running" : done ? "status status-completed" : "muted"}
                      >
                        {done && <Check size={12} aria-hidden="true" />}
                        {t(step)}
                        {done && spentMs > 0 ? " " + shortDuration(spentMs) : ""}
                      </span>
                    </span>
                  );
                })}
              </div>
            </div>
          </article>
        );
      })}
    </section>
  );
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

function Details({
  row,
  t,
  lang,
  close,
}: {
  row: ActivityRow;
  t: T;
  lang: string;
  close: () => void;
}) {
  const save = useContext(RecordWriter)
  const [pending, setPending] = useState(false)
  const [error, fail] = useState("")
  async function review() {
    setPending(true)
    try {
      await save({ action: row.reviewed ? "undo" : "review", rows: editable([row]) })
      close()
    } catch (e) {
      fail(String(e).includes("history_changed") ? "recordRefresh" : "recordError")
    } finally { setPending(false) }
  }
  const exec = row.execution;
  const segments = phaseBreakdown(row.spent);
  return (
    <Modal title={t(row.kind) + " · " + (validNumber(row) || row.id.slice(0, 8))} t={t} onClose={close}>
      <div className="record-sheet">
        <div className="record-summary"><TaskStatus row={row} t={t} />
          <strong>{t("elapsed")} {elapsed(Math.max(0,(row.ended ?? Date.now()) - (row.started ?? 0)))}</strong>
          {row.node && <span>{row.node}</span>}
        </div>
        {row.reason && <p className="record-reason">{t(row.reason)}</p>}
        {!!row.reviewed && <p>{t("initialResult")} · {t(row.state || "failed")} · {t("reviewedAt")} {stamp(row.reviewed,lang)}</p>}
        {row.protected && <p>{t("waitingRecovery")}</p>}
        <div className="record-columns">
          <dl className="tasks-detail-list">
        {row.started ? <Detail label={t("started")}>{stamp(row.started, lang)}</Detail> : null}
        {row.ended || row.updated ? (
          <Detail label={t("ended")}>{stamp(row.ended ?? row.updated, lang)}</Detail>
        ) : null}
        {row.source ? <Detail label={t("input")}>{bytes(row.source)}</Detail> : null}
        {!!row.reusedBytes && <Detail label={t("localReuse")}>{bytes(row.reusedBytes)}</Detail>}
        {!!row.output && <Detail label={t("output")}>{bytes(row.output)}</Detail>}
        {row.readback && (
          <Detail label={t("saved")}>
            <Savings row={row} t={t} />
          </Detail>
        )}
        {row.profile?.name && <Detail label={t("profile")}>{row.profile.name}</Detail>}
        {row.readback && <Detail label={t("readback")}>{t("checked")}</Detail>}
          </dl>
          <dl className="tasks-detail-list">
        {exec?.encode_backend && (
          <Detail label={t("backend")}>
            {[
              exec.encoder || (exec.encode_backend === 'nvdec-nvenc' ? 'NVENC' : exec.encode_backend),
              exec.encode_backend_version,
              exec.encode_preset,
              exec.gpu_cq != null ? "CQ " + exec.gpu_cq : null,
            ]
              .filter(Boolean)
              .join(" · ")}
          </Detail>
        )}
        {exec?.encode_fallback && <Detail label={t("fallback")}>{t(exec.encode_fallback)}</Detail>}
        {exec?.original_check && <Detail label={t("verifyOriginal")}>{verificationText(exec.original_check, t)}</Detail>}
        {exec?.output_check && <Detail label={t("verifyOutput")}>{verificationText(exec.output_check, t)}</Detail>}
        {exec?.decoder && exec.encoder && (
          <Detail label={t("videoPath")}>
            {[exec.decoder, exec.filter === "none" ? t("noFilter") : exec.filter, exec.encoder].join(" / ")}
          </Detail>
        )}
        {!!exec?.fps && <Detail label={t("encodeSpeed")}>{exec.fps} fps</Detail>}
        <Detail label={t("elapsedBreakdown")}>
          {!segments.length ? (
            "—"
          ) : (
            <div className="phase-breakdown">
              <svg
                className="phase-bar"
                viewBox="0 0 100 10"
                preserveAspectRatio="none"
                role="img"
                aria-label={t("phaseTimeline")}
              >
                {segments.map((seg, i) => (
                  <rect
                    key={seg.phase}
                    className={"phase-seg phase-seg-" + (i % 6)}
                    x={seg.x}
                    y="0"
                    width={Math.max(0.5, seg.pct)}
                    height="10"
                  />
                ))}
              </svg>
              <div className="phase-legend">
                {segments.map((seg, i) => (
                  <span key={seg.phase} className="phase-legend-item">
                    <span className={"phase-swatch phase-seg-" + (i % 6)} aria-hidden="true" />
                    <span>
                      {t(seg.phase)} · {seg.ms < 1000 ? seg.ms + " ms" : elapsed(seg.ms)} (
                      {Math.round(seg.pct)}%)
                    </span>
                  </span>
                ))}
              </div>
            </div>
          )}
        </Detail>
          </dl>
        </div>
        <details>
          <summary>{t("moreRecord")}</summary>
          <dl className="tasks-detail-list">
        <Detail label={t('rawId')}>
          <Copy value={row.id} t={t} />
        </Detail>
          {row.profile && <Detail label={t("revision")}><Copy value={row.profile.revision} t={t} /></Detail>}
        {exec?.retry && exec.first_issue && (
          <>
            <Detail label={t("gpuFirst")}>{t(exec.first_issue)} · {shortDuration(exec.first_ms ?? 0)}</Detail>
            <Detail label={t("gpuRetry")}>{t("retry_" + exec.retry)} · {shortDuration(exec.retry_ms ?? 0)}</Detail>
          </>
        )}
          </dl>
        </details>
        {error && <p role="alert">{t(error)}</p>}
      </div>
      <div className="modal-actions">
        {editable([row]).length > 0 && (row.reviewed || isAttention(row)) && (
          <button type="button" className="button" title={t("localChange")} disabled={pending} onClick={review}>
            {t(row.reviewed ? "reviewUndo" : "reviewDone")}
          </button>
        )}
        <button type="button" className="button" onClick={close}>
          {t("close")}
        </button>
      </div>
    </Modal>
  );
}

const defaultFilters = { q: "", state: "", days: "0" };

export function HistoryTable({
  items,
  now,
  t,
  lang,
  all,
  group = "all",
  reset,
}: {
  items: ActivityRow[];
  now: number;
  t: T;
  lang: string;
  all?: () => void;
  group?: Group;
  reset?: () => void;
}) {
  const save = useContext(RecordWriter)
  const [remove, confirmRemove] = useState<{rows: Edit["rows"]; all: boolean}>()
  const [pending, setPending] = useState(false)
  const [error, fail] = useState("")
  const removable = editable(items)
  async function erase() {
    if (!remove || pending) return
    setPending(true)
    try {
      await save({action:"delete",rows:remove.rows})
      confirmRemove(undefined)
    } catch(e) { fail(String(e).includes("history_changed") ? "recordRefresh" : "recordError") }
    finally { setPending(false) }
  }
  const [selected, pick] = useState<ActivityRow>();
  const [filters, set] = useState(defaultFilters);
  const [size, resize] = useState(10);
  const [page, index] = useState(0);

  useEffect(() => index(0), [group]);

  function filter(key: keyof typeof defaultFilters, value: string) {
    set({ ...filters, [key]: value });
    index(0);
  }
  function clear() {
    set(defaultFilters);
    index(0);
    reset?.();
  }

  const base = all ? items.slice(0, recentLimit) : items;
  const subset = base.filter((r) => matchesGroup(r, group));
  const rows = filterHistory(subset, filters.q, filters.state, Number(filters.days), now, t);
  const mixed = mixedNumbers(base);
  const pages = Math.max(1, Math.ceil(rows.length / size));
  const at = Math.min(pages - 1, page);
  const states = Array.from(new Set([...base.map((r) => rowState(r)), filters.state].filter(Boolean)));
  const filtered =
    group !== "all" ||
    Object.keys(defaultFilters).some(
      (k) => filters[k as keyof typeof defaultFilters] !== defaultFilters[k as keyof typeof defaultFilters]
    );

  return (
    <section className={all ? "tasks-card recent-items" : "tasks-card"} aria-label={t(all ? "recent" : "history")}>
      {all ? (
        <div className="recent-heading">
        <button type="button" className="tasks-toolbar tasks-toolbar-btn" onClick={all}>
          <div className="tasks-type-cell">
            <HistoryIcon size={17} aria-hidden="true" />
            <div className="tasks-type-meta">
              <strong>{t("recent")}</strong>
            </div>
          </div>
          <ChevronRight size={16} className="dash-card-chevron" aria-hidden="true" />
        </button>
        <button type="button" className="text-button" onClick={() => window.dispatchEvent(new Event("nfm-fit"))}>{t("fitWindow")}</button>
        </div>
      ) : (
        <div className="tasks-toolbar">
          <label className="tasks-filter-field is-search">
            <span>{t("find")}</span>
            <div className="tasks-search-box">
              <Search size={15} aria-hidden="true" />
              <input
                type="search"
                placeholder={t("search")}
                value={filters.q}
                onChange={(e) => filter("q", e.target.value)}
              />
              {filters.q && (
                <button
                  type="button"
                  className="icon-button tasks-search-clear"
                  aria-label={t("clearSearch")}
                  onClick={() => filter("q", "")}
                >
                  <X size={14} />
                </button>
              )}
            </div>
          </label>
          <label className="tasks-filter-field">
            <span>{t("result")}</span>
            <select value={filters.state} onChange={(e) => filter("state", e.target.value)}>
              <option value="">{t("states")}</option>
              {states.map((s) => (
                <option key={s} value={s}>
                  {t(s)}
                </option>
              ))}
            </select>
          </label>
          <label className="tasks-filter-field">
            <span>{t("period")}</span>
            <select value={filters.days} onChange={(e) => filter("days", e.target.value)}>
              {["anytime", "day", "week", "month"].map((d, i) => (
                <option key={d} value={[0, 1, 7, 30][i]}>
                  {t(d)}
                </option>
              ))}
            </select>
          </label>
          <div className="tasks-toolbar-actions">
            <button type="button" className="button" disabled={!filtered} onClick={clear}>
              {t("reset")}
            </button>
          </div>
          <button type="button" className="button" disabled={!removable.length}
            onClick={() => { fail(""); confirmRemove({rows:removable, all:true}) }}>{t("removeAllRecords")}</button>
        </div>
      )}

      {rows.length ? (
        <div className="tasks-table-wrap">
          <table className="tasks-table">
            <thead>
              <tr>
                {["task", "result", "elapsed", "saved", "ended", "operations"].map((k) => (
                  <th
                    className={k === "ended" || k === "operations" ? "tasks-col-center" : undefined}
                    key={k}
                  >
                    {t(k)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.slice(at * size, (at + 1) * size).map((row) => {
                const Icon = kindIcon(row);
                const durationMs =
                  row.started && (row.ended ?? row.updated) ? (row.ended ?? row.updated ?? now) - row.started : 0;
                return (
                  <tr key={row.key} className={isAttention(row) ? "is-attention-row" : undefined}>
                    <td>
                      <div className="tasks-type-cell">
                        <span className="tasks-type-icon" title={t(row.kind)} aria-label={t(row.kind)}>
                          <Icon size={16} aria-hidden="true" />
                        </span>
                        <button
                          type="button"
                          className="desktop-task-id"
                          onClick={() => pick(row)}
                          title={t(row.kind) + " · " + (validNumber(row) ?? row.id)}
                          aria-label={t("detail") + " " + taskLabel(row, t, mixed)}
                        >
                          {taskLabel(row, t, mixed)}
                        </button>
                      </div>
                    </td>
                    <td data-label={t("result")}>
                      <TaskStatus row={row} t={t} showHint />
                    </td>
                    <td data-label={t("elapsed")} className="tasks-num-cell">
                      {durationMs > 0 ? elapsed(durationMs) : "—"}
                    </td>
                    <td data-label={t("saved")}>
                      <Savings row={row} t={t} compact />
                    </td>
                    <td data-label={t("ended")} className="tasks-time-cell tasks-col-center">
                      {stamp(row.ended ?? row.updated, lang)}
                    </td>
                    <td data-label={t("operations")} className="tasks-actions-cell tasks-col-center">
                      <div className="tasks-row-actions">
                        <button type="button" className="button" onClick={() => pick(row)}>
                          {t("details")}
                        </button>
                        {!all && editable([row]).length > 0 && <button type="button" className="button"
                          onClick={() => { fail(""); confirmRemove({rows:editable([row]), all:false}) }}>{t("removeRecord")}</button>}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : filtered ? (
        <div className="tasks-empty-filtered">
          <p>{t("nomatch")}</p>
          <button type="button" className="button" onClick={clear}>
            {t("reset")}
          </button>
        </div>
      ) : (
        <Empty>{t("none")}</Empty>
      )}

      {!all && rows.length > 0 && (
        <div className="tasks-pagination">
          <div className="tasks-pagination-info">
            {t("range", {
              start: at * size + 1,
              end: Math.min(rows.length, (at + 1) * size),
              total: rows.length,
            })}
          </div>
          <div className="tasks-pagination-controls">
            <label className="tasks-pagesize-label">
              {t("pagesize")}
              <select
                value={size}
                onChange={(e) => {
                  resize(Number(e.target.value));
                  index(0);
                }}
              >
                {[10, 20, 50].map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </select>
            </label>
            <div className="tasks-page-buttons">
              <button type="button" className="button" disabled={!at} onClick={() => index(at - 1)}>
                {t("previous")}
              </button>
              <span className="tasks-page-indicator">
                {at + 1} / {pages}
              </span>
              <button
                type="button"
                className="button"
                disabled={at + 1 >= pages}
                onClick={() => index(at + 1)}
              >
                {t("next")}
              </button>
            </div>
          </div>
        </div>
      )}

      {remove && <Modal t={t} title={t(remove.all ? "removeAllRecords" : "removeRecord")} onClose={() => { if (!pending) confirmRemove(undefined) }}>
        <p>{t(remove.all ? "removeScope" : "removeOne", {count:remove.rows.length})}</p>
        <p className="muted">{t("localChange")}</p>
        {error && <p role="alert">{t(error)}</p>}
        <div className="modal-actions">
          <button type="button" className="button" disabled={pending} onClick={() => confirmRemove(undefined)}>{t("close")}</button>
          <button type="button" className="button danger" disabled={pending || !!error} onClick={erase}>{t(remove.all ? "removeAllRecords" : "removeRecord")}</button>
        </div>
      </Modal>}
      {selected && <Details row={selected} t={t} lang={lang} close={() => pick(undefined)} />}
    </section>
  );
}

export function HistoryPage({
  status,
  logs,
  now,
  t,
  lang,
  onClearLogs,
  onOpenSettings,
}: {
  status: SidecarStatus | null;
  logs: LogEntry[];
  now: number;
  t: T;
  lang: string;
  onClearLogs: () => void;
  onOpenSettings?: (target: SettingsTab) => void;
}) {
  const [group, choose] = useState<Group>("all");
  const [tab, setTab] = useState<"records" | "logs">("records");
  const [eventTask, selectTask] = useState<ActivityRow>();
  const items = status?.worker?.activity.history ?? [];
  const cards: [Group, string, string][] = [
    ["all", "allRecords", ""],
    ["checked", "checked", "is-running"],
    ["attention", "attention", "is-attention"],
    ["completed", "completed", "is-done"],
  ];

  return (
    <section className="tasks-page" aria-label={t("history")}>
      <div className="desktop-tabbar">
        <div className="tasks-tabs" role="tablist" aria-label={t("history")}>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "records"}
            className={"tasks-tab" + (tab === "records" ? " active" : "")}
            onClick={() => setTab("records")}
          >
            <HistoryIcon size={15} aria-hidden="true" />
            <span>{t("tabHistoryRecords")}</span>
            <span className="tasks-tab-pill">{items.length}</span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === "logs"}
            className={"tasks-tab" + (tab === "logs" ? " active" : "")}
            onClick={() => setTab("logs")}
          >
            <ListFilter size={15} aria-hidden="true" />
            <span>{t("tabRuntimeLogs")}</span>
            <span className="tasks-tab-pill">{logs.length}</span>
          </button>
        </div>
        {tab === "records" && (
          <div className="desktop-tabbar-right">
            <div className="desktop-kpi-pills" role="group" aria-label={t("result")}>
              {cards.map(([key, label, style]) => (
                <button
                  key={key}
                  type="button"
                  className={"desktop-kpi-pill " + style + (group === key ? " is-active" : "")}
                  aria-pressed={group === key}
                  onClick={() => choose(group === key ? "all" : key)}
                >
                  <span>{t(label)}</span>
                  <strong>{items.filter((row) => matchesGroup(row, key)).length}</strong>
                </button>
              ))}
            </div>
          </div>
        )}
      </div>

      {tab === "records" ? (
        <HistoryTable items={items} now={now} t={t} lang={lang} group={group} reset={() => choose("all")} />
      ) : (
        <>
          <RuntimeEvents logs={logs} items={items} t={t} lang={lang} clear={onClearLogs}
            settings={onOpenSettings} select={selectTask} />
          {eventTask && <Details row={eventTask} t={t} lang={lang} close={() => selectTask(undefined)} />}
        </>
      )}
    </section>
  );
}
