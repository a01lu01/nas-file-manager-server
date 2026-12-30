import { test, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const compiled = await build({ entryPoints: [fileURLToPath(new URL('../src/api.ts', import.meta.url))], bundle: true, write: false, format: 'esm', platform: 'browser' });
const api = await import(`data:text/javascript;base64,${Buffer.from(compiled.outputFiles[0].text).toString('base64')}`);
const originalFetch = globalThis.fetch;
globalThis.window = new EventTarget();
afterEach(() => { globalThis.fetch = originalFetch; });
const response = value => new Response(JSON.stringify(value), { status: 200, headers: { 'Content-Type': 'application/json' } });

test('file locations retain Unicode and literal special characters', () => {
  const location = new URL(api.fileURL('one', '目录/带 # 与 %.mp4', 'abc'), 'https://nfm.test/');
  assert.equal(location.searchParams.get('path'), '目录/带 # 与 %.mp4');
  assert.equal(api.join('.', 'a'), 'a');
  assert.equal(api.parentOf('a/b'), 'a');
});

test('requests use the cookie origin and required mutation header', async () => {
  globalThis.fetch = async (url, init) => {
    assert.equal(url, './api/v1/directories');
    assert.equal(init.credentials, 'same-origin');
    assert.equal(init.redirect, 'error');
    assert.equal(init.headers.get('X-NFM-Request'), '1');
    assert.equal(init.headers.get('Idempotency-Key'), 'same-key');
    return response({ ok: true });
  };
  assert.deepEqual(await api.post('directories', {}, undefined, 'same-key'), { ok: true });
});

test('server failures expose a stable code without an HTML response body', async () => {
  globalThis.fetch = async () => new Response('<h1>private proxy body</h1>', { status: 502 });
  await assert.rejects(api.request('files'), error => error.code === 'storage_failure' && !error.message.includes('private'));
});

test('chunk uploads use the actual offset query and finish only after confirmation', async () => {
  const calls = [];
  globalThis.fetch = async (url, init) => {
    calls.push(url);
    if (url.endsWith('/uploads')) return response({ id: 'owned', state: 'registered', received_bytes: 0 });
    if (url.includes('/content?offset=0')) { assert.equal(init.body.size, 4); return response({ id: 'owned', state: 'ready', received_bytes: 4 }); }
    if (url.endsWith('/complete')) return response({ id: 'owned', state: 'completed' });
    throw new Error('unexpected request');
  };
  await api.uploadSources([{ file: new File(['test'], 'test.txt'), key: 'same-key' }], 'one', '.', new AbortController().signal, () => {});
  assert.deepEqual(calls, ['./api/v1/uploads', './api/v1/uploads/owned/content?offset=0', './api/v1/uploads/owned/complete']);
});

test('an interrupted response resumes from the server-confirmed offset using the same File', async () => {
  const sources = [{ file: new File(['test'], 'test.txt'), key: 'same-key' }];
  let writing = true;
  globalThis.fetch = async url => {
    if (url.endsWith('/uploads')) return response({ id: 'owned', state: 'registered', received_bytes: 0 });
    if (url.endsWith('/content?offset=0')) throw new Error('lost acknowledgement');
    if (url.endsWith('/owned')) { assert.equal(writing, false); return response({ id: 'owned', state: 'ready', received_bytes: 4 }); }
    if (url.endsWith('/complete')) return response({ state: 'completed' });
    throw new Error('duplicate content write');
  };
  await assert.rejects(api.uploadSources(sources, 'one', '.', new AbortController().signal, () => {}));
  assert.equal(sources[0].id, 'owned'); writing = false;
  await api.uploadSources(sources, 'one', '.', new AbortController().signal, () => {});
});

test('no-progress acknowledgement cannot spin or report success', async () => {
  globalThis.fetch = async url => url.endsWith('/uploads') ? response({ id: 'owned', state: 'registered', received_bytes: 0 }) : response({ id: 'owned', state: 'receiving', received_bytes: 0 });
  await assert.rejects(api.uploadSources([{ file: new File(['test'], 'test.txt'), key: 'key' }], 'one', '.', new AbortController().signal, () => {}), error => error.code === 'upload_result_uncertain');
});

test('cancelled attempts cannot register another upload', async () => {
  let calls = 0;
  globalThis.fetch = async () => { calls++; throw new Error('should not be called'); };
  const controller = new AbortController(); controller.abort();
  await assert.rejects(api.uploadSources([{ file: new File(['x'], 'x'), key: 'key' }], 'one', '.', controller.signal, () => {}));
  assert.equal(calls, 0);
});
