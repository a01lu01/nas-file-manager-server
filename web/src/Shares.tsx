import { useEffect, useMemo, useRef, useState } from 'react';
import {
  BarChart3,
  Check,
  Copy,
  Download,
  ExternalLink,
  File,
  FileSpreadsheet,
  FileText,
  Folder,
  Image,
  Lock,
  RefreshCw,
  RotateCcw,
  Search,
  Share2,
  ShieldCheck,
  Trash2,
  Video,
  X,
} from 'lucide-react';
import {
  post,
  query,
  reason,
  request,
  type ManagedShare,
  type ManagedSharePage,
  type Root,
  type ShareAccessMode,
  type ShareKind,
} from './api';
import { Empty, ErrorMessage, Modal } from './components';
import { ShareStatistics } from './ShareStatistics';
import type { Language, Translate } from './i18n';
import {
  buildSharesCsv,
  EMPTY_SHARE_LOCAL_FILTER,
  filterShares,
  isExpiringSoon,
  summarizeShares,
  type ShareLocalFilter,
} from './shares/share-model';
import './shares/shares.css';

type ShareAction = { kind: 'copy' | 'revoke' | 'access' | 'statistics'; item: ManagedShare };

const STATUS_TABS = [
  { value: 'active', labelKey: 'shares_status_active' },
  { value: 'expired', labelKey: 'shares_status_expired' },
  { value: 'revoked', labelKey: 'shares_status_revoked' },
  { value: '', labelKey: 'shares_all_statuses' },
] as const;

function shareTypeIcon(kind: ShareKind) {
  if (kind === 'folder') return { Icon: Folder, cls: 'is-folder' };
  if (kind === 'image') return { Icon: Image, cls: 'is-image' };
  if (kind === 'video') return { Icon: Video, cls: '' };
  if (kind === 'office') return { Icon: FileSpreadsheet, cls: 'is-office' };
  return { Icon: FileText, cls: '' };
}

function shareStatusBadgeClass(status: ManagedShare['status']): string {
  if (status === 'active') return 'is-active';
  if (status === 'expired') return 'is-expired';
  if (status === 'revoked') return 'is-revoked';
  return '';
}

