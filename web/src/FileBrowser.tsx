import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type FormEvent } from 'react';
import {
  ArrowLeft,
  Check,
  ChevronDown,
  ChevronRight,
  Copy,
  Cpu,
  Download,
  Eye,
  File,
  FileArchive,
  FileCode2,
  FileSpreadsheet,
  FileText,
  Film,
  Folder,
  FolderOpen,
  FolderPlus,
  HardDrive,
  Image,
  Info,
  LayoutGrid,
  List,
  LoaderCircle,
  Move as MoveIcon,
  Music,
  RotateCcw,
  RotateCw,
  Search,
  Share2,
  Trash2,
  Upload as UploadIcon,
  X,
} from 'lucide-react';
import {
  bytes,
  fileURL,
  join,
  parentOf,
  post,
  reason,
  shareImage,
  shareOffice,
  uploadSources,
  type Entry,
  type Job,
  type Listing,
  type Root,
  type UploadSource,
  type Volume,
} from './api';
import { activeVolumes, initialSelectedVolume, volumeLocation } from './volume-paths';
import { Breadcrumb, Empty, ErrorMessage, Modal } from './components';
import { FileShareDialog, type ShareTarget } from './FileShareDialog';
import { FolderPicker } from './FolderPicker';
import type { Language, Translate } from './i18n';
import {
  classifyEntry,
  filterAndSortEntries,
  isInlinePreviewable,
  isMediaDispatchCandidate,
  listVolumeSharedFolders,
  summarizeEntries,
  truncateMiddleName,
  type EntryKind,
  type FileCategory,
} from './files/file-model';
import { affectsFolder, mergePage, PAGE_SIZE, readDirectory, retainSelection, watchFileJobs } from './files/directory-refresh';
import { FilePreviewModal } from './files/FilePreviewModal';
import { MediaDispatchModal } from './files/MediaDispatchModal';
import './files/files.css';

interface UploadBatch { root: string; directory: string; sources: UploadSource[] }
type ViewMode = 'list' | 'grid';

const emptyListing: Listing = { items: [], next_after: '', more: false };
const firstPage = { after: '', depth: 1 };

const CATEGORY_OPTIONS: FileCategory[] = ['all', 'folder', 'image', 'video', 'document', 'archive'];

function ViewToggle({ mode, change, t }: { mode: ViewMode; change: (mode: ViewMode) => void; t: Translate }) {
  return <div className="file-view-toggle" role="group" aria-label={t('fileView')}>
    <button className="icon-button" type="button" aria-label={t('fileListView')} aria-pressed={mode === 'list'} onClick={() => change('list')}><List size={17} /></button>
    <button className="icon-button" type="button" aria-label={t('fileGridView')} aria-pressed={mode === 'grid'} onClick={() => change('grid')}><LayoutGrid size={16} /></button>
  </div>;
}

function KindIcon({ kind, size = 18 }: { kind: EntryKind; size?: number }) {
  if (kind === 'folder') return <Folder size={size} />;
  if (kind === 'image') return <Image size={size} />;
  if (kind === 'video') return <Film size={size} />;
  if (kind === 'audio') return <Music size={size} />;
  if (kind === 'pdf') return <FileText size={size} />;
  if (kind === 'office') return <FileSpreadsheet size={size} />;
  if (kind === 'text') return <FileCode2 size={size} />;
  if (kind === 'archive') return <FileArchive size={size} />;
  return <File size={size} />;
}

