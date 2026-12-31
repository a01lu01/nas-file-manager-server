import { editable, type Edit } from './record-actions'
import { verificationText } from './verification'
import { mixedNumbers, taskLabel, validNumber } from './task-number'
import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import {
  Check,
  ChevronRight,
  Clipboard,
  FileCheck2,
  History as HistoryIcon,
  Image,
  ListTodo,
  Search,
  Video,
  X,
} from 'lucide-react'
import { Empty, Modal } from '../../../web/src/components'
import {
  bytes,
  elapsed,
  filterHistory,
  percent,
  phaseBreakdown,
  phases,
  savings,
  shortDuration,
  stamp,
  type View,
  type Task,
} from './model'
import { OpenNAS, type Controls } from './shell'
import { PairingCard } from './pairing'
import type { T } from './text'

export const RecordWriter = createContext<(edit: Edit) => Promise<void>>(async () => { throw new Error('history_changed') })

const recentLimit = 4
const warningStates = ['failed', 'input_failed', 'expired', 'needs_review', 'interrupted', 'local']
type Group = 'all' | 'active' | 'checked' | 'attention' | 'completed'
const attention = (r: Task) => !r.reviewed && warningStates.includes(r.state)
function kindIcon(row: Task) {
  return row.kind === 'encoding' ? Video : ['preview', 'heif'].includes(row.kind) ? Image : FileCheck2
}
export function matchesGroup(row: Task, group: Group) {
  switch (group) {
    case 'active':
      return row.state === 'running'
    case 'attention':
      return attention(row)
    case 'completed':
      return row.state !== 'running' && !attention(row)
    case 'checked':
      return row.readback
    default:
      return true
  }
}

export function Copy({ value, t }: { value: string; t: T }) {
  const [notice, set] = useState('')
  const timer = useRef<number>()
  useEffect(() => () => window.clearTimeout(timer.current), [])
  return (
    <span className="tasks-detail-id-row">
      <code>{value}</code>
      <button
        type="button"
        className="button"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value)
            set('copied')
          } catch {
            set('copyFailed')
          }
          window.clearTimeout(timer.current)
          timer.current = window.setTimeout(() => set(''), 2000)
        }}
      >
        {notice === 'copied' ? <Check size={14} /> : <Clipboard size={14} />}
        <span role="status">{t(notice || 'copy')}</span>
      </button>
    </span>
  )
}
function TaskStatus({ row, t, showHint = false }: { row: Task; t: T; showHint?: boolean }) {
  const result = row.reviewed ? 'reviewedLocal' : row.state === 'decoded' && row.readback ? 'returned' : row.state
  const style = attention(row) ? 'failed' : row.state === 'running' ? 'running' : 'completed'
  return (
    <span
      className={'status status-' + style}
      title={showHint && attention(row) && row.reason ? t(row.reason) : undefined}
    >
      {t(result)}
    </span>
  )
}
function Savings({ row, t }: { row: Task; t: T }) {
  const value = savings(row)
  if (value === null) return <>—</>
  return (
    <>
      {bytes(row.source)} → {bytes(row.output)}{' '}
      <span className={value < 0 ? 'tasks-row-error' : 'tasks-savings-badge'}>
        {t(value < 0 ? 'increase' : 'savedAmount')} {Math.abs(value).toFixed(1)}%
      </span>
    </>
  )
}
type Props = { view: View; t: T; lang: string; all?: () => void }
export function Running({
  view,
  t,
  remote = false,
  openNode,
}: {
  view: Pick<View, 'now' | 'running' | 'intake' | 'secondWait'>
  t: T
  remote?: boolean
  openNode?: () => void
}) {
  const mixed = mixedNumbers(view.running)
  const paused = !remote && view.intake?.mode === 'paused'
  return (
    <section className="tasks-card" aria-label={t('current')}>
      <div className="tasks-toolbar">
        <div className="tasks-type-cell">
          <ListTodo size={17} />
          <div className="tasks-type-meta">
            <strong>{t('current')}</strong>
          </div>
        </div>
      </div>
      {!view.running.length && (
        <div className="idle-panel">
          <Empty>{t('idle')}</Empty>
          {paused ? (
            <div className="idle-status is-paused">
              <span>{t('idlePaused')}</span>
              {openNode && (
                <button type="button" className="button" onClick={openNode}>
                  {t('openNode')}
                </button>
              )}
            </div>
          ) : view.intake?.state === 'ready' ? (
            <p className="idle-status">{t('idleReady')}</p>
          ) : null}
        </div>
      )}
      {view.secondWait && <p className="muted">{t(view.secondWait)}</p>}
      {view.running.map((row) => {
        const Icon = kindIcon(row)
        const pct = percent(row)
        const mode = row.execution.encode_backend
        const modeText = mode
          ? mode === 'cpu'
            ? 'CPU'
            : mode + (row.execution.gpu_cq != null ? ' CQ ' + row.execution.gpu_cq : '')
          : null
        return (
          <article key={row.key} className="task-row">
            <div className="task-icon">
              <Icon size={21} />
            </div>
            <div className="task-body">
              <div className="task-heading">
                <strong>
                  {t(row.kind)} · {taskLabel(row, t, mixed)}
                </strong>
                <span className="status status-running">
                  {t(row.phase)}
                  {pct !== null ? ' ' + pct + '%' : ''}
                </span>
                <span className="tasks-time-cell">
                  {t('elapsed')} {elapsed(view.now - row.started)}
                </span>
              </div>
              {row.eta && <span className="tasks-time-cell">{t("remainingTime")} {shortDuration(row.eta.low*1000)} – {shortDuration(row.eta.high*1000)}</span>}
              <p className="task-path">
                {[row.node, row.source > 0 ? bytes(row.source) : null, row.profile?.name, modeText]
                  .filter(Boolean)
                  .join(' · ')}
              </p>
              <progress aria-label={t(row.phase)} max={100} value={pct ?? undefined} />
              <div className="task-details">
                {phases(row).map((step, i) => {
                  const current = step === row.phase
                  const done = Object.hasOwn(row.spent, step) && !current
                  const spentMs = row.spent[step]
                  return (
                    <span key={step}>
                      {i > 0 ? ' → ' : ''}
                      <span
                        aria-current={current ? 'step' : undefined}
                        className={
                          current ? 'status status-running' : done ? 'status status-completed' : 'muted'
                        }
                      >
                        {done && <Check size={12} />}
                        {t(step)}
                        {done && spentMs > 0 ? ' ' + shortDuration(spentMs) : ''}
                      </span>
                    </span>
                  )
                })}
              </div>
            </div>
          </article>
        )
      })}
    </section>
  )
}

