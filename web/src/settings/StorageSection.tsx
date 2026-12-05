import { useRef } from 'react';
import { Globe, HardDrive, Plus, RotateCcw, Trash2 } from 'lucide-react';
import type { Volume } from '../api';
import type { Translate } from '../i18n';
import type { SettingsResponse, ValidationIssue } from './settings-model';

interface StorageSectionProps {
  t: Translate;
  config: SettingsResponse;
  shareBaseUrl: string;
  volumes: Volume[];
  busy: boolean;
  invalidFieldId?: ValidationIssue['fieldId'];
  onChangeShareBaseUrl: (value: string) => void;
  onChangeVolumes: (volumes: Volume[]) => void;
}

export function StorageSection({
  t,
  config,
  shareBaseUrl,
  volumes,
  busy,
  invalidFieldId,
  onChangeShareBaseUrl,
  onChangeVolumes,
}: StorageSectionProps) {
  const keyMap = useRef(new WeakMap<object, string>());
  const seq = useRef(0);
  function stableKey(item: object, prefix: string) {
    let key = keyMap.current.get(item);
    if (!key) {
      key = `${prefix}-${++seq.current}`;
      keyMap.current.set(item, key);
    }
    return key;
  }

  function updateVolume(index: number, update: Partial<Volume>) {
    onChangeVolumes(volumes.map((volume, current) => (current === index ? { ...volume, ...update } : volume)));
  }

  function addVolume() {
    onChangeVolumes([...volumes, { id: '', label: '', locations: [{ root_id: '', path: '' }] }]);
  }

  function removeVolume(index: number) {
    onChangeVolumes(volumes.filter((_, current) => current !== index));
  }

  function addLocation(volumeIndex: number) {
    const target = volumes[volumeIndex];
    updateVolume(volumeIndex, { locations: [...target.locations, { root_id: '', path: '' }] });
  }

  function updateLocation(volumeIndex: number, row: number, fields: { root_id?: string; path?: string }) {
    const target = volumes[volumeIndex];
    updateVolume(volumeIndex, {
      locations: target.locations.map((item, current) => (current === row ? { ...item, ...fields } : item)),
    });
  }

  function removeLocation(volumeIndex: number, row: number) {
    const target = volumes[volumeIndex];
    updateVolume(volumeIndex, {
      locations: target.locations.filter((_, current) => current !== row),
    });
  }

  return (
    <div className="settings-stack">
      {config.share_address ? (
        <section className="settings-card">
          <div className="settings-card-header">
            <div className="settings-card-title">
              <Globe size={18} aria-hidden="true" />
              <div>
                <h3>{t('settingsShareAddress')}</h3>
                <p className="settings-card-desc">{t('settingsShareAddressHint')}</p>
              </div>
            </div>
            <button
              type="button"
              className="button"
              disabled={busy}
              onClick={() => onChangeShareBaseUrl('')}
            >
              <RotateCcw size={15} aria-hidden="true" />
              {t('settingsShareAddressReset')}
            </button>
          </div>
          <div className="settings-card-body">
            <div className="settings-info-strip">
              <span className="settings-info-label">{t('settingsShareAddressActive')}</span>
              <code className="settings-info-value"><bdi>{config.share_address.active}</bdi></code>
            </div>
            <label className="settings-field">
              <span>{t('settingsShareAddressURL')}</span>
              <input
                type="url"
                data-field-id="share-base-url"
                aria-invalid={invalidFieldId === 'share-base-url' || undefined}
                className={invalidFieldId === 'share-base-url' ? 'is-invalid' : undefined}
                autoCapitalize="none"
                spellCheck={false}
                maxLength={512}
                disabled={busy}
                placeholder={config.share_address.candidate}
                value={shareBaseUrl}
                onChange={event => onChangeShareBaseUrl(event.target.value.trim())}
              />
            </label>
          </div>
        </section>
      ) : null}

      <section className="settings-card">
        <div className="settings-card-header">
          <div className="settings-card-title">
            <HardDrive size={18} aria-hidden="true" />
            <div>
              <h3>
                {t('settingsVolumes')}
                <span className="settings-count-pill">{volumes.length}</span>
              </h3>
            </div>
          </div>
          <button type="button" className="button" disabled={busy} onClick={addVolume}>
            <Plus size={15} aria-hidden="true" />
            {t('settingsAddVolume')}
          </button>
        </div>

        <div className="settings-card-body">
          {volumes.length === 0 ? (
            <p className="settings-empty-inline">{t('settingsEmptyVolumes')}</p>
          ) : (
            <div className="settings-subcard-list">
              {volumes.map((volume, index) => {
                const idField = `volume-${index}-id`;
                const labelField = `volume-${index}-label`;
                return (
                  <div className="settings-subcard" key={stableKey(volume, 'vol')}>
                    <div className="settings-subcard-head">
                      <div className="settings-grid-two">
                        <label className="settings-field">
                          <span>{t('settingsID')}</span>
                          <input
                            required
                            data-field-id={idField}
                            aria-invalid={invalidFieldId === idField || undefined}
                            className={invalidFieldId === idField ? 'is-invalid' : undefined}
                            disabled={busy}
                            value={volume.id}
                            maxLength={48}
                            onChange={event => updateVolume(index, { id: event.target.value })}
                          />
                        </label>
                        <label className="settings-field">
                          <span>{t('settingsLabel')}</span>
                          <input
                            required
                            data-field-id={labelField}
                            aria-invalid={invalidFieldId === labelField || undefined}
                            className={invalidFieldId === labelField ? 'is-invalid' : undefined}
                            disabled={busy}
                            value={volume.label}
                            maxLength={256}
                            placeholder="/volume1"
                            onChange={event => updateVolume(index, { label: event.target.value })}
                          />
                        </label>
                      </div>
                      <button
                        type="button"
                        className="icon-button settings-delete-btn"
                        disabled={busy}
                        aria-label={t('delete')}
                        title={t('delete')}
                        onClick={() => removeVolume(index)}
                      >
                        <Trash2 size={17} aria-hidden="true" />
                      </button>
                    </div>

                    <div className="settings-nested-list">
                      <div className="settings-nested-header">
                        <span>{t('settingsLocationsTitle')}</span>
                        <button
                          type="button"
                          className="text-button settings-inline-add"
                          disabled={busy}
                          onClick={() => addLocation(index)}
                        >
                          <Plus size={14} aria-hidden="true" />
                          {t('settingsAddLocation')}
                        </button>
                      </div>
                      {volume.locations.map((location, row) => {
                        const rootField = `volume-${index}-loc-${row}-root`;
                        return (
                          <div className="settings-nested-row" key={stableKey(location, 'loc')}>
                            <label className="settings-field">
                              <span>{t('locations')}</span>
                              <select
                                required
                                data-field-id={rootField}
                                aria-invalid={invalidFieldId === rootField || undefined}
                                className={invalidFieldId === rootField ? 'is-invalid' : undefined}
                                disabled={busy}
                                value={location.root_id}
                                onChange={event => updateLocation(index, row, { root_id: event.target.value })}
                              >
                                <option value="">{t('settingsChoose')}</option>
                                {config.roots.map(root => (
                                  <option key={root.id} value={root.id}>{root.label || root.id}</option>
                                ))}
                              </select>
                            </label>
                            <label className="settings-field">
                              <span>{t('settingsVolumePath')}</span>
                              <input
                                disabled={busy}
                                value={location.path}
                                maxLength={4096}
                                onChange={event => updateLocation(index, row, { path: event.target.value })}
                              />
                            </label>
                            <button
                              type="button"
                              className="icon-button settings-delete-btn"
                              disabled={busy}
                              aria-label={t('delete')}
                              title={t('delete')}
                              onClick={() => removeLocation(index, row)}
                            >
                              <Trash2 size={16} aria-hidden="true" />
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </section>
    </div>
  );
}
