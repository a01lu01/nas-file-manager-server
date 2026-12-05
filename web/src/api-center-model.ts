import { API_PREFIX, query } from './api';

export const apiGroups = ['read', 'upload', 'tasks', 'shares', 'accounts'] as const;
export const appPermissions = ['list', 'read', 'upload', 'delete', 'copy', 'jobs', 'video_share'] as const;
export type AppPermission = typeof appPermissions[number];
export type ProbeEndpoint = 'capabilities' | 'roots' | 'files';

type Method = 'GET' | 'POST' | 'PUT';
type Field = readonly [name: string, location: 'query' | 'path' | 'body' | 'header', required: boolean, help: string];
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
  response?: object;
  binary?: 'upload' | 'download';
  idempotency?: boolean;
};

const rootField = ['root', 'query', true, 'apiFieldRoot'] as const;
const relativePath = ['path', 'query', false, 'apiFieldFolderPath'] as const;
const filePath = ['path', 'query', true, 'apiFieldPath'] as const;
const bodyRoot = ['root_id', 'body', true, 'apiFieldRoot'] as const;
const bodyPath = ['path', 'body', true, 'apiFieldPath'] as const;
const itemId = ['id', 'path', true, 'apiFieldId'] as const;
const idempotency = ['Idempotency-Key', 'header', true, 'apiFieldIdempotency'] as const;
const sourcePath = ['source_path', 'body', true, 'apiFieldPath'] as const;
const sourceVersion = ['source_version', 'body', true, 'apiFieldVersion'] as const;
const exampleId = 'd41d8cd98f004204e9800998ecf8427e';
const exampleVersion = '89ab'.repeat(16);
const sharePermissions = ['list', 'read', 'video_share'] as const;
const exampleShareId = 'a41d8cd98f004204e9800998ecf8427b';
const bodyShareId = ['share_id', 'body', true, 'apiFieldShareId'] as const;
const exampleShare = { id: exampleShareId, url: 'https://nas.example.test/nfm-dev/s/rP9oPVJL8zi_5Khd0M3LHw', expires_ms: 1764604800000 };
const file = { name: 'example.txt', directory: false, size: 12, modified_ms: 1764000000000, version: exampleVersion };

