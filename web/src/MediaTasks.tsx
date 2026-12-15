import { useEffect, useState } from 'react';
import { Download, Play, RotateCw, Search, X } from 'lucide-react';
import { bytes, parentOf, post, query, reason, request, type Job, type Root } from './api';
import { Empty, ErrorMessage, Modal } from './components';
import type { Language, Translate } from './i18n';
import { buildCsv, compressionSavings, downloadCsv, placementAction } from './tasks/task-model';

interface MediaTask {
  root_id: string; proposed_name?: string; proposed_parent?: string; retention_hours?: number;
  low_savings?: boolean; can_notify?: boolean; rule_directory?: string;
  metrics?: { reason: string; codec?: string; width?: number; height?: number; fps?: number; bps?: number; duration_ms?: number; requests?: number; bytes?: number; fallback?: string };
  assessment?: { skip_bitrate_bps: number };
  id: string;
  path: string;
  state: string;
  source_bytes: number;
  output_bytes?: number;
  can_approve?: boolean;
  decision?: string;
  placement?: Job;
  mail_stamp?: number;
  review_mail?: 'pending' | 'sent' | 'needs_verification';
  report?: { outcome: string; observations: string[]; failure_code?: string };
}

type MediaStatusFilter = '' | 'pending' | 'approved' | 'rework' | 'failed';

function mediaTaskStatusKey(task: MediaTask): { labelKey: string; group: Exclude<MediaStatusFilter, ''> } {
  if (task.decision === 'approved') return { labelKey: 'mediaReview_approved', group: 'approved' };
  if (task.decision === 'rework') return { labelKey: 'mediaReview_rework', group: 'rework' };
  if (task.decision) return { labelKey: 'mediaReview_' + task.decision, group: 'pending' };
  if (task.output_bytes && task.report?.outcome !== 'input_failed') {
    return { labelKey: 'mediaReview_pending', group: 'pending' };
  }
  const outcomeKey = task.report?.outcome ?? task.state;
  const isFailure = outcomeKey === 'input_failed' || outcomeKey === 'failed' || Boolean(task.report?.failure_code);
  return {
    labelKey: 'mediaTask_' + outcomeKey,
    group: isFailure ? 'failed' : 'pending',
  };
}

function statusBadgeClass(group: Exclude<MediaStatusFilter, ''>): string {
  switch (group) {
    case 'approved':
      return 'status status-completed';
    case 'failed':
    case 'rework':
      return 'status status-failed';
    case 'pending':
      return 'status status-running';
  }
}

