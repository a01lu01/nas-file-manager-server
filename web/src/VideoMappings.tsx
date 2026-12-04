import { useEffect, useRef, useState } from 'react';
import { RotateCw } from 'lucide-react';
import { bytes, post, reason, type Root, type VideoMapping } from './api';
import { emptyRecordFilter, exportRecords, RecordFilters, recordPage } from './RecordFilters';
import { Empty, ErrorMessage } from './components';
import type { Language, Translate } from './i18n';
import { VideoReplacementDialog } from './VideoReplacement';
import { VideoPublicationDialog } from './VideoPublication';

interface Page { videos: VideoMapping[]; next_before: string; more: boolean }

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
      if (!controller.signal.aborted) setPage(previous => ({ ...previous, videos: previous.videos.map(item => item.id === value.id ? value : item) }));
    } catch (error) { if (!controller.signal.aborted) setError(reason(error)); }
    finally { if (extra.current === controller) { extra.current = undefined; if (!controller.signal.aborted) setBusy(false); } }
  }
  if (!available.length) return <Empty>{t('video_catalog_disabled')}</Empty>;
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' });
  return <section>
    {embedded ? null : <div className="monitor-toolbar">
      <select className="root-select" value={root} aria-label={t('locations')} disabled={busy} onChange={event => setSelected(event.target.value)}>{available.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}</select>
      <button className="button" disabled={busy} onClick={() => setRevision(value => value + 1)}><RotateCw size={16} />{t('refresh')}</button>
    </div>}
    <p className="muted monitor-help">{t('video_catalog_hint')}</p>
    <RecordFilters scope={root} value={filter} states={['tracked', 'location_pending', 'needs_verification', 'missing'].map(value => ({ value, label: t(`video_state_${value}`) }))}
      onChange={setFilter} t={t} onExport={signal => exportRecords<Page, VideoMapping>('videos', root, filter, result => result.videos,
        [t('video_source'), t('video_mapping_status'), 'ID', t('size'), t('video_updated')],
        item => [item.path, t(`video_state_${item.state}`), item.id, item.size_bytes, new Date(item.updated_ms).toISOString()], signal)} />
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {page.videos.length ? <div className="file-table-wrap"><table className="file-table video-table"><thead><tr><th>{t('video_source')}</th><th>{t('video_mapping_status')}</th><th className="column-date">{t('video_updated')}</th></tr></thead><tbody>{page.videos.map(item => <tr key={item.id}>
      <td><p className="video-path">{item.path || t('video_path_unavailable')}</p><p className="muted video-id">{t('video_identifier', { id: item.id })}</p><p className="muted">{t('video_mapping_revision', { revision: item.mapping_revision })}{item.media_type ? ` · ${item.media_type}` : ''}{item.size_bytes !== undefined ? ` · ${bytes(item.size_bytes)}` : ''}</p></td>
      <td><p>{t(`video_state_${item.state}`)}</p>{item.reason ? <p className="muted">{t(`video_reason_${item.reason}`)}</p> : null}<div className="video-table-actions">
        {item.can_verify && item.state !== 'tracked' ? <button className="button" disabled={busy} onClick={() => verify(item)}>{t('video_verify')}</button> : null}
        {item.can_manage_publication ? <button className="button" disabled={busy} onClick={() => setPublicationID(item.id)}>{t('video_publication_title')}</button> : null}
        {item.can_manage_replacement ? <button className="button" disabled={busy} onClick={() => setReviewID(item.id)}>{t('video_replacement_title')}</button> : null}
      </div></td>
      <td className="column-date">{date.format(item.updated_ms)}</td>
    </tr>)}</tbody></table></div> : <Empty loading={busy}>{t(busy ? 'loading' : 'video_catalog_empty')}</Empty>}
    {page.more ? <div className="load-more"><button className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button></div> : null}
    {publishing ? <VideoPublicationDialog key={publishing.id} root={root} videoID={publishing.id} language={language} t={t} onClose={() => setPublicationID('')} /> : null}
    {reviewed ? <VideoReplacementDialog key={reviewed.id} root={root} videoID={reviewed.id} t={t} onClose={() => setReviewID('')} /> : null}
  </section>;
}
