import { shareImage, shareOffice } from './api';
import type { ApiEndpoint, ProbeEndpoint, ProbeResult, RequestValues } from './api-center-model';
import type { ApiRoot } from './api-scope';

export type Entry = { name: string; directory: boolean; version: string; size: number };
export type Policy = { operations: string[]; shares: string[]; acl_roots: { id: string; label: string }[] | null; groups: string[]; groups_source?: string };
export type ShareEntry = { type: string; name: string; permission: string };
export type Choice = {
  root?: ApiRoot;
  prepareFolder?: boolean;
  path?: string;
  entry?: Entry;
  upload?: { id: string; root_id: string; path: string; expected_size: number; received_bytes: number; state: string; final_path?: string };
  job?: { id: string };
  share?: { id: string; kind: string; root_id: string; status: string };
  policy?: Policy;
  account?: { name: string; id: string };
  batch?: { id: string; itemId?: string };
  permissions?: { share: string; revision: string; entries: ShareEntry[] };
  acl?: { revision: string; version: string; change_permission: boolean };
  after?: string;
  endpoint?: ProbeEndpoint;
  limit?: number;
  capabilities?: string[];
};
export const kinds = ['video', 'image', 'office', 'file', 'folder'];
export function shareKind(path: string, entry?: Entry) {
  if (entry?.directory) return 'folder';
  if (shareOffice.test(path)) return 'office';
  if (shareImage.test(path)) return 'image';
  return /\.(mp4|mov)$/i.test(path) ? 'video' : 'file';
}

export function validPath(path: string) {
  return !!path && path.split('/').every(v => v && v !== '.' && v !== '..' && !/[\\\u0000-\u001f]/.test(v)
    && !/^(\.nfm-internal$|\.nfm-upload-)/i.test(v));
}
export function child(parent: string, name: string) {
  return !parent || parent === '.' ? name : parent + '/' + name;
}
export function chunkPlan(size: number, received: number, limit = 8388608) {
  if (![size, received, limit].every(Number.isSafeInteger) || received < 0 || size < received || limit <= 0) return;
  return { size, received, remaining: size - received, length: Math.min(limit, 8388608, size - received) };
}

export function safeDiagnostic(operation: string, result: ProbeResult) {
  const error = (result.body as { error?: { code?: string; field?: string } } | null)?.error;
  const safe = (v?: string | null) => v && /^[A-Za-z0-9_-]{1,64}$/.test(v) ? v : undefined;
  return { operation, status: result.status, request_id: safe(result.requestId), code: safe(error?.code), field: safe(error?.field) };
}
export function advice(result: ProbeResult) {
  const { status, code } = safeDiagnostic('', result);
  if (status === 400) return 'apiBadInput';
  if (status === 416) return 'apiBadRange';
  if (status === 422) return 'apiCheckScope';
  if (status === 429) return 'apiWait';
  if (code === 'upload_result_uncertain' || code === 'operation_result_uncertain') return 'apiVerifyFirst';
  if (code === 'share_rules_conflict') return 'apiRuleCheck';
  if (status === 401) return 'apiProbeUnauthorized';
  if (status === 403) return 'apiProbeForbidden';
  if (status === 404) return 'apiMissingObject';
  if (status === 412 || code === 'source_changed') return 'apiChangedObject';
  if (code === 'offset_mismatch') return 'apiChunkHelp';
  if (code === 'idempotency_conflict') return 'apiIdempotencyExample';
  if (status === 413) return 'apiSizeHelp';
  if (status >= 400) return 'apiProbeFailed';
  return result.body == null ? 'apiProbeNonJSON' : 'apiProbeSucceeded';
}

export function rootForOperation(roots: ApiRoot[], operation: string) {
  const caps: Record<string, string> = { files: 'files.list', 'files/stat': 'files.stat', 'files/share': 'shares.create',
    upload: 'uploads.http', copy: 'jobs.copy', move: 'jobs.move', delete: 'jobs.delete' };
  const cap = caps[operation];
  return roots.filter(root => !root.catalog_only && root.available !== false && (!cap || root.capabilities?.includes(cap)));
}

