import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const source = await readFile(new URL('../src/i18n.ts', import.meta.url), 'utf8');
const entry = `
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { VideoRegistration } from './src/VideoRegistration';
import { VideoMappings } from './src/VideoMappings';
import { VideoReplacementSummary } from './src/VideoReplacement';
import { translator } from './src/i18n';
export function registration(language, video, ready, videoID) {
  return renderToStaticMarkup(React.createElement(VideoRegistration, {
    root:'test', id:'a'.repeat(64), version:'b'.repeat(64), ready, video, videoID,
    revision:videoID ? 2 : undefined, disabled:false, t:translator(language), onRegistered() {},
  }));
}
export function catalog(language, roots) {
  return renderToStaticMarkup(React.createElement(VideoMappings, { language, roots, t:translator(language) }));
}
export function replacement(language, state, output_path, stale_mapping, source_ready) {
  return renderToStaticMarkup(React.createElement(VideoReplacementSummary, {
    t:translator(language),
    detail:{ mapping_revision:1, source_path:'资料/original.mov', source_ready,
      replacement:state ? { id:'replacement', state, output_path, stale_mapping, created_ms:1 } : null },
  }));
}
export { translator };
`;
const built = await build({ stdin: { contents: entry, resolveDir: fileURLToPath(new URL('..', import.meta.url)), loader: 'tsx' }, bundle:true, write:false, format:'esm', platform:'browser', define:{'process.env.NODE_ENV':'"production"'} });
const { registration, catalog, replacement, translator } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString('base64')}`);

test('video states, recovery reasons and parameters have three-language text', () => {
  const keys = new Set([...source.matchAll(/^  (video_\w+|videos):/gm)].map(match => match[1]));
  for (const language of ['en','zh-CN','zh-HK']) {
    const t = translator(language);
    for (const key of keys) assert.notEqual(t(key),t('storage_failure'),`${language} ${key}`);
    assert.ok(t('video_identifier',{id:'TEST-ID'}).includes('TEST-ID'));
    assert.ok(t('video_mapping_revision',{revision:17}).includes('17'));
  }
});

test('registration requires a settled video and exposes stable IDs without truncation', () => {
  const id = 'e'.repeat(32);
  for (const language of ['en','zh-CN','zh-HK']) {
    const t = translator(language);
    assert.equal(registration(language,false,true), '');
    assert.equal(registration(language,true,false), '');
    assert.ok(registration(language,true,true).includes(t('video_register')));
    const bound = registration(language,true,true,id);
    assert.ok(bound.includes(t('video_relocate')) && bound.includes(id));
  }
});

test('catalog root selection follows available monitored read-and-list roots', () => {
  for (const language of ['en','zh-CN','zh-HK']) {
    const t = translator(language);
    assert.ok(catalog(language,[]).includes(t('video_catalog_disabled')));
    assert.ok(catalog(language,[{id:'blocked',label:'Blocked',monitoring:true,permissions:['read']}]).includes(t('video_catalog_disabled')));
    const rendered = catalog(language,[{id:'ready',label:'NAS Folder',monitoring:true,permissions:['read','list']}]);
    assert.ok(rendered.includes('NAS Folder') && rendered.includes(t('video_catalog_hint')));
  }
});

test('replacement labels distinguish a candidate from a playback switch in all languages', () => {
  for (const language of ['en','zh-CN','zh-HK']) {
    const t = translator(language);
    const empty = replacement(language, null);
    assert.ok(empty.includes(t('video_replacement_no_candidate')));
    assert.ok(empty.includes(t('video_replacement_original_file')));
    assert.ok(!empty.includes(t('video_replacement_pending_file')));
    assert.ok(!empty.includes(t('video_replacement_previous_file')));
    const pending = replacement(language, 'pending_media_check', '资料/long-name.mp4', true);
    assert.ok(pending.includes(t('video_replacement_state_pending_media_check')));
    assert.ok(pending.includes(t('video_replacement_pending_description')));
    assert.ok(pending.includes(t('video_replacement_pending_file')));
    assert.ok(!pending.includes(t('video_replacement_previous_file')));
    assert.ok(pending.includes(t('video_replacement_stale')));
    assert.ok(pending.includes('long-name.mp4'));
    const hidden = replacement(language, 'pending_media_check', undefined, false);
    assert.ok(hidden.includes(t('video_replacement_output_unavailable')));
    const kept = replacement(language, 'kept_current', '仍可核对.mp4', true);
    assert.ok(kept.includes(t('video_replacement_state_kept_current')));
    assert.ok(kept.includes(t('video_replacement_closed_description')));
    assert.ok(kept.includes(t('video_replacement_original_file')) && kept.includes('original.mov'));
    assert.ok(kept.includes(t('video_replacement_previous_file')));
    assert.ok(kept.includes('仍可核对.mp4'));
    assert.ok(!kept.includes(t('video_replacement_state_pending_media_check')));
    const keptWithoutAccess = replacement(language, 'kept_current', undefined, false);
    assert.ok(keptWithoutAccess.includes(t('video_replacement_output_unavailable')));
    assert.ok(!keptWithoutAccess.includes('.mp4'));
  }
});

test('dismissing the window, closing a candidate and confirming the closure have distinct labels', () => {
  for (const language of ['en','zh-CN','zh-HK']) {
    const t = translator(language);
    assert.equal(new Set(['video_replacement_close_window','video_replacement_keep','video_replacement_keep_confirm','video_replacement_reopen'].map(key => t(key))).size, 4);
  }
});

test('a missing original explains recovery and preserves the pending MP4 details', () => {
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    const t = translator(language);
    const missing = replacement(language, 'pending_media_check', '资料/candidate.mp4', true, false);
    assert.ok(missing.includes(t('video_replacement_source_unavailable')));
    assert.ok(missing.includes(t('video_replacement_source_unavailable_hint')));
    assert.ok(missing.includes(t('video_replacement_pending_file')) && missing.includes('candidate.mp4'));
    assert.ok(!missing.includes(t('video_replacement_pending_description')));
    const restored = replacement(language, 'pending_media_check', '资料/candidate.mp4', true, true);
    assert.ok(restored.includes(t('video_replacement_pending_description')));
    assert.ok(!restored.includes(t('video_replacement_source_unavailable_hint')));
  }
});
