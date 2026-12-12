import { Server } from 'lucide-react'
import { bytes, stamp, type View } from './model'
import type { T } from './text'
import { Running } from './tasks'

export function Node({ view: v, t, lang }: { view: View; t: T; lang: string }) {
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
  return (
    <>
      <section className="panel node">
        <header>
          <Server />
          <h2>{v.node}</h2>
          <span className="subtle">{t('machine')}</span>
        </header>
        <div className="meters">
          {meters.map(([title, amount, value]) => (
            <div key={title}>
              <div className="spread">
                <strong>{title}</strong>
                <span>{value}</span>
              </div>
              <progress value={amount ?? 0} aria-label={title} max={100} />
            </div>
          ))}
        </div>
        <dl>
          <dt>{t('slots')}</dt>
          <dd>
            {v.running.length} / {v.capacity}
          </dd>
          <dt>{t('disk')}</dt>
          <dd>{bytes(v.free)}</dd>
          <dt>{t('reserve')}</dt>
          <dd>{bytes(v.reserve)}</dd>
          <dt>{t('lastNAS')}</dt>
          <dd>{stamp(v.lastNAS, lang)}</dd>
          <dt>FFmpeg</dt>
          <dd>{v.tool}</dd>
          <dt>{t('decoder')}</dt>
          <dd>{v.threads}</dd>
          <dt>{t('encoder')}</dt>
          <dd>{v.encoders.join(' · ') || '—'}</dd>
          <dt>NVENC</dt>
          <dd>{v.gpu ? v.gpu + ' · CQ ' + v.gpuCQ : t('disabled')}</dd>
          <dt>HEIC / HEIF</dt>
          <dd>{t(v.heif ? 'enabled' : 'disabled')}</dd>
        </dl>
      </section>
      <Running view={v} t={t} />
      <p className="subtle">{t('limited')}</p>
    </>
  )
}
