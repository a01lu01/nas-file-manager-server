import { useRef, useState } from 'react';
import { FolderOpen, HardDrive, Plus, Trash2 } from 'lucide-react';
import type { Volume, VolumeLocation } from '../api';
import type { Translate } from '../i18n';
import { chooseLocation, locationChoices, type SettingsResponse, type ValidationIssue } from './settings-model';
import { FolderPicker } from './FolderPicker';

interface StorageSectionProps {
  t: Translate;
  config: SettingsResponse;
  volumes: Volume[];
  busy: boolean;
  invalidFieldId?: ValidationIssue['fieldId'];
  onChangeVolumes: (volumes: Volume[]) => void;
}

export function StorageSection({
  t,
  config,
  volumes,
  busy,
  invalidFieldId,
  onChangeVolumes,
}: StorageSectionProps) {
  const [picker, setPicker] = useState<string>();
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
    const changed = { ...volumes[index], ...update };
    keyMap.current.set(changed, stableKey(volumes[index], 'vol'));
    onChangeVolumes(volumes.map((volume, current) => (current === index ? changed : volume)));
  }

  const knownVolumes = Object.keys(config.volume_folders ?? {}).sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
  function addVolume() {
    const id = knownVolumes.find(id => !volumes.some(v => v.id === id)) ?? '';
    onChangeVolumes([...volumes, { id, label: id ? '/' + id : '', locations: [{ root_id: '', path: '' }] }]);
  }

  function removeVolume(index: number) {
    onChangeVolumes(volumes.filter((_, current) => current !== index));
  }

  function addLocation(volumeIndex: number) {
    const target = volumes[volumeIndex];
    updateVolume(volumeIndex, { locations: [...target.locations, { root_id: '', path: '' }] });
  }

  function updateLocation(volumeIndex: number, row: number, fields: Partial<VolumeLocation>) {
    const target = volumes[volumeIndex];
    const changed = { ...target.locations[row], ...fields };
    keyMap.current.set(changed, stableKey(target.locations[row], 'loc'));
    updateVolume(volumeIndex, {
      locations: target.locations.map((item, current) => (current === row ? changed : item)),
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
          <datalist id="settings-known-volumes">
            {knownVolumes.map(id => <option key={id} value={id} />)}
          </datalist>
          {volumes.length === 0 ? (
            <p className="settings-empty-inline">{t('settingsEmptyVolumes')}</p>
          ) : (
            <div className="settings-subcard-list">
              {volumes.map((volume, index) => {
                const choices = locationChoices(config, volume.id);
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
                            list="settings-known-volumes"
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
                          data-field-id={'volume-' + index + '-locations'}
                          onClick={() => addLocation(index)}
                        >
                          <Plus size={14} aria-hidden="true" />
                          {t('settingsAddLocation')}
                        </button>
                      </div>
                      {volume.locations.map((location, row) => {
                        const rootField = `volume-${index}-loc-${row}-root`;
                        const pathField = rootField.replace(/-root$/, '-path');
                        const selected = choices.find(choice => choice.id === location.root_id);
                        const key = stableKey(location, 'loc');
                        const display = selected && [selected.label, location.directory].filter(Boolean).join('/');
                        return (
                          <div className="settings-nested-row" key={key}>
                            <div className="settings-field">
                              <span>{t('locations')}</span>
                              <div className="settings-location-controls">
                                <select
                                  required
                                  aria-label={t('locations')}
                                  data-field-id={rootField}
                                  aria-invalid={invalidFieldId === rootField || undefined}
                                  className={invalidFieldId === rootField ? 'is-invalid' : undefined}
                                  disabled={busy}
                                  value={location.root_id}
                                  title={display}
                                  onChange={event => {
                                    const next = choices.find(choice => choice.id === event.target.value);
                                    updateLocation(index, row, { directory: undefined, ...chooseLocation(next) });
                                  }}
                                >
                                  <option value="">{t('settingsChoose')}</option>
                                  {location.root_id && !selected && <option disabled value={location.root_id}>
                                    {t('settingsFolderUnavailable')} · {location.path || location.root_id}
                                  </option>}
                                  {choices.map(choice => (
                                    <option key={choice.id} value={choice.id} disabled={choice.scoped}>
                                      {choice.id === location.root_id ? display : choice.label}
                                      {choice.scoped ? ' · ' + t('settingsFolderScoped') : ''}
                                    </option>
                                  ))}
                                </select>
                                <button type="button" className="button" disabled={busy || !selected || selected.scoped}
                                  aria-label={t('settingsBrowseFolders')} title={t('settingsBrowseFolders')}
                                  onClick={() => setPicker(key)}><FolderOpen size={17} aria-hidden="true" /></button>
                              </div>
                              {picker === key && selected && <FolderPicker
                                choice={selected} volume={volume.id} initial={location.directory} t={t}
                                onClose={() => setPicker(undefined)}
                                onSelect={entry => { updateLocation(index, row, entry); setPicker(undefined); }}
                              />}
                            </div>
                            <label className="settings-field">
                              <span>{t('settingsVolumePath')}</span>
                              <input
                                data-field-id={pathField}
                                aria-invalid={invalidFieldId === pathField || undefined}
                                className={invalidFieldId === pathField ? 'is-invalid' : undefined}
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
                      {volume.locations.some(loc => choices.some(item => item.id === loc.root_id && item.discovered)) &&
                        <p className="settings-location-hint">{t('settingsFolderReadOnly')}</p>}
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
