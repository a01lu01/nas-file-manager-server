import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { parameters } from '../scripts/api-contract.mjs';
import { build } from 'esbuild';

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { ApiMountPolicy } from './src/ApiMountPolicy';",
  "export function mountEditor(language, props) { return renderToStaticMarkup(React.createElement(ApiMountPolicy, {...props, t: text(language)})); }",
  "import { ApiCalls } from './src/ApiCalls';",
  "export function callsView(language, props) { return renderToStaticMarkup(React.createElement(ApiCalls, {...props, language, t: text(language)})); }",
  "import { ApiBuilder } from './src/ApiBuilder';",
  "export function builder(language, props) { return renderToStaticMarkup(React.createElement(ApiBuilder, {...props, t: text(language)})); }",
  "import { ApiGettingStarted, ApiReference } from './src/ApiGuide';",
  "import { apiCenterMessages } from './src/api-center-messages';",
  "import { translator } from './src/i18n';",
  "export { apiCenterMessages };",
  "export * from './src/api-center-model';",
  "export * from './src/api-scope';",
  "export * from './src/api-flow';",
  "export { defaultVolume } from './src/volume-paths';",
  "export const text = language => translator(language, apiCenterMessages[language]);",
  "export function guide(language, props) {",
  "  return renderToStaticMarkup(React.createElement(ApiGettingStarted, {...props, t: text(language), onApplications() {}, onReference() {}}));",
  "}",
  "export function reference(language, props) {",
  "  return renderToStaticMarkup(React.createElement(ApiReference, {...props, t: text(language)}));",
  "}",
].join('\n');
const built = await build({
  stdin: { contents: entry, resolveDir: fileURLToPath(new URL('..', import.meta.url)), loader: 'tsx' },
  bundle: true,
  write: false,
  format: 'esm',
  platform: 'browser',
  define: { 'process.env.NODE_ENV': '"production"' },
});
const loaded = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
const { apiBaseURL, apiCenterMessages, apiEndpoints, curlExample, defaultVolume, guide, matchingEndpoints, probeAPI, reference, text, validApplicationID } = loaded;
const languages = ['en', 'zh-CN', 'zh-HK'];
const base = 'https://nas.example.test:5301/nfm-dev/api/v1/';
const roots = [{ id: 'oa-pilot', label: 'API Sandbox' }];

test('files opens the first authorized volume1 mapping or keeps the locations page', () => {
  const available = { id: 'synology-main', label: '/volume1', locations: [{ path: 'Shared', root_id: 'share-root' }] };
  const unrelated = { id: 'volume2', label: '/volume2', locations: available.locations };
  assert.equal(defaultVolume([unrelated, available]), available);
  assert.equal(defaultVolume([{ ...available, id: 'volume1', label: 'Primary', locations: [] }, unrelated]), undefined);
  assert.equal(defaultVolume(undefined), undefined);
});

test('quick start and endpoint references render complete localized controls', () => {
  const englishKeys = Object.keys(apiCenterMessages.en).sort();
  for (const language of languages) {
    const t = text(language);
    assert.deepEqual(Object.keys(apiCenterMessages[language]).sort(), englishKeys);
    for (const endpoint of apiEndpoints) {
      assert.notEqual(t('apiDoc_' + endpoint.key), t('storage_failure'));
      assert.notEqual(t('apiAbout_' + endpoint.key), t('storage_failure'));
      for (const [, location, , help] of endpoint.fields ?? []) {
        assert.notEqual(t('apiIn_' + location), t('storage_failure'));
        assert.notEqual(t(help), t('storage_failure'));
      }
    }
    const start = guide(language, { base, roots });
    assert.ok(start.includes(base + 'capabilities') && start.includes(t('apiApplications')));
    assert.ok(start.includes('type="password"') && start.includes(t('apiTry')));
    const listing = reference(language, { base, roots });
    assert.ok(listing.includes(t('apiSearchEndpoints')) && listing.includes('API Sandbox'));
    assert.ok(listing.includes(t('apiDoc_stat')) && listing.includes('/api/v1/uploads/{id}/content'));
  }
});

