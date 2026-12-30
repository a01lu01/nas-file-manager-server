import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const bundled = await build({ entryPoints: [fileURLToPath(new URL('../src/office/read.ts', import.meta.url))],
  bundle: true, write: false, format: 'esm' });
const { sharedDocumentSource } = await import('data:text/javascript;base64,' + Buffer.from(bundled.outputFiles[0].text).toString('base64'));

test('a shared Office preview is limited to this deployment and its authorized preview routes', () => {
  const base = new URL('https://nas.example.test/nfm-dev/office-preview.html');
  const parse = source => sharedDocumentSource(new URLSearchParams({ source, name: '教案.DOCX' }).toString(), base);
  assert.equal(parse('/nfm-dev/image-content/demo').format, 'docx');
  assert.equal(parse('/nfm-dev/folder-content/demo?file=%E6%95%99%E6%A1%88.docx').source.searchParams.get('file'), '教案.docx');
  for (const source of ['/image-content/demo', '/nfm-dev/api/v1/files', '/nfm-dev/image-content/demo?download=1',
    'https://outside.example.test/nfm-dev/image-content/demo', 'https://viewer:unused@nas.example.test/nfm-dev/image-content/demo']) {
    assert.equal(parse(source), undefined);
  }
});
