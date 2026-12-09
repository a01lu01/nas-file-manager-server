import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const rootDir = fileURLToPath(new URL('..', import.meta.url));

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { parseServerVersion, formatServerVersion } from './src/brand';",
  "import { ThemeToggle } from './src/components';",
  "export { translator, parseServerVersion, formatServerVersion };",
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
const { translator, parseServerVersion, formatServerVersion, renderThemeToggle } = loaded;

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