test('examples use the deployment path and documented HTTP operations', async () => {
  const spec = JSON.parse(await readFile(new URL('../../internal/server/openapi.json', import.meta.url), 'utf8'));
  assert.equal(apiBaseURL('https://nas.example.test:5301/nfm-dev/?source=portal#api'), base);
  assert.equal(apiBaseURL('http://localhost:8787/'), 'http://localhost:8787/api/v1/');
  for (const endpoint of apiEndpoints) {
    assert.ok(spec.paths['/api/v1/' + endpoint.path]?.[endpoint.method.toLowerCase()], endpoint.key);
    const snippet = curlExample(base, endpoint, 'oa-pilot');
    assert.ok(snippet.includes(base) && snippet.includes('Bearer $NFM_API_KEY'), endpoint.key);
    if (endpoint.idempotency) assert.ok(snippet.includes('NFM_IDEMPOTENCY_KEY') && !snippet.includes('NFM_REQUEST_ID'), endpoint.key);
  }
  const listing = apiEndpoints.find(item => item.key === 'files');
  assert.match(curlExample(base, listing, 'oa-pilot'), /\/nfm-dev\/api\/v1\/files\?root=oa-pilot&path=\./);
  assert.equal(validApplicationID('office-test_01'), true);
  assert.equal(validApplicationID('x'.repeat(64)), true);
  for (const id of ['', 'nas-local', 'abc/def', ' spaced ', 'x'.repeat(65)]) assert.equal(validApplicationID(id), false, id);
});

test('the reference can search localized titles, methods and paths', () => {
  assert.deepEqual(matchingEndpoints('read', 'GET /files/stat', text('en')).map(item => item.key), ['stat']);
  assert.deepEqual(matchingEndpoints('upload', '发送文件分片', text('zh-CN')).map(item => item.key), ['uploadChunk']);
  assert.deepEqual(matchingEndpoints('tasks', '查詢工作進度', text('zh-HK')).map(item => item.key), ['job']);
  assert.deepEqual(matchingEndpoints('upload', '/files/stat', text('en')), []);
});

test('share reference includes the complete application link workflow', () => {
  const group = matchingEndpoints('shares', '', text('en'));
  for (const key of ['shareFile', 'shareOptions', 'listShares', 'shareAccess', 'revokeShare', 'shareStats', 'revokeVideoShare', 'revokeFolderShare', 'revokeImageShare']) {
    assert.ok(group.some(item => item.key === key), key);
  }
  for (const item of group) assert.deepEqual(item.permissions, ['list', 'read', 'video_share'], item.key);
  const create = group[0];
  assert.deepEqual(create.body('oa-pilot'), {
    root_id: 'oa-pilot', path: '行事历与会议/行事历/行事历 12月+#%&.xlsx', kind: 'office', version: '89ab'.repeat(16),
    new_link: true, rules: { expires_ms: 2051222400000, access_mode: 'registered', allow_download: false },
  });
  assert.match(curlExample(base, group.find(e => e.key === 'shareAccess'), 'oa-pilot'), /shares\/a41d8cd98f004204e9800998ecf8427b\/access/);
  assert.deepEqual(matchingEndpoints('shares', '创建分享链接', text('zh-CN')).map(item => item.key), ['shareFile']);
});

test('the online probe sends a bounded GET with only the application credential', async t => {
  const key = 'nfm.demo.fixture-key';
  const fetcher = t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(new URL(url).origin, new URL(base).origin);
    assert.equal(init.method, 'GET');
    assert.equal(init.credentials, 'omit');
    assert.equal(init.mode, 'same-origin');
    assert.equal(init.redirect, 'error');
    assert.equal(init.cache, 'no-store');
    assert.deepEqual(init.headers, { Authorization: 'Bearer ' + key, Accept: 'application/json' });
    const expectedURL = new URL(base + 'files');
    expectedURL.searchParams.set('root', 'qa+files');
    expectedURL.searchParams.set('path', '.');
    expectedURL.searchParams.set('limit', '5');
    assert.equal(url.href, expectedURL.href);
    return new Response(JSON.stringify({ error: { code: 'unauthorized' } }), { status: 401, headers: { 'X-Request-Id': 'test-request' } });
  });
  const signal = new AbortController().signal;
  const response = await probeAPI(base, 'files', 'qa+files', key, signal);
  assert.deepEqual(response, { status: 401, requestId: 'test-request', body: { error: { code: 'unauthorized' } } });
  await assert.rejects(probeAPI(base, 'file-deletions', 'qa+files', key, signal), /invalid_request/);
  assert.equal(fetcher.mock.callCount(), 1);
});

const endpoint = key => apiEndpoints.find(e => e.key === key);
const ctx = {
  root: { id: 'oa', label: 'Calendar', permissions: ['list', 'read', 'copy', 'jobs', 'upload', 'video_share'],
    capabilities: ['uploads.http', 'jobs.copy', 'files.stat', 'files.list', 'files.range', 'shares.create'] },
  path: "行事历与会议/行事历/行事历 12月+#%&'.xlsx", entry: { size: 6, version: 'a'.repeat(64), directory: false },
};
const opts = loaded.initialOptions(ctx);

