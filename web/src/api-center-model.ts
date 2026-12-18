import { API_PREFIX, query } from './api';
import contract from './api-fields.json';

export const apiGroups = ['read', 'upload', 'tasks', 'shares', 'accounts'] as const;
export const appPermissions = ['list', 'read', 'upload', 'copy', 'move', 'delete', 'jobs', 'video_share'] as const;
export type AppPermission = typeof appPermissions[number];
export type ProbeEndpoint = 'capabilities' | 'roots' | 'files' | 'files/stat' | 'nas/accounts/capabilities' | 'nas/groups' | 'nas/account-batches' | 'nas/account-batches/{id}' | 'nas/shares/{share}/permissions' | 'nas/accounts/{name}' | 'nas/files/acl' | 'nas/accounts' | 'shares' | 'uploads' | 'uploads/{id}' | 'jobs' | 'jobs/{id}' | 'files/share' | 'shares/{id}/statistics';

type Method = 'GET' | 'POST' | 'PUT';
type Field = readonly [name: string, location: 'query' | 'path' | 'body' | 'header', required: boolean, help: string, choices: string[]];
export type ApiEndpoint = {
  key: string;
  group: typeof apiGroups[number];
  method: Method;
  path: string;
  permissions?: readonly AppPermission[];
  fields?: readonly Field[];
  params?: (root: string) => Record<string, string>;
  body?: (root: string) => Record<string, unknown>;
  status: string;
  access?: string;
  response?: object;
  binary?: 'upload' | 'download';
  idempotency?: boolean;
};

const exampleId = 'd41d8cd98f004204e9800998ecf8427e';
const exampleVersion = '89ab'.repeat(16);
const sharePermissions = ['list', 'read', 'video_share'] as const;
const exampleShareId = 'a41d8cd98f004204e9800998ecf8427b';
const examplePath = '行事历与会议/行事历/行事历 12月+#%&.xlsx';
const exampleShare = { id: exampleShareId, url: 'https://nas.example.test/nfm-dev/s/rP9oPVJL8zi_5Khd0M3LHw', expires_ms: 1764604800000 };
const file = { name: '行事历 12月+#%&.xlsx', directory: false, size: 12, modified_ms: 1764000000000, version: exampleVersion };

const time = 1764000000000;
const record = { id: exampleId, root_id: 'example-root', path: examplePath, expected_size: 12,
  temporary_path: '.nfm-upload-<id>.uploading', created_ms: time, updated_ms: time };
const upload = { ...record, integrity: 'length_identity_and_fsync' };
const job = { id: exampleId, kind: 'copy', state: 'queued', cancel_requested: false, created_ms: time, updated_ms: time,
  confirmed_items: 0, confirmed_bytes: 0, request: { root_id: 'example-root', source_path: examplePath, source_version: exampleVersion } };
