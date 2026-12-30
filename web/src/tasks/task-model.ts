import type { Translate } from '../i18n';
import type { Job, TaskActivity, Upload } from '../api';

// Use the server's calendar digits, never reinterpret midnight in the browser's zone.
export function taskLabel(number: string | undefined, t: Translate, mixed = false): string {
  const match = /^([FUMI])(\d{2})(\d{2})(\d{3,})-\d{4}$/.exec(number ?? '');
  if (!match) return number ?? '';
  const [, category, month, day, ordinal] = match;
  return t('dailyTaskLabel', {
    month: Number(month), day: Number(day),
    kind: t(mixed ? 'dailyTask' + category : 'dailyTask'),
    number: ordinal.replace(/^0+(?=\d)/, ''),
  });
}

export type TaskKind = TaskActivity['kind'];
export type TaskCategory = 'files' | 'uploads' | 'media' | 'indexing';
export type TaskStatusGroup = 'active' | 'attention' | 'completed' | 'cancelled';
export type TaskSortField = 'updated' | 'kind' | 'state' | 'size';
export type TaskSortDir = 'asc' | 'desc';

export type MediaDiscardReason = 'ready' | 'reading' | 'placing' | 'published' | 'check';

export interface MediaDiscardInfo {
  attempt: string;
  placed: boolean;
  saved_path?: string;
  reason: MediaDiscardReason;
  proof?: string;
}

/**
 * 仅依据后端返回的 discard 字段判断暂存成品删除资格，严禁根据文件名、路径或 decision 推算。
 */
export function discardEligibility(discard?: MediaDiscardInfo): {
  visible: boolean;
  canDiscard: boolean;
  reason?: MediaDiscardReason;
  placed: boolean;
} {
  if (!discard) {
    return { visible: false, canDiscard: false, placed: false };
  }
  return {
    visible: true,
    canDiscard: discard.reason === 'ready' && Boolean(discard.proof),
    reason: discard.reason,
    placed: discard.placed,
  };
}

export function placementAction(job?: Job): 'save' | 'retry' | 'verify' | 'none' {
  if (!job) return 'save';
  if (job.state === 'partial' || job.state === 'needs_verification') return 'verify';
  if (job.state !== 'failed' && job.state !== 'stopped') return 'none';
  const result = job.result;
  if (job.confirmed_bytes || job.confirmed_items || result?.target_path ||
      result?.target_identity || result?.target_version || (result?.phase && result.phase !== 'copying')) {
    return 'verify';
  }
  return 'retry';
}

export interface TaskRow extends TaskActivity {
  cancel?: string;
  finish?: string;
  finalPath?: string;
  confirmedItems?: number;
  confirmedBytes?: number;
}

export interface TaskFilter {
  q: string;
  kindFilter: string;
  statusGroup: '' | TaskStatusGroup;
  from: string;
  through: string;
  mineOnly: boolean;
}

export interface TaskSummary {
  total: number;
  active: number;
  attention: number;
  completed: number;
  cancelled: number;
}

export const EMPTY_TASK_FILTER: TaskFilter = {
  q: '',
  kindFilter: '',
  statusGroup: '',
  from: '',
  through: '',
  mineOnly: false,
};

export const ACTIVE_JOBS = new Set(['queued', 'running', 'stopping']);
export const ACTIVE_UPLOADS = new Set([
  'preparing',
  'registered',
  'receiving',
  'ready',
  'committing',
  'cancelling',
]);
export const ACTIVE_STATES = new Set([
  ...ACTIVE_JOBS,
  ...ACTIVE_UPLOADS,
  'leased',
  'monitor_initializing',
  'monitor_reconciling',
]);

export const ATTENTION_STATES = new Set([
  'failed',
  'needs_verification',
  'needs_review',
  'invalidated',
  'attempts_exhausted',
  'monitor_degraded',
  'monitor_scan_paused',
]);

export const CANCELLED_STATES = new Set(['cancelled', 'stopped']);

export const TASK_KINDS: readonly TaskKind[] = [
  'copy',
  'move',
  'delete',
  'acl',
  'upload',
  'upload_finalize',
  'upload_cleanup',
  'heif_export',
  'media_place',
  'media_cleanup',
  'protocol_upload',
  'media_verification',
  'media_encoding',
  'gallery_scan',
  'gallery_image',
  'monitor_scan',
];

export const TASK_KIND_LABEL_KEYS: Record<TaskKind, string> = {
  copy: 'typeCopy',
  move: 'typeMove',
  delete: 'typeDelete',
  acl: 'typeACL',
  upload: 'typeUpload',
  upload_finalize: 'taskUploadFinalize',
  upload_cleanup: 'taskUploadCleanup',
  heif_export: 'heifExport',
  media_place: 'mediaPlace',
  media_cleanup: 'mediaCleanup',
  protocol_upload: 'taskProtocolUpload',
  media_verification: 'taskMediaVerification',
  media_encoding: 'taskMediaEncoding',
  gallery_scan: 'taskGalleryScan',
  gallery_image: 'taskGalleryImage',
  monitor_scan: 'taskMonitorScan',
};