test('same labels, read-only roots, upload-only access and disappearing grants', () => {
  const other = { ...ctx.root, id: 'finance', read_only: true, capabilities: ['files.list'] };
  assert.notEqual(loaded.rootTitle(ctx.root), loaded.rootTitle(other));
  assert.deepEqual(loaded.rootForOperation([other, ctx.root], 'upload'), [ctx.root]);
  assert.equal(loaded.grantIssue(other, ['upload']), 'apiReadOnly');
  assert.equal(loaded.grantIssue(ctx.root, ['copy']), 'apiJobsDependency');
  assert.equal(loaded.grantIssue({ sharing_enabled: true }, ['video_share']), 'apiShareGrantHint');
  assert.equal(loaded.grantIssue({ sharing_enabled: true }, ['video_share', 'list', 'read']), '');
  const before = { id: 'demo', managed: true, enabled: true, label: 'A', grants: [{ root_id: 'oa', permissions: ['list','upload'] }] };
  const local = { ...before, label: 'B' };
  const remote = { ...before, enabled: false, grants: [{ root_id: 'oa', permissions: ['list'] }] };
  const review = loaded.reviewDraft(before, local, remote);
  assert.deepEqual(review.merged, { ...remote, label: 'B' });
  assert.equal(review.changes.length, 2);
  assert.equal(loaded.reviewDraft(before, local, undefined), undefined);
  assert.equal(loaded.reviewDraft(before, local, { ...remote, managed: false }), undefined);
});

test('credential changes invalidate late reads and probes never send write or external requests', async t => {
  const gate = new loaded.RequestGate();
  const old = gate.start();
  const current = gate.start();
  assert.ok(old.signal.aborted && !gate.current(old) && gate.current(current));
  gate.cancel();
  assert.ok(!gate.current(current));
  const mock = t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(init.credentials, 'omit');
    assert.equal(init.redirect, 'error');
    assert.equal(init.mode, 'same-origin');
    assert.equal(init.method, 'GET');
    assert.equal(url.searchParams.get('path'), ctx.path);
    return new Response('{}');
  });
  const call = (op, options) => probeAPI(base, op, 'oa', 'fixture', new AbortController().signal, options);
  await call('files/stat', { params: { path: ctx.path, root: 'oa' } });
  for (const op of ['files/../admin', 'admin/applications', 'https://example.test', 'uploads/{id}/complete']) await assert.rejects(call(op));
  await assert.rejects(call('nas/accounts/{name}', { segment: '..' }));
  assert.equal(mock.mock.callCount(), 1);
  assert.deepEqual(loaded.safeDiagnostic('files', { status: 403, requestId: 'req-id', body: {
    url: 'no', password: 'no', key: 'no', filename: 'no', error: { code: 'permission_denied', field: 'root_id', detail: 'no' } } }),
    { operation: 'files', status: 403, request_id: 'req-id', code: 'permission_denied', field: 'root_id' });
});

test('encoded locations and JSON stay distinct, missing sizes never become zero', () => {
  const { filledRequest, buildRequest, chunkPlan } = loaded;
  const stat = endpoint('stat');
  const request = buildRequest(base, stat, 'oa', filledRequest(stat, ctx, opts));
  assert.equal(new URL(request.url).searchParams.get('path'), ctx.path);
  assert.ok(!request.url.includes('%252B'));
  const target = { ...opts, target: ctx.path };
  const start = endpoint('registerUpload');
  const only = { root: { id: 'oa', permissions: ['upload'], capabilities: ['uploads.http'] } };
  assert.equal(typeof filledRequest(start, only, target), 'string');
  const args = filledRequest(start, only, { ...target, size: '0' });
  assert.deepEqual(args.body, { root_id: 'oa', path: ctx.path, size_bytes: 0 });
  assert.ok(curlExample(base, start, 'oa', args).includes('+#%&'));
  for (const v of ['/host','../x','a/../b','a//b','x\\y','.nfm-internal/file']) assert.ok(!loaded.validPath(v));
  assert.deepEqual(chunkPlan(9000000, 1), {size: 9000000, received: 1, remaining: 8999999, length: 8388608});
  assert.equal(chunkPlan(10, 11), undefined);
  const upload = { id:'item', state:'receiving', received_bytes:5, expected_size:10, root_id: 'oa' };
  assert.equal(filledRequest(endpoint('uploadChunk'), { ...ctx, upload }, opts).query.offset, '5');
  assert.equal(typeof filledRequest(endpoint('completeUpload'), { ...ctx, upload }, opts), 'string');
  assert.equal(typeof filledRequest(endpoint('uploadChunk'), { ...ctx, upload: { ...upload, root_id:'wrong' } }, opts), 'string');
  assert.ok(curlExample(base, endpoint('content'), 'oa').includes('if curl'));
  assert.ok(loaded.javaScriptExample(base, endpoint('content')).includes("flags: 'wx'"));
});

