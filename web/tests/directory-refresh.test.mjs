import { afterEach, test } from 'node:test';
import assert from 'node:assert/strict';
import { setImmediate as turn } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const compiled = await build({
  entryPoints: [fileURLToPath(new URL('../src/files/directory-refresh.ts', import.meta.url))],
  bundle: true, write: false, format: 'esm', platform: 'browser',
});
const { affectsFolder, readDirectory, mergePage, retainSelection, watchFileJobs } =
  await import('data:text/javascript;base64,' + Buffer.from(compiled.outputFiles[0].text).toString('base64'));
const originalFetch = globalThis.fetch;
afterEach(() => { globalThis.fetch = originalFetch; });
const reply = data => Response.json(data);
const entry = name => ({ name, version: name + '-v1' });
const page = (names, cursor = '', mappings = {}) => ({
  items: names.map(entry), more: !!cursor, next_after: cursor, video_mappings: mappings,
});
const job = (id, state = 'queued', kind = 'delete') => ({
  id, kind, state, request: { root_id: 'dept', source_path: '课程/数学/' + id, target_parent: '备份' },
});
const directory = { root: 'dept', path: '课程/数学' };

test('a change only invalidates affected real directories, including a move to the same parent', () => {
  const deletion = job('one');
  const move = job('one', 'succeeded', 'move');
  const copy = job('one', 'succeeded', 'copy');
  const other = { ...directory, path: '备份' };
  assert.equal(affectsFolder(deletion, directory), true);
  assert.equal(affectsFolder(deletion, other), false);
  assert.equal(affectsFolder(deletion, { ...directory, root: 'other' }), false);
  assert.equal(affectsFolder(deletion, { ...directory, path: '课程/数学2' }), false);
  assert.equal(affectsFolder(move, other), true);
  assert.equal(affectsFolder(move, directory), true);
  move.request.target_parent = directory.path;
  assert.equal(affectsFolder(move, directory), true);
  assert.equal(affectsFolder(copy, directory), false);
  assert.equal(affectsFolder(copy, other), true);
  deletion.request.source_path = 'photo.jpg';
  assert.equal(affectsFolder(deletion, { ...directory, path: '.' }), true);
});

test('refresh walks the new cursors to the loaded depth and replaces stale rows and video mappings atomically', async () => {
  const pages = [page(['a', 'b'], 'b', { a: { current: true } }), page(['c'], 'c')];
  const cursors = [];
  globalThis.fetch = async url => {
    const params = new URL(url, 'https://test.invalid/').searchParams;
    cursors.push([params.get('path'), params.get('after'), params.get('video_mappings')]);
    return reply(pages.shift());
  };
  const listing = await readDirectory(directory, { after: '', depth: 2 }, true, new AbortController().signal);
  assert.deepEqual(cursors, [[directory.path, '', '1'], [directory.path, 'b', '1']]);
  assert.deepEqual(listing, page(['a', 'b', 'c'], 'c', { a: { current: true } }));
  const appended = mergePage(listing, page(['a', 'd']));
  assert.deepEqual(appended.items.map(x => x.name), ['b', 'c', 'a', 'd']);
  assert.deepEqual(appended.video_mappings, {});
  globalThis.fetch = async () => reply(page([]));
  assert.deepEqual(await readDirectory(directory, { after: '', depth: 3 }, false, new AbortController().signal), page([]));
});

test('load more fetches one page, and a navigation abort stops a late multi-page response', async () => {
  let reads = 0;
  const controller = new AbortController();
  globalThis.fetch = async url => {
    reads++;
    if (reads === 2) controller.abort();
    return reply(page(['z'], 'z'));
  };
  await readDirectory(directory, { after: 'b', depth: 5 }, false, controller.signal);
  assert.equal(reads, 1);
  await assert.rejects(readDirectory(directory, { after: '', depth: 5 }, false, controller.signal), { name: 'AbortError' });
  assert.equal(reads, 2);
});

