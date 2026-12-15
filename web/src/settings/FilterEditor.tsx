import { useState } from 'react';
import { SlidersHorizontal } from 'lucide-react';
import { CardHeading } from '../admin-ui';
import { bytes } from '../api';
import type { Translate } from '../i18n';
import type { MediaFilter, MediaFilters, SettingsResponse } from './settings-model';

const MiB = 1024 ** 2;
const GiB = 1024 ** 3;
function Quantity({ label, unit, value, fallback, onEdit, off }: {
  label: string; unit: number; value?: number; fallback?: number;
  onEdit: (v?: number) => void; off?: boolean;
}) {
  const [draft, setDraft] = useState<string>();
  const show = (n?: number) => n === undefined ? '' : String(n / unit);
  return (
    <label className="settings-field">
      <span>{label}</span>
      <input type="number" min={unit === 1 ? 1 : 1 / unit} step={unit === 1 ? 1 : 'any'}
        disabled={off} placeholder={show(fallback)}
        value={off ? '' : draft ?? show(value)}
        onBlur={() => setDraft(undefined)}
        onChange={event => {
          const raw = event.target.value;
          setDraft(raw);
          const n = Number(raw) * unit;
          onEdit(raw === '' ? undefined : n <= 0 ? -1 : unit === 1 ? n : Math.round(n) || -1);
        }} />
    </label>
  );
}

export function FilterEditor({ t, value, config, label, disabled, change }: {
  t: Translate; value: MediaFilters; config: SettingsResponse; label: (id: string) => string;
  disabled: boolean; change: (v: MediaFilters) => void;
}) {
  const [selected, select] = useState('');
  const [unit, units] = useState(MiB);
  const ids = Object.keys(config.media_defaults);
  const id = ids.includes(selected) ? selected : '';
  const data = id ? value.roots?.[id] ?? {} : value.default;
  const base = config.media_bases?.[id];
  const defaults = Object.values(config.media_bases ?? {});
  const common = (key: 'min_bytes' | 'max_bytes' | 'skip_bitrate_bps') =>
    defaults.every(v => v[key] === defaults[0][key]) ? defaults[0]?.[key] : undefined;
  const inherited: MediaFilter = id ? { ...base, ...value.default } : {
    min_bytes: common('min_bytes'), max_bytes: common('max_bytes'),
    skip_bitrate_bps: common('skip_bitrate_bps'),
  };
  const effective = { ...inherited, ...data };
  function edit(next: MediaFilter) {
    const clean = Object.fromEntries(Object.entries(next).filter(([, v]) => v !== undefined));
    if (!id) return change({ ...value, default: clean });
    const roots = { ...value.roots };
    if (Object.keys(clean).length) roots[id] = clean;
    else delete roots[id];
    change({ ...value, roots: Object.keys(roots).length ? roots : undefined });
  }
  const suffix = unit === MiB ? 'MiB' : 'GiB';
  const storage = config.output_storage;
  return (
    <section className="settings-card">
      <CardHeading icon={SlidersHorizontal} title={t('mfFilters')} description={t('mfFilterHint')} />
      <fieldset className="settings-card-body mf-fields" disabled={disabled}>
        <div className="mf-grid">
          <label className="settings-field">
            <span>{t('mfScope')}</span>
            <select id="filter-root" value={id} onChange={e => select(e.target.value)}>
              <option value="">{t('mfGlobal')}</option>
              {ids.map(v => <option key={v} value={v}>{label(v)}</option>)}
            </select>
          </label>
          <label className="settings-field">
            <span>{t('mfUnit')}</span>
            <select value={unit} onChange={e => units(Number(e.target.value))}>
              <option value={MiB}>MiB</option><option value={GiB}>GiB</option>
            </select>
          </label>
        </div>
        <div className="mf-grid" key={id + '/' + unit}>
          <Quantity label={t('mfMin') + ' · ' + suffix} unit={unit} value={data.min_bytes}
            fallback={inherited.min_bytes} onEdit={min_bytes => edit({ ...data, min_bytes })}/>
          <Quantity label={t('mfMax') + ' · ' + suffix} unit={unit} off={data.max_bytes === 0}
            value={data.max_bytes} fallback={inherited.max_bytes || undefined}
            onEdit={max_bytes => edit({ ...data, max_bytes })}/>
          <Quantity label={t('mfRate') + ' · Mbps'} unit={1000000} value={data.skip_bitrate_bps}
            fallback={inherited.skip_bitrate_bps} onEdit={skip_bitrate_bps => edit({ ...data, skip_bitrate_bps })}/>
        </div>
        <div className="mf-actions">
          <label className="mf-check">
            <input type="checkbox" checked={data.max_bytes === 0}
              onChange={e => edit({ ...data, max_bytes: e.target.checked ? 0 : undefined })}/>
            {t('mfUnlimited')}
          </label>
          <button type="button" className="button" disabled={!Object.keys(data).length}
            onClick={() => edit({})}>{t('mfReset')}</button>
        </div>
        <label className="settings-field">
          <span>{t('mfManual')}</span>
          <select value={String(data.assess_manual ?? '')}
            onChange={e => edit({ ...data, assess_manual: e.target.value === '' ? undefined : e.target.value === 'true' })}>
            <option value="">{t(id ? 'mfInherit' : 'mfDefaultOff')}</option>
            <option value="true">{t('mfAssess')}</option>
            <option value="false">{t('mfHold')}</option>
          </select>
        </label>
        {id && base && <p className="settings-inline-hint">{t('mfResult')} · {bytes(effective.min_bytes ?? 0)}
          {' – '}{effective.max_bytes ? bytes(effective.max_bytes) : t('mfNoLimit')} · {(effective.skip_bitrate_bps ?? 0) / 1e6} Mbps
          {' · '}{t(effective.assess_manual ? 'mfAssess' : 'mfHold')}</p>}
        {storage && <>
          <div className="mf-grid" key={unit}>
            <Quantity label={t('mfCapacity') + ' · ' + suffix} unit={unit} value={value.capacity_bytes}
              fallback={storage.capacity_bytes} onEdit={capacity_bytes => change({ ...value, capacity_bytes })}/>
            <Quantity label={t('mfHours')} unit={1} value={value.retain_hours}
              fallback={24} onEdit={retain_hours => change({ ...value, retain_hours })}/>
          </div>
          <p className="settings-inline-hint">{t('mfPrivateHint', { reserve: bytes(storage.reserve_bytes) })}</p>
        </>}
      </fieldset>
    </section>
  );
}
