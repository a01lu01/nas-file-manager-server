import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { build } from 'esbuild'

const bundle = await build({
  stdin: {
    loader: 'tsx',
    resolveDir: process.cwd(),
    contents: `
 export * from './src/model'
 export * from './src/text'
 import {renderToStaticMarkup} from 'react-dom/server'
 import {Running,History,TaskPage} from './src/tasks'
 export {matchesGroup} from './src/tasks'
 export {translator as serverTranslator} from '../../web/src/i18n'
 import {Shell,Login} from './src/shell'
 export function layout(page,view,lib,lang,theme,ssh=true) {
  const props={t:translator(lang),view,lang,theme,info:{version:'0.2.0',build:'4',ssh},online:true}
  if (page==='login')return renderToStaticMarkup(<Login {...props}/>)
  const body=page==='profiles'?<Profiles {...props} lib={lib}/>:page==='node'?<Node {...props}/>:<TaskPage {...props} all={page==='tasks'?()=>{}:undefined}/>
  return renderToStaticMarkup(<Shell {...props} node={view.node} page={page}>{body}</Shell>)
 }
 import {Profiles} from './src/profiles'
 import {Node} from './src/node'
 import {translator} from './src/text'
 export function render(view,lib,lang) {
  const props={t:translator(lang),view,lang}
  return renderToStaticMarkup(<><Running {...props}/><History {...props}/><Profiles {...props} lib={lib}/><Node {...props}/></>)
 }
 `,
  },
  alias: {
    react: process.cwd() + '/node_modules/react',
    'lucide-react': process.cwd() + '/node_modules/lucide-react',
  },
  bundle: true,
  format: 'esm',
  platform: 'browser',
  jsx: 'automatic',
  write: false,
  define: { 'process.env.NODE_ENV': '"production"' },
})
const m = await import(
  'data:text/javascript;base64,' + Buffer.from(bundle.outputFiles[0].contents).toString('base64')
)
const settings = { encoder: 'libx264', preset: 'fast', threads: 4, crf: 27, max_short_edge: 1080, max_fps: 30 }
const item = { name: 'course-avc', revision: 'a'.repeat(64), settings }
const lib = { items: [item], limit: 16, maxThreads: 8, baseCount: 1, encoders: ['libx264'], broken: false }
const row = {
  key: 'abcdef34',
  id: 'abcd3456',
  phase: 'encode',
  kind: 'encoding',
  done: 20,
  total: 80,
  started: 1,
  ended: 9991,
  node: 'media-01',
  state: 'decoded',
  profile: item,
  spent: { source: 800 },
  execution: { encode_backend: 'cpu' },
  source: 200,
  output: 80,
  readback: true,
}
const view = {
  now: 99990,
  node: 'media-01',
  running: [],
  history: [],
  warnings: [],
  used: -1,
  lastNAS: 0,
  home: 'https://nas.example',
  capacity: 2,
  quota: 1024,
  free: 105632,
  reserve: 30,
  threads: 20,
  encoders: [],
  system: { cpu: null, ram: 0, available: 0 },
}
test('language preference and labels used in all views', () => {
  assert.equal(m.languageOf('zh-Hant-TW'), 'zh-HK')
  assert.equal(m.languageOf('zh-hk'), 'zh-HK')
  assert.equal(m.languageOf('zh'), 'zh-CN')
  assert.equal(m.languageOf('en-US'), 'en')
  for (const [key, labels] of Object.entries(m.words)) {
    assert.equal(labels.length, 3, key)
    assert.ok(
      labels.every((x) => x.trim()),
      key,
    )
  }
  for (const page of ['main', 'tasks', 'node', 'profiles', 'shell']) {
    const text = readFileSync('src/' + page + '.tsx', 'utf8')
    for (const [, key] of text.matchAll(/\bt\(['"](\w+)['"]\)/g)) assert.ok(m.words[key], key)
  }
})
test('time, byte counts and partial progress respect the active phase', () => {
  assert.equal(m.elapsed(-3), '00:00:00')
  assert.equal(m.elapsed(25 * 3600000 + 42000), '25:00:42')
  assert.equal(m.bytes(1536), '1.5 KiB')
  assert.equal(m.bytes(-1), '—')
  assert.equal(m.percent(row), 25)
  assert.equal(m.percent({ ...row, total: 0 }), null)
  assert.equal(m.percent({ ...row, done: 88 }), 100)
  assert.equal(m.phases(row).at(-1), 'report')
  assert.deepEqual(m.phases({ ...row, kind: 'preview' }), ['source', 'convert', 'upload'])
})
test('show actual output size comparison only after successful readback', () => {
  assert.equal(m.savings(row), 60)
  assert.equal(m.savings({ ...row, output: 300 }), -50)
  for (const change of [{ source: 0 }, { kind: 'verification' }, { output: 0 }, { readback: false }])
    assert.equal(m.savings({ ...row, ...change }), null)
})
test('task filters combine age, node, status and revision', () => {
  const other = { ...row, id: 'ffff', node: 'second', state: 'failed', ended: 200000000 }
  const list = [other, row]
  assert.deepEqual(m.filterHistory(list, ' COURSE ', 'decoded', 'media-01', 0, other.ended), [row])
  assert.deepEqual(m.filterHistory(list, 'aaa', '', '', 1, other.ended), [other])
  assert.deepEqual(m.filterHistory(list, 'abcd', '', '', 1, other.ended), [])
  assert.deepEqual(m.filterHistory(list, '', 'failed', 'media-01', 0, other.ended), [])
})
test('revision selection, editing limits, blocked invalid encoder, threads and geometry', () => {
  assert.equal(m.canSave('course-avc', settings, lib), true)
  for (const property of [
    { crf: 52 },
    { threads: 0 },
    { threads: 9 },
    { preset: 'invalid' },
    { max_short_edge: 541 },
    { max_fps: 241 },
    { encoder: 'libx265' },
    { keyframe_interval_seconds: -1 },
  ]) {
    assert.equal(m.canSave('test', { ...settings, ...property }, lib), false)
  }
  for (const name of ['-sample', 'a-', 'a/b', 'a'.repeat(37)])
    assert.equal(m.canSave(name, settings, lib), false)
  assert.equal(m.canSave('test', settings, { ...lib, limit: 1 }), false)
  assert.equal(m.canSave('test', settings, { ...lib, broken: true }), false)
  assert.equal(m.latest([item, { ...item, revision: 'v2' }], item.name).revision, 'v2')
})
test('all screens can render empty data, completed records and live tasks without injecting markup', () => {
  for (const lang of m.locales) {
    const t = m.translator(lang)
    const idle = m.render(view, { ...lib, items: [] }, lang)
    for (const k of ['idle', 'none', 'noProfiles', 'limited']) assert.ok(idle.includes(t(k)))
    const html = m.render(
      { ...view, running: [row], history: [row], node: '<script>alert(1)</script>' },
      lib,
      lang,
    )
    for (const s of [
      t('returned'),
      t('currentRev'),
      t('encode'),
      '25%',
      '60.0%',
      'CPU',
      'course-avc',
      '&lt;script&gt;',
    ])
      assert.ok(html.includes(s), s)
    assert.doesNotMatch(html, /<script>|NaN|Infinity/)
  }
})
test('authenticated requests stay same-origin, do not follow redirects or use cookies', async (t) => {
  const previous = globalThis.fetch
  t.after(() => {
    globalThis.fetch = previous
  })
  globalThis.fetch = async (url, opts) => {
    assert.equal(url, '/api/profiles')
    assert.equal(opts.headers.Authorization, 'Bearer opaque')
    assert.equal(opts.headers['X-NFM-Console'], '1')
    assert.equal(opts.redirect, 'error')
    assert.equal(opts.credentials, 'omit')
    return new Response(JSON.stringify({ error: 'profile_stale' }), { status: 409 })
  }
  await assert.rejects(m.call('profiles', 'opaque', 'POST', settings), /profile_stale/)
})

test('the console uses the Server styles in cascade order and the same icon', () => {
  const main = readFileSync('src/main.tsx', 'utf8')
  const files = Array.from(main.matchAll(/import ['"]([^'"]+[.]css)['"]/g), (m) => m[1])
  assert.deepEqual(
    files,
    ['tasks/tasks.css', 'settings.css', 'styles.css', 'theme.css'].map((file) => '../../../web/src/' + file),
  )
  assert.deepEqual(readFileSync('public/icon.png'), readFileSync('../../web/src/assets/nfm-app-icon.png'))
  const css = files.map((file) => readFileSync('src/' + file, 'utf8')).join('\n')
  for (const file of ['main', 'shell', 'tasks', 'profiles', 'node']) {
    const markup = readFileSync('src/' + file + '.tsx', 'utf8')
    for (const [, names] of markup.matchAll(/className="([^"]+)"/g)) {
      for (const name of names.split(' ')) {
        assert.match(css, new RegExp('\\.' + name + '(?![\\w-])'), file + ': ' + name)
      }
    }
  }
  const app = readFileSync('../../web/src/App.tsx', 'utf8')
  const classes = [
    'app-shell',
    'sidebar',
    'brand',
    'brand-symbol',
    'brand-caption',
    'brand-version',
    'main-nav',
    'sidebar-footer',
    'sidebar-controls',
    'workspace',
    'main-content',
    'page-heading',
  ]
  const layout = m.layout('tasks', view, lib, 'zh-CN', 'light')
  for (const name of classes) {
    assert.ok(app.includes('className="' + name + '"'), name)
    assert.ok(layout.includes('class="' + name + '"'), name)
    assert.ok(css.includes('.' + name), name)
  }
  for (const name of [
    'tasks-hero',
    'tasks-kpi',
    'tasks-table',
    'settings-card',
    'settings-info-strip',
    'sidebar',
  ])
    assert.ok(css.includes("[data-theme='dark'] ." + name), name)
})
test('Server language, version, theme toggle and both login paths work in three locales', () => {
  for (const lang of m.locales) {
    const t = m.translator(lang),
      server = m.serverTranslator(lang)
    for (const key of [
      'themeLight',
      'themeDark',
      'themeSwitchToDark',
      'themeSwitchToLight',
      'brandVersionBuild',
    ]) {
      assert.equal(t(key), server(key))
    }
    for (const theme of ['light', 'dark']) {
      const html = m.layout('login', view, lib, lang, theme)
      for (const name of [
        'login-page',
        'login-language',
        'language',
        'theme-toggle',
        'login-panel',
        'primary sign-in',
      ])
        assert.ok(html.includes('class="' + name + '"'), name)
      assert.ok(html.includes(server('brandVersionBuild', { version: '0.2.0', build: 4 })))
      assert.ok(html.includes(server(theme === 'dark' ? 'themeSwitchToLight' : 'themeSwitchToDark')))
      assert.ok(html.includes(t('ssh')))
      assert.ok(!html.includes('type="password"'))
      assert.ok(m.layout('login', view, lib, lang, theme, false).includes('type="password"'))
    }
  }
})
test('four pages use Server task and settings components with labelled narrow-screen cells', () => {
  const sample = { ...view, running: [{ ...row, state: 'running' }], history: [row] }
  for (const [page, classes] of Object.entries({
    tasks: ['tasks-page', 'tasks-hero', 'tasks-kpi-grid', 'task-row', 'tasks-card', 'tasks-table'],
    history: ['tasks-toolbar', 'tasks-search-box', 'tasks-table', 'tasks-pagination'],
    profiles: [
      'settings-page',
      'settings-hero',
      'settings-card',
      'settings-card-title',
      'settings-grid-two',
      'tasks-detail-id-row',
    ],
    node: ['settings-page', 'settings-hero', 'settings-card', 'settings-info-strip', 'task-body'],
  })) {
    const html = m.layout(page, sample, lib, 'zh-CN', 'dark')
    for (const name of classes) assert.ok(html.includes('class="' + name + '"'), name)
    assert.equal(html.match(/aria-current="page"/g)?.length, 1)
    assert.ok(!html.includes('style='))
    if (page === 'history' || page === 'tasks') {
      assert.ok(html.includes('data-label="完成时间"'))
      assert.ok(html.includes('data-label="操作"'))
      assert.ok(html.includes('已回传并核验'))
    }
  }
})
test('overview filters keep active jobs, failed attempts and readbacks distinct', () => {
  const active = { ...row, state: 'running', readback: false }
  const failed = { ...row, state: 'input_failed', readback: false }
  for (const [group, expected] of Object.entries({
    all: 3,
    active: 1,
    attention: 1,
    completed: 1,
    checked: 1,
  })) {
    assert.equal([active, failed, row].filter((r) => m.matchesGroup(r, group)).length, expected)
  }
  const history = Array.from({ length: 5 }, (_, i) => ({ ...row, id: 'example' + i, key: String(i) }))
  const html = m.layout('tasks', { ...view, history }, lib, 'en', 'light')
  assert.ok(html.includes('example3') && !html.includes('example4'))
  assert.ok(m.layout('history', { ...view, history }, lib, 'en', 'light').includes('example4'))
})
