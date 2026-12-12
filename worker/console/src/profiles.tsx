import { useState, type FormEvent } from 'react'
import { Plus, SlidersHorizontal } from 'lucide-react'
import { call, canSave, latest, speeds, type Library, type Preset, type Settings } from './model'
import { Copy, Dialog } from './tasks'
import type { T } from './text'

interface Props {
  t: T
  lib: Library
  token: string
  refresh: () => void
  expire: () => void
}
interface Draft {
  name: string
  base: string
  settings: Settings
}
const fields = ['crf', 'threads', 'max_short_edge', 'max_fps', 'keyframe_interval_seconds'] as const

export function Profiles({ t, lib, token, refresh, expire }: Props) {
  const [draft, edit] = useState<Draft>()
  const [pending, busy] = useState(false)
  const [error, fail] = useState('')
  const [last, saved] = useState('')
  const issue = lib.broken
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
  return (
    <>
      <div className="tools">
        <span>
          {lib.items.length} / {lib.limit} {t('revisions')}
        </span>
        <button className="primary" disabled={!!issue} onClick={() => open()}>
          <Plus />
          {t('new')}
        </button>
      </div>
      {issue && <p role="alert">{t(issue)}</p>}
      {last && (
        <p className="hint" role="status">
          {t('savedProfile')}
        </p>
      )}
      <section className="panel">
        {!lib.items.length && (
          <div className="empty">
            <SlidersHorizontal />
            {t('noProfiles')}
          </div>
        )}
        {lib.items
          .map((item, i) => ({ item, i }))
          .reverse()
          .map(({ item: p, i }) => {
            const current = p.revision === latest(lib.items, p.name)?.revision,
              s = p.settings
            return (
              <article className="preset" key={p.name + p.revision}>
                <div>
                  <h3>
                    {p.name} {current && <small className="accent">{t('currentRev')}</small>}
                  </h3>
                  <p>
                    {s.encoder} · CRF {s.crf} · {s.preset} · {t('threads')} {s.threads}
                  </p>
                  <p className="subtle">
                    {t('max_short_edge')} {s.max_short_edge || t('unlimited')} · FPS{' '}
                    {s.max_fps || t('unlimited')} · {t('keyframe_interval_seconds')}{' '}
                    {s.keyframe_interval_seconds || t('default')}
                  </p>
                  <div className="revision">
                    {t(i < lib.baseCount ? 'base' : 'web')} · {t('revision')} <Copy t={t} value={p.revision} />
                  </div>
                </div>
                <div className="actions">
                  <button disabled={!!issue} onClick={() => open(p, true)}>
                    {t('duplicate')}
                  </button>
                  {current && (
                    <button disabled={!!issue} onClick={() => open(p)}>
                      {t('edit')}
                    </button>
                  )}
                </div>
              </article>
            )
          })}
      </section>
      <p className="subtle">{t('profileHint')}</p>
      {draft && (
        <Dialog title={t(draft.base ? 'revise' : 'new')} t={t} busy={pending} close={() => edit(undefined)}>
          <form className="edit" onSubmit={submit}>
            <label>
              {t('name')}
              <input
                required
                value={draft.name}
                disabled={!!draft.base || pending}
                maxLength={36}
                placeholder="course-avc"
                onChange={(e) => edit({ ...draft, name: e.target.value })}
              />
              <small>{t('names')}</small>
            </label>
            <div className="formGrid">
              <label>
                {t('encoder')}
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
              <label>
                {t('speed')}
                <select
                  value={draft.settings.preset}
                  disabled={pending}
                  onChange={(e) => change('preset', e.target.value)}
                >
                  {speeds.map((e) => (
                    <option key={e}>{e}</option>
                  ))}
                </select>
              </label>
              {fields.map((field, i) => (
                <label key={field}>
                  {t(field)}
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
                </label>
              ))}
            </div>
            <small>{t('caps')}</small>
            <p className="hint">{t('profileHint')}</p>
            {error && <p role="alert">{t(error)}</p>}
            <footer>
              <button type="button" disabled={pending} onClick={() => edit(undefined)}>
                {t('close')}
              </button>
              <button className="primary" disabled={pending || !canSave(draft.name, draft.settings, lib)}>
                {t(draft.base ? 'revise' : 'save')}
              </button>
            </footer>
          </form>
        </Dialog>
      )}
    </>
  )
}