export const apiEndpoints: readonly ApiEndpoint[] = [
  {
    key: 'capabilities', group: 'read', method: 'GET', path: 'capabilities', status: '200',
    response: { api_version: 1, version: '0.1.0-dev', identity_model: 'explicit_service_delegation', capabilities: ['files.list', 'files.range', 'files.stat'] },
  },
  {
    key: 'roots', group: 'read', method: 'GET', path: 'roots', status: '200',
    response: { roots: [{ id: 'example-root', label: 'Example folder', backend: 'delegated_local', read_only: false, permissions: ['list', 'read'] }] },
  },
  {
    key: 'files', group: 'read', method: 'GET', path: 'files', status: '200', permissions: ['list'],
    fields: [rootField, relativePath, ['limit', 'query', false, 'apiFieldLimit'], ['after', 'query', false, 'apiFieldAfter']],
    params: root => ({ root, path: '.', limit: '20' }),
    response: { items: [file], more: false, next_after: '', ordering: 'filename_codepoint' },
  },
  {
    key: 'stat', group: 'read', method: 'GET', path: 'files/stat', status: '200', permissions: ['read'],
    fields: [rootField, relativePath], params: root => ({ root, path: 'example.txt' }), response: file,
  },
  {
    key: 'content', group: 'read', method: 'GET', path: 'files/content', status: '200 / 206', permissions: ['read'], binary: 'download',
    fields: [rootField, filePath, ['version', 'query', false, 'apiFieldVersion'], ['Range', 'header', false, 'apiFieldRange']],
    params: root => ({ root, path: 'example.txt' }),
  },
  {
    key: 'directories', group: 'upload', method: 'POST', path: 'directories', status: '201', permissions: ['upload'],
    fields: [bodyRoot, bodyPath], body: root => ({ root_id: root, path: 'incoming' }),
    response: { name: 'incoming', directory: true, size: 0, modified_ms: 1764000000000, version: exampleVersion },
  },
  {
    key: 'registerUpload', group: 'upload', method: 'POST', path: 'uploads', status: '201 / 200', permissions: ['upload'], idempotency: true,
    fields: [bodyRoot, bodyPath, ['size_bytes', 'body', true, 'apiFieldSize'], idempotency],
    body: root => ({ root_id: root, path: 'incoming/example.txt', size_bytes: 12 }),
    response: { id: exampleId, root_id: 'example-root', path: 'incoming/example.txt', expected_size: 12, received_bytes: 0, state: 'registered' },
  },
  {
    key: 'getUpload', group: 'upload', method: 'GET', path: 'uploads/{id}', status: '200', permissions: ['upload'],
    fields: [itemId],
    response: { id: exampleId, root_id: 'example-root', path: 'incoming/example.txt', expected_size: 12, received_bytes: 4, state: 'receiving' },
  },
  {
    key: 'uploadChunk', group: 'upload', method: 'PUT', path: 'uploads/{id}/content', status: '200', permissions: ['upload'], binary: 'upload',
    fields: [itemId, ['offset', 'query', true, 'apiFieldOffset'], ['application/octet-stream', 'body', true, 'apiFieldChunk']],
    params: () => ({ offset: '0' }),
    response: { id: exampleId, expected_size: 12, received_bytes: 12, state: 'ready' },
  },
  {
    key: 'completeUpload', group: 'upload', method: 'POST', path: 'uploads/{id}/complete', status: '200', permissions: ['upload'],
    fields: [itemId],
    response: { id: exampleId, expected_size: 12, received_bytes: 12, final_path: 'incoming/example.txt', state: 'completed' },
  },
  {
    key: 'copyJob', group: 'tasks', method: 'POST', path: 'file-copies', status: '202 / 200', permissions: ['copy', 'jobs'], idempotency: true,
    fields: [bodyRoot, sourcePath, sourceVersion, ['target_parent', 'body', false, 'apiFieldTarget'], ['target_name', 'body', false, 'apiFieldTargetName'], idempotency],
    body: root => ({ root_id: root, source_path: 'example.txt', source_version: exampleVersion, target_parent: '.', target_name: 'example-copy.txt' }),
    response: { id: exampleId, kind: 'copy', state: 'queued' },
  },
  {
    key: 'deleteJob', group: 'tasks', method: 'POST', path: 'file-deletions', status: '202 / 200', permissions: ['delete', 'jobs'], idempotency: true,
    fields: [bodyRoot, sourcePath, sourceVersion, idempotency],
    body: root => ({ root_id: root, source_path: 'example-copy.txt', source_version: exampleVersion }),
    response: { id: exampleId, kind: 'delete', state: 'queued' },
  },
  {
    key: 'jobs', group: 'tasks', method: 'GET', path: 'jobs', status: '200',
    response: { jobs: [{ id: exampleId, kind: 'copy', state: 'succeeded', confirmed_items: 1, confirmed_bytes: 12 }] },
  },
  {
    key: 'job', group: 'tasks', method: 'GET', path: 'jobs/{id}', status: '200',
    fields: [itemId],
    response: { id: exampleId, kind: 'copy', state: 'succeeded', confirmed_items: 1, confirmed_bytes: 12 },
  },
  {
    key: 'shareFile', group: 'shares', method: 'POST', path: 'files/share', status: '201 / 200', permissions: sharePermissions,
    fields: [bodyRoot, bodyPath, ['kind', 'body', true, 'apiFieldShareKind'], ['version', 'body', false, 'apiFieldShareVersion'],
      ['rules', 'body', false, 'apiFieldShareRules'], ['Idempotency-Key', 'header', false, 'apiFieldShareRequestKey']],
    body: root => ({ root_id: root, path: 'example.mp4', kind: 'video', version: exampleVersion }),
    response: { ...exampleShare, kind: 'video', video_id: exampleId, mapping_revision: 2,
      access_mode: 'anonymous', passcode_required: false, allow_download: false },
  },
  {
    key: 'listShares', group: 'shares', method: 'GET', path: 'shares', status: '200', permissions: sharePermissions,
    fields: [['kind', 'query', false, 'apiFieldShareKind'], ['status', 'query', false, 'apiFieldShareStatus'], ['after', 'query', false, 'apiFieldAfter']],
    params: () => ({ status: 'active' }),
    response: { items: [{ ...exampleShare, kind: 'video', status: 'active', root_id: 'example-root',
      name: 'example.mp4', path: 'example.mp4', video_id: exampleId, access_mode: 'anonymous' }] },
  },
  {
    key: 'shareAccess', group: 'shares', method: 'POST', path: 'shares/{id}/access', status: '200', permissions: sharePermissions,
    fields: [['id', 'path', true, 'apiFieldShareId'], ['kind', 'body', true, 'apiFieldShareKind'], ['mode', 'body', true, 'apiFieldShareMode']],
    body: () => ({ kind: 'video', mode: 'registered' }),
    response: { mode: 'registered', revision: exampleId },
  },
  {
    key: 'revokeVideoShare', group: 'shares', method: 'POST', path: 'videos/{id}/share/revoke', status: '200', permissions: sharePermissions,
    fields: [['id', 'path', true, 'apiFieldSharedVideoId'], bodyRoot, bodyShareId],
    body: root => ({ root_id: root, share_id: exampleShareId }), response: { revoked: true },
  },
  {
    key: 'revokeFolderShare', group: 'shares', method: 'POST', path: 'folder-shares/revoke', status: '200', permissions: sharePermissions,
    fields: [bodyRoot, bodyShareId], body: root => ({ root_id: root, share_id: exampleShareId }), response: { revoked: true },
  },
  {
    key: 'revokeImageShare', group: 'shares', method: 'POST', path: 'image-shares/revoke', status: '200', permissions: sharePermissions,
    fields: [bodyRoot, bodyShareId], body: root => ({ root_id: root, share_id: exampleShareId }), response: { revoked: true },
  },
  {
    key: 'moveJob', group: 'tasks', method: 'POST', path: 'file-moves', status: '202 / 200', idempotency: true,
    fields: [bodyRoot, sourcePath, sourceVersion, ['target_parent', 'body', false, 'apiFieldFolderPath']],
    body: root => ({ root_id: root, source_path: 'example.txt', source_version: exampleVersion, target_parent: 'Archive' }),
    response: { id: exampleId, kind: 'move', state: 'queued' },
  },
  {
    key: 'nasPolicy', group: 'accounts', method: 'GET', path: 'nas/accounts/capabilities', status: '200',
    response: { backend: 'synology_dsm', user_prefix: 'staff-', operations: ['read', 'create', 'groups'] },
  },
  {
    key: 'nasList', group: 'accounts', method: 'GET', path: 'nas/accounts', status: '200',
    response: { items: [{ id: 'nas-1300-example', name: 'staff-example', groups: ['users'] }] },
  },
  {
    key: 'nasOpen', group: 'accounts', method: 'POST', path: 'nas/accounts', status: '201 / 200', idempotency: true,
    body: () => ({ username: 'staff-example', password: '<INITIAL_PASSWORD>', email: 'staff@example.test' }),
    response: { id: exampleId, state: 'completed', mail: 'sent' },
  },
  {
    key: 'nasOpenResult', group: 'accounts', method: 'GET', path: 'nas/account-openings', status: '200', idempotency: true,
    response: { id: exampleId, state: 'completed', mail: 'sent' },
  },
  {
    key: 'nasSetGroup', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/group', status: '200',
    body: () => ({ account_id: 'nas-1300-example', group: 'classroom', member: true }),
    response: { id: 'nas-1300-example', name: 'staff-example', groups: ['classroom', 'users'] },
  },
  {
    key: 'nasPermissions', group: 'accounts', method: 'GET', path: 'nas/shares/{share}/permissions', status: '200',
    response: { share: 'Example', revision: exampleVersion, entries: [{ type: 'group', name: 'classroom', permission: 'ro' }] },
  },
  {
    key: 'nasSetPermission', group: 'accounts', method: 'POST', path: 'nas/shares/{share}/permissions', status: '200',
    fields: [['revision', 'body', true, 'apiFieldVersion']],
    body: () => ({ revision: exampleVersion, entry: { type: 'group', name: 'classroom', permission: 'rw' } }),
    response: { share: 'Example', revision: exampleVersion, entries: [{ type: 'group', name: 'classroom', permission: 'rw' }] },
  },
];

