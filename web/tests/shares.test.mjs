import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const rootDir = fileURLToPath(new URL('..', import.meta.url));

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { Shares } from './src/Shares';",
  "export * from './src/shares/share-model';",
  "export { translator };",
  "export function renderShares(language, roots) {",
  "  return renderToStaticMarkup(React.createElement(Shares, { roots, language, t: translator(language) }));",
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
  EMPTY_SHARE_LOCAL_FILTER,
  buildSharesCsv,
  filterShares,
  isExpiringSoon,
  isProtectedShare,
  renderShares,
  summarizeShares,
  translator,
} = loaded;

const languages = ['en', 'zh-CN', 'zh-HK'];

test('all new share management and statistics keys are localized in three languages', () => {
  const keys = [
    'shares_hero_title',
    'shares_hero_desc',
    'shares_kpi_total',
    'shares_kpi_active',
    'shares_kpi_protected',
    'shares_kpi_attention',
    'shares_filter_search',
    'shares_search_placeholder',
    'shares_filter_access',
    'shares_all_access',
    'shares_filter_location',
    'shares_all_locations',
    'shares_reset_filters',
    'shares_export_csv',
    'shares_col_target',
    'shares_col_status',
    'shares_col_rules',
    'shares_col_created',
    'shares_col_expires',
    'shares_col_actions',
    'shares_expiring_soon',
    'shares_mode_short_anonymous',
    'shares_mode_short_registered',
    'shares_mode_short_account',
    'shares_action_copy',
    'shares_action_open',
    'shares_action_stats',
    'shares_action_access',
    'shares_action_revoke',
    'shares_page_indicator',
    'shares_footer_summary',
    'shares_filtered_empty',
    'shares_stats_total_plays',
    'shares_stats_total_minutes',
    'shares_stats_viewer_count',
  ];
  for (const language of languages) {
    const t = translator(language);
    for (const key of keys) {
      assert.notEqual(t(key, { page: 1, shown: 2, total: 5 }), t('storage_failure'), `${language} missing ${key}`);
    }
    assert.ok(t('shares_page_indicator', { page: 3 }).includes('3'));
    assert.ok(t('shares_footer_summary', { shown: 4, total: 6 }).includes('4'));
  }
});

test('share-model summarizeShares, filterShares and buildSharesCsv behave accurately', () => {
  const now = 1_796_800_000_000;
  const day = 86_400_000;
  const items = [
    {
      id: 's1', kind: 'video', status: 'active', root_id: 'media', name: '发布会.mp4',
      path: 'Recordings/发布会.mp4', url: 'https://nas/s/1', created_ms: now - day,
      expires_ms: now + 10 * day, access_mode: 'anonymous', passcode_required: false,
    },
    {
      id: 's2', kind: 'folder', status: 'active', root_id: 'docs', name: '项目归档',
      path: 'Projects/2026', url: 'https://nas/s/2', created_ms: now - day,
      expires_ms: now + 2 * day, access_mode: 'registered', passcode_required: true,
    },
    {
      id: 's3', kind: 'office', status: 'expired', root_id: 'docs', name: '=合同.docx',
      path: 'Contracts/合同.docx', created_ms: now - 10 * day, expires_ms: now - day,
      access_mode: 'account', passcode_required: false,
    },
  ];
  assert.equal(isExpiringSoon(items[0], now), false);
  assert.equal(isExpiringSoon(items[1], now), true);
  assert.equal(isProtectedShare(items[0]), false);
  assert.equal(isProtectedShare(items[1]), true);
  assert.equal(isProtectedShare(items[2]), true);

  const summary = summarizeShares(items, now);
  assert.deepEqual(summary, { total: 3, active: 2, protectedCount: 2, attentionCount: 2 });

  const labels = new Map([['media', '家庭影音库'], ['docs', '团队资料库']]);
  assert.equal(filterShares(items, EMPTY_SHARE_LOCAL_FILTER, labels).length, 3);
  assert.deepEqual(filterShares(items, { q: '发布会', access: '', rootId: '' }, labels).map(i => i.id), ['s1']);
  assert.deepEqual(filterShares(items, { q: '', access: 'registered', rootId: '' }, labels).map(i => i.id), ['s2']);
  assert.deepEqual(filterShares(items, { q: '', access: '', rootId: 'docs' }, labels).map(i => i.id), ['s2', 's3']);

  const csv = buildSharesCsv(['Name', 'Status'], [['=合同.docx', '已过期']]);
  assert.ok(csv.startsWith('\uFEFF'));
  assert.ok(csv.includes('"\'=合同.docx"'));
});

test('Shares renders hero, KPI grid, status tabs and location selector when multiple roots exist', () => {
  const roots = [
    { id: 'media', label: '家庭影音库', permissions: ['read'] },
    { id: 'docs', label: '团队资料库', permissions: ['read'] },
  ];
  for (const language of languages) {
    const t = translator(language);
    const html = renderShares(language, roots);
    assert.ok(html.includes('shares-hero'));
    assert.ok(html.includes(t('shares_hero_title')));
    assert.ok(html.includes('shares-kpi-grid'));
    assert.ok(html.includes('shares-tabs'));
    assert.ok(html.includes(t('shares_status_active')));
    assert.ok(html.includes(t('shares_status_expired')));
    assert.ok(html.includes(t('shares_status_revoked')));
    assert.ok(html.includes(t('shares_filter_location')));
    assert.ok(html.includes(t('shares_export_csv')));
  }
});
