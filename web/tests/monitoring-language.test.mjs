import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const sourceURL = new URL('../src/i18n.ts', import.meta.url);
const source = await readFile(sourceURL, 'utf8');
const compiled = await build({ entryPoints: [fileURLToPath(sourceURL)], bundle: true, write: false, format: 'esm' });
const { translator } = await import(`data:text/javascript;base64,${Buffer.from(compiled.outputFiles[0].text).toString('base64')}`);

test('all monitoring states and reasons have three-language text', () => {
  const keys = new Set([...source.matchAll(/^  (monitor_\w+|monitoring):/gm)].map(match => match[1]));
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    const t = translator(language);
    for (const key of keys) assert.notEqual(t(key, { count: 7 }), t('storage_failure'), `${language} ${key}`);
    for (const key of ['monitor_directories', 'monitor_pending']) {
      assert.ok(t(key, { count: 7 }).includes('7'));
      assert.ok(!t(key, { count: 7 }).includes('{'));
    }
  }
});

test('history retention and direct-upload guidance keep localized parameters', () => {
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    const t = translator(language);
    const retention = t('monitor_history_retention', { days: 7, count: 10000 });
    assert.ok(retention.includes('7') && retention.includes('10000') && !retention.includes('{'));
    const hint = t('monitor_hint');
    assert.ok(hint.includes('SMB') && hint.includes('WebDAV'));
    assert.notEqual(t('monitor_confirmed_upload'), t('monitor_awaiting_verification'));
  }
});

test('all media storage, review and backfill labels preserve their parameters', () => {
  const keys = new Set([...source.matchAll(/^  (mf\w+):/gm)].map(match => match[1]));
  assert.ok(keys.size >= 60);
  for (const key of keys) {
    const params = language => [...translator(language)(key).matchAll(/\{(\w+)\}/g)].map(m => m[1]).sort();
    for (const language of ['en', 'zh-CN', 'zh-HK']) {
      const t = translator(language);
      assert.notEqual(t(key), t('storage_failure'), language + ' ' + key);
      assert.deepEqual(params(language), params('en'), language + ' ' + key);
    }
  }
});
