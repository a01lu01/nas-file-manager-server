import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { ApiGettingStarted, ApiReference } from './src/ApiGuide';",
  "import { apiCenterMessages } from './src/api-center-messages';",
  "import { translator } from './src/i18n';",
  "export { apiCenterMessages };",
  "export * from './src/api-center-model';",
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
    if (endpoint.idempotency) assert.ok(snippet.includes('Idempotency-Key: $NFM_REQUEST_ID'), endpoint.key);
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
  assert.deepEqual(group.map(item => item.key), [
    'shareFile', 'listShares', 'shareAccess', 'revokeVideoShare', 'revokeFolderShare', 'revokeImageShare',
  ]);
  for (const item of group) assert.deepEqual(item.permissions, ['list', 'read', 'video_share'], item.key);
  const create = group[0];
  assert.deepEqual(create.body('oa-pilot'), {
    root_id: 'oa-pilot', path: 'example.mp4', kind: 'video', version: '89ab'.repeat(16),
  });
  assert.match(curlExample(base, group[2], 'oa-pilot'), /shares\/a41d8cd98f004204e9800998ecf8427b\/access/);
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
