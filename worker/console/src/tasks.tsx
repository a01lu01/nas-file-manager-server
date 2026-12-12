import { useEffect, useRef, useState, type ReactNode } from 'react'
import {
  Check,
  ChevronLeft,
  ChevronRight,
  Clipboard,
  FileCheck2,
  Image,
  Inbox,
  Search,
  Video,
  X,
} from 'lucide-react'
import { bytes, elapsed, filterHistory, percent, phases, savings, stamp, type View, type Task } from './model'
import type { T } from './text'

export function Dialog({
  title,
  close,
  t,
  children,
  busy = false,
}: {
  title: string
  close: () => void
  t: T
  children: ReactNode
  busy?: boolean
}) {
  const ref = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const el = ref.current!,
      before = document.activeElement
    el.showModal()
    return () => {
      el.close()
      if (before instanceof HTMLElement) before.focus()
    }
  }, [])
  return (
    <dialog
      ref={ref}
      aria-labelledby="dialogHeading"
      onCancel={(e) => {
        e.preventDefault()
        if (!busy) close()
      }}
    >
      <header>
        <h2 id="dialogHeading">{title}</h2>
        <button disabled={busy} className="square bare" onClick={close} aria-label={t('close')}>
          <X />
        </button>
      </header>
      {children}
    </dialog>
  )
}

