import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const rootDir = fileURLToPath(new URL('..', import.meta.url));
const i18nSource = await readFile(new URL('../src/i18n.ts', import.meta.url), 'utf8');

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { Monitoring } from './src/Monitoring';",
  "import { MonitorChanges } from './src/MonitorChanges';",
  "import { VideoMappings } from './src/VideoMappings';",
  "import { HeaderInspection, InspectionBadge } from './src/HeaderInspection';",
  "import { VideoRegistration } from './src/VideoRegistration';",
  "export { translator };",
  "export function renderMonitoring(language, roots) {",
  "  return renderToStaticMarkup(React.createElement(Monitoring, { roots, language, t: translator(language) }));",
  "}",
  "export function renderChanges(language, props) {",
  "  return renderToStaticMarkup(React.createElement(MonitorChanges, { ...props, language, t: translator(language) }));",
  "}",
  "export function renderVideos(language, roots, embedded = false) {",
  "  return renderToStaticMarkup(React.createElement(VideoMappings, { roots, embedded, language, t: translator(language) }));",
  "}",
  "export function renderInspection(language, props) {",
  "  return renderToStaticMarkup(React.createElement(HeaderInspection, { ...props, language, t: translator(language) }));",
  "}",
  "export function renderInspectionBadge(language, inspection) {",
  "  return renderToStaticMarkup(React.createElement(InspectionBadge, { inspection, language, t: translator(language) }));",
  "}",
  "export function renderRegistration(language, props) {",
  "  return renderToStaticMarkup(React.createElement(VideoRegistration, { ...props, t: translator(language), onRegistered() {} }));",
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
  translator,
  renderMonitoring,
  renderChanges,
  renderVideos,
  renderInspection,
  renderInspectionBadge,
  renderRegistration,
} = loaded;

const languages = ['en', 'zh-CN', 'zh-HK'];

test('all new and existing monitoring/video keys are localized in three languages', () => {
  const newKeys = [
    'monitor_hero_title',
    'monitor_kpi_state',
    'monitor_kpi_watches',
    'monitor_kpi_pending',
    'monitor_kpi_queue',
    'monitor_metrics_toggle',
    'monitor_metrics_ok',
    'monitor_metrics_alerts',
    'monitor_col_actions',
    'monitor_col_change_type',
    'monitor_footer_loaded',
    'monitor_footer_more',
    'monitor_footer_end',
    'recordReset',
    'video_action_verify',
    'video_action_publish',
    'video_action_replace',
    'monitor_action_inspect',
    'monitor_action_register',
    'monitor_action_relocate',
  ];
  const allKeys = new Set([...i18nSource.matchAll(/^  (monitor_\w+|video_\w+|monitoring|videos|record\w+):/gm)].map(m => m[1]));
  for (const key of newKeys) allKeys.add(key);

  for (const language of languages) {
    const t = translator(language);
    for (const key of allKeys) {
      assert.notEqual(t(key, { count: 5, days: 7, id: 'VID-1', revision: 2, size: '1 KiB', time: 'T', date: 'D' }), t('storage_failure'), `${language} missing ${key}`);
    }
    assert.ok(t('monitor_metrics_alerts', { count: 3 }).includes('3'));
    assert.ok(t('monitor_footer_loaded', { count: 12 }).includes('12'));
  }
});

test('Monitoring renders hero, 4 KPI cards, tabs and embedded filter toolbar', () => {
  const roots = [
    { id: 'media', label: '家庭影音库', monitoring: true, permissions: ['read', 'list'] },
    { id: 'docs', label: '团队资料库', monitoring: true, permissions: ['read'] },
  ];
  for (const language of languages) {
    const t = translator(language);
    assert.ok(renderMonitoring(language, []).includes(t('monitor_disabled')));
    const html = renderMonitoring(language, roots);
    assert.ok(html.includes('monitor-hero'));
    assert.ok(html.includes(t('monitor_hero_title')));
    assert.ok(html.includes('monitor-kpi-grid'));
    assert.ok(html.includes(t('monitor_kpi_state')));
    assert.ok(html.includes(t('monitor_kpi_watches')));
    assert.ok(html.includes(t('monitor_kpi_pending')));
    assert.ok(html.includes(t('monitor_kpi_queue').replace('&', '&amp;')));
    assert.ok(html.includes(t('monitor_latest')));
    assert.ok(html.includes(t('monitor_changes')));
    assert.ok(html.includes(t('videos')));
    assert.ok(html.includes('monitor-filters'));
    assert.ok(html.includes(t('recordReset')));
  }
});

test('MonitorChanges exposes aligned columns and corrected backend change states', () => {
  for (const language of languages) {
    const t = translator(language);
    const html = renderChanges(language, { root: 'media', revision: 0 });
    assert.ok(html.includes('monitor-history'));
    assert.ok(html.includes(t('monitor_change_removed')));
    assert.ok(html.includes(t('monitor_change_path_changed')));
    assert.ok(!html.includes('value="deleted"'));
    assert.ok(!html.includes('value="location_changed"'));
  }
});

test('VideoMappings preserves standalone root selector and embeds card layout cleanly', () => {
  for (const language of languages) {
    const t = translator(language);
    assert.ok(renderVideos(language, []).includes(t('video_catalog_disabled')));
    const html = renderVideos(language, [{ id: 'media', label: 'NAS Video', monitoring: true, permissions: ['read', 'list'] }], false);
    assert.ok(html.includes('NAS Video'));
    assert.ok(html.includes('monitor-standalone-toolbar'));
    assert.ok(html.includes(t('video_catalog_hint')));
    const embeddedHtml = renderVideos(language, [{ id: 'media', label: 'NAS Video', monitoring: true, permissions: ['read', 'list'] }], true);
    assert.ok(!embeddedHtml.includes('monitor-standalone-toolbar'));
    assert.ok(embeddedHtml.includes('monitor-card'));
  }
});

test('HeaderInspection and VideoRegistration support both legacy mode and fixed slotOnly mode', () => {
  for (const language of languages) {
    const t = translator(language);
    assert.equal(renderInspection(language, {
      root: 'media', id: 'c1', version: 'v1', state: 'writing', ready: false, disabled: false, slotOnly: false,
    }), '');
    const slotWriting = renderInspection(language, {
      root: 'media', id: 'c1', version: 'v1', state: 'writing', ready: false, disabled: false, slotOnly: true,
    });
    assert.ok(slotWriting.includes('disabled'));
    assert.ok(slotWriting.includes(t('monitor_action_inspect')));

    const badge = renderInspectionBadge(language, {
      status: 'header_recognized', media_type: 'video/mp4', width: 1920, height: 1080,
      bytes_read: 65536, checked_ms: 1794880800000, revision: 1,
    });
    assert.ok(badge.includes('MP4') && badge.includes('1920 × 1080'));

    assert.equal(renderRegistration(language, {
      root: 'media', id: 'c1', version: 'v1', ready: false, video: false, disabled: false, slotOnly: false,
    }), '');
    const slotReg = renderRegistration(language, {
      root: 'media', id: 'c1', version: 'v1', ready: false, video: false, disabled: false, slotOnly: true,
    });
    assert.ok(slotReg.includes('disabled'));
    assert.ok(slotReg.includes(t('monitor_action_register')));
  }
});
