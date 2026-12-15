import { useState } from 'react';
import { SlidersHorizontal } from 'lucide-react';
import { CardHeading } from '../admin-ui';
import { bytes } from '../api';
import type { Translate } from '../i18n';
import type { MediaFilters, SettingsResponse } from './settings-model';

const MiB = 1024 ** 2;
const GiB = 1024 ** 3;
export function Quantity({ label, unit, value, fallback, onEdit, off }: {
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

export function FilterEditor({ t, value, config, disabled, change }: {
  t: Translate; value: MediaFilters; config: SettingsResponse;
  disabled: boolean; change: (v: MediaFilters) => void;
}) {
  const [unit, units] = useState(MiB);
  const suffix = unit === MiB ? 'MiB' : 'GiB';
  const storage = config.output_storage;
  return (
    <section className="settings-card">
      <CardHeading icon={SlidersHorizontal} title={t('mfStorage')} description={t('mfStorageHint')} />
      <fieldset className="settings-card-body mf-fields" disabled={disabled}>
        <label className="settings-field"><span>{t('mfUnit')}</span>
          <select value={unit} onChange={e => units(Number(e.target.value))}>
            <option value={MiB}>MiB</option><option value={GiB}>GiB</option>
          </select>
        </label>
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
