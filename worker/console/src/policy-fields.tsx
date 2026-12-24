import type { ReactNode } from 'react'
import { ChevronDown } from 'lucide-react'
import type { T } from './text'
import { bytes } from './model'
import {
  tabFor,
  kinds,
  updateKinds,
  GiB,
  MiB,
  tiers,
  selectedTier,
  cpuLimit,
  preset,
  type Section,
  type Hours,
  type Values,
  type Policy,
} from './policy-model'

// A stable callback ref targets the shortcut only when the card mounts,
// without scrolling back to it on each background refresh or field edit.
function revealCard(card: HTMLElement | null) {
  if (!card) return
  card.focus({ preventScroll: true })
  card.scrollIntoView({ block: 'start' })
}

export function Card({
  title,
  hint,
  children,
  target,
}: {
  title: string
  hint?: string
  children: ReactNode
  target?: boolean
}) {
  return (
    <section
      className="settings-card"
      ref={target ? revealCard : undefined}
      tabIndex={target ? -1 : undefined}
      aria-label={target ? title : undefined}
    >
      <div className="settings-card-header">
        <div className="settings-card-title">
          <div>
            <h3>{title}</h3>
            {hint && <p className="settings-card-desc">{hint}</p>}
          </div>
        </div>
      </div>
      <div className="settings-card-body">{children}</div>
    </section>
  )
}

function Advanced({ title, expanded, children }: { title: string; expanded: boolean; children: ReactNode }) {
  return (
    <details className="settings-accordion policy-advanced" open={expanded}>
      <summary className="settings-accordion-trigger">
        <span className="settings-accordion-title">
          <ChevronDown size={16} aria-hidden="true" />
          {title}
        </span>
      </summary>
      <div className="settings-accordion-panel">{children}</div>
    </details>
  )
}

function Toggle({
  label,
  hint,
  value,
  disabled,
  change,
}: {
  label: string
  hint?: string
  value: boolean
  disabled?: boolean
  change: (on: boolean) => void
}) {
  return (
    <label className="settings-toggle-row">
      <span className="settings-toggle-text">
        <strong>{label}</strong>
        {hint && <span>{hint}</span>}
      </span>
      <span className="settings-switch">
        <input
          type="checkbox"
          disabled={disabled}
          checked={value}
          onChange={(e) => change(e.target.checked)}
        />
        <span className="settings-switch-track" />
      </span>
    </label>
  )
}
function Schedule({
  t,
  label,
  value,
  change,
}: {
  t: T
  label: string
  value: Hours | null
  change: (v: Hours | null) => void
}) {
  return (
    <div className="settings-stack">
      <Toggle
        label={label}
        value={!!value}
        hint={t('windowHint')}
        change={(on) => change(on ? { start: '22:00', end: '08:00', timezone: 'Asia/Shanghai' } : null)}
      />
      {value && (
        <div className="policy-grid">
          {(['start', 'end'] as const).map((k) => (
            <label key={k} className="settings-field">
              <span>{t('window_' + k)}</span>
              <input
                required
                type="time"
                value={value[k]}
                onChange={(e) => change({ ...value, [k]: e.target.value })}
              />
            </label>
          ))}
          <label className="settings-field">
            <span>{t('timezone')}</span>
            <input
              required
              value={value.timezone ?? 'Asia/Shanghai'}
              maxLength={80}
              onChange={(e) => change({ ...value, timezone: e.target.value })}
            />
          </label>
        </div>
      )}
    </div>
  )
}

