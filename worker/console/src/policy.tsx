import { installing, installText, type Installation, updateNotes, type Update } from './updates'
import { useEffect, useState, type ReactNode } from 'react'
import { SlidersHorizontal, Cpu, HardDrive, Wrench, Download, ShieldCheck } from 'lucide-react'
import { Modal } from '../../../web/src/components'
import { call, bytes } from './model'
import { words, type T } from './text'
import { Card, HintTip, PolicyFields } from './policy-fields'
import {
  tabs,
  tabFor,
  diagnostic,
  clearTierOverrides,
  cpuLimit,
  loadTierOverrides,
  saveTierOverrides,
  selectedTier,
  validatePolicyForm,
  type Section,
  type Checks,
  type TierKey,
  type TierValues,
  type Values,
  type Policy,
} from './policy-model'
const icons = { connection: SlidersHorizontal, performance: Cpu, storage: HardDrive }
const probes = ['server', 'disk', 'tools', 'encoders', 'gpu'] as const
interface Props {
  lang: string
  policy?: Policy
  section: Section
  selectSection: (section: Section) => void
  loading: boolean
  t: T
  online: boolean
  token: string
  expire: () => void
  refresh: () => void
  children: ReactNode
  footer?: ReactNode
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
  lang,
  policy,
  section,
  selectSection,
  loading,
  t,
  token,
  online,
  children,
  footer,
  refresh,
  expire,
}: Props) {
  const tab = tabFor(section)
  const [draft, setDraft] = useState<{ revision: number; values: Values }>()
  const [saved, setSaved] = useState<Policy>()
  const [notice, notify] = useState('')
  const [error, fail] = useState('')
  const [busy, working] = useState('')
  const [dialog, setDialog] = useState<
    { action: 'maintenance' } | { action: 'reset' | 'clear'; revision: number }
  >()
  const [stats, setStats] = useState<{ total: Totals; revision: number; cleared: boolean }>()
  const [report, setReport] = useState<Report>()
  const [update, setUpdate] = useState<Update>()
  const [installation, setInstallation] = useState<Installation>()
  const maintenance = dialog?.action === 'maintenance'
  useEffect(() => {
    if (!maintenance || !token || !online) return
    let alive = true
    let timer: ReturnType<typeof setTimeout>
    async function poll() {
      try {
        const status = await call<Installation>('updates/install', token, 'POST', { action: 'status' })
        if (alive) setInstallation(status)
      } catch (err) {
        if (alive && (err as Error).message === 'session_expired') expire()
      }
      if (alive) timer = setTimeout(poll, 1300)
    }
    void poll()
    return () => {
      alive = false
      clearTimeout(timer)
    }
  }, [maintenance, token, online, expire])
  const [tierOverrides, setTierOverrides] = useState<Partial<Record<TierKey, TierValues>>>(() =>
    loadTierOverrides(),
  )
  const [activeTierOverride, setActiveTierOverride] = useState<TierKey | null>(null)
  if (!policy) {
    if (tab !== 'connection' && loading) return <p role="status">{t('loading')}</p>
    return (
      <div className="policy-general-layout">
        <div className="policy-general-cards">{children}</div>
        {footer}
      </div>
    )
  }
  // A late overview must not revert a saved form. A conflicting revision never
  // overwrites an unsaved draft, even during the periodic background refresh.
  const p = saved && saved.revision > policy.revision ? saved : policy
  const currentReport = report?.revision === p.revision ? report : undefined
  const v = draft?.values ?? p.values
  const stale = !!draft && draft.revision !== p.revision
  const disabled = !online || !!busy
  const validation = validatePolicyForm(p, v, stale, t)
  const problem = validation.code
  const limit = cpuLimit(v.cpuSet, p.maxThreads)
  function edit(patch: Partial<Values>) {
    if (patch.cacheHours === 0) {
      patch.autoClean = false
      patch.reuse = false
    }
    setDraft({ revision: draft?.revision ?? p.revision, values: { ...v, ...patch } })
    notify('')
    fail('')
  }
  function handleEditTierField(patch: Partial<Values>) {
    const nextThreads = patch.threads ?? v.threads
    const nextEncode = patch.encodeThreads ?? v.encodeThreads
    const nextLoad = patch.maxLoad ?? v.maxLoad
    if (!Number.isFinite(nextThreads) || !Number.isFinite(nextEncode) || !Number.isFinite(nextLoad)) return
    const target = activeTierOverride ?? selectedTier(v, limit, tierOverrides)
    const nextOverrides: Partial<Record<TierKey, TierValues>> = {
      ...tierOverrides,
      [target]: { threads: nextThreads, encodeThreads: nextEncode, maxLoad: nextLoad },
    }
    setTierOverrides(nextOverrides)
    saveTierOverrides(nextOverrides)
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
      if (key === 'save' || key === 'cache') setDialog(undefined)
    }
  }
  function save(resetRevision?: number) {
    const reset = resetRevision !== undefined
    const payload = reset ? { reset: true, revision: resetRevision } : draft
    void execute('save', async () => {
      const updated = await call<Policy>('settings', token, 'POST', payload)
      if (reset) {
        clearTierOverrides()
        setTierOverrides({})
        setActiveTierOverride(null)
      }
      setSaved(updated)
      setDraft(undefined)
      setStats(undefined)
      setReport(undefined)
      notify(reset ? 'policyResetDone' : 'policySaved')
      refresh()
    })
  }
  function cache(clearRevision?: number) {
    const clear = clearRevision !== undefined
    const revision = clearRevision ?? p.revision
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
    function remember(ok: boolean, details?: string[]) {
      setReport((prev) => {
        const base = prev?.revision === p.revision ? prev : undefined
        return {
          revision: p.revision,
          results: { ...base?.results, [probe]: ok },
          details: { ...base?.details, [probe]: details?.join(' · ') || '' },
        }
      })
    }
    void execute(probe, async () => {
      try {
        const r = await call<{ ok: boolean; details?: string[] }>('settings/checks', token, 'POST', { probe })
        remember(r.ok, r.details)
      } catch (e) {
        remember(false)
        throw e
      }
    })
  }
  async function checkAll() {
    if (disabled || p.pending) return
    const targets = probes.filter((k) => k !== 'gpu')
    const results: Checks = { ...currentReport?.results }
    const details: Partial<Record<keyof Checks, string>> = { ...currentReport?.details }
    let lastErr = ''
    fail('')
    notify('')
    try {
      for (const probe of targets) {
        working(probe)
        try {
          const r = await call<{ ok: boolean; details?: string[] }>('settings/checks', token, 'POST', {
            probe,
          })
          results[probe] = r.ok
          details[probe] = r.details?.join(' · ') || ''
          setReport({ revision: p.revision, results: { ...results }, details: { ...details } })
        } catch (err) {
          const code = (err as Error).message
          if (code === 'session_expired') {
            expire()
            return
          }
          results[probe] = false
          details[probe] = ''
          setReport({ revision: p.revision, results: { ...results }, details: { ...details } })
          lastErr = Object.hasOwn(words, code) ? code : err instanceof TypeError ? 'offline' : 'worker_error'
          if (code === 'policy_changed') {
            refresh()
            break
          }
        }
      }
    } finally {
      working('')
      if (lastErr) fail(lastErr)
    }
  }
  function closeConfirmation() {
    setDialog(dialog?.action === 'reset' ? { action: 'maintenance' } : undefined)
  }
  const statusText = error
    ? t(error)
    : problem
      ? validation.summary
      : draft
        ? t('policyDraft')
        : p.pending
          ? t('policyPending')
          : notice
            ? t(notice)
            : t('policyCurrent')
  const currentStats = stats && stats.revision === p.revision ? stats : undefined
  const hasCleanable = Boolean(currentStats && !currentStats.cleared && currentStats.total.files > 0)
  const form = (
    <form
      id="policy-form"
      className="policy-form"
      onInvalidCapture={(e) => {
        const group = (e.target as HTMLElement).closest('details')
        if (group) group.open = true
      }}
      onSubmit={(e) => {
        e.preventDefault()
        if (draft && !problem && !disabled) save()
      }}
    >
      <fieldset className="policy-controls" disabled={disabled || p.damaged || stale}>
        <PolicyFields
          key={tab}
          {...{ p, v, edit, t, section, tierOverrides, activeTierOverride }}
          errors={validation.errors}
          onSelectTier={setActiveTierOverride}
          onEditTierField={handleEditTierField}
        />
      </fieldset>
    </form>
  )
  return (
    <>
      <div className="policy-navigation">
        <nav className="settings-tabs" aria-label={t('settingsTitle')}>
          {tabs.map((k) => {
            const Icon = icons[k]
            return (
              <button
                type="button"
                key={k}
                className={'settings-tab' + (k === tab ? ' active' : '')}
                aria-pressed={tab === k}
                onClick={() => {
                  selectSection(k)
                  fail('')
                  notify('')
                }}
              >
                <Icon size={16} aria-hidden="true" />
                {t('tab_' + k)}
              </button>
            )
          })}
        </nav>
        <button
          className="button policy-maintain"
          type="button"
          aria-haspopup="dialog"
          disabled={!!busy}
          onClick={() => {
            fail('')
            setDialog({ action: 'maintenance' })
          }}
        >
          <Wrench size={15} aria-hidden="true" />
          {t('maintenance')}
        </button>
      </div>
      {p.reason && !problem && (
        <div className="settings-banner settings-banner-warning" role="status">
          {t(p.reason)}
        </div>
      )}
      {tab === 'connection' ? (
        <div className="policy-general-layout">
          <div className="policy-general-top">
            <div className="policy-col policy-general-left">{children}</div>
            {form}
          </div>
          {footer}
        </div>
      ) : (
        form
      )}
      {tab === 'storage' && (
        <Card className="policy-inline-card" title={t('cleanTitle')} hint={t('cleanHint')}>
          <div className="policy-clean-info">
            {currentStats && (
              <span role="status" className="settings-card-desc">
                {currentStats.cleared
                  ? t('cleaned', {
                      count: currentStats.total.files,
                      size: bytes(currentStats.total.bytes),
                    })
                  : currentStats.total.files > 0
                    ? t('cleanable', {
                        count: currentStats.total.files,
                        size: bytes(currentStats.total.bytes),
                      })
                    : t('cleanableEmpty')}
              </span>
            )}
          </div>
          {hasCleanable ? (
            <button
              type="button"
              className="button policy-danger-btn"
              disabled={disabled || p.pending || !!draft || p.damaged}
              onClick={() => setDialog({ action: 'clear', revision: p.revision })}
            >
              {t('clearCache')}
            </button>
          ) : (
            <button
              type="button"
              className="button"
              disabled={disabled || p.pending || !!draft || p.damaged}
              onClick={() => cache()}
            >
              {t('inspectCache')}
            </button>
          )}
        </Card>
      )}
      {dialog?.action === 'maintenance' && (
        <MaintenanceDialog
          {...{ p, t, busy, disabled, stale, check, checkAll, error }}
          lang={lang}
          update={update}
          dirty={!!draft}
          installation={installation}
          install={(action) =>
            void execute('install', async () => {
              setInstallation(
                await call<Installation>('updates/install', token, 'POST', {
                  action,
                  ticket: update?.ticket,
                }),
              )
            })
          }
          checkUpdate={() =>
            void execute('update', async () => {
              setUpdate(undefined)
              setUpdate(await call<Update>('updates/check', token, 'POST'))
            })
          }
          report={currentReport}
          onClose={() => setDialog(undefined)}
          onReset={() => setDialog({ action: 'reset', revision: p.revision })}
        />
      )}
      <div
        className={
          'settings-save-bar' + (error || problem ? ' is-problem' : draft || p.pending ? ' is-dirty' : '')
        }
      >
        <div className="settings-save-info" role="status">
          <div className="settings-save-info-row">
            <strong className={error || problem ? 'policy-problem' : ''}>{statusText}</strong>
            <HintTip text={t('policyApply')} align="start" />
          </div>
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
            type="submit"
            className="primary"
            form="policy-form"
            disabled={disabled || !draft || !!problem}
          >
            {t(busy === 'save' ? 'loading' : 'policySave')}
          </button>
        </div>
      </div>
      {dialog && dialog.action !== 'maintenance' && (
        <Modal
          title={t(dialog.action === 'reset' ? 'policyReset' : 'clearCache')}
          busy={!!busy}
          t={t}
          onClose={closeConfirmation}
        >
          <p>{t(dialog.action === 'reset' ? 'resetConfirm' : 'clearConfirm')}</p>
          <div className="modal-actions">
            <button type="button" className="button" disabled={!!busy} onClick={closeConfirmation}>
              {t('close')}
            </button>
            <button
              type="button"
              className="primary"
              disabled={
                disabled ||
                p.revision !== dialog.revision ||
                (dialog.action === 'clear' && (p.pending || p.damaged))
              }
              onClick={() => (dialog.action === 'reset' ? save(dialog.revision) : cache(dialog.revision))}
            >
              {t(dialog.action === 'reset' ? 'policyReset' : 'clearCache')}
            </button>
          </div>
        </Modal>
      )}
    </>
  )
}

