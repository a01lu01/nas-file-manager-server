import { Activity, AlertTriangle, ChevronRight, Link2, ListTodo } from 'lucide-react'
import { bytes, meterTone, stamp, type View } from './model'
import { counters, displayPercent, nodeList, nodeState, pickNode } from './node-metrics'
import { OpenNAS, Refresh, type Controls } from './shell'
import { PairingCard } from './pairing'
import { History, matchesGroup, Running } from './tasks'

const recentLimit = 4

type DashboardProps = Controls & {
  view: View
  lang: string
  online: boolean
  token: string
  expire: () => void
  openHistory: () => void
  openHost: () => void
  openSettings: () => void
}

function connStatusKey(view: View, online: boolean): { key: string; tone: string } {
  if (!online) return { key: 'noConnection', tone: 'status-failed' }
  if (view.paired === false) return { key: 'unpaired', tone: 'status-needs_verification' }
  const intake = view.intake
  if (!intake) return { key: 'online', tone: 'status-completed' }
  switch (intake.state) {
    case 'ready':
      return { key: 'nodeReady', tone: 'status-completed' }
    case 'paused':
      return { key: 'nodePaused', tone: 'status-needs_verification' }
    case 'expired':
      return { key: 'nodeExpired', tone: 'status-failed' }
    case 'disabled':
      return { key: 'node_disabled', tone: 'status-failed' }
    case 'legacy':
      return { key: 'nodeLegacy', tone: 'status-completed' }
    default:
      return { key: 'nodeWaiting', tone: 'status-needs_verification' }
  }
}

function MeterBar({
  label,
  value,
  detail,
}: {
  label: string
  value: number | null
  detail?: string
}) {
  const tone = meterTone(value)
  const width = value === null ? 0 : Math.min(100, Math.max(0, value))
  return (
    <div className={'dash-meter-row' + (tone ? ' ' + tone : '')}>
      <div className="dash-meter-head">
        <span className="dash-meter-label">{label}</span>
        <span className="dash-meter-value">{displayPercent(value)}</span>
      </div>
      <svg
        className="dash-meter-track"
        viewBox="0 0 100 6"
        preserveAspectRatio="none"
        role={value === null ? 'img' : 'meter'}
        aria-label={detail ? label + ' · ' + detail : label}
        aria-valuemin={value === null ? undefined : 0}
        aria-valuemax={value === null ? undefined : 100}
        aria-valuenow={value ?? undefined}
        aria-valuetext={value === null ? undefined : displayPercent(value)}
      >
        {width > 0 && <rect className="dash-meter-fill" x="0" y="0" width={width} height="6" />}
      </svg>
    </div>
  )
}