export function apiBaseURL(pageURL: string) {
  return new URL(API_PREFIX, pageURL).href;
}

function shellArgument(value: string) {
  return "'" + value.replaceAll("'", "'\"'\"'") + "'";
}

export function curlExample(apiBase: string, endpoint: ApiEndpoint, root: string) {
  const path = endpoint.path.replace('{id}', endpoint.key === 'shareAccess' ? exampleShareId : exampleId)
    .replace('{name}', 'staff-example').replace('{share}', 'Example');
  const url = new URL(path, apiBase);
  if (endpoint.params) url.search = query(endpoint.params(root));
  const command = ['curl -fsS -X ' + endpoint.method + ' ' + shellArgument(url.href), '-H "Authorization: Bearer $NFM_API_KEY"'];
  if (endpoint.idempotency) command.push('-H "Idempotency-Key: $NFM_REQUEST_ID"');
  if (endpoint.body) command.push('-H "Content-Type: application/json"', '--data ' + shellArgument(JSON.stringify(endpoint.body(root))));
  if (endpoint.binary === 'upload') command.push('-H "Content-Type: application/octet-stream"', '--data-binary @part.bin');
  if (endpoint.binary === 'download') command.push('-o example.txt');
  return command.join(' \\' + '\n  ');
}

export function javaScriptExample(apiBase: string) {
  return [
    "const response = await fetch(" + JSON.stringify(new URL('capabilities', apiBase).href) + ", {",
    "  headers: { Authorization: 'Bearer ' + process.env.NFM_API_KEY },",
    "});",
    "const result = await response.json();",
    "if (!response.ok) {",
    "  throw new Error(result.error?.code ?? String(response.status));",
    "}",
    "console.log(result);",
  ].join('\n');
}

export function matchingEndpoints(group: string, phrase: string, label: (key: string) => string) {
  const parts = phrase.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return apiEndpoints.filter(item => {
    if (group !== 'all' && item.group !== group) return false;
    const searchable = [item.method, '/api/v1/' + item.path, label('apiDoc_' + item.key), label('apiAbout_' + item.key)].join(' ').toLowerCase();
    return parts.every(part => searchable.includes(part));
  });
}

export function validApplicationID(value: string) {
  return /^[a-zA-Z0-9_-]{1,64}$/.test(value) && !value.startsWith('nas-');
}

export interface ProbeResult {
  status: number;
  requestId: string | null;
  body: unknown;
}

export async function probeAPI(base: string, endpoint: ProbeEndpoint, root: string, key: string, signal: AbortSignal): Promise<ProbeResult> {
  if (endpoint !== 'capabilities' && endpoint !== 'roots' && endpoint !== 'files') throw new Error('invalid_request');
  const url = new URL(endpoint, base);
  if (endpoint === 'files') url.search = query({ root, path: '.', limit: '5' });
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
  return { status: response.status, requestId: response.headers.get('X-Request-Id'), body };
}
