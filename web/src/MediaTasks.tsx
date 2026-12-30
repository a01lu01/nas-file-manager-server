import { SavedOutputAction } from './SavedOutputAction';
import { taskLabel } from './tasks/task-model';
import { useEffect, useRef, useState } from 'react';
import { AlertTriangle, CheckCircle2, Download, ExternalLink, Film, FolderOpen, Mail, Play, RotateCw, Search, Trash2, X } from 'lucide-react';
import { bytes, parentOf, post, query, reason, request, type Job, type Root } from './api';
import { OptionSwitch, StatusBadge } from './admin-ui';
import { Empty, ErrorMessage, Modal } from './components';
import type { Language, Translate } from './i18n';
import {
  buildCsv,
  compressionSavings,
  discardEligibility,
  downloadCsv,
  placementAction,
  type MediaDiscardInfo,
} from './tasks/task-model';

function splitSourcePath(filePath: string): { name: string; dir: string } {
  const normalized = filePath.replace(/\/+$/, '');
  const idx = normalized.lastIndexOf('/');
  if (idx < 0) return { name: normalized, dir: '' };
  return { name: normalized.slice(idx + 1), dir: normalized.slice(0, idx) };
}

function statusTone(group: Exclude<MediaStatusFilter, ''>): 'ok' | 'danger' | 'warn' | 'active' {
  switch (group) {
    case 'approved':
      return 'ok';
    case 'failed':
      return 'danger';
    case 'rework':
      return 'warn';
    case 'pending':
      return 'active';
  }
}

export type MediaReviewTarget = { root: string; id: string };

export interface MediaTask {
  task_number?: string;
  manual?: boolean;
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
  discard?: MediaDiscardInfo;
  mail_stamp?: number;
  review_mail?: 'pending' | 'sending' | 'sent' | 'failed' | 'not_sent' | 'needs_verification';
  report?: { outcome: string; observations: string[]; failure_code?: string };
}