type NumberKey = { [K in keyof Values]: Values[K] extends number ? K : never }[keyof Values]
type EditProps = { t: T; v: Values; p: Policy; edit: (patch: Partial<Values>) => void; section: Section }
export function PolicyFields({ t, v, p, edit, section }: EditProps) {
  const tab = tabFor(section)
  const limit = cpuLimit(v.cpuSet, p.maxThreads)
  const number = (
    key: NumberKey,
    label: string,
    min: number,
    max: number,
    unit = '',
    factor = 1,
    step: number | 'any' = 1,
    hint = '',
  ) => (
    <label className="settings-field">
      <span>
        {t(label)}
        {unit && ' · ' + unit}
      </span>
      <input
        type="number"
        min={min}
        max={max}
        required
        step={step}
        value={Number.isFinite(v[key]) ? v[key] / factor : ''}
        onChange={(e) => {
          const raw = e.target.valueAsNumber
          edit({ [key]: factor > 1 ? Math.round(raw * factor) : raw })
        }}
      />
      {hint && <small className="settings-card-desc">{hint}</small>}
    </label>
  )
  if (tab === 'connection')
    return (
      <Card title={t('policyTasks')} hint={t('tasksHint')}>
        <div className="settings-grid-two">
          <label className="settings-field">
            <span>{t('alias')}</span>
            <input value={v.name} maxLength={120} required onChange={(e) => edit({ name: e.target.value })} />
          </label>
          <label className="settings-field">
            <span>{t('slots')}</span>
            <select
              disabled={!p.shared}
              value={v.slots}
              onChange={(e) => edit({ slots: Number(e.target.value) })}
            >
              <option value="1">1</option>
              {p.shared && <option value="2">2</option>}
            </select>
            {!p.shared && <small className="settings-card-desc">{t('noShared')}</small>}
          </label>
        </div>
        <div className="settings-grid-two">
          {kinds.map((k) => {
            const unsupported = k === 'heif' && !p.heif
            const hint = unsupported
              ? 'noTool'
              : p.grant === null
                ? 'grantUnknown'
                : p.grant.includes(k)
                  ? 'granted'
                  : 'noGrant'
            return (
              <Toggle
                key={k}
                label={t(k)}
                disabled={unsupported}
                value={!unsupported && v.jobs.includes(k)}
                hint={t(hint)}
                change={(on) => edit({ jobs: updateKinds(v.jobs, k, on) })}
              />
            )
          })}
        </div>
        {!p.filter && <p className="settings-card-desc">{t('filterHint')}</p>}
        <Schedule t={t} label={t('workHours')} value={v.hours} change={(hours) => edit({ hours })} />
      </Card>
    )
  if (tab === 'performance') {
    const activeTier = selectedTier(v, limit)
    return (
      <>
        <Card
          target={section === 'compute'}
          title={t('policyThreads')}
          hint={t('threadHint', { count: limit })}
        >
          <div className="settings-hero-input-row" role="group" aria-label={t('tier')}>
            {[...tiers, 'custom' as const].map((k) => (
              <button
                key={k}
                type="button"
                aria-pressed={activeTier === k}
                className={activeTier === k ? 'primary' : 'button'}
                disabled={k === 'custom'}
                onClick={() => k !== 'custom' && edit(preset(k, limit))}
              >
                {t('tier_' + k)}
              </button>
            ))}
          </div>
          <div className="settings-grid-two">
            {number('threads', 'decoder', 1, limit)}
            {number('encodeThreads', 'threadCap', 0, limit, '', 1, 1, t('followPreset'))}
            {number('maxLoad', 'loadCap', 0, 100, '%', 1, 1, t('loadHint'))}
            {number('memory', 'memoryReserve', 0, 1024, 'GiB', GiB, 'any')}
          </div>
          <Advanced title={t('cpuAdvanced')} expanded={section === 'compute'}>
            <div className="settings-grid-two">
              {number('timeout', 'decodeTimeout', 30, 86400, 's')}
              {p.shared ? (
                <label className="settings-field">
                  <span>NUMA</span>
                  <select value={v.numa} onChange={(e) => edit({ numa: e.target.value })}>
                    <option value="auto">{t('policyAuto')}</option>
                    <option value="0">NUMA 0</option>
                    <option value="1">NUMA 1</option>
                  </select>
                </label>
              ) : (
                <label className="settings-field">
                  <span>{t('processCpu')}</span>
                  <input
                    maxLength={256}
                    placeholder={p.cpuList}
                    disabled={!p.affinity}
                    value={v.cpuSet}
                    onChange={(e) => edit({ cpuSet: e.target.value })}
                  />
                  <small className="settings-card-desc">{t('cpuHint', { set: p.cpuList })}</small>
                </label>
              )}
            </div>
            <div>
              <strong>{t('encoder')}</strong>
              <p className="settings-card-desc">{t('codecHint')}</p>
            </div>
            <div className="settings-grid-two">
              {(['x264', 'x265'] as const).map((k) => (
                <Toggle
                  key={k}
                  label={k === 'x264' ? 'H.264 · libx264' : 'H.265 · libx265'}
                  disabled={!p.encoders.includes('lib' + k)}
                  value={p.encoders.includes('lib' + k) && v[k]}
                  hint={t(p.encoders.includes('lib' + k) ? 'enabled' : 'noTool')}
                  change={(on) => edit({ [k]: on })}
                />
              ))}
            </div>
          </Advanced>
        </Card>
        <Card title={t('gpuPolicy')} hint={t('gpuHint')} target={section === 'acceleration'}>
          <Toggle
            label={t('gpuPrefer')}
            value={v.gpu}
            disabled={!p.acceleration || !v.coordinate}
            hint={t(!p.acceleration ? 'noGPU' : !v.coordinate ? 'enableCoordination' : 'preferHint')}
            change={(gpu) => edit({ gpu })}
          />
          <fieldset disabled={!v.gpu} className="policy-controls">
            <div className="settings-grid-two">
              <label className="settings-field">
                <span>{t('whichGPU')}</span>
                <select value={v.device} onChange={(e) => edit({ device: Number(e.target.value) })}>
                  <option value="-1">{t('gpuAuto')}</option>
                  {v.device >= 0 && !p.hardware.some((g) => g.index === v.device) && (
                    <option value={v.device}>
                      GPU {v.device} · {t('unconfirmed')}
                    </option>
                  )}
                  {p.hardware.map((g) => (
                    <option value={g.index} key={g.index}>
                      GPU {g.index} · {g.name}
                    </option>
                  ))}
                </select>
              </label>
              {number('cq', 'gpuQuality', 1, 51, 'CQ', 1, 'any')}
            </div>
          </fieldset>
          <Advanced title={t('gpuAdvanced')} expanded={section === 'acceleration'}>
            <fieldset disabled={!v.gpu} className="policy-controls">
              <div className="settings-grid-two">
                <label className="settings-field">
                  <span>{t('speed')}</span>
                  <select value={v.preset} onChange={(e) => edit({ preset: e.target.value })}>
                    {[1, 2, 3, 4, 5, 6, 7].map((n) => (
                      <option key={n} value={'p' + n}>
                        P{n}
                      </option>
                    ))}
                  </select>
                </label>
                {number('gpuFree', 'minVRAM', 0, 8192, 'MiB')}
                {number('gpuHold', 'holdLimit', 1, 900, 's', 1, 1, t('holdHint'))}
                {number('gpuWait', 'busyWait', 0, 300, 's', 1, 1, t('busyHint'))}
              </div>
              <Schedule
                t={t}
                label={t('gpuHours')}
                value={v.gpuHours}
                change={(gpuHours) => edit({ gpuHours })}
              />
            </fieldset>
          </Advanced>
        </Card>
        <Card title={t('scheduling')}>
          <Toggle
            label={t('coordinate')}
            value={v.coordinate}
            disabled={!p.coordinator}
            hint={!p.coordinator ? t('noCoordinator') : t('coordinateHint')}
            change={(on) => edit({ coordinate: on, gpu: on && v.gpu })}
          />
        </Card>
      </>
    )
  }
  return (
    <>
      <Card title={t('diskPolicy')} hint={t('diskHint')}>
        <div className="settings-grid-two">
          <label className="settings-field">
            <span>{t('diskAlias')}</span>
            <select
              value={v.disk}
              disabled={p.disks.length < 2}
              onChange={(e) => edit({ disk: e.target.value })}
            >
              {p.disks.map((d) => (
                <option value={d} key={d}>
                  {d === 'default' ? t('originalDisk') : d}
                </option>
              ))}
            </select>
          </label>
          {number('quota', 'quota', 1 / GiB, 4096, 'GiB', GiB, 'any')}
          {number('reserve', 'reserve', 1, 2 ** 22, 'GiB', GiB, 'any')}
          {number('cacheHours', 'retention', 0, 8760, 'h', 1, 1, t('retentionHint'))}
        </div>
        <div className="settings-grid-two">
          <Toggle
            disabled={!v.cacheHours}
            label={t('reusable')}
            value={v.reuse}
            change={(reuse) => edit({ reuse })}
          />
          <Toggle
            disabled={!v.cacheHours}
            label={t('autoClean')}
            value={v.autoClean}
            change={(autoClean) => edit({ autoClean })}
          />
        </div>
      </Card>
      <Card target={section === 'transfer'} title={t('policyTraffic')} hint={t('transferHint')}>
        <div className="settings-grid-two">
          {number('rate', 'transferRate', 1, 256, 'MiB/s', MiB, 'any')}
          {number('range', 'blockSize', 256, 8192, 'KiB', 1024, 'any')}
          {number('galleryWait', 'pollTime', 0, 10, 's', 1, 1, t('pollHint'))}
          <div className="settings-hero-input-row">
            <button type="button" className="button" onClick={() => edit({ galleryWait: 8 })}>
              {t('quickGallery')}
            </button>
            <button
              type="button"
              className="text-button"
              onClick={() =>
                edit({ rate: p.defaults.rate, range: p.defaults.range, galleryWait: p.defaults.galleryWait })
              }
            >
              {t('trafficDefault', { rate: bytes(p.defaults.rate) })}
            </button>
          </div>
        </div>
      </Card>
    </>
  )
}