type Report = {
  revision: number
  results: Checks
  details: Partial<Record<keyof Checks, string>>
}
interface MaintenanceProps {
  installation?: Installation
  install?: (action: string) => void
  dirty?: boolean
  update?: Update
  lang?: string
  checkUpdate?: () => void
  p: Policy
  t: T
  busy: string
  disabled: boolean
  stale: boolean
  error: string
  report?: Report
  check: (probe: keyof Checks) => void
  checkAll?: () => void
  onReset: () => void
  onClose: () => void
}

export function MaintenanceDialog({
  update,
  installation,
  install,
  dirty,
  lang = 'zh-CN',
  checkUpdate,
  p,
  t,
  busy,
  disabled,
  stale,
  error,
  report,
  check,
  checkAll,
  onReset,
  onClose,
}: MaintenanceProps) {
  const { results = {}, details = {} } = report ?? {}
  return (
    <Modal title={t('maintenance')} busy={!!busy} t={t} onClose={onClose}>
      <div className="settings-stack policy-maintenance">
        {error && (
          <div role="alert" className="settings-banner settings-banner-warning">
            {t(error)}
          </div>
        )}
        {p.pending && (
          <p role="status" className="settings-card-desc">
            {t('policyPending')}
          </p>
        )}
        <Card
          tipDown
          title={t('probeTitle')}
          hint={t('probeHint')}
          action={
            <button type="button" className="primary" disabled={disabled || p.pending} onClick={checkAll}>
              <ShieldCheck size={15} aria-hidden="true" />
              {t(probes.some((k) => k === busy) ? 'loading' : 'runAllProbes')}
            </button>
          }
        >
          <div className="settings-toggle-list">
            {probes.map((k) => {
              const running = busy === k
              const result = results[k]
              const off = k === 'gpu'
              return (
                <div className="settings-toggle-row" key={k}>
                  <div className="settings-toggle-text">
                    <strong>{t('probe_' + k)}</strong>
                    {!running && !off && details[k] && <span>{details[k]}</span>}
                  </div>
                  {off ? (
                    <span className="muted">{t(p.values.gpu ? 'gpuGrantRequired' : 'gpuOff')}</span>
                  ) : running || result !== undefined ? (
                    <span
                      role="status"
                      className={
                        'status ' +
                        (running ? 'status-running' : result ? 'status-completed' : 'status-failed')
                      }
                    >
                      {t(running ? 'loading' : result ? 'probePassed' : 'probeFailed')}
                    </span>
                  ) : (
                    <button
                      type="button"
                      className="button"
                      disabled={disabled || p.pending}
                      aria-label={t('runProbe') + ' ' + t('probe_' + k)}
                      onClick={() => check(k)}
                    >
                      {t('runProbe')}
                    </button>
                  )}
                </div>
              )
            })}
          </div>
          <div className="settings-hero-input-row">
            <button
              className="button"
              type="button"
              disabled={disabled || !checkUpdate || installing(installation)}
              onClick={checkUpdate}
            >
              {t(busy === 'update' ? 'loading' : 'updateCheck')}
            </button>
            <button className="button" type="button" disabled={!!busy} onClick={() => download(p, results)}>
              <Download size={15} aria-hidden="true" />
              {t('exportChecks')}
            </button>
            <HintTip text={t('reportHint')} />
          </div>
          {installation && installation.phase !== 'idle' && (
            <div className="settings-stack" role="status">
              <strong>{t(installText(installation), { n: installation.percent })}</strong>
              {installing(installation) && installation.phase !== 'switching' && (
                <button
                  type="button"
                  className="button"
                  disabled={disabled || installation.phase === 'cancelling'}
                  onClick={() => install?.('cancel')}
                >
                  {t('installCancel')}
                </button>
              )}
            </div>
          )}
          {update && (
            <div className="settings-stack update-summary" role="status">
              <span className="muted">
                {t(update.channel === 'internal' ? 'updateInternal' : 'updateOfficial')} ·{' '}
                {t('updateCurrent', { version: update.current, build: update.currentBuild })}
              </span>
              {update.status === 'latest' ? (
                <strong>{t('updateLatest')}</strong>
              ) : update.status === 'incompatible' ? (
                <strong>{t('updateMin', { version: update.minimumVersion })}</strong>
              ) : (
                <>
                  <strong>
                    {t('updateAvailable', { version: update.version, build: update.build })} ·{' '}
                    {bytes(update.sizeBytes)}
                  </strong>
                  <p>{updateNotes(update, lang)}</p>
                  {update.auto && install && !installing(installation) ? (
                    <>
                      {dirty && <span>{t('installDirty')}</span>}
                      <button
                        type="button"
                        className="button primary"
                        disabled={disabled || dirty}
                        onClick={() => install('start')}
                      >
                        {t(installation?.busy ? 'installLater' : 'installNow')}
                      </button>
                      <button type="button" className="button" onClick={onClose}>
                        {t('installDismiss')}
                      </button>
                    </>
                  ) : (
                    !installing(installation) && <span>{t('updateLinux')}</span>
                  )}
                  <code>
                    {update.file} · SHA-256 {update.sha256}
                  </code>
                </>
              )}
            </div>
          )}
        </Card>
        <Card tipDown title={t('policyReset')} hint={t('resetHint')}>
          <div>
            <button
              type="button"
              className="button"
              aria-haspopup="dialog"
              disabled={disabled || stale}
              onClick={onReset}
            >
              {t('policyReset')}
            </button>
          </div>
        </Card>
      </div>
    </Modal>
  )
}