export function MediaTasks({
  openMedia,
  roots,
  t,
  embedded = false,
  onPendingCountChange,
}: {
  openMedia?: (id:string)=>void;
  roots: Root[];
  t: Translate;
  language?: Language;
  embedded?: boolean;
  onPendingCountChange?: (count: number) => void;
}) {
  const available = roots.filter(item => item.capabilities?.includes('media.verification.manage'));
  const [selected, setSelected] = useState('');
  const root = available.find(item => item.id === selected)?.id ?? available[0]?.id ?? '';
  const [items, setItems] = useState<MediaTask[]>();
  const [reload, setReload] = useState(0);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState('');
  const [directory, setDirectory] = useState('');
  const [cleanupSource, setCleanupSource] = useState(false);
  const [retention, setRetention] = useState('24');
  const [placementMessage, setPlacementMessage] = useState('');
  const [saving, setSaving] = useState(false);
  const [searchText, setSearchText] = useState('');
  const [statusFilter, setStatusFilter] = useState<MediaStatusFilter>('');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [aggregate, setAggregate] = useState(true);
  const [total, setTotal] = useState(0);
  const [pendingCount, setPending] = useState(0);
  const [keep, setKeep] = useState(true);
  const all = !selected;
  function rootLabel(id: string) { return available.find(v => v.id === id)?.label || id; }


  useEffect(() => {
    if (!root) return;
    const controller = new AbortController();
    setItems(undefined);
    setError('');
    setPreview('');
    const timer = window.setTimeout(() => {
      request<{ items: MediaTask[]; pending: number; total: number; aggregate: boolean }>('media-tasks?' +
        query({ root, all: all ? '1' : '0', page: String(page), limit: String(pageSize), q: searchText, status: statusFilter }),
        { signal: controller.signal })
        .then(value => {
          if (controller.signal.aborted) return;
          setPending(value.pending);
          setAggregate(value.aggregate);
          setTotal(value.total);
          const last = Math.max(1, Math.ceil(value.total / pageSize));
          if (page > last) setPage(last);
          else setItems(value.items);
        })
        .catch(failure => {
          if (!controller.signal.aborted) setError(reason(failure));
        });
    }, searchText.trim() ? 250 : 0);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [root, all, page, pageSize, reload, searchText, statusFilter]);

  useEffect(() => {
    onPendingCountChange?.(pendingCount);
  }, [pendingCount, onPendingCountChange]);

  const [mailChoice, chooseMail] = useState('');
  async function retryMail(task: MediaTask) {
    if (saving || !task.mail_stamp) return;
    setSaving(true);
    setError('');
    try {
      await post('media-tasks/' + encodeURIComponent(task.id) + '/retry-mail',
        { root_id: task.root_id, mail_stamp: task.mail_stamp, confirm: true });
      setItems(current => current?.map(item => item.id === task.id
        ? { ...item, review_mail: 'pending', mail_stamp: undefined } : item));
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setSaving(false);
      chooseMail('');
    }
  }

  async function decide(task: MediaTask, decision: 'approved' | 'rework') {
    if (saving) return;
    setSaving(true);
    setError('');
    try {
      await post('media-tasks/' + encodeURIComponent(task.id) + '/review', { root_id: task.root_id, decision });
      setReload(n => n + 1);
      setPreview('');
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setSaving(false);
    }
  }

  function openPreview(task: MediaTask) {
    chooseMail('');
    setPreview(task.id);
    setDirectory(task.placement?.request.target_parent || task.proposed_parent || parentOf(task.path));
    setKeep(true);
    setCleanupSource(false);
    setRetention(String(task.retention_hours || 24));
    setPlacementMessage('');
    setError('');
  }

  async function placeOutput(task: MediaTask) {
    const action = placementAction(task.placement);
    if (saving || !directory.trim() || (action !== 'save' && action !== 'retry')) return;
    setPlacementMessage('');
    setSaving(true);
    setError('');
    try {
      const placement = await post<Job>('media-tasks/' + encodeURIComponent(task.id) + '/place', {
        root_id: task.root_id, directory: directory.trim(),
        retry_of: action === 'retry' ? task.placement?.id : undefined,
        retain_hours: cleanupSource ? Number(retention) : 0,
      });
      setItems(current => current?.map(item => item.id === task.id ? { ...item, placement } : item));
      setKeep(!cleanupSource);
      setPlacementMessage(placement.state === 'queued' ? 'mediaPlaceQueued' : '');
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setSaving(false);
    }
  }

  async function publishOutput(task: MediaTask) {
    if (saving || task.placement?.state !== 'succeeded') return;
    setSaving(true);
    setError('');
    try {
      const result = await post<{ cleanup_error_code?: string }>('media-tasks/' + encodeURIComponent(task.id) + '/publish-placement', {
        root_id: task.root_id, placement_id: task.placement.id, keep_source: keep,
      });
      setPlacementMessage(result.cleanup_error_code ? 'mediaPublishCleanupPending' : 'mediaPlacedPublished');
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setSaving(false);
    }
  }

  const filtered = items || [];
  const paged = { items: filtered, page, total, totalPages: Math.max(1, Math.ceil(total / pageSize)), start: total ? (page - 1) * pageSize + 1 : 0, end: Math.min(page * pageSize, total) };
  if (!root) return null;
  const reviewed = items?.find(item => item.id === preview);
  const placement = placementAction(reviewed?.placement);
  const hasFilter = Boolean(searchText.trim() || statusFilter);

  function exportMediaCsv() {
    const headers = [t('video_source'), t('recordState'), t('size'), t('mediaColSavings')];
    const rows = filtered.map(task => {
      const { labelKey } = mediaTaskStatusKey(task);
      const savedPct = compressionSavings(task.source_bytes, task.output_bytes);
      const sizeText = bytes(task.source_bytes) + (task.output_bytes ? ` -> ${bytes(task.output_bytes)}` : '');
      const savingsText = savedPct !== null ? `${savedPct}%` : '';
      return [rootLabel(task.root_id) + '/' + task.path, t(labelKey), sizeText, savingsText];
    });
    downloadCsv(`nfm-media-review-${root}.csv`, buildCsv(headers, rows));
  }

  return (
    <section className={embedded ? 'tasks-section-embedded' : 'media-tasks'}>
      {!embedded ? (
        <div className="media-tasks-header">
          <h2>{t('settingsMedia')}</h2>
        </div>
      ) : null}

      {error ? <ErrorMessage code={error} t={t} /> : null}

      <div className="tasks-card">
        <div className="tasks-toolbar">
          <label className="tasks-filter-field">
            <span>{t('locations')}</span>
            <select
              aria-label={t('locations')}
              value={aggregate && all ? "" : root}
              disabled={saving}
              onChange={event => {
                setSelected(event.target.value);
                setPage(1);
              }}
            >
              {aggregate && <option value="">{t('mpAll')}</option>}
              {available.map(item => (
                <option key={item.id} value={item.id}>{item.label || item.id}</option>
              ))}
            </select>
          </label>

          <label className="tasks-filter-field is-search">
            <span>{t('search')}</span>
            <div className="tasks-search-box">
              <Search size={15} aria-hidden="true" />
              <input
                type="search"
                value={searchText}
                placeholder={t('mediaFilterSearch')}
                onChange={event => {
                  setSearchText(event.target.value);
                  setPage(1);
                }}
              />
              {searchText ? (
                <button
                  type="button"
                  className="icon-button tasks-search-clear"
                  aria-label={t('clearSelection')}
                  onClick={() => {
                    setSearchText('');
                    setPage(1);
                  }}
                >
                  <X size={13} aria-hidden="true" />
                </button>
              ) : null}
            </div>
          </label>

          <label className="tasks-filter-field">
            <span>{t('tasksFilterStatus')}</span>
            <select
              value={statusFilter}
              onChange={event => {
                setStatusFilter(event.target.value as MediaStatusFilter);
                setPage(1);
              }}
            >
              <option value="">{t('mediaStatusAll')}</option>
              <option value="pending">{t('mediaStatusPending')}</option>
              <option value="approved">{t('mediaStatusApproved')}</option>
              <option value="rework">{t('mediaStatusRework')}</option>
              <option value="failed">{t('mediaStatusFailed')}</option>
            </select>
          </label>

          <div className="tasks-toolbar-actions">
            {hasFilter ? (
              <button
                type="button"
                className="button"
                onClick={() => {
                  setSearchText('');
                  setStatusFilter('');
                  setPage(1);
                }}
              >
                {t('tasksResetFilters')}
              </button>
            ) : null}
            <button
              type="button"
              className="button"
              title={t('tasksExportCsv')}
              disabled={filtered.length === 0}
              onClick={exportMediaCsv}
            >
              <Download size={15} aria-hidden="true" />
              {t('mpPageCsv')}
            </button>
            <button
              type="button"
              className="button"
              disabled={saving}
              onClick={() => setReload(value => value + 1)}
            >
              <RotateCw size={15} aria-hidden="true" />
              {t('refresh')}
            </button>
          </div>
        </div>

        {!items ? (
          <Empty loading={!error}>{t(error ? 'noTasks' : 'loading')}</Empty>
        ) : items.length === 0 && !hasFilter ? (
          <Empty>{t('noTasks')}</Empty>
        ) : paged.items.length === 0 ? (
          <div className="tasks-empty-filtered">
            <p>{t('tasksFilteredEmpty')}</p>
            <button
              type="button"
              className="button"
              onClick={() => {
                setSearchText('');
                setStatusFilter('');
                setPage(1);
              }}
            >
              {t('tasksResetFilters')}
            </button>
          </div>
        ) : (
          <>
            <div className="tasks-table-wrap">
              <table className="tasks-table">
                <thead>
                  <tr>
                    <th>{t('video_source')}</th>
                    <th>{t('recordState')}</th>
                    <th>{t('mediaColSavings')}</th>
                    <th className="tasks-col-center">{t('tasksColActions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {paged.items.map(task => {
                    const { labelKey, group } = mediaTaskStatusKey(task);
                    const savedPct = compressionSavings(task.source_bytes, task.output_bytes);
                    const canPreview = Boolean(task.output_bytes && task.report?.outcome !== 'input_failed');
                    return (
                      <tr key={task.id} className={group === 'failed' ? 'is-attention-row' : undefined}>
                        <td data-label={t('video_source')}>
                          <div className="tasks-path-cell">
                            <span className="tasks-path-main">{aggregate && all ? rootLabel(task.root_id) + '/' : ''}{task.path}</span>
                            {task.rule_directory && <small>{t('mpRule')} · {task.rule_directory}</small>}
                            {task.low_savings && <span className="tasks-row-error">{t('mpSavings')}</span>}
                            {task.metrics && <details>
                              <summary>{t('mpDetail')}</summary>
                              <div>{t('mpWhy_' + task.metrics.reason) || task.metrics.reason}</div>
                              <div>{[task.metrics.codec, task.metrics.width && task.metrics.width+'×'+task.metrics.height,
                                task.metrics.fps && task.metrics.fps / 1000 + ' FPS', task.metrics.duration_ms && (task.metrics.duration_ms/1000).toFixed(1)+' s',
                                task.metrics.bps && (task.metrics.bps / 1e6).toFixed(2)+' Mbps'].filter(Boolean).join(' · ')}</div>
                              {!!task.assessment?.skip_bitrate_bps && <div>{t('mfRate')} · {task.assessment.skip_bitrate_bps / 1e6} Mbps</div>}
                              {!!task.metrics.requests && <div>Range · {task.metrics.requests} · {bytes(task.metrics.bytes || 0)} {task.metrics.fallback}</div>}
                            </details>}
                            {openMedia && <button type="button" className="text-button" onClick={()=>openMedia(task.id)}>{t('mcFold')}</button>}
                            {task.report?.failure_code ? (
                              <span className="tasks-row-error">{t(task.report.failure_code)}</span>
                            ) : null}
                          </div>
                        </td>
                        <td data-label={t('recordState')}>
                          <span className={statusBadgeClass(group)}>{t(labelKey)}</span>
                        </td>
                        <td data-label={t('mediaColSavings')} className="tasks-num-cell">
                          {bytes(task.source_bytes)}
                          {task.output_bytes ? ` → ${bytes(task.output_bytes)}` : ''}
                          {savedPct !== null && savedPct > 0 ? (
                            <span className="tasks-savings-badge">
                              {t('mediaSavedPercent', { percent: savedPct })}
                            </span>
                          ) : null}
                        </td>
                        <td data-label={t('tasksColActions')} className="tasks-actions-cell tasks-col-center">
                          <div className="tasks-row-actions is-single">
                            <button
                              type="button"
                              className="button"
                              disabled={saving || !canPreview}
                              onClick={() => {
                                if (canPreview) openPreview(task);
                              }}
                            >
                              <Play size={14} aria-hidden="true" />
                              {t('mediaReview_preview')}
                            </button>
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>

            <div className="tasks-pagination">
              <div className="tasks-pagination-info">
                <span>
                  {t('tasksPageSummary', {
                    start: paged.start,
                    end: paged.end,
                    total: paged.total,
                  })}
                </span>
                {hasFilter ? (
                  <span>{t('tasksPageFilteredNote', { all: items.length })}</span>
                ) : null}
              </div>

              <div className="tasks-pagination-controls">
                <label className="tasks-pagesize-label">
                  <span>{t('tasksPageSize')}</span>
                  <select
                    value={pageSize}
                    onChange={event => {
                      setPageSize(Number(event.target.value));
                      setPage(1);
                    }}
                  >
                    <option value={10}>10</option>
                    <option value={20}>20</option>
                    <option value={50}>50</option>
                  </select>
                </label>

                <div className="tasks-page-buttons">
                  <button
                    type="button"
                    className="button"
                    disabled={paged.page <= 1}
                    onClick={() => setPage(current => Math.max(1, current - 1))}
                  >
                    {t('tasksPrevPage')}
                  </button>
                  <span className="tasks-page-indicator">{paged.page} / {paged.totalPages}</span>
                  <button
                    type="button"
                    className="button"
                    disabled={paged.page >= paged.totalPages}
                    onClick={() => setPage(current => Math.min(paged.totalPages, current + 1))}
                  >
                    {t('tasksNextPage')}
                  </button>
                </div>
              </div>
            </div>
          </>
        )}
      </div>

      {reviewed ? (
        <Modal title={t('mediaReview_preview')} t={t} onClose={() => { if (!saving) setPreview(''); }}>
          <p className="video-path">{rootLabel(reviewed.root_id)}/{reviewed.path}</p>
          {reviewed.low_savings && <p role="alert">{t('mpSavings')}</p>}
          <video
            className="review-video"
            controls
            playsInline
            preload="metadata"
            src={'./api/v1/media-tasks/' + encodeURIComponent(reviewed.id) + '/preview?' + query({ root: reviewed.root_id })}
          />
          {reviewed.report?.observations.length ? (
            <ul>{reviewed.report.observations.map(value => <li key={value}>{t(value)}</li>)}</ul>
          ) : null}
          {error ? <ErrorMessage code={error} t={t} /> : null}
          {placementMessage && (placementMessage !== 'mediaPlaceQueued' || reviewed.placement?.state === 'queued') ? <p role="status">{t(placementMessage)}</p> : null}
          {reviewed.review_mail ? <p>{t('mediaReviewMail_' + reviewed.review_mail)}</p> : null}
          {reviewed.can_notify && reviewed.mail_stamp && reviewed.review_mail === 'needs_verification' && (
            mailChoice === reviewed.id ? <div className="mf-actions">
              <p>{t('mfMailWarn')}</p>
              <button type="button" className="button" disabled={saving} onClick={() => chooseMail('')}>{t('cancel')}</button>
              <button type="button" className="primary" disabled={saving} onClick={() => void retryMail(reviewed)}>{t('mfConfirmRetry')}</button>
            </div> : <button type="button" className="button" disabled={saving} onClick={() => chooseMail(reviewed.id)}>{t('mfRetry')}</button>
          )}
          {reviewed.placement ? <>
            <p>{t('mediaPlace')} · {t(reviewed.placement.state)}</p>
            {reviewed.placement.result?.target_path ? <p className="video-path">{reviewed.placement.result.target_path}</p> : null}
          </> : null}
          {placement === 'verify' ? <p role="alert">{t('mediaPlaceVerify')}</p> : null}
          {reviewed.decision !== 'rework' && (placement === 'save' || placement === 'retry') ? (
            <form onSubmit={event => { event.preventDefault(); void placeOutput(reviewed); }}>
              <label className="field">{t('mediaPlaceDir')}
                <input value={directory} onChange={event => setDirectory(event.target.value)} required disabled={saving} />
              </label>
              {reviewed.proposed_name && <p className="video-path">{rootLabel(reviewed.root_id)}/{directory === '.' ? '' : directory + '/'}{reviewed.proposed_name}</p>}
              {reviewed.retention_hours !== 0 && available.find(item => item.id === reviewed.root_id)?.permissions.includes('delete') ? <>
                <label className="field"><span><input type="checkbox" checked={cleanupSource} disabled={saving}
                  onChange={event => setCleanupSource(event.target.checked)} /> {t('mediaCleanupAfterPublish')}</span></label>
                {cleanupSource ? <label className="field">{t('mediaRetainHours')}
                  <input type="number" min={reviewed.retention_hours || 1} max={8760} value={retention} onChange={event => setRetention(event.target.value)} required disabled={saving} />
                </label> : null}
              </> : null}
              <button className="button" disabled={saving || (!!reviewed.low_savings && reviewed.decision !== "approved")}>{t(placement === 'retry' ? 'mediaPlaceRetry' : 'mediaPlace')}</button>
            </form>
          ) : null}
          {reviewed.placement?.state === 'succeeded' && reviewed.decision === 'approved' ? <>
            {!!reviewed.placement.request.retain_hours && reviewed.retention_hours !== 0 &&
              <label className="field"><span><input type="checkbox" checked={!keep} disabled={saving} onChange={e => setKeep(!e.target.checked)} /> {t('mediaCleanupAfterPublish')} · {reviewed.placement.request.retain_hours} h</span></label>}
            <button className="primary" type="button"
            disabled={saving} onClick={() => void publishOutput(reviewed)}>{t('mediaPublishPlaced')}</button></> : null}
          {reviewed.decision ? (
            <p role="status">{t('mediaReview_' + reviewed.decision)}</p>
          ) : (
            <div className="modal-actions">
              <button
                type="button"
                className="button"
                disabled={saving}
                onClick={() => void decide(reviewed, 'rework')}
              >
                {t('mediaReview_rework')}
              </button>
              <button
                type="button"
                className="primary"
                disabled={saving || !reviewed.can_approve}
                onClick={() => void decide(reviewed, 'approved')}
              >
                {t('mediaReview_approved')}
              </button>
            </div>
          )}
        </Modal>
      ) : null}
    </section>
  );
}
