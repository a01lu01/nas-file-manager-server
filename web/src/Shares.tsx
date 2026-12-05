import { useEffect, useRef, useState } from 'react';
import { BarChart3, Copy, ExternalLink, FileText, Folder, Image, RefreshCw, Video } from 'lucide-react';
import { post, query, reason, request, shareRevokeEndpoint, type ManagedShare, type ManagedSharePage, type Root, type ShareAccessMode } from './api';
import { Empty, ErrorMessage, Modal } from './components';
import { ShareStatistics } from './ShareStatistics';
import type { Language, Translate } from './i18n';

type ShareAction = { kind: 'copy' | 'revoke' | 'access' | 'statistics'; item: ManagedShare };

export function Shares({ roots, t, language }: { roots: Root[]; t: Translate; language: Language }) {
  const [kind, setKind] = useState('');
  const [status, setStatus] = useState('active');
  const [pages, setPages] = useState(['']);
  const cursor = pages[pages.length - 1];
  const [revision, setRevision] = useState(0);
  const [result, setResult] = useState<ManagedSharePage>();
  const [error, setError] = useState('');
  const [copied, setCopied] = useState('');
  const [action, setAction] = useState<ShareAction>();
  const [accessMode, setAccessMode] = useState<ShareAccessMode>('anonymous');
  const [actionError, setActionError] = useState('');
  const [busy, setBusy] = useState(false);
  const mutation = useRef<AbortController>();
  const read = useRef<AbortController>();

  useEffect(() => () => mutation.current?.abort(), []);
  useEffect(() => {
    const operation = new AbortController();
    read.current = operation;
    request<ManagedSharePage>('shares?' + query({ kind, status, after: cursor }), { signal: operation.signal })
      .then(data => { if (!operation.signal.aborted) setResult(data); })
      .catch(value => { if (!operation.signal.aborted) setError(reason(value)); });
    return () => operation.abort();
  }, [kind, status, cursor, revision]);

  function resetPage() {
    read.current?.abort();
    setResult(undefined);
    setError('');
    setCopied('');
  }

  function reload() {
    resetPage();
    setPages(['']);
    setRevision(value => value + 1);
  }

  async function copyLink(item: ManagedShare, key: string) {
    if (!item.url) return;
    try {
      await navigator.clipboard.writeText(item.url);
      setCopied(key);
    } catch {
      setAction({ kind: 'copy', item });
    }
  }

  async function modify(item: ManagedShare, kind: 'revoke' | 'access') {
    if (mutation.current) return;
    const operation = new AbortController();
    mutation.current = operation;
    setBusy(true);
    setActionError('');
    try {
      if (kind === 'access') {
        await post('shares/' + item.id + '/access', { kind: item.kind, mode: accessMode }, operation.signal);
      } else {
        const endpoint = shareRevokeEndpoint(item.kind, item.video_id);
        await post(endpoint, { root_id: item.root_id, share_id: item.id }, operation.signal);
      }
      if (operation.signal.aborted) return;
      setAction(undefined);
      reload();
    } catch (value) {
      if (!operation.signal.aborted) setActionError(reason(value));
    } finally {
      mutation.current = undefined;
      if (!operation.signal.aborted) setBusy(false);
    }
  }

  const date = new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' });
  const rootLabels = new Map(roots.map(root => [root.id, root.label]));
  const next = result?.next_after;
  const loading = !result && !error;
  const actionName = action?.item.name ?? t('shares_unavailable');

  return <section aria-label={t('shares')}>
    <div className="share-manager-toolbar">
      <label>{t('shares_type')}<select value={kind} onChange={event => {
        resetPage(); setPages(['']); setKind(event.target.value);
      }}>
        <option value="">{t('shares_all_types')}</option>
        <option value="video">{t('shares_kind_video')}</option>
        <option value="folder">{t('shares_kind_folder')}</option>
        <option value="image">{t('shares_kind_image')}</option>
        <option value="office">{t('shares_kind_office')}</option>
      </select></label>
      <label>{t('shares_status')}<select value={status} onChange={event => {
        resetPage(); setPages(['']); setStatus(event.target.value);
      }}>
        <option value="">{t('shares_all_statuses')}</option>
        <option value="active">{t('shares_status_active')}</option>
        <option value="expired">{t('shares_status_expired')}</option>
        <option value="revoked">{t('shares_status_revoked')}</option>
      </select></label>
      <button className="button" type="button" disabled={loading} onClick={reload}><RefreshCw size={16} />{t('refresh')}</button>
    </div>
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {loading ? <Empty loading>{t('loading')}</Empty> : null}
    {result?.items.length === 0 ? <Empty>{t(kind || status ? 'noMatch' : 'shares_empty')}</Empty> : null}
    {result?.items.length ? <ul className="share-manager-list">
      {result.items.map(item => {
        const key = item.kind + '-' + item.id;
        const name = item.name ?? t('shares_unavailable');
        const root = rootLabels.get(item.root_id) ?? item.root_id;
        const location = item.path && item.path !== '.' ? root + ' / ' + item.path : root;
        const Icon = item.kind === 'folder' ? Folder : item.kind === 'image' ? Image : item.kind === 'office' ? FileText : Video;
        return <li className="share-manager-row" key={key}>
          <div className="share-manager-target">
            <Icon aria-hidden="true" size={22} />
            <div>
              <p className="share-manager-name" id={key}>{name}</p>
              <p className="share-manager-location">{location}</p>
              <p className="share-manager-details">
                <span className={item.status === 'active' ? 'share-status-active' : ''}>{t('shares_status_' + item.status)}</span>
                <span>{t('shareMode_' + (item.access_mode ?? 'anonymous'))}{item.passcode_required ? ' · ' + t('sharePasscodeRequired') : ''}{item.allow_download ? ' · ' + t('shareAllowDownload') : ''}</span>
                <span>{t('shares_created', { time: date.format(item.created_ms) })}</span>
                <span>{t('file_share_expires', { time: date.format(item.expires_ms) })}</span>
              </p>
            </div>
          </div>
          <div className="share-manager-actions">
            {item.kind === 'video' || item.kind === 'folder' ? <button className="button" type="button" aria-describedby={key}
              onClick={() => setAction({ kind: 'statistics', item })}><BarChart3 size={15} />{t('watchStatistics')}</button> : null}
            {item.status === 'active' ? <>
            {item.url ? <>
              <button className="button" type="button" aria-describedby={key} onClick={() => { void copyLink(item, key); }}><Copy size={15} />{t(copied === key ? 'file_share_copied' : 'file_share_copy')}</button>
              <a className="button" href={item.url} target="_blank" rel="noreferrer" aria-describedby={key}><ExternalLink size={15} />{t('file_share_open')}</a>
            </> : null}
            <button className="button" type="button" aria-describedby={key} onClick={() => {
              setActionError('');
              setAccessMode(item.access_mode ?? 'anonymous');
              setAction({ kind: 'access', item });
            }}>{t('shareAccess')}</button>
            <button className="text-button danger-text" type="button" aria-describedby={key} onClick={() => {
              setActionError(''); setAction({ kind: 'revoke', item });
            }}>{t('file_share_revoke')}</button>
          </> : null}</div>
        </li>;
      })}
    </ul> : null}
    {result && (pages.length > 1 || next) ? <nav className="share-manager-pager" aria-label={t('shares_pages')}>
      {pages.length > 1 ? <button className="button" type="button" onClick={() => {
        resetPage(); setPages(current => current.slice(0, -1));
      }}>{t('shares_prev')}</button> : null}
      {next ? <button className="button" type="button" onClick={() => {
        resetPage(); setPages(current => current[current.length - 1] === next ? current : [...current, next]);
      }}>{t('shares_next')}</button> : null}
    </nav> : null}
    {action?.kind === 'statistics' ? <ShareStatistics key={action.item.id} id={action.item.id} t={t} close={() => setAction(undefined)} /> : null}
    {action?.kind === 'copy' ? <Modal t={t} title={t('file_share_link')} onClose={() => setAction(undefined)}>
      <label className="field">{t('shares_manual_copy')}<input readOnly value={action.item.url ?? ''} onFocus={event => event.target.select()} /></label>
    </Modal> : null}
    {action?.kind === 'access' ? <Modal t={t} title={t('shareAccess')} busy={busy} onClose={() => setAction(undefined)}>
      <p className="share-target">{actionName}</p>
      <form onSubmit={event => { event.preventDefault(); void modify(action.item, 'access'); }}>
        <label className="field">{t('shareAccess')}
          <select disabled={busy} value={accessMode} onChange={event => setAccessMode(event.target.value as ShareAccessMode)}>
            <option value="anonymous">{t('shareMode_anonymous')}</option>
            <option value="registered">{t('shareMode_registered')}</option>
            <option value="account">{t('shareMode_account')}</option>
          </select>
        </label>
        {actionError ? <ErrorMessage code={actionError} t={t} /> : null}
        <div className="modal-actions">
          <button className="button" type="button" disabled={busy} onClick={() => setAction(undefined)}>{t('cancel')}</button>
          <button className="primary" type="submit" disabled={busy || accessMode === (action.item.access_mode ?? 'anonymous')}>{t('settingsSave')}</button>
        </div>
      </form>
    </Modal> : null}
    {action?.kind === 'revoke' ? <Modal t={t} title={t('file_share_revoke')} busy={busy} onClose={() => setAction(undefined)}>
      <p className="share-target">{actionName}</p>
      <p className="modal-description">{t('file_share_revoke_hint')}</p>
      {actionError ? <ErrorMessage code={actionError} t={t} /> : null}
      <div className="modal-actions">
        <button className="button" type="button" disabled={busy} onClick={() => setAction(undefined)}>{t('cancel')}</button>
        <button className="danger" type="button" disabled={busy} onClick={() => { void modify(action.item, 'revoke'); }}>{t(busy ? 'busy' : 'file_share_revoke')}</button>
      </div>
    </Modal> : null}
  </section>;
}
