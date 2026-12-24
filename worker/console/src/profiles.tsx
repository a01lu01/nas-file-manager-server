import { useState, type FormEvent } from 'react'
import { CheckCircle2, Plus, Settings2, SlidersHorizontal } from 'lucide-react'
import {
  call,
  canSave,
  latest,
  PRESET_TEMPLATES,
  speeds,
  type Library,
  type Preset,
  type Settings,
} from './model'
import { Copy } from './tasks'
import { OpenNAS, Refresh } from './shell'
import { Empty, ErrorMessage, Modal } from '../../../web/src/components'
import type { T } from './text'

interface Props {
  t: T
  lib: Library
  token: string
  home?: string
  loading: boolean
  refresh: () => void
  expire: () => void
  embedded?: boolean
}
interface Draft {
  name: string
  base: string
  settings: Settings
}
const fields = ['crf', 'threads', 'max_short_edge', 'max_fps', 'keyframe_interval_seconds'] as const

export function Profiles({ t, lib, token, home = '', refresh, loading, expire, embedded = false }: Props) {
  const [draft, edit] = useState<Draft>()
  const [activeTpl, setActiveTpl] = useState('')
  const [pending, busy] = useState(false)
  const [error, fail] = useState('')
  const [last, saved] = useState('')
  const issue = lib.remote
    ? ''
    : lib.broken
      ? 'profile_storage'
      : !lib.encoders.length
        ? 'encoder_unavailable'
        : lib.items.length >= lib.limit
          ? 'profile_limit'
          : ''
  function open(p?: Preset, copy = false) {
    const settings = p?.settings ?? {
      encoder: lib.encoders[0],
      preset: 'fast',
      crf: 27,
      threads: Math.min(18, lib.maxThreads),
      max_short_edge: 1080,
      max_fps: 30,
      keyframe_interval_seconds: 2,
    }
    edit({ name: copy ? '' : (p?.name ?? ''), base: copy ? '' : (p?.revision ?? ''), settings })
    setActiveTpl('')
    fail('')
    saved('')
  }
  function change(key: keyof Settings, value: string | number) {
    if (draft) edit({ ...draft, settings: { ...draft.settings, [key]: value } })
  }
  async function submit(e: FormEvent) {
    e.preventDefault()
    if (pending || !draft || !canSave(draft.name, draft.settings, lib)) return
    busy(true)
    fail('')
    try {
      const result = await call<Preset>('profiles', token, 'POST', draft)
      saved(result.revision)
      edit(undefined)
      refresh()
    } catch (err) {
      if ((err as Error).message === 'session_expired') expire()
      else fail(/^(profile_|encoder_)/.test((err as Error).message) ? (err as Error).message : 'offline')
    } finally {
      busy(false)
    }
  }
  const max = [51, lib.maxThreads, 8192, 240, 60]
  const summaryFields = fields.slice(lib.remote ? 2 : 1)
  const content = (
    <>
      {embedded ? (
        <section className="settings-card">
          <div className="settings-card-header">
            <div className="settings-card-title">
              <SlidersHorizontal size={18} aria-hidden="true" />
              <div>
                <h3>
                  {t('metric')}{' '}
                  <span className="settings-count-pill">
                    {lib.items.length} / {lib.limit}
                  </span>
                </h3>
                <p className="settings-card-desc">{t('profileHint')}</p>
              </div>
            </div>
            {!lib.remote && (
              <button className="primary" disabled={!!issue} onClick={() => open()}>
                <Plus size={16} />
                {t('new')}
              </button>
            )}
          </div>
        </section>
      ) : (
        <section className="settings-hero">
          <div className="settings-hero-intro">
            <div className="settings-hero-heading">
              <SlidersHorizontal size={18} />
              <h2>{t('metric')}</h2>
            </div>
            <p className="settings-hero-desc">{t(lib.remote ? 'managedHint' : 'profileHint')}</p>
            <div className="settings-hero-active">
              <span>{t('revisions')}</span>
              <code>
                {lib.items.length} / {lib.limit}
              </code>
            </div>
          </div>
          <div className="settings-hero-input-row">
            <Refresh t={t} loading={loading} refresh={refresh} />
            {lib.remote && home && <OpenNAS home={home} t={t} />}
            {!lib.remote && (
              <button className="primary" disabled={!!issue} onClick={() => open()}>
                <Plus size={16} />
                {t('new')}
              </button>
            )}
          </div>
        </section>
      )}
      {issue && <ErrorMessage code={issue} t={t} />}
      {last && (
        <div className="settings-banner settings-banner-success" role="status">
          <CheckCircle2 size={17} />
          {t('savedProfile')}
        </div>
      )}
      {!lib.items.length && (
        <section className="settings-card">
          <Empty>{t('noProfiles')}</Empty>
        </section>
      )}
      {lib.items
        .map((item, i) => ({ item, i }))
        .reverse()
        .map(({ item: p, i }) => {
          const current = p.revision === latest(lib.items, p.name)?.revision
          const s = p.settings
          return (
            <section key={p.name + p.revision} className="settings-card">
              <div className="settings-card-header">
                <div className="settings-card-title">
                  <Settings2 size={18} />
                  <div>
                    <h3>
                      {p.name}
                      {!lib.remote && current && (
                        <span className="settings-count-pill">{t('currentRev')}</span>
                      )}
                    </h3>
                    <p className="settings-card-desc">
                      {lib.remote ? 'NFM Server' : t(i < lib.baseCount ? 'base' : 'web')} · {s.encoder} · CRF{' '}
                      {s.crf} · {s.preset}
                    </p>
                  </div>
                </div>
                {!lib.remote && (
                  <div className="settings-hero-input-row">
                    <button className="button" disabled={!!issue} onClick={() => open(p, true)}>
                      {t('duplicate')}
                    </button>
                    {current && (
                      <button className="button" disabled={!!issue} onClick={() => open(p)}>
                        {t('edit')}
                      </button>
                    )}
                  </div>
                )}
              </div>
              <div className="settings-card-body profile-compact-body">
                <div className="settings-grid-two">
                  {summaryFields.map((key) => (
                    <div className="settings-info-strip" key={key}>
                      <span className="settings-info-label">{t(key)}</span>
                      <span className="settings-info-value">
                        {s[key] || t(key === 'keyframe_interval_seconds' ? 'default' : 'unlimited')}
                      </span>
                    </div>
                  ))}
                </div>
                <div className="profile-rev-row">
                  <span className="settings-info-label">{t('shortRev')}</span>
                  <Copy t={t} value={p.revision} />
                </div>
              </div>
            </section>
          )
        })}
      {draft && (
        <Modal title={t(draft.base ? 'revise' : 'new')} t={t} busy={pending} onClose={() => edit(undefined)}>
          <form onSubmit={submit}>
            <div className="settings-stack">
              {!draft.base && (
                <div className="settings-field">
                  <span>{t('quickTemplates')}</span>
                  <div className="console-tpl-grid">
                    {PRESET_TEMPLATES.map((tpl) => (
                      <button
                        key={tpl.id}
                        type="button"
                        className={'console-tpl-card' + (activeTpl === tpl.id ? ' is-active' : '')}
                        onClick={() => {
                          setActiveTpl(tpl.id)
                          edit({
                            ...draft,
                            name: tpl.name,
                            settings: {
                              ...draft.settings,
                              encoder: lib.encoders.includes(tpl.encoder)
                                ? tpl.encoder
                                : draft.settings.encoder,
                              preset: tpl.preset,
                              crf: tpl.crf,
                              max_short_edge: tpl.max_short_edge,
                              max_fps: tpl.max_fps,
                              keyframe_interval_seconds: tpl.keyframe_interval_seconds,
                            },
                          })
                        }}
                      >
                        <strong>{t(tpl.labelKey)}</strong>
                        <span>{t(tpl.hintKey)}</span>
                      </button>
                    ))}
                  </div>
                </div>
              )}
              <label className="settings-field">
                <span>{t('name')}</span>
                <input
                  required
                  value={draft.name}
                  disabled={!!draft.base || pending}
                  maxLength={36}
                  placeholder="course-avc"
                  onChange={(e) => edit({ ...draft, name: e.target.value })}
                />
                <small className="muted">{t('names')}</small>
              </label>
              <div className="settings-grid-two">
                <label className="settings-field">
                  <span>{t('encoder')}</span>
                  <select
                    value={draft.settings.encoder}
                    onChange={(e) => change('encoder', e.target.value)}
                    disabled={pending}
                  >
                    {!lib.encoders.includes(draft.settings.encoder) && (
                      <option disabled value={draft.settings.encoder}>
                        {draft.settings.encoder}
                      </option>
                    )}
                    {lib.encoders.map((e) => (
                      <option key={e}>{e}</option>
                    ))}
                  </select>
                </label>
                <label className="settings-field">
                  <span>{t('speed')}</span>
                  <select
                    value={draft.settings.preset}
                    disabled={pending}
                    onChange={(e) => change('preset', e.target.value)}
                  >
                    {speeds.map((e) => (
                      <option key={e}>{e}</option>
                    ))}
                  </select>
                  {['slower', 'veryslow', 'placebo'].includes(draft.settings.preset) && (
                    <small className="field-hint-warn">{t('slowPresetWarn')}</small>
                  )}
                </label>
                {fields.map((field, i) => (
                  <label className="settings-field" key={field}>
                    <span>{t(field)}</span>
                    <input
                      type="number"
                      min={i === 1 ? 1 : 0}
                      max={max[i]}
                      step={i === 2 ? 2 : 1}
                      required
                      disabled={pending}
                      value={Number.isNaN(draft.settings[field]) ? '' : (draft.settings[field] ?? 0)}
                      onChange={(e) => change(field, e.target.valueAsNumber)}
                    />
                    {i === 0 && <small className="muted">{t('crfHint')}</small>}
                    {i >= 2 && <small className="muted">{t('zeroUnlimited')}</small>}
                  </label>
                ))}
              </div>
              <small className="muted">{t('caps')}</small>
              <p className="settings-inline-hint">{t('profileHint')}</p>
              {error && <ErrorMessage t={t} code={error} />}
            </div>
            <div className="modal-actions">
              <button type="button" className="button" disabled={pending} onClick={() => edit(undefined)}>
                {t('close')}
              </button>
              <button className="primary" disabled={pending || !canSave(draft.name, draft.settings, lib)}>
                {t(draft.base ? 'revise' : 'save')}
              </button>
            </div>
          </form>
        </Modal>
      )}
    </>
  )
  return embedded ? content : <div className="settings-page">{content}</div>
}
