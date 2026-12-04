import { useEffect, useRef, useState } from 'react';
import { Activity, Play, RotateCw } from 'lucide-react';
import { bytes, post, query, reason, request, type Root } from './api';
import { Empty, ErrorMessage } from './components';
import type { Language, Translate } from './i18n';
import { MonitorChanges } from './MonitorChanges';
import { HeaderInspection, type Inspection } from './HeaderInspection';
import { VideoRegistration } from './VideoRegistration';
import { emptyRecordFilter, exportRecords, RecordFilters, recordPage } from './RecordFilters';
import { VideoMappings } from './VideoMappings';

interface MonitorStatus {
  state: string;
  watch_count: number;
  pending_count: number;
  reconciliation_pending: boolean;
  scan_paused: boolean;
  gap_code?: string;
  error_code?: string;
  updated_ms: number;
  overflow_count: number;
  coalesced_count: number;
  queue_dropped_count: number;
  kernel_overflow_count: number;
  history_dropped_count: number;
  dropped_count: number;
  event_queue_depth: number;
}
interface Candidate {
  id: string;
  path: string;
  state: string;
  size_bytes: number;
  observed_ms: number;
  reason?: string;
  version: string;
  inspection?: Inspection;
  inspection_ready: boolean;
  video_id?: string;
  video_revision?: number;
  video_state?: string;
}
interface CandidatePage { candidates: Candidate[]; next_before: string; more: boolean }

