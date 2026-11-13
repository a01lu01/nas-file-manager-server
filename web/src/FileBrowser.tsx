import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ArrowLeft, Check, ChevronDown, Copy, Download, File, Folder, FolderPlus, LoaderCircle, RotateCw, Search, Trash2, Upload as UploadIcon, X } from 'lucide-react';
import { bytes, fileURL, join, parentOf, post, query, reason, request, uploadSources, type Entry, type Listing, type Root, type UploadSource } from './api';
import { Breadcrumb, Empty, ErrorMessage, Modal } from './components';
import { FolderPicker } from './FolderPicker';
import type { Language, Translate } from './i18n';

interface UploadBatch { root: string; directory: string; sources: UploadSource[] }

export function FileBrowser({ roots, t, language }: { roots: Root[]; t: Translate; language: Language }) {
  const [rootID, setRootID] = useState(roots[0]?.id ?? '');
  const root = roots.find(root => root.id === rootID);
  const [path, setPath] = useState('.');
  const [items, setItems] = useState<Entry[]>([]);
  const [after, setAfter] = useState('');
  const [next, setNext] = useState('');
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(true);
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
    if (!rootID) { setLoading(false); return; }
    const controller = new AbortController(); setLoading(true); setError('');
    request<Listing>(`files?${query({ root: rootID, path, after, limit: '200' })}`, { signal: controller.signal })
      .then(value => {
        if (controller.signal.aborted) return;
        setItems(previous => after ? [...previous.filter(item => !value.items.some(next => next.name === item.name)), ...value.items] : value.items);
        setNext(value.next_after); setMore(value.more);
      })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [rootID, path, after, revision]);
  function navigate(value: string) { setPath(value); setAfter(''); setItems([]); setSelected([]); setFilter(''); setNotice(''); }
  function refresh() { setAfter(''); setSelected([]); setRevision(value => value + 1); }
  function chooseRoot(id: string) { setRootID(id); navigate('.'); }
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
  if (!root) return <Empty>{t('noRoots')}</Empty>;
  const allVisibleSelected = visible.length > 0 && visible.every(item => selected.includes(item.name));
  return <section className="file-page">
    <div className="page-heading"><h1>{t('files')}</h1><select className="root-select" aria-label={t('locations')} value={rootID} disabled={busy} onChange={event => chooseRoot(event.target.value)}>{roots.map(root => <option key={root.id} value={root.id}>{root.label || root.id}</option>)}</select></div>
    <div className="location-row"><button className="icon-button" disabled={path === '.' || busy} aria-label={t('back')} onClick={() => navigate(parentOf(path))}><ArrowLeft size={19} /></button><Breadcrumb root={root.label || root.id} path={path} navigate={navigate} t={t} /></div>
    <div className="toolbar"><label className="search"><Search size={17} /><input type="search" placeholder={t('search')} value={filter} onChange={event => setFilter(event.target.value)} /></label><div className="toolbar-actions">
      <button className="primary" disabled={!can('upload') || !!upload} onClick={() => input.current?.click()}><UploadIcon size={17} />{t('upload')}</button>
      <button className="button" disabled={!can('upload')} onClick={() => openModal('folder')}><FolderPlus size={17} />{t('newFolder')}</button>
      <button className="icon-button refresh-button" aria-label={t('refresh')} disabled={loading || busy} onClick={refresh}><RotateCw size={17} className={loading ? 'spin' : ''} /></button>
    </div></div>
    <input ref={input} type="file" multiple hidden onChange={event => {
      const files = Array.from(event.target.files ?? []); event.target.value = '';
      if (!files.length || batch.current) return;
      batch.current = { root: rootID, directory: path, sources: files.map(file => ({ file, key: crypto.randomUUID() })) };
      void startUpload();
    }} />
    {can('upload') ? <p className="upload-note">{t('uploadHint')}</p> : null}
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {notice ? <div className="notice" role="status"><Check size={17} />{t(notice)}<button className="icon-button" aria-label={t('close')} onClick={() => setNotice('')}><X size={15} /></button></div> : null}
    {upload ? <div className="upload-progress"><div><strong>{t('uploadActive', { name: upload.name })}</strong><span>{bytes(upload.sent)} / {bytes(upload.total)}</span></div><progress max={Math.max(upload.total, 1)} value={upload.sent} />
      {upload.error ? <><ErrorMessage code={upload.error} t={t} /><p className="muted">{t('uploadInterrupted')}</p></> : null}
      <div className="upload-actions">{!upload.active ? <button className="button" onClick={() => startUpload()}>{t('uploadRetry')}</button> : null}<button className="text-button" onClick={() => stopUpload()}>{t('uploadStop')}</button></div>
    </div> : null}
    <div className="selection-row"><span>{t(selected.length ? 'selected' : 'listed', { count: selected.length || items.length })}</span>{selected.length ? <div><button className="text-button" disabled={busy} onClick={() => setSelected([])}>{t('clearSelection')}</button><button className="button" disabled={busy || !can('copy') || !can('jobs')} onClick={() => openModal('copy')}><Copy size={15} />{t('copy')}</button><button className="button danger-text" disabled={busy || !can('delete') || !can('jobs')} onClick={() => openModal('delete')}><Trash2 size={15} />{t('delete')}</button></div> : null}</div>
    <div className="file-table-wrap"><table className="file-table"><thead><tr><th className="checkbox-cell"><input type="checkbox" aria-label={t('selectAll')} checked={allVisibleSelected} onChange={() => setSelected(allVisibleSelected ? [] : visible.map(item => item.name))} /></th>
      {(['name', 'date', 'size'] as const).map(value => <th key={value} className={`column-${value}`} aria-sort={sort === value ? ascending ? 'ascending' : 'descending' : 'none'}><button onClick={() => sortBy(value)}>{t(value)}{sort === value ? <ChevronDown size={13} className={ascending ? 'ascending' : ''} /> : null}</button></th>)}<th className="action-cell" /></tr></thead><tbody>
      {visible.map(item => <tr key={item.name} className={selected.includes(item.name) ? 'is-selected' : ''}><td className="checkbox-cell"><input type="checkbox" aria-label={t('select', { name: item.name })} checked={selected.includes(item.name)} onChange={() => toggle(item.name)} /></td><td className="column-name"><div className="filename">{item.directory ? <Folder className="folder-icon" size={22} /> : <File className="file-icon" size={21} />}{item.directory ? <button onClick={() => navigate(join(path, item.name))}>{item.name}</button> : <a href={fileURL(rootID, join(path, item.name), item.version)} download>{item.name}</a>}</div></td><td className="column-date">{dateFormat.format(item.modified_ms)}</td><td className="column-size">{item.directory ? '—' : bytes(item.size)}</td><td className="action-cell">{!item.directory && root.permissions.includes('read') ? <a className="icon-button" href={fileURL(rootID, join(path, item.name), item.version)} download aria-label={t('download')}><Download size={17} /></a> : null}</td></tr>)}
    </tbody></table>
      {loading && !items.length ? <Empty loading>{t('loading')}</Empty> : !visible.length ? <Empty>{t(filter ? 'noMatch' : 'empty')}</Empty> : null}
    </div>
    {more ? <div className="load-more"><button className="button" disabled={loading} onClick={() => setAfter(next)}>{loading ? <LoaderCircle className="spin" size={16} /> : null}{t(loading ? 'loading' : 'loadMore')}</button></div> : null}
    {modal === 'folder' ? <Modal title={t('newFolder')} t={t} busy={busy} onClose={() => setModal('')}><form onSubmit={makeFolder}><label className="field">{t('folderName')}<input required autoComplete="off" value={folderName} maxLength={255} onChange={event => setFolderName(event.target.value)} /></label>{error ? <ErrorMessage code={error} t={t} /> : null}<div className="modal-actions"><button type="button" className="button" disabled={busy} onClick={() => setModal('')}>{t('cancel')}</button><button className="primary" disabled={busy}>{t(busy ? 'busy' : 'create')}</button></div></form></Modal> : null}
    {modal === 'delete' ? <Modal title={t('deleteTitle')} t={t} busy={busy} onClose={() => setModal('')}><p className="modal-description">{t('deleteHint')}</p><ul className="name-list">{chosen.map(item => <li key={item.name}>{item.name}</li>)}</ul><div className="modal-actions"><button className="button" disabled={busy} onClick={() => setModal('')}>{t('cancel')}</button><button className="danger" disabled={busy} onClick={() => submit('delete')}>{t(busy ? 'busy' : 'delete')}</button></div></Modal> : null}
    {modal === 'copy' ? <Modal title={t('targetFolder')} t={t} busy={busy} onClose={() => setModal('')}><FolderPicker root={root} initialPath={path} sources={chosen.filter(item => item.directory).map(item => join(path, item.name))} busy={busy} onChoose={destination => submit('copy', destination)} t={t} /></Modal> : null}
  </section>;
}
