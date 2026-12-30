import type { ManagedShare } from '../api';

export const EXPIRING_SOON_MS = 7 * 24 * 60 * 60 * 1000;

export interface ShareLocalFilter {
  q: string;
  access: string;
  rootId: string;
}

export const EMPTY_SHARE_LOCAL_FILTER: ShareLocalFilter = {
  q: '',
  access: '',
  rootId: '',
};

export interface ShareSummary {
  total: number;
  active: number;
  protectedCount: number;
  attentionCount: number;
}

/** 判断有效分享链接是否将在 7 天内到期 */
export function isExpiringSoon(item: ManagedShare, now = Date.now()): boolean {
  return item.status === 'active' && item.expires_ms > now && item.expires_ms - now <= EXPIRING_SOON_MS;
}

/** 判断分享链接是否启用了访问保护（提取码或登记/账号限制） */
export function isProtectedShare(item: ManagedShare): boolean {
  return Boolean(item.passcode_required) || (item.access_mode ?? 'anonymous') !== 'anonymous';
}

/** 汇总当前页分享的统计概览数据 */
export function summarizeShares(items: readonly ManagedShare[], now = Date.now()): ShareSummary {
  let active = 0;
  let protectedCount = 0;
  let attentionCount = 0;
  for (const item of items) {
    if (item.status === 'active') active += 1;
    if (isProtectedShare(item)) protectedCount += 1;
    if (item.status !== 'active' || isExpiringSoon(item, now)) attentionCount += 1;
  }
  return {
    total: items.length,
    active,
    protectedCount,
    attentionCount,
  };
}

/** 根据本地筛选条件过滤当前页分享列表 */
export function filterShares(
  items: readonly ManagedShare[],
  filter: ShareLocalFilter,
  rootLabels: ReadonlyMap<string, string>,
): ManagedShare[] {
  const queryText = filter.q.trim().toLowerCase();
  return items.filter(item => {
    if (filter.access && (item.access_mode ?? 'anonymous') !== filter.access) return false;
    if (filter.rootId && item.root_id !== filter.rootId) return false;
    if (!queryText) return true;
    const rootLabel = rootLabels.get(item.root_id) ?? item.root_id;
    const haystack = [item.name, item.path, item.url, item.id, rootLabel]
      .filter((part): part is string => Boolean(part))
      .join('\0')
      .toLowerCase();
    return haystack.includes(queryText);
  });
}

function escapeCsvCell(value: string | number | undefined): string {
  const raw = value === undefined ? '' : String(value);
  const safe = /^[\s\uFEFF]*[=+@-]/u.test(raw) ? "'" + raw : raw;
  return '"' + safe.replaceAll('"', '""') + '"';
}

/** 构建带 UTF-8 BOM 并防御公式注入的 CSV 文本 */
export function buildSharesCsv(
  headers: readonly string[],
  rows: readonly (readonly (string | number | undefined)[])[],
): string {
  const lines = [headers.map(escapeCsvCell).join(',')];
  for (const row of rows) {
    lines.push(row.map(escapeCsvCell).join(','));
  }
  return '\uFEFF' + lines.join('\r\n') + '\r\n';
}