function watcher(t) {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  globalThis.document = Object.assign(new EventTarget(), { hidden: false });
  const batches = [];
  const monitor = watchFileJobs(jobs => batches.push(jobs.map(j => [j.id, j.state, j.error_code])));
  t.after(() => { monitor.stop(); delete globalThis.document; });
  return {
    ...monitor, batches,
    tick: async () => { t.mock.timers.tick(3000); await turn(); },
    hide: value => { document.hidden = value; document.dispatchEvent(new Event('visibilitychange')); },
  };
}

test('poll only submitted jobs, coalesce final states and stop when no jobs are active', async t => {
  const { batches, track, tick } = watcher(t);
  const responses = [{ jobs: [job('a', 'running'), job('b', 'stopping'), job('else', 'succeeded')] },
    { jobs: [job('a', 'succeeded'), { ...job('b', 'partial'), error_code: 'permission_denied' }] }];
  let reads = 0;
  globalThis.fetch = async () => { reads++; return reply(responses.shift()); };
  track([job('a'), job('b')]);
  await tick();
  assert.deepEqual(batches, []);
  await tick();
  await tick();
  assert.equal(reads, 2);
  assert.deepEqual(batches, [[['a', 'succeeded', undefined], ['b', 'partial', 'permission_denied']]]);
});

test('an already completed job is applied immediately, an older job outside the list window is checked by ID', async t => {
  const { batches, track, tick } = watcher(t);
  const calls = [];
  globalThis.fetch = async url => {
    calls.push(url);
    return reply(url.endsWith('/jobs') ? { jobs: [job('new', 'succeeded')] } : job('old', 'succeeded'));
  };
  track([job('done', 'succeeded'), job('new'), job('old')]);
  assert.deepEqual(batches, [[['done', 'succeeded', undefined]]]);
  await tick();
  assert.deepEqual(calls, ['./api/v1/jobs', './api/v1/jobs/old']);
  assert.equal(batches[1].length, 2);
});

test('hidden tabs pause, transient errors recover, and disposal ignores late status responses', async t => {
  const { batches, track, tick, hide, stop } = watcher(t);
  let attempts = 0, release, pending;
  globalThis.fetch = async (_, init) => {
    attempts++;
    if (attempts === 1) throw new Error('offline');
    pending = init.signal;
    return new Promise(resolve => { release = () => resolve(reply(job('a', 'succeeded'))); });
  };
  hide(true);
  track([job('a')]);
  await tick();
  assert.equal(attempts, 0);
  hide(false);
  await tick();
  await tick();
  assert.equal(attempts, 2);
  stop();
  assert.equal(pending.aborted, true);
  release();
  await turn();
  await tick();
  assert.deepEqual(batches, []);
});

test('selection retains unchanged versions only and appending does not uncheck earlier pages', () => {
  const previous = new Map([['a', 'a-v1'], ['b', 'old'], ['c', 'c-v1']]);
  assert.deepEqual([...retainSelection(previous, page(['a', 'b']), false)], [['a', 'a-v1']]);
  assert.deepEqual([...retainSelection(previous, page(['a', 'b']), true)], [['a', 'a-v1'], ['c', 'c-v1']]);
  assert.equal(retainSelection(previous, page([]), false).size, 0);
});

test('missing and unreachable jobs are never reported as successful or retried forever', async t => {
  const { batches, track, tick } = watcher(t);
  let reads = 0;
  globalThis.fetch = async url => {
    reads++;
    if (url.endsWith('/missing')) return Response.json({ error: { code: 'job_record_unavailable' } }, { status: 404 });
    throw new Error('offline');
  };
  track([job('missing')]);
  await tick();
  track([job('unknown')]);
  for (let i = 0; i < 6; i++) await tick();
  assert.equal(reads, 5);
  assert.deepEqual(batches, ['missing', 'unknown'].map(id => [[id, 'needs_verification', 'job_record_unavailable']]));
});