export function Dashboard(props: DashboardProps) {
  const { view, lang, t, online, token, expire, refresh, loading, openHistory, openHost, openSettings } =
    props
  const nodes = nodeList(view)
  const localNode = pickNode(nodes, 'local')
  const hostState = nodeState(localNode, online, view.now)
  const hostLive = hostState === 'availableNode'
  const metrics = counters(localNode)
  const conn = connStatusKey(view, online)
  const serverText = (view.serverURL || view.home || '').replace(/\/+$/, '')
  const gpuName = localNode.system.adapters?.[0]?.name
  const records = [...view.running, ...view.history.slice(0, recentLimit)]
  const activeCount = records.filter((r) => matchesGroup(r, 'active')).length
  const attentionCount = records.filter((r) => matchesGroup(r, 'attention')).length
  const doneCount = records.filter((r) => matchesGroup(r, 'completed')).length
  const intakeMode = view.intake?.mode
  const intakeLabel = intakeMode
    ? t(intakeMode === 'paused' ? 'intakePaused' : intakeMode === 'manual' ? 'intakeManual' : 'intakeAuto')
    : null

  return (
    <section className="tasks-page" aria-label={t('dashboard')}>
      <div className="tasks-hero">
        <div className="tasks-hero-intro">
          <div className="tasks-hero-heading">
            <Link2 size={18} aria-hidden="true" />
            <h2>{t('dashConn')}</h2>
            <span className={'status ' + conn.tone}>{t(conn.key)}</span>
            <span className="dash-hero-host">· {view.node}</span>
          </div>
          <div className="dash-hero-conn">
            <code className="dash-hero-url">{serverText || '—'}</code>
          </div>
          <p className="dash-hero-meta">
            {[
              view.pairingSource === 'console'
                ? t('pairSourceConsole')
                : view.pairingSource === 'env'
                  ? t('pairSourceEnv')
                  : '',
              view.intake?.interval ? t('beatPeriod', { seconds: String(view.intake.interval) }) : '',
              t('lastReport') + ' ' + stamp(view.intake?.lastReport || view.lastNAS || 0, lang),
            ]
              .filter(Boolean)
              .join(' · ')}
          </p>
        </div>
        <div className="tasks-hero-right dash-hero-actions">
          <button type="button" className="button" onClick={openSettings}>
            {t('dashManageConn')}
            <ChevronRight size={14} aria-hidden="true" />
          </button>
          <Refresh t={t} loading={loading} refresh={refresh} />
          <OpenNAS home={view.home} t={t} />
        </div>
      </div>

      {(view.intake?.rejected ?? 0) > 0 && (
        <div className="dash-alert-bar" role="status">
          <div className="dash-alert-content">
            <AlertTriangle size={16} aria-hidden="true" />
            <span>{t('unsupportedProfiles', { count: String(view.intake!.rejected) })}</span>
          </div>
          <button type="button" className="button" onClick={openHost}>
            {t('dashViewHost')}
            <ChevronRight size={14} aria-hidden="true" />
          </button>
        </div>
      )}

      {view.paired === false && (
        <PairingCard view={view} t={t} token={token} online={online} refresh={refresh} expire={expire} />
      )}

      <div className="dash-status-grid" aria-label={t('dashboardOverview')}>
        <section className="dash-card">
          <div className="dash-card-head">
            <div className="dash-card-title">
              <Activity size={16} aria-hidden="true" />
              <h3>{t('dashHardware')}</h3>
            </div>
            <span
              className={
                'status ' + (hostLive ? 'status-completed' : 'status-needs_verification')
              }
            >
              {t(hostState)}
            </span>
          </div>
          <div className="dash-card-body">
            <MeterBar
              label="CPU"
              value={hostLive ? metrics.cpu : null}
              detail={hostLive ? t('wholeHost') : t(hostState)}
            />
            <MeterBar
              label={t('ram')}
              value={hostLive ? metrics.ram : null}
              detail={
                hostLive && localNode.system.ram > 0
                  ? bytes(localNode.system.ram - localNode.system.available) +
                    ' / ' +
                    bytes(localNode.system.ram)
                  : undefined
              }
            />
            <MeterBar label="GPU" value={hostLive ? metrics.gpu : null} detail={gpuName} />
            <MeterBar
              label={t('workspace')}
              value={hostLive ? metrics.workspace : null}
              detail={hostLive ? bytes(localNode.used) + ' / ' + bytes(localNode.quota) : undefined}
            />
          </div>
          <div className="dash-card-foot">
            <button type="button" className="button" onClick={openHost}>
              {t('dashViewHost')}
              <ChevronRight size={14} aria-hidden="true" />
            </button>
          </div>
        </section>

        <section className="dash-card">
          <div className="dash-card-head">
            <div className="dash-card-title">
              <ListTodo size={16} aria-hidden="true" />
              <h3>{t('dashTasks')}</h3>
            </div>
            {intakeLabel && (
              <span
                className={
                  'status ' +
                  (intakeMode === 'paused'
                    ? 'status-needs_verification'
                    : intakeMode === 'manual'
                      ? 'status-running'
                      : 'status-completed')
                }
              >
                {intakeLabel}
              </span>
            )}
          </div>
          <div className="dash-card-body">
            <div className="dash-slot-line">
              <span className="dash-kv-label">{t('usedSlots')}</span>
              <strong className="dash-slot-num">
                {view.running.length} / {view.capacity}
              </strong>
            </div>
            <div className="dash-stat-row">
              <div className="dash-stat-box is-running">
                <span>{t('running')}</span>
                <strong>{activeCount}</strong>
              </div>
              <div className="dash-stat-box is-attention">
                <span>{t('attention')}</span>
                <strong>{attentionCount}</strong>
              </div>
              <div className="dash-stat-box is-done">
                <span>{t('completed')}</span>
                <strong>{doneCount}</strong>
              </div>
            </div>
          </div>
          <div className="dash-card-foot">
            <button type="button" className="button" onClick={openSettings}>
              {t('openNode')}
              <ChevronRight size={14} aria-hidden="true" />
            </button>
          </div>
        </section>
      </div>

      <Running t={t} view={view} home={view.home} openNode={openSettings} />
      <History view={view} t={t} lang={lang} all={openHistory} />
    </section>
  )
}
