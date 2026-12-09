import { useEffect, useRef, useState } from 'react';
import { CheckCircle2, Film, FolderOpen, RefreshCw, Share2, RotateCw } from 'lucide-react';
import { bytes, post, reason, type Root, type VideoMapping } from './api';
import { emptyRecordFilter, exportRecords, RecordFilters, recordPage } from './RecordFilters';
import { Empty, ErrorMessage } from './components';
import type { Language, Translate } from './i18n';
import { VideoReplacementDialog } from './VideoReplacement';
import { VideoPublicationDialog } from './VideoPublication';

interface Page { videos: VideoMapping[]; next_before: string; more: boolean }

function videoStateTone(state: string): string {
  if (state === 'tracked') return 'is-ok';
  if (state === 'location_pending') return 'is-active';
  if (state === 'needs_verification') return 'is-warn';
  if (state === 'missing') return 'is-danger';
  return '';
}

export function VideoMappings({ roots, embedded = false, refresh = 0, t, language }: { roots: Root[]; embedded?: boolean; refresh?: number; t: Translate; language: Language }) {
  const available = roots.filter(root => root.monitoring && root.permissions.includes('read') && root.permissions.includes('list'));
  const [selected, setSelected] = useState('');
  const root = available.find(item => item.id === selected)?.id ?? available[0]?.id ?? '';
  const [revision, setRevision] = useState(0);
  const [filter, setFilter] = useState(emptyRecordFilter);
  const [page, setPage] = useState<Page>({ videos: [], next_before: '', more: false });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [reviewID, setReviewID] = useState('');
  const [publicationID, setPublicationID] = useState('');
  const publishing = page.videos.find(item => item.id === publicationID && item.root_id === root && item.can_manage_publication);
  const reviewed = page.videos.find(item => item.id === reviewID && item.root_id === root && item.can_manage_replacement);
  const extra = useRef<AbortController>();
  useEffect(() => {
    extra.current?.abort(); extra.current = undefined;
    if (!root) return;
    const controller = new AbortController();
    setBusy(true); setError(''); setPage({ videos: [], next_before: '', more: false });
    recordPage<Page>('videos', root, filter, value => value.videos, controller.signal)
      .then(value => { if (!controller.signal.aborted) setPage(value); })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => { controller.abort(); extra.current?.abort(); extra.current = undefined; };
  }, [root, revision, refresh, filter]);
  async function loadMore() {
    if (busy || extra.current || !page.more) return;
    const controller = new AbortController(); extra.current = controller;
    setBusy(true); setError('');
    try {
      const next = await recordPage<Page>('videos', root, filter, value => value.videos, controller.signal, page.next_before);
      if (!controller.signal.aborted) setPage(previous => {
        const known = new Set(previous.videos.map(item => item.id));
        return { ...next, videos: [...previous.videos, ...next.videos.filter(item => !known.has(item.id))] };
      });
    } catch (error) { if (!controller.signal.aborted) setError(reason(error)); }
    finally { if (extra.current === controller) { extra.current = undefined; if (!controller.signal.aborted) setBusy(false); } }
  }
  async function verify(item: VideoMapping) {
    if (busy || extra.current || !item.can_verify) return;
    const controller = new AbortController(); extra.current = controller;
    setBusy(true); setError('');
    try {
      const value = await post<VideoMapping>(`videos/${encodeURIComponent(item.id)}/verify`, { root_id: root, mapping_revision: item.mapping_revision }, controller.signal);
      if (!controller.signal.aborted) setPage(previous => ({ ...previous, videos: previous.videos.map(entry => entry.id === value.id ? value : entry) }));
    } catch (error) { if (!controller.signal.aborted) setError(reason(error)); }
    finally { if (extra.current === controller) { extra.current = undefined; if (!controller.signal.aborted) setBusy(false); } }
  }
  if (!available.length) return <Empty>{t('video_catalog_disabled')}</Empty>;
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' });
  const numbers = new Intl.NumberFormat(language);
  return <section>
    {embedded ? null : <div className="monitor-standalone-toolbar">
      <label className="monitor-root-picker">
        <FolderOpen size={15} />
        <select className="root-select" value={root} aria-label={t('locations')} disabled={busy} onChange={event => setSelected(event.target.value)}>
          {available.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
        </select>
      </label>
      <button type="button" className="button" disabled={busy} onClick={() => setRevision(value => value + 1)}><RotateCw size={15} />{t('refresh')}</button>
    </div>}
    <div className="monitor-card">
      <div className="monitor-card-note">
        <div className="monitor-card-note-text">
          <Film size={15} />
          <span>{t('video_catalog_hint')}</span>
        </div>
      </div>
      <RecordFilters
        embedded
        scope={root}
        value={filter}
        states={['tracked', 'location_pending', 'needs_verification', 'missing'].map(value => ({ value, label: t(`video_state_${value}`) }))}
        onChange={setFilter}
        t={t}
        onExport={signal => exportRecords<Page, VideoMapping>(
          'videos',
          root,
          filter,
          result => result.videos,
          [t('video_source'), t('video_mapping_status'), 'ID', t('size'), t('video_updated')],
          item => [item.path, t(`video_state_${item.state}`), item.id, item.size_bytes, new Date(item.updated_ms).toISOString()],
          signal,
        )}
      />
      {error ? <div className="monitor-filters-error"><ErrorMessage code={error} t={t} /></div> : null}
      {page.videos.length ? <div className="monitor-table-wrap">
        <table className="monitor-data-table">
          <thead>
            <tr>
              <th>{t('video_source')}</th>
              <th>{t('video_mapping_status')}</th>
              <th>{t('size')}</th>
              <th className="monitor-col-center">{t('video_updated')}</th>
              <th className="monitor-col-center">{t('monitor_col_actions')}</th>
            </tr>
          </thead>
          <tbody>
            {page.videos.map(item => {
              const canVerify = item.can_verify && item.state !== 'tracked';
              const attention = item.state === 'needs_verification' || item.state === 'missing';
              return <tr key={item.id} className={attention ? 'is-attention-row' : undefined}>
                <td data-label={t('video_source')}>
                  <div className="monitor-path-cell">
                    <div className="monitor-path-main">
                      <span className="monitor-path-icon"><Film size={14} /></span>
                      <span className="video-path">{item.path || t('video_path_unavailable')}</span>
                    </div>
                    <div className="monitor-meta-row">
                      <span className="monitor-id-tag video-id">{t('video_identifier', { id: item.id })}</span>
                      <span className="monitor-mini-tag">{t('video_mapping_revision', { revision: item.mapping_revision })}</span>
                      {item.media_type ? <span className="monitor-mini-tag">{item.media_type}</span> : null}
                    </div>
                  </div>
                </td>
                <td data-label={t('video_mapping_status')}>
                  <div className="monitor-state-cell">
                    <span className={`monitor-badge ${videoStateTone(item.state)}`}>{t(`video_state_${item.state}`)}</span>
                    {item.reason ? <p className="monitor-path-sub">{t(`video_reason_${item.reason}`)}</p> : null}
                  </div>
                </td>
                <td data-label={t('size')} className="monitor-num-cell">
                  {item.size_bytes !== undefined ? bytes(item.size_bytes) : <span className="monitor-empty-dash">—</span>}
                </td>
                <td data-label={t('video_updated')} className="monitor-time-cell monitor-col-center">
                  <time dateTime={new Date(item.updated_ms).toISOString()}>{date.format(item.updated_ms)}</time>
                </td>
                <td data-label={t('monitor_col_actions')} className="monitor-actions-cell monitor-col-center">
                  <div className="monitor-row-actions-3">
                    <button
                      type="button"
                      className="button"
                      title={t('video_verify')}
                      disabled={busy || !canVerify}
                      onClick={() => verify(item)}
                    >
                      <CheckCircle2 size={14} />{t('video_action_verify')}
                    </button>
                    <button
                      type="button"
                      className="button"
                      title={t('video_publication_title')}
                      disabled={busy || !item.can_manage_publication}
                      onClick={() => setPublicationID(item.id)}
                    >
                      <Share2 size={14} />{t('video_action_publish')}
                    </button>
                    <button
                      type="button"
                      className="button"
                      title={t('video_replacement_title')}
                      disabled={busy || !item.can_manage_replacement}
                      onClick={() => setReviewID(item.id)}
                    >
                      <RefreshCw size={14} />{t('video_action_replace')}
                    </button>
                  </div>
                </td>
              </tr>;
            })}
          </tbody>
        </table>
      </div> : <Empty loading={busy}>{t(busy ? 'loading' : 'video_catalog_empty')}</Empty>}
      <div className="monitor-footer">
        <div className="monitor-footer-meta">
          <span>{t('monitor_footer_loaded', { count: numbers.format(page.videos.length) })}</span>
          <span>·</span>
          <span>{t(page.more ? 'monitor_footer_more' : 'monitor_footer_end')}</span>
        </div>
        {page.more ? <button type="button" className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button> : null}
      </div>
    </div>
    {publishing ? <VideoPublicationDialog key={publishing.id} root={root} videoID={publishing.id} language={language} t={t} onClose={() => setPublicationID('')} /> : null}
    {reviewed ? <VideoReplacementDialog key={reviewed.id} root={root} videoID={reviewed.id} t={t} onClose={() => setReviewID('')} /> : null}
  </section>;
}