const completed = { ...job, state: 'succeeded', confirmed_items: 1, confirmed_bytes: 12, result: { target_path: 'example-copy.xlsx' } };
const account = { id: 'nas-1300-example', name: 'staff-example', groups: ['users'] };
const opening = { id: exampleId, state: 'completed', username: account.name, mail: 'sent', created_ms: time, account };
const batchItem = { id: exampleId, batch_id: exampleId, position: 0, username: account.name, groups: ['classroom'], state: 'queued', account_step: 'pending', groups_step: 'pending', shares_step: 'skipped', mail_step: 'not_sent', created_ms: time, updated_ms: time };
const accountBatchSummary = { id: exampleId, state: 'queued', cancel_requested: false, total_items: 1, completed_items: 0, failed_items: 0, created_ms: time, updated_ms: time };
const accountBatch = { ...accountBatchSummary, items: [batchItem] };
const operations: ApiEndpoint[] = [
  {
    key: 'capabilities', group: 'read', method: 'GET', path: 'capabilities', status: '200',
    response: { api_version: 1, version: '0.2.5', build: '1', instance_id: 'example', nas_user_authentication: true, max_upload_bytes: 1073741824, max_chunk_bytes: 8388608, identity_model: 'explicit_service_delegation', capabilities: ['files.list', 'files.range', 'files.stat', 'uploads.http', 'jobs.copy', 'shares.create'] },
  },
  {
    key: 'roots', group: 'read', method: 'GET', path: 'roots', status: '200',
    response: { roots: [{ id: 'example-root', label: 'Example folder', backend: 'delegated_local', read_only: false, monitoring: true, video_sharing: true, video_publishing: false, revision: exampleVersion, capabilities: ['files.list', 'files.stat', 'files.range', 'uploads.http', 'jobs.copy', 'shares.create'], permissions: ['list', 'read', 'copy', 'jobs', 'upload', 'video_share'] },
      { id: 'api-mount-example', label: 'Reports', backend: 'delegated_local', read_only: false, revision: '', monitoring: false, video_sharing: false, video_publishing: false, mounted: true, available: true, catalog_only: true, locations: [{ volume: 'Office', path: 'Reports', directory: '' }], permissions: [], capabilities: [] }] },
  },
  {
    key: 'files', group: 'read', method: 'GET', path: 'files', status: '200', permissions: ['list'],
    params: root => ({ root, path: '.', limit: '20' }),
    response: { items: [file], more: false, next_after: '', ordering: 'filename_codepoint' },
  },
  {
    key: 'stat', group: 'read', method: 'GET', path: 'files/stat', status: '200', permissions: ['read'],
    params: root => ({ root, path: examplePath }), response: file,
  },
  {
    key: 'content', group: 'read', method: 'GET', path: 'files/content', status: '200 / 206', permissions: ['read'], binary: 'download',
    params: root => ({ root, path: examplePath }),
  },
  {
    key: 'directories', group: 'upload', method: 'POST', path: 'directories', status: '201', permissions: ['upload'],
    body: root => ({ root_id: root, path: '行事历与会议/行事历' }),
    response: { name: '行事历', directory: true, size: 0, modified_ms: 1764000000000, version: exampleVersion },
  },
  {
    key: 'registerUpload', group: 'upload', method: 'POST', path: 'uploads', status: '201 / 200', permissions: ['upload'], idempotency: true,
    body: root => ({ root_id: root, path: examplePath, size_bytes: 12 }),
    response: { ...upload, received_bytes: 0, state: 'registered' },
  },
  {
    key: 'getUpload', group: 'upload', method: 'GET', path: 'uploads/{id}', status: '200', permissions: ['upload'],
    response: { ...upload, received_bytes: 12, state: 'ready' },
  },
  {
    key: 'uploadChunk', group: 'upload', method: 'PUT', path: 'uploads/{id}/content', status: '200', permissions: ['upload'], binary: 'upload',
    params: () => ({ offset: '0' }),
    response: { ...upload, received_bytes: 12, state: 'ready' },
  },
  {
    key: 'completeUpload', group: 'upload', method: 'POST', path: 'uploads/{id}/complete', status: '200', permissions: ['upload'],
    response: { ...upload, received_bytes: 12, final_path: examplePath, state: 'completed' },
  },
  {
    key: 'copyJob', group: 'tasks', method: 'POST', path: 'file-copies', status: '202 / 200', permissions: ['copy', 'jobs'], idempotency: true,
    body: root => ({ root_id: root, source_path: examplePath, source_version: exampleVersion, target_parent: '.', target_name: 'example-copy.xlsx' }),
    response: job,
  },
  {
    key: 'deleteJob', group: 'tasks', method: 'POST', path: 'file-deletions', status: '202 / 200', permissions: ['delete', 'jobs'], idempotency: true,
    body: root => ({ root_id: root, source_path: 'example-copy.xlsx', source_version: exampleVersion }),
    response: { ...job, kind: 'delete', request: { ...job.request, source_path: 'example-copy.xlsx' } },
  },
  {
    key: 'jobs', group: 'tasks', method: 'GET', path: 'jobs', status: '200',
    response: { jobs: [completed] },
  },
  {
    key: 'job', group: 'tasks', method: 'GET', path: 'jobs/{id}', status: '200',
    response: completed,
  },
  {
    key: 'shareFile', group: 'shares', method: 'POST', path: 'files/share', status: '201 / 200', permissions: sharePermissions,

    body: root => ({ root_id: root, path: examplePath, kind: 'office', version: exampleVersion, new_link: true,
      rules: { expires_ms: 2051222400000, access_mode: 'registered', allow_download: false } }),
    response: { ...exampleShare, expires_ms: 2051222400000, kind: 'office', reused: false,
      access_mode: 'registered', passcode_required: false, allow_download: false },
  },
  {
    key: 'listShares', group: 'shares', method: 'GET', path: 'shares', status: '200', permissions: sharePermissions,
    params: () => ({ status: 'active' }),
    response: { items: [{ ...exampleShare, expires_ms: 2051222400000, created_ms: time, kind: 'office', status: 'active', root_id: 'example-root',
      name: file.name, path: examplePath, access_mode: 'registered' }] },
  },
  {
    key: 'shareAccess', group: 'shares', method: 'POST', path: 'shares/{id}/access', status: '200', permissions: sharePermissions,
    body: () => ({ kind: 'office', mode: 'registered' }),
    response: { mode: 'registered', revision: exampleId, allow_download: false, passcode_required: false },
  },
  { key: 'shareOptions', group: 'shares', method: 'GET', path: 'files/share', status: '200', permissions: sharePermissions,
    params: root => ({ root, path: examplePath, kind: 'office', version: exampleVersion }), response: { kind: 'office' } },
  { key: 'revokeShare', group: 'shares', method: 'POST', path: 'shares/{id}/revoke', status: '200', permissions: sharePermissions,
    body: () => ({ kind: 'office' }), response: { revoked: true } },
  { key: 'shareStats', group: 'shares', method: 'GET', path: 'shares/{id}/statistics', status: '200', permissions: sharePermissions,
    response: { media: [], viewers: [], days: 30, truncated: false } },
  {
    key: 'revokeVideoShare', group: 'shares', method: 'POST', path: 'videos/{id}/share/revoke', status: '200', permissions: sharePermissions,
    body: root => ({ root_id: root, share_id: exampleShareId }), response: { revoked: true },
  },
  {
    key: 'revokeFolderShare', group: 'shares', method: 'POST', path: 'folder-shares/revoke', status: '200', permissions: sharePermissions,
    body: root => ({ root_id: root, share_id: exampleShareId }), response: { revoked: true },
  },
  {
    key: 'revokeImageShare', group: 'shares', method: 'POST', path: 'image-shares/revoke', status: '200', permissions: sharePermissions,
    body: root => ({ root_id: root, share_id: exampleShareId }), response: { revoked: true },
  },
  {
    key: 'moveJob', group: 'tasks', method: 'POST', path: 'file-moves', status: '202 / 200', permissions: ['move', 'jobs'], idempotency: true,
    body: root => ({ root_id: root, source_path: examplePath, source_version: exampleVersion, target_parent: 'Archive' }),
    response: { ...job, kind: 'move' },
  },
  {
    key: 'nasPolicy', group: 'accounts', method: 'GET', path: 'nas/accounts/capabilities', status: '200',
    response: { backend: 'synology_dsm', groups_source: 'dsm', groups: ['classroom'], shares: ['Example'], acl_roots: [], welcome_mail: true, welcome_mail_includes_password: false, user_prefix: 'staff-', operations: ['read', 'create', 'groups'] },
  },
  {
    key: 'nasGroups', group: 'accounts', method: 'GET', path: 'nas/groups', status: '200',
    response: { groups_source: 'dsm', groups: ['classroom', 'office'] },
  },
  {
    key: 'nasList', group: 'accounts', method: 'GET', path: 'nas/accounts', status: '200',
    response: { items: [{ id: 'nas-1300-example', name: 'staff-example', groups: ['users'] }] },
  },
  {
    key: 'nasOpen', group: 'accounts', method: 'POST', path: 'nas/accounts', status: '201 / 200', idempotency: true,
    body: () => ({ username: 'staff-example', password: '<INITIAL_PASSWORD>', email: 'staff@example.test', groups: ['classroom'] }),
    response: opening,
  },
  {
    key: 'nasOpenResult', group: 'accounts', method: 'GET', path: 'nas/account-openings', status: '200', idempotency: true,
    response: opening,
  },
  {
    key: 'nasBatchPreview', group: 'accounts', method: 'POST', path: 'nas/account-batches/preview', status: '200',
    body: () => ({ items: [{ username: 'staff-example', password: '<INITIAL_PASSWORD>', email: 'staff@example.test', groups: ['classroom'] }] }),
    response: { valid: true, total: 1, ready: 1, blocked: 0, items: [{ index: 0, username: 'staff-example', status: 'ready' }] },
  },
  {
    key: 'nasBatchCreate', group: 'accounts', method: 'POST', path: 'nas/account-batches', status: '202 / 200', idempotency: true,
    body: () => ({ items: [{ username: 'staff-example', password: '<INITIAL_PASSWORD>', email: 'staff@example.test', groups: ['classroom'] }] }),
    response: accountBatch,
  },
  {
    key: 'nasBatches', group: 'accounts', method: 'GET', path: 'nas/account-batches', status: '200',
    response: { items: [accountBatchSummary] },
  },
  {
    key: 'nasBatchGet', group: 'accounts', method: 'GET', path: 'nas/account-batches/{id}', status: '200',
    response: accountBatch,
  },
  {
    key: 'nasBatchCancel', group: 'accounts', method: 'POST', path: 'nas/account-batches/{id}/cancel', status: '200',
    response: { ...accountBatch, state: 'stopped', cancel_requested: true },
  },
  {
    key: 'nasBatchRetry', group: 'accounts', method: 'POST', path: 'nas/account-batches/{id}/items/{item}/retry', status: '202',
    body: () => ({ password: '<INITIAL_PASSWORD>' }),
    response: accountBatch,
  },
  {
    key: 'nasSetGroup', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/group', status: '200',
    body: () => ({ account_id: 'nas-1300-example', group: 'classroom', member: true }),
    response: { id: 'nas-1300-example', name: 'staff-example', groups: ['classroom', 'users'] },
  },
  {
    key: 'nasPermissions', group: 'accounts', method: 'GET', path: 'nas/shares/{share}/permissions', status: '200',
    response: { share: 'Example', scope: 'shared_folder', revision: exampleVersion, entries: [{ type: 'group', name: 'classroom', permission: 'ro' }] },
  },
  {
    key: 'nasSetPermission', group: 'accounts', method: 'POST', path: 'nas/shares/{share}/permissions', status: '200',
    body: () => ({ revision: exampleVersion, entry: { type: 'group', name: 'classroom', permission: 'rw' } }),
    response: { share: 'Example', scope: 'shared_folder', revision: exampleVersion, entries: [{ type: 'group', name: 'classroom', permission: 'rw' }] },
  },
  { key: 'uploads', group: 'upload', method: 'GET', path: 'uploads', status: '200', response: { uploads: [{ ...record, state: 'receiving' }] } },
  { key: 'cancelUpload', group: 'upload', method: 'POST', path: 'uploads/{id}/cancel', permissions: ['upload'], status: '200', response: { ...upload, state: 'cancelled', received_bytes: 0 } },
  { key: 'cancelJob', group: 'tasks', method: 'POST', path: 'jobs/{id}/cancel', status: '200', response: { ...job, state: 'stopping', cancel_requested: true } },
  { key: 'nasGet', group: 'accounts', method: 'GET', path: 'nas/accounts/{name}', status: '200', response: account },
  { key: 'nasProfile', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/profile', status: '200',
    body: () => ({ account_id: account.id, description: 'Office' }), response: account },
  { key: 'nasState', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/state', status: '200',
    body: () => ({ account_id: account.id, enabled: true }), response: { ...account, state: 'enabled' } },
  { key: 'nasAcl', group: 'accounts', method: 'GET', path: 'nas/files/acl', status: '200', params: root => ({ root, path: 'Archive' }),
    response: { acl: [], is_inherited: true, change_permission: true, revision: exampleVersion, version: exampleVersion, directory: true } },
  { key: 'nasSetAcl', group: 'accounts', method: 'POST', path: 'nas/files/acl', status: '202 / 200', idempotency: true,
    body: root => ({ root_id: root, source_path: 'Archive', source_version: exampleVersion, acl: { acl_revision: exampleVersion, owner_type: 'group', owner_name: 'classroom', mode: 'read', recursive: false } }),
    response: { ...job, kind: 'acl' } },
];

