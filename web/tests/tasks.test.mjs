import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const media029Fixture = JSON.parse(
  readFileSync(new URL('../../docs/fixtures/media-029.json', import.meta.url), 'utf8'),
);

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { Tasks } from './src/Tasks';",
  "import { MediaTasks, MediaDiscardDialog } from './src/MediaTasks';",
  "export * from './src/tasks/task-model';",
  "export { translator };",
  "export function renderTasks(language, props) {",
  "  return renderToStaticMarkup(React.createElement(Tasks, { ...props, language, t: translator(language) }));",
  "}",
  "export function renderMediaTasks(language, props) {",
  "  return renderToStaticMarkup(React.createElement(MediaTasks, { ...props, language, t: translator(language) }));",
  "}",
  "export function renderDiscardDialog(language, props) {",
  "  return renderToStaticMarkup(React.createElement(MediaDiscardDialog, { ...props, t: translator(language) }));",
  "}",
].join('\n');

const built = await build({
  stdin: { contents: entry, resolveDir: fileURLToPath(new URL('..', import.meta.url)), loader: 'tsx' },
  bundle: true,
  write: false,
  format: 'esm',
  platform: 'browser',
  loader: { '.css': 'empty' },
  define: { 'process.env.NODE_ENV': '"production"' },
});

const loaded = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
const {
  EMPTY_TASK_FILTER,
  buildCsv,
  compressionSavings,
  filterTasks,
  mergeTaskRows,
  paginateItems,
  renderMediaTasks,
  renderTasks,
  sortTasks,
  summarizeTasks,
  translator,
} = loaded;

test('task labels keep the NAS calendar, long ordinals and old internal IDs', () => {
  const { taskLabel } = loaded;
  const cn = translator('zh-CN');
  assert.equal(taskLabel('M1224001-2026', cn), '12月24日 任务1');
  assert.equal(taskLabel('F0102038-2026', cn, true), '1月2日 文件任务38');
  assert.equal(taskLabel('U12241000-2026', translator('zh-HK'), true), '12月24日 上載工作1000');
  assert.equal(taskLabel('I010110000-2027', translator('en'), true), '1/1 Index task 10000');
  assert.equal(taskLabel(undefined, cn), '');
  const [row] = mergeTaskRows([], [{id:'original',task_number:'U1224001-2026',state:'ready'}], []);
  assert.equal(row.task_number,'U1224001-2026');
  assert.match(row.finish,/uploads\/original\/complete/);
});

const languages = ['en', 'zh-CN', 'zh-HK'];

test('all new task center and media review keys are localized in three languages', () => {
  const keys = [
    'tasksCenterTitle',
    'tasksCenterDesc',
    'tasksPollingActive',
    'tasksPollingIdle',
    'tasksLastUpdated',
    'tasksStatAll',
    'tasksStatActive',
    'tasksStatAttention',
    'tasksStatCompleted',
    'tasksStatusGroup_active',
    'tasksStatusGroup_attention',
    'tasksStatusGroup_completed',
    'tasksStatusGroup_cancelled',
    'tasksTabQueue',
    'tasksTabMedia',
    'tasksFilterKind',
    'tasksFilterAllKinds',
    'tasksCat_files',
    'tasksCat_uploads',
    'tasksCat_media',
    'tasksCat_indexing',
    'tasksFilterStatus',
    'tasksFilterScope',
    'tasksScopeAll',
    'tasksScopeMine',
    'tasksSearchPlaceholder',
    'tasksResetFilters',
    'tasksExportCsv',
    'tasksColType',
    'tasksColTarget',
    'tasksColState',
    'tasksColProgress',
    'tasksColUpdated',
    'tasksColActions',
    'tasksPageSummary',
    'tasksPageFilteredNote',
    'tasksPageSize',
    'tasksPrevPage',
    'tasksNextPage',
    'tasksFilteredEmpty',
    'tasksDetailTitle',
    'tasksDetailSource',
    'tasksDetailTarget',
    'tasksDetailProtocol',
    'tasksDetailError',
    'tasksCopyId',
    'tasksCopied',
    'mediaFilterSearch',
    'mediaColSavings',
    'mediaSavedPercent',
    'mediaStatusAll',
    'mediaStatusPending',
    'mediaStatusApproved',
    'mediaStatusRework',
    'mediaStatusFailed',
  ];

  for (const language of languages) {
    const t = translator(language);
    const missingMarker = t('__missing_key__');
    for (const key of keys) {
      assert.notEqual(t(key), missingMarker, `Missing ${key} for ${language}`);
    }
  }
});