export function Copy({ value, t }: { value: string; t: T }) {
  const [notice, set] = useState('')
  return (
    <span className="copy">
      <code>{value}</code>
      <button
        className="square bare"
        aria-label={t('copy')}
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value)
            set('copied')
          } catch {
            set('copyFailed')
          }
          window.setTimeout(() => set(''), 2000)
        }}
      >
        <Clipboard />
      </button>
      <small role="status">{t(notice)}</small>
    </span>
  )
}
export function TaskStatus({ row, t }: { row: Task; t: T }) {
  const warn = ['failed', 'input_failed', 'expired', 'needs_review', 'interrupted', 'local'].includes(row.state)
  const result = row.state === 'decoded' && row.readback ? 'returned' : row.state
  return (
    <span className={'status ' + (warn ? 'warn' : '')}>
      <i />
      {t(result)}
    </span>
  )
}
function Savings({ row, t }: { row: Task; t: T }) {
  const percent = savings(row)
  if (percent === null) return <>—</>
  return (
    <span>
      {bytes(row.source)} → {bytes(row.output)}{' '}
      <span className="subtle">
        ({t(percent < 0 ? 'increase' : 'savedAmount')} {Math.abs(percent).toFixed(1)}%)
      </span>
    </span>
  )
}
export function Running({ view, t }: { view: View; t: T }) {
  return (
    <section className="panel">
      <header>
        <h2>{t('current')}</h2>
        <span className="subtle">{t('localOnly')}</span>
      </header>
      {!view.running.length && (
        <div className="empty">
          <Inbox />
          <strong>{t('idle')}</strong>
          <span>{t('queue')}</span>
        </div>
      )}
      {view.running.map((row) => {
        const Icon =
          row.kind === 'encoding' ? Video : ['preview', 'heif'].includes(row.kind) ? Image : FileCheck2
        const pct = percent(row),
          steps = phases(row)
        const mode = row.execution.encode_backend
        return (
          <article className="activeTask" key={row.key}>
            <div className="label">
              <span className="tile">
                <Icon />
              </span>
              <div>
                <h3>
                  {t(row.kind)} · <code>{row.id.slice(0, 8)}</code>
                </h3>
                <span className="subtle">
                  {[row.node, row.profile?.name, mode ? (mode === 'cpu' ? 'CPU' : 'GPU') : null]
                    .filter(Boolean)
                    .join(' · ')}
                </span>
              </div>
            </div>
            <div className="process">
              <div>
                <strong>{t(row.phase)}</strong>
                <span>
                  {t('elapsed')} {elapsed(view.now - row.started)}
                  {pct !== null && <b> {pct}%</b>}
                </span>
              </div>
              <progress max="100" value={pct ?? undefined} aria-label={t(row.phase)} />
              <ol>
                {steps.map((step) => {
                  const current = step === row.phase
                  const done = Object.hasOwn(row.spent, step) && !current
                  return (
                    <li key={step} aria-current={current ? 'step' : undefined} className={done ? 'done' : ''}>
                      <i>{done && <Check />}</i>
                      {t(step)}
                    </li>
                  )
                })}
              </ol>
            </div>
          </article>
        )
      })}
    </section>
  )
}
type Props = { view: View; t: T; lang: string; all?: () => void }
export function History({ view, t, lang, all }: Props) {
  const [selected, pick] = useState<Task>()
  const [filters, set] = useState({ q: '', state: '', node: '', days: '0' })
  const [page, index] = useState(0)
  function filter(key: keyof typeof filters, value: string) {
    set({ ...filters, [key]: value })
    index(0)
  }
  const rows = all
    ? view.history.slice(0, 4)
    : filterHistory(view.history, filters.q, filters.state, filters.node, Number(filters.days), view.now)
  const pages = Math.max(1, Math.ceil(rows.length / 12)),
    at = Math.min(pages - 1, page)
  const distinct = (key: 'node' | 'state') =>
    Array.from(new Set([...view.history.map((r) => r[key]), filters[key]].filter(Boolean)))
  return (
    <section className="panel history">
      {all ? (
        <header className="spread">
          <h2>{t('recent')}</h2>
          <button className="link" onClick={all}>
            {t('all')} <ChevronRight />
          </button>
        </header>
      ) : (
        <div className="filters">
          <label className="search">
            <Search />
            <input
              type="search"
              placeholder={t('search')}
              aria-label={t('search')}
              value={filters.q}
              onChange={(e) => filter('q', e.target.value)}
            />
          </label>
          <select
            aria-label={t('result')}
            value={filters.state}
            onChange={(e) => filter('state', e.target.value)}
          >
            <option value="">{t('states')}</option>
            {distinct('state').map((s) => (
              <option value={s} key={s}>
                {t(s)}
              </option>
            ))}
          </select>
          <select aria-label={t('node')} value={filters.node} onChange={(e) => filter('node', e.target.value)}>
            <option value="">{t('nodes')}</option>
            {distinct('node').map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
          <select aria-label={t('ended')} value={filters.days} onChange={(e) => filter('days', e.target.value)}>
            {['anytime', 'day', 'week', 'month'].map((d, i) => (
              <option key={d} value={[0, 1, 7, 30][i]}>
                {t(d)}
              </option>
            ))}
          </select>
        </div>
      )}
      {rows.length ? (
        <div className="tableWrap">
          <table>
            <thead>
              <tr>
                {['task', 'node', 'result', 'elapsed', 'saved', 'ended'].map((k) => (
                  <th key={k}>{t(k)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.slice(at * 12, (at + 1) * 12).map((r) => (
                <tr key={r.key}>
                  <td>
                    <button className="record" onClick={() => pick(r)} aria-label={t('detail') + ' ' + r.id}>
                      <code>{r.id.slice(0, 8)}</code>
                      <small>{t(r.kind)}</small>
                    </button>
                  </td>
                  <td>{r.node}</td>
                  <td>
                    <TaskStatus row={r} t={t} />
                  </td>
                  <td>{elapsed((r.ended ?? view.now) - r.started)}</td>
                  <td>
                    <Savings row={r} t={t} />
                  </td>
                  <td>{stamp(r.ended ?? 0, lang)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <div className="empty">
          <Inbox />
          {t(view.history.length ? 'nomatch' : 'none')}
        </div>
      )}
      {!all && pages > 1 && (
        <footer>
          <button disabled={!at} aria-label={t('previous')} onClick={() => index(at - 1)}>
            <ChevronLeft />
          </button>
          {at + 1} / {pages}
          <button disabled={at + 1 >= pages} aria-label={t('next')} onClick={() => index(at + 1)}>
            <ChevronRight />
          </button>
        </footer>
      )}
      {selected && (
        <Dialog title={t(selected.kind)} t={t} close={() => pick(undefined)}>
          <dl>
            <dt>{t('id')}</dt>
            <dd>
              <Copy value={selected.id} t={t} />
            </dd>
            <dt>{t('node')}</dt>
            <dd>{selected.node}</dd>
            <dt>{t('result')}</dt>
            <dd>
              <TaskStatus row={selected} t={t} />
            </dd>
            {selected.reason && (
              <>
                <dt>{t('reason')}</dt>
                <dd>{t(selected.reason)}</dd>
              </>
            )}
            <dt>{t('started')}</dt>
            <dd>{stamp(selected.started, lang)}</dd>
            <dt>{t('input')}</dt>
            <dd>{bytes(selected.source)}</dd>
            {!!selected.output && (
              <>
                <dt>{t('output')}</dt>
                <dd>{bytes(selected.output)}</dd>
              </>
            )}
            {selected.readback && (
              <>
                <dt>{t('saved')}</dt>
                <dd>
                  <Savings row={selected} t={t} />
                </dd>
              </>
            )}
            {selected.profile && (
              <>
                <dt>{t('profile')}</dt>
                <dd>{selected.profile.name}</dd>
                <dt>{t('revision')}</dt>
                <dd>
                  <Copy t={t} value={selected.profile.revision} />
                </dd>
              </>
            )}
            {selected.execution.encode_backend && (
              <>
                <dt>{t('backend')}</dt>
                <dd>
                  {[
                    selected.execution.encode_backend,
                    selected.execution.encode_backend_version,
                    selected.execution.encode_preset,
                    selected.execution.gpu_cq != null ? 'CQ ' + selected.execution.gpu_cq : null,
                  ]
                    .filter(Boolean)
                    .join(' · ')}
                </dd>
              </>
            )}
            {selected.execution.encode_fallback && (
              <>
                <dt>{t('fallback')}</dt>
                <dd>{t(selected.execution.encode_fallback)}</dd>
              </>
            )}
          </dl>
          <h3>{t('elapsedBreakdown')}</h3>
          <dl>
            {Object.entries(selected.spent).map(([k, ms]) => (
              <div className="pair" key={k}>
                <dt>{t(k)}</dt>
                <dd>{ms < 1000 ? ms + ' ms' : elapsed(ms)}</dd>
              </div>
            ))}
          </dl>
          {(selected.readback || selected.state === 'needs_review' || selected.state === 'submitted') && (
            <p className="hint">{t('manual')}</p>
          )}
        </Dialog>
      )}
    </section>
  )
}