test('share mode, shared-folder revision and recursive ACL must match the selected object', () => {
  const { filledRequest, buildRequest } = loaded;
  const params = { ...opts, expires: '2099-02-01T12:30' };
  const share = filledRequest(endpoint('shareFile'), ctx, params);
  assert.equal(share.body.kind, 'office');
  assert.equal(share.body.new_link, true);
  assert.equal(share.body.version, ctx.entry.version);
  assert.ok(buildRequest(base, endpoint('shareFile'), 'oa', share).idempotent);
  assert.equal(filledRequest(endpoint('shareFile'), ctx, { ...params, reuse: true }).body.rules, undefined);
  const change = filledRequest(endpoint('shareAccess'), { ...ctx, share: { id:'id', kind:'office', root_id:'oa', status:'active' } }, params);
  assert.deepEqual(change.body, { kind: 'office', mode: 'registered' });
  const name = '共享 +#%&';
  const policy = { operations:['permissions'], shares:[name], groups:['group'], acl_roots:[ctx.root] };
  const permissions = { share:name, revision:'correct', entries:[{ type:'group',name:'group',permission:'ro' }] };
  const ref = { ...ctx, policy, permissions };
  const edit = { ...opts, entry: '0', permission: 'rw' };
  const set = endpoint('nasSetPermission');
  assert.equal(typeof filledRequest(set, { ...ref, permissions:{...permissions,share:'wrong'} }, edit), 'string');
  const values = filledRequest(set, ref, edit);
  assert.equal(values.body.revision, 'correct');
  assert.ok(buildRequest(base,set,'oa',values).url.includes(encodeURIComponent(name)));
  assert.equal(values.body.entry.permission,'rw');
  const acl = { change_permission:true, revision:'acl-rev', version:'object-v' };
  const aclArgs = { ...opts, entry:'group', permission:'read', recursive:true };
  assert.equal(typeof filledRequest(endpoint('nasSetAcl'), {...ref,acl},aclArgs),'string');
  const body = filledRequest(endpoint('nasSetAcl'), {...ref,acl},{...aclArgs,confirmed:true}).body;
  assert.equal(body.acl.acl_revision,'acl-rev');
  assert.equal(body.source_version,'object-v');
});

test('OpenAPI, reference tables and complete examples agree under both deployment prefixes', async () => {
  const spec = JSON.parse(await readFile(new URL('../../internal/server/openapi.json', import.meta.url), 'utf8'));
  const catalog = JSON.parse(await readFile(new URL('../src/api-fields.json', import.meta.url), 'utf8'));
  assert.deepEqual(catalog, parameters(spec));
  for (const prefix of ['https://test.invalid/', 'https://test.invalid/nfm-dev/']) {
    const server = new URL(spec.servers[0].url, prefix + 'api/v1/openapi.json');
    assert.equal(new URL('api/v1/roots', server).href, prefix + 'api/v1/roots');
  }
  const check = (schema, value, label) => {
    if (!schema) return;
    if (schema.$ref) return check(schema.$ref.slice(2).split('/').reduce((o, k) => o[k], spec), value, label);
    if (schema.enum) assert.ok(schema.enum.includes(value), label + ' ' + value);
    if (schema.pattern) assert.match(value, new RegExp(schema.pattern), label);
    if (schema.type === 'object') assert.ok(value && typeof value === 'object' && !Array.isArray(value), label);
    for (const name of schema.required ?? []) assert.ok(Object.hasOwn(value, name), label + '.' + name);
    if (schema.type === 'array') for (const item of value) check(schema.items, item, label);
    if (schema.properties) for (const [key, v] of Object.entries(value)) {
      if (schema.additionalProperties === false) assert.ok(schema.properties[key], label + '.' + key);
      check(schema.properties[key], v, label + '.' + key);
    }
  };
  for (const e of apiEndpoints) {
    const method = spec.paths['/api/v1/' + e.path][e.method.toLowerCase()];
    if (e.body) check(method.requestBody.content['application/json'].schema, e.body('oa'), e.key);
    for (const code of e.status.split(' / ')) {
      const reply = method.responses[code];
      assert.ok(reply, e.key + ' ' + code);
      if (!e.binary || e.binary === 'upload') check(reply.content['application/json'].schema, e.response, e.key);
    }
    assert.deepEqual(e.fields.map(([name, at, required]) => [name,at,required]), catalog[e.method+' '+e.path].map(row=>row.slice(0,3)));
  }
});