const access: Record<string, string> = {
  nasGet: 'read', nasList: 'read', nasPolicy: 'read', nasGroups: 'read', nasOpen: 'create', nasOpenResult: 'create',
  nasBatchPreview: 'create', nasBatchCreate: 'create', nasBatches: 'read', nasBatchGet: 'read', nasBatchCancel: 'create', nasBatchRetry: 'create',
  nasProfile: 'profile', nasSetGroup: 'groups', nasState: 'state', nasPermissions: 'permissions', nasSetPermission: 'permissions', nasAcl: 'permissions', nasSetAcl: 'permissions',
};
const fieldHelp: Record<string, string> = {
  root: 'Root', root_id: 'Root', path: 'Path', source_path: 'Path', version: 'Version', source_version: 'Version', after: 'After', limit: 'Limit',
  id: 'Id', 'Idempotency-Key': 'Idempotency', offset: 'Offset', 'application/octet-stream': 'Chunk', Range: 'Range', target_name: 'TargetName',
  target_parent: 'Target', size_bytes: 'Size', kind: 'ShareKind', status: 'ShareStatus', share_id: 'ShareId', mode: 'ShareMode', rules: 'ShareRules',
};

function helpFor(item: ApiEndpoint, field: string) {
  if (field === 'id' && item.group === 'shares') return item.key === 'revokeVideoShare' ? 'apiFieldSharedVideoId' : 'apiFieldShareId';
  if (field === 'version' && item.group === 'shares') return 'apiFieldShareVersion';
  if (field === 'path' && ['files', 'stat'].includes(item.key)) return 'apiFieldFolderPath';
  if (field === 'Idempotency-Key' && item.key === 'shareFile') return 'apiFieldShareRequestKey';
  if (field === 'offset' && item.key === 'nasList') return 'apiAccountsPage';
  if (field === 'name' || field === 'account_id' || field === 'enabled') return 'apiAccountIdentity';
  if (field.startsWith('entry') || field === 'revision' || field === 'share') return 'apiPermissionRevision';
  if (field.startsWith('acl')) return 'apiAclSource';
  if (field.startsWith('rules.')) return 'apiFieldShareRules';
  if (field === 'new_link') return 'apiLinkChoice';
  if (['encoding_check_id', 'video_id', 'mapping_revision', 'video_mappings'].includes(field)) return 'apiAdminMedia';
  return fieldHelp[field] ? 'apiField' + fieldHelp[field] : 'apiAccountFields';
}

