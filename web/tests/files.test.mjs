import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const rootDir = fileURLToPath(new URL('..', import.meta.url));

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { FileBrowser } from './src/FileBrowser';",
  "export * from './src/volume-paths';",
  "export * from './src/files/file-model';",
  "import { DispatchTargets, dispatchChoices } from './src/files/DispatchTargets';",
  "export { translator, dispatchChoices };",
  "export function renderTargets(language, choices, busy) {",
  "  return renderToStaticMarkup(React.createElement(DispatchTargets, { choices, busy, t: translator(language), onChange() {} }));",
  "}",
  "export function renderFiles(language, props) {",
  "  return renderToStaticMarkup(React.createElement(FileBrowser, { ...props, language, t: translator(language) }));",
  "}",
].join('\n');

const built = await build({
  stdin: { contents: entry, resolveDir: rootDir, loader: 'tsx' },
  bundle: true,
  write: false,
  format: 'esm',
  platform: 'browser',
  loader: { '.css': 'empty' },
  define: { 'process.env.NODE_ENV': '"production"' },
});

const loaded = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
const {
  activeVolumes,
  classifyEntry,
  classifyMediaDispatchEntries,
  countVolumeFolders,
  filterAndSortEntries,
  initialSelectedVolume,
  isInlinePreviewable,
  isMediaDispatchCandidate,
  listVolumeSharedFolders,
  matchesCategory,
  renderFiles,
  summarizeEntries,
  translator,
  truncateMiddleName,
} = loaded;

const languages = ['en', 'zh-CN', 'zh-HK'];

test('all new file browser and preview keys are localized in three languages', () => {
  const keys = [
    'filesHeroTitle',
    'filesHeroDesc',
    'filesKpiVolume',
    'filesKpiShares',
    'filesKpiWritable',
    'filesKpiShareable',
    'filesKpiItems',
    'filesKpiFolders',
    'filesKpiFiles',
    'filesKpiSize',
    'filesPermReadWrite',
    'filesPermReadOnly',
    'filesTagMonitored',
    'filesTagShareable',
    'filesCat_all',
    'filesCat_folder',
    'filesCat_image',
    'filesCat_video',
    'filesCat_document',
    'filesCat_archive',
    'filesActionPreview',
    'filesActionShare',
    'filesActionDownload',
    'filesColActions',
    'filesDropTitle',
    'filesDropSub',
    'filesPreviewPrev',
    'filesPreviewNext',
    'filesPreviewOpenTab',
    'filesPreviewUnsupported',
    'filesPreviewTooLarge',
    'filesPreviewError',
    'filesSelectedSummary',
    'filesResetFilter',
    'filesVolumesNav',
  ];
  for (const language of languages) {
    const t = translator(language);
    for (const key of keys) {
      assert.notEqual(t(key, { count: 2, size: '1 MiB', folder: 'Media' }), t('storage_failure'), `${language} missing ${key}`);
    }
    assert.ok(t('filesSelectedSummary', { count: 3, size: '10 MiB' }).includes('3'));
    assert.ok(t('filesDropSub', { folder: 'Photos' }).includes('Photos'));
  }
});

test('file-model classifies entries, filters by category and summarizes accurately', () => {
  const entries = [
    { name: 'Photos', directory: true, size: 0, modified_ms: 100, version: 'v1' },
    { name: 'hero.png', directory: false, size: 1200, modified_ms: 300, version: 'v1' },
    { name: 'demo.mp4', directory: false, size: 8000, modified_ms: 200, version: 'v1' },
    { name: 'notes.md', directory: false, size: 400, modified_ms: 500, version: 'v1' },
    { name: 'archive.zip', directory: false, size: 2000, modified_ms: 400, version: 'v1' },
  ];

  assert.equal(classifyEntry(entries[0]), 'folder');
  assert.equal(classifyEntry(entries[1]), 'image');
  assert.equal(classifyEntry(entries[2]), 'video');
  assert.equal(classifyEntry(entries[3]), 'text');
  assert.equal(classifyEntry(entries[4]), 'archive');
  assert.equal(isInlinePreviewable(entries[0]), false);
  assert.equal(isInlinePreviewable(entries[1]), true);
  assert.equal(matchesCategory(entries[2], 'video'), true);
  assert.equal(matchesCategory(entries[3], 'document'), true);

  assert.deepEqual(summarizeEntries(entries), {
    total: 5,
    folders: 1,
    files: 4,
    totalBytes: 11600,
  });

  const sorted = filterAndSortEntries(entries, {
    query: '',
    category: 'all',
    sort: 'size',
    ascending: false,
    language: 'zh-CN',
  });
  assert.equal(sorted[0].name, 'Photos');
  assert.equal(sorted[1].name, 'demo.mp4');

  assert.equal(truncateMiddleName('short.txt'), 'short.txt');
  const truncated = truncateMiddleName('2026-产品发布会完整现场高清录制母带视频文件.mp4');
  assert.ok(truncated.includes('…') && truncated.endsWith('.mp4'));
});