test('reference examples stay localized, separate credential scopes and do not issue NAS commands', async () => {
  const { spawnSync } = await import('node:child_process');
  const AsyncFunction = Object.getPrototypeOf(async function(){}).constructor;
  for (const endpoint of apiEndpoints) {
    const script = loaded.javaScriptExample(base, endpoint);
    const shell = curlExample(base, endpoint, 'example-root');
    assert.doesNotThrow(() => new AsyncFunction(script), endpoint.key);
    {
      assert.equal(spawnSync('/bin/sh',['-n'],{input:shell}).status, 0, endpoint.key);
      assert.ok(!script.includes('NFM_REQUEST_ID'));
      assert.ok(script.includes('X-Request-ID'));
    }
    for (const language of languages) {
      const html = loaded.builder(language, { endpoint, root:'oa', choice:ctx, base });
      assert.ok(!html.includes(text(language)('storage_failure')), endpoint.key);
    }
  }
  assert.ok(matchingEndpoints('shares','expires_ms',text('en')).some(e => e.key === 'shareFile'));
  assert.ok(matchingEndpoints('upload','offset_mismatch',text('zh-HK')).some(e => e.key === 'uploadChunk'));
  assert.equal(loaded.filledRequest(endpoint('copyJob'),ctx,{...opts,target:'test/demo.xlsx'}).body.target_parent,'test');
  assert.equal(loaded.filledRequest(endpoint('copyJob'),ctx,{...opts,target:'test/demo.xlsx'}).body.source_version,ctx.entry.version);
  const different = { ...ctx.root, id: 'wrong' };
  const html = reference('zh-CN', { base, roots:[different], selection:ctx });
  assert.ok(!html.includes('wrong') && html.includes(ctx.entry.version) && !html.includes('API Sandbox'));
});

test('mount catalogue is independent of file grants, including concurrent visibility changes', () => {
  const root = { id: 'api-mount-opaque', label: '资料', mounted: true, available: true,
    locations: [{ volume: '业务', path: '资料', directory: '' }], permissions: [], catalog_only: true, capabilities: [] };
  assert.equal(loaded.rootTitle(root), '业务/资料');
  assert.deepEqual(loaded.grantOptions(root), ['list', 'read', 'upload', 'copy', 'move', 'delete', 'jobs', 'video_share', 'training_read', 'training_progress', 'oa_direct', 'oa_files']);
  for (const op of ['files', 'files/stat', 'upload', 'copy', 'delete', 'nas/files/acl']) {
    assert.deepEqual(loaded.rootForOperation([root], op), []);
  }
  assert.equal(loaded.grantIssue(root, ['jobs', 'delete']), '');
  assert.equal(loaded.grantIssue({ ...root, read_only: true }, ['upload']), 'apiReadOnly');
  assert.deepEqual(loaded.rootForOperation([{ ...root, catalog_only: false, capabilities: ['files.list'] }], 'files').map(r => r.id), [root.id]);
  const before = { id: 'oa', label: 'A', enabled: true, managed: true, show_mounts: true, grants: [] };
  const review = loaded.reviewDraft(before, { ...before, label: 'B' }, { ...before, show_mounts: false });
  assert.equal(review.merged.show_mounts, false);
  assert.equal(review.merged.label, 'B');
  assert.equal(review.changes[0].chooseLocal(review.merged).show_mounts, true);
});

test('legacy exceptions stay explicit, empty blocks and restoring inheritance removes the entry', () => {
  const id = 'api-mount-' + 'a'.repeat(32);
  const old = { managed: true, grants: [{root_id:'local', permissions:['upload']}, {root_id:id, permissions:['read']}] };
  const next = loaded.withPolicy(old, []);
  assert.deepEqual(next.grants, [old.grants[0]]);
  assert.deepEqual(next.mount_policy, {permissions:[], overrides:[old.grants[1]]});
  const policy = { ...next.mount_policy, permissions: ['upload'] };
  const blocked = loaded.overrideFor(policy, id, []);
  assert.deepEqual(blocked.overrides[0].permissions, []);
  assert.deepEqual(loaded.overrideFor(blocked,id), { permissions:['upload'], overrides:[] });
  const review = loaded.reviewDraft(next,{...next,mount_policy:policy},{...next,mount_policy:blocked});
  assert.deepEqual(review.merged.mount_policy,blocked);
  assert.deepEqual(review.changes[0].chooseLocal(review.merged).mount_policy,policy);
});

