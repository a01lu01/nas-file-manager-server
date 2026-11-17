import { useEffect, useRef, useState } from 'react';
import { RotateCw } from 'lucide-react';
import { bytes, post, query, reason, request, type Root, type VideoMapping } from './api';
import { Empty, ErrorMessage } from './components';
import type { Language, Translate } from './i18n';

interface Page { videos: VideoMapping[]; next_before: string; more: boolean }

export function VideoMappings({ roots, t, language }: { roots: Root[]; t: Translate; language: Language }) {
  const available = roots.filter(root => root.monitoring && root.permissions.includes('read') && root.permissions.includes('list'));
  const [selected, setSelected] = useState('');
  const root = available.find(item => item.id === selected)?.id ?? available[0]?.id ?? '';
  const [revision, setRevision] = useState(0);
  const [page, setPage] = useState<Page>({ videos: [], next_before: '', more: false });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const extra = useRef<AbortController>();
  useEffect(() => {
    extra.current?.abort(); extra.current = undefined;
    if (!root) return;
    const controller = new AbortController();
    setBusy(true); setError(''); setPage({ videos: [], next_before: '', more: false });
    request<Page>(`videos?${query({ root })}`, { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) setPage(value); })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => { controller.abort(); extra.current?.abort(); extra.current = undefined; };
  }, [root, revision]);
  async function loadMore() {
    if (busy || extra.current || !page.more) return;
    const controller = new AbortController(); extra.current = controller;
    setBusy(true); setError('');
    try {
      const next = await request<Page>(`videos?${query({ root, before: page.next_before })}`, { signal: controller.signal });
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
    <div className="monitor-toolbar">
      <select className="root-select" value={root} aria-label={t('locations')} disabled={busy} onChange={event => setSelected(event.target.value)}>{available.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}</select>
      <button className="button" disabled={busy} onClick={() => setRevision(value => value + 1)}><RotateCw size={16} />{t('refresh')}</button>
    </div>
    <p className="muted monitor-help">{t('video_catalog_hint')}</p>
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {page.videos.length ? <div className="file-table-wrap"><table className="file-table video-table"><thead><tr><th>{t('video_source')}</th><th>{t('video_mapping_status')}</th><th className="column-date">{t('video_updated')}</th></tr></thead><tbody>{page.videos.map(item => <tr key={item.id}>
      <td><p className="video-path">{item.path || t('video_path_unavailable')}</p><p className="muted video-id">{t('video_identifier', { id: item.id })}</p><p className="muted">{t('video_mapping_revision', { revision: item.mapping_revision })}{item.media_type ? ` · ${item.media_type}` : ''}{item.size_bytes !== undefined ? ` · ${bytes(item.size_bytes)}` : ''}</p></td>
      <td><p>{t(`video_state_${item.state}`)}</p>{item.reason ? <p className="muted">{t(`video_reason_${item.reason}`)}</p> : null}{item.can_verify && item.state !== 'tracked' ? <button className="button" disabled={busy} onClick={() => verify(item)}>{t('video_verify')}</button> : null}</td>
      <td className="column-date">{date.format(item.updated_ms)}</td>
    </tr>)}</tbody></table></div> : <Empty loading={busy}>{t(busy ? 'loading' : 'video_catalog_empty')}</Empty>}
    {page.more ? <div className="load-more"><button className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button></div> : null}
  </section>;
}