test('single-volume FileBrowser directly shows shared folders under the volume without extra volume picker', () => {
  const roots = [
    { id: 'media', label: '家庭影音库', read_only: false, permissions: ['read', 'list', 'write'], monitoring: true, video_sharing: true },
    { id: 'photos', label: '家庭相册', read_only: true, permissions: ['read', 'list'], monitoring: false, video_sharing: false },
  ];
  const volumes = [
    { id: 'vol1', label: '/volume1', locations: [{ root_id: 'media', path: 'Media' }, { root_id: 'photos', path: 'Photos' }] },
    { id: 'empty', label: '/volume3', locations: [] },
  ];

  assert.equal(activeVolumes(volumes).length, 1);
  assert.equal(initialSelectedVolume(volumes)?.id, 'vol1');
  assert.equal(countVolumeFolders(volumes[0]), 2);
  assert.equal(listVolumeSharedFolders(volumes[0], '.', roots).length, 2);

  for (const language of languages) {
    const t = translator(language);
    const html = renderFiles(language, { roots, volumes });
    assert.ok(html.includes('files-hero'));
    assert.ok(html.includes(t('filesHeroTitle')));
    assert.ok(html.includes('Media'));
    assert.ok(html.includes('Photos'));
    assert.ok(html.includes(t('filesPermReadWrite').replace('&', '&amp;')));
    assert.ok(html.includes(t('filesPermReadOnly')));
  }
});

test('a mapped subdirectory opens its real folder and keeps virtual breadcrumbs', () => {
  const volume = { id: 'vol', label: '/volume1', locations: [
    { root_id: 'teaching', path: '公开课/英语', directory: '课程/英语' },
    { root_id: 'teaching', path: '公开课/美术', directory: '课程/美术' },
  ] };
  assert.equal(loaded.volumeLocation(volume, '公开课'), undefined);
  assert.deepEqual(loaded.volumeDirectories(volume, '公开课'), ['英语', '美术']);
  assert.deepEqual(loaded.volumeLocation(volume, '公开课/英语'), {rootID: 'teaching', relative: '课程/英语'});
  assert.deepEqual(loaded.volumeLocation(volume, '公开课/美术/班级 A'), {rootID: 'teaching', relative: '课程/美术/班级 A'});
  assert.equal(loaded.volumeLocation(volume, '公开课/英语2'), undefined);
});

test('media dispatch classifies videos, HEIF images, and skipped entries accurately', () => {
  const entries = [
    { name: 'Folder', directory: true, size: 0, modified_ms: 100, version: 'v1' },
    { name: 'clip.mp4', directory: false, size: 8000, modified_ms: 200, version: 'v1' },
    { name: 'raw.MOV', directory: false, size: 9000, modified_ms: 210, version: 'v2' },
    { name: 'photo.heic', directory: false, size: 1200, modified_ms: 300, version: 'v3' },
    { name: 'readme.txt', directory: false, size: 400, modified_ms: 400, version: 'v4' },
  ];

  assert.equal(isMediaDispatchCandidate(entries[0], { canVideo: true, canHeif: true }), false);
  assert.equal(isMediaDispatchCandidate(entries[1], { canVideo: true, canHeif: false }), true);
  assert.equal(isMediaDispatchCandidate(entries[1], { canVideo: false, canHeif: true }), false);
  assert.equal(isMediaDispatchCandidate(entries[3], { canVideo: false, canHeif: true }), true);
  assert.equal(isMediaDispatchCandidate(entries[4], { canVideo: true, canHeif: true }), false);

  const result = classifyMediaDispatchEntries(entries, {
    canVideo: true,
    canHeif: true,
    outputEnabled: true,
    hasPresets: true,
  });
  assert.equal(result.videos.length, 2);
  assert.equal(result.images.length, 1);
  assert.equal(result.dispatchable.length, 3);
  assert.equal(result.skipped.length, 2);
  assert.equal(result.skipped[0].reason, 'folder');
  assert.equal(result.skipped[1].reason, 'unsupported');

  const noOutput = classifyMediaDispatchEntries(entries, {
    canVideo: true,
    canHeif: true,
    outputEnabled: false,
    hasPresets: true,
  });
  assert.equal(noOutput.videos.length, 0);
  assert.equal(noOutput.images.length, 1);
  assert.ok(noOutput.skipped.some(item => item.entry.name === 'clip.mp4' && item.reason === 'output_disabled'));
});

