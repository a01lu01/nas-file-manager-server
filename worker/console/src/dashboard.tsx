import { Activity, AlertTriangle, ChevronRight, ListTodo } from 'lucide-react'
import { bytes, meterTone, type View } from './model'
import { counters, displayPercent, nodeList, nodeState, pickNode } from './node-metrics'
import { type Controls } from './shell'
import { PairingCard } from './pairing'
import { History, matchesGroup, Running } from './tasks'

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
    <div className={'dash-meter-row dash-meter-inline' + (tone ? ' ' + tone : '')}>
      <span className="dash-meter-label">{label}</span>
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
      <span className="dash-meter-value">{displayPercent(value)}</span>
    </div>
  )
}

export function Dashboard(props: DashboardProps) {
  const { view, lang, t, online, token, expire, refresh, openHistory, openHost, openSettings } = props
  const nodes = nodeList(view)
  const localNode = pickNode(nodes, 'local')
  const hostState = nodeState(localNode, online, view.now)
  const hostLive = hostState === 'availableNode'
  const metrics = counters(localNode)
  const gpuName = localNode.system.adapters?.[0]?.name
  const allRecords = [...view.running, ...view.history]
  const summary = view.summary
  const activeCount = summary
    ? summary.running
    : allRecords.filter((r) => matchesGroup(r, 'active')).length
  const attentionCount = summary
    ? summary.attention
    : allRecords.filter((r) => matchesGroup(r, 'attention')).length
  const doneCount = summary
    ? summary.completed
    : allRecords.filter((r) => matchesGroup(r, 'completed')).length
  const intakeMode = view.intake?.mode
  const intakeLabel = intakeMode
    ? t(intakeMode === 'paused' ? 'intakePaused' : intakeMode === 'manual' ? 'intakeManual' : 'intakeAuto')
    : null

  return (
    <section className="tasks-page" aria-label={t('dashboard')}>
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
        <button type="button" className="dash-card dash-card-btn" onClick={openHost}>
          <div className="dash-card-head">
            <div className="dash-card-title">
              <Activity size={16} aria-hidden="true" />
              <span className="dash-card-heading">{t('dashHardware')}</span>
            </div>
            <div className="dash-card-head-right">
              <span
                className={
                  'status ' + (hostLive ? 'status-completed' : 'status-needs_verification')
                }
              >
                {t(hostState)}
              </span>
              <ChevronRight size={15} className="dash-card-chevron" aria-hidden="true" />
            </div>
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
        </button>

        <button type="button" className="dash-card dash-card-btn" onClick={openSettings}>
          <div className="dash-card-head">
            <div className="dash-card-title">
              <ListTodo size={16} aria-hidden="true" />
              <span className="dash-card-heading">{t('dashTasks')}</span>
            </div>
            <div className="dash-card-head-right">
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
              <ChevronRight size={15} className="dash-card-chevron" aria-hidden="true" />
            </div>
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
        </button>
      </div>

      <Running t={t} view={view} openNode={openSettings} />
      <History view={view} t={t} lang={lang} all={openHistory} />
    </section>
  )
}