test('twelve global choices, override rendering and operation dependencies', () => {
  for (const item of ['delete','move','copy']) {
    const pick = loaded.togglePermission([],item);
    assert.ok(pick.includes('jobs'));
    assert.deepEqual(loaded.togglePermission(pick,'jobs'),[]);
  }
  assert.deepEqual(loaded.togglePermission([], 'video_share'),['list','read','video_share']);
  assert.deepEqual(loaded.togglePermission(['list','read','video_share'],'read'),['list']);
  const roots = [{id:'biz',label:'Office',available:true,mounted:true,capabilities:['jobs.move']}];
  assert.equal(loaded.rootForOperation(roots,'move').length,1);
  assert.equal(loaded.rootForOperation(roots,'delete').length,0);
  for (const lang of ['zh-CN','zh-HK','en']) {
    const policy = { permissions:['upload'], overrides:[] };
    const html = loaded.mountEditor(lang, {roots, policy});
    assert.equal((html.match(/type="checkbox"/g) || []).length,12);
    const detail = loaded.mountEditor(lang,{roots,policy:loaded.overrideFor(policy,'biz',[])});
    assert.equal((detail.match(/type="checkbox"/g) || []).length,24);
    assert.ok(detail.includes(loaded.text(lang)('apiBlocked')));
    assert.doesNotMatch(detail,/api(Global|Permission|Override|Restore|Blocked)/);
  }
});

test('application call log view localizes stages, 403 causes and recovery hints cleanly', () => {
  const sample = {
    capacity: 2000,
    returned: 2,
    total_count: 2,
    calls: [
      {
        request_id: 'req-chunk-403',
        timestamp_ms: 1700000000000,
        application_id: 'oa',
        auth_kind: 'application',
        method: 'PUT',
        path: '/api/v1/uploads/{id}/content',
        operation: 'upload_chunk',
        root_id: 'oa-root',
        stage: 'open_temp',
        status: 403,
        outcome: 'error',
        duration_ms: 14,
        error_code: 'permission_denied',
        permission_cause: 'service_account_fs',
        hint: 'check_temp_file_acl',
      },
      {
        request_id: 'req-reg-201',
        timestamp_ms: 1699999999000,
        application_id: 'oa',
        auth_kind: 'application',
        method: 'POST',
        path: '/api/v1/uploads',
        operation: 'upload_register',
        root_id: 'oa-root',
        stage: 'readback',
        status: 201,
        outcome: 'ok',
        duration_ms: 9,
      },
    ],
  };
  for (const lang of languages) {
    const html = loaded.callsView(lang, {
      applications: [{ id: 'oa', label: 'OA Portal', enabled: true, managed: true, grants: [] }],
      initialData: sample,
    });
    const t = loaded.text(lang);
    assert.match(html, /<table class="monitor-data-table api-call-table"/);
    assert.equal([...html.matchAll(/<th scope="col">/g)].length, 5);
    assert.match(html, /monitor-badge is-danger/);
    assert.match(html, /monitor-badge is-ok/);
    assert.ok(html.includes('req-chunk-403'));
    assert.ok(html.includes(t('apiCallStage_open_temp')));
    assert.ok(html.includes(t('apiCallCause_service_account_fs')));
    assert.ok(html.includes(t('apiCallHint_check_temp_file_acl')));
    assert.ok(html.includes(t('apiCallOp_upload_register')));
    assert.doesNotMatch(html, /apiCall(?:Stage|Op|Cause|Hint|s)_/);
  }
});

test('account-only applications track account_operations in draft review and localize labels', () => {
  const before = { id: 'oa-accounts', label: 'OA Accounts', enabled: true, managed: true, grants: [], account_operations: ['read'] };
  const local = { ...before, account_operations: ['read', 'create', 'groups'] };
  const remote = { ...before, account_operations: ['read', 'state'] };
  const review = loaded.reviewDraft(before, local, remote);
  assert.deepEqual(review.merged.account_operations, ['read', 'state']);
  assert.equal(review.changes.length, 1);
  assert.equal(review.changes[0].field, 'account_operations');
  assert.deepEqual(review.changes[0].chooseLocal(review.merged).account_operations, ['read', 'create', 'groups']);
  for (const lang of languages) {
    const t = loaded.text(lang);
    for (const key of ['apiAccountOpsTitle', 'apiAccountOpsHint', 'apiAccountOnly', 'apiAccountOp_read', 'apiAccountOp_create', 'apiAccountOp_groups', 'apiAccountOp_permissions', 'apiAccountOp_profile', 'apiAccountOp_credentials', 'apiAccountOp_state']) {
      assert.notEqual(t(key), t('storage_failure'), lang + ':' + key);
    }
  }
});