test('mergeTaskRows, summarizeTasks, filterTasks, sortTasks and paginateItems behave consistently', () => {
  const day1 = new Date('2026-12-08T10:00:00').getTime();
  const day2 = new Date('2026-12-09T11:30:00').getTime();

  const merged = mergeTaskRows(
    [
      {
        id: 'job-1',
        kind: 'copy',
        state: 'running',
        updated_ms: day2,
        confirmed_items: 12,
        confirmed_bytes: 2048,
        request: { root_id: 'media', source_path: 'Videos/2026' },
      },
      {
        id: 'job-2',
        kind: 'delete',
        state: 'failed',
        error_code: 'permission_denied',
        updated_ms: day1,
        confirmed_items: 0,
        confirmed_bytes: 0,
        request: { root_id: 'docs', source_path: 'Locked/file.txt' },
      },
    ],
    [
      {
        id: 'up-1',
        root_id: 'media',
        path: 'Raw/clip.mov',
        expected_size: 4096,
        state: 'ready',
        updated_ms: day2 - 1000,
      },
    ],
    [
      {
        id: 'act-1',
        kind: 'gallery_scan',
        state: 'completed',
        label: 'Photos',
        scanned_entries: 120,
        updated_ms: day1 - 2000,
        other_account: true,
      },
    ],
  );

  assert.equal(merged.length, 4);
  assert.equal(merged[0].cancel, 'jobs/job-1/cancel');
  assert.equal(merged[1].finish, 'uploads/up-1/complete');

  assert.deepEqual(summarizeTasks(merged), {
    total: 4,
    active: 2,
    attention: 1,
    completed: 1,
    cancelled: 0,
  });

  const resolver = row => [row.kind, row.path ?? '', row.label ?? '', row.error_code ?? ''].join(' ');

  assert.equal(
    filterTasks(merged, { ...EMPTY_TASK_FILTER, kindFilter: 'cat:files' }, resolver).length,
    2,
  );
  assert.equal(
    filterTasks(merged, { ...EMPTY_TASK_FILTER, statusGroup: 'attention' }, resolver).length,
    1,
  );
  assert.equal(
    filterTasks(merged, { ...EMPTY_TASK_FILTER, mineOnly: true }, resolver).length,
    3,
  );
  assert.equal(
    filterTasks(merged, { ...EMPTY_TASK_FILTER, q: 'clip.mov' }, resolver).length,
    1,
  );
  assert.equal(
    filterTasks(merged, { ...EMPTY_TASK_FILTER, from: '2026-12-09', through: '2026-12-09' }, resolver).length,
    2,
  );

  const bySizeDesc = sortTasks(merged, 'size', 'desc');
  assert.equal(bySizeDesc[0].id, 'up-1');

  const page2 = paginateItems(merged, 2, 2);
  assert.equal(page2.items.length, 2);
  assert.equal(page2.start, 3);
  assert.equal(page2.end, 4);
  assert.equal(page2.totalPages, 2);
});

test('buildCsv adds UTF-8 BOM and neutralizes spreadsheet formula prefixes', () => {
  const csv = buildCsv(['Col1', 'Col2'], [
    ['=SUM(A1:A2)', '+cmd'],
    ['@macro', '-100'],
    ['normal "quoted"', 42],
  ]);

  assert.ok(csv.startsWith('\uFEFF'));
  assert.ok(csv.includes('"\'=SUM(A1:A2)","\'+cmd"'));
  assert.ok(csv.includes('"\'@macro","\'-100"'));
  assert.ok(csv.includes('"normal ""quoted""","42"'));
});

test('compressionSavings computes percentage accurately', () => {
  assert.equal(compressionSavings(1000, 340), 66);
  assert.equal(compressionSavings(1000, undefined), null);
  assert.equal(compressionSavings(0, 100), null);
});

test('Tasks and MediaTasks render localized markup in all three languages', () => {
  const sampleRoots = [
    {
      id: 'media',
      label: 'Media Root',
      read_only: false,
      permissions: ['read', 'list', 'write'],
      capabilities: ['media.verification.manage'],
    },
  ];

  for (const language of languages) {
    const t = translator(language);
    const tasksHtml = renderTasks(language, { roots: sampleRoots });
    assert.ok(
      tasksHtml.includes(t('tasksStatAll')) &&
        tasksHtml.includes(t('tasksTabQueue')) &&
        tasksHtml.includes(t('tasksTabMedia')) &&
        tasksHtml.includes(t('tasksExportCsv')),
    );

    const mediaHtml = renderMediaTasks(language, { roots: sampleRoots, embedded: true });
    assert.ok(
      mediaHtml.includes(t('mediaStatusAll')) &&
        mediaHtml.includes(t('tasksExportCsv')),
    );
  }
});

