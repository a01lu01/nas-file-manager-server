import { API_PREFIX, query } from './api';
import contract from './api-fields.json';

export const apiGroups = ['read', 'upload', 'tasks', 'shares', 'accounts', 'training'] as const;
export const appPermissions = ['list', 'read', 'upload', 'copy', 'move', 'delete', 'jobs', 'video_share', 'training_read', 'training_progress', 'oa_direct', 'oa_files'] as const;
export type AppPermission = typeof appPermissions[number];
export type ProbeEndpoint = 'capabilities' | 'roots' | 'nas/status' | 'files' | 'files/stat' | 'nas/accounts/capabilities' | 'nas/groups' | 'nas/account-batches' | 'nas/account-batches/{id}' | 'nas/shares/{share}/permissions' | 'nas/accounts/{name}' | 'nas/files/acl' | 'nas/accounts' | 'shares' | 'uploads' | 'uploads/{id}' | 'jobs' | 'jobs/{id}' | 'files/share' | 'shares/{id}/statistics';

type Method = 'GET' | 'POST' | 'PUT' | 'DELETE';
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
const notice = { send: true, subject: 'Account update', body: 'Your account settings have changed.' };
const onboarding = { send: true, subject: 'Welcome', body: 'Your NAS account is ready.' };
const opening = { id: exampleId, state: 'completed', username: account.name, mail: 'sent', created_ms: time, account };
const batchItem = { id: exampleId, batch_id: exampleId, position: 0, username: account.name, groups: ['classroom'], state: 'queued', account_step: 'pending', groups_step: 'pending', shares_step: 'skipped', mail_step: 'not_sent', created_ms: time, updated_ms: time };
const accountBatchSummary = { id: exampleId, state: 'queued', cancel_requested: false, total_items: 1, completed_items: 0, failed_items: 0, created_ms: time, updated_ms: time };
const accountBatch = { ...accountBatchSummary, items: [batchItem] };
const futureDate = '2030-12-31';
const accountExpiry = { account_id: account.id, status: 'scheduled', date: futureDate, time_basis: 'DSM_local_date', revision: exampleVersion };
const managedGroup = { name: 'classroom', description: 'Training', gid: 1450, revision: exampleVersion };
const recipients = { account_ids: [account.id], groups: ['classroom'], notification: notice };
const roster = { revision: exampleVersion, eligible: 1, skipped: 0 };
const course = { video_id: exampleId, version: exampleShareId };
const employee = { employee_id: 'employee-123', version: course.version };
const resume = { ...course, ...employee, revision: 1, duration_ms: 60000, position_ms: 15000, watched_ms: 15000, completion_percent: 25, updated_ms: time };
const training = ['list', 'read', 'training_read'] as const;
const tracking = [...training, 'training_progress'] as const;
const intake = { batch_id: 'sub-2027-1', items: [{ item_id: 'photo-1', id: exampleId, state: 'registered', commit_mode: 'manual' }] };
const tracked = { file_id: exampleId, root_id: 'example-root', path: examplePath, version: exampleVersion, state: 'available' };
const temporary = { grant_id: exampleId, state: 'active', mode: 'write', directory: 'Reports', account: account.name };
const operations: ApiEndpoint[] = [
  {
    key: 'capabilities', group: 'read', method: 'GET', path: 'capabilities', status: '200',
    response: { api_version: 1, version: '0.3.2', build: '1', instance_id: 'example', nas_user_authentication: true, max_upload_bytes: 1073741824, max_chunk_bytes: 8388608, identity_model: 'explicit_service_delegation', capabilities: ['files.list', 'files.range', 'files.stat', 'uploads.http', 'jobs.copy', 'shares.create'] },
  },
  {
    key: 'roots', group: 'read', method: 'GET', path: 'roots', status: '200',
    response: { roots: [{ id: 'example-root', label: 'Example folder', backend: 'delegated_local', read_only: false, monitoring: true, video_sharing: true, video_publishing: false, revision: exampleVersion, capabilities: ['files.list', 'files.stat', 'files.range', 'uploads.http', 'jobs.copy', 'shares.create'], permissions: ['list', 'read', 'copy', 'jobs', 'upload', 'video_share'] },
      { id: 'api-mount-example', label: 'Reports', backend: 'delegated_local', read_only: false, revision: '', monitoring: false, video_sharing: false, video_publishing: false, mounted: true, available: true, catalog_only: true, locations: [{ volume: 'Office', path: 'Reports', directory: '' }], permissions: [], capabilities: [] }] },
  },
  {
    key: 'nasStatus', group: 'read', method: 'GET', path: 'nas/status', status: '200',
    response: {
      scope: 'nas_host',
      sample_interval_seconds: 10,
      stale_after_seconds: 20,
      sampled_ms: time,
      cpu: { status: 'available', sampled_ms: time, value: { usage_percent: 12.34 } },
      memory: { status: 'available', sampled_ms: time, value: { total_bytes: 8589934592, used_bytes: 2147483648, available_bytes: 6442450944, usage_percent: 25 } },
      storage: {
        status: 'available',
        sampled_ms: time,
        value: [{ id: 'volume-2cb9c57d85362d44', label: 'Primary', status: 'available', sampled_ms: time, value: { total_bytes: 1099511627776, used_bytes: 274877906944, available_bytes: 811748818944 } }],
      },
    },
  },
  {
    key: 'files', group: 'read', method: 'GET', path: 'files', status: '200', permissions: ['list'],
    params: root => ({ root, path: '.', limit: '20' }),
    response: { items: [file], more: false, next_after: '', ordering: 'filename_codepoint' },
  },
  {
    key: 'treeSearch', group: 'read', method: 'GET', path: 'files/search', status: '200', permissions: ['list'],
    params: root => ({ root, path: 'Reports', q: '2027', type: 'file', limit: '50' }),
    response: { items: [{ ...file, name: '2027.xlsx', path: 'Reports/2027.xlsx' }], scanned: 12, more: false, next_cursor: '' },
  },
  {
    key: 'treeArchive', group: 'read', method: 'GET', path: 'files/archive', status: '200', permissions: ['list', 'read'], binary: 'download',
    params: root => ({ root, path: 'Reports' }),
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
    response: { backend: 'synology_dsm', expiration_basis: 'DSM_local_date', last_login_scope: 'DSM_connection_log_and_NFM_only', group_changes: ['create', 'description'], groups_source: 'dsm', groups: ['classroom'], shares: ['Example'], acl_roots: [], welcome_mail: true, custom_notifications: true, welcome_mail_includes_password: false, user_prefix: 'staff-', operations: ['read', 'create', 'groups'] },
  },
  {
    key: 'nasGroups', group: 'accounts', method: 'GET', path: 'nas/groups', status: '200',
    response: { groups_source: 'dsm', groups: ['classroom', 'office'] },
  },
  {
    key: 'oaExpiry', group: 'accounts', method: 'GET', path: 'nas/accounts/{name}/expiration', status: '200', response: accountExpiry,
  },
  {
    key: 'oaSetExpiry', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/expiration', status: '200',
    body: () => ({ account_id: account.id, revision: exampleVersion, date: futureDate }), response: accountExpiry,
  },
  {
    key: 'oaLogin', group: 'accounts', method: 'GET', path: 'nas/accounts/{name}/last-login', status: '200',
    response: { account_id: account.id, source: 'DSM_connection_log', time_basis: 'DSM_local_time', status: 'available', last_login_local: '2026-12-01 09:30:12' },
  },
  {
    key: 'oaLog', group: 'accounts', method: 'GET', path: 'nas/permission-history', status: '200',
    params: () => ({ actor: 'hr-123', ticket: 'HR-2027-001' }),
    response: { application_id: 'oa', scope: 'nfm_application_changes', items: [], next_before: 0 },
  },
  {
    key: 'oaGroupCreate', group: 'accounts', method: 'POST', path: 'nas/groups', status: '201',
    body: () => ({ name: managedGroup.name, description: managedGroup.description }), response: managedGroup,
  },
  {
    key: 'oaGroupGet', group: 'accounts', method: 'GET', path: 'nas/groups/{name}', status: '200', response: managedGroup,
  },
  {
    key: 'oaGroupEdit', group: 'accounts', method: 'POST', path: 'nas/groups/{name}', status: '200',
    body: () => ({ revision: managedGroup.revision, description: 'Training team' }), response: { ...managedGroup, description: 'Training team' },
  },
  {
    key: 'oaRoster', group: 'accounts', method: 'POST', path: 'nas/notice-batches/preview', status: '200',
    body: () => recipients, response: { ...roster, items: [{ account_id: account.id, username: account.name, mail: 'preview' }] },
  },
  {
    key: 'oaBroadcast', group: 'accounts', method: 'POST', path: 'nas/notice-batches', status: '200', idempotency: true,
    body: () => ({ ...recipients, revision: roster.revision, confirm: true, offset: 0 }),
    response: { ...roster, items: [{ account_id: account.id, username: account.name, mail: 'sent', business_key: exampleVersion }] },
  },
  {
    key: 'courseInfo', group: 'training', method: 'GET', path: 'files/training/{id}', permissions: training, status: '200', params: root => ({ root }),
    response: { ...course, name: 'Lesson.mp4', media_type: 'video/mp4', size_bytes: 4800000, duration_ms: 60000, width: 1920, height: 1080, timing: 'available', resolution: 'available', cover: 'embedded' },
  },
  {
    key: 'courseCover', group: 'training', method: 'GET', path: 'files/training/{id}/cover', status: '200', permissions: training, binary: 'download',
    params: root => ({ root, version: course.version }),
  },
  {
    key: 'coursePlay', group: 'training', method: 'POST', path: 'files/training/{id}/play', status: '201', permissions: training,
    params: root => ({ root }), body: () => ({ version: course.version, ttl_seconds: 300 }),
    response: { id: exampleId, endpoint: 'direct/' + exampleId, purpose: 'play', token: '<short-lived token>', version: course.version, expires_ms: time + 300000 },
  },
  {
    key: 'courseRecords', group: 'training', method: 'POST', path: 'files/training/{id}/records', status: '200', permissions: tracking,
    params: root => ({ root }), body: () => employee, response: resume,
  },
  {
    key: 'courseSave', group: 'training', method: 'POST', path: 'files/training/{id}/progress', status: '200', permissions: tracking,
    params: root => ({ root }), body: () => ({ ...employee, revision: 0, position_ms: 15000, duration_ms: 60000, intervals: [{ from_ms: 0, to_ms: 15000 }] }), response: resume,
  },
  {
    key: 'nasList', group: 'accounts', method: 'GET', path: 'nas/accounts', status: '200',
    response: { items: [{ id: 'nas-1300-example', name: 'staff-example', groups: ['users'] }] },
  },
  {
    key: 'nasOpen', group: 'accounts', method: 'POST', path: 'nas/accounts', status: '201 / 200', idempotency: true,
    body: () => ({ username: 'staff-example', password: '<INITIAL_PASSWORD>', email: 'staff@example.test', groups: ['classroom'], notification: onboarding }),
    response: opening,
  },
  {
    key: 'nasOpenResult', group: 'accounts', method: 'GET', path: 'nas/account-openings', status: '200', idempotency: true,
    response: opening,
  },
  {
    key: 'nasOpenMailRetry', group: 'accounts', method: 'POST', path: 'nas/account-openings/retry-mail', status: '200', idempotency: true,
    body: () => ({ confirm: true, mail_stamp: time, notification: onboarding }),
    response: opening,
  },
  {
    key: 'nasBatchPreview', group: 'accounts', method: 'POST', path: 'nas/account-batches/preview', status: '200',
    body: () => ({ items: [{ username: 'staff-example', password: '<INITIAL_PASSWORD>', email: 'staff@example.test', groups: ['classroom'], notification: onboarding }] }),
    response: { valid: true, total: 1, ready: 1, blocked: 0, items: [{ index: 0, username: 'staff-example', status: 'ready' }] },
  },
  {
    key: 'nasBatchCreate', group: 'accounts', method: 'POST', path: 'nas/account-batches', status: '202 / 200', idempotency: true,
    body: () => ({ items: [{ username: 'staff-example', password: '<INITIAL_PASSWORD>', email: 'staff@example.test', groups: ['classroom'], notification: onboarding }] }),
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
    body: () => ({ password: '<INITIAL_PASSWORD>', notification: onboarding }),
    response: accountBatch,
  },
  {
    key: 'nasBatchMailRetry', group: 'accounts', method: 'POST', path: 'nas/account-batches/{id}/items/{item}/retry-mail', status: '200',
    body: () => ({ confirm: true, mail_stamp: time, notification: onboarding }),
    response: { ...batchItem, state: 'completed', account_step: 'completed', mail_step: 'sent' },
  },
  {
    key: 'nasChangeMailRetry', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/{operation}/retry-mail', status: '200', idempotency: true,
    body: () => ({ account_id: account.id, confirm: true, mail_stamp: time, notification: notice }),
    response: { ...account, state: 'enabled', notification_id: exampleId, mail: 'sent' },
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
  { key: 'nasLookup', group: 'accounts', method: 'POST', path: 'nas/account-lookup', status: '200',
    body: () => ({account_ids: [account.id]}), response: {items: [{account_id: account.id, account: {...account, profile_status: 'restricted'}}]} },
  { key: 'nasAvailable', group: 'accounts', method: 'POST', path: 'nas/account-availability', status: '200',
    body: () => ({name: account.name}), response: {available: false, reason: 'occupied'} },
  { key: 'nasAccess', group: 'accounts', method: 'GET', path: 'nas/accounts/{name}/access', status: '200',
    params: root => ({root, path: 'Archive'}), response: {account_id: account.id, items: [{root:'example-root', share:'Office', access:'ro', permissions:{read:'allow',write:'deny',create:'deny',rename:'deny',delete:'deny'}}]} },
  { key: 'nasDelta', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/groups', status: '200',
    body: () => ({account_id: account.id, add:['office'], remove:['classroom'], apply:false}),
    response: {state:'preview', plan:{add:['office'],remove:['classroom'],keep:['users'],revision:exampleVersion}} },
  { key: 'nasNotice', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/notice', status: '200', idempotency: true,
    body: () => ({account_id: account.id, notification: notice}), response:{notification_id:exampleId, mail:'sent', mail_stamp:0} },
  { key: 'nasHistory', group: 'accounts', method:'GET', path:'nas/mail-records', status:'200',
    params: () => ({account_id:account.id}), response:{items:[{id:exampleId,operation:'notice',mail:'sent',created_ms:time,username:account.name}]} },
  { key:'resolvePath', group:'read', method:'POST', path:'files/resolve', status:'200', permissions:['list','read'],
    body: () => ({path:'/Office/' + examplePath}), response:{root_id:'example-root',path:examplePath,version:exampleVersion,directory:false} },
  { key: 'oaIntake', group: 'upload', method: 'POST', path: 'oa/uploads', status: '200', permissions: ['oa_direct', 'upload'],
    body: root => ({ batch_id: intake.batch_id, items: [{ item_id: 'photo-1', mode: 'single', commit_mode: 'manual',
      root_id: root, path: 'Reports/1.jpg', validate_content: true, allowed_mime_types: ['image/jpeg'], max_size_bytes: 10485760, size_bytes: 12345 }] }),
    response: intake },
  { key: 'oaBatch', group: 'upload', method: 'GET', path: 'oa/uploads/{batch}', status: '200', permissions: ['oa_direct', 'upload'], response: intake },
  { key: 'oaCancel', group: 'upload', method: 'POST', path: 'oa/uploads/{batch}/cancel', status: '200', permissions: ['oa_direct', 'upload'],
    response: { batch_id: intake.batch_id, items: [{ id: exampleId, state: 'cancelled' }] } },
  { key: 'oaTickets', group: 'read', method: 'POST', path: 'transfer-tickets/batch', status: '200', permissions: ['oa_direct', 'read'],
    body: root => ({ items: [{ root_id: root, path: examplePath, purpose: 'preview', delivery: 'url', version: exampleVersion, ttl_seconds: 120 }] }),
    response: { items: [{ ticket_id: exampleId, url: 'https://nas.example.test/api/v1/direct/<CREDENTIAL>', preview_url: 'https://nas.example.test/office-preview.html#<PREVIEW>', expires_ms: time + 120000 }] } },
  { key: 'oaBind', group: 'read', method: 'POST', path: 'oa/files', status: '200', permissions: ['oa_files', 'read'],
    body: root => ({root_id: root, path: examplePath, version: exampleVersion}), response: tracked },
  { key: 'oaLocate', group: 'read', method: 'GET', path: 'oa/files/{file}', status: '200', permissions: ['oa_files', 'read'], response: tracked },
  { key: 'oaRead', group: 'read', method: 'GET', path: 'oa/files/{file}/content', status: '200', permissions: ['oa_files', 'read'], binary: 'download' },
  { key: 'oaVersions', group: 'read', method: 'GET', path: 'oa/attachments/{attachment}/versions', status: '200', permissions: ['oa_files', 'read'],
    response: { attachment_id: 'report-1', versions: [{ ...tracked, number: 1, current: true }], next_before: 0 } },
  { key: 'oaDownload', group: 'read', method: 'GET', path: 'oa/attachments/{attachment}/versions/{number}/content', status: '200', permissions: ['oa_files', 'read'], binary: 'download' },
  { key: 'oaRestore', group: 'upload', method: 'POST', path: 'oa/attachments/{attachment}/versions/{number}/restore', status: '200',
    permissions: ['oa_files','oa_direct','read','upload'], idempotency: true,
    response: { ...upload, state: 'completed', received_bytes: 12, temporary_path: '', final_path: 'Reports/report (2).xlsx', version: exampleVersion, restored_from: 1 } },
  { key: 'oaGrant', group: 'accounts', method: 'POST', path: 'nas/temporary-grants', status: '200', idempotency: true,
    body: root => ({root_id: root, account: account.name, directory: 'Reports', mode: 'write', expires_ms: Date.now()+86400000}), response: temporary },
  { key: 'oaGrantState', group: 'accounts', method: 'GET', path: 'nas/temporary-grants/{grant}', status: '200', response: temporary },
  { key: 'oaRevoke', group: 'accounts', method: 'DELETE', path: 'nas/temporary-grants/{grant}', status: '200', response: { ...temporary, state: 'revoked' } },
  { key:'issueTicket', group:'read', method:'POST', path:'transfer-tickets', status:'201', permissions:['read'],
    body: root => ({root_id:root,path:examplePath,purpose:'download',ttl_seconds:120}),
    response:{id:exampleId,endpoint:'direct/'+exampleId,token:'<TEMPORARY_TOKEN>',expires_ms:time+120000,purpose:'download',version:exampleVersion} },
  { key:'uploadTicket', group:'upload', method:'POST', path:'transfer-tickets', status:'201', permissions:['upload'],
    body: () => ({upload_id:exampleId,purpose:'upload',ttl_seconds:600}),
    response:{id:exampleId,endpoint:'direct/'+exampleId,token:'<TEMPORARY_TOKEN>',expires_ms:time+600000,purpose:'upload',version:''} },
  { key:'revokeTicket', group:'read', method:'DELETE', path:'transfer-tickets/{ticket}', status:'200',response:{revoked:true} },
  { key:'hookResults', group:'tasks', method:'GET', path:'webhook-deliveries',status:'200',response:{items:[]} },
  { key: 'nasGet', group: 'accounts', method: 'GET', path: 'nas/accounts/{name}', status: '200', response: account },
  { key: 'nasProfile', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/profile', status: '200',
    body: () => ({ account_id: account.id, description: 'Office' }), response: account },
  { key: 'nasState', group: 'accounts', method: 'POST', path: 'nas/accounts/{name}/state', status: '200',
    body: () => ({ account_id: account.id, enabled: true, notification: notice }), response: { ...account, state: 'enabled', notification_id: exampleId, mail: 'sent' } },
  { key: 'nasAcl', group: 'accounts', method: 'GET', path: 'nas/files/acl', status: '200', params: root => ({ root, path: 'Archive' }),
    response: { acl: [], is_inherited: true, change_permission: true, revision: exampleVersion, version: exampleVersion, directory: true } },
  { key: 'nasSetAcl', group: 'accounts', method: 'POST', path: 'nas/files/acl', status: '202 / 200', idempotency: true,
    body: root => ({ root_id: root, source_path: 'Archive', source_version: exampleVersion, acl: { acl_revision: exampleVersion, owner_type: 'group', owner_name: 'classroom', mode: 'read', recursive: false } }),
    response: { ...job, kind: 'acl' } },
];

const access: Record<string, string> = {
  oaGrant: 'temporary_grants', oaGrantState: 'temporary_grants', oaRevoke: 'temporary_grants',
  oaExpiry: 'expiration_read', oaSetExpiry: 'expiration_read + expiration_write', oaLogin: 'login_read', oaLog: 'history_read',
  oaGroupCreate: 'group_manage', oaGroupGet: 'group_manage', oaGroupEdit: 'group_manage',
  oaRoster: 'read + mail_send + batch_notify', oaBroadcast: 'read + mail_send + batch_notify',
  nasLookup: 'read', nasAvailable: 'create', nasAccess: 'access_read', nasDelta: 'groups', nasNotice: 'mail_send', nasHistory: 'mail_read',
  nasGet: 'read', nasList: 'read', nasPolicy: 'read', nasGroups: 'read', nasOpen: 'create', nasOpenResult: 'create', nasOpenMailRetry: 'create',
  nasBatchPreview: 'create', nasBatchCreate: 'create', nasBatches: 'read', nasBatchGet: 'read', nasBatchCancel: 'create', nasBatchRetry: 'create', nasBatchMailRetry: 'create',
  nasChangeMailRetry: 'groups / profile / state / mail_send', nasProfile: 'profile', nasSetGroup: 'groups', nasState: 'state', nasPermissions: 'permissions', nasSetPermission: 'permissions', nasAcl: 'permissions', nasSetAcl: 'permissions',
};
const fieldHelp: Record<string, string> = {
  root: 'Root', root_id: 'Root', path: 'Path', source_path: 'Path', version: 'Version', source_version: 'Version', after: 'After', limit: 'Limit',
  id: 'Id', 'Idempotency-Key': 'Idempotency', offset: 'Offset', 'application/octet-stream': 'Chunk', Range: 'Range', target_name: 'TargetName',
  target_parent: 'Target', size_bytes: 'Size', kind: 'ShareKind', status: 'ShareStatus', share_id: 'ShareId', mode: 'ShareMode', rules: 'ShareRules',
};

function helpFor(item: ApiEndpoint, field: string) {
  if (field === 'X-NFM-Actor' || field === 'X-NFM-Ticket') return 'apiAuditHeaders';
  if (item.key.startsWith('oa') || item.key.startsWith('tree') || item.group === 'training') return 'apiAbout_' + item.key;
  if (item.key === 'files' && ['q', 'type'].includes(field)) return 'apiAbout_files';
  if (['issueTicket','uploadTicket','revokeTicket','resolvePath','hookResults','nasHistory','nasDelta','nasLookup','nasAvailable','nasAccess'].includes(item.key)) return 'apiAbout_' + item.key;
  if (field.includes('notification')) {
    if (field.endsWith('include_initial_password')) return 'apiNoticePassword';
    if (item.key.endsWith('Retry')) return 'apiNoticeRetry';
    return 'apiNoticeOptions';
  }
  if (item.key === 'nasChangeMailRetry') return 'apiAbout_nasChangeMailRetry';
  if (field === 'Idempotency-Key' && ['nasSetGroup', 'nasProfile', 'nasState'].includes(item.key)) return 'apiNoticeKey';
  if (field === 'id' && item.group === 'shares') return item.key === 'revokeVideoShare' ? 'apiFieldSharedVideoId' : 'apiFieldShareId';
  if (field === 'version' && item.group === 'shares') return 'apiFieldShareVersion';
  if (field === 'path' && ['files', 'stat'].includes(item.key)) return 'apiFieldFolderPath';
  if (field === 'Idempotency-Key' && item.key === 'shareFile') return 'apiFieldShareRequestKey';
  if (item.key === 'nasOpenMailRetry' || item.key === 'nasBatchMailRetry') return 'apiAbout_' + item.key;
  if (item.key === 'nasList' && field === 'group') return 'apiFieldNasGroup';
  if (item.key === 'nasList' && ['offset', 'state', 'include_total'].includes(field)) return 'apiAccountsPage';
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
    ticket: exampleId, batch: 'sub-2027-1', file: exampleId, attachment: 'report-1', number: '1', grant: exampleId,
    id: endpoint.path.startsWith('shares/') ? exampleShareId : exampleId, item: exampleId, name: endpoint.key.startsWith('oaGroup') ? managedGroup.name : account.name, share: 'Example', operation: 'state',
  };
  const parts: Record<string, string> = values ? values.path ?? {} : mock;
  const path = endpoint.path.replace(/\{(\w+)\}/g, (_, field: string) => oneSegment(parts[field]));
  const url = new URL(path, base);
  url.search = query(values ? values.query ?? {} : endpoint.params?.(root) ?? {});
  const body = values ? values.body : endpoint.body?.(root);
  const idempotent = !!(endpoint.idempotency || body?.rules || body?.notification && ['nasSetGroup', 'nasProfile', 'nasState'].includes(endpoint.key) || values?.idempotent);
  return { url: url.href, body, idempotent };
}

