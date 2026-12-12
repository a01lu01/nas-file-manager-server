import { Activity, Cpu, Server } from 'lucide-react'
import { bytes, stamp, type View } from './model'
import { Refresh, OpenNAS, type Controls } from './shell'
import { Running } from './tasks'

export function Node({
  view: v,
  t,
  lang,
  refresh,
  loading,
  online,
}: Controls & { view: View; lang: string; online: boolean }) {
  const { cpu, ram, available } = v.system
  const meters = [
    ['CPU', cpu, typeof cpu === 'number' ? cpu.toFixed(1) + '%' : '—'],
    [
      t('ram'),
      ram && available ? 100 * (1 - available / ram) : null,
      ram && available ? bytes(ram - available) + ' / ' + bytes(ram) : '—',
    ],
    [
      t('quota'),
      v.used >= 0 && v.quota > 0 ? (100 * v.used) / v.quota : null,
      bytes(v.used) + ' / ' + bytes(v.quota),
    ],
  ] as const
  const capabilities = [
    [t('slots'), v.running.length + ' / ' + v.capacity],
    [t('disk'), bytes(v.free)],
    [t('reserve'), bytes(v.reserve)],
    ['FFmpeg', v.tool],
    [t('decoder'), String(v.threads)],
    [t('encoder'), v.encoders.join(' · ') || '—'],
    ['NVENC', v.gpu ? v.gpu + ' · CQ ' + v.gpuCQ : t('disabled')],
    ['HEIC / HEIF', t(v.heif ? 'enabled' : 'disabled')],
  ]
  return (
    <div className="settings-page">
      <section className="settings-hero">
        <div className="settings-hero-intro">
          <div className="settings-hero-heading">
            <Server size={18} />
            <h2>{v.node}</h2>
            {online && <span className="status status-completed">{t('online')}</span>}
          </div>
          <p className="settings-hero-desc">{t('limited')}</p>
          <div className="settings-hero-active">
            <span>{t('lastNAS')}</span>
            <code>{stamp(v.lastNAS, lang)}</code>
          </div>
        </div>
        <div className="settings-hero-input-row">
          <Refresh {...{ t, loading, refresh }} />
          <OpenNAS home={v.home} t={t} />
        </div>
      </section>
      <section className="settings-card">
        <div className="settings-card-header">
          <div className="settings-card-title">
            <Activity size={18} />
            <h3>{t('utilization')}</h3>
          </div>
        </div>
        <div className="settings-card-body">
          {meters.map(([title, amount, value]) => (
            <div key={title}>
              <div className="task-heading">
                <strong>{title}</strong>
                <span className="tasks-num-cell">{value}</span>
              </div>
              <progress value={amount ?? 0} aria-label={title} max={100} />
            </div>
          ))}
        </div>
      </section>
      <section className="settings-card">
        <div className="settings-card-header">
          <div className="settings-card-title">
            <Cpu size={18} />
            <h3>{t('nodeCapacity')}</h3>
          </div>
        </div>
        <div className="settings-card-body">
          <div className="settings-grid-two">
            {capabilities.map(([key, value]) => (
              <div key={key} className="settings-info-strip">
                <span className="settings-info-label">{key}</span>
                <span className="settings-info-value">{value}</span>
              </div>
            ))}
          </div>
        </div>
      </section>
      <Running view={v} t={t} />
    </div>
  )
}
