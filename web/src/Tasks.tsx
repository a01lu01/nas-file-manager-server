import { taskLabel } from './tasks/task-model';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Check,
  Copy,
  Download,
  Film,
  Images,
  ListTodo,
  Move,
  RotateCw,
  ScanLine,
  Search,
  Trash2,
  Upload as UploadIcon,
  X,
  type LucideIcon,
} from 'lucide-react';
import { bytes, post, query, reason, request, type Job, type Root, type TaskActivity, type Upload } from './api';
import { Empty, ErrorMessage, Modal } from './components';
import type { Language, Translate } from './i18n';
import { MediaTasks, type MediaReviewTarget } from './MediaTasks';
import {
  buildCsv,
  downloadCsv,
  EMPTY_TASK_FILTER,
  filterTasks,
  hasActiveTasks,
  isFilterActive,
  mergeTaskRows,
  paginateItems,
  sortTasks,
  summarizeTasks,
  TASK_KIND_LABEL_KEYS,
  TASK_KINDS,
  TASK_STATE_LABEL_KEYS,
  taskStatusGroup,
  type TaskFilter,
  type TaskKind,
  type TaskRow,
  type TaskSortDir,
  type TaskSortField,
  type TaskStatusGroup,
} from './tasks/task-model';
import './tasks/tasks.css';

const KIND_ICONS: Record<TaskKind, LucideIcon> = {
  copy: Copy,
  move: Move,
  delete: Trash2,
  acl: ScanLine,
  upload: UploadIcon,
  upload_finalize: UploadIcon,
  upload_cleanup: Trash2,
  heif_export: Images,
  media_place: Film,
  media_cleanup: Trash2,
  protocol_upload: UploadIcon,
  media_verification: Film,
  media_encoding: Film,
  gallery_scan: Images,
  gallery_image: Images,
  monitor_scan: ScanLine,
};

function SortIndicator({
  active,
  dir,
}: {
  active: boolean;
  dir: TaskSortDir;
}) {
  if (!active) return <ArrowUpDown size={13} aria-hidden="true" />;
  return dir === 'asc'
    ? <ArrowUp size={13} aria-hidden="true" />
    : <ArrowDown size={13} aria-hidden="true" />;
}

