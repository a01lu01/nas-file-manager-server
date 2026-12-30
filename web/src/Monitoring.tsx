import { watchReason } from './settings/settings-model';
import { useEffect, useRef, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  ChevronDown,
  ChevronUp,
  FileText,
  Film,
  FolderOpen,
  History,
  Info,
  Play,
  RotateCw,
} from 'lucide-react';
import { bytes, post, query, reason, request, type Root } from './api';
import { Empty, ErrorMessage } from './components';
import type { Language, Translate } from './i18n';
import { MonitorChanges } from './MonitorChanges';
import { HeaderInspection, InspectionBadge, type Inspection } from './HeaderInspection';
import { VideoRegistration } from './VideoRegistration';
import { emptyRecordFilter, exportRecords, RecordFilters, recordPage } from './RecordFilters';
import { VideoMappings } from './VideoMappings';
import './monitoring/monitoring.css';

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

const METRIC_KEYS = [
  'event_queue_depth',
  'coalesced_count',
  'queue_dropped_count',
  'kernel_overflow_count',
  'overflow_count',
  'dropped_count',
  'history_dropped_count',
] as const;

const ALERT_METRIC_KEYS = new Set<string>([
  'queue_dropped_count',
  'kernel_overflow_count',
  'overflow_count',
  'dropped_count',
  'history_dropped_count',
]);

function monitorStateTone(state?: string): string {
  if (state === 'watching') return 'is-ok';
  if (state === 'initializing' || state === 'reconciling' || state === 'on_demand') return 'is-active';
  if (state === 'degraded') return 'is-danger';
  return 'is-warn';
}

function candidateStateTone(state: string): string {
  if (state === 'confirmed_upload') return 'is-ok';
  if (state === 'writing') return 'is-active';
  if (state === 'awaiting_verification') return 'is-warn';
  return 'is-danger';
}

function isVideoPath(path: string): boolean {
  return /[^/]+\.(?:mov|mp4)$/i.test(path);
}

