import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const rootDir = fileURLToPath(new URL('..', import.meta.url));
const media029Fixture = JSON.parse(
  readFileSync(new URL('../../docs/fixtures/media-029.json', import.meta.url), 'utf8'),
);

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { NodePanel, TaskList } from './src/MediaCenter';",
  "import { MediaStorageView, HistoryPreviewMetrics, HistoryRun, formatSaveModeLabel } from './src/MediaStorage';",
  "export * from './src/media-center-model';",
  "export { translator, formatSaveModeLabel };",
  "export function renderNodePanel(language, props) {",
  "  return renderToStaticMarkup(React.createElement(NodePanel, { ...props, t: translator(language) }));",
  "}",
  "export function renderTaskList(language, props) {",
  "  return renderToStaticMarkup(React.createElement(TaskList, { ...props, t: translator(language) }));",
  "}",
  "export function renderStorageView(language, props) {",
  "  return renderToStaticMarkup(React.createElement(MediaStorageView, { ...props, t: translator(language) }));",
  "}",
  "export function renderHistoryPreview(language, data) {",
  "  return renderToStaticMarkup(React.createElement(HistoryPreviewMetrics, { data, t: translator(language) }));",
  "}",
  "export function renderHistoryRun(language, props) {",
  "  return renderToStaticMarkup(React.createElement(HistoryRun, { ...props, t: translator(language) }));",
  "}",
].join('\n');

