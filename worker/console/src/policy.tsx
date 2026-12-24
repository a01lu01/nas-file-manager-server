import { useState, type ReactNode } from 'react'
import { Cable, Cpu, MonitorCog, HardDrive, ArrowLeftRight, Wrench, Download } from 'lucide-react'
import { Modal } from '../../../web/src/components'
import { call, bytes } from './model'
import { words, type T } from './text'
import { Card, PolicyFields } from './policy-fields'
import {
  sections,
  diagnostic,
  filterNeeded,
  type Section,
  type Checks,
  type Values,
  type Policy,
} from './policy-model'
const icons = [Cable, Cpu, MonitorCog, HardDrive, ArrowLeftRight, Wrench]
const probes = ['server', 'disk', 'tools', 'encoders', 'gpu'] as const
interface Props {
  policy?: Policy
  initial?: Section
  t: T
  online: boolean
  token: string
  expire: () => void
  refresh: () => void
  children: ReactNode
}
function download(p: Policy, checks: Checks) {
  const a = document.createElement('a')
  const url = URL.createObjectURL(
    new Blob([JSON.stringify(diagnostic(p, checks), null, 2)], { type: 'application/json' }),
  )
  a.href = url
  a.download = 'nfm-worker-checks.json'
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

type Totals = { files: number; bytes: number }
export function PolicyEditor({
  policy,
  initial = 'connection',
  t,
  token,
  online,
  children,
  refresh,
  expire,
}: Props) {
  const [tab, select] = useState<Section>(initial)
  const [draft, setDraft] = useState<{ revision: number; values: Values }>()
  const [saved, setSaved] = useState<Policy>()
  const [notice, notify] = useState('')
  const [error, fail] = useState('')
  const [busy, working] = useState('')
  const [dialog, confirm] = useState<{ action: 'reset' | 'clear'; revision: number }>()
  const [stats, setStats] = useState<{ total: Totals; revision: number; cleared: boolean }>()
  const [results, setResults] = useState<Checks>({})
  const [details, setDetails] = useState<Record<string, string>>({})
  if (!policy) return <>{children}</>
  // A late overview must not revert a saved form. A conflicting revision never
  // overwrites an unsaved draft, even during the periodic background refresh.
  const p = saved && saved.revision > policy.revision ? saved : policy
  const v = draft?.values ?? p.values
  const stale = !!draft && draft.revision !== p.revision
  const disabled = !online || !!busy
  const problem = p.damaged
    ? 'policy_damaged'
    : stale
      ? 'policy_changed'
      : !p.filter && filterNeeded(v.jobs, p.heif)
        ? 'policy_filter'
        : !v.name.trim()
          ? 'policy_jobs'
          : !v.cacheHours && (v.autoClean || v.reuse)
            ? 'policy_storage'
            : [v.hours, v.gpuHours].some(
                  (h) => h && (!h.start || !h.end || h.start === h.end || h.timezone === ''),
                )
              ? 'policy_hours'
              : Object.values(v).some((n) => typeof n === 'number' && !Number.isFinite(n))
                ? 'policy_invalid'
                : ''
  function edit(patch: Partial<Values>) {
    if (patch.cacheHours === 0) {
      patch.autoClean = false
      patch.reuse = false
    }
    setDraft({ revision: draft?.revision ?? p.revision, values: { ...v, ...patch } })
    notify('')
    fail('')
  }
  async function execute(key: string, action: () => Promise<void>) {
    if (disabled) return
    working(key)
    fail('')
    notify('')
    try {
      await action()
    } catch (err) {
      const code = (err as Error).message
      if (code === 'session_expired') expire()
      else {
        fail(Object.hasOwn(words, code) ? code : err instanceof TypeError ? 'offline' : 'worker_error')
        if (code === 'policy_changed') refresh()
      }
    } finally {
      working('')
      confirm(undefined)
    }
  }
  function save(reset = false) {
    const payload = reset ? { reset: true, revision: dialog?.revision } : draft
    void execute('save', async () => {
      const updated = await call<Policy>('settings', token, 'POST', payload)
      setSaved(updated)
      setDraft(undefined)
      setStats(undefined)
      setResults({})
      setDetails({})
      notify(reset ? 'policyResetDone' : 'policySaved')
      refresh()
    })
  }
  function cache(clear: boolean) {
    const revision = clear ? dialog?.revision : p.revision
    void execute('cache', async () => {
      const total = await call<Totals>('settings/cache', token, 'POST', {
        action: clear ? 'clear' : 'inspect',
        revision,
        confirm: clear,
      })
      setStats({ total, revision: p.revision, cleared: clear })
      if (clear) refresh()
    })
  }
  function check(probe: keyof Checks) {
    void execute(probe, async () => {
      try {
        const r = await call<{ ok: boolean; details?: string[] }>('settings/checks', token, 'POST', { probe })
        setResults((prev) => ({ ...prev, [probe]: r.ok }))
        setDetails((old) => ({ ...old, [probe]: r.details?.join(' · ') || '' }))
      } catch (e) {
        setResults((prev) => ({ ...prev, [probe]: false }))
        setDetails((old) => ({ ...old, [probe]: '' }))
        throw e
      }
    })
  }
  const status =
    error || problem || (draft ? 'policyDraft' : p.pending ? 'policyPending' : notice || 'policyCurrent')
  return (
    <>
      <nav className="settings-tabs" aria-label={t('settingsTitle')}>
        {sections.map((k, i) => {
          const Icon = icons[i]
          return (
            <button
              type="button"
              key={k}
              className={'settings-tab' + (k === tab ? ' active' : '')}
              aria-current={tab === k ? 'page' : undefined}
              onClick={() => {
                select(k)
                fail('')
                notify('')
              }}
            >
              <Icon size={16} aria-hidden="true" />
              {t('section_' + k)}
            </button>
          )
        })}
      </nav>
      {p.reason && !problem && (
        <div className="settings-banner settings-banner-warning" role="status">
          {t(p.reason)}
        </div>
      )}
      {tab === 'connection' && children}
      {tab !== 'advanced' && (
        <form
          id="policy-form"
          onSubmit={(e) => {
            e.preventDefault()
            if (draft && !problem && !disabled) save()
          }}
        >
          <fieldset className="policy-controls" disabled={disabled || p.damaged || stale}>
            <PolicyFields {...{ p, v, edit, t, tab }} />
          </fieldset>
        </form>
      )}
      {tab === 'storage' && (
        <Card title={t('cleanTitle')} hint={t('cleanHint')}>
          <div className="settings-hero-input-row">
            <button
              type="button"
              className="button"
              disabled={disabled || p.pending || !!draft || p.damaged}
              onClick={() => cache(false)}
            >
              {t('inspectCache')}
            </button>
            {stats && stats.revision === p.revision && (
              <>
                <span role="status" className="settings-card-desc">
                  {t(stats.cleared ? 'cleaned' : 'cleanable', {
                    count: stats.total.files,
                    size: bytes(stats.total.bytes),
                  })}
                </span>
                {!stats.cleared && stats.total.files > 0 && (
                  <button
                    type="button"
                    className="button"
                    disabled={disabled || p.pending || !!draft || p.damaged}
                    onClick={() => confirm({ action: 'clear', revision: p.revision })}
                  >
                    {t('clearCache')}
                  </button>
                )}
              </>
            )}
          </div>
        </Card>
      )}
      {tab === 'advanced' && (
        <>
          <Card title={t('probeTitle')} hint={t('probeHint')}>
            <div className="settings-toggle-list">
              {probes.map((k) => (
                <div className="settings-toggle-row" key={k}>
                  <div className="settings-toggle-text">
                    <strong>{t('probe_' + k)}</strong>
                    <span role="status">
                      {busy === k
                        ? t('loading')
                        : results[k] !== undefined
                          ? [t(results[k] ? 'probePassed' : 'probeFailed'), details[k]]
                              .filter(Boolean)
                              .join(' · ')
                          : k === 'gpu' && !p.values.gpu
                            ? t('gpuOff')
                            : t('notChecked')}
                    </span>
                  </div>
                  <button
                    type="button"
                    className="button"
                    disabled={disabled || p.pending || (k === 'gpu' && !p.values.gpu)}
                    onClick={() => check(k)}
                  >
                    {t('runProbe')}
                  </button>
                </div>
              ))}
            </div>
            <div className="settings-hero-input-row">
              <button className="button" type="button" disabled={!!busy} onClick={() => download(p, results)}>
                <Download size={15} aria-hidden="true" />
                {t('exportChecks')}
              </button>
              <small className="settings-card-desc">{t('reportHint')}</small>
            </div>
          </Card>
          <Card title={t('policyReset')} hint={t('resetHint')}>
            <div>
              <button
                type="button"
                className="button"
                disabled={disabled || stale}
                onClick={() => confirm({ action: 'reset', revision: p.revision })}
              >
                {t('policyReset')}
              </button>
            </div>
          </Card>
        </>
      )}
      <div className="settings-save-bar">
        <div className="settings-save-info" role="status">
          <strong className={error || problem ? 'policy-problem' : ''}>{t(status)}</strong>
          <span>{t('policyApply')}</span>
        </div>
        <div className="settings-save-actions">
          {draft && (
            <button
              type="button"
              className="button"
              disabled={!!busy}
              onClick={() => {
                setDraft(undefined)
                fail('')
                notify('')
              }}
            >
              {t('policyDiscard')}
            </button>
          )}
          <button
            type={tab === 'advanced' ? 'button' : 'submit'}
            className="primary"
            form="policy-form"
            disabled={disabled || !draft || !!problem}
            onClick={tab === 'advanced' ? () => save() : undefined}
          >
            {t(busy === 'save' ? 'loading' : 'policySave')}
          </button>
        </div>
      </div>
      {dialog && (
        <Modal
          title={t(dialog.action === 'reset' ? 'policyReset' : 'clearCache')}
          busy={!!busy}
          t={t}
          onClose={() => confirm(undefined)}
        >
          <p>{t(dialog.action === 'reset' ? 'resetConfirm' : 'clearConfirm')}</p>
          <div className="modal-actions">
            <button type="button" className="button" disabled={!!busy} onClick={() => confirm(undefined)}>
              {t('close')}
            </button>
            <button
              type="button"
              className="primary"
              disabled={disabled || p.revision !== dialog.revision}
              onClick={() => (dialog.action === 'reset' ? save(true) : cache(true))}
            >
              {t(dialog.action === 'reset' ? 'policyReset' : 'clearCache')}
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}
