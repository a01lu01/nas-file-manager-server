import { useEffect, useRef, useState } from 'react';
import { bytes, post, reason, request } from '../api';
import { ErrorMessage } from '../components';
import { FolderPicker } from './FolderPicker';
import { galleryLocation, newGallery, type GalleryLocation } from './settings-model';
import { Images, Info, LoaderCircle, Plus, RefreshCw, Trash2 } from 'lucide-react';
import type { Translate } from '../i18n';
import type { Gallery, SettingsResponse, ValidationIssue } from './settings-model';

interface GalleryState {
  id: string;
  state: 'idle' | 'queued' | 'scanning' | 'ready' | 'failed';
  albums: number;
  images: number;
  processed_dirs: number;
  remaining_dirs: number;
  updated_ms: number;
  error_code?: string;
}
interface GalleryStatus {
  items: GalleryState[];
  cache: { count: number; bytes: number; limit_bytes: number };
}
function pending(row?: GalleryState) {
  return row?.state === 'queued' || row?.state === 'scanning';
}
function GalleryStats({ row, t }: { row: GalleryState; t: Translate }) {
  return <div className="settings-gallery-stats" role="status">
    <span className="settings-badge">{t('gal_' + row.state)}</span>
    {row.error_code && <span className="error">{t(row.error_code)}</span>}
    {row.error_code !== 'permission_denied' && <span>{t('galCounts', { albums: row.albums, images: row.images })}</span>}
    {row.state === 'scanning' && <span>{t('galDirs', { done: row.processed_dirs, remaining: row.remaining_dirs })}</span>}
    {row.updated_ms > 0 && <span>{t('galUpdated', { date: new Date(row.updated_ms).toLocaleString() })}</span>}
  </div>;
}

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
  const choices: GalleryLocation[] = config.gallery_locations ?? config.roots.map(root => ({
    root_id: root.id, volume_id: root.volume_id || '', folder_id: root.id, label: root.label || root.id, base: '', source_base: '',
  }));
  const [picking, setPicking] = useState('');
  const [status, setStatus] = useState<GalleryStatus>();
  const [error, setError] = useState('');
  const [reload, setReload] = useState(0);
  const [clearing, setClearing] = useState(false);
  const [confirmClear, setConfirmClear] = useState(false);
  const clearRequest = useRef<AbortController | null>(null);
  const refresh = () => setReload(value => value + 1);

  useEffect(() => {
    if (scanningId || clearing) return;
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout> | undefined;
    async function load() {
      try {
        const next = await request<GalleryStatus>('admin/galleries/status', { signal });
        if (signal.aborted) return;
        setError('');
        setStatus(next);
        if (next.items.some(pending)) timer = setTimeout(load, 2000);
      } catch (failure) {
        if (!signal.aborted) setError(reason(failure));
      }
    }
    void load();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [reload, scanningId, scanFeedback, clearing, config.revision]);
  useEffect(() => () => clearRequest.current?.abort(), []);

  const [clearError, setClearError] = useState('');
  async function clearCache() {
    if (clearRequest.current) return;
    const controller = new AbortController();
    clearRequest.current = controller;
    setClearing(true);
    setClearError('');
    try {
      await post('admin/galleries/clear-covers', { confirm: true }, controller.signal);
      if (!controller.signal.aborted) setConfirmClear(false);
    } catch (failure) {
      if (!controller.signal.aborted) setClearError(reason(failure));
    } finally {
      clearRequest.current = null;
      if (!controller.signal.aborted) setClearing(false);
    }
  }

  function updateGallery(index: number, fields: Partial<Gallery>) {
    onChangeGalleries(galleries.map((item, row) => (row === index ? { ...item, ...fields } : item)));
  }

  function addGallery() {
    onChangeGalleries([...galleries, newGallery()]);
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
          <div className="settings-subcard-actions">
            <button type="button" className="button" onClick={refresh} disabled={busy || clearing}>
              <RefreshCw size={15} aria-hidden="true" />{t('refresh')}
            </button>
            <button type="button" className="button" disabled={busy || !choices.length} onClick={addGallery}>
              <Plus size={15} aria-hidden="true" />
              {t('settingsGalleryAdd')}
            </button>
          </div>
        </div>

        <div className="settings-card-body">
          {error && <ErrorMessage code={error} t={t} />}
          {!choices.length && <p className="settings-inline-hint">{t('galNoLocations')}</p>}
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
                const location = galleryLocation(choices, gallery);
                const relative = (gallery.directory || '').slice(location?.base.length || 0).replace(/^\//, '');
                const row = status?.items.find(item => item.id === gallery.id);
                const labelField = `gallery-${index}-label`;
                const rootField = `gallery-${index}-root`;
                const isScanning = scanningId === gallery.id || pending(row);
                const itemFeedback = scanFeedback && scanFeedback.id === gallery.id ? scanFeedback.code : '';
                return (
                  <div className="settings-subcard" key={gallery.id}>
                    <div className="settings-subcard-toolbar">
                      <div className="settings-subcard-title">
                        <strong>{gallery.label.trim() || t('settingsGalleryUntitled')}</strong>
                        {gallery.id.trim() ? <span className="settings-badge">{gallery.id}</span> : null}
                      </div>
                      <div className="settings-subcard-actions">
                        <button
                          type="button"
                          className="button"
                          disabled={busy || scanDisabled || isScanning || !location}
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
                          value={location ? choices.indexOf(location) : ''}
                          onChange={event => {
                            const choice = choices[Number(event.target.value)];
                            if (choice) updateGallery(index, { root_id: choice.root_id, directory: choice.base });
                          }}
                        >
                          <option value="" disabled>{gallery.root_id ? t('galUnavailable') : t('settingsChoose')}</option>
                          {choices.map((option, id) => <option key={id} value={id}>{option.label}</option>)}
                        </select>
                      </label>
                    </div>
                    <div className="settings-gallery-path">
                      <span dir="auto">{[location?.label || gallery.root_id, relative].filter(Boolean).join('/') || '—'}</span>
                      <button type="button" className="button" disabled={busy || !location} onClick={() => setPicking(gallery.id)}>
                        {t('settingsBrowseFolders')}
                      </button>
                    </div>
                    {picking === gallery.id && location && <FolderPicker volume={location.volume_id}
                      choice={{ id: location.folder_id, label: location.label, path: location.label }}
                      sourceBase={location.source_base} initial={relative} t={t}
                      onClose={() => setPicking('')}
                      onSelect={entry => {
                        updateGallery(index, { directory: [location.base, entry.directory].filter(Boolean).join('/') });
                        setPicking('');
                      }} />}
                    {row && !scanDisabled && <GalleryStats row={row} t={t} />}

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
      <section className="settings-card">
        <div className="settings-card-header">
          <div className="settings-card-title"><h3>{t('galCache')}</h3></div>
          {status && <span className="settings-badge">{t('galCacheSize', {
            n: status.cache.count, used: bytes(status.cache.bytes), max: bytes(status.cache.limit_bytes),
          })}</span>}
        </div>
        <div className="settings-card-body">
          <p>{t('galCacheHint')}</p>
          {clearError && <ErrorMessage t={t} code={clearError} />}
          <div className="settings-subcard-actions">
            {confirmClear && <button type="button" className="button" disabled={clearing} onClick={() => setConfirmClear(false)}>{t('cancel')}</button>}
            <button type="button" className="button" disabled={clearing || !status?.cache.count}
              onClick={() => confirmClear ? void clearCache() : setConfirmClear(true)}>
              {t(confirmClear ? 'galClearConfirm' : 'galClear')}
            </button>
          </div>
        </div>
      </section>
    </div>
  );
}