const built = await build({
  stdin: { contents: entry, resolveDir: rootDir, loader: 'tsx' },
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
  formatDuration,
  formatExecutionBackend,
  formatSavings,
  isLegacyThreadedPreset,
  isTaskOutputReviewable,
  nodeHardwareSummary,
  nodeState,
  PRESET_TEMPLATES,
  presetRuleUsageCount,
  presetSupportStats,
  renderHistoryPreview,
  renderHistoryRun,
  renderNodePanel,
  renderStorageView,
  renderTaskList,
  translator,
  waitingDetail,
  waitingReason,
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
  assert.equal(formatExecutionBackend('videotoolbox'), 'GPU · Apple VideoToolbox');
  assert.deepEqual(nodeHardwareSummary({ snapshot: { report: { hardware_backends: ['videotoolbox'] } } }), ['CPU', 'Apple VideoToolbox']);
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

test('0.2.9 media center fixture verifies draining node, waitingReason, discarded/reclaimed outputs and effective rules', () => {
  const { center, history_preview } = media029Fixture;
  const activeNode = center.nodes[0];
  const drainingNode = { ...activeNode, draining: true, active_tasks: 1 };

  assert.equal(nodeState(drainingNode), 'mcDraining');
  assert.equal(
    waitingReason(
      { root: 'training', kind: 'encoding' },
      { ...center, nodes: [drainingNode] },
    ),
    'mcNoNode',
  );
  assert.equal(isTaskOutputReviewable({ reviewable: true, output: 'verified' }), true);
  assert.equal(isTaskOutputReviewable({ reviewable: true, output: 'discarded' }), false);
  assert.equal(isTaskOutputReviewable({ reviewable: true, output: 'reclaimed' }), false);
  assert.equal(isTaskOutputReviewable(center.tasks[0]), false);

  for (const language of languages) {
    const t = translator(language);

    // Normal node shows edit/rotate/remove
    const normalHtml = renderNodePanel(language, {
      n: activeNode,
      edit() {},
      rotate() {},
      remove() {},
    });
    assert.ok(normalHtml.includes(t('mcNodeAccess')), `${language} normal edit`);
    assert.ok(normalHtml.includes(t('mcRotate')), `${language} normal rotate`);
    assert.ok(normalHtml.includes(t('mcRemoveNode')), `${language} normal remove`);

    // Draining node hides edit/rotate and only keeps status + remove
    const drainingHtml = renderNodePanel(language, {
      n: drainingNode,
      edit() {},
      rotate() {},
      remove() {},
    });
    assert.ok(!drainingHtml.includes(t('mcNodeAccess')), `${language} draining hides edit`);
    assert.ok(!drainingHtml.includes(t('mcRotate')), `${language} draining hides rotate`);
    assert.ok(drainingHtml.includes(t('mcDrainingCount', { n: 1 })), `${language} draining badge`);
    assert.ok(drainingHtml.includes(t('mcRemoveNode')), `${language} draining keeps remove`);

    // History task list shows discarded/reclaimed state and hides review button
    const historyHtml = renderTaskList(language, {
      d: {
        ...center,
        tasks: [
          ...center.tasks,
          { id: 'aaaa', root: 'training', output: 'reclaimed', state: 'reported', kind: 'encoding', reviewable: true, updated_ms: 1700000000000 },
        ],
      },
      history: true,
      confirm() {},
      rootName: () => 'Training',
      inspect() {},
      openReview() {},
      save: async () => {},
      busy: false,
    });
    assert.ok(historyHtml.includes(t('mcOutputDiscarded')), `${language} discarded label`);
    assert.ok(historyHtml.includes(t('mcOutputReclaimed')), `${language} reclaimed label`);
    assert.ok(!historyHtml.includes(t('mediaReview_open')), `${language} no review button for discarded/reclaimed`);

    // History preview shows subset breakdown without double counting
    const previewHtml = renderHistoryPreview(language, history_preview);
    assert.ok(previewHtml.includes(t('mfExcluded')), `${language} excluded total`);
    assert.ok(
      previewHtml.includes(t('mhExcludedBreakdown', { output: 2, term: 1 })),
      `${language} excluded subset breakdown`,
    );

    // Effective rules display save_mode + save_directory + exclude_terms and omitted max_bytes as unlimited
    const runHtml = renderHistoryRun(language, {
      d: {
        ...center,
        rules: {
          training: {
            directory: '课程',
            min_bytes: 104857600,
            max_bytes: 0,
            skip_bitrate_bps: 2000000,
            dispatch: 'manual',
            profile: { name: 'course-avc', revision: 'abcdef123456' },
          },
        },
      },
      rootName: () => 'Training',
    });
    assert.ok(runHtml.includes(t('mfNoLimit')), `${language} omitted max_bytes renders unlimited`);
    assert.ok(runHtml.includes(t('mpSaveMode_directory')), `${language} effective save_mode`);
    assert.ok(runHtml.includes('成品'), `${language} effective save_directory`);
    assert.ok(runHtml.includes('样片,草稿'), `${language} effective exclude_terms`);

    // Storage view shows auto_reclaim flag
    const storageHtml = renderStorageView(language, {
      snapshot: {
        usage: { count: 1, reserved: 104857600, written: 104857600, receiving: 0, verified: 104857600 },
        available: 10737418240,
        capacity: 10842275840,
        reserve: 1073741824,
        retain_hours: 24,
        max_upload: 5368709120,
        auto_reclaim: true,
        items: [],
      },
      page: 0,
      error: '',
      saving: false,
      onRefresh() {},
      onPage() {},
      onChoose() {},
    });
    assert.ok(storageHtml.includes(t('mfAutoReclaimStatus')), `${language} auto reclaim status`);
    assert.ok(storageHtml.includes(t('mpOn')), `${language} auto reclaim enabled label`);
  }
});

test('all 0.2.9 media center keys are localized in three languages', () => {
  const keys = [
    'mcDraining',
    'mcDrainingCount',
    'mcDrainingHint',
    'mcRemoveNode',
    'mcRemoveNodeTitle',
    'mcActiveTasks',
    'mcRemoveBusyWarn',
    'mcRemoveNodeHint',
    'mcRemoveConfirm',
    'mcRemoveStopAndDrain',
    'mcNodeDrainingNotice',
    'mcNodeRemoved',
    'mcRemoveConflict',
    'mcOutputReclaimed',
    'mcOutputDiscarded',
    'mfAutoReclaimStatus',
    'mpExcludeTermsShort',
    'mhExcludedBreakdown',
  ];
  for (const language of languages) {
    const t = translator(language);
    const missing = t('__missing_mc_029__');
    for (const key of keys) {
      assert.notEqual(t(key), missing, `${language} missing ${key}`);
    }
  }
});

test('media center UX helpers: waitingDetail, duration, savings, hardware summary, preset stats and templates', () => {
  assert.equal(formatDuration(42000), '42 s');
  assert.equal(formatDuration(166000), '2m 46s');
  assert.equal(formatDuration(3900000), '1h 05m');
  assert.equal(formatDuration(0), null);

  assert.deepEqual(formatSavings(200_000_000, 120_000_000), { savedBytes: 80_000_000, percent: 40 });
  assert.equal(formatSavings(100, 100), null);
  assert.equal(formatSavings(100, 120), null);

  const baseNode = (overrides = {}) => ({
    principal: 'node-1',
    rotatable: true,
    allowed_roots: ['teaching'],
    online: true,
    available: true,
    policy: { label: 'Mac', state: 'ready', mode: 'managed', roots: ['teaching'], allow: ['encoding'], gpu: false },
    snapshot: {
      received_ms: 1700000000000,
      report: {
        name: 'Mac',
        version: '0.2.7',
        build: '2',
        system: { sampledAt: 1700000000000, cpu: 25, ram: 16e9, available: 8e9, adapters: [] },
        running: [],
        slots: 1,
        free_slots: 1,
        quota_bytes: 64e9,
        intake: 'auto',
        nvenc: false,
        profiles: [{ name: 'course-avc', revision: 'aaa111' }],
        hardware_backends: [],
      },
    },
    ...overrides,
  });

  // No root authorized
  assert.deepEqual(
    waitingDetail({ root: 'other', kind: 'encoding' }, { nodes: [baseNode()] }, 'Other', 'Encode'),
    { key: 'mcNoNodeRoot', params: { root: 'Other' } },
  );
  // Root ok, kind missing
  assert.deepEqual(
    waitingDetail({ root: 'teaching', kind: 'verification' }, { nodes: [baseNode()] }, 'Teaching', 'Verify'),
    { key: 'mcNoNodeKind', params: { kind: 'Verify' } },
  );
  // Offline
  assert.deepEqual(
    waitingDetail({ root: 'teaching', kind: 'encoding' }, { nodes: [baseNode({ online: false })] }, 'Teaching', 'Encode'),
    { key: 'mcNoNodeOffline', params: { n: 1 } },
  );
  // Paused
  assert.deepEqual(
    waitingDetail(
      { root: 'teaching', kind: 'encoding' },
      { nodes: [baseNode({ policy: { ...baseNode().policy, state: 'paused' } })] },
      'Teaching',
      'Encode',
    ),
    { key: 'mcNoNodePaused', params: { n: 1 } },
  );
  // Preset mismatch
  assert.deepEqual(
    waitingDetail(
      { root: 'teaching', kind: 'encoding', profile: { name: 'archive-hevc', revision: 'bbb222' } },
      { nodes: [baseNode()] },
      'Teaching',
      'Encode',
    ),
    { key: 'mcNoProfileNamed', params: { preset: 'archive-hevc' } },
  );

  // Hardware summary & preset stats
  const winNode = baseNode({
    principal: 'node-win',
    snapshot: {
      received_ms: 1700000000000,
      report: {
        ...baseNode().snapshot.report,
        nvenc: true,
        hardware_backends: ['nvenc', 'qsv'],
        profiles: [],
        rejected: [{ name: 'course-avc', revision: 'aaa111' }],
      },
    },
  });
  assert.deepEqual(nodeHardwareSummary(baseNode()), ['CPU']);
  assert.deepEqual(nodeHardwareSummary(winNode), ['CPU', 'NVENC', 'QSV']);
  assert.deepEqual(
    presetSupportStats({ name: 'course-avc', revision: 'aaa111' }, [baseNode(), winNode]),
    { online: 2, supported: 1, rejected: 1 },
  );
  assert.equal(isLegacyThreadedPreset({ name: 'old', revision: '1', settings: { encoder: 'libx264', preset: 'fast', threads: 18, crf: 27, max_short_edge: 1080, max_fps: 30, keyframe_interval_seconds: 2 } }), true);
  assert.equal(isLegacyThreadedPreset({ name: 'new', revision: '2', settings: { encoder: 'libx264', preset: 'fast', crf: 27, max_short_edge: 1080, max_fps: 30, keyframe_interval_seconds: 2 } }), false);
  assert.equal(PRESET_TEMPLATES.length, 3);
  assert.equal(
    presetRuleUsageCount(
      { name: 'course-avc', revision: 'aaa111' },
      { rules: { teaching: { profile: { name: 'course-avc', revision: 'aaa111' } } } },
    ),
    1,
  );
});

test('CPU-only node hides empty GPU rings and busy node shows inline running progress; history shows file, savings and status pills', () => {
  const cpuNode = {
    principal: 'node-mac',
    rotatable: true,
    allowed_roots: ['teaching'],
    online: true,
    available: false,
    policy: { label: 'Mac mini', state: 'ready', mode: 'managed', roots: ['teaching'], allow: ['encoding'], gpu: false },
    snapshot: {
      received_ms: 1700000000000,
      report: {
        os: 'darwin',
        arch: 'arm64',
        name: 'Mac mini',
        version: '0.2.7',
        build: '2',
        system: { sampledAt: 1700000000000, cpu: 55, ram: 16e9, available: 6e9, adapters: [] },
        running: [{ task_id: 'task-run-001', phase: 'encode', done: 62, total: 100 }],
        slots: 1,
        free_slots: 0,
        quota_bytes: 64e9,
        intake: 'auto',
        nvenc: false,
        profiles: [{ name: 'course-avc', revision: 'aaa111' }],
      },
    },
  };
  const activeTask = {
    id: 'task-run-001',
    root: 'teaching',
    video_id: 'v1',
    file_name: '物理公开课.mp4',
    source_bytes: 202104917,
    output_bytes: 124369999,
    duration_ms: 166000,
    execution_backend: 'cpu',
    kind: 'encoding',
    worker: 'node-mac',
    state: 'reported',
    priority: 0,
    updated_ms: 1700000000000,
    created_ms: 1699999800000,
    output: 'verified',
    outcome: 'decoded',
    reviewable: true,
  };
  const t = translator('zh-CN');
  const nodeHtml = renderNodePanel('zh-CN', {
    n: cpuNode,
    tasks: [activeTask],
    edit() {},
    rotate() {},
    toggleState() {},
    inspectTask() {},
  });
  assert.ok(!nodeHtml.includes('>GPU<'), 'CPU-only node must not render empty GPU ring');
  assert.ok(!nodeHtml.includes(t('mcVram')), 'CPU-only node must not render empty VRAM ring');
  assert.ok(nodeHtml.includes('物理公开课.mp4'), 'busy node shows inline running filename');
  assert.ok(nodeHtml.includes(t('mcPauseIntake')), 'ready managed node shows quick pause button');
  assert.ok(nodeHtml.includes('0.2.7 (2)'), 'node header shows version/build pill');

  const historyHtml = renderTaskList('zh-CN', {
    d: { nodes: [cpuNode], tasks: [activeTask], presets: [], roots: ['teaching'] },
    history: true,
    confirm() {},
    rootName: () => '教学部',
    inspect() {},
    openReview() {},
    save: async () => {},
    busy: false,
  });
  assert.ok(historyHtml.includes('物理公开课.mp4'), 'history shows file_name');
  assert.ok(historyHtml.includes('2m 46s'), 'history shows duration');
  assert.ok(historyHtml.includes('省 38.5%'), 'history shows savings percent');
  assert.ok(historyHtml.includes(t('mcFilterReview')), 'history shows quick status pill');
  assert.ok(historyHtml.includes(t('mcSearchPlaceholder')), 'history shows search input');
});