type ContractField = [string, Field[1], boolean, string[]];
export const apiEndpoints: readonly ApiEndpoint[] = operations.map(item => {
  const fields = contract[`${item.method} ${item.path}` as keyof typeof contract] as ContractField[];
  return { ...item, access: access[item.key], fields: fields.map(([name, at, required, choices]): Field =>
    [name, at, required, helpFor(item, name), choices]) };
});

export function apiBaseURL(pageURL: string) {
  return new URL(API_PREFIX, pageURL).href;
}

function shellArgument(value: string) {
  return "'" + value.replaceAll("'", "'\"'\"'") + "'";
}

export interface RequestValues {
  // The caller supplies the entire set. Never merge real objects with example IDs.
  path?: Record<string, string>;
  query?: Record<string, string>;
  body?: Record<string, unknown>;
  idempotent?: boolean;
  length?: number;
}
export function oneSegment(value: string) {
  if (!value || /[/\\\u0000-\u001f]/.test(value) || value === '.' || value === '..') throw new Error('invalid_path');
  return encodeURIComponent(value);
}

export function buildRequest(base: string, endpoint: ApiEndpoint, root: string, values?: RequestValues) {
  const mock = {
    id: endpoint.path.startsWith('shares/') ? exampleShareId : exampleId, item: exampleId, name: account.name, share: 'Example',
  };
  const parts: Record<string, string> = values ? values.path ?? {} : mock;
  const path = endpoint.path.replace(/\{(\w+)\}/g, (_, field: string) => oneSegment(parts[field]));
  const url = new URL(path, base);
  url.search = query(values ? values.query ?? {} : endpoint.params?.(root) ?? {});
  const body = values ? values.body : endpoint.body?.(root);
  const idempotent = !!(endpoint.idempotency || body?.rules || values?.idempotent);
  return { url: url.href, body, idempotent };
}