export function MediaDiscardDialog({
  task,
  loading,
  saving,
  error,
  t,
  onCancel,
  onConfirm,
}: {
  task?: MediaTask;
  loading: boolean;
  saving: boolean;
  error: string;
  t: Translate;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  const eligibility = discardEligibility(task?.discard);
  const fileName = task ? splitSourcePath(task.path).name : '';
  return (
    <Modal title={t('mediaDiscardTitle')} t={t} busy={saving} onClose={onCancel}>
      <div className="media-discard-dialog">
        {loading ? (
          <Empty loading>{t('loading')}</Empty>
        ) : task ? (
          <>
            <dl className="media-discard-summary">
              <div>
                <dt>{t('savedKeep')}</dt>
                <dd>{task.path || fileName}</dd>
              </div>
              {task.discard?.saved_path && <div><dt>{t('savedTarget')}</dt><dd>{task.discard.saved_path}</dd></div>}
              <div>
                <dt>{t('mediaDiscardRelease')}</dt>
                <dd>{bytes(task.output_bytes ?? 0)}</dd>
              </div>
            </dl>
            <p className="media-discard-scope">{t('mediaDiscardScopeHint')}</p>
            {!eligibility.placed ? (
              <div className="media-review-alert is-warn" role="alert">
                <AlertTriangle size={16} aria-hidden="true" />
                <span>{t('mediaDiscardUnplacedWarn')}</span>
              </div>
            ) : null}
            {!eligibility.canDiscard ? (
              <div className="media-review-alert is-warn" role="alert">
                <AlertTriangle size={16} aria-hidden="true" />
                <span>{t(`mediaDiscardReason_${eligibility.reason ?? 'check'}`)}</span>
              </div>
            ) : null}
          </>
        ) : null}
        {error ? <ErrorMessage code={error} t={t} /> : null}
        <div className="modal-actions">
          <button type="button" className="button" disabled={saving} onClick={onCancel}>
            {t('cancel')}
          </button>
          <button
            type="button"
            className="danger"
            disabled={loading || saving || !eligibility.canDiscard}
            onClick={onConfirm}
          >
            {t('mediaDiscardConfirm')}
          </button>
        </div>
      </div>
    </Modal>
  );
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
  reviewTarget,
  onCloseReview,
  returnToHistory,
  roots,
  t,
  embedded = false,
  onPendingCountChange,
  onDiscardSuccess,
}: {
  openMedia?: (id:string)=>void;
  reviewTarget?: MediaReviewTarget;
  onCloseReview?: () => void;
  returnToHistory?: () => void;
  roots: Root[];
  t: Translate;
  language?: Language;
  embedded?: boolean;
  onPendingCountChange?: (count: number) => void;
  onDiscardSuccess?: (result: { released: number; discarded: true }) => void;
}) {
  const available = roots.filter(item => item.capabilities?.includes('media.verification.manage'));
  const [selected, setSelected] = useState('');
  const root = available.find(item => item.id === selected)?.id ?? available[0]?.id ?? '';
  const [items, setItems] = useState<MediaTask[]>();
  const [reload, setReload] = useState(0);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState('');
  const [directTask, setDirectTask] = useState<MediaTask>();
  const [directError, setDirectError] = useState('');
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
  const [videoFailed, setVideoFailed] = useState(false);
  const [playerUnmounted, setPlayerUnmounted] = useState(false);
  const [discardOpen, setDiscardOpen] = useState(false);
  const [discardLoading, setDiscardLoading] = useState(false);
  const [discardTask, setDiscardTask] = useState<MediaTask>();
  const [discardError, setDiscardError] = useState('');
  const [discardNotice, setDiscardNotice] = useState('');
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const discardLock = useRef(false);
  const discardAbortRef = useRef<AbortController | null>(null);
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
    setDirectTask(undefined);
    setDirectError('');
    if (!reviewTarget) return;
    const controller = new AbortController();
    request<MediaTask>('media-tasks/' + encodeURIComponent(reviewTarget.id) + '?' + query({ root: reviewTarget.root }),
      { signal: controller.signal })
      .then(task => {
        if (controller.signal.aborted) return;
        openPreview(task);
        setDirectTask(task);
      })
      .catch(failure => { if (!controller.signal.aborted) setDirectError(reason(failure)); });
    return () => controller.abort();
  }, [reviewTarget]);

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
      closePreview();
    } catch (failure) {
      setError(reason(failure));
    } finally {
      setSaving(false);
    }
  }

  function stopAndUnmountPlayer() {
    const el = videoRef.current;
    if (el) {
      try {
        el.pause();
        el.removeAttribute('src');
        el.load();
      } catch {
        // 忽略测试/受限环境下未实现的媒体方法
      }
    }
    setPlayerUnmounted(true);
  }

  function refreshDiscardDetail(task: MediaTask) {
    discardAbortRef.current?.abort();
    const ctrl = new AbortController();
    discardAbortRef.current = ctrl;
    setDiscardLoading(true);
    setDiscardError('');
    request<MediaTask>(
      'media-tasks/' + encodeURIComponent(task.id) + '?' + query({ root: task.root_id }),
      { signal: ctrl.signal },
    )
      .then(fresh => {
        if (ctrl.signal.aborted) return;
        setDiscardTask(fresh);
        setItems(current => current?.map(item => item.id === fresh.id ? fresh : item));
        setDirectTask(current => current?.id === fresh.id ? fresh : current);
      })
      .catch(failure => {
        if (!ctrl.signal.aborted) setDiscardError(reason(failure));
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setDiscardLoading(false);
      });
  }

  function openDiscardDialog(task: MediaTask) {
    // 确认前必须停止并卸载当前页面播放器，再拉取最新详情与 proof。
    stopAndUnmountPlayer();
    setDiscardTask(task);
    setDiscardOpen(true);
    refreshDiscardDetail(task);
  }

  function closeDiscardDialog() {
    if (discardLock.current) return;
    discardAbortRef.current?.abort();
    setDiscardOpen(false);
    setDiscardTask(undefined);
    setDiscardError('');
    setPlayerUnmounted(false);
  }

  async function confirmDiscard() {
    const target = discardTask;
    const discard = target?.discard;
    if (!target || !discard || discard.reason !== 'ready' || !discard.proof || discardLock.current) return;
    discardLock.current = true;
    setSaving(true);
    setDiscardError('');
    try {
      const result = await post<{ released: number; discarded: true }>(
        'media-tasks/' + encodeURIComponent(target.id) + '/discard',
        {
          root_id: target.root_id,
          attempt: discard.attempt,
          proof: discard.proof,
          confirm: true,
        },
      );
      discardAbortRef.current?.abort();
      setDiscardOpen(false);
      setDiscardTask(undefined);
      setPlayerUnmounted(false);
      setDiscardNotice(t('mediaDiscardSuccess', { size: bytes(result.released) }));
      setReload(n => n + 1);
      onDiscardSuccess?.(result);
      closePreview();
    } catch (failure) {
      const code = reason(failure);
      setDiscardError(
        code === 'media_output_not_ready'
          ? 'mediaDiscardErr_notReady'
          : code === 'active_transfer'
            ? 'mediaDiscardErr_active'
            : code === 'precondition_failed'
              ? 'mediaDiscardErr_stale'
              : code,
      );
      // 409 / 412 冲突时仅刷新详情，禁止自动重放。
      if (code === 'media_output_not_ready' || code === 'active_transfer' || code === 'precondition_failed') {
        refreshDiscardDetail(target);
      }
    } finally {
      setSaving(false);
      discardLock.current = false;
    }
  }

  function openPreview(task: MediaTask) {
    chooseMail('');
    setVideoFailed(false);
    setPlayerUnmounted(false);
    setDiscardOpen(false);
    setDiscardTask(undefined);
    setDiscardError('');
    setDiscardNotice('');
    setPreview(task.id);
    setDirectory(task.placement?.request.target_parent || task.proposed_parent || parentOf(task.path));
    setKeep(true);
    setCleanupSource(false);
    setRetention(String(task.retention_hours || 24));
    setPlacementMessage('');
    setError('');
  }

  function closePreview() {
    discardAbortRef.current?.abort();
    setDiscardOpen(false);
    setDiscardTask(undefined);
    setDiscardError('');
    setPlayerUnmounted(false);
    setPreview('');
    setDirectTask(undefined);
    onCloseReview?.();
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
      setDirectTask(current => current?.id === task.id ? { ...current, placement } : current);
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
  if (!root && !reviewTarget) return null;
  const reviewed = (reviewTarget ? directTask : undefined) ?? items?.find(item => item.id === preview);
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
      {discardNotice ? (
        <p className="settings-banner settings-banner-success" role="status">
          <CheckCircle2 size={16} aria-hidden="true" />
          <span>{discardNotice}</span>
        </p>
      ) : null}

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
                    const { name: fileName, dir: fileDir } = splitSourcePath(task.path);
                    const rootName = rootLabel(task.root_id);
                    const dirLine = aggregate && all
                      ? (fileDir ? `${rootName} / ${fileDir}` : rootName)
                      : (fileDir || rootName);
                    const fullPath = `${rootName}/${task.path}`;
                    return (
                      <tr key={task.id} className={group === 'failed' ? 'is-attention-row' : undefined}>
                        <td data-label={t('video_source')} className="media-source-cell">
                          <div className="tasks-path-cell media-path-cell">
                            <span className="tasks-path-main media-path-name" title={fullPath}>{fileName}</span>
                            <span className="tasks-path-sub media-path-dir" title={dirLine}>{dirLine}</span>
                            {task.task_number && <span className="media-path-meta" title={task.task_number}>{taskLabel(task.task_number, t)}</span>}
                            {task.rule_directory && (
                              <span className="media-path-meta" title={`${t('mpRule')} · ${task.rule_directory}`}>
                                {t('mpRule')} · {task.rule_directory}
                              </span>
                            )}
                            {task.low_savings && <span className="tasks-row-error">{t('mpSavings')}</span>}
                            {task.metrics && <details className="media-row-details">
                              <summary>{t('mpDetail')}</summary>
                              <div>{t('mpWhy_' + task.metrics.reason) || task.metrics.reason}</div>
                              <div>{[task.metrics.codec, task.metrics.width && task.metrics.width+'×'+task.metrics.height,
                                task.metrics.fps && task.metrics.fps / 1000 + ' FPS', task.metrics.duration_ms && (task.metrics.duration_ms/1000).toFixed(1)+' s',
                                task.metrics.bps && (task.metrics.bps / 1e6).toFixed(2)+' Mbps'].filter(Boolean).join(' · ')}</div>
                              {!!task.assessment?.skip_bitrate_bps && <div>{t('mfRate')} · {task.assessment.skip_bitrate_bps / 1e6} Mbps</div>}
                              {!!task.metrics.requests && <div>Range · {task.metrics.requests} · {bytes(task.metrics.bytes || 0)} {task.metrics.fallback}</div>}
                            </details>}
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
                          <div className={`tasks-row-actions ${openMedia ? 'is-pair' : 'is-single'}`}>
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
                            {openMedia ? (
                              <button
                                type="button"
                                className="button"
                                onClick={() => openMedia(task.id)}
                              >
                                <ExternalLink size={14} aria-hidden="true" />
                                {t('mcFold')}
                              </button>
                            ) : null}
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

      {reviewTarget && !reviewed ? (
        <Modal title={t('mediaReview_open')} t={t} onClose={closePreview}>
          {directError ? <ErrorMessage code={directError} t={t} /> : <Empty loading>{t('loading')}</Empty>}
          {returnToHistory && <div className="modal-actions">
            <button type="button" className="button" onClick={returnToHistory}>{t('mcHistory')}</button>
          </div>}
        </Modal>
      ) : null}
      {reviewed ? (() => {
        const { labelKey, group } = mediaTaskStatusKey(reviewed);
        const { name: reviewFileName, dir: reviewDir } = splitSourcePath(reviewed.path);
        const reviewRootLabel = rootLabel(reviewed.root_id);
        const reviewFullPath = `${reviewRootLabel}/${reviewed.path}`;
        const reviewDirLine = reviewDir ? `${reviewRootLabel} / ${reviewDir}` : reviewRootLabel;
        const reviewSaved = compressionSavings(reviewed.source_bytes, reviewed.output_bytes);
        const showPlaceForm = reviewed.decision !== 'rework' && (placement === 'save' || placement === 'retry');
        const showPublish = !reviewed.manual && reviewed.placement?.state === 'succeeded' && reviewed.decision === 'approved';
        const showPanel = Boolean(
          reviewed.report?.observations.length ||
          reviewed.review_mail ||
          reviewed.placement ||
          placement === 'verify' ||
          showPlaceForm ||
          showPublish,
        );
        return (
          <Modal title={t('mediaReview_preview')} t={t} busy={saving} onClose={closePreview}>
            <div className="media-review-modal">
              <div className="media-review-summary">
                <div className="media-review-summary-head">
                  <span className="media-review-icon" aria-hidden="true">
                    <Film size={18} />
                  </span>
                  <div className="media-review-summary-meta">
                    <strong title={reviewFullPath}>{reviewFileName}</strong>
                    {reviewed.task_number && <span title={reviewed.task_number}>{taskLabel(reviewed.task_number, t)}</span>}
                    <span title={reviewDirLine}>{reviewDirLine}</span>
                  </div>
                  <StatusBadge tone={statusTone(group)}>{t(labelKey)}</StatusBadge>
                </div>
                <div className="media-review-metrics">
                  <span className="media-review-size">
                    {bytes(reviewed.source_bytes)}
                    {reviewed.output_bytes ? ` → ${bytes(reviewed.output_bytes)}` : ''}
                  </span>
                  {reviewSaved !== null && reviewSaved > 0 ? (
                    <StatusBadge tone="ok">{t('mediaSavedPercent', { percent: reviewSaved })}</StatusBadge>
                  ) : null}
                </div>
              </div>

              {reviewed.low_savings ? (
                <div className="media-review-alert is-warn" role="alert">
                  <AlertTriangle size={16} aria-hidden="true" />
                  <span>{t('mpSavings')}</span>
                </div>
              ) : null}

              <div className="media-review-player">
                {!playerUnmounted ? (
                  <video
                    ref={videoRef}
                    key={reviewed.id}
                    className="review-video"
                    controls
                    playsInline
                    preload="metadata"
                    src={'./api/v1/media-tasks/' + encodeURIComponent(reviewed.id) + '/preview?' + query({ root: reviewed.root_id })}
                    onError={() => setVideoFailed(true)}
                    onLoadedMetadata={() => setVideoFailed(false)}
                  />
                ) : (
                  <p className="media-review-player-paused" role="status">{t('mediaDiscardPlayerStopped')}</p>
                )}
                {!playerUnmounted && videoFailed ? (
                  <p className="media-review-video-error" role="alert">
                    <AlertTriangle size={15} aria-hidden="true" />
                    <span>{t('mediaReviewPlaybackError')}</span>
                  </p>
                ) : null}
              </div>

              {error ? <ErrorMessage code={error} t={t} /> : null}
      {discardNotice ? (
        <p className="settings-banner settings-banner-success" role="status">
          <CheckCircle2 size={16} aria-hidden="true" />
          <span>{discardNotice}</span>
        </p>
      ) : null}
              {placementMessage && (placementMessage !== 'mediaPlaceQueued' || reviewed.placement?.state === 'queued') ? (
                <p className="notice settings-item-notice" role="status">{t(placementMessage)}</p>
              ) : null}

              {showPanel ? (
                <div className="media-review-panel">
                  {reviewed.report?.observations.length ? (
                    <div className="media-review-section">
                      <h4>{t('mediaReviewObservations')}</h4>
                      <ul className="media-review-observations">
                        {reviewed.report.observations.map(value => <li key={value}>{t(value)}</li>)}
                      </ul>
                    </div>
                  ) : null}

                  {reviewed.review_mail ? (
                    <div className="media-review-section media-review-mail-row">
                      <div className="media-review-inline">
                        <Mail size={15} aria-hidden="true" />
                        <span>{t('mediaReviewMail_' + reviewed.review_mail)}</span>
                      </div>
                      {reviewed.can_notify && reviewed.mail_stamp && (reviewed.review_mail === 'needs_verification' || reviewed.review_mail === 'failed') ? (
                        mailChoice === reviewed.id ? (
                          <div className="media-review-mail-confirm">
                            <p>{t('mfMailWarn')}</p>
                            <div className="media-review-inline">
                              <button type="button" className="button" disabled={saving} onClick={() => chooseMail('')}>{t('cancel')}</button>
                              <button type="button" className="primary" disabled={saving} onClick={() => void retryMail(reviewed)}>{t('mfConfirmRetry')}</button>
                            </div>
                          </div>
                        ) : (
                          <button type="button" className="button" disabled={saving} onClick={() => chooseMail(reviewed.id)}>{t('mfRetry')}</button>
                        )
                      ) : null}
                    </div>
                  ) : null}

                  {reviewed.placement ? (
                    <div className="media-review-section">
                      <div className="media-review-inline media-review-between">
                        <span className="media-review-section-label">{t('mediaPlace')}</span>
                        <StatusBadge tone={reviewed.placement.state === 'succeeded' ? 'ok' : reviewed.placement.state === 'failed' ? 'danger' : 'active'}>
                          {t(reviewed.placement.state)}
                        </StatusBadge>
                      </div>
                      {reviewed.placement.result?.target_path ? (
                        <code className="media-review-path-code" title={reviewed.placement.result.target_path}>
                          {reviewed.placement.result.target_path}
                        </code>
                      ) : null}
                    </div>
                  ) : null}

                  {placement === 'verify' ? (
                    <div className="media-review-alert is-warn" role="alert">
                      <AlertTriangle size={16} aria-hidden="true" />
                      <span>{t('mediaPlaceVerify')}</span>
                    </div>
                  ) : null}

                  {showPlaceForm ? (
                    <form className="media-review-section media-review-place-form" onSubmit={event => { event.preventDefault(); void placeOutput(reviewed); }}>
                      <label className="settings-field">
                        <span>{t('mediaPlaceDir')}</span>
                        <input value={directory} onChange={event => setDirectory(event.target.value)} required disabled={saving} />
                      </label>
                      {reviewed.proposed_name ? (
                        <div className="media-review-target-preview">
                          <FolderOpen size={14} aria-hidden="true" />
                          <code title={`${reviewRootLabel}/${directory === '.' ? '' : directory + '/'}${reviewed.proposed_name}`}>
                            {reviewRootLabel}/{directory === '.' ? '' : directory + '/'}{reviewed.proposed_name}
                          </code>
                        </div>
                      ) : null}
                      {reviewed.retention_hours !== 0 && available.find(item => item.id === reviewed.root_id)?.permissions.includes('delete') ? (
                        <div className="media-review-cleanup-row">
                          <OptionSwitch
                            label={t('mediaCleanupAfterPublish')}
                            checked={cleanupSource}
                            disabled={saving}
                            change={setCleanupSource}
                          />
                          {cleanupSource ? (
                            <label className="settings-field media-review-retain-field">
                              <span>{t('mediaRetainHours')}</span>
                              <input type="number" min={reviewed.retention_hours || 1} max={8760} value={retention} onChange={event => setRetention(event.target.value)} required disabled={saving} />
                            </label>
                          ) : null}
                        </div>
                      ) : null}
                      <div className="media-review-place-actions">
                        <button className="button" disabled={saving || (!!reviewed.low_savings && reviewed.decision !== 'approved')}>
                          {t(placement === 'retry' ? 'mediaPlaceRetry' : 'mediaPlace')}
                        </button>
                      </div>
                    </form>
                  ) : null}

                  {showPublish ? (
                    <div className="media-review-section media-review-publish-row">
                      {!!reviewed.placement?.request.retain_hours && reviewed.retention_hours !== 0 ? (
                        <OptionSwitch
                          label={`${t('mediaCleanupAfterPublish')} · ${reviewed.placement.request.retain_hours} h`}
                          checked={!keep}
                          disabled={saving}
                          change={next => setKeep(!next)}
                        />
                      ) : null}
                      <button className="primary" type="button" disabled={saving} onClick={() => void publishOutput(reviewed)}>
                        {t('mediaPublishPlaced')}
                      </button>
                    </div>
                  ) : null}
                </div>
              ) : null}

              {(() => {
                const eligibility = discardEligibility(reviewed.discard);
                return (
                  <div className="modal-actions media-review-footer">
                    <div className="media-review-footer-left">
                      {reviewTarget && returnToHistory ? (
                        <button type="button" className="button" disabled={saving} onClick={returnToHistory}>
                          {t('mcHistory')}
                        </button>
                      ) : null}
                      {(eligibility.placed || reviewed.placement?.state==='succeeded') && <SavedOutputAction root={reviewed.root_id} id={reviewed.id} t={t} disabled={saving}
                        before={stopAndUnmountPlayer} after={(partial,released)=>{
                          closePreview(); setReload(n=>n+1);
                          setDiscardNotice(t(partial?'savedPartial':'savedSuccess'));
                          if (!partial) onDiscardSuccess?.({discarded:true,released});
                        }}/>}
                      {eligibility.visible ? (
                        <button
                          type="button"
                          className="button danger-text"
                          disabled={saving || !eligibility.canDiscard}
                          title={!eligibility.canDiscard ? t(`mediaDiscardReason_${eligibility.reason ?? 'check'}`) : undefined}
                          onClick={() => openDiscardDialog(reviewed)}
                        >
                          <Trash2 size={14} aria-hidden="true" />
                          {t('mediaDiscardAction')}
                        </button>
                      ) : null}
                      {eligibility.visible && !eligibility.canDiscard ? (
                        <span className="media-discard-inline-reason">
                          {t(`mediaDiscardReason_${eligibility.reason ?? 'check'}`)}
                        </span>
                      ) : null}
                      {reviewed.decision ? (
                        <StatusBadge tone={reviewed.decision === 'approved' ? 'ok' : 'warn'}>
                          {reviewed.decision === 'approved' ? <CheckCircle2 size={13} aria-hidden="true" /> : null}
                          {t('mediaReview_' + reviewed.decision)}
                        </StatusBadge>
                      ) : null}
                    </div>
                    <div className="media-review-footer-right">
                      {reviewed.decision ? (
                        <button type="button" className="button" disabled={saving} onClick={closePreview}>{t('close')}</button>
                      ) : (
                        <>
                          <button type="button" className="button" disabled={saving} onClick={() => void decide(reviewed, 'rework')}>
                            {t('mediaReview_rework')}
                          </button>
                          <button type="button" className="primary" disabled={saving || !reviewed.can_approve} onClick={() => void decide(reviewed, 'approved')}>
                            {t('mediaReview_approved')}
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                );
              })()}
            </div>
          </Modal>
        );
      })() : null}
      {discardOpen ? (
        <MediaDiscardDialog
          task={discardTask}
          loading={discardLoading}
          saving={saving}
          error={discardError}
          t={t}
          onCancel={closeDiscardDialog}
          onConfirm={() => void confirmDiscard()}
        />
      ) : null}
    </section>
  );
}
