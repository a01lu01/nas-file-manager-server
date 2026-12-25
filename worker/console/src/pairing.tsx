import { useState, type FormEvent } from 'react'
import { Check, KeyRound, Link2, LockKeyhole, ShieldCheck } from 'lucide-react'
import { ErrorMessage, Modal } from '../../../web/src/components'
import { call, parsePairingUri, type View } from './model'
import { HintTip } from './policy-fields'
import { OpenNAS } from './shell'
import type { T } from './text'

interface PairingResult {
  paired: boolean
  pairingSource: 'console'
  serverURL: string
  instanceID?: string
  rotated: boolean
}

interface PairingProps {
  view: Pick<View, 'paired' | 'pairingSource' | 'serverURL' | 'home'>
  t: T
  token: string
  online: boolean
  refresh: () => void
  expire: () => void
}

function PairingForm({
  t,
  token,
  online,
  rotating,
  defaultServerURL,
  onDone,
  expire,
}: {
  t: T
  token: string
  online: boolean
  rotating: boolean
  defaultServerURL?: string
  onDone: (res: PairingResult) => void
  expire: () => void
}) {
  const [code, setCode] = useState('')
  const [serverURL, setServerURL] = useState(defaultServerURL || '')
  const [apiKey, setApiKey] = useState('')
  const [instanceID, setInstanceID] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const trimmedCode = code.trim()
  const preview = trimmedCode ? parsePairingUri(trimmedCode) : null
  const manualReady = serverURL.trim().startsWith('https://') && apiKey.trim().length >= 32
  const canSubmit = !busy && online && (preview ? preview.ok : manualReady)

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (!canSubmit) return
    setBusy(true)
    setError('')
    try {
      const payload = trimmedCode
        ? { pairingCode: trimmedCode }
        : {
            serverURL: serverURL.trim(),
            apiKey: apiKey.trim(),
            ...(instanceID.trim() ? { instanceID: instanceID.trim() } : {}),
          }
      const res = await call<PairingResult>('pair', token, 'POST', payload)
      setCode('')
      setApiKey('')
      onDone(res)
    } catch (err) {
      const codeName = (err as Error).message
      if (codeName === 'session_expired') {
        expire()
        return
      }
      setError(codeName || 'offline')
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="pair-form" onSubmit={submit}>
      <label className="settings-field">
        <span className="pair-label">{t('pairCodeLabel')}</span>
        <textarea
          className="pair-code-input"
          rows={3}
          value={code}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          disabled={busy || !online}
          placeholder="nfm-worker://pair?v=1&data=..."
          onChange={(e) => {
            setCode(e.target.value)
            if (error) setError('')
          }}
        />
      </label>

      {preview && preview.ok && (
        <div className="pair-preview" role="status">
          <div className="pair-preview-head">
            <ShieldCheck size={15} aria-hidden="true" />
            <strong>{t('pairPreviewTitle')}</strong>
            <span className="task-chip is-ok">{t('pairKeyIncluded')}</span>
          </div>
          <dl className="pair-preview-grid">
            <div>
              <dt>{t('pairServerURL')}</dt>
              <dd>
                <code>{preview.preview.url}</code>
              </dd>
            </div>
            {preview.preview.label && (
              <div>
                <dt>{t('pairNodeLabel')}</dt>
                <dd>{preview.preview.label}</dd>
              </div>
            )}
            {preview.preview.instanceId && (
              <div>
                <dt>{t('pairInstanceID')}</dt>
                <dd>
                  <code>{preview.preview.instanceId.slice(0, 12)}</code>
                </dd>
              </div>
            )}
          </dl>
        </div>
      )}

      {preview && !preview.ok && <ErrorMessage code={preview.code} t={t} />}

      <details className="pair-manual">
        <summary>{t('pairManualToggle')}</summary>
        <div className="pair-manual-fields">
          <label className="settings-field">
            <span>{t('pairServerURL')}</span>
            <input
              type="url"
              value={serverURL}
              disabled={busy || !online || !!trimmedCode}
              autoComplete="off"
              spellCheck={false}
              placeholder="https://nas.example:5301/nfm-dev"
              onChange={(e) => setServerURL(e.target.value)}
            />
          </label>
          <label className="settings-field">
            <span>{t('pairApiKey')}</span>
            <input
              type="password"
              value={apiKey}
              disabled={busy || !online || !!trimmedCode}
              autoComplete="new-password"
              spellCheck={false}
              onChange={(e) => setApiKey(e.target.value)}
            />
          </label>
          <label className="settings-field">
            <span>{t('pairInstanceOptional')}</span>
            <input
              type="text"
              value={instanceID}
              disabled={busy || !online || !!trimmedCode}
              autoComplete="off"
              spellCheck={false}
              placeholder="32-hex"
              onChange={(e) => setInstanceID(e.target.value)}
            />
          </label>
        </div>
      </details>

      {error && <ErrorMessage code={error} t={t} />}

      <div className="pair-actions">
        <button className="primary" type="submit" disabled={!canSubmit}>
          {rotating ? <KeyRound size={15} aria-hidden="true" /> : <Link2 size={15} aria-hidden="true" />}
          {t(busy ? 'pairSubmitting' : rotating ? 'pairRotateSubmit' : 'pairSubmit')}
        </button>
      </div>
    </form>
  )
}