export function Tasks({
  openMedia,
  reviewTarget,
  onCloseReview,
  returnToHistory,
  roots = [],
  t,
  language,
}: {
  openMedia?: (id:string)=>void;
  reviewTarget?: MediaReviewTarget;
  onCloseReview?: () => void;
  returnToHistory?: () => void;
  roots?: Root[];
  t: Translate;
  language: Language;
}) {
  const [jobs, setJobs] = useState<Job[]>([]);
  const [uploads, setUploads] = useState<Upload[]>([]);
  const [activity, setActivity] = useState<TaskActivity[]>([]);
  const [error, setError] = useState('');
  const [actionError, setActionError] = useState('');
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState('');
  const [lastUpdatedMs, setLastUpdatedMs] = useState(0);

  const [activeTab, setActiveTab] = useState<'queue' | 'media'>(reviewTarget ? 'media' : 'queue');
  const [filter, setFilter] = useState<TaskFilter>(EMPTY_TASK_FILTER);
  const [sortField, setSortField] = useState<TaskSortField>('updated');
  const [sortDir, setSortDir] = useState<TaskSortDir>('desc');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [detailTask, setDetailTask] = useState<TaskRow>();
  const [copiedId, setCopiedId] = useState(false);

  const mediaRoots = useMemo(
    () => roots.filter(item => item.capabilities?.includes('media.verification.manage')),
    [roots],
  );
  const [mediaPendingCount, setMediaPendingCount] = useState(0);

  const dateFmt = useMemo(
    () => new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }),
    [language],
  );
  const timeFmt = useMemo(
    () => new Intl.DateTimeFormat(language, { timeStyle: 'medium' }),
    [language],
  );

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    let inFlight = false;

    async function load() {
      window.clearTimeout(timer);
      if (inFlight || document.hidden || controller.signal.aborted) return;
      inFlight = true;
      let delay = 15000;
      try {
        const init = { signal: controller.signal };
        const [jobData, uploadData, extra] = await Promise.allSettled([
          request<{ jobs: Job[] }>('jobs', init),
          request<{ uploads: Upload[] }>('uploads', init),
          request<{ items: TaskActivity[] }>('task-activity', init),
        ]);
        if (controller.signal.aborted) return;
        const nextJobs = jobData.status === 'fulfilled' ? jobData.value.jobs : jobs;
        const nextUploads = uploadData.status === 'fulfilled' ? uploadData.value.uploads : uploads;
        const nextActivity = extra.status === 'fulfilled' ? extra.value.items : activity;

        if (jobData.status === 'fulfilled') setJobs(jobData.value.jobs);
        if (uploadData.status === 'fulfilled') setUploads(uploadData.value.uploads);
        if (extra.status === 'fulfilled') setActivity(extra.value.items);

        const failure = [jobData, uploadData, extra].find(result => result.status === 'rejected');
        setError(failure ? reason(failure.reason) : '');
        setLastUpdatedMs(Date.now());

        const merged = mergeTaskRows(nextJobs, nextUploads, nextActivity);
        if (hasActiveTasks(merged)) {
          delay = 3000;
        }
      } catch (failure) {
        if (!controller.signal.aborted) setError(reason(failure));
      } finally {
        inFlight = false;
        if (!controller.signal.aborted) {
          setLoading(false);
          if (!document.hidden) timer = window.setTimeout(load, delay);
        }
      }
    }
    void load();
    document.addEventListener('visibilitychange', load);
    return () => {
      controller.abort();
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', load);
    };
  }, [revision]);

  // 初次进入队列视图时静默查询一次媒体待核查角标数，避免管理员遗漏待审核成品
  useEffect(() => {
    if (!mediaRoots.length || activeTab === 'media') return;
    const controller = new AbortController();
    const firstRoot = mediaRoots[0].id;
    request<{ pending: number }>(
      'media-tasks?' + query({ root: firstRoot, all: '1', limit: '1' }),
      { signal: controller.signal },
    )
      .then(data => {
        if (!controller.signal.aborted) setMediaPendingCount(data.pending);
      })
      .catch(() => {
        // 媒体核查角标为辅助提示，拉取失败时不阻塞主队列
      });
    return () => controller.abort();
  }, [mediaRoots, activeTab, revision]);

  async function action(endpoint: string) {
    setBusy(endpoint);
    setActionError('');
    try {
      await post(endpoint, {});
      setDetailTask(undefined);
      setRevision(value => value + 1);
    } catch (failure) {
      setActionError(reason(failure));
    } finally {
      setBusy('');
    }
  }

  const all = useMemo(() => mergeTaskRows(jobs, uploads, activity), [jobs, uploads, activity]);
  const summary = useMemo(() => summarizeTasks(all), [all]);
  const hasOtherAccount = useMemo(() => all.some(row => row.other_account), [all]);
  const activePolling = useMemo(() => hasActiveTasks(all), [all]);

  const kindLabel = useCallback((kind: TaskKind) => t(TASK_KIND_LABEL_KEYS[kind]), [t]);
  const stateLabel = useCallback((state: string) => t(TASK_STATE_LABEL_KEYS[state] ?? state), [t]);

  const formatScale = useCallback(
    (row: TaskRow): string => {
      if (row.confirmedItems !== undefined && row.confirmedBytes !== undefined) {
        return t('progress', { count: row.confirmedItems, bytes: bytes(row.confirmedBytes) });
      }
      if (row.expected_size !== undefined) {
        return bytes(row.expected_size);
      }
      if (row.scanned_entries !== undefined) {
        return t('taskScannedEntries', { count: row.scanned_entries });
      }
      return '—';
    },
    [t],
  );

  const resolveSearchText = useCallback(
    (row: TaskRow) => {
      const errText = row.error_code ? t(row.error_code) : '';
      const cleanupText = row.cleanup_error_code ? t(row.cleanup_error_code) : '';
      const protoText = row.protocol === 'smb' ? 'SMB' : row.protocol === 'webdav' ? 'WebDAV' : '';
      return [
        kindLabel(row.kind),
        stateLabel(row.state),
        row.label ?? '',
        row.path ?? '',
        row.finalPath ?? '',
        row.other_account ? '' : row.id,
        row.task_number,
        taskLabel(row.task_number, t),
        protoText,
        errText,
        cleanupText,
      ].join(' ');
    },
    [kindLabel, stateLabel, t],
  );

  const filtered = useMemo(
    () => filterTasks(all, filter, resolveSearchText),
    [all, filter, resolveSearchText],
  );

  const sorted = useMemo(
    () => sortTasks(filtered, sortField, sortDir, row => kindLabel(row.kind)),
    [filtered, sortField, sortDir, kindLabel],
  );

  const paged = useMemo(() => paginateItems(sorted, page, pageSize), [sorted, page, pageSize]);

  function toggleSort(field: TaskSortField) {
    if (sortField === field) {
      setSortDir(prev => (prev === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortField(field);
      setSortDir(field === 'updated' || field === 'size' ? 'desc' : 'asc');
    }
    setPage(1);
  }

  function updateFilter(patch: Partial<TaskFilter>) {
    setFilter(prev => ({ ...prev, ...patch }));
    setPage(1);
  }

  function resetFilters() {
    setFilter(EMPTY_TASK_FILTER);
    setPage(1);
  }

  function toggleStatusCard(group: '' | TaskStatusGroup) {
    setActiveTab('queue');
    updateFilter({ statusGroup: filter.statusGroup === group ? '' : group });
  }

  function exportQueueCsv() {
    const headers = [
      t('tasksColType'),
      t('tasksColTarget'),
      t('locations'),
      t('tasksDetailProtocol'),
      t('tasksColState'),
      t('tasksColProgress'),
      t('tasksColUpdated'),
      t('tasksDetailError'),
    ];
    const rows = sorted.map(row => {
      const protocol = row.protocol === 'smb' ? 'SMB' : row.protocol === 'webdav' ? 'WebDAV' : '';
      const errorText = [
        row.error_code ? t(row.error_code) : '',
        row.cleanup_error_code ? t('taskCleanupError', { error: t(row.cleanup_error_code) }) : '',
      ]
        .filter(Boolean)
        .join(' | ');
      return [
        kindLabel(row.kind),
        row.path || row.label || '',
        row.path && row.label ? row.label : '',
        protocol,
        stateLabel(row.state),
        formatScale(row),
        row.updated_ms > 0 ? dateFmt.format(row.updated_ms) : '',
        errorText,
      ];
    });
    downloadCsv('nfm-tasks.csv', buildCsv(headers, rows));
  }

  async function copyTaskId(id: string) {
    try {
      await navigator.clipboard.writeText(id);
      setCopiedId(true);
      window.setTimeout(() => setCopiedId(false), 1800);
    } catch {
      // 剪贴板受限时保留手动框选复制
    }
  }

  const filterActive = isFilterActive(filter);

  return (
    <section className="tasks-page" aria-label={t('tasks')}>
      <div className="tasks-hero">
        <div className="tasks-hero-intro">
          <div className="tasks-hero-heading">
            <ListTodo size={18} aria-hidden="true" />
            <h2>{t('tasksCenterTitle')}</h2>
          </div>
          <p className="tasks-hero-desc">{t('tasksCenterDesc')}</p>
          <div className="tasks-polling-meta">
            <span className="tasks-polling-pill">
              <span className={`tasks-polling-dot${activePolling ? ' is-live' : ''}`} aria-hidden="true" />
              {t(activePolling ? 'tasksPollingActive' : 'tasksPollingIdle')}
            </span>
            {lastUpdatedMs > 0 ? (
              <span>{t('tasksLastUpdated', { time: timeFmt.format(lastUpdatedMs) })}</span>
            ) : null}
          </div>
        </div>

        <div className="tasks-hero-right">
          <div className="tasks-kpi-grid" role="group" aria-label={t('tasksFilterStatus')}>
            <button
              type="button"
              className={`tasks-kpi${filter.statusGroup === '' ? ' is-active' : ''}`}
              aria-pressed={filter.statusGroup === ''}
              onClick={() => toggleStatusCard('')}
            >
              <span className="tasks-kpi-label">{t('tasksStatAll')}</span>
              <strong className="tasks-kpi-value">{summary.total}</strong>
            </button>
            <button
              type="button"
              className={`tasks-kpi is-running${filter.statusGroup === 'active' ? ' is-active' : ''}`}
              aria-pressed={filter.statusGroup === 'active'}
              onClick={() => toggleStatusCard('active')}
            >
              <span className="tasks-kpi-label">{t('tasksStatActive')}</span>
              <strong className="tasks-kpi-value">{summary.active}</strong>
            </button>
            <button
              type="button"
              className={`tasks-kpi is-attention${filter.statusGroup === 'attention' ? ' is-active' : ''}`}
              aria-pressed={filter.statusGroup === 'attention'}
              onClick={() => toggleStatusCard('attention')}
            >
              <span className="tasks-kpi-label">{t('tasksStatAttention')}</span>
              <strong className="tasks-kpi-value">{summary.attention}</strong>
            </button>
            <button
              type="button"
              className={`tasks-kpi is-done${filter.statusGroup === 'completed' ? ' is-active' : ''}`}
              aria-pressed={filter.statusGroup === 'completed'}
              onClick={() => toggleStatusCard('completed')}
            >
              <span className="tasks-kpi-label">{t('tasksStatCompleted')}</span>
              <strong className="tasks-kpi-value">{summary.completed}</strong>
            </button>
          </div>

          <button
            type="button"
            className="button tasks-hero-refresh"
            onClick={() => {
              setActionError('');
              setRevision(value => value + 1);
            }}
          >
            <RotateCw size={15} aria-hidden="true" />
            {t('refresh')}
          </button>
        </div>
      </div>

      <nav className="tasks-tabs" role="tablist" aria-label={t('tasks')}>
        <button
          type="button"
          role="tab"
          aria-selected={activeTab === 'queue'}
          className={`tasks-tab${activeTab === 'queue' ? ' active' : ''}`}
          onClick={() => { onCloseReview?.(); setActiveTab('queue'); }}
        >
          <ListTodo size={16} aria-hidden="true" />
          <span>{t('tasksTabQueue')}</span>
          <span className="tasks-tab-pill">{summary.total}</span>
        </button>

        {mediaRoots.length > 0 ? (
          <button
            type="button"
            role="tab"
            aria-selected={activeTab === 'media'}
            className={`tasks-tab${activeTab === 'media' ? ' active' : ''}`}
            onClick={() => setActiveTab('media')}
          >
            <Film size={16} aria-hidden="true" />
            <span>{t('tasksTabMedia')}</span>
            {mediaPendingCount > 0 ? (
              <span className="tasks-tab-pill is-attention">{mediaPendingCount}</span>
            ) : null}
          </button>
        ) : null}
      </nav>

      {activeTab === 'queue' ? (
        <div role="tabpanel">
          {error || actionError ? <ErrorMessage code={actionError || error} t={t} /> : null}

          <div className="tasks-card">
            <div className="tasks-toolbar">
              <label className="tasks-filter-field is-search">
                <span>{t('search')}</span>
                <div className="tasks-search-box">
                  <Search size={15} aria-hidden="true" />
                  <input
                    type="search"
                    value={filter.q}
                    placeholder={t('tasksSearchPlaceholder')}
                    onChange={event => updateFilter({ q: event.target.value })}
                  />
                  {filter.q ? (
                    <button
                      type="button"
                      className="icon-button tasks-search-clear"
                      aria-label={t('clearSelection')}
                      onClick={() => updateFilter({ q: '' })}
                    >
                      <X size={13} aria-hidden="true" />
                    </button>
                  ) : null}
                </div>
              </label>

              <label className="tasks-filter-field">
                <span>{t('tasksFilterKind')}</span>
                <select
                  value={filter.kindFilter}
                  onChange={event => updateFilter({ kindFilter: event.target.value })}
                >
                  <option value="">{t('tasksFilterAllKinds')}</option>
                  <optgroup label={t('tasksFilterKind')}>
                    <option value="cat:files">{t('tasksCat_files')}</option>
                    <option value="cat:uploads">{t('tasksCat_uploads')}</option>
                    <option value="cat:media">{t('tasksCat_media')}</option>
                    <option value="cat:indexing">{t('tasksCat_indexing')}</option>
                  </optgroup>
                  <optgroup label="—">
                    {TASK_KINDS.map(kind => (
                      <option key={kind} value={kind}>{kindLabel(kind)}</option>
                    ))}
                  </optgroup>
                </select>
              </label>

              <label className="tasks-filter-field">
                <span>{t('tasksFilterStatus')}</span>
                <select
                  value={filter.statusGroup}
                  onChange={event => updateFilter({ statusGroup: event.target.value as '' | TaskStatusGroup })}
                >
                  <option value="">{t('recordAll')}</option>
                  <option value="active">{t('tasksStatusGroup_active')}</option>
                  <option value="attention">{t('tasksStatusGroup_attention')}</option>
                  <option value="completed">{t('tasksStatusGroup_completed')}</option>
                  <option value="cancelled">{t('tasksStatusGroup_cancelled')}</option>
                </select>
              </label>

              <label className="tasks-filter-field is-date">
                <span>{t('recordFrom')}</span>
                <input
                  type="date"
                  value={filter.from}
                  onChange={event => updateFilter({ from: event.target.value })}
                />
              </label>

              <label className="tasks-filter-field is-date">
                <span>{t('recordThrough')}</span>
                <input
                  type="date"
                  value={filter.through}
                  onChange={event => updateFilter({ through: event.target.value })}
                />
              </label>

              {hasOtherAccount ? (
                <label className="tasks-filter-field">
                  <span>{t('tasksFilterScope')}</span>
                  <select
                    value={filter.mineOnly ? 'mine' : 'all'}
                    onChange={event => updateFilter({ mineOnly: event.target.value === 'mine' })}
                  >
                    <option value="all">{t('tasksScopeAll')}</option>
                    <option value="mine">{t('tasksScopeMine')}</option>
                  </select>
                </label>
              ) : null}

              <div className="tasks-toolbar-actions">
                {filterActive ? (
                  <button type="button" className="button" onClick={resetFilters}>
                    {t('tasksResetFilters')}
                  </button>
                ) : null}
                <button
                  type="button"
                  className="button"
                  disabled={sorted.length === 0}
                  onClick={exportQueueCsv}
                >
                  <Download size={15} aria-hidden="true" />
                  {t('tasksExportCsv')}
                </button>
              </div>
            </div>

            {!all.length ? (
              <Empty loading={loading}>{t(loading ? 'loading' : 'noTasks')}</Empty>
            ) : paged.items.length === 0 ? (
              <div className="tasks-empty-filtered">
                <p>{t('tasksFilteredEmpty')}</p>
                <button type="button" className="button" onClick={resetFilters}>
                  {t('tasksResetFilters')}
                </button>
              </div>
            ) : (
              <>
                <div className="tasks-table-wrap">
                  <table className="tasks-table">
                    <thead>
                      <tr>
                        <th aria-sort={sortField === 'kind' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                          <button
                            type="button"
                            className={`tasks-sort-btn${sortField === 'kind' ? ' is-sorted' : ''}`}
                            onClick={() => toggleSort('kind')}
                          >
                            {t('tasksColType')}
                            <SortIndicator active={sortField === 'kind'} dir={sortDir} />
                          </button>
                        </th>
                        <th>{t('tasksColTarget')}</th>
                        <th aria-sort={sortField === 'state' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                          <button
                            type="button"
                            className={`tasks-sort-btn${sortField === 'state' ? ' is-sorted' : ''}`}
                            onClick={() => toggleSort('state')}
                          >
                            {t('tasksColState')}
                            <SortIndicator active={sortField === 'state'} dir={sortDir} />
                          </button>
                        </th>
                        <th aria-sort={sortField === 'size' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                          <button
                            type="button"
                            className={`tasks-sort-btn${sortField === 'size' ? ' is-sorted' : ''}`}
                            onClick={() => toggleSort('size')}
                          >
                            {t('tasksColProgress')}
                            <SortIndicator active={sortField === 'size'} dir={sortDir} />
                          </button>
                        </th>
                        <th className="tasks-col-center" aria-sort={sortField === 'updated' ? (sortDir === 'asc' ? 'ascending' : 'descending') : 'none'}>
                          <button
                            type="button"
                            className={`tasks-sort-btn${sortField === 'updated' ? ' is-sorted' : ''}`}
                            onClick={() => toggleSort('updated')}
                          >
                            {t('tasksColUpdated')}
                            <SortIndicator active={sortField === 'updated'} dir={sortDir} />
                          </button>
                        </th>
                        <th className="tasks-col-center">{t('tasksColActions')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {paged.items.map(task => {
                        const Icon = KIND_ICONS[task.kind];
                        const statusGrp = taskStatusGroup(task);
                        const hasDetail = !task.other_account && task.kind !== 'gallery_scan' && task.kind !== 'monitor_scan';
                        return (
                          <tr
                            key={`${task.kind}:${task.id}`}
                            className={statusGrp === 'attention' ? 'is-attention-row' : undefined}
                          >
                            <td>
                              <div className="tasks-type-cell">
                                <span className="tasks-type-icon">
                                  <Icon size={17} aria-hidden="true" />
                                </span>
                                <div className="tasks-type-meta">
                                  <strong>{kindLabel(task.kind)}</strong>
                                  {task.task_number && <small className="tasks-path-sub" title={task.task_number}>{taskLabel(task.task_number, t)}</small>}
                                  {task.protocol || task.other_account ? (
                                    <div className="tasks-tag-row">
                                      {task.protocol ? (
                                        <span className="tasks-mini-tag">
                                          {task.protocol === 'smb' ? 'SMB' : 'WebDAV'}
                                        </span>
                                      ) : null}
                                      {task.other_account ? (
                                        <span className="tasks-mini-tag">{t('taskOtherAccount')}</span>
                                      ) : null}
                                    </div>
                                  ) : null}
                                </div>
                              </div>
                            </td>

                            <td data-label={t('tasksColTarget')}>
                              <div className="tasks-path-cell">
                                <span className="tasks-path-main">{task.path || task.label || '—'}</span>
                                {task.path && task.label ? (
                                  <span className="tasks-path-sub">{task.label}</span>
                                ) : null}
                                {task.error_code ? (
                                  <span className="tasks-row-error">{t(task.error_code)}</span>
                                ) : null}
                                {task.cleanup_error_code ? (
                                  <span className="tasks-row-error">
                                    {t('taskCleanupError', { error: t(task.cleanup_error_code) })}
                                  </span>
                                ) : null}
                              </div>
                            </td>

                            <td data-label={t('tasksColState')}>
                              <span className={`status status-${task.state}`}>{stateLabel(task.state)}</span>
                            </td>

                            <td data-label={t('tasksColProgress')} className="tasks-num-cell">
                              {formatScale(task)}
                            </td>

                            <td data-label={t('tasksColUpdated')} className="tasks-time-cell tasks-col-center">
                              {task.updated_ms > 0 ? dateFmt.format(task.updated_ms) : '—'}
                            </td>

                            <td data-label={t('tasksColActions')} className="tasks-actions-cell tasks-col-center">
                              {(() => {
                                const canOpenMedia = Boolean(
                                  openMedia && (task.kind === 'media_verification' || task.kind === 'media_encoding'),
                                );
                                const actionsClass = canOpenMedia && task.finish
                                  ? 'tasks-row-actions is-quad'
                                  : 'tasks-row-actions';
                                return (
                                  <div className={actionsClass}>
                                    {canOpenMedia && (!task.finish || actionsClass.includes('is-quad')) ? (
                                      <button
                                        type="button"
                                        className="button"
                                        onClick={() => openMedia?.(task.id)}
                                      >
                                        {t('mcFold')}
                                      </button>
                                    ) : null}
                                    {!canOpenMedia || task.finish ? (
                                      <button
                                        type="button"
                                        className="button"
                                        disabled={!!busy || !task.finish}
                                        onClick={() => {
                                          if (task.finish) void action(task.finish);
                                        }}
                                      >
                                        {t('finish')}
                                      </button>
                                    ) : null}
                                    <button
                                      type="button"
                                      className="button danger-text"
                                      disabled={!!busy || !task.cancel}
                                      onClick={() => {
                                        if (task.cancel) void action(task.cancel);
                                      }}
                                    >
                                      {t('cancelTask')}
                                    </button>
                                    <button
                                      type="button"
                                      className="button"
                                      disabled={!hasDetail}
                                      onClick={() => {
                                        if (hasDetail) {
                                          setCopiedId(false);
                                          setDetailTask(task);
                                        }
                                      }}
                                    >
                                      {t('details')}
                                    </button>
                                  </div>
                                );
                              })()}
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
                    {filterActive ? (
                      <span>{t('tasksPageFilteredNote', { all: all.length })}</span>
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
        </div>
      ) : (
        <div role="tabpanel">
          <MediaTasks
            openMedia={openMedia}
            reviewTarget={reviewTarget}
            onCloseReview={onCloseReview}
            returnToHistory={returnToHistory}
            roots={roots}
            t={t}
            language={language}
            embedded
            onPendingCountChange={setMediaPendingCount}
          />
        </div>
      )}

      {detailTask ? (
        <Modal
          title={`${t('tasksDetailTitle')} · ${kindLabel(detailTask.kind)}`}
          t={t}
          onClose={() => setDetailTask(undefined)}
        >
          <dl className="tasks-detail-list">
            <div>
              <dt>{t('taskID')}</dt>
              <dd className="tasks-detail-id-row">
                {detailTask.task_number && <span title={detailTask.task_number}>{taskLabel(detailTask.task_number, t)}</span>}
                <code>{detailTask.id}</code>
                <button
                  type="button"
                  className="button"
                  onClick={() => void copyTaskId(detailTask.id)}
                >
                  {copiedId ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
                  {t(copiedId ? 'tasksCopied' : 'tasksCopyId')}
                </button>
              </dd>
            </div>
            <div>
              <dt>{t('tasksColState')}</dt>
              <dd>
                <span className={`status status-${detailTask.state}`}>{stateLabel(detailTask.state)}</span>
              </dd>
            </div>
            {detailTask.path ? (
              <div>
                <dt>{t('tasksDetailSource')}</dt>
                <dd>{detailTask.path}</dd>
              </div>
            ) : null}
            {detailTask.finalPath ? (
              <div>
                <dt>{t('tasksDetailTarget')}</dt>
                <dd>{detailTask.finalPath}</dd>
              </div>
            ) : null}
            {detailTask.label ? (
              <div>
                <dt>{t('locations')}</dt>
                <dd>{detailTask.label}</dd>
              </div>
            ) : null}
            {detailTask.protocol ? (
              <div>
                <dt>{t('tasksDetailProtocol')}</dt>
                <dd>{detailTask.protocol === 'smb' ? 'SMB' : 'WebDAV'}</dd>
              </div>
            ) : null}
            <div>
              <dt>{t('tasksColProgress')}</dt>
              <dd>{formatScale(detailTask)}</dd>
            </div>
            {detailTask.updated_ms > 0 ? (
              <div>
                <dt>{t('tasksColUpdated')}</dt>
                <dd>{dateFmt.format(detailTask.updated_ms)}</dd>
              </div>
            ) : null}
            {detailTask.error_code || detailTask.cleanup_error_code ? (
              <div>
                <dt>{t('tasksDetailError')}</dt>
                <dd className="tasks-row-error">
                  {detailTask.error_code ? t(detailTask.error_code) : null}
                  {detailTask.error_code && detailTask.cleanup_error_code ? ' · ' : null}
                  {detailTask.cleanup_error_code
                    ? t('taskCleanupError', { error: t(detailTask.cleanup_error_code) })
                    : null}
                </dd>
              </div>
            ) : null}
          </dl>

          {detailTask.finish || detailTask.cancel ? (
            <div className="modal-actions">
              {detailTask.cancel ? (
                <button
                  type="button"
                  className="button danger-text"
                  disabled={!!busy}
                  onClick={() => void action(detailTask.cancel!)}
                >
                  {t('cancelTask')}
                </button>
              ) : null}
              {detailTask.finish ? (
                <button
                  type="button"
                  className="primary"
                  disabled={!!busy}
                  onClick={() => void action(detailTask.finish!)}
                >
                  {t('finish')}
                </button>
              ) : null}
            </div>
          ) : null}
        </Modal>
      ) : null}
    </section>
  );
}
