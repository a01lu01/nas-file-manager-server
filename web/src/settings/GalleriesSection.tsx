import { useRef } from 'react';
import { Images, Info, LoaderCircle, Plus, RefreshCw, Trash2 } from 'lucide-react';
import type { Translate } from '../i18n';
import type { Gallery, SettingsResponse, ValidationIssue } from './settings-model';

interface GalleriesSectionProps {
  t: Translate;
  config: SettingsResponse;
  galleries: Gallery[];
  busy: boolean;
  scanDisabled: boolean;
  scanningId: string;
  scanFeedback: { id: string; code: string } | null;
  invalidFieldId?: ValidationIssue['fieldId'];
  onChangeGalleries: (galleries: Gallery[]) => void;
  onScanGallery: (id: string) => void;
}

export function GalleriesSection({
  t,
  config,
  galleries,
  busy,
  scanDisabled,
  scanningId,
  scanFeedback,
  invalidFieldId,
  onChangeGalleries,
  onScanGallery,
}: GalleriesSectionProps) {
  const keyMap = useRef(new WeakMap<object, string>());
  const seq = useRef(0);
  function stableKey(item: object) {
    let key = keyMap.current.get(item);
    if (!key) {
      key = `gal-${++seq.current}`;
      keyMap.current.set(item, key);
    }
    return key;
  }

  function updateGallery(index: number, fields: Partial<Gallery>) {
    onChangeGalleries(galleries.map((item, row) => (row === index ? { ...item, ...fields } : item)));
  }

  function addGallery() {
    onChangeGalleries([...galleries, { id: '', label: '', root_id: '', directory: '' }]);
  }

  function removeGallery(index: number) {
    onChangeGalleries(galleries.filter((_, row) => row !== index));
  }

  return (
    <div className="settings-stack">
      <section className="settings-card">
        <div className="settings-card-header">
          <div className="settings-card-title">
            <Images size={18} aria-hidden="true" />
            <div>
              <h3>
                {t('settingsGalleries')}
                <span className="settings-count-pill">{galleries.length}</span>
              </h3>
            </div>
          </div>
          <button type="button" className="button" disabled={busy} onClick={addGallery}>
            <Plus size={15} aria-hidden="true" />
            {t('settingsGalleryAdd')}
          </button>
        </div>

        <div className="settings-card-body">
          {scanDisabled && galleries.length > 0 ? (
            <div className="settings-inline-hint">
              <Info size={15} aria-hidden="true" />
              <span>{t('settingsGalleryScanBlocked')}</span>
            </div>
          ) : null}

          {galleries.length === 0 ? (
            <p className="settings-empty-inline">{t('settingsEmptyGalleries')}</p>
          ) : (
            <div className="settings-subcard-list">
              {galleries.map((gallery, index) => {
                const idField = `gallery-${index}-id`;
                const labelField = `gallery-${index}-label`;
                const rootField = `gallery-${index}-root`;
                const isScanning = scanningId !== '' && scanningId === gallery.id;
                const itemFeedback = scanFeedback && scanFeedback.id === gallery.id ? scanFeedback.code : '';
                return (
                  <div className="settings-subcard" key={stableKey(gallery)}>
                    <div className="settings-subcard-toolbar">
                      <div className="settings-subcard-title">
                        <strong>{gallery.label.trim() || t('settingsGalleryUntitled')}</strong>
                        {gallery.id.trim() ? <span className="settings-badge">{gallery.id}</span> : null}
                      </div>
                      <div className="settings-subcard-actions">
                        <button
                          type="button"
                          className="button"
                          disabled={busy || scanDisabled || !gallery.id.trim()}
                          onClick={() => onScanGallery(gallery.id)}
                        >
                          {isScanning ? (
                            <LoaderCircle size={15} className="spin" aria-hidden="true" />
                          ) : (
                            <RefreshCw size={15} aria-hidden="true" />
                          )}
                          {t('galleryScan')}
                        </button>
                        <button
                          type="button"
                          className="icon-button settings-delete-btn"
                          disabled={busy}
                          aria-label={t('delete')}
                          title={t('delete')}
                          onClick={() => removeGallery(index)}
                        >
                          <Trash2 size={17} aria-hidden="true" />
                        </button>
                      </div>
                    </div>

                    <div className="settings-grid-two">
                      <label className="settings-field">
                        <span>{t('settingsID')}</span>
                        <input
                          required
                          data-field-id={idField}
                          aria-invalid={invalidFieldId === idField || undefined}
                          className={invalidFieldId === idField ? 'is-invalid' : undefined}
                          disabled={busy}
                          value={gallery.id}
                          onChange={event => updateGallery(index, { id: event.target.value })}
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
                          value={gallery.label}
                          onChange={event => updateGallery(index, { label: event.target.value })}
                        />
                      </label>
                      <label className="settings-field">
                        <span>{t('locations')}</span>
                        <select
                          required
                          data-field-id={rootField}
                          aria-invalid={invalidFieldId === rootField || undefined}
                          className={invalidFieldId === rootField ? 'is-invalid' : undefined}
                          disabled={busy}
                          value={gallery.root_id}
                          onChange={event => updateGallery(index, { root_id: event.target.value })}
                        >
                          <option value="">{t('settingsChoose')}</option>
                          {config.roots.map(root => (
                            <option key={root.id} value={root.id}>{root.label || root.id}</option>
                          ))}
                        </select>
                      </label>
                      <label className="settings-field">
                        <span>{t('recordDirectory')}</span>
                        <input
                          disabled={busy}
                          value={gallery.directory}
                          onChange={event => updateGallery(index, { directory: event.target.value })}
                        />
                      </label>
                    </div>

                    {itemFeedback ? (
                      <p className="notice settings-item-notice" role="status">{t(itemFeedback)}</p>
                    ) : null}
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