export const TASK_STATE_LABEL_KEYS: Record<string, string> = {
  leased: 'mediaTask_leased',
  invalidated: 'mediaTask_invalidated',
  attempts_exhausted: 'mediaTask_attempts_exhausted',
  needs_review: 'mediaTask_needs_review',
  reported: 'completed',
};

/**
 * 将后端 jobs、uploads 与 task-activity 三路任务统一归并为主列表结构。
 */
export function mergeTaskRows(
  jobs: readonly Job[],
  uploads: readonly Upload[],
  activity: readonly TaskActivity[],
): TaskRow[] {
  return [
    ...jobs.map(job => ({
      id: job.id,
      task_number: job.task_number,
      kind: job.kind,
      state: job.state,
      updated_ms: job.updated_ms,
      path: job.request.source_path,
      error_code: job.error_code,
      confirmedItems: job.confirmed_items,
      confirmedBytes: job.confirmed_bytes,
      cancel: ACTIVE_JOBS.has(job.state) ? `jobs/${job.id}/cancel` : undefined,
      finalPath: job.result?.target_path,
    })),
    ...uploads.map(upload => ({
      id: upload.id,
      task_number: upload.task_number,
      kind: 'upload' as const,
      state: upload.state,
      updated_ms: upload.updated_ms,
      path: upload.path,
      error_code: upload.error_code,
      expected_size: upload.expected_size,
      cancel: ACTIVE_UPLOADS.has(upload.state) || upload.state === 'needs_verification'
        ? `uploads/${upload.id}/cancel`
        : undefined,
      finish: upload.state === 'ready' || upload.state === 'committing'
        ? `uploads/${upload.id}/complete`
        : undefined,
      finalPath: upload.final_path,
    })),
    ...activity,
  ].sort((a, b) => b.updated_ms - a.updated_ms);
}

/**
 * 返回任务所属业务分类，用于分类筛选与分组展示。
 */
export function taskCategory(kind: TaskKind): TaskCategory {
  switch (kind) {
    case 'copy':
    case 'move':
    case 'delete':
    case 'acl':
      return 'files';
    case 'upload':
    case 'upload_finalize':
    case 'upload_cleanup':
    case 'protocol_upload':
      return 'uploads';
    case 'media_verification':
    case 'media_encoding':
    case 'heif_export':
    case 'media_place':
    case 'media_cleanup':
      return 'media';
    case 'gallery_scan':
    case 'gallery_image':
    case 'monitor_scan':
      return 'indexing';
  }
}

/**
 * 将底层任务状态归一化为四组语义状态。
 */
export function taskStatusGroup(
  row: Pick<TaskRow, 'state' | 'error_code' | 'cleanup_error_code'>,
): TaskStatusGroup {
  if (ACTIVE_STATES.has(row.state)) return 'active';
  if (CANCELLED_STATES.has(row.state)) return 'cancelled';
  if (ATTENTION_STATES.has(row.state) || Boolean(row.error_code) || Boolean(row.cleanup_error_code)) {
    return 'attention';
  }
  return 'completed';
}

export function hasActiveTasks(rows: readonly TaskRow[]): boolean {
  return rows.some(row => ACTIVE_STATES.has(row.state));
}

export function summarizeTasks(rows: readonly TaskRow[]): TaskSummary {
  const summary: TaskSummary = {
    total: rows.length,
    active: 0,
    attention: 0,
    completed: 0,
    cancelled: 0,
  };
  for (const row of rows) {
    summary[taskStatusGroup(row)] += 1;
  }
  return summary;
}

function dateStartMs(value: string): number | null {
  if (!value) return null;
  const parsed = new Date(`${value}T00:00:00`).getTime();
  return Number.isNaN(parsed) ? null : parsed;
}

function dateEndMs(value: string): number | null {
  if (!value) return null;
  const parsed = new Date(`${value}T00:00:00`);
  if (Number.isNaN(parsed.getTime())) return null;
  parsed.setDate(parsed.getDate() + 1);
  return parsed.getTime();
}

export function isFilterActive(filter: TaskFilter): boolean {
  return Boolean(
    filter.q.trim() ||
      filter.kindFilter ||
      filter.statusGroup ||
      filter.from ||
      filter.through ||
      filter.mineOnly,
  );
}

/**
 * 按关键词、类型/分类、状态组、日期区间与账号归属筛选任务列表。
 */