export class RequestGate {
  #controller?: AbortController;
  start() {
    this.cancel();
    const controller = new AbortController();
    this.#controller = controller;
    return controller;
  }
  cancel() {
    const old = this.#controller;
    this.#controller = undefined;
    old?.abort();
  }
  current(controller: AbortController) { return this.#controller === controller; }
}

export type Options = {
  target: string; size: string; kind: string; mode: string; expires: string; download: boolean;
  reuse: boolean; entry: string; permission: string; recursive: boolean; confirmed: boolean;
};
export function initialOptions(selection: Choice): Options {
  return { target: selection.endpoint === 'uploads' || selection.prepareFolder ? selection.path ?? '' : '', size: '', kind: selection.share?.kind ?? shareKind(selection.path ?? '', selection.entry),
    mode: 'registered', expires: '', download: false, reuse: false, entry: '', permission: '', recursive: false, confirmed: false };
}

const caps: Record<string, string> = {
  treeSearch: 'files.search', treeArchive: 'files.archive', courseInfo: 'training.read', coursePlay: 'training.read', courseCover: 'training.read',
  courseRecords: 'training.progress', courseSave: 'training.progress', files: 'files.list', stat: 'files.stat', content: 'files.range',
  directories: 'uploads.http', registerUpload: 'uploads.http', getUpload: 'uploads.http', cancelUpload: 'uploads.http',
  uploadChunk: 'uploads.http', completeUpload: 'uploads.http', copyJob: 'jobs.copy', moveJob: 'jobs.move', deleteJob: 'jobs.delete' };

export function capability(e: ApiEndpoint) { return e.group === 'shares' ? 'shares.create' : caps[e.key]; }

// Filled requests have a separate input path from demonstration data. Missing
// or mismatched identifiers are never substituted with the template defaults.
export function filledRequest(e: ApiEndpoint, choice: Choice, opt: Options): RequestValues | string {
  const { root, path, upload, entry, job, policy, permissions, acl, account, share, batch } = choice;
  const id = root?.id ?? '';
  const cap = capability(e);
  if (cap && (!root?.capabilities?.includes(cap) || e.permissions?.some(p => !root.permissions?.includes(p)))) return 'apiCheckScope';
  if (e.access && !policy?.operations.includes(e.access)) return 'apiAccountFields';
  const key = e.key;
  const object = path && entry && entry.version && validPath(path);
  if (key === 'nasStatus') {
    if (choice.capabilities && !choice.capabilities.includes('nas.status.read')) return 'apiNasStatusPermissionRequired';
    return {};
  }
  if (key === 'capabilities' || key === 'roots' || key === 'jobs' || key === 'uploads' || key === 'nasPolicy' || key === 'nasGroups' || key === 'nasBatches') return {};
  if (key === 'treeArchive' || key === 'treeSearch') {
    if (!path || !entry?.directory || !validPath(path)) return 'apiSelectObject';
    return { query: { root: id, path } };
  }
  if (key === 'files') return { query: { root: id, path: path && entry?.directory ? path : '.', limit: '20' } };
  if (key === 'stat' || key === 'content') {
    if (!path || !validPath(path) || (key === 'content' && (!object || entry.directory))) return 'apiSelectObject';
    return { query: { root: id, path, ...(key === 'content' && entry?.version ? { version: entry.version } : {}) } };
  }
  if (key === 'registerUpload' || key === 'directories') {
    if (!validPath(opt.target)) return 'apiDestination';
    const size = Number(opt.size);
    if (key === 'registerUpload' && (!/^\d+$/.test(opt.size) || !Number.isSafeInteger(size) || (choice.limit != null && size > choice.limit))) return 'apiSizeHelp';
    return { body: { root_id: id, path: opt.target, ...(key === 'registerUpload' ? { size_bytes: size } : {}) } };
  }
  if (e.path.startsWith('uploads/')) {
    if (!upload || upload.root_id !== id) return 'apiUploadSource';
    const plan = chunkPlan(upload.expected_size, upload.received_bytes);
    const active = ['registered', 'receiving', 'ready'].includes(upload.state);
    const record = { path: { id: upload.id } };
    if (key === 'getUpload') return record;
    if (!active || !plan) return 'apiUploadSource';
    if (key === 'uploadChunk') return plan.remaining ? { ...record, query: { offset: String(plan.received) }, length: plan.length } : 'apiFinishHelp';
    if (key === 'completeUpload' && plan.remaining) return 'apiChunkHelp';
    return record;
  }
  if (key === 'job' || key === 'cancelJob') return job ? { path: { id: job.id } } : 'apiJobSource';
  if (key === 'copyJob' || key === 'moveJob' || key === 'deleteJob') {
    if (!object) return 'apiSelectObject';
    const body = { root_id: id, source_path: path, source_version: entry.version };
    if (key === 'deleteJob') return { body };
    if (!validPath(opt.target)) return 'apiDestination';
    const parts = opt.target.split('/');
    return { body: { ...body, target_name: parts.pop(), target_parent: parts.join('/') || '.' } };
  }
  if (key === 'listShares') return { query: { status: 'active' } };
  if (key === 'shareFile' || key === 'shareOptions') {
    if (!object || entry.directory !== (opt.kind === 'folder')) return 'apiSelectObject';
    const version = entry.version;
    if (key === 'shareOptions') return { query: { root: id, kind: opt.kind, path, version } };
    const body = { root_id: id, path, version, kind: opt.kind, new_link: !opt.reuse };
    if (opt.reuse) return { body };
    const expires = Date.parse(opt.expires);
    if (!Number.isFinite(expires) || expires <= Date.now()) return 'apiExpiry';
    return { body: { ...body, rules: { access_mode: opt.mode, expires_ms: expires, allow_download: opt.download } } };
  }
  if (['revokeShare', 'shareAccess', 'shareStats'].includes(key)) {
    if (!share || share.root_id !== id || (key !== 'shareStats' && share.status !== 'active')) return 'apiFieldShareId';
    return { path: { id: share.id }, body: key === 'shareStats' ? undefined : { kind: share.kind, ...(key === 'shareAccess' ? { mode: opt.mode } : {}) } };
  }
  if (key === 'nasList') return { query: { offset: '0' } };
  if ((key === 'nasBatchGet' || key === 'nasBatchCancel') && batch) return { path: { id: batch.id } };
  if (key === 'nasBatchRetry' && batch?.itemId) return { path: { id: batch.id, item: batch.itemId } };
  if (key === 'nasSetGroup' && account && policy?.groups.includes(opt.entry) && opt.permission)
    return { path: { name: account.name }, body: { account_id: account.id, group: opt.entry, member: opt.permission === 'true' } };
  if (key === 'nasState' && account && opt.permission) return { path: { name: account.name }, body: { account_id: account.id, enabled: opt.permission === 'true' } };
  if (key === 'nasProfile' && account && opt.target.trim()) return { path: { name: account.name }, body: { account_id: account.id, description: opt.target.trim() } };
  if (key === 'nasGet' && account) return { path: { name: account.name } };
  if (key === 'nasPermissions' || key === 'nasSetPermission') {
    if (!permissions || !policy?.shares.includes(permissions.share) || !permissions.revision) return 'apiPermissionRevision';
    const target = { path: { share: permissions.share } };
    if (key === 'nasPermissions') return target;
    const row = permissions.entries[Number(opt.entry)];
    if (!opt.entry || !row || !['ro','rw','na'].includes(opt.permission)) return 'apiPermissionRevision';
    return { ...target, body: { revision: permissions.revision, entry: { type: row.type, name: row.name, permission: opt.permission } } };
  }
  if (key === 'nasAcl' || key === 'nasSetAcl') {
    if (!acl || !path || !policy?.acl_roots?.some(r => r.id === id)) return 'apiAclSource';
    if (key === 'nasAcl') return { query: { root: id, path } };
    if (!acl.change_permission || !policy.groups.includes(opt.entry) || !['read', 'modify', 'deny', 'remove'].includes(opt.permission)
      || (opt.recursive && !opt.confirmed)) return 'apiAclConfirm';
    return { body: { root_id: id, source_path: path, source_version: acl.version, acl: { acl_revision: acl.revision,
      owner_type: 'group', owner_name: opt.entry, mode: opt.permission, recursive: opt.recursive } } };
  }
  return 'apiTemplateOnly';
}