export function curlExample(base: string, endpoint: ApiEndpoint, root: string, values?: RequestValues) {
  const request = buildRequest(base, endpoint, root, values);
  if (!request) return '';
  const command = ['curl -sS --globoff --fail-with-body -D /dev/stderr -w "\\nHTTP %{http_code}\\n" -X ' + endpoint.method + ' ' + shellArgument(request.url),
    '-H "Authorization: Bearer $NFM_API_KEY"'];
  if (endpoint.key === 'oaGrant') command.push('-H "X-NFM-Actor: hr-123"', '-H "X-NFM-Ticket: HR-2027-001"');
  if (request.idempotent) command.push('-H "Idempotency-Key: ${NFM_IDEMPOTENCY_KEY:?}"');
  if (request.body) command.push('-H "Content-Type: application/json"', '--data-raw ' + shellArgument(JSON.stringify(request.body)));
  if (endpoint.binary === 'upload') command.push('-H "Content-Type: application/octet-stream"', '--data-binary @part.bin');
  if (endpoint.binary === 'download') command.push('-o "$tmp"');
  const cmd = command.join(' \\' + '\n  ');
  if (endpoint.key === 'treeArchive') return [
    'tmp=$(mktemp ./nfm-XXXXXX) || exit 1', 'if ' + cmd + ' && unzip -tqq "$tmp" && ln "$tmp" example.zip ; then',
    '  unlink "$tmp"', 'else', '  unlink "$tmp"', '  exit 1', 'fi',
  ].join('\n');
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
  if (endpoint.key === 'oaGrant') lines.push("headers['X-NFM-Actor'] = 'hr-123';", "headers['X-NFM-Ticket'] = 'HR-2027-001';");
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
  if (endpoint.key === 'treeArchive') lines.push(
    "const { pipeline } = await import('node:stream/promises');", "const { createWriteStream } = await import('node:fs');",
    "const { link, unlink } = await import('node:fs/promises');", "const { execFileSync } = await import('node:child_process');",
    "await pipeline(response.body, createWriteStream('example.zip.partial', { flags: 'wx' }));",
    "execFileSync('unzip', ['-tqq', 'example.zip.partial']);",
    "await link('example.zip.partial', 'example.zip');", "await unlink('example.zip.partial');");
  else if (endpoint.binary === 'download') lines.push("const { pipeline } = await import('node:stream/promises');",
    "const { createWriteStream } = await import('node:fs');", "await pipeline(response.body, createWriteStream('example.bin', { flags: 'wx' }));");
  else if (endpoint.key === 'shareFile') lines.push(
    "const link = await response.json();",
    "const expected = JSON.parse(body).rules;",
    "if (!expected || link.access_mode !== expected.access_mode || link.expires_ms !== expected.expires_ms ||",
    "    !!link.allow_download !== !!expected.allow_download || !!link.passcode_required !== !!expected.passcode) {",
    "  console.warn('Review link policy', link.id, link.reused, link.access_mode, link.expires_ms);",
    "} else console.log(link.id, link.reused, link.url);");
  else if (endpoint.key === 'issueTicket' || endpoint.key === 'uploadTicket' || endpoint.key === 'coursePlay') lines.push(
    'const ticket = await response.json();', 'console.log(ticket.id, ticket.expires_ms);');
  else lines.push("console.log(await response.json());");
  return lines.join('\n');
}

const keywords: Record<string, string> = {
  registerUpload: '行事历 断点续传 文件上传 too_large idempotency_conflict', uploadChunk: 'offset_mismatch 断点续传 分片',
  getUpload: 'received_bytes 断点续传', completeUpload: 'final_path 重名 upload_incomplete', shareFile: '分享 链接 分享链接 share_rules_conflict',
  revokeShare: '取消分享 撤销链接', nasSetPermission: '共享权限 precondition_failed 412', files: '文件夹 列目录 permission_denied 403',
  roots: '授权 挂载 403', nasStatus: 'nas status cpu memory ram storage disk volume hardware 硬件 状态 内存 磁盘 容量 nas_status_read', capabilities: '401 unauthorized', nasSetAcl: 'ACL 递归 权限', job: 'partial stopped needs_verification',
  nasList: 'group 群组 筛选',
  nasOpen: 'OA 入职 邮件 模板 notification onboarding', nasChangeMailRetry: 'OA 离职 人事变动 邮件 通知 补发 retry mail',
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

const allowed: ProbeEndpoint[] = ['capabilities', 'roots', 'nas/status', 'files', 'files/stat', 'nas/accounts/capabilities', 'nas/groups',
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
