import { useEffect, useRef, useState } from 'react'
import { Radio } from 'lucide-react'
import { ErrorMessage } from '../../../web/src/components'
import { call, stamp, type Intake, type IntakeMode } from './model'
import { HintTip } from './policy-fields'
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
            <h3>
              {t('localIntake')}
              <HintTip
                align="start"
                text={t(
                  current.mode === 'paused'
                    ? 'pausedHint'
                    : current.mode === 'manual'
                      ? 'manualHint'
                      : 'automaticHint',
                )}
              />
            </h3>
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
        <dl className="intake-meta-grid">
          <div className="intake-meta-item">
            <dt className="intake-meta-label">{t('dispatchMode')}</dt>
            <dd className="intake-meta-value">{t(protocols[value.protocol])}</dd>
          </div>
          {value.protocol !== 'legacy' && (
            <>
              <div className="intake-meta-item">
                <dt className="intake-meta-label">{t('nodeStatus')}</dt>
                <dd className="intake-meta-value">{t(online ? states[value.state] : 'noConnection')}</dd>
              </div>
              <div className="intake-meta-item">
                <dt className="intake-meta-label">{t('lastReport')}</dt>
                <dd className="intake-meta-value">{stamp(value.lastReport || 0, lang)}</dd>
              </div>
              {!!value.interval && (
                <div className="intake-meta-item">
                  <dt className="intake-meta-label">{t('reportInterval')}</dt>
                  <dd className="intake-meta-value">
                    {t('beatPeriod', { seconds: String(value.interval) })}
                  </dd>
                </div>
              )}
            </>
          )}
        </dl>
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
