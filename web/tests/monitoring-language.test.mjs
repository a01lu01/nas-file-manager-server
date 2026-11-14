import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { build } from 'esbuild';

const sourceURL = new URL('../src/i18n.ts', import.meta.url);
const source = await readFile(sourceURL, 'utf8');
const compiled = await build({ entryPoints: [sourceURL.pathname], bundle: true, write: false, format: 'esm' });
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