export function curlExample(base: string, endpoint: ApiEndpoint, root: string, values?: RequestValues) {
  const request = buildRequest(base, endpoint, root, values);
  if (!request) return '';
  const command = ['curl -sS --globoff --fail-with-body -D /dev/stderr -w "\\nHTTP %{http_code}\\n" -X ' + endpoint.method + ' ' + shellArgument(request.url),
    '-H "Authorization: Bearer $NFM_API_KEY"'];
  if (request.idempotent) command.push('-H "Idempotency-Key: ${NFM_IDEMPOTENCY_KEY:?}"');
  if (request.body) command.push('-H "Content-Type: application/json"', '--data-raw ' + shellArgument(JSON.stringify(request.body)));
  if (endpoint.binary === 'upload') command.push('-H "Content-Type: application/octet-stream"', '--data-binary @part.bin');
  if (endpoint.binary === 'download') command.push('-o "$tmp"');
  const cmd = command.join(' \\' + '\n  ');
  if (endpoint.binary === 'download') return [
    'tmp=$(mktemp ./nfm-XXXXXX) || exit 1', 'if ' + cmd + ' ; then',
    '  ln "$tmp" example.bin && unlink "$tmp"', 'else', '  cat "$tmp" >&2', '  unlink "$tmp"', '  exit 1', 'fi',
  ].join('\n');
  return endpoint.binary === 'upload' ? '[ "$(wc -c < part.bin)" -eq ' + (values?.length ?? 12) + ' ] && \\\n' + cmd : cmd;
}

