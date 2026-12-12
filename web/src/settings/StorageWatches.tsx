import { useState } from 'react';
import { Activity, FolderOpen, Plus, Trash2 } from 'lucide-react';
import type { Volume } from '../api';
import type { Translate } from '../i18n';
import { FolderPicker } from './FolderPicker';
import { activeWatch, watchKey, watchLocations, type SettingsResponse, type StorageWatch } from './settings-model';

const switches = [
  ['jobs', 'settingsWatchJobs', 'active_jobs'],
  ['finalize', 'settingsWatchFinalize', 'active_finalize'],
  ['media', 'settingsWatchMedia', 'active_media'],
] as const;

export function StorageWatches({ t, config, volumes, watches, busy, invalidFieldId, onChange }: {
  t: Translate;
  config: SettingsResponse;
  volumes: Volume[];
  watches: StorageWatch[];
  busy: boolean;
  invalidFieldId?: string;
  onChange: (next: StorageWatch[]) => void;
}) {
  const [picker, setPicker] = useState<number>();
  const locations = watchLocations(config, volumes);
  function add() {
    const source = locations.length === 1 ? locations[0].source : { volume_id: '', root_id: '', location_directory: '' };
    onChange([...watches, { ...source, directory: '', jobs: true, finalize: true, media: true }]);
  }
  return <section className="settings-card">
    <div className="settings-card-header">
      <div className="settings-card-title">
        <Activity size={18} aria-hidden="true" />
        <div>
          <h3>{t('settingsWatches')}<span className="settings-count-pill">{watches.length}</span></h3>
          <p className="settings-card-desc">{t('settingsWatchScope')}</p>
        </div>
      </div>
      <button type="button" className="button" disabled={busy || !locations.length || watches.length >= 128}
        onClick={add}><Plus size={15} aria-hidden="true" />{t('settingsAddWatch')}</button>
    </div>
    <div className="settings-card-body">
      {!watches.length && <p className="settings-empty-inline">
        {t(locations.length ? 'settingsEmptyWatches' : 'settingsWatchMountFirst')}
      </p>}
      {watches.map((w, row) => {
        const selected = locations.find(item => item.key === watchKey(w));
        const status = activeWatch(config, w);
        const field = 'storage-watch-' + row;
        const update = (patch: Partial<StorageWatch>) => onChange(watches.map((item, i) => i === row ? { ...w, ...patch } : item));
        const invalid = field === invalidFieldId;
        const unavailable = !selected && !!w.root_id;
        return <div className="settings-watch-source" key={row}>
          <div className="settings-nested-row">
            <label className="settings-field">
              <span>{t('locations')}</span>
              <select required disabled={busy} value={w.root_id ? watchKey(w) : ''} aria-invalid={invalid || undefined}
                data-field-id={field} onChange={event => {
                  const item = locations.find(option => option.key === event.target.value);
                  if (item) update({ ...item.source, directory: '' });
                }}>
                <option value="" disabled>{t('settingsChoose')}</option>
                {unavailable && <option value={watchKey(w)} disabled>{t('settingsFolderUnavailable')}</option>}
                {locations.map(item => <option key={item.key} value={item.key}>{item.choice.label}</option>)}
              </select>
            </label>
            <div className="settings-field">
              <span>{t('settingsWatches')}</span>
              <button type="button" className="button settings-watch-directory" disabled={!selected || busy}
                onClick={() => setPicker(row)} title={w.directory || t('settingsWatchEntire')}>
                <FolderOpen size={16} aria-hidden="true" /><span>{w.directory || t('settingsWatchEntire')}</span>
              </button>
              {picker === row && selected && <FolderPicker key={selected.key} choice={selected.choice} volume={w.volume_id}
                initial={w.directory} sourceBase={w.location_directory} t={t} onClose={() => setPicker(undefined)}
                onSelect={loc => { update({ directory: loc.directory || '' }); setPicker(undefined); }} />}
            </div>
            <button type="button" className="icon-button settings-delete-btn" aria-label={t('settingsRemoveWatch')}
              title={t('settingsRemoveWatch')} disabled={busy} onClick={() => onChange(watches.filter((_, i) => i !== row))}>
              <Trash2 size={16} aria-hidden="true" />
            </button>
          </div>
          {selected && <p className="settings-location-hint">
            {t('settingsWatchSource')}　{[selected.choice.path, w.directory].filter(Boolean).join('/')}
          </p>}
          <div className="settings-watch-switches">
            {switches.map(([key, label, flag]) => <label key={key}>
              <input type="checkbox" checked={w[key]} disabled={busy}
                onChange={event => update({[key]: event.target.checked})} />{t(label)}
              {w[key] && status && <span className="settings-badge">
                {t(status[flag] ? 'settingsWatchRunning' : 'settingsWatchNotReady')}
              </span>}
            </label>)}
          </div>
          {unavailable && <p className="settings-location-hint" role="alert">{t('settingsWatchSourceMissing')}</p>}
          {!status && selected && <p className="settings-location-hint">{t('settingsWatchPending')}</p>}
          {status && (w.finalize && !status.active_finalize || w.media && !status.active_media) &&
            <p className="settings-location-hint" role="status">{t('settingsWatchCheckMount')}</p>}
        </div>;
      })}
      {!!watches.length && <p className="settings-location-hint">{t(config.restart_available ? 'settingsWatchApplyWeb' : 'settingsWatchApply')}</p>}
    </div>
  </section>;
}