export function Monitoring({ roots, t, language }: { roots: Root[]; t: Translate; language: Language }) {
  const available = roots.filter(root => root.monitoring && root.permissions.includes('read'));
  const [selectedRoot, setRoot] = useState('');
  const selected = available.find(item => item.id === selectedRoot) ?? available[0];
  const root = selected?.id ?? '';
  const [selectedView, setView] = useState<'files' | 'changes' | 'videos'>('files');
  const view = selected?.permissions.includes('list') ? selectedView : 'files';
  const [revision, setRevision] = useState(0);
  const [filter, setFilter] = useState(emptyRecordFilter);
  const [status, setStatus] = useState<MonitorStatus>();
  const [page, setPage] = useState<CandidatePage>({ candidates: [], next_before: '', more: false });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const extra = useRef<AbortController>();
  useEffect(() => {
    extra.current?.abort();
    if (!root) return;
    const controller = new AbortController();
    setBusy(true); setError(''); setStatus(undefined);
    setPage({ candidates: [], next_before: '', more: false });
    const suffix = query({ root });
    Promise.all([
      request<MonitorStatus>(`file-monitoring?${suffix}`, { signal: controller.signal }),
      view === 'files' ? recordPage<CandidatePage>('file-monitoring/candidates', root, filter, value => value.candidates, controller.signal) : Promise.resolve({ candidates: [], next_before: '', more: false }),
    ]).then(([status, page]) => {
      if (!controller.signal.aborted) { setStatus(status); setPage(page); }
    }).catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => { controller.abort(); extra.current?.abort(); };
  }, [root, revision, view, filter]);
  async function loadMore() {
    if (busy || !page.more) return;
    const controller = new AbortController(); extra.current = controller;
    setBusy(true); setError('');
    try {
      const next = await recordPage<CandidatePage>('file-monitoring/candidates', root, filter, value => value.candidates, controller.signal, page.next_before);
      if (!controller.signal.aborted) setPage(previous => {
        const known = new Set(previous.candidates.map(item => item.id));
        return { ...next, candidates: [...previous.candidates, ...next.candidates.filter(item => !known.has(item.id))] };
      });
    } catch (error) { if (!controller.signal.aborted) setError(reason(error)); }
    finally { if (!controller.signal.aborted) setBusy(false); }
  }
  async function resume() {
    if (busy) return;
    const controller = new AbortController(); extra.current = controller;
    setBusy(true); setError('');
    try {
      await post('file-monitoring/resume', { root_id: root }, controller.signal);
      if (!controller.signal.aborted) setRevision(value => value + 1);
    } catch (error) { if (!controller.signal.aborted) { setError(reason(error)); setBusy(false); } }
  }
  if (!available.length) return <Empty>{t('monitor_disabled')}</Empty>;
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' });
  const numbers = new Intl.NumberFormat(language);
  return <section>
    <div className="monitor-toolbar">
      <select className="root-select" aria-label={t('locations')} value={root} disabled={busy} onChange={event => setRoot(event.target.value)}>{available.map(root => <option key={root.id} value={root.id}>{root.label || root.id}</option>)}</select>
      <button className="button" disabled={busy} onClick={() => setRevision(value => value + 1)}><RotateCw size={16} />{t('refresh')}</button>
    </div>
    <p className="muted monitor-help">{t('monitor_hint')}</p>
    {view === 'files' ? <p className="muted monitor-help">{t('monitor_inspection_hint')}</p> : null}
    {status ? <div className="monitor-summary"><span><Activity size={17} />{t(`monitor_${status.state}`)}</span><span>{t('monitor_directories', { count: status.watch_count })}</span><span>{t('monitor_pending', { count: status.pending_count })}</span></div> : null}
    {status ? <details className="monitor-metrics"><summary>{t('monitor_metrics')}</summary><dl>{(['event_queue_depth', 'coalesced_count', 'queue_dropped_count', 'kernel_overflow_count', 'overflow_count', 'dropped_count', 'history_dropped_count'] as const).map(key => <div key={key}><dt>{t(`monitor_${key}`)}</dt><dd>{numbers.format(status[key] ?? 0)}</dd></div>)}</dl></details> : null}
    {status?.reconciliation_pending ? <div className="monitor-warning"><p>{t(`monitor_${status.gap_code || 'gap'}`)}</p>{status.scan_paused ? <button className="button" disabled={busy} onClick={resume}><Play size={15} />{t('monitor_resume')}</button> : null}</div> : null}
    {status?.error_code ? <ErrorMessage code={status.error_code === 'storage_failure' ? status.error_code : `monitor_${status.error_code}`} t={t} /> : null}
    {error ? <ErrorMessage code={error} t={t} /> : null}
    <div className="monitor-tabs" role="group" aria-label={t('monitor_views')}>
      <button className={view === 'files' ? 'active' : ''} aria-pressed={view === 'files'} onClick={() => setView('files')}>{t('monitor_latest')}</button>
      <button className={view === 'changes' ? 'active' : ''} aria-pressed={view === 'changes'} disabled={!selected?.permissions.includes('list')} onClick={() => setView('changes')}>{t('monitor_changes')}</button>
      {selected?.permissions.includes('list') ? <button className={view === 'videos' ? 'active' : ''} aria-pressed={view === 'videos'} onClick={() => setView('videos')}>{t('videos')}</button> : null}
    </div>
    {view === 'changes' ? <MonitorChanges root={root} revision={revision} t={t} language={language} /> : view === 'videos' ? <VideoMappings roots={selected ? [selected] : []} embedded refresh={revision} t={t} language={language} /> : <>
      <RecordFilters scope={root} value={filter} states={['writing', 'awaiting_verification', 'confirmed_upload'].map(value => ({ value, label: t(`monitor_${value}`) }))}
        onChange={setFilter} t={t} onExport={signal => exportRecords<CandidatePage, Candidate>('file-monitoring/candidates', root, filter, result => result.candidates,
          [t('monitor_path'), t('monitor_status'), t('size'), t('monitor_observed')],
          item => [item.path, t(`monitor_${item.state}`), item.size_bytes, new Date(item.observed_ms).toISOString()], signal)} />
      {page.candidates.length ? <div className="file-table-wrap"><table className="file-table monitor-table"><thead><tr><th className="monitor-path">{t('monitor_path')}</th><th>{t('monitor_status')}</th><th className="column-size">{t('size')}</th><th className="column-date">{t('monitor_observed')}</th></tr></thead><tbody>{page.candidates.map(item => <tr key={item.id}><td className="monitor-path">{item.path}{item.reason ? <p className="muted">{t(`monitor_${item.reason}`)}</p> : item.state === 'confirmed_upload' ? <p className="muted">{t('monitor_submission_hint')}</p> : null}<HeaderInspection root={root} id={item.id} version={item.version} state={item.state} ready={item.inspection_ready} inspection={item.inspection} disabled={busy} t={t} language={language} onInspected={inspection => setPage(previous => ({ ...previous, candidates: previous.candidates.map(candidate => candidate.id === item.id && candidate.version === item.version ? { ...candidate, inspection } : candidate) }))} /><VideoRegistration root={root} id={item.id} version={item.version} ready={item.inspection_ready} video={/[^/]+\.(?:mov|mp4)$/i.test(item.path) && Boolean(selected?.permissions.includes('list'))} videoID={item.video_id} revision={item.video_revision} disabled={busy} t={t} onRegistered={(video_id, video_revision, video_state) => setPage(previous => ({ ...previous, candidates: previous.candidates.map(candidate => candidate.id === item.id && candidate.version === item.version ? { ...candidate, video_id, video_revision, video_state } : candidate) }))} /></td><td>{t(`monitor_${item.state}`)}</td><td className="column-size">{bytes(item.size_bytes)}</td><td className="column-date">{date.format(item.observed_ms)}</td></tr>)}</tbody></table></div> : <Empty loading={busy}>{t(busy ? 'loading' : 'monitor_empty')}</Empty>}
      {page.more ? <div className="load-more"><button className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button></div> : null}
    </>}
  </section>;
}