export function javaScriptExample(base: string, endpoint: ApiEndpoint = apiEndpoints[0], root = 'example-root', values?: RequestValues) {
  const request = buildRequest(base, endpoint, root, values);
  if (!request) return '';
  const lines = [
    "const headers = { Authorization: 'Bearer ' + process.env.NFM_API_KEY };",
    "if (!process.env.NFM_API_KEY) throw Error('NFM_API_KEY');",
  ];
  if (request.idempotent) lines.push(
    "if (!process.env.NFM_IDEMPOTENCY_KEY) throw Error('NFM_IDEMPOTENCY_KEY');",
    "headers['Idempotency-Key'] = process.env.NFM_IDEMPOTENCY_KEY;");
  if (endpoint.binary === 'upload') lines.push("const fs = await import('node:fs/promises');");
  if (request.body) lines.push("headers['Content-Type'] = 'application/json';",
    'const body = JSON.stringify(' + JSON.stringify(request.body, null, 2) + ');');
  if (endpoint.binary === 'upload') lines.push("headers['Content-Type'] = 'application/octet-stream';",
    "const body = await fs.readFile('part.bin');", "if (body.length !== " + (values?.length ?? 12) + ") throw Error('size_bytes');");
  lines.push('const response = await fetch(' + JSON.stringify(request.url) + ', {',
    "  method: '" + endpoint.method + "', headers, redirect: 'error'," + (request.body || endpoint.binary === 'upload' ? ' body,' : ''), '});',
    "console.error(response.status, response.headers.get('X-Request-ID'));",
    'if (!response.ok) throw Error(await response.text());');
  if (endpoint.binary === 'download') lines.push("const { pipeline } = await import('node:stream/promises');",
    "const { createWriteStream } = await import('node:fs');", "await pipeline(response.body, createWriteStream('example.bin', { flags: 'wx' }));");
  else if (endpoint.key === 'shareFile') lines.push(
    "const link = await response.json();",
    "const expected = JSON.parse(body).rules;",
    "if (!expected || link.access_mode !== expected.access_mode || link.expires_ms !== expected.expires_ms ||",
    "    !!link.allow_download !== !!expected.allow_download || !!link.passcode_required !== !!expected.passcode) {",
    "  console.warn('Review link policy', link.id, link.reused, link.access_mode, link.expires_ms);",
    "} else console.log(link.id, link.reused, link.url);");
  else lines.push("console.log(await response.json());");
  return lines.join('\n');
}