test('nas groups and batch account endpoints are modeled, localized, and read-only probe scoped', () => {
  const expectedKeys = ['nasGroups', 'nasBatchPreview', 'nasBatchCreate', 'nasBatches', 'nasBatchGet', 'nasBatchCancel', 'nasBatchRetry'];
  for (const key of expectedKeys) {
    const endpoint = loaded.apiEndpoints.find(item => item.key === key);
    assert.ok(endpoint, 'missing endpoint ' + key);
    assert.equal(endpoint.group, 'accounts', key + ' must be in accounts group');
    for (const lang of languages) {
      const t = loaded.text(lang);
      assert.notEqual(t('apiDoc_' + key), t('storage_failure'), lang + ':apiDoc_' + key);
      assert.notEqual(t('apiAbout_' + key), t('storage_failure'), lang + ':apiAbout_' + key);
    }
  }
  const policy = { operations: ['read', 'create', 'groups'], shares: [], acl_roots: [], groups: ['dept-a'], groups_source: 'dsm' };
  const choice = { policy, batch: { id: 'batch-001', itemId: 'item-001' } };
  const opts = loaded.initialOptions(choice);
  const byKey = key => loaded.apiEndpoints.find(item => item.key === key);
  assert.deepEqual(loaded.filledRequest(byKey('nasGroups'), choice, opts), {});
  assert.deepEqual(loaded.filledRequest(byKey('nasBatches'), choice, opts), {});
  assert.deepEqual(loaded.filledRequest(byKey('nasBatchGet'), choice, opts), { path: { id: 'batch-001' } });
  assert.deepEqual(loaded.filledRequest(byKey('nasBatchCancel'), choice, opts), { path: { id: 'batch-001' } });
  assert.deepEqual(loaded.filledRequest(byKey('nasBatchRetry'), choice, opts), { path: { id: 'batch-001', item: 'item-001' } });
});

test('nas status endpoint, read-only probe, nas_status_read conflict review and call log are wired', async t => {
  const spec = JSON.parse(await readFile(new URL('../../internal/server/openapi.json', import.meta.url), 'utf8'));
  const ep = loaded.apiEndpoints.find(item => item.key === 'nasStatus');
  assert.ok(ep, 'missing nasStatus endpoint');
  assert.equal(ep.group, 'read');
  assert.ok(spec.paths['/api/v1/nas/status']?.get, 'missing GET /api/v1/nas/status in openapi.json');
  assert.match(curlExample(base, ep, 'oa-pilot'), /\/nfm-dev\/api\/v1\/nas\/status/);
  assert.deepEqual(loaded.filledRequest(ep, { capabilities: ['nas.status.read'] }, opts), {});
  assert.equal(loaded.filledRequest(ep, { capabilities: ['files.list'] }, opts), 'apiNasStatusPermissionRequired');

  // Probe allows GET nas/status with application key only.
  const fetcher = t.mock.method(globalThis, 'fetch', async (url, init) => {
    assert.equal(url.href, base + 'nas/status');
    assert.equal(init.method, 'GET');
    assert.equal(init.credentials, 'omit');
    return new Response(JSON.stringify({ scope: 'nas_host', cpu: { status: 'unavailable' } }), { status: 200 });
  });
  const res = await probeAPI(base, 'nas/status', '', 'nfm.demo.key', new AbortController().signal);
  assert.equal(res.status, 200);
  assert.equal(fetcher.mock.callCount(), 1);

  // reviewDraft tracks nas_status_read without false conflicts on undefined vs false.
  const before = { id: 'mon', label: 'Monitor', enabled: true, managed: true, grants: [] };
  const local = { ...before, nas_status_read: true };
  const remote = { ...before, nas_status_read: false };
  assert.equal(loaded.reviewDraft(before, local, remote).changes.length, 0);
  const conflict = loaded.reviewDraft(before, { ...before, label: 'Mine', nas_status_read: true }, { ...before, nas_status_read: true, label: 'Theirs' });
  assert.deepEqual(conflict.changes.map(c => c.field), ['label']);
  const statusConflict = loaded.reviewDraft({ ...before, nas_status_read: false }, { ...before, nas_status_read: false }, { ...before, nas_status_read: true });
  assert.deepEqual(statusConflict.changes.map(c => c.field), ['nas_status_read']);

  // Call log localizes nas_status operation and group field help exists in all languages.
  const nasList = loaded.apiEndpoints.find(item => item.key === 'nasList');
  const groupField = nasList?.fields?.find(f => f[0] === 'group');
  assert.ok(groupField, 'nasList must include group query field');
  for (const lang of languages) {
    const tr = loaded.text(lang);
    assert.notEqual(tr(groupField[3]), tr('storage_failure'), lang + ':' + groupField[3]);
    const html = loaded.callsView(lang, {
      applications: [{ id: 'mon', label: 'Monitor', enabled: true, managed: true, grants: [], nas_status_read: true }],
      initialData: {
        capacity: 2000,
        returned: 1,
        total_count: 1,
        calls: [{
          request_id: 'req-status-200',
          timestamp_ms: 1700000000000,
          application_id: 'mon',
          auth_kind: 'application',
          method: 'GET',
          path: '/api/v1/nas/status',
          operation: 'nas_status',
          stage: 'read',
          status: 200,
          outcome: 'ok',
          duration_ms: 3,
        }],
      },
    });
    assert.ok(html.includes(tr('apiCallOp_nas_status')), lang + ' call log op');
    assert.ok(!html.includes('apiCallOp_nas_status'), lang);
  }
});