export function FileBrowser({
  roots,
  volumes,
  selectedVolumeID,
  volumeSwitchTick = 0,
  onVolumeChange,
  t,
  language,
}: {
  roots: Root[];
  volumes?: Volume[];
  selectedVolumeID?: string;
  volumeSwitchTick?: number;
  onVolumeChange?: (id: string) => void;
  t: Translate;
  language: Language;
}) {
  const usableVolumes = useMemo(() => activeVolumes(volumes), [volumes]);
  const [internalVolumeID, setInternalVolumeID] = useState(
    () => (selectedVolumeID && usableVolumes.some(item => item.id === selectedVolumeID)
      ? selectedVolumeID
      : initialSelectedVolume(volumes)?.id) ?? '',
  );
  const volumeID = selectedVolumeID && usableVolumes.some(item => item.id === selectedVolumeID)
    ? selectedVolumeID
    : internalVolumeID;
  const volume = usableVolumes.find(item => item.id === volumeID) ?? usableVolumes[0];

  const [viewMode, setViewMode] = useState<ViewMode>(() => {
    try { return localStorage.getItem('nfm-server-file-view-v1') === 'grid' ? 'grid' : 'list'; }
    catch { return 'list'; }
  });
  function changeViewMode(mode: ViewMode) {
    setViewMode(mode);
    try { localStorage.setItem('nfm-server-file-view-v1', mode); } catch { /* Preference storage is optional. */ }
  }

  const [volumeDirectory, setVolumeDirectory] = useState('.');
  const [rootID, setRootID] = useState(() => (volume ? volumeLocation(volume, '.')?.rootID ?? '' : ''));
  const root = roots.find(item => item.id === rootID);
  const activeRootID = root?.id;
  const [path, setPath] = useState(() => (volume && volumeLocation(volume, '.')?.relative) || '.');
  const [contents, setContents] = useState<Listing>(emptyListing);
  const { items, video_mappings: mappings = {}, next_after: next, more } = contents;
  const folder = useMemo(() => ({ root: activeRootID ?? '', path }), [activeRootID, path]);
  const currentFolder = useRef(folder);
  const fileJobs = useRef<ReturnType<typeof watchFileJobs>>();
  const [shareTarget, setShareTarget] = useState<ShareTarget>();
  const [previewItem, setPreviewItem] = useState<Entry>();
  const [mediaDispatchEntries, setMediaDispatchEntries] = useState<Entry[]>();
  const sharing = root?.video_sharing === true;
  const publishing = sharing && root?.video_publishing === true;
  const [page, setPage] = useState(firstPage);
  const [listError, setListError] = useState('');
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [filter, setFilter] = useState('');
  const [category, setCategory] = useState<FileCategory>('all');
  const [selected, setSelected] = useState(() => new Map<string, string>());
  const [modal, setModal] = useState<'folder' | 'delete' | 'copy' | 'move' | ''>('');
  const [folderName, setFolderName] = useState('');
  const [busy, setBusy] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const dragDepth = useRef(0);
  const [sort, setSort] = useState<'name' | 'date' | 'size'>('name');
  const [ascending, setAscending] = useState(true);
  const [upload, setUpload] = useState<{ name: string; sent: number; total: number; active: boolean; error: string }>();
  const listing = useRef<AbortController>();
  const uploader = useRef<AbortController>();
  const batch = useRef<UploadBatch>();
  const input = useRef<HTMLInputElement>(null);
  const mounted = useRef(true);
  const operationKey = useRef('');
  const handledSwitchTick = useRef(volumeSwitchTick);

  useLayoutEffect(() => { currentFolder.current = folder; }, [folder]);

  const refresh = useCallback(() => {
    if (!currentFolder.current.root) return;
    listing.current?.abort();
    setPage(previous => ({ after: '', depth: previous.depth }));
  }, []);

  useEffect(() => {
    mounted.current = true;
    const monitor = watchFileJobs(jobs => {
      const here = currentFolder.current;
      if (jobs.some(job => affectsFolder(job, here))) refresh();
      const problem = jobs.find(job => job.state !== 'succeeded' && job.request.root_id === here.root
        && (parentOf(job.request.source_path) === here.path || affectsFolder(job, here)));
      if (problem) {
        setError(previous => previous || problem.error_code || problem.state);
        setNotice('');
      }
    });
    fileJobs.current = monitor;
    return () => {
      mounted.current = false;
      uploader.current?.abort();
      monitor.stop();
      fileJobs.current = undefined;
    };
  }, [refresh]);

  useEffect(() => {
    if (volumeSwitchTick === handledSwitchTick.current) return;
    handledSwitchTick.current = volumeSwitchTick;
    if (!volume) return;
    listing.current?.abort();
    const location = volumeLocation(volume, '.');
    setVolumeDirectory('.');
    setRootID(location?.rootID ?? '');
    setPath(location?.relative ?? '.');
    setLoading(Boolean(location?.rootID));
    setError('');
    setPage({ ...firstPage });
    setContents(emptyListing);
    setListError('');
    setModal('');
    setShareTarget(undefined);
    setPreviewItem(undefined);
    setMediaDispatchEntries(undefined);
    setSelected(new Map());
    setFilter('');
    setCategory('all');
    setNotice('');
  }, [volumeSwitchTick, volume]);

  useEffect(() => {
    if (!folder.root) return;
    const controller = new AbortController();
    listing.current = controller;
    setLoading(true);
    setListError('');
    readDirectory(folder, page, publishing, controller.signal)
      .then(value => {
        if (controller.signal.aborted || currentFolder.current !== folder) return;
        setContents(previous => page.after ? mergePage(previous, value) : value);
        setSelected(previous => retainSelection(previous, value, Boolean(page.after)));
      })
      .catch(failure => { if (!controller.signal.aborted) setListError(reason(failure)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => {
      controller.abort();
      if (listing.current === controller) listing.current = undefined;
    };
  }, [folder, page, publishing]);

  function openLocation(id: string, directory = '.') {
    if (busy || (id === rootID && directory === path)) return;
    listing.current?.abort();
    setRootID(id);
    setPath(directory);
    setLoading(Boolean(id));
    setError('');
    setPage({ ...firstPage });
    setContents(emptyListing);
    setListError('');
    setModal('');
    setShareTarget(undefined);
    setPreviewItem(undefined);
    setMediaDispatchEntries(undefined);
    setSelected(new Map());
    setFilter('');
    setCategory('all');
    setNotice('');
  }

  // A location can start inside a root. Keep the virtual breadcrumb separate
  // from the source path used for file operations.
  const displayedPath = volume ? volumeDirectory : path;

  function openVolume(target: Volume, directory = '.') {
    if (busy) return;
    const location = volumeLocation(target, directory);
    setInternalVolumeID(target.id);
    onVolumeChange?.(target.id);
    setVolumeDirectory(directory);
    openLocation(location?.rootID ?? '', location?.relative ?? '.');
  }

  function navigate(directory: string) {
    if (volume) openVolume(volume, directory);
    else if (root) openLocation(root.id, directory);
  }

  function goToVolumeRoot() {
    if (busy) return;
    if (volume) {
      openVolume(volume, '.');
    } else {
      setVolumeDirectory('.');
      openLocation('');
    }
  }

  function goBack() {
    if (displayedPath !== '.') navigate(parentOf(displayedPath));
  }

  function openMediaDispatch(entries: Entry[]) {
    setError('');
    setMediaDispatchEntries(entries);
  }

  function editShare(item?: Entry) {
    setShareTarget({
      kind: !item || item.directory ? 'folder' : shareImage.test(item.name) ? 'image' : shareOffice.test(item.name) ? 'office' : /\.(?:mov|mp4)$/i.test(item.name) ? 'video' : 'file',
      root: rootID,
      path: item ? join(path, item.name) : path,
      name: item?.name ?? (path === '.' ? root?.label || rootID : path.split('/').at(-1) ?? path),
      version: item?.version ?? '',
      size: item && !item.directory ? item.size : undefined,
    });
  }

  function toggle(item: Entry) {
    setSelected(previous => {
      const next = new Map(previous);
      if (next.has(item.name)) next.delete(item.name);
      else next.set(item.name, item.version);
      return next;
    });
  }
  function openModal(value: typeof modal) { setError(''); operationKey.current = crypto.randomUUID(); setModal(value); }
  function sortBy(value: typeof sort) { if (value === sort) setAscending(current => !current); else { setSort(value); setAscending(true); } }
  const can = (permission: string) => !!root && !root.read_only && root.permissions.includes(permission);
  const canDispatchVideo = Boolean(root?.capabilities?.includes('media.verification.manage'));
  const canDispatchHeif = Boolean(root?.capabilities?.includes('media.heif_export'));
  const canDispatchMedia = canDispatchVideo || canDispatchHeif;
  const chosen = items.filter(item => selected.has(item.name));
  const selectedTotalBytes = chosen.reduce((sum, item) => sum + (item.directory ? 0 : item.size), 0);
  const dateFormat = useMemo(() => new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }), [language]);
  const gridDateFormat = useMemo(() => new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'short' }), [language]);
  const numbers = useMemo(() => new Intl.NumberFormat(language), [language]);

  const visible = useMemo(() => filterAndSortEntries(items, {
    query: filter,
    category,
    sort,
    ascending,
    language,
  }), [items, filter, category, sort, ascending, language]);

  const entrySummary = useMemo(() => summarizeEntries(items), [items]);

  async function makeFolder(event: FormEvent) {
    event.preventDefault(); if (!root || busy) return;
    setBusy(true); setError('');
    try {
      if (!folderName.trim() || folderName.includes('/') || folderName.includes('\\')) { setError('invalid_path'); setBusy(false); return; }
      await post('directories', { root_id: root.id, path: join(path, folderName) });
      if (currentFolder.current === folder) {
        setModal(''); setFolderName(''); setNotice('created'); refresh();
      }
    } catch (failure) { if (currentFolder.current === folder) setError(reason(failure)); }
    finally { setBusy(false); }
  }

  async function submit(kind: 'delete' | 'copy' | 'move', destination = '.') {
    if (!root || busy) return;
    setBusy(true); setError('');
    const accepted = new Set<string>();
    const jobs: Job[] = [];
    const endpoint = { copy: 'file-copies', move: 'file-moves', delete: 'file-deletions' }[kind];
    try {
      for (const item of chosen) {
        const job = await post<Job>(endpoint, {
          root_id: root.id, source_path: join(path, item.name), source_version: item.version,
          ...(kind !== 'delete' ? { target_parent: destination, target_name: item.name } : {}),
        }, undefined, `${operationKey.current}-${item.version}`);
        accepted.add(item.name);
        jobs.push(job);
      }
      if (currentFolder.current === folder) setNotice({ copy: 'copied', move: 'moved', delete: 'deleted' }[kind]);
    } catch (failure) {
      if (currentFolder.current === folder) setError(reason(failure));
    } finally {
      // Earlier jobs still run if the server rejects a later item in the batch.
      fileJobs.current?.track(jobs);
      if (currentFolder.current === folder) {
        setSelected(previous => new Map([...previous].filter(([name]) => !accepted.has(name))));
        setModal('');
      }
      setBusy(false);
    }
  }

  function queueUploadFiles(files: File[]) {
    if (!rootID || !files.length || batch.current || !can('upload')) return;
    batch.current = { root: rootID, directory: path, sources: files.map(file => ({ file, key: crypto.randomUUID() })) };
    void startUpload();
  }

  function viewingUpload(current: UploadBatch) {
    return currentFolder.current.root === current.root && currentFolder.current.path === current.directory;
  }

  async function startUpload() {
    const current = batch.current; if (!current || upload?.active) return;
    const controller = new AbortController(); uploader.current = controller;
    setUpload({ name: current.sources[0]?.file.name ?? '', sent: 0, total: 0, active: true, error: '' });
    try {
      await uploadSources(current.sources, current.root, current.directory, controller.signal, (name, sent, total) => {
        if (mounted.current && uploader.current === controller) setUpload({ name, sent, total, active: true, error: '' });
      });
      if (mounted.current && uploader.current === controller) {
        setUpload(undefined);
        batch.current = undefined;
        if (viewingUpload(current)) setNotice('uploadComplete');
      }
    } catch (failure) {
      if (mounted.current && uploader.current === controller) setUpload(previous => previous ? { ...previous, active: false, error: controller.signal.aborted ? 'cancelled' : reason(failure) } : undefined);
    } finally {
      // A failed upload batch may already have committed earlier files.
      if (mounted.current && uploader.current === controller && !controller.signal.aborted && viewingUpload(current)) refresh();
    }
  }

  async function stopUpload() {
    uploader.current?.abort();
    const current = batch.current;
    if (!current) return;
    let errCode = '';
    for (const source of current.sources) if (source.id) {
      try { await post(`uploads/${source.id}/cancel`, {}); } catch (failure) { errCode = reason(failure); }
    }
    if (!mounted.current) return;
    if (errCode) setUpload(previous => previous ? { ...previous, active: false, error: errCode } : undefined);
    else { setUpload(undefined); batch.current = undefined; }
    if (viewingUpload(current)) refresh();
  }

  const canUploadHere = Boolean(root && can('upload'));
  function onDragEnter(event: DragEvent<HTMLDivElement>) {
    if (!canUploadHere || !event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    dragDepth.current += 1;
    setDragOver(true);
  }
  function onDragOver(event: DragEvent<HTMLDivElement>) {
    if (!canUploadHere || !event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = 'copy';
  }
  function onDragLeave(event: DragEvent<HTMLDivElement>) {
    if (!canUploadHere || !event.dataTransfer.types.includes('Files')) return;
    event.preventDefault();
    dragDepth.current = Math.max(0, dragDepth.current - 1);
    if (dragDepth.current === 0) setDragOver(false);
  }
  function onDrop(event: DragEvent<HTMLDivElement>) {
    if (!canUploadHere) return;
    event.preventDefault();
    dragDepth.current = 0;
    setDragOver(false);
    const files = Array.from(event.dataTransfer.files ?? []);
    queueUploadFiles(files);
  }

  const feedback = <>
    {listError ? <ErrorMessage code={listError} t={t} /> : null}
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {notice ? <div className="notice" role="status"><Check size={17} />{t(notice)}<button className="icon-button" aria-label={t('close')} onClick={() => setNotice('')}><X size={15} /></button></div> : null}
    {upload ? <div className="upload-progress"><div><strong>{t('uploadActive', { name: upload.name })}</strong><span>{bytes(upload.sent)} / {bytes(upload.total)}</span></div><progress max={Math.max(upload.total, 1)} value={upload.sent} />
      {upload.error ? <><ErrorMessage code={upload.error} t={t} /><p className="muted">{t('uploadInterrupted')}</p></> : null}
      <div className="upload-actions">{!upload.active ? <button className="button" onClick={() => startUpload()}>{t('uploadRetry')}</button> : null}<button className="text-button" onClick={() => stopUpload()}>{t('uploadStop')}</button></div>
    </div> : null}
  </>;

  // 卷根或虚拟目录层：直接展示该卷下的共享文件夹
  if (!root) {
    const shareCards = volume
      ? listVolumeSharedFolders(volume, volumeDirectory, roots)
      : roots.map(item => ({ name: item.label || item.id, mountPath: item.id, root: item, isDirectRoot: true }));

    const filteredShares = filter.trim()
      ? shareCards.filter(card => card.name.toLocaleLowerCase(language).includes(filter.trim().toLocaleLowerCase(language)))
      : shareCards;

    const writableShares = shareCards.filter(card => card.root && !card.root.read_only && card.root.permissions.includes('write')).length;
    const shareableShares = shareCards.filter(card => card.root?.video_sharing).length;

    const openShareCard = (card: typeof shareCards[number]) => {
      if (volume) openVolume(volume, card.mountPath);
      else if (card.root) openLocation(card.root.id);
    };

    return <section className="files-page">
      <section className="files-hero">
        <div className="files-hero-intro">
          <div className="files-hero-heading">
            <HardDrive size={20} />
            <h2>{t('filesHeroTitle')}</h2>
            {volume ? <span className="files-hero-pill">{volume.label || volume.id}</span> : null}
          </div>
          <p className="files-hero-desc">{t('filesHeroDesc')}</p>
        </div>
        <div className="files-hero-right">
          <div className="files-kpi-grid">
            <div className="files-kpi">
              <span className="files-kpi-label">{t('filesKpiVolume')}</span>
              <strong className="files-kpi-value" title={volume?.label || '—'}>{volume?.label || '—'}</strong>
            </div>
            <div className="files-kpi is-brand">
              <span className="files-kpi-label">{t('filesKpiShares')}</span>
              <strong className="files-kpi-value">{numbers.format(shareCards.length)}</strong>
            </div>
            <div className="files-kpi is-ok">
              <span className="files-kpi-label">{t('filesKpiWritable')}</span>
              <strong className="files-kpi-value">{numbers.format(writableShares)}</strong>
            </div>
            <div className="files-kpi">
              <span className="files-kpi-label">{t('filesKpiShareable')}</span>
              <strong className="files-kpi-value">{numbers.format(shareableShares)}</strong>
            </div>
          </div>
        </div>
      </section>

      {feedback}

      <div className="files-card">
        {volume ? <div className="files-address-bar">
          {volumeDirectory !== '.' ? <button type="button" className="icon-button files-nav-back" disabled={busy} aria-label={t('back')} onClick={goBack}>
            <ArrowLeft size={16} />
          </button> : null}
          <Breadcrumb root={volume.label || volume.id} path={volumeDirectory} navigate={navigate} onHome={goToVolumeRoot} disabled={busy} t={t} />
        </div> : null}
        <div className="files-toolbar">
          <div className="files-toolbar-left">
            <label className="files-search-box">
              <Search size={15} />
              <input
                type="search"
                placeholder={t('search')}
                value={filter}
                onChange={event => setFilter(event.target.value)}
              />
              {filter ? <button
                type="button"
                className="icon-button files-search-clear"
                aria-label={t('filesResetFilter')}
                onClick={() => setFilter('')}
              >
                <X size={14} />
              </button> : null}
            </label>
          </div>
          <div className="files-toolbar-right">
            <ViewToggle mode={viewMode} change={changeViewMode} t={t} />
          </div>
        </div>

        {!shareCards.length ? <Empty>{t('noRoots')}</Empty>
          : !filteredShares.length ? <div className="files-empty-filtered">
            <p>{t('noMatch')}</p>
            <button type="button" className="button" onClick={() => setFilter('')}>
              <RotateCcw size={14} />
              {t('filesResetFilter')}
            </button>
          </div>
          : viewMode === 'grid' ? <ul className="files-share-grid" aria-label={t('locations')}>
            {filteredShares.map(card => {
              const writable = Boolean(card.root && !card.root.read_only && (card.root.permissions.includes('write') || card.root.permissions.includes('upload')));
              return <li key={card.mountPath}>
                <button type="button" className="files-share-card" disabled={busy} onClick={() => openShareCard(card)}>
                  <span className="files-kind-icon is-large is-folder"><FolderOpen size={26} /></span>
                  <span className="files-share-card-meta">
                    <span className="files-share-card-title">{card.name}</span>
                    {card.root ? <span className="files-share-card-tags">
                      <span className={`files-mini-tag ${writable ? 'is-ok' : 'is-warn'}`}>
                        {t(writable ? 'filesPermReadWrite' : 'filesPermReadOnly')}
                      </span>
                      {card.root.monitoring ? <span className="files-mini-tag is-brand">{t('filesTagMonitored')}</span> : null}
                      {card.root.video_sharing ? <span className="files-mini-tag">{t('filesTagShareable')}</span> : null}
                    </span> : null}
                  </span>
                  <ChevronRight size={17} aria-hidden="true" />
                </button>
              </li>;
            })}
          </ul> : <div className="files-table-wrap">
            <table className="files-table">
              <thead>
                <tr>
                  <th>{t('name')}</th>
                  <th>{t('shares_col_rules')}</th>
                  <th className="files-col-center">{t('filesColActions')}</th>
                </tr>
              </thead>
              <tbody>
                {filteredShares.map(card => {
                  const writable = Boolean(card.root && !card.root.read_only && (card.root.permissions.includes('write') || card.root.permissions.includes('upload')));
                  return <tr key={card.mountPath}>
                    <td data-label={t('name')}>
                      <div className="files-name-cell">
                        <span className="files-kind-icon is-folder"><FolderOpen size={18} /></span>
                        <button type="button" className="files-name-btn" disabled={busy} onClick={() => openShareCard(card)}>
                          {card.name}
                        </button>
                      </div>
                    </td>
                    <td data-label={t('shares_col_rules')}>
                      {card.root ? <div className="files-share-card-tags">
                        <span className={`files-mini-tag ${writable ? 'is-ok' : 'is-warn'}`}>
                          {t(writable ? 'filesPermReadWrite' : 'filesPermReadOnly')}
                        </span>
                        {card.root.monitoring ? <span className="files-mini-tag is-brand">{t('filesTagMonitored')}</span> : null}
                        {card.root.video_sharing ? <span className="files-mini-tag">{t('filesTagShareable')}</span> : null}
                      </div> : <span className="muted">—</span>}
                    </td>
                    <td data-label={t('filesColActions')} className="files-col-center">
                      <button type="button" className="button" disabled={busy} onClick={() => openShareCard(card)}>
                        {t('filesActionPreview')}
                        <ChevronRight size={14} />
                      </button>
                    </td>
                  </tr>;
                })}
              </tbody>
            </table>
          </div>}

        <div className="files-footer">
          <div className="files-footer-meta">
            <span>{t('listed', { count: filteredShares.length })}</span>
          </div>
        </div>
      </div>
    </section>;
  }

  const allVisibleSelected = visible.length > 0 && visible.every(item => selected.has(item.name));
  const selectAll = <input type="checkbox" aria-label={t('selectAll')} checked={allVisibleSelected} onChange={() => setSelected(allVisibleSelected ? new Map() : new Map(visible.map(item => [item.name, item.version])))} />;
  const selectionInput = (item: Entry) => <input type="checkbox" aria-label={t('select', { name: item.name })} checked={selected.has(item.name)} onChange={() => toggle(item)} />;
  const openEntry = (item: Entry) => {
    if (item.directory) {
      navigate(join(displayedPath, item.name));
    } else {
      setPreviewItem(item);
    }
  };
  const entryMapping = (item: Entry) => Object.hasOwn(mappings, item.name)
    ? <span className="files-mini-tag is-brand">{t(mappings[item.name].current ? 'file_share_mapped' : 'file_share_previous')}</span>
    : null;
  const writableRoot = !root.read_only && (root.permissions.includes('write') || root.permissions.includes('upload'));
  const hasLocalFilters = Boolean(filter || category !== 'all');
  const emptyNode = loading && !items.length
    ? <Empty loading>{t('loading')}</Empty>
    : !listError && !items.length ? <Empty>{t('empty')}</Empty>
    : !listError && !visible.length ? <div className="files-empty-filtered">
      <p>{t('noMatch')}</p>
      <button type="button" className="button" onClick={() => { setFilter(''); setCategory('all'); }}>
        <RotateCcw size={14} />
        {t('filesResetFilter')}
      </button>
    </div> : null;

  return <section className="files-page">
    <section className="files-hero">
      <div className="files-hero-intro">
        <div className="files-hero-heading">
          <FolderOpen size={20} />
          <h2>{t('filesHeroTitle')}</h2>
          {volume ? <span className="files-hero-pill">{volume.label || volume.id}</span> : null}
          <span className={`files-hero-pill ${writableRoot ? 'is-rw' : 'is-ro'}`}>
            {t(writableRoot ? 'filesPermReadWrite' : 'filesPermReadOnly')}
          </span>
        </div>
        <p className="files-hero-desc">{t('filesHeroDesc')}</p>
      </div>
      <div className="files-hero-right">
        <div className="files-kpi-grid">
          <div className="files-kpi">
            <span className="files-kpi-label">{t('filesKpiItems')}</span>
            <strong className="files-kpi-value">{numbers.format(entrySummary.total)}</strong>
          </div>
          <div className="files-kpi is-brand">
            <span className="files-kpi-label">{t('filesKpiFolders')}</span>
            <strong className="files-kpi-value">{numbers.format(entrySummary.folders)}</strong>
          </div>
          <div className="files-kpi is-ok">
            <span className="files-kpi-label">{t('filesKpiFiles')}</span>
            <strong className="files-kpi-value">{numbers.format(entrySummary.files)}</strong>
          </div>
          <div className="files-kpi">
            <span className="files-kpi-label">{t('filesKpiSize')}</span>
            <strong className="files-kpi-value">{bytes(entrySummary.totalBytes)}</strong>
          </div>
        </div>
        <button type="button" className="button files-hero-refresh" aria-label={t('refresh')} disabled={loading || busy} onClick={() => { setError(''); refresh(); }}>
          <RotateCw size={15} className={loading ? 'spin' : undefined} />
          {t('refresh')}
        </button>
      </div>
    </section>

    <input ref={input} type="file" multiple hidden onChange={event => {
      const files = Array.from(event.target.files ?? []); event.target.value = '';
      queueUploadFiles(files);
    }} />

    {feedback}

    <div
      className={`files-card${dragOver ? ' is-drag-over' : ''}`}
      onDragEnter={onDragEnter}
      onDragOver={onDragOver}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
    >
      {dragOver ? <div className="files-drop-overlay" aria-hidden="true">
        <div className="files-drop-box">
          <UploadIcon size={34} />
          <strong>{t('filesDropTitle')}</strong>
          <span>{t('filesDropSub', { folder: displayedPath === '.' ? (root.label || root.id) : displayedPath })}</span>
        </div>
      </div> : null}

      <div className="files-address-bar">
        {displayedPath !== '.' ? <button type="button" className="icon-button files-nav-back" disabled={busy} aria-label={t('back')} onClick={goBack}>
          <ArrowLeft size={16} />
        </button> : null}
        <Breadcrumb
          root={volume?.label || root.label || root.id}
          path={displayedPath}
          navigate={navigate}
          onHome={volume ? goToVolumeRoot : undefined}
          disabled={busy}
          t={t}
        />
      </div>

      <div className="files-toolbar">
        <div className="files-toolbar-left">
          <label className="files-search-box">
            <Search size={15} />
            <input
              type="search"
              placeholder={t('search')}
              value={filter}
              onChange={event => setFilter(event.target.value)}
            />
            {filter ? <button
              type="button"
              className="icon-button files-search-clear"
              aria-label={t('filesResetFilter')}
              onClick={() => setFilter('')}
            >
              <X size={14} />
            </button> : null}
          </label>
          <div className="files-cat-pills" role="group" aria-label={t('fileView')}>
            {CATEGORY_OPTIONS.map(cat => <button
              key={cat}
              type="button"
              className={`files-cat-pill${category === cat ? ' active' : ''}`}
              aria-pressed={category === cat}
              onClick={() => setCategory(cat)}
            >
              {t(`filesCat_${cat}`)}
            </button>)}
          </div>
        </div>
        <div className="files-toolbar-right">
          <button type="button" className="primary" disabled={!can('upload') || !!upload} onClick={() => input.current?.click()}>
            <UploadIcon size={15} />{t('upload')}
          </button>
          <button type="button" className="button" disabled={!can('upload')} onClick={() => openModal('folder')}>
            <FolderPlus size={15} />{t('newFolder')}
          </button>
          {canDispatchMedia ? <button type="button" className="button" disabled={busy || !items.length} onClick={() => openMediaDispatch(items)}>
            <Cpu size={15} />{t('mediaDispatchAction')}
          </button> : null}
          {sharing ? <button type="button" className="button" disabled={busy} onClick={() => editShare()}>
            <Share2 size={15} />{t('file_share_this_folder')}
          </button> : null}
          <ViewToggle mode={viewMode} change={changeViewMode} t={t} />
        </div>
      </div>

      {can('upload') ? <div className="files-upload-hint">
        <Info size={14} />
        <span>{t('uploadHint')}</span>
      </div> : null}

      {selected.size > 0 ? <div className="files-batch-bar">
        <span>{t('filesSelectedSummary', { count: selected.size, size: bytes(selectedTotalBytes) })}</span>
        <div className="files-batch-actions">
          <button type="button" className="text-button" disabled={busy} onClick={() => setSelected(new Map())}>{t('clearSelection')}</button>
          {canDispatchMedia ? <button type="button" className="button" disabled={busy} onClick={() => openMediaDispatch(chosen)}>
            <Cpu size={14} />{t('mediaDispatchAction')}
          </button> : null}
          <button type="button" className="button" disabled={busy || !can('copy') || !can('jobs')} onClick={() => openModal('copy')}>
            <Copy size={14} />{t('copy')}
          </button>
          {root.capabilities?.includes('jobs.move') ? <button type="button" className="button" disabled={busy} onClick={() => openModal('move')}>
            <MoveIcon size={14} />{t('typeMove')}
          </button> : null}
          <button type="button" className="button danger-text" disabled={busy || !can('delete') || !can('jobs')} onClick={() => openModal('delete')}>
            <Trash2 size={14} />{t('delete')}
          </button>
        </div>
      </div> : null}

      {viewMode === 'list' ? (
        visible.length ? <div className="files-table-wrap">
          <table className="files-table">
            <thead>
              <tr>
                <th className="files-checkbox-col">{selectAll}</th>
                {(['name', 'size', 'date'] as const).map(value => (
                  <th
                    key={value}
                    className={value === 'date' ? 'files-col-center' : undefined}
                    aria-sort={sort === value ? (ascending ? 'ascending' : 'descending') : 'none'}
                  >
                    <button type="button" className={`files-sort-btn${sort === value ? ' is-sorted' : ''}`} onClick={() => sortBy(value)}>
                      {t(value)}
                      {sort === value ? <ChevronDown size={13} className={ascending ? 'ascending' : ''} /> : null}
                    </button>
                  </th>
                ))}
                <th className="files-col-center">{t('filesColActions')}</th>
              </tr>
            </thead>
            <tbody>
              {visible.map(item => {
                const kind = classifyEntry(item);
                const previewable = isInlinePreviewable(item);
                const canDownload = !item.directory && root.permissions.includes('read');
                const mediaCandidate = isMediaDispatchCandidate(item, { canVideo: canDispatchVideo, canHeif: canDispatchHeif });
                return <tr key={item.name} className={selected.has(item.name) ? 'is-selected' : ''}>
                  <td className="files-checkbox-col">{selectionInput(item)}</td>
                  <td data-label={t('name')}>
                    <div className="files-name-cell">
                      <span className={`files-kind-icon is-${kind}`}><KindIcon kind={kind} size={18} /></span>
                      <button type="button" className="files-name-btn" onClick={() => openEntry(item)}>{item.name}</button>
                      {entryMapping(item)}
                    </div>
                  </td>
                  <td data-label={t('size')} className="files-num-cell">{item.directory ? '—' : bytes(item.size)}</td>
                  <td data-label={t('date')} className="files-time-cell files-col-center">{dateFormat.format(item.modified_ms)}</td>
                  <td data-label={t('filesColActions')} className="files-actions-cell files-col-center">
                    <div className="files-row-actions">
                      <button
                        type="button"
                        className="button"
                        title={t('filesActionPreview')}
                        disabled={!previewable}
                        onClick={() => previewable && setPreviewItem(item)}
                      >
                        <Eye size={13} />
                        {t('filesActionPreview')}
                      </button>
                      {canDispatchMedia ? <button
                        type="button"
                        className="button"
                        title={t('mediaDispatchAction')}
                        disabled={!mediaCandidate}
                        onClick={() => mediaCandidate && openMediaDispatch([item])}
                      >
                        <Cpu size={13} />
                        {t('mediaDispatchShort')}
                      </button> : null}
                      <button
                        type="button"
                        className="button"
                        title={t('file_share_named', { name: item.name })}
                        disabled={!sharing}
                        onClick={() => editShare(item)}
                      >
                        <Share2 size={13} />
                        {t('filesActionShare')}
                      </button>
                      {canDownload ? <a
                        className="button"
                        href={fileURL(rootID, join(path, item.name), item.version)}
                        download
                        title={t('download')}
                      >
                        <Download size={13} />
                        {t('filesActionDownload')}
                      </a> : <button type="button" className="button" disabled>
                        <Download size={13} />
                        {t('filesActionDownload')}
                      </button>}
                    </div>
                  </td>
                </tr>;
              })}
            </tbody>
          </table>
        </div> : emptyNode
      ) : (
        <>
          <div className="files-grid-bar">
            <label className="files-grid-select-all">{selectAll} {t('selectAll')}</label>
            <div className="file-grid-sort">
              <select aria-label={t('fileSort')} value={sort} onChange={event => sortBy(event.target.value as typeof sort)}>
                {(['name', 'date', 'size'] as const).map(value => <option key={value} value={value}>{t(value)}</option>)}
              </select>
              <button type="button" className="icon-button" aria-label={t(ascending ? 'fileDescending' : 'fileAscending')} onClick={() => setAscending(value => !value)}>
                <ChevronDown size={16} className={ascending ? 'ascending' : ''} />
              </button>
            </div>
          </div>
          {visible.length ? <ul className="files-grid">
            {visible.map(item => {
              const kind = classifyEntry(item);
              const canDownload = !item.directory && root.permissions.includes('read');
              return <li key={item.name} className={`files-grid-item${selected.has(item.name) ? ' is-selected' : ''}`}>
                <div className="files-grid-top">
                  <div className="files-grid-top-left">
                    {selectionInput(item)}
                    {entryMapping(item)}
                  </div>
                  <div className="files-grid-mini-ops">
                    {!item.directory ? <button type="button" className="icon-button" title={t('filesActionPreview')} aria-label={t('filesActionPreview')} onClick={() => setPreviewItem(item)}>
                      <Eye size={15} />
                    </button> : null}
                    {isMediaDispatchCandidate(item, { canVideo: canDispatchVideo, canHeif: canDispatchHeif }) ? <button type="button" className="icon-button" title={t('mediaDispatchAction')} aria-label={t('mediaDispatchAction')} onClick={() => openMediaDispatch([item])}>
                      <Cpu size={15} />
                    </button> : null}
                    {sharing ? <button type="button" className="icon-button" title={t('file_share')} aria-label={t('file_share_named', { name: item.name })} onClick={() => editShare(item)}>
                      <Share2 size={15} />
                    </button> : null}
                    {canDownload ? <a className="icon-button" href={fileURL(rootID, join(path, item.name), item.version)} download aria-label={t('download')}>
                      <Download size={15} />
                    </a> : null}
                  </div>
                </div>
                <button type="button" className="files-grid-trigger" title={item.name} onClick={() => openEntry(item)}>
                  {kind === 'image' && canDownload ? (
                    <img className="files-grid-thumb" src={fileURL(rootID, join(path, item.name), item.version)} alt="" loading="lazy" />
                  ) : (
                    <span className={`files-kind-icon is-large is-${kind}`}><KindIcon kind={kind} size={26} /></span>
                  )}
                  <span className="files-grid-title">{truncateMiddleName(item.name)}</span>
                </button>
                <div className="files-grid-meta">
                  <span>{item.directory ? t('filesCat_folder') : bytes(item.size)}</span>
                  <span>{gridDateFormat.format(item.modified_ms)}</span>
                </div>
              </li>;
            })}
          </ul> : emptyNode}
        </>
      )}

      <div className="files-footer">
        <div className="files-footer-meta">
          <span>{t('listed', { count: visible.length })}</span>
          {hasLocalFilters ? <>
            <span>·</span>
            <span>{t('filesKpiItems')}: {numbers.format(items.length)}</span>
          </> : null}
        </div>
        {more ? <button type="button" className="button" disabled={loading} onClick={() => setPage({ after: next, depth: Math.ceil(items.length / PAGE_SIZE) + 1 })}>
          {loading ? <LoaderCircle className="spin" size={15} /> : null}
          {t(loading ? 'loading' : 'loadMore')}
        </button> : null}
      </div>
    </div>

    {previewItem ? <FilePreviewModal
      rootID={rootID}
      path={path}
      item={previewItem}
      items={visible}
      canShare={sharing}
      canRead={root.permissions.includes('read')}
      onNavigate={setPreviewItem}
      onShare={entry => { setPreviewItem(undefined); editShare(entry); }}
      onDispatchMedia={isMediaDispatchCandidate(previewItem, { canVideo: canDispatchVideo, canHeif: canDispatchHeif }) ? entry => {
        setPreviewItem(undefined);
        openMediaDispatch([entry]);
      } : undefined}
      onClose={() => setPreviewItem(undefined)}
      t={t}
      language={language}
    /> : null}
    {mediaDispatchEntries ? <MediaDispatchModal
      rootID={rootID}
      path={path}
      entries={mediaDispatchEntries}
      canVideo={canDispatchVideo}
      canHeif={canDispatchHeif}
      onClose={() => setMediaDispatchEntries(undefined)}
      onCompleted={({ succeeded }) => { if (succeeded && currentFolder.current === folder) refresh(); }}
      t={t}
    /> : null}
    {shareTarget ? <FileShareDialog target={shareTarget} t={t} language={language} onClose={() => setShareTarget(undefined)} onChanged={() => { if (currentFolder.current === folder) refresh(); }} /> : null}
    {modal === 'folder' ? <Modal title={t('newFolder')} t={t} busy={busy} onClose={() => setModal('')}><form onSubmit={makeFolder}><label className="field">{t('folderName')}<input required autoComplete="off" value={folderName} maxLength={255} onChange={event => setFolderName(event.target.value)} /></label>{error ? <ErrorMessage code={error} t={t} /> : null}<div className="modal-actions"><button type="button" className="button" disabled={busy} onClick={() => setModal('')}>{t('cancel')}</button><button className="primary" disabled={busy}>{t(busy ? 'busy' : 'create')}</button></div></form></Modal> : null}
    {modal === 'delete' ? <Modal title={t('deleteTitle')} t={t} busy={busy} onClose={() => setModal('')}><p className="modal-description">{t('deleteHint')}</p><ul className="name-list">{chosen.map(item => <li key={item.name}>{item.name}</li>)}</ul><div className="modal-actions"><button className="button" disabled={busy} onClick={() => setModal('')}>{t('cancel')}</button><button className="danger" disabled={busy} onClick={() => submit('delete')}>{t(busy ? 'busy' : 'delete')}</button></div></Modal> : null}
    {(modal === 'copy' || modal === 'move') ? <Modal title={t('targetFolder')} t={t} busy={busy} onClose={() => setModal('')}><FolderPicker root={root} initialPath={path} sources={chosen.filter(item => item.directory).map(item => join(path, item.name))} busy={busy} onChoose={destination => submit(modal, destination)} t={t} action={modal} /></Modal> : null}
  </section>;
}