test('only retry uncommitted output placements', () => {
  const { placementAction } = loaded;
  assert.equal(placementAction(), 'save');
  for (const state of ['stopped', 'failed']) {
    assert.equal(placementAction({ state, result: { phase: 'copying' } }), 'retry');
    assert.equal(placementAction({ state, confirmed_bytes: 1 }), 'verify');
    assert.equal(placementAction({ state, result: { target_path: 'output.mp4' } }), 'verify');
    assert.equal(placementAction({ state, result: { phase: 'publish_pending' } }), 'verify');
  }
  for (const state of ['needs_verification', 'partial']) assert.equal(placementAction({ state }), 'verify');
  for (const state of ['queued', 'running', 'stopping', 'succeeded']) assert.equal(placementAction({ state }), 'none');
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    for (const key of ['mediaPlaceRetry', 'mediaPlaceVerify', 'heifRecorded', 'heifFailed']) {
      assert.notEqual(loaded.translator(language)(key), key);
    }
  }
});

test('0.2.9 discardEligibility strictly gates deletion by backend discard payload', () => {
  const { discardEligibility } = loaded;
  const { manual_review } = media029Fixture;

  // Missing discard hides the action completely
  assert.deepEqual(discardEligibility(undefined), { visible: false, canDiscard: false, placed: false });

  // Ready with proof allows confirmation
  assert.deepEqual(discardEligibility(manual_review.discard), {
    visible: true,
    canDiscard: true,
    reason: 'ready',
    placed: false,
  });

  // Ready without proof cannot confirm
  assert.deepEqual(
    discardEligibility({ attempt: 'a1', placed: true, reason: 'ready' }),
    { visible: true, canDiscard: false, reason: 'ready', placed: true },
  );

  // All blocking reasons remain visible but cannot confirm
  for (const reason of ['reading', 'placing', 'published', 'check']) {
    assert.deepEqual(
      discardEligibility({ attempt: 'a1', placed: true, reason, proof: 'p1' }),
      { visible: true, canDiscard: false, reason, placed: true },
    );
  }
});

test('0.2.9 MediaDiscardDialog renders unplaced warning, placed scope, blocked reasons and three languages', () => {
  const { manual_review } = media029Fixture;
  const keys = [
    'mediaDiscardAction',
    'mediaDiscardTitle',
    'mediaDiscardFile',
    'mediaDiscardRelease',
    'mediaDiscardScopeHint',
    'mediaDiscardUnplacedWarn',
    'mediaDiscardConfirm',
    'mediaDiscardSuccess',
    'mediaDiscardPlayerStopped',
    'mediaDiscardReason_ready',
    'mediaDiscardReason_reading',
    'mediaDiscardReason_placing',
    'mediaDiscardReason_published',
    'mediaDiscardReason_check',
    'mediaDiscardErr_notReady',
    'mediaDiscardErr_active',
    'mediaDiscardErr_stale',
  ];

  for (const language of languages) {
    const t = translator(language);
    const missing = t('__missing_discard_029__');
    for (const key of keys) {
      assert.notEqual(t(key), missing, `${language} missing ${key}`);
    }

    // Unplaced manual output shows re-compression warning and enabled confirm
    const unplacedHtml = loaded.renderDiscardDialog(language, {
      task: manual_review,
      loading: false,
      saving: false,
      error: '',
      onCancel() {},
      onConfirm() {},
    });
    assert.ok(unplacedHtml.includes('样本.mov'), `${language} filename`);
    assert.ok(unplacedHtml.includes('100 MiB'), `${language} release size`);
    assert.ok(unplacedHtml.includes(t('mediaDiscardUnplacedWarn')), `${language} unplaced warning`);
    assert.ok(unplacedHtml.includes(t('mediaDiscardScopeHint')), `${language} scope hint`);
    assert.ok(!unplacedHtml.includes('disabled=""'), `${language} ready confirm must be enabled`);

    // Placed but currently reading shows blocking reason and disables confirm
    const blockedHtml = loaded.renderDiscardDialog(language, {
      task: {
        ...manual_review,
        discard: { attempt: 'a1', placed: true, reason: 'reading' },
      },
      loading: false,
      saving: false,
      error: '',
      onCancel() {},
      onConfirm() {},
    });
    assert.ok(!blockedHtml.includes(t('mediaDiscardUnplacedWarn')), `${language} placed hides unplaced warning`);
    assert.ok(blockedHtml.includes(t('mediaDiscardReason_reading')), `${language} reading reason`);
    assert.match(blockedHtml, /class="danger" disabled=""/, `${language} blocked confirm must be disabled`);
  }
});