test('OA notices use the original key, identity and rendered content without exposing write controls to the probe', async () => {
  const endpoint = key => apiEndpoints.find(e => e.key === key);
  for (const key of ['nasOpen', 'nasBatchPreview', 'nasBatchCreate', 'nasSetGroup', 'nasState', 'nasProfile']) {
    assert.ok(endpoint(key).fields.some(([name]) => name.endsWith('notification.body')),key);
  }
  for (const key of ['nasOpenMailRetry','nasBatchMailRetry','nasChangeMailRetry']) {
    const cmd = curlExample(base, endpoint(key), 'example');
    assert.match(cmd, /"mail_stamp":/);
    assert.match(cmd, /"notification":/);
    assert.doesNotMatch(cmd, /include_initial_password|<INITIAL_PASSWORD>/);
  }
  assert.match(curlExample(base, endpoint('nasChangeMailRetry'), 'example'), /staff-example\/state\/retry-mail/);
  assert.match(curlExample(base, endpoint('nasState'), 'example'), /NFM_IDEMPOTENCY_KEY/);
});

test('0.3.2 exposes independent OA and training grants and scoped templates', () => {
  const rights = ['list','read','training_read','training_progress'];
  assert.deepEqual(loaded.togglePermission([], 'training_progress'), rights);
  assert.deepEqual(loaded.togglePermission(rights, 'training_read'), ['list','read']);
  assert.deepEqual(loaded.togglePermission(rights, 'list'), ['read']);
  assert.equal(loaded.grantIssue({ sharing_enabled: true }, rights), '');
  assert.equal(loaded.grantIssue({ sharing_enabled: true }, ['list','read','training_progress']), 'apiTrainingDependency');
  for (const id of ['treeSearch','treeArchive','oaExpiry','oaSetExpiry','oaLogin','oaLog','oaGroupCreate','oaGroupGet','oaGroupEdit','oaRoster','oaBroadcast','courseInfo','courseCover','coursePlay','courseRecords','courseSave']) {
    assert.ok(endpoint(id), id);
  }
  assert.deepEqual(endpoint('courseRecords').permissions, rights);
  assert.deepEqual(endpoint('coursePlay').permissions, rights.slice(0,3));
  assert.doesNotMatch(loaded.javaScriptExample(base, endpoint('coursePlay')), /console.log\(await response\.json/);
  assert.ok(!endpoint('oaRoster').body('test').confirm);
  assert.equal(endpoint('oaBroadcast').idempotency, true);
  assert.deepEqual(endpoint('oaBroadcast').body('test').notification, endpoint('oaRoster').body('test').notification);
  for (const language of languages) {
    const t = text(language);
    for (const op of ['history_read','expiration_read','expiration_write','login_read','group_manage','batch_notify']) {
      assert.notEqual(t('apiAccountOp_' + op), t('storage_failure'));
    }
    for (const right of rights) assert.notEqual(t('apiPermission_' + right), t('storage_failure'));
  }
});

test('OA upload, version and temporary access examples use distinct grants', () => {
  assert.deepEqual(endpoint('oaIntake').permissions, ['oa_direct', 'upload']);
  assert.equal(endpoint('oaIntake').body('root').items[0].commit_mode, 'manual');
  assert.deepEqual(endpoint('oaLocate').permissions, ['oa_files', 'read']);
  assert.equal(endpoint('oaGrant').access, 'temporary_grants');
  for (const example of [curlExample(base, endpoint('oaGrant'), 'root'), loaded.javaScriptExample(base,endpoint('oaGrant'))]) {
    assert.match(example, /X-NFM-Actor/);
    assert.match(example, /X-NFM-Ticket/);
  }
  assert.match(curlExample(base,endpoint('oaRestore'),'root'), /versions\/1\/restore/);
  assert.deepEqual(loaded.togglePermission([], 'oa_direct'), ['oa_direct']);
});