function Detail({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}
function Details({
  row,
  t,
  lang,
  home,
  close,
}: {
  row: Task
  t: T
  lang: string
  home: string
  close: () => void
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
  const exec = row.execution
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
        <Detail label={t('started')}>{stamp(row.started, lang)}</Detail>
        <Detail label={t('ended')}>{stamp(row.ended ?? 0, lang)}</Detail>
        <Detail label={t('input')}>{bytes(row.source)}</Detail>
        {!!row.reusedBytes && <Detail label={t('localReuse')}>{bytes(row.reusedBytes)}</Detail>}
        {!!row.output && <Detail label={t('output')}>{bytes(row.output)}</Detail>}
        {row.readback && (
          <Detail label={t('saved')}>
            <Savings row={row} t={t} />
          </Detail>
        )}
        {row.profile?.name && <Detail label={t("profile")}>{row.profile.name}</Detail>}
        {row.readback && <Detail label={t("readback")}>{t("checked")}</Detail>}
          </dl>
          <dl className="tasks-detail-list">
        {exec.encode_backend && (
          <Detail label={t('backend')}>
            {[
              exec.encoder || (exec.encode_backend === 'nvdec-nvenc' ? 'NVENC' : exec.encode_backend),
              exec.encode_backend_version,
              exec.encode_preset,
              exec.gpu_cq != null ? 'CQ ' + exec.gpu_cq : null,
            ]
              .filter(Boolean)
              .join(' · ')}
          </Detail>
        )}
        {exec.encode_fallback && <Detail label={t('fallback')}>{t(exec.encode_fallback)}</Detail>}
        {exec?.original_check && <Detail label={t("verifyOriginal")}>{verificationText(exec.original_check, t)}</Detail>}
        {exec?.output_check && <Detail label={t("verifyOutput")}>{verificationText(exec.output_check, t)}</Detail>}
        {exec?.decoder && exec.encoder && (
          <Detail label={t('videoPath')}>
            {[exec.decoder, exec.filter === 'none' ? t('noFilter') : exec.filter, exec.encoder].join(' / ')}
          </Detail>
        )}
        {!!exec?.fps && <Detail label={t('encodeSpeed')}>{exec.fps} fps</Detail>}
        <Detail label={t('elapsedBreakdown')}>
          {(() => {
            const segments = phaseBreakdown(row.spent)
            if (!segments.length) return '—'
            return (
              <div className="phase-breakdown">
                <svg
                  className="phase-bar"
                  viewBox="0 0 100 10"
                  preserveAspectRatio="none"
                  role="img"
                  aria-label={t('phaseTimeline')}
                >
                  {segments.map((seg, i) => (
                    <rect
                      key={seg.phase}
                      className={'phase-seg phase-seg-' + (i % 6)}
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
                      <span className={'phase-swatch phase-seg-' + (i % 6)} aria-hidden="true" />
                      <span>
                        {t(seg.phase)} · {seg.ms < 1000 ? seg.ms + ' ms' : elapsed(seg.ms)} ({Math.round(seg.pct)}%)
                      </span>
                    </span>
                  ))}
                </div>
              </div>
            )
          })()}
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
            <Detail label={t('gpuFirst')}>{t(exec.first_issue)} · {shortDuration(exec.first_ms ?? 0)}</Detail>
            <Detail label={t('gpuRetry')}>{t('retry_' + exec.retry)} · {shortDuration(exec.retry_ms ?? 0)}</Detail>
          </>
        )}
          </dl>
        </details>
        {error && <p role="alert">{t(error)}</p>}
      </div>
      {(row.readback || row.state === 'needs_review' || row.state === 'submitted') && (
        <p className="upload-note">{t('manual')}</p>
      )}
      <div className="modal-actions">
        {editable([row]).length > 0 && (row.reviewed || attention(row)) && (
          <button type="button" className="button" title={t("localChange")} disabled={pending} onClick={review}>
            {t(row.reviewed ? "reviewUndo" : "reviewDone")}
          </button>
        )}
        <OpenNAS t={t} home={home} />
        <button type="button" className="button" onClick={close}>
          {t('close')}
        </button>
      </div>
    </Modal>
  )
}
const defaults = { q: '', state: '', node: '', days: '0' }
export function History({
  view,
  t,
  lang,
  all,
  group = 'all',
  reset,
}: Props & { group?: Group; reset?: () => void }) {
  const save = useContext(RecordWriter)
  const [remove, confirmRemove] = useState<{rows: Edit["rows"]; all: boolean}>()
  const [pending, setPending] = useState(false)
  const [error, fail] = useState("")
  const removable = editable(view.history)
  // The initial dashboard snapshot only carries the five most recent attempts.
  const partial = !!view.summary && view.summary.total > view.history.length + view.summary.running
  async function erase() {
    if (!remove || pending) return
    setPending(true)
    try {
      await save({action:"delete",rows:remove.rows})
      confirmRemove(undefined)
    } catch(e) { fail(String(e).includes("history_changed") ? "recordRefresh" : "recordError") }
    finally { setPending(false) }
  }
  const [selected, pick] = useState<Task>()
  const [filters, set] = useState(defaults)
  const [size, resize] = useState(10)
  const [page, index] = useState(0)
  useEffect(() => index(0), [group])
  function filter(key: keyof typeof filters, value: string) {
    set({ ...filters, [key]: value })
    index(0)
  }
  function clear() {
    set(defaults)
    index(0)
    reset?.()
  }
  const base = all ? view.history.slice(0, recentLimit) : view.history
  const subset = base.filter((r) => matchesGroup(r, group))
  const rows = filterHistory(subset, filters.q, filters.state, filters.node, Number(filters.days), view.now, t)
  const mixed = mixedNumbers(base)
  const pages = Math.max(1, Math.ceil(rows.length / size)),
    at = Math.min(pages - 1, page)
  const distinct = (key: 'node' | 'state') =>
    Array.from(new Set([...base.map((r) => key === 'state' && r.reviewed ? 'reviewedLocal' : r[key]), filters[key]].filter(Boolean)))
  const filtered =
    group !== 'all' ||
    Object.keys(defaults).some(
      (k) => filters[k as keyof typeof defaults] !== defaults[k as keyof typeof defaults],
    )
  return (
    <section className="tasks-card" aria-label={t(all ? 'recent' : 'history')}>
      {all ? (
        <button type="button" className="tasks-toolbar tasks-toolbar-btn" onClick={all}>
          <div className="tasks-type-cell">
            <HistoryIcon size={17} />
            <div className="tasks-type-meta">
              <strong>{t('recent')}</strong>
            </div>
          </div>
          <ChevronRight size={16} className="dash-card-chevron" aria-hidden="true" />
        </button>
      ) : (
        <div className="tasks-toolbar">
          <label className="tasks-filter-field is-search">
            <span>{t('find')}</span>
            <div className="tasks-search-box">
              <Search size={15} />
              <input
                type="search"
                placeholder={t('search')}
                value={filters.q}
                onChange={(e) => filter('q', e.target.value)}
              />
              {filters.q && (
                <button
                  className="icon-button tasks-search-clear"
                  aria-label={t('clearSearch')}
                  onClick={() => filter('q', '')}
                >
                  <X size={14} />
                </button>
              )}
            </div>
          </label>
          <label className="tasks-filter-field">
            <span>{t('result')}</span>
            <select value={filters.state} onChange={(e) => filter('state', e.target.value)}>
              <option value="">{t('states')}</option>
              {distinct('state').map((s) => (
                <option key={s} value={s}>
                  {t(s)}
                </option>
              ))}
            </select>
          </label>
          <label className="tasks-filter-field">
            <span>{t('node')}</span>
            <select value={filters.node} onChange={(e) => filter('node', e.target.value)}>
              <option value="">{t('nodes')}</option>
              {distinct('node').map((n) => (
                <option key={n}>{n}</option>
              ))}
            </select>
          </label>
          <label className="tasks-filter-field">
            <span>{t('period')}</span>
            <select value={filters.days} onChange={(e) => filter('days', e.target.value)}>
              {['anytime', 'day', 'week', 'month'].map((d, i) => (
                <option key={d} value={[0, 1, 7, 30][i]}>
                  {t(d)}
                </option>
              ))}
            </select>
          </label>
          <div className="tasks-toolbar-actions">
            <button className="button" disabled={!filtered} onClick={clear}>
              {t('reset')}
            </button>
            <OpenNAS t={t} home={view.home} />
          </div>
          <button type="button" className="button" disabled={partial || !removable.length}
            onClick={() => { fail(""); confirmRemove({rows:removable, all:true}) }}>{t("removeAllRecords")}</button>
        </div>
      )}
      {rows.length ? (
        <div className="tasks-table-wrap">
          <table className="tasks-table">
            <thead>
              <tr>
                {['task', 'node', 'result', 'elapsed', 'saved', 'ended', 'operations'].map((k) => (
                  <th className={k === 'ended' || k === 'operations' ? 'tasks-col-center' : undefined} key={k}>
                    {t(k)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.slice(at * size, (at + 1) * size).map((row) => {
                const Icon = kindIcon(row)
                return (
                  <tr key={row.key} className={attention(row) ? 'is-attention-row' : undefined}>
                    <td>
                      <div className="tasks-type-cell">
                        <span className="tasks-type-icon">
                          <Icon size={17} />
                        </span>
                        <div className="tasks-type-meta">
                          <strong>{t(row.kind)}</strong>
                          <div className="tasks-tag-row">
                            <button
                              className="tasks-mini-tag"
                              onClick={() => pick(row)}
                              title={validNumber(row) ?? row.id}
                              aria-label={t('detail') + ' ' + taskLabel(row, t, mixed)}
                            >
                              {taskLabel(row, t, mixed)}
                            </button>
                            {row.profile?.name && (
                              <span className="task-chip">{row.profile.name}</span>
                            )}
                            {row.execution.encode_backend && (
                              <span className="task-chip">
                                {row.execution.encode_backend === 'cpu' ? 'CPU' : 'GPU'}
                              </span>
                            )}
                            {row.execution.encode_fallback && (
                              <span className="task-chip is-warn">{t('gpuFallbackTag')}</span>
                            )}
                            {!!row.reusedBytes && (
                              <span className="task-chip is-ok">{t('cacheHitTag')}</span>
                            )}
                          </div>
                        </div>
                      </div>
                    </td>
                    <td data-label={t('node')}>
                      <span className="tasks-path-main">{row.node}</span>
                    </td>
                    <td data-label={t('result')}>
                      <TaskStatus row={row} t={t} showHint />
                    </td>
                    <td data-label={t('elapsed')} className="tasks-num-cell">
                      {elapsed((row.ended ?? view.now) - row.started)}
                    </td>
                    <td data-label={t('saved')}>
                      <span className="tasks-path-sub">
                        <Savings row={row} t={t} />
                      </span>
                    </td>
                    <td data-label={t('ended')} className="tasks-time-cell tasks-col-center">
                      {stamp(row.ended ?? 0, lang)}
                    </td>
                    <td data-label={t('operations')} className="tasks-actions-cell tasks-col-center">
                      <div className="tasks-row-actions">
                        <button className="button" onClick={() => pick(row)}>
                          {t('details')}
                        </button>
                        {!all && editable([row]).length > 0 && <button type="button" className="button"
                          onClick={() => { fail(""); confirmRemove({rows:editable([row]), all:false}) }}>{t("removeRecord")}</button>}
                      </div>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      ) : filtered ? (
        <div className="tasks-empty-filtered">
          <p>{t('nomatch')}</p>
          <button className="button" onClick={clear}>
            {t('reset')}
          </button>
        </div>
      ) : (
        <Empty>{t('none')}</Empty>
      )}
      {!all && rows.length > 0 && (
        <div className="tasks-pagination">
          <div className="tasks-pagination-info">
            {t('range', {
              start: at * size + 1,
              end: Math.min(rows.length, (at + 1) * size),
              total: rows.length,
            })}
          </div>
          <div className="tasks-pagination-controls">
            <label className="tasks-pagesize-label">
              {t('pagesize')}
              <select
                value={size}
                onChange={(e) => {
                  resize(Number(e.target.value))
                  index(0)
                }}
              >
                {[10, 20, 50].map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </select>
            </label>
            <div className="tasks-page-buttons">
              <button className="button" disabled={!at} onClick={() => index(at - 1)}>
                {t('previous')}
              </button>
              <span className="tasks-page-indicator">
                {at + 1} / {pages}
              </span>
              <button className="button" disabled={at + 1 >= pages} onClick={() => index(at + 1)}>
                {t('next')}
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
      {selected && <Details row={selected} t={t} lang={lang} home={view.home} close={() => pick(undefined)} />}
    </section>
  )
}

export function TaskPage(
  props: Props & Controls & { online: boolean; openNode?: () => void; token?: string; expire?: () => void },
) {
  const { view, all, lang, t, online, openNode, token = '', expire = () => {} } = props
  const [group, choose] = useState<Group>('all')
  const Icon = all ? ListTodo : HistoryIcon
  const records = all ? [...view.running, ...view.history.slice(0, recentLimit)] : view.history
  const cards: [Group, string, string][] = [
    ['all', all ? 'allTasks' : 'allRecords', ''],
    all ? ['active', 'running', 'is-running'] : ['checked', 'checked', 'is-running'],
    ['attention', 'attention', 'is-attention'],
    ['completed', 'completed', 'is-done'],
  ]
  const intakeLabel = view.intake
    ? t(
        view.intake.mode === 'paused'
          ? 'intakePaused'
          : view.intake.mode === 'manual'
            ? 'intakeManual'
            : 'intakeAuto',
      )
    : null
  return (
    <section className="tasks-page" aria-label={t(all ? 'tasks' : 'history')}>
      <div className="console-topbar">
        <div className="console-topbar-main">
          <Icon size={17} aria-hidden="true" />
          <strong>{t(all ? 'overview' : 'historyTitle')}</strong>
          <span className="console-topbar-meta">
            {t('updated', { time: new Date(view.now).toLocaleTimeString(lang, { hour12: false }) })}
          </span>
        </div>
        <div className="console-topbar-actions">
          <div className="console-kpi-pills" role="group" aria-label={t('result')}>
            {cards.map(([key, label, style]) => (
              <button
                key={key}
                type="button"
                className={'console-kpi-pill ' + style + (group === key ? ' is-active' : '')}
                aria-pressed={group === key}
                onClick={() => choose(group === key ? 'all' : key)}
              >
                <span>{t(label)}</span>
                <strong>{records.filter((row) => matchesGroup(row, key)).length}</strong>
              </button>
            ))}
          </div>
          {all && intakeLabel && (
            <button
              type="button"
              className={
                'tasks-polling-pill intake-pill' +
                (view.intake?.mode === 'paused' ? ' is-paused' : '')
              }
              onClick={openNode}
            >
              {t('quickIntake')} · {intakeLabel}
            </button>
          )}
        </div>
      </div>
      {all && view.paired === false && (
        <PairingCard view={view} t={t} token={token} online={online} refresh={props.refresh} expire={expire} />
      )}
      {all && (group === 'all' || group === 'active') && (
        <Running t={t} view={view} openNode={openNode} />
      )}
      {group !== 'active' && <History {...props} group={group} reset={() => choose('all')} />}
    </section>
  )
}
