import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const rootDir = fileURLToPath(new URL('..', import.meta.url));

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { parseServerVersion, formatServerVersion, serverRelease, observeServerVersion } from './src/brand';",
  "import { ThemeToggle } from './src/components';",
  "export { translator, parseServerVersion, formatServerVersion, serverRelease, observeServerVersion };",
  "export function renderThemeToggle(language, theme) {",
  "  return renderToStaticMarkup(React.createElement(ThemeToggle, { theme, onToggle() {}, t: translator(language) }));",
  "}",
].join('\n');

const built = await build({
  stdin: { contents: entry, resolveDir: rootDir, loader: 'tsx' },
  bundle: true,
  write: false,
  format: 'esm',
  platform: 'browser',
  loader: { '.css': 'empty', '.png': 'dataurl' },
  define: { 'process.env.NODE_ENV': '"production"' },
});

const loaded = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
const { translator, parseServerVersion, formatServerVersion, serverRelease, observeServerVersion, renderThemeToggle } = loaded;

test('parseServerVersion and formatServerVersion support 0.2.0 build numbers and legacy revisions', () => {
  assert.equal(parseServerVersion(''), null);
  assert.equal(parseServerVersion('  '), null);

  const modern = parseServerVersion('0.2.0+build.1.abc123def456');
  assert.deepEqual(modern, {
    version: '0.2.0',
    build: '1',
    revision: 'abc123def456',
    raw: '0.2.0+build.1.abc123def456',
  });

  const legacy = parseServerVersion('0.1.0-dev+abc123');
  assert.deepEqual(legacy, {
    version: '0.1.0-dev',
    revision: 'abc123',
    raw: '0.1.0-dev+abc123',
  });

  assert.equal(formatServerVersion('0.2.0+build.1.abc123def456', translator('zh-CN'))?.label, '0.2.0 · 构建 1');
  assert.equal(formatServerVersion('0.2.0+build.1.abc123def456', translator('zh-HK'))?.label, '0.2.0 · 建置 1');
  assert.equal(formatServerVersion('0.2.0+build.1.abc123def456', translator('en'))?.label, '0.2.0 · Build 1');
  assert.equal(formatServerVersion('0.2.0+build.1.abc123def456', translator('zh-CN'))?.title, '0.2.0 · 构建 1 (abc123def456)');
  assert.equal(formatServerVersion('0.1.0-dev+abc123', translator('en'))?.label, 'v0.1.0-dev+abc123');
});

test('ThemeToggle renders localized labels and pressed state in three languages', () => {
  for (const language of ['en', 'zh-CN', 'zh-HK']) {
    const t = translator(language);
    const lightHtml = renderThemeToggle(language, 'light');
    assert.ok(lightHtml.includes(t('themeLight')));
    assert.ok(lightHtml.includes(t('themeSwitchToDark')));
    assert.ok(lightHtml.includes('aria-pressed="false"'));

    const darkHtml = renderThemeToggle(language, 'dark');
    assert.ok(darkHtml.includes(t('themeDark')));
    assert.ok(darkHtml.includes(t('themeSwitchToLight')));
    assert.ok(darkHtml.includes('aria-pressed="true"'));
  }
});

test('server release uses the live build and short revision and rejects malformed health data', () => {
  const health = {status:'ok',version:'0.2.1',build:'2',revision:'snapshot-0123456789abcdef'};
  assert.equal(serverRelease(health),'0.2.1+build.2.0123456789ab');
  assert.equal(serverRelease({...health, build:2, revision:null}), '0.2.1+build.2');
  for (const invalid of [null, {}, {...health,status:'busy'}, {...health,build:'a'}, {...health,version:'<bad>'}]) {
    assert.equal(serverRelease(invalid), undefined);
  }
});

test('returning to a tab updates the sidebar without reloading or accepting stale responses', async () => {
  const old = {fetch:globalThis.fetch,window:globalThis.window,document:globalThis.document};
  const target = new EventTarget();
  target.visibilityState = 'visible';
  const requests = [];
  const versions = ['0.2.0+build.8.old'];
  const nextTick = () => new Promise(resolve => setImmediate(resolve));
  let dispose;
  try {
    globalThis.window = target;
    globalThis.document = target;
    globalThis.fetch = (url, options) => new Promise(resolve => {
      requests.push({url,options,reply:build => resolve({
        ok:true,json:async () => ({status:'ok',version:'0.2.1',build})
      })});
    });
    dispose = observeServerVersion(v => versions.push(v));
    assert.equal(requests[0].url,'./healthz');
    assert.equal(requests[0].options.cache,'no-store');
    assert.equal(requests[0].options.credentials,'omit');
    requests[0].reply('1');
    await nextTick();
    target.visibilityState = 'hidden';
    target.dispatchEvent(new Event('visibilitychange'));
    assert.equal(requests.length,1);
    target.visibilityState = 'visible';
    target.dispatchEvent(new Event('visibilitychange'));
    target.dispatchEvent(new Event('online'));
    assert.equal(requests.length,2);
    requests[1].reply('2');
    await nextTick();
    for (const lang of ['zh-CN','zh-HK','en']) {
      assert.equal(formatServerVersion(versions.at(-1),translator(lang)).label,translator(lang)('brandVersionBuild',{version:'0.2.1',build:'2'}));
    }
    target.dispatchEvent(Object.assign(new Event('pageshow'), {persisted:true}));
    requests[2].reply('invalid');
    await nextTick();
    target.dispatchEvent(new Event('online'));
    dispose();
    assert.ok(requests[3].options.signal.aborted);
    requests[3].reply('3');
    await nextTick();
    target.dispatchEvent(new Event('online'));
    assert.equal(requests.length,4);
    assert.deepEqual(versions,['0.2.0+build.8.old','0.2.1+build.1','0.2.1+build.2']);
  } finally {
    dispose?.();
    for (const [key,value] of Object.entries(old)) {
      if (value === undefined) delete globalThis[key];
      else globalThis[key] = value;
    }
  }
});
