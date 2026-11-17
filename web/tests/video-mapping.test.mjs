import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { build } from 'esbuild';

const source = await readFile(new URL('../src/i18n.ts', import.meta.url), 'utf8');
const entry = `
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { VideoRegistration } from './src/VideoRegistration';
import { VideoMappings } from './src/VideoMappings';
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
export { translator };
`;
const built = await build({ stdin: { contents: entry, resolveDir: new URL('..', import.meta.url).pathname, loader: 'tsx' }, bundle:true, write:false, format:'esm', platform:'browser', define:{'process.env.NODE_ENV':'"production"'} });
const { registration, catalog, translator } = await import(`data:text/javascript;base64,${Buffer.from(built.outputFiles[0].text).toString('base64')}`);

test('video states, recovery reasons and parameters have three-language text', () => {
  const keys = new Set([...source.matchAll(/^  (video_\w+|videos):/gm)].map(match => match[1]));
  for (const language of ['en','zh-CN','zh-HK']) {
    const t = translator(language);
    for (const key of keys) assert.notEqual(t(key),t('storage_failure'),`${language} ${key}`);
    assert.ok(t('video_identifier',{id:'TEST-ID'}).includes('TEST-ID'));
    assert.ok(t('video_mapping_revision',{revision:17}).includes('17'));
  }
});

test('registration requires an inspected video and exposes stable IDs without truncation', () => {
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