const keywords: Record<string, string> = {
  registerUpload: '行事历 断点续传 文件上传 too_large idempotency_conflict', uploadChunk: 'offset_mismatch 断点续传 分片',
  getUpload: 'received_bytes 断点续传', completeUpload: 'final_path 重名 upload_incomplete', shareFile: '分享 链接 分享链接 share_rules_conflict',
  revokeShare: '取消分享 撤销链接', nasSetPermission: '共享权限 precondition_failed 412', files: '文件夹 列目录 permission_denied 403',
  roots: '授权 挂载 403', capabilities: '401 unauthorized', nasSetAcl: 'ACL 递归 权限', job: 'partial stopped needs_verification',
  nasGroups: '权限组 群组 groups dsm', nasBatchPreview: '批量 开户 预检 校验 batch preview', nasBatchCreate: '批量 开户 建号 batch idempotency_conflict',
  nasBatches: '批量 批次 列表 batch', nasBatchGet: '批量 批次 进度 状态 batch', nasBatchCancel: '批量 取消 停止 batch cancel', nasBatchRetry: '批量 重试 补跑 batch retry',
};

export function matchingEndpoints(group: string, phrase: string, label: (key: string) => string) {
  const parts = phrase.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return apiEndpoints.filter(item => {
    if (group !== 'all' && item.group !== group) return false;
    const searchable = [item.method, '/api/v1/' + item.path, label('apiDoc_' + item.key), label('apiAbout_' + item.key), keywords[item.key], item.fields?.map(f => f[0]).join(' ')].join(' ').toLowerCase();
    return parts.every(part => searchable.includes(part));
  });
}

export function validApplicationID(value: string) {
  return /^[a-zA-Z0-9_-]{1,64}$/.test(value) && !value.startsWith('nas-');
}

export interface ProbeResult {
  status: number;
  requestId: string | null;
  retryAfter?: string;
  body: unknown;
}

const allowed: ProbeEndpoint[] = ['capabilities', 'roots', 'files', 'files/stat', 'nas/accounts/capabilities', 'nas/groups',
  'nas/account-batches', 'nas/account-batches/{id}', 'nas/shares/{share}/permissions', 'nas/accounts/{name}', 'nas/files/acl', 'nas/accounts', 'shares', 'uploads', 'uploads/{id}', 'jobs', 'jobs/{id}', 'files/share', 'shares/{id}/statistics'];

export async function probeAPI(base: string, endpoint: ProbeEndpoint, root: string, key: string, signal: AbortSignal,
  options: { params?: Record<string, string>; segment?: string } = {}): Promise<ProbeResult> {
  if (!allowed.includes(endpoint)) throw new Error('invalid_request');
  const url = new URL(endpoint.replace(/\{\w+\}/, () => oneSegment(options.segment ?? '')), base);
  if (endpoint === 'files') url.search = query({ root, path: '.', limit: '5', ...options.params });
  else if (options.params) url.search = query(options.params);
  // Authenticate strictly as the pasted application key. The active browser session
  // and its global sign-out handling are separate from this request.
  const response = await fetch(url, {
    method: 'GET',
    headers: { Authorization: 'Bearer ' + key, Accept: 'application/json' },
    credentials: 'omit',
    mode: 'same-origin',
    redirect: 'error',
    cache: 'no-store',
    signal,
  });
  const body = await response.json().catch(error => {
    if (signal.aborted) throw error;
    return null;
  }) as unknown;
  const retry = response.headers.get('Retry-After');
  return { status: response.status, requestId: response.headers.get('X-Request-Id'), body, ...(retry ? { retryAfter: retry } : {}) };
}