export function filterTasks(
  rows: readonly TaskRow[],
  filter: TaskFilter,
  resolveText: (row: TaskRow) => string,
): TaskRow[] {
  const terms = filter.q.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const fromMs = dateStartMs(filter.from);
  const untilMs = dateEndMs(filter.through);

  return rows.filter(row => {
    if (filter.mineOnly && row.other_account) return false;
    if (filter.statusGroup && taskStatusGroup(row) !== filter.statusGroup) return false;
    if (filter.kindFilter) {
      if (filter.kindFilter.startsWith('cat:')) {
        if (taskCategory(row.kind) !== filter.kindFilter.slice(4)) return false;
      } else if (row.kind !== filter.kindFilter) {
        return false;
      }
    }
    if (fromMs !== null && (row.updated_ms <= 0 || row.updated_ms < fromMs)) return false;
    if (untilMs !== null && (row.updated_ms <= 0 || row.updated_ms >= untilMs)) return false;
    if (terms.length > 0) {
      const haystack = resolveText(row).toLowerCase();
      if (!terms.every(term => haystack.includes(term))) return false;
    }
    return true;
  });
}

function sizeMetric(row: TaskRow): number {
  if (row.confirmedBytes !== undefined) return row.confirmedBytes;
  if (row.expected_size !== undefined) return row.expected_size;
  if (row.scanned_entries !== undefined) return row.scanned_entries;
  return -1;
}

const STATE_ORDER: Record<TaskStatusGroup, number> = {
  active: 0,
  attention: 1,
  completed: 2,
  cancelled: 3,
};

/**
 * 对筛选后的任务执行稳定多列排序。
 */
export function sortTasks(
  rows: readonly TaskRow[],
  field: TaskSortField,
  dir: TaskSortDir,
  labelOf?: (row: TaskRow) => string,
): TaskRow[] {
  const factor = dir === 'asc' ? 1 : -1;
  return [...rows].sort((a, b) => {
    let cmp = 0;
    if (field === 'updated') {
      cmp = a.updated_ms - b.updated_ms;
    } else if (field === 'size') {
      cmp = sizeMetric(a) - sizeMetric(b);
    } else if (field === 'state') {
      cmp = STATE_ORDER[taskStatusGroup(a)] - STATE_ORDER[taskStatusGroup(b)];
      if (cmp === 0) cmp = a.state.localeCompare(b.state);
    } else if (field === 'kind') {
      const aLabel = labelOf ? labelOf(a) : a.kind;
      const bLabel = labelOf ? labelOf(b) : b.kind;
      cmp = aLabel.localeCompare(bLabel);
    }
    if (cmp !== 0) return cmp * factor;
    if (a.updated_ms !== b.updated_ms) return b.updated_ms - a.updated_ms;
    return a.id.localeCompare(b.id);
  });
}

/**
 * 对任意数组进行安全分页并自动修正越界页码。
 */
export function paginateItems<T>(items: readonly T[], page: number, pageSize: number) {
  const safeSize = Math.max(1, pageSize);
  const total = items.length;
  const totalPages = Math.max(1, Math.ceil(total / safeSize));
  const safePage = Math.min(Math.max(1, page), totalPages);
  const offset = (safePage - 1) * safeSize;
  const sliced = items.slice(offset, offset + safeSize);
  return {
    items: sliced,
    page: safePage,
    totalPages,
    total,
    start: total === 0 ? 0 : offset + 1,
    end: offset + sliced.length,
  };
}

function csvCell(value: string | number | undefined): string {
  const cell = value === undefined ? '' : String(value);
  // 防止 Excel / WPS 将前导 = + @ - 解析为公式
  const safe = /^[\s\uFEFF]*[=+@-]/u.test(cell) ? "'" + cell : cell;
  return '"' + safe.replaceAll('"', '""') + '"';
}

/**
 * 构建带 UTF-8 BOM 的 RFC 4180 安全 CSV 字符串。
 */
export function buildCsv(
  headers: readonly string[],
  rows: readonly (readonly (string | number | undefined)[])[],
): string {
  const headerLine = headers.map(cell => csvCell(cell)).join(',') + '\r\n';
  const body = rows.map(row => row.map(cell => csvCell(cell)).join(',') + '\r\n').join('');
  return '\uFEFF' + headerLine + body;
}

export function downloadCsv(filename: string, csv: string): void {
  const url = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/**
 * 计算媒体转码前后体积节省百分比（仅在输出小于输入且输入大于 0 时返回正百分比）。
 */
export function compressionSavings(sourceBytes: number, outputBytes?: number): number | null {
  if (!outputBytes || sourceBytes <= 0) return null;
  return Math.round(((sourceBytes - outputBytes) / sourceBytes) * 100);
}