test('media dispatch and LAN origin error keys are localized in three languages', () => {
  const keys = [
    'dispatchTargets', 'dispatchAuto', 'dispatchCount', 'dispatchReset', 'dispatchChoose', 'dispatchLimit',
    'dispatchNoRoot', 'dispatchNoHeif', 'dispatchNoVideo', 'dispatchNoPreset', 'dispatchInvalid', 'dispatchPinned',
    'job_record_unavailable',
    'mediaDispatchTitle',
    'mediaDispatchAction',
    'mediaDispatchShort',
    'mediaDispatchHint',
    'mediaDispatchVideoCount',
    'mediaDispatchImageCount',
    'mediaDispatchSkippedCount',
    'mediaDispatchEligible',
    'mediaDispatchKindVideo',
    'mediaDispatchKindHeif',
    'mediaDispatchBatchLimit',
    'mediaDispatchEmpty',
    'mediaDispatchSkippedList',
    'mediaDispatchSubmit',
    'mediaDispatchSummary',
    'mediaDispatchQueued',
    'mediaDispatchSkipFolder',
    'mediaDispatchSkipUnsupported',
    'mediaDispatchSkipNoVideoPerm',
    'mediaDispatchSkipNoHeifPerm',
    'mediaDispatchSkipOutputDisabled',
    'mediaDispatchSkipNoPresets',
    'origin_not_allowed',
    'media_check_unavailable',
  ];
  for (const language of languages) {
    const t = translator(language);
    for (const key of keys) {
      assert.notEqual(t(key, { count: 2, max: 30, ok: 2, failed: 0 }), t('storage_failure'), `${language} missing ${key}`);
    }
  }
});

const preset = { name: '1080p', revision: 'rev1' };
const needs = { video: true, heif: true, preset };
const ready = { id: 'node', label: 'China <NAS> 01', state: 'ready', online: true, root_allowed: true,
  video: true, heif: true, profiles: [preset] };

test('dispatch shows the reason for a blocked target while paused and offline nodes can still queue', () => {
  const nodes = [{}, { state: 'paused' }, { online: false, profiles: [] }, { state: 'draining' },
    { root_allowed: false }, { heif: false }, { video: false }, { profiles: [{ ...preset, revision: 'old' }] }]
    .map((changes, i) => ({ ...ready, ...changes, id: String(i) }));
  const selected = loaded.dispatchChoices(nodes, ['0', '1', '2'], needs);
  assert.equal(selected.invalid, false);
  assert.deepEqual(selected.nodes.map(n => n.status), [
    'mcOnline', 'mcPaused', 'mcOffline', 'mcDraining', 'dispatchNoRoot', 'dispatchNoHeif', 'dispatchNoVideo', 'dispatchNoPreset',
  ]);
  assert.equal(loaded.dispatchChoices(nodes, ['0', '6'], needs).invalid, true);
  assert.equal(loaded.dispatchChoices(nodes, ['6'], { ...needs, video: false }).invalid, false);
  assert.equal(loaded.dispatchChoices(nodes, ['5'], { ...needs, heif: false }).invalid, false);
  assert.equal(loaded.dispatchChoices(nodes, ['removed'], needs).invalid, true);
});

test('target selection uses themed controls, explicit automatic mode and removable incompatible choices', () => {
  const nodes = [ready, { ...ready, id: 'other', label: '长名称'.repeat(38), root_allowed: false }];
  for (const lang of languages) {
    const t = translator(lang);
    const render = (ids, busy = false) => loaded.renderTargets(lang, loaded.dispatchChoices(nodes, ids, needs), busy);
    const auto = render([]);
    assert.match(auto, /mc-form-section files-dispatch-targets/);
    assert.match(auto, /settings-check-chip mc-chip/);
    assert.match(auto, /China &lt;NAS&gt; 01/);
    assert.ok(auto.includes(nodes[1].label));
    assert.ok(auto.includes(t('dispatchAuto')) && auto.includes(t('dispatchNoRoot')));
    assert.equal((auto.match(/disabled=""/g) || []).length, 1);
    const manual = render(['node']);
    assert.ok(manual.includes(t('dispatchReset')) && manual.includes(t('dispatchCount', { count: 1 })));
    assert.ok(manual.includes(t('dispatchPinned')));
    assert.match(manual, /files-dispatch-node is-selected/);
    const invalid = render(['node', 'other']);
    assert.match(invalid, /role="alert"/);
    assert.ok(!invalid.includes('disabled=""'));
    assert.equal((render(['node'], true).match(/disabled=""/g) || []).length, 3);
  }
});

test('the target selector enforces the same 32-node bound as the Server', () => {
  const nodes = Array.from({ length: 33 }, (_, i) => ({ ...ready, id: String(i) }));
  const ids = nodes.map(node => node.id);
  const choices = loaded.dispatchChoices(nodes, ids.slice(0, 32), needs);
  assert.equal(choices.full, true);
  assert.equal(choices.invalid, false);
  assert.equal(loaded.dispatchChoices(nodes, ids, needs).invalid, true);
  const html = loaded.renderTargets('zh-CN', choices, false);
  assert.match(html, /最多可选 32 台/);
  assert.equal((html.match(/disabled=""/g) || []).length, 1);
});
