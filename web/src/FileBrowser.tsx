import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ArrowLeft, Check, ChevronDown, ChevronRight, Copy, Download, File, Folder, FolderPlus, HardDrive, LoaderCircle, RotateCw, Search, Share2, Trash2, Upload as UploadIcon, X } from 'lucide-react';
import { bytes, fileURL, join, parentOf, post, query, reason, request, uploadSources, type Entry, type FileVideoBinding, type Listing, type Root, type UploadSource, type Volume, shareImage } from './api';
import { volumeDirectories, volumeLocation, volumePath } from './volume-paths';
import { Breadcrumb, Empty, ErrorMessage, Modal } from './components';
import { FileShareDialog, type ShareTarget } from './FileShareDialog';
import { FolderPicker } from './FolderPicker';
import type { Language, Translate } from './i18n';

interface UploadBatch { root: string; directory: string; sources: UploadSource[] }

export function FileBrowser({ roots, volumes, t, language }: { roots: Root[]; volumes?: Volume[]; t: Translate; language: Language }) {
  const [volumeID, setVolumeID] = useState('');
  const [volumeDirectory, setVolumeDirectory] = useState('.');
  const volume = volumes?.find(item => item.id === volumeID);
  const [rootID, setRootID] = useState('');
  const root = roots.find(root => root.id === rootID);
  const activeRootID = root?.id;
  const [path, setPath] = useState('.');
  const [items, setItems] = useState<Entry[]>([]);
  const [mappings, setMappings] = useState<Record<string, FileVideoBinding>>({});
  const [shareTarget, setShareTarget] = useState<ShareTarget>();
  const sharing = root?.video_sharing === true;
  const publishing = sharing && root?.video_publishing === true;
  const [after, setAfter] = useState('');
  const [next, setNext] = useState('');
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [revision, setRevision] = useState(0);
  const [filter, setFilter] = useState('');
  const [selected, setSelected] = useState<string[]>([]);
  const [modal, setModal] = useState<'folder' | 'delete' | 'copy' | ''>('');
  const [folderName, setFolderName] = useState('');
  const [busy, setBusy] = useState(false);
  const [sort, setSort] = useState<'name' | 'date' | 'size'>('name');
  const [ascending, setAscending] = useState(true);
  const [upload, setUpload] = useState<{ name: string; sent: number; total: number; active: boolean; error: string }>();
  const listing = useRef<AbortController>();
  const uploader = useRef<AbortController>();
  const batch = useRef<UploadBatch>();
  const input = useRef<HTMLInputElement>(null);
  const mounted = useRef(true);
  const operationKey = useRef('');

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; uploader.current?.abort(); };
  }, []);
  useEffect(() => {
    if (!activeRootID) return;
    const controller = new AbortController();
    listing.current = controller;
    setLoading(true);
    setError('');
    request<Listing>(`files?${query({ root: activeRootID, path, after, limit: '200', ...(publishing ? { video_mappings: '1' } : {}) })}`, { signal: controller.signal })
      .then(value => {
        if (controller.signal.aborted) return;
        setItems(previous => after ? [...previous.filter(item => !value.items.some(next => next.name === item.name)), ...value.items] : value.items);
        setMappings(previous => {
          const current = { ...(after ? previous : {}) };
          for (const item of value.items) delete current[item.name];
          return { ...current, ...value.video_mappings };
        });
        setNext(value.next_after); setMore(value.more);
      })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => {
      controller.abort();
      if (listing.current === controller) listing.current = undefined;
    };
  }, [activeRootID, path, after, revision, publishing]);

  function openLocation(id: string, directory = '.') {
    if (busy || (id === rootID && directory === path)) return;
    listing.current?.abort();
    setRootID(id);
    setPath(directory);
    setLoading(Boolean(id));
    setError('');
    setAfter('');
    setNext('');
    setMore(false);
    setItems([]);
    setMappings({});
    setShareTarget(undefined);
    setSelected([]);
    setFilter('');
    setNotice('');
  }

  const mount = volume?.locations.find(location => location.root_id === rootID)?.path ?? '';
  const displayedPath = root ? volumePath(mount, path) : volumeDirectory;

  function openVolume(target: Volume, directory = '.') {
    if (busy) return;
    const location = volumeLocation(target, directory);
    setVolumeID(target.id);
    setVolumeDirectory(directory);
    openLocation(location?.rootID ?? '', location?.relative ?? '.');
  }

  function navigate(directory: string) {
    if (volume) openVolume(volume, directory);
    else if (root) openLocation(root.id, directory);
  }

  function goToLocations() {
    if (busy) return;
    setVolumeID('');
    setVolumeDirectory('.');
    openLocation('');
  }

  function goBack() {
    if (displayedPath === '.') goToLocations();
    else navigate(parentOf(displayedPath));
  }

  function refresh() {
    listing.current?.abort();
    setAfter('');
    setSelected([]);
    setRevision(value => value + 1);
  }
  function editShare(item?: Entry) {
    setShareTarget({
      kind: !item || item.directory ? 'folder' : shareImage.test(item.name) ? 'image' : 'video',
      root: rootID,
      path: item ? join(path, item.name) : path,
      name: item?.name ?? (path === '.' ? root?.label || rootID : path.split('/').at(-1) ?? path),
      version: item?.version ?? '',
    });
  }
  function toggle(name: string) { setSelected(previous => previous.includes(name) ? previous.filter(value => value !== name) : [...previous, name]); }
  function openModal(value: typeof modal) { setError(''); operationKey.current = crypto.randomUUID(); setModal(value); }
  function sortBy(value: typeof sort) { if (value === sort) setAscending(current => !current); else { setSort(value); setAscending(true); } }
  const can = (permission: string) => !!root && !root.read_only && root.permissions.includes(permission);
  const chosen = items.filter(item => selected.includes(item.name));
  const collator = new Intl.Collator(language, { numeric: true });
  const dateFormat = new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' });
  const visible = items.filter(item => item.name.toLocaleLowerCase(language).includes(filter.toLocaleLowerCase(language))).sort((a, b) => {
    if (a.directory !== b.directory) return a.directory ? -1 : 1;
    const value = sort === 'name' ? collator.compare(a.name, b.name) : sort === 'date' ? a.modified_ms - b.modified_ms : a.size - b.size;
    return ascending ? value : -value;
  });
  async function makeFolder(event: FormEvent) {
    event.preventDefault(); if (!root || busy) return;
    setBusy(true); setError('');
    try {
      if (!folderName.trim() || folderName.includes('/') || folderName.includes('\\')) { setError('invalid_path'); setBusy(false); return; }
      await post('directories', { root_id: root.id, path: join(path, folderName) });
      setModal(''); setFolderName(''); setNotice('created'); refresh();
    } catch (error) { setError(reason(error)); }
    finally { setBusy(false); }
  }
  async function submit(kind: 'delete' | 'copy', destination = '.') {
    if (!root || busy) return;
    setBusy(true); setError('');
    const accepted: string[] = [];
    try {
      for (const item of chosen) {
        await post(kind === 'copy' ? 'file-copies' : 'file-deletions', {
          root_id: root.id, source_path: join(path, item.name), source_version: item.version,
          ...(kind === 'copy' ? { target_parent: destination, target_name: item.name } : {}),
        }, undefined, `${operationKey.current}-${item.version}`);
        accepted.push(item.name);
      }
      setNotice(kind === 'copy' ? 'copied' : 'deleted');
    } catch (error) { setError(reason(error)); }
    finally {
      setSelected(previous => previous.filter(name => !accepted.includes(name))); setModal(''); setBusy(false);
    }
  }
  async function startUpload() {
    const current = batch.current; if (!current || upload?.active) return;
    const controller = new AbortController(); uploader.current = controller;
    setUpload({ name: current.sources[0]?.file.name ?? '', sent: 0, total: 0, active: true, error: '' });
    try {
      await uploadSources(current.sources, current.root, current.directory, controller.signal, (name, sent, total) => {
        if (mounted.current && uploader.current === controller) setUpload({ name, sent, total, active: true, error: '' });
      });
      if (mounted.current && uploader.current === controller) { setUpload(undefined); batch.current = undefined; setNotice('uploadComplete'); refresh(); }
    } catch (error) {
      if (mounted.current && uploader.current === controller) setUpload(previous => previous ? { ...previous, active: false, error: controller.signal.aborted ? 'cancelled' : reason(error) } : undefined);
    }
  }
  async function stopUpload() {
    uploader.current?.abort();
    const current = batch.current;
    if (!current) return;
    let error = '';
    for (const source of current.sources) if (source.id) {
      try { await post(`uploads/${source.id}/cancel`, {}); } catch (failure) { error = reason(failure); }
    }
    if (!mounted.current) return;
    if (error) setUpload(previous => previous ? { ...previous, active: false, error } : undefined);
    else { setUpload(undefined); batch.current = undefined; refresh(); }
  }
  const feedback = <>
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {notice ? <div className="notice" role="status"><Check size={17} />{t(notice)}<button className="icon-button" aria-label={t('close')} onClick={() => setNotice('')}><X size={15} /></button></div> : null}
    {upload ? <div className="upload-progress"><div><strong>{t('uploadActive', { name: upload.name })}</strong><span>{bytes(upload.sent)} / {bytes(upload.total)}</span></div><progress max={Math.max(upload.total, 1)} value={upload.sent} />
      {upload.error ? <><ErrorMessage code={upload.error} t={t} /><p className="muted">{t('uploadInterrupted')}</p></> : null}
      <div className="upload-actions">{!upload.active ? <button className="button" onClick={() => startUpload()}>{t('uploadRetry')}</button> : null}<button className="text-button" onClick={() => stopUpload()}>{t('uploadStop')}</button></div>
    </div> : null}
  </>;

  if (!root) {
    const locations = volume
      ? volumeDirectories(volume, volumeDirectory).sort(collator.compare).map(name => ({ id: name, label: name, isVolume: false, open: () => openVolume(volume, join(volumeDirectory, name)) }))
      : volumes
        ? volumes.map(item => ({ id: item.id, label: item.label, isVolume: true, open: () => openVolume(item) }))
        : roots.map(item => ({ id: item.id, label: item.label || item.id, isVolume: false, open: () => openLocation(item.id) }));
    return <section className="file-page">
      {feedback}
      {volume ? <div className="location-row">
        <button type="button" className="icon-button" disabled={busy} aria-label={t('back')} onClick={goBack}><ArrowLeft size={19} /></button>
        <Breadcrumb root={volume.label} path={volumeDirectory} navigate={navigate} onHome={goToLocations} disabled={busy} t={t} />
      </div> : null}
      {locations.length ? <ul className="mapped-locations" aria-label={t('locations')}>
        {locations.map(location => <li key={location.id}>
          <button type="button" disabled={busy} onClick={location.open}>
            {location.isVolume ? <HardDrive className="folder-icon" size={22} aria-hidden="true" /> : <Folder className="folder-icon" size={22} aria-hidden="true" />}
            <span>{location.label}</span>
            <ChevronRight size={17} aria-hidden="true" />
          </button>
        </li>)}
      </ul> : <Empty>{t('noRoots')}</Empty>}
    </section>;
  }

  const allVisibleSelected = visible.length > 0 && visible.every(item => selected.includes(item.name));
  return <section className="file-page">
    <div className="location-row">
      <button type="button" className="icon-button" disabled={busy} aria-label={t('back')} onClick={goBack}><ArrowLeft size={19} /></button>
      <Breadcrumb root={volume?.label || root.label || root.id} path={displayedPath} navigate={navigate} onHome={goToLocations} disabled={busy} t={t} />
    </div>
    <div className="toolbar"><label className="search"><Search size={17} /><input type="search" placeholder={t('search')} value={filter} onChange={event => setFilter(event.target.value)} /></label><div className="toolbar-actions">
      <button className="primary" disabled={!can('upload') || !!upload} onClick={() => input.current?.click()}><UploadIcon size={17} />{t('upload')}</button>
      <button className="button" disabled={!can('upload')} onClick={() => openModal('folder')}><FolderPlus size={17} />{t('newFolder')}</button>
      {sharing ? <button className="button" disabled={busy} onClick={() => editShare()}><Share2 size={17} />{t('file_share_this_folder')}</button> : null}
      <button className="icon-button refresh-button" aria-label={t('refresh')} disabled={loading || busy} onClick={refresh}><RotateCw size={17} className={loading ? 'spin' : ''} /></button>
    </div></div>
    <input ref={input} type="file" multiple hidden onChange={event => {
      const files = Array.from(event.target.files ?? []); event.target.value = '';
      if (!files.length || batch.current) return;
      batch.current = { root: rootID, directory: path, sources: files.map(file => ({ file, key: crypto.randomUUID() })) };
      void startUpload();
    }} />
    {can('upload') ? <p className="upload-note">{t('uploadHint')}</p> : null}
    {feedback}
    <div className="selection-row"><span>{t(selected.length ? 'selected' : 'listed', { count: selected.length || items.length })}</span>{selected.length ? <div><button className="text-button" disabled={busy} onClick={() => setSelected([])}>{t('clearSelection')}</button><button className="button" disabled={busy || !can('copy') || !can('jobs')} onClick={() => openModal('copy')}><Copy size={15} />{t('copy')}</button><button className="button danger-text" disabled={busy || !can('delete') || !can('jobs')} onClick={() => openModal('delete')}><Trash2 size={15} />{t('delete')}</button></div> : null}</div>
    <div className="file-table-wrap"><table className={sharing ? "file-table with-share-actions" : "file-table"}><thead><tr><th className="checkbox-cell"><input type="checkbox" aria-label={t('selectAll')} checked={allVisibleSelected} onChange={() => setSelected(allVisibleSelected ? [] : visible.map(item => item.name))} /></th>
      {(['name', 'date', 'size'] as const).map(value => <th key={value} className={`column-${value}`} aria-sort={sort === value ? ascending ? 'ascending' : 'descending' : 'none'}><button onClick={() => sortBy(value)}>{t(value)}{sort === value ? <ChevronDown size={13} className={ascending ? 'ascending' : ''} /> : null}</button></th>)}<th className="action-cell" /></tr></thead><tbody>
      {visible.map(item => <tr key={item.name} className={selected.includes(item.name) ? 'is-selected' : ''}><td className="checkbox-cell"><input type="checkbox" aria-label={t('select', { name: item.name })} checked={selected.includes(item.name)} onChange={() => toggle(item.name)} /></td><td className="column-name"><div className="filename">{item.directory ? <Folder className="folder-icon" size={22} /> : <File className="file-icon" size={21} />}{item.directory ? <button onClick={() => navigate(join(displayedPath, item.name))}>{item.name}</button> : <a href={fileURL(rootID, join(path, item.name), item.version)} download>{item.name}</a>}{Object.hasOwn(mappings, item.name) ? <span className="file-mapping">{t(mappings[item.name].current ? 'file_share_mapped' : 'file_share_previous')}</span> : null}</div></td><td className="column-date">{dateFormat.format(item.modified_ms)}</td><td className="column-size">{item.directory ? '—' : bytes(item.size)}</td><td className="action-cell">{sharing && (item.directory || shareImage.test(item.name) || publishing && /\.(?:mov|mp4)$/i.test(item.name)) ? <button type="button" className="icon-button" title={t('file_share')} aria-label={t('file_share_named', { name: item.name })} onClick={() => editShare(item)}><Share2 size={17} /></button> : null}{!item.directory && root.permissions.includes('read') ? <a className="icon-button" href={fileURL(rootID, join(path, item.name), item.version)} download aria-label={t('download')}><Download size={17} /></a> : null}</td></tr>)}
    </tbody></table>
      {loading && !items.length ? <Empty loading>{t('loading')}</Empty> : !error && !visible.length ? <Empty>{t(filter ? 'noMatch' : 'empty')}</Empty> : null}
    </div>
    {more ? <div className="load-more"><button className="button" disabled={loading} onClick={() => setAfter(next)}>{loading ? <LoaderCircle className="spin" size={16} /> : null}{t(loading ? 'loading' : 'loadMore')}</button></div> : null}
    {shareTarget ? <FileShareDialog target={shareTarget} t={t} language={language} onClose={() => setShareTarget(undefined)} onChanged={refresh} /> : null}
    {modal === 'folder' ? <Modal title={t('newFolder')} t={t} busy={busy} onClose={() => setModal('')}><form onSubmit={makeFolder}><label className="field">{t('folderName')}<input required autoComplete="off" value={folderName} maxLength={255} onChange={event => setFolderName(event.target.value)} /></label>{error ? <ErrorMessage code={error} t={t} /> : null}<div className="modal-actions"><button type="button" className="button" disabled={busy} onClick={() => setModal('')}>{t('cancel')}</button><button className="primary" disabled={busy}>{t(busy ? 'busy' : 'create')}</button></div></form></Modal> : null}
    {modal === 'delete' ? <Modal title={t('deleteTitle')} t={t} busy={busy} onClose={() => setModal('')}><p className="modal-description">{t('deleteHint')}</p><ul className="name-list">{chosen.map(item => <li key={item.name}>{item.name}</li>)}</ul><div className="modal-actions"><button className="button" disabled={busy} onClick={() => setModal('')}>{t('cancel')}</button><button className="danger" disabled={busy} onClick={() => submit('delete')}>{t(busy ? 'busy' : 'delete')}</button></div></Modal> : null}
    {modal === 'copy' ? <Modal title={t('targetFolder')} t={t} busy={busy} onClose={() => setModal('')}><FolderPicker root={root} initialPath={path} sources={chosen.filter(item => item.directory).map(item => join(path, item.name))} busy={busy} onChoose={destination => submit('copy', destination)} t={t} /></Modal> : null}
  </section>;
}