export function Monitoring({ roots, t, language }: { roots: Root[]; t: Translate; language: Language }) {
  const available = roots.filter(root => root.monitoring && root.permissions.includes('read'));
  const [selectedRoot, setRoot] = useState('');
  const selected = available.find(item => item.id === selectedRoot) ?? available[0];
  const root = selected?.id ?? '';
  const canList = Boolean(selected?.permissions.includes('list'));
  const [selectedView, setView] = useState<'files' | 'changes' | 'videos'>('files');
  const view = canList ? selectedView : 'files';
  const [revision, setRevision] = useState(0);
  const [filter, setFilter] = useState(emptyRecordFilter);
  const [status, setStatus] = useState<MonitorStatus>();
  const [page, setPage] = useState<CandidatePage>({ candidates: [], next_before: '', more: false });
  const [metricsOpen, setMetricsOpen] = useState(false);
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const extra = useRef<AbortController>();
  useEffect(() => {
    extra.current?.abort();
    if (!root) return;
    const controller = new AbortController();
    setBusy(true); setError(''); setStatus(undefined); setRowErrors({});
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
  function setCandidateError(id: string, code: string) {
    setRowErrors(previous => {
      if (!code && !previous[id]) return previous;
      const next = { ...previous };
      if (code) next[id] = code;
      else delete next[id];
      return next;
    });
  }
  if (!available.length) return <Empty>{t('monitor_disabled')}</Empty>;
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' });
  const numbers = new Intl.NumberFormat(language);
  const alertTotal = status
    ? status.queue_dropped_count + status.kernel_overflow_count + status.overflow_count + status.dropped_count + status.history_dropped_count
    : 0;
  const stateLabel = status ? t(`monitor_${status.state}`) : t('loading');
  const statusKpiTone = status?.state === 'degraded' || status?.scan_paused
    ? 'is-attention'
    : status?.state === 'watching'
      ? 'is-ok'
      : 'is-running';

  return <section className="monitor-page">
    <section className="monitor-hero" aria-label={t('monitoring')}>
      <div className="monitor-hero-main">
        <div className="monitor-hero-intro">
          <div className="monitor-hero-heading">
            <Activity size={20} />
            <h2>{t('monitor_hero_title')}</h2>
            {status ? <span className={`monitor-badge ${monitorStateTone(status.state)}`}>{stateLabel}</span> : null}
          </div>
          <p className="monitor-hero-desc">{t('monitor_hint')}</p>
          <div className="monitor-root-row">
            <label className="monitor-root-picker">
              <FolderOpen size={15} />
              <select
                className="root-select"
                aria-label={t('locations')}
                value={root}
                disabled={busy}
                onChange={event => setRoot(event.target.value)}
              >
                {available.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
              </select>
            </label>
          </div>
        </div>
        <div className="monitor-hero-right">
          <div className="monitor-kpi-grid">
            <div className={`monitor-kpi ${statusKpiTone}`}>
              <span className="monitor-kpi-label">{t('monitor_kpi_state')}</span>
              <strong className="monitor-kpi-value" title={stateLabel}>{stateLabel}</strong>
            </div>
            <div className="monitor-kpi">
              <span className="monitor-kpi-label">{t('monitor_kpi_watches')}</span>
              <strong className="monitor-kpi-value">{status ? numbers.format(status.watch_count) : '—'}</strong>
            </div>
            <div className={`monitor-kpi ${status && status.pending_count > 0 ? 'is-running' : ''}`}>
              <span className="monitor-kpi-label">{t('monitor_kpi_pending')}</span>
              <strong className="monitor-kpi-value">{status ? numbers.format(status.pending_count) : '—'}</strong>
            </div>
            <button
              type="button"
              className={`monitor-kpi is-interactive${metricsOpen ? ' is-active' : ''}${alertTotal > 0 ? ' is-attention' : ''}`}
              aria-expanded={metricsOpen}
              onClick={() => setMetricsOpen(open => !open)}
            >
              <span className="monitor-kpi-label">
                {t('monitor_kpi_queue')}
                {metricsOpen ? <ChevronUp size={13} /> : <ChevronDown size={13} />}
              </span>
              <strong className="monitor-kpi-value">
                {status ? numbers.format(status.event_queue_depth ?? 0) : '—'}
              </strong>
              <span className="monitor-kpi-sub">
                {status ? (alertTotal > 0 ? t('monitor_metrics_alerts', { count: numbers.format(alertTotal) }) : t('monitor_metrics_ok')) : t('monitor_metrics_toggle')}
              </span>
            </button>
          </div>
          <button
            type="button"
            className="button monitor-hero-refresh"
            disabled={busy}
            onClick={() => setRevision(value => value + 1)}
          >
            <RotateCw size={15} className={busy ? 'spin' : undefined} />
            {t('refresh')}
          </button>
        </div>
      </div>

      {status && metricsOpen ? <div className="monitor-metrics-panel" aria-label={t('monitor_metrics')}>
        <div className="monitor-metrics-head">
          <span>{t('monitor_metrics')}</span>
        </div>
        <dl className="monitor-metrics-grid">
          {METRIC_KEYS.map(key => {
            const count = status[key] ?? 0;
            const warn = ALERT_METRIC_KEYS.has(key) && count > 0;
            return <div key={key} className={`monitor-metric-item${warn ? ' is-warn' : ''}`}>
              <dt>{t(`monitor_${key}`)}</dt>
              <dd>{numbers.format(count)}</dd>
            </div>;
          })}
        </dl>
      </div> : null}
    </section>

    {status?.reconciliation_pending ? <div className="monitor-alert-banner" role="status">
      <div className="monitor-alert-text">
        <AlertTriangle size={17} />
        <p>{t(status.gap_code?.startsWith('watch_') ? watchReason(status.gap_code) : `monitor_${status.gap_code || 'gap'}`)}</p>
      </div>
      {status.scan_paused ? <button type="button" className="primary" disabled={busy} onClick={resume}>
        <Play size={15} />
        {t('monitor_resume')}
      </button> : null}
    </div> : null}
    {status?.error_code ? <ErrorMessage code={status.error_code === 'storage_failure' ? status.error_code : `monitor_${status.error_code}`} t={t} /> : null}
    {error ? <ErrorMessage code={error} t={t} /> : null}

    <div className="monitor-tabs" role="group" aria-label={t('monitor_views')}>
      <button type="button" className={`monitor-tab${view === 'files' ? ' active' : ''}`} aria-pressed={view === 'files'} onClick={() => setView('files')}>
        <FileText size={16} />
        {t('monitor_latest')}
      </button>
      <button type="button" className={`monitor-tab${view === 'changes' ? ' active' : ''}`} aria-pressed={view === 'changes'} disabled={!canList} onClick={() => setView('changes')}>
        <History size={16} />
        {t('monitor_changes')}
      </button>
      {canList ? <button type="button" className={`monitor-tab${view === 'videos' ? ' active' : ''}`} aria-pressed={view === 'videos'} onClick={() => setView('videos')}>
        <Film size={16} />
        {t('videos')}
      </button> : null}
    </div>

    {view === 'changes' ? <MonitorChanges root={root} revision={revision} t={t} language={language} />
      : view === 'videos' ? <VideoMappings roots={selected ? [selected] : []} embedded refresh={revision} t={t} language={language} />
      : <div className="monitor-card">
        <div className="monitor-card-note">
          <div className="monitor-card-note-text">
            <Info size={15} />
            <span>{t('monitor_inspection_hint')}</span>
          </div>
        </div>
        <RecordFilters
          embedded
          scope={root}
          value={filter}
          states={['writing', 'awaiting_verification', 'confirmed_upload'].map(value => ({ value, label: t(`monitor_${value}`) }))}
          onChange={setFilter}
          t={t}
          onExport={signal => exportRecords<CandidatePage, Candidate>(
            'file-monitoring/candidates',
            root,
            filter,
            result => result.candidates,
            [t('monitor_path'), t('monitor_status'), t('size'), t('monitor_observed')],
            item => [item.path, t(`monitor_${item.state}`), item.size_bytes, new Date(item.observed_ms).toISOString()],
            signal,
          )}
        />
        {page.candidates.length ? <div className="monitor-table-wrap">
          <table className="monitor-data-table">
            <thead>
              <tr>
                <th>{t('monitor_path')}</th>
                <th>{t('monitor_status')}</th>
                <th>{t('size')}</th>
                <th className="monitor-col-center">{t('monitor_observed')}</th>
                <th className="monitor-col-center">{t('monitor_col_actions')}</th>
              </tr>
            </thead>
            <tbody>
              {page.candidates.map(item => {
                const videoFile = isVideoPath(item.path);
                const canRegister = videoFile && canList;
                const rowError = rowErrors[item.id];
                const attention = item.state === 'awaiting_verification' || Boolean(rowError);
                return <tr key={item.id} className={attention ? 'is-attention-row' : undefined}>
                  <td data-label={t('monitor_path')}>
                    <div className="monitor-path-cell">
                      <div className="monitor-path-main">
                        <span className="monitor-path-icon">
                          {videoFile ? <Film size={14} /> : <FileText size={14} />}
                        </span>
                        <span>{item.path}</span>
                      </div>
                      {item.reason ? <p className="monitor-path-sub">{t(`monitor_${item.reason}`)}</p>
                        : item.state === 'confirmed_upload' ? <p className="monitor-path-sub">{t('monitor_submission_hint')}</p> : null}
                      {item.inspection ? <InspectionBadge inspection={item.inspection} t={t} language={language} /> : null}
                      {item.video_id ? <div className="monitor-meta-row">
                        <span className="monitor-id-tag">{t('video_identifier', { id: item.video_id })}</span>
                        {item.video_revision ? <span className="monitor-mini-tag">{t('video_mapping_revision', { revision: item.video_revision })}</span> : null}
                        {item.video_state ? <span className="monitor-mini-tag">{t(`video_state_${item.video_state}`)}</span> : null}
                      </div> : null}
                      {rowError ? <p className="monitor-row-error" role="alert">{t(rowError)}</p> : null}
                    </div>
                  </td>
                  <td data-label={t('monitor_status')}>
                    <span className={`monitor-badge ${candidateStateTone(item.state)}`}>{t(`monitor_${item.state}`)}</span>
                  </td>
                  <td data-label={t('size')} className="monitor-num-cell">{bytes(item.size_bytes)}</td>
                  <td data-label={t('monitor_observed')} className="monitor-time-cell monitor-col-center">
                    <time dateTime={new Date(item.observed_ms).toISOString()}>{date.format(item.observed_ms)}</time>
                  </td>
                  <td data-label={t('monitor_col_actions')} className="monitor-actions-cell monitor-col-center">
                    <div className="monitor-row-actions-2">
                      <HeaderInspection
                        root={root}
                        id={item.id}
                        version={item.version}
                        state={item.state}
                        ready={item.inspection_ready}
                        inspection={item.inspection}
                        disabled={busy}
                        slotOnly
                        t={t}
                        language={language}
                        onError={code => setCandidateError(item.id, code)}
                        onInspected={inspection => setPage(previous => ({
                          ...previous,
                          candidates: previous.candidates.map(candidate => candidate.id === item.id && candidate.version === item.version
                            ? { ...candidate, inspection }
                            : candidate),
                        }))}
                      />
                      <VideoRegistration
                        root={root}
                        id={item.id}
                        version={item.version}
                        ready={item.inspection_ready}
                        video={canRegister}
                        videoID={item.video_id}
                        revision={item.video_revision}
                        disabled={busy}
                        slotOnly
                        t={t}
                        onError={code => setCandidateError(item.id, code)}
                        onRegistered={(video_id, video_revision, video_state) => setPage(previous => ({
                          ...previous,
                          candidates: previous.candidates.map(candidate => candidate.id === item.id && candidate.version === item.version
                            ? { ...candidate, video_id, video_revision, video_state }
                            : candidate),
                        }))}
                      />
                    </div>
                  </td>
                </tr>;
              })}
            </tbody>
          </table>
        </div> : <Empty loading={busy}>{t(busy ? 'loading' : 'monitor_empty')}</Empty>}
        <div className="monitor-footer">
          <div className="monitor-footer-meta">
            <span>{t('monitor_footer_loaded', { count: numbers.format(page.candidates.length) })}</span>
            <span>·</span>
            <span>{t(page.more ? 'monitor_footer_more' : 'monitor_footer_end')}</span>
          </div>
          {page.more ? <button type="button" className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button> : null}
        </div>
      </div>}
  </section>;
}