export function PairingCard({ view, t, token, online, refresh, expire }: PairingProps) {
  const [modalOpen, setModalOpen] = useState(false)
  const [notice, setNotice] = useState('')

  const unpaired = view.paired === false
  const source = view.pairingSource
  if (!unpaired && source !== 'console' && source !== 'env') return null

  const serverDisplay = view.serverURL || view.home.replace(/\/+$/, '')

  if (unpaired) {
    return (
      <section className="settings-card pair-card is-unpaired" aria-label={t('pairTitle')}>
        <div className="settings-card-header">
          <div className="settings-card-title">
            <Link2 size={18} aria-hidden="true" />
            <div>
              <h3>
                {t('pairTitle')}
                <HintTip text={t('pairDesc')} align="start" />
              </h3>
            </div>
          </div>
          <span className="status status-needs_verification">{t('unpaired')}</span>
        </div>
        <div className="settings-card-body">
          <p className="pair-note">{t('pairDefaultPausedNote')}</p>
          <PairingForm
            t={t}
            token={token}
            online={online}
            rotating={false}
            onDone={() => {
              setNotice('pairSuccessPaused')
              refresh()
            }}
            expire={expire}
          />
        </div>
      </section>
    )
  }

  return (
    <section className="settings-card pair-card" aria-label={t('pairConnTitle')}>
      <div className="settings-card-header">
        <div className="settings-card-title">
          <LockKeyhole size={18} aria-hidden="true" />
          <div>
            <h3>{t('pairConnTitle')}</h3>
          </div>
        </div>
        <div className="pair-header-actions">
          <span className={'task-chip ' + (source === 'console' ? 'is-ok' : '')}>
            {t(source === 'console' ? 'pairSourceConsole' : 'pairSourceEnv')}
          </span>
        </div>
      </div>
      <div className="settings-card-body pair-bound-body">
        <div className="pair-endpoint">
          <span className="intake-meta-label">{t('pairServerURL')}</span>
          <code className="pair-endpoint-url">{serverDisplay}</code>
        </div>
        {source === 'env' && <p className="settings-card-desc">{t('pairEnvReadonly')}</p>}
        {notice && (
          <div className="pair-success" role="status">
            <Check size={15} aria-hidden="true" />
            <span>{t(notice)}</span>
          </div>
        )}
        <div className="pair-bound-actions">
          {source === 'console' && (
            <button
              type="button"
              className="button"
              disabled={!online}
              onClick={() => {
                setNotice('')
                setModalOpen(true)
              }}
            >
              <KeyRound size={14} aria-hidden="true" />
              {t('pairRotateBtn')}
            </button>
          )}
          {view.home && <OpenNAS home={view.home} t={t} />}
        </div>
      </div>
      {modalOpen && (
        <Modal title={t('pairRotateTitle')} t={t} onClose={() => setModalOpen(false)}>
          <p className="pair-modal-desc">{t('pairRotateDesc')}</p>
          <PairingForm
            t={t}
            token={token}
            online={online}
            rotating={true}
            defaultServerURL={serverDisplay}
            onDone={(res) => {
              setModalOpen(false)
              setNotice(res.rotated ? 'pairRotateDone' : 'pairSuccessPaused')
              refresh()
            }}
            expire={expire}
          />
          <div className="modal-actions">
            <button type="button" className="button" onClick={() => setModalOpen(false)}>
              {t('close')}
            </button>
          </div>
        </Modal>
      )}
    </section>
  )
}
