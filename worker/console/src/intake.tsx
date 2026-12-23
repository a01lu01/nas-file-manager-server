import { useEffect, useRef, useState } from 'react'
import { Radio } from 'lucide-react'
import { ErrorMessage } from '../../../web/src/components'
import { call, stamp, type Intake, type IntakeMode } from './model'
import type { T } from './text'

const modes: Record<IntakeMode, string> = {
  auto: 'intakeAuto',
  manual: 'intakeManual',
  paused: 'intakePaused',
}
const states: Record<Intake['state'], string> = {
  ready: 'nodeReady',
  waiting: 'nodeWaiting',
  disabled: 'node_disabled',
  paused: 'nodePaused',
  expired: 'nodeExpired',
  legacy: 'nodeLegacy',
}
const protocols: Record<Intake['protocol'], string> = {
  legacy: 'nodeLegacy',
  observe: 'observeMode',
  managed: 'managedMode',
}

export function IntakePanel({
  value,
  t,
  lang,
  token,
  online,
  refresh,
  expire,
}: {
  value: Intake
  t: T
  lang: string
  token: string
  online: boolean
  refresh: () => void
  expire: () => void
}) {
  const pending = useRef<AbortController | null>(null)
  const [busy, setBusy] = useState(false)
  const [message, error] = useState('')
  const [saved, update] = useState<Intake>()
  const current = saved && saved.revision > value.revision ? saved : value
  useEffect(() => () => pending.current?.abort(), [])
  async function choose(mode: IntakeMode) {
    if (pending.current || !online || mode === current.mode) return
    const request = new AbortController()
    pending.current = request
    setBusy(true)
    error('')
    try {
      const next = await call<Intake>(
        'intake',
        token,
        'POST',
        { mode, revision: current.revision },
        request.signal,
      )
      if (!request.signal.aborted) update(next)
    } catch (e) {
      if (request.signal.aborted) return
      const code = (e as Error).message
      if (code === 'session_expired') {
        expire()
        return
      }
      error(['intake_changed', 'intake_storage', 'intake_invalid'].includes(code) ? code : 'intakeUnknown')
    } finally {
      if (!request.signal.aborted) {
        setBusy(false)
        pending.current = null
        refresh()
      }
    }
  }
  return (
    <section className="settings-card">
      <div className="settings-card-header">
        <div className="settings-card-title">
          <Radio size={18} aria-hidden="true" />
          <div>
            <h3>{t('localIntake')}</h3>
            <p className="settings-card-desc">
              {t(
                current.mode === 'paused'
                  ? 'pausedHint'
                  : current.mode === 'manual'
                    ? 'manualHint'
                    : 'automaticHint',
              )}
            </p>
          </div>
        </div>
        <div
          className="intake-segment"
          role="radiogroup"
          aria-label={t('intakeMode')}
          aria-busy={busy}
        >
          {(Object.entries(modes) as [IntakeMode, string][]).map(([key, label]) => {
            const active = current.mode === key
            const tone = active && key === 'paused' ? ' is-paused' : active ? ' is-active' : ''
            return (
              <button
                key={key}
                type="button"
                role="radio"
                aria-checked={active}
                disabled={!online || busy}
                className={'intake-segment-btn' + tone}
                onClick={() => void choose(key)}
              >
                {t(label)}
              </button>
            )
          })}
        </div>
      </div>
      <div className="settings-card-body">
        <div className="settings-info-strip">
          <span className="settings-info-label">{t('dispatchMode')}</span>
          <span className="settings-info-value">{t(protocols[value.protocol])}</span>
          {value.protocol !== 'legacy' && (
            <>
              <span className="settings-info-label">{t('nodeStatus')}</span>
              <span className="settings-info-value">{t(online ? states[value.state] : 'noConnection')}</span>
              <span className="settings-info-label">{t('lastReport')}</span>
              <span className="settings-info-value">{stamp(value.lastReport || 0, lang)}</span>
              {!!value.interval && (
                <span className="settings-info-value">
                  {t('beatPeriod', { seconds: String(value.interval) })}
                </span>
              )}
            </>
          )}
        </div>
        {online && value.reason && <ErrorMessage code={value.reason} t={t} />}
        {value.rejected > 0 && (
          <div role="status" className="settings-card-desc">
            {t('unsupportedProfiles', { count: String(value.rejected) })}
          </div>
        )}
        {message && <ErrorMessage code={message} t={t} />}
      </div>
    </section>
  )
}
