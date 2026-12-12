import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { ChevronRight, Folder, Search } from 'lucide-react';
import { join, query, reason, request, type VolumeLocation } from '../api';
import { Breadcrumb, ErrorMessage, Modal } from '../components';
import type { Translate } from '../i18n';
import { chooseLocation, type LocationChoice } from './settings-model';

interface FolderPage { folders: string[]; more: boolean }

export function FolderPicker({ volume, choice, initial, sourceBase, onSelect, onClose, t }: {
  volume: string;
  choice: LocationChoice;
  initial?: string;
  sourceBase?: string;
  onSelect: (entry: VolumeLocation) => void;
  onClose: () => void;
  t: Translate;
}) {
  const [path, setPath] = useState(initial || '.');
  const [page, setPage] = useState<FolderPage>({ folders: [], more: false });
  const [after, setAfter] = useState('');
  const [filter, setFilter] = useState('');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const source = sourceBase ? (path === '.' ? sourceBase : join(sourceBase, path)) : path;
    const params = query({ volume_id: volume, root_id: choice.id, path: source, after });
    request<FolderPage>('admin/settings/folders?' + params, { signal: controller.signal })
      .then(next => {
        if (!controller.signal.aborted) {
          setPage(prev => after ? { folders: [...prev.folders, ...next.folders], more: next.more } : next);
        }
      })
      .catch(failure => { if (!controller.signal.aborted) setError(reason(failure)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [volume, choice.id, sourceBase, path, after, attempt]);

  function navigate(next: string) {
    if (next === path) return;
    setPath(next);
    setFilter('');
    setAfter('');
    setError('');
    setPage({ folders: [], more: false });
    setLoading(true);
  }

  const visible = page.folders.filter(name => name.toLowerCase().includes(filter.trim().toLowerCase()));
  const selected = chooseLocation(choice, path === '.' ? '' : path);
  return createPortal(<Modal t={t} title={t('settingsBrowseFolders')} onClose={onClose}>
    <Breadcrumb root={choice.label} path={path} navigate={navigate} t={t} />
    <label className="settings-field settings-folder-filter">
      <Search size={16} aria-hidden="true" />
      <input type="search" value={filter} placeholder={t('search')} aria-label={t('search')}
        onChange={event => setFilter(event.target.value)} />
    </label>
    <div key={path} className="settings-folder-items" aria-busy={loading}>
      {visible.map(name => <button key={name} type="button" title={name} onClick={() => navigate(join(path, name))}>
        <Folder size={17} aria-hidden="true" /><span>{name}</span><ChevronRight size={15} aria-hidden="true" />
      </button>)}
      {loading && <p role="status">{t('loading')}</p>}
      {error && <><ErrorMessage t={t} code={error} /><button type="button" className="button"
        onClick={() => { setError(''); setLoading(true); setAttempt(value => value + 1); }}>{t('retry')}</button></>}
      {!error && !loading && !visible.length && <p>{t('settingsNoFolders')}</p>}
      {!error && !loading && page.more && page.folders.length > 0 && <button type="button" className="text-button"
        onClick={() => { setLoading(true); setAfter(page.folders[page.folders.length - 1]); }}>{t('loadMore')}</button>}
    </div>
    <p className="settings-folder-destination">{t('settingsVolumePath')}　{selected.path || '/'}</p>
    <div className="modal-actions">
      <button type="button" className="button" onClick={onClose}>{t('cancel')}</button>
      <button type="button" className="primary" disabled={loading || !!error} onClick={() => onSelect(selected)}>
        {t('settingsSelectFolder')}
      </button>
    </div>
  </Modal>, document.body);
}
