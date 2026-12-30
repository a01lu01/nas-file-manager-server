import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const entry = `
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { HeaderInspection } from './src/HeaderInspection';
import { translator } from './src/i18n';
export function render(language, state, inspection, ready = true) {
  return renderToStaticMarkup(React.createElement(HeaderInspection, {
    root: 'test', id: 'a'.repeat(64), version: 'b'.repeat(64), state,
    inspection, ready, disabled: false, language, t: translator(language),
  }));
}
export { translator };
`;
const compiled = await build({
  stdin: { contents: entry, resolveDir: fileURLToPath(new URL('..', import.meta.url)), loader: 'tsx' },
  bundle: true, write: false, format: 'esm', platform: 'browser',
  define: { 'process.env.NODE_ENV': '"production"' },
});


const { render, translator } = await import(`data:text/javascript;base64,${Buffer.from(compiled.outputFiles[0].text).toString('base64')}`);

test('inspection action is limited to settled observations in three languages', () => {
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    for (const state of ['awaiting_verification', 'confirmed_upload']) {
      assert.ok(render(language, state).includes(translator(language)('monitor_inspect')));
    }
    assert.equal(render(language, 'writing'), '');
    assert.equal(render(language, 'missing'), '');
  }
});

test('inspection facts and status parameters are readable in all languages', () => {
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    const t = translator(language);
    const result = render(language, 'awaiting_verification', {
      status: 'header_recognized', media_type: 'image/png', width: 7, height: 9,
      bytes_read: 128, checked_ms: 1794880800000, revision: 1,
    });
    assert.ok(result.includes('PNG') && result.includes('7 × 9') && result.includes('128 B'));
    assert.ok(result.includes(t('monitor_inspection_header_recognized')));
    const details = t('monitor_inspection_details', { size: '512 B', time: 'TIME' });
    assert.ok(details.includes('512 B') && details.includes('TIME') && !details.includes('{'));
    for (const status of ['empty', 'unrecognized', 'invalid_header', 'budget_exceeded']) {
      assert.notEqual(t(`monitor_inspection_${status}`), t('storage_failure'));
    }
    assert.notEqual(t('candidate_not_ready'), t('storage_failure'));
  }
});

test('confirmed submission waits for the independent inspection-ready signal', () => {
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    const html = render(language, 'confirmed_upload', undefined, false);
    assert.ok(html.includes('disabled'));
    assert.ok(html.includes(translator(language)('monitor_inspection_waiting')));
  }
});