export function Shares({ roots, t, language }: { roots: Root[]; t: Translate; language: Language }) {
  const [kind, setKind] = useState('');
  const [status, setStatus] = useState('active');
  const [localFilter, setLocalFilter] = useState<ShareLocalFilter>(EMPTY_SHARE_LOCAL_FILTER);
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
  const copyTimer = useRef<number>();

  useEffect(() => () => {
    mutation.current?.abort();
    window.clearTimeout(copyTimer.current);
  }, []);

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

  function resetAllFilters() {
    setLocalFilter(EMPTY_SHARE_LOCAL_FILTER);
    if (kind !== '') {
      resetPage();
      setPages(['']);
      setKind('');
    }
  }

  async function copyLink(item: ManagedShare, key: string) {
    if (!item.url) return;
    try {
      await navigator.clipboard.writeText(item.url);
      setCopied(key);
      window.clearTimeout(copyTimer.current);
      copyTimer.current = window.setTimeout(() => setCopied(current => current === key ? '' : current), 2500);
    } catch {
      setAction({ kind: 'copy', item });
    }
  }

  async function modify(item: ManagedShare, actionKind: 'revoke' | 'access') {
    if (mutation.current) return;
    const operation = new AbortController();
    mutation.current = operation;
    setBusy(true);
    setActionError('');
    try {
      if (actionKind === 'access') {
        await post('shares/' + item.id + '/access', { kind: item.kind, mode: accessMode }, operation.signal);
      } else {
        await post('shares/' + item.id + '/revoke', { kind: item.kind }, operation.signal);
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

  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'short' });
  const numbers = new Intl.NumberFormat(language);
  const rootLabels = useMemo(() => new Map(roots.map(root => [root.id, root.label || root.id])), [roots]);
  const items = result?.items ?? [];
  const summary = useMemo(() => summarizeShares(items), [items]);
  const filteredItems = useMemo(() => filterShares(items, localFilter, rootLabels), [items, localFilter, rootLabels]);
  const next = result?.next_after;
  const loading = !result && !error;
  const actionName = action?.item.name ?? t('shares_unavailable');
  const hasFilters = Boolean(kind || localFilter.q || localFilter.access || localFilter.rootId);

  function exportCsv() {
    if (!filteredItems.length) return;
    const headers = [
      t('shares_col_target'),
      t('shares_type'),
      t('shares_filter_location'),
      t('shares_col_status'),
      t('shares_col_rules'),
      t('sharePasscodeRequired'),
      t('shareAllowDownload'),
      t('shares_col_created'),
      t('shares_col_expires'),
      t('file_share_link'),
    ];
    const rows = filteredItems.map(item => {
      const root = rootLabels.get(item.root_id) ?? item.root_id;
      const location = item.path && item.path !== '.' ? `${root} / ${item.path}` : root;
      return [
        item.name ?? t('shares_unavailable'),
        t('shares_kind_' + item.kind),
        location,
        t('shares_status_' + item.status),
        t('shareMode_' + (item.access_mode ?? 'anonymous')),
        item.passcode_required ? 'Y' : 'N',
        item.allow_download ? 'Y' : 'N',
        new Date(item.created_ms).toISOString(),
        new Date(item.expires_ms).toISOString(),
        item.url ?? '',
      ];
    });
    const csv = buildSharesCsv(headers, rows);
    const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = 'shares.csv';
    document.body.append(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  }

  return <section className="shares-page" aria-label={t('shares')}>
    <section className="shares-hero">
      <div className="shares-hero-intro">
        <div className="shares-hero-heading">
          <Share2 size={20} />
          <h2>{t('shares_hero_title')}</h2>
          <span className="shares-page-pill">{t('shares_page_indicator', { page: numbers.format(pages.length) })}</span>
        </div>
        <p className="shares-hero-desc">{t('shares_hero_desc')}</p>
      </div>
      <div className="shares-hero-right">
        <div className="shares-kpi-grid">
          <div className="shares-kpi">
            <span className="shares-kpi-label">{t('shares_kpi_total')}</span>
            <strong className="shares-kpi-value">{numbers.format(summary.total)}</strong>
          </div>
          <div className="shares-kpi is-ok">
            <span className="shares-kpi-label">{t('shares_kpi_active')}</span>
            <strong className="shares-kpi-value">{numbers.format(summary.active)}</strong>
          </div>
          <div className="shares-kpi is-protected">
            <span className="shares-kpi-label">{t('shares_kpi_protected')}</span>
            <strong className="shares-kpi-value">{numbers.format(summary.protectedCount)}</strong>
          </div>
          <div className={`shares-kpi${summary.attentionCount > 0 ? ' is-attention' : ''}`}>
            <span className="shares-kpi-label">{t('shares_kpi_attention')}</span>
            <strong className="shares-kpi-value">{numbers.format(summary.attentionCount)}</strong>
          </div>
        </div>
        <button type="button" className="button shares-hero-refresh" disabled={loading} onClick={reload}>
          <RefreshCw size={15} className={loading ? 'spin' : undefined} />
          {t('refresh')}
        </button>
      </div>
    </section>

    <div className="shares-tabs" role="group" aria-label={t('shares_status')}>
      {STATUS_TABS.map(tab => <button
        key={tab.value || 'all'}
        type="button"
        className={`shares-tab${status === tab.value ? ' active' : ''}`}
        aria-pressed={status === tab.value}
        onClick={() => {
          if (status === tab.value) return;
          resetPage();
          setPages(['']);
          setStatus(tab.value);
        }}
      >
        {t(tab.labelKey)}
      </button>)}
    </div>

    {error ? <ErrorMessage code={error} t={t} /> : null}

    <div className="shares-card">
      <div className="shares-toolbar">
        <label className="shares-filter-field is-search">
          <span>{t('shares_filter_search')}</span>
          <div className="shares-search-box">
            <Search size={15} />
            <input
              type="search"
              value={localFilter.q}
              placeholder={t('shares_search_placeholder')}
              onChange={event => setLocalFilter(current => ({ ...current, q: event.target.value }))}
            />
            {localFilter.q ? <button
              type="button"
              className="icon-button shares-search-clear"
              aria-label={t('shares_reset_filters')}
              onClick={() => setLocalFilter(current => ({ ...current, q: '' }))}
            >
              <X size={14} />
            </button> : null}
          </div>
        </label>
        <label className="shares-filter-field">
          <span>{t('shares_type')}</span>
          <select value={kind} onChange={event => {
            resetPage(); setPages(['']); setKind(event.target.value);
          }}>
            <option value="">{t('shares_all_types')}</option>
            <option value="video">{t('shares_kind_video')}</option>
            <option value="folder">{t('shares_kind_folder')}</option>
            <option value="image">{t('shares_kind_image')}</option>
            <option value="office">{t('shares_kind_office')}</option>
            <option value="file">{t('shares_kind_file')}</option>
          </select>
        </label>
        <label className="shares-filter-field">
          <span>{t('shares_filter_access')}</span>
          <select value={localFilter.access} onChange={event => setLocalFilter(current => ({ ...current, access: event.target.value }))}>
            <option value="">{t('shares_all_access')}</option>
            <option value="anonymous">{t('shareMode_anonymous')}</option>
            <option value="registered">{t('shareMode_registered')}</option>
            <option value="account">{t('shareMode_account')}</option>
          </select>
        </label>
        {roots.length > 1 ? <label className="shares-filter-field">
          <span>{t('shares_filter_location')}</span>
          <select value={localFilter.rootId} onChange={event => setLocalFilter(current => ({ ...current, rootId: event.target.value }))}>
            <option value="">{t('shares_all_locations')}</option>
            {roots.map(root => <option key={root.id} value={root.id}>{root.label || root.id}</option>)}
          </select>
        </label> : null}
        <div className="shares-toolbar-actions">
          <button type="button" className="button" disabled={!hasFilters} onClick={resetAllFilters}>
            <RotateCcw size={15} />
            {t('shares_reset_filters')}
          </button>
          <button type="button" className="button" disabled={!filteredItems.length} onClick={exportCsv}>
            <Download size={15} />
            {t('shares_export_csv')}
          </button>
        </div>
      </div>

      {loading ? <Empty loading>{t('loading')}</Empty>
        : items.length === 0 ? <Empty>{t(kind || status ? 'noMatch' : 'shares_empty')}</Empty>
        : filteredItems.length === 0 ? <div className="shares-empty-filtered">
          <p>{t('shares_filtered_empty')}</p>
          <button type="button" className="button" onClick={resetAllFilters}>
            <RotateCcw size={15} />
            {t('shares_reset_filters')}
          </button>
        </div>
        : <div className="shares-table-wrap">
          <table className="shares-table">
            <thead>
              <tr>
                <th>{t('shares_col_target')}</th>
                <th className="shares-col-center">{t('shares_col_status')}</th>
                <th className="shares-col-center">{t('shares_col_rules')}</th>
                <th className="shares-col-center">{t('shares_col_created')}</th>
                <th className="shares-col-center">{t('shares_col_expires')}</th>
                <th className="shares-col-center">{t('shares_col_actions')}</th>
              </tr>
            </thead>
            <tbody>
              {filteredItems.map(item => {
                const key = item.kind + '-' + item.id;
                const name = item.name ?? t('shares_unavailable');
                const root = rootLabels.get(item.root_id) ?? item.root_id;
                const location = item.path && item.path !== '.' ? `${root} / ${item.path}` : root;
                const { Icon, cls } = shareTypeIcon(item.kind);
                const active = item.status === 'active';
                const hasUrl = active && Boolean(item.url);
                const hasStats = item.kind === 'video' || item.kind === 'folder';
                const expiring = isExpiringSoon(item);
                const attention = item.status === 'revoked' || item.status === 'expired' || expiring;
                const mode = item.access_mode ?? 'anonymous';
                return <tr key={key} className={attention ? 'is-attention-row' : undefined}>
                  <td data-label={t('shares_col_target')}>
                    <div className="shares-target-cell">
                      <span className={`shares-type-icon ${cls}`}><Icon size={16} aria-hidden="true" /></span>
                      <div className="shares-target-meta">
                        <div className="shares-target-head">
                          <span className="shares-target-name" id={key} title={name}>{name}</span>
                          <span className="shares-mini-tag">
                            {item.kind === 'file' ? <File size={11} /> : null}
                            {t('shares_kind_' + item.kind)}
                          </span>
                        </div>
                        <span className="shares-target-loc" title={location}>{location}</span>
                      </div>
                    </div>
                  </td>
                  <td data-label={t('shares_col_status')} className="shares-col-center">
                    <span className={`shares-badge ${shareStatusBadgeClass(item.status)}`}>
                      {t('shares_status_' + item.status)}
                    </span>
                  </td>
                  <td data-label={t('shares_col_rules')} className="shares-col-center">
                    <div className="shares-rules-cell">
                      <span className={`shares-mode-pill is-${mode}`} title={t('shareMode_' + mode)}>
                        {t('shares_mode_short_' + mode)}
                      </span>
                      {item.passcode_required ? <span className="shares-mini-tag"><Lock size={11} />{t('sharePasscodeRequired')}</span> : null}
                      {item.allow_download ? <span className="shares-mini-tag"><Download size={11} />{t('shareAllowDownload')}</span> : null}
                    </div>
                  </td>
                  <td data-label={t('shares_col_created')} className="shares-col-center">
                    <div className="shares-time-cell is-created">
                      <time dateTime={new Date(item.created_ms).toISOString()}>{date.format(item.created_ms)}</time>
                    </div>
                  </td>
                  <td data-label={t('shares_col_expires')} className="shares-col-center">
                    <div className="shares-time-cell is-expiry">
                      <time dateTime={new Date(item.expires_ms).toISOString()}>{date.format(item.expires_ms)}</time>
                      {expiring ? <span className="shares-mini-tag is-warn">{t('shares_expiring_soon')}</span> : null}
                    </div>
                  </td>
                  <td data-label={t('shares_col_actions')} className="shares-actions-cell shares-col-center">
                    <div className="shares-row-actions">
                      <button
                        type="button"
                        className={`button${copied === key ? ' is-copied' : ''}`}
                        title={t(copied === key ? 'file_share_copied' : 'file_share_copy')}
                        aria-describedby={key}
                        disabled={!hasUrl}
                        onClick={() => { void copyLink(item, key); }}
                      >
                        {copied === key ? <Check size={13} /> : <Copy size={13} />}
                        {t(copied === key ? 'file_share_copied' : 'shares_action_copy')}
                      </button>
                      {hasUrl ? <a
                        className="button"
                        href={item.url}
                        target="_blank"
                        rel="noreferrer"
                        title={t('file_share_open')}
                        aria-describedby={key}
                      >
                        <ExternalLink size={13} />
                        {t('shares_action_open')}
                      </a> : <button type="button" className="button" disabled aria-describedby={key}>
                        <ExternalLink size={13} />
                        {t('shares_action_open')}
                      </button>}
                      <button
                        type="button"
                        className="button"
                        title={t('watchStatistics')}
                        aria-describedby={key}
                        disabled={!hasStats}
                        onClick={() => setAction({ kind: 'statistics', item })}
                      >
                        <BarChart3 size={13} />
                        {t('shares_action_stats')}
                      </button>
                      <button
                        type="button"
                        className="button"
                        title={t('shareAccess')}
                        aria-describedby={key}
                        disabled={!active}
                        onClick={() => {
                          setActionError('');
                          setAccessMode(item.access_mode ?? 'anonymous');
                          setAction({ kind: 'access', item });
                        }}
                      >
                        <ShieldCheck size={13} />
                        {t('shares_action_access')}
                      </button>
                      <button
                        type="button"
                        className="button is-danger-btn"
                        title={t('file_share_revoke')}
                        aria-describedby={key}
                        disabled={!active}
                        onClick={() => {
                          setActionError('');
                          setAction({ kind: 'revoke', item });
                        }}
                      >
                        <Trash2 size={13} />
                        {t('shares_action_revoke')}
                      </button>
                    </div>
                  </td>
                </tr>;
              })}
            </tbody>
          </table>
        </div>}

      <div className="shares-footer">
        <div className="shares-footer-meta">
          <span>{t('shares_page_indicator', { page: numbers.format(pages.length) })}</span>
          <span>·</span>
          <span>{t('shares_footer_summary', { shown: numbers.format(filteredItems.length), total: numbers.format(items.length) })}</span>
        </div>
        {result && (pages.length > 1 || next) ? <nav className="shares-pager-actions" aria-label={t('shares_pages')}>
          {pages.length > 1 ? <button className="button" type="button" onClick={() => {
            resetPage(); setPages(current => current.slice(0, -1));
          }}>{t('shares_prev')}</button> : null}
          {next ? <button className="button" type="button" onClick={() => {
            resetPage(); setPages(current => current[current.length - 1] === next ? current : [...current, next]);
          }}>{t('shares_next')}</button> : null}
        </nav> : null}
      </div>
    </div>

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
