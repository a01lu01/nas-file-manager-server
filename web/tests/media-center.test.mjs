import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const rootDir = fileURLToPath(new URL('..', import.meta.url));

const entry = [
  "export * from './src/media-center-model';",
  "export { translator } from './src/i18n';",
].join('\n');

const built = await build({
  stdin: { contents: entry, resolveDir: rootDir, loader: 'ts' },
  bundle: true,
  write: false,
  format: 'esm',
  platform: 'browser',
  define: { 'process.env.NODE_ENV': '"production"' },
});

const loaded = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
const {
  buildPairingCode,
  defaults,
  editablePreset,
  formatExecutionBackend,
  translator,
} = loaded;

const languages = ['en', 'zh-CN', 'zh-HK'];
const makeOrigin = (scheme, host) => `${scheme}://${host}`;

test('buildPairingCode generates a valid base64url nfm-worker pairing URI with UTF-8 label', () => {
  const origin = makeOrigin('https', 'nas.example.local:8443') + '///';
  const uri = buildPairingCode({
    url: origin,
    instance_id: 'srv-001',
    node_id: 'win-gpu-01',
    key: 'secret-key-abc',
    label: '剪辑室工作站 01',
  });

  assert.ok(uri.startsWith('nfm-worker://pair?v=1&data='));
  const encoded = uri.slice('nfm-worker://pair?v=1&data='.length);
  assert.ok(!/[+/=]/.test(encoded), 'pairing payload must be unpadded base64url');

  const padded = encoded.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (encoded.length % 4)) % 4);
  const decoded = JSON.parse(Buffer.from(padded, 'base64').toString('utf8'));
  assert.deepEqual(decoded, {
    url: makeOrigin('https', 'nas.example.local:8443'),
    instance_id: 'srv-001',
    node_id: 'win-gpu-01',
    key: 'secret-key-abc',
    label: '剪辑室工作站 01',
  });
});

test('editablePreset omits legacy threads field while preserving encoding settings', () => {
  assert.equal('threads' in defaults, false);
  const edited = editablePreset({
    name: 'archive-h264',
    revision: 2,
    settings: {
      encoder: 'libx264',
      preset: 'medium',
      threads: 8,
      crf: 24,
      max_short_edge: 1080,
      max_fps: 30,
      keyframe_interval_seconds: 2,
    },
  });
  assert.equal('threads' in edited, false);
  assert.deepEqual(edited, {
    encoder: 'libx264',
    preset: 'medium',
    crf: 24,
    max_short_edge: 1080,
    max_fps: 30,
    keyframe_interval_seconds: 2,
  });
});

test('formatExecutionBackend formats CPU and Windows multi-hardware backends', () => {
  assert.equal(formatExecutionBackend('cpu'), 'CPU');
  assert.equal(formatExecutionBackend('nvdec-nvenc'), 'GPU · NVDEC / NVENC');
  assert.equal(formatExecutionBackend('amf'), 'GPU · AMD AMF');
  assert.equal(formatExecutionBackend('qsv'), 'GPU · Intel QSV');
  assert.equal(formatExecutionBackend(''), null);
  assert.equal(formatExecutionBackend(undefined), null);
});

test('all 0.2.6 media center keys are localized in three languages', () => {
  const keys = [
    'mcGPU',
    'mcNodeState',
    'mcLocalIntake',
    'mcSelectAllRoots',
    'mcClearAllRoots',
    'mcPairingCode',
    'mcPairingCodeHint',
    'mcCopyPairingCode',
    'mcRawKey',
    'mcCopyRawKey',
    'mcCopied',
    'mcFailureReason',
  ];
  for (const language of languages) {
    const t = translator(language);
    for (const key of keys) {
      assert.notEqual(t(key), t('storage_failure'), `${language} missing ${key}`);
    }
    assert.ok(!t('mcGPU').includes('NVIDIA'), `${language} mcGPU should not hardcode NVIDIA`);
  }
});
