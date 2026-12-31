import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { build } from 'esbuild'

const bundle = await build({
  stdin: {
    loader: 'tsx',
    resolveDir: process.cwd(),
    contents: `
 export * from './src/record-actions'
 export * from './src/model'
 export * from './src/policy-model'
 export * from './src/node-metrics'
 export * from './src/text'
 import {renderToStaticMarkup} from 'react-dom/server'
 import {Dashboard} from './src/dashboard'
 import {Running,History,TaskPage} from './src/tasks'
 export {matchesGroup} from './src/tasks'
 export {translator as serverTranslator} from '../../web/src/i18n'
 import {Shell,Login} from './src/shell'
 import {SettingsPage} from './src/settings'
 import {MaintenanceDialog} from './src/policy'
 export function maintenance(p, lang, overrides={}) {
  const props={p,t:translator(lang),busy:'',disabled:false,stale:false,error:'',check:()=>{},checkAll:()=>{},onReset:()=>{},onClose:()=>{},...overrides}
  return renderToStaticMarkup(<MaintenanceDialog {...props}/>)
 }
 export function layout(page,view,lib,lang,theme,ssh=true,online=true,linux=false) {
  const props={t:translator(lang),view,lang,language:()=>{},theme,setTheme:()=>{},toggleTheme:()=>{},info:{version:'0.2.0',build:'5',ssh,linux},online,token:'t',expire:()=>{},refresh:()=>{},loading:false}
  if (page==='login')return renderToStaticMarkup(<Login {...props}/>)
  const body=
    page==='dashboard' ? <Dashboard {...props} openHistory={()=>{}} openHost={()=>{}} openSettings={()=>{}}/> :
    page==='host' ? <Node {...props} lib={lib}/> :
    page==='settings' ? <SettingsPage {...props} section={view.section ?? 'connection'} selectSection={()=>{}} lib={lib}/> :
    page==='profiles' ? <Profiles {...props} lib={lib}/> :
    page==='node' ? <Node {...props} lib={lib}/> :
    <TaskPage {...props} all={page==='tasks'?()=>{}:undefined}/>
  const navPage = page==='tasks' ? 'dashboard' : page==='node' ? 'host' : page==='profiles' ? 'settings' : page
  return renderToStaticMarkup(<Shell {...props} view={view} node={view.node} intake={view.intake} paired={view.paired} page={navPage} onOpenConnection={()=>{}}>{body}</Shell>)
 }
 import {Profiles} from './src/profiles'
 import {Node} from './src/node'
 import {translator} from './src/text'
 export function render(view,lib,lang) {
  const props={t:translator(lang),view,lang,online:true}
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
  for (const page of ['main', 'dashboard', 'tasks', 'node', 'profiles', 'settings', 'policy', 'policy-fields', 'shell', 'intake', 'pairing']) {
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
    for (const k of ['idle', 'none', 'noProfiles', 'host', 'nodeMetricsHint', 'noSample'])
      assert.ok(idle.includes(t(k)))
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

test('the console uses the Server styles in cascade order and the independent Media icon', () => {
  const main = readFileSync('src/main.tsx', 'utf8')
  const files = Array.from(main.matchAll(/import ['"]([^'"]+[.]css)['"]/g), (m) => m[1])
  assert.deepEqual(files, [
    ...['tasks/tasks.css', 'settings.css', 'styles.css', 'theme.css'].map((file) => '../../../web/src/' + file),
    './node.css',
  ])
  assert.deepEqual(readFileSync('public/icon.png'), readFileSync('../../desktop-worker/public/icon.png'))
  assert.notDeepEqual(readFileSync('public/icon.png'), readFileSync('../../web/src/assets/nfm-app-icon.png'))
  const css = files.map((file) => readFileSync('src/' + file, 'utf8')).join('\n')
  for (const file of ['main', 'dashboard', 'shell', 'tasks', 'profiles', 'node', 'settings', 'policy', 'policy-fields', 'intake', 'pairing']) {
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
    'workspace',
    'main-content',
  ]
  const layout = m.layout('tasks', view, lib, 'zh-CN', 'light')
  for (const name of classes) {
    assert.ok(app.includes('className="' + name + '"'), name)
    assert.ok(layout.includes('class="' + name + '"'), name)
    assert.ok(css.includes('.' + name), name)
  }
  assert.ok(!layout.includes('sidebar-controls') && !layout.includes('class="language"') && !layout.includes('class="theme-toggle"'))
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
test('Server language, version, theme toggle and all login paths work in three locales', () => {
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
      assert.ok(html.includes(server('brandVersionBuild', { version: '0.2.0', build: 5 })))
      assert.ok(html.includes(server(theme === 'dark' ? 'themeSwitchToLight' : 'themeSwitchToDark')))
      assert.ok(html.includes(t('ssh')))
      assert.ok(!html.includes('type="password"'))
      assert.ok(m.layout('login', view, lib, lang, theme, false).includes('type="password"'))
      const system = m.layout('login', view, lib, lang, theme, false, true, true)
      for (const label of ['linuxHint', 'username', 'password', 'login']) assert.ok(system.includes(t(label)))
      assert.match(system, /name="username"/)
      assert.match(system, /name="password"/)
      assert.doesNotMatch(system, /name="key"/)
      assert.ok(!system.includes(t('signHint')))
    }
  }
})
test('four pages use Server task and settings components with labelled narrow-screen cells', () => {
  const sample = { ...view, running: [{ ...row, state: 'running' }], history: [row] }
  for (const [page, classes] of Object.entries({
    dashboard: ['tasks-page', 'dash-status-grid', 'dash-card dash-card-btn', 'task-row', 'tasks-card', 'tasks-table'],
    history: ['console-topbar', 'tasks-toolbar', 'tasks-search-box', 'tasks-table', 'tasks-pagination'],
    host: ['settings-page', 'console-topbar', 'settings-card', 'settings-info-strip'],
    settings: ['settings-page', 'settings-card'],
    profiles: [
      'settings-page',
      'settings-hero',
      'settings-card',
      'settings-card-title',
      'settings-grid-two',
      'tasks-detail-id-row',
    ],
  })) {
    const html = m.layout(page, sample, lib, 'zh-CN', 'dark')
    for (const name of classes) assert.ok(html.includes('class="' + name + '"'), name)
    assert.equal(html.match(/aria-current="page"/g)?.length, 1)
    assert.ok(!html.includes('style='))
    assert.ok(!html.includes('class="page-heading"'))
    if (page !== 'profiles') assert.ok(!html.includes('tasks-hero-refresh'), page + ' omits refresh button')
    if (page === 'settings') {
      assert.ok(html.includes('外观与语言') && html.includes('class="language"') && html.includes('浅色') && html.includes('深色') && html.includes('theme-segment-opt'))
    }
    if (page === 'dashboard') {
      assert.ok(!html.includes('sidebar-controls') && !html.includes('class="language"') && !html.includes('class="theme-toggle"'))
    }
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
  const html = m.layout('dashboard', { ...view, history }, lib, 'en', 'light')
  assert.ok(html.includes('example3') && !html.includes('example4'))
  assert.ok(m.layout('history', { ...view, history }, lib, 'en', 'light').includes('example4'))
})

const giB = 1024 ** 3
const board = {
  index: 0,
  name: 'NVIDIA RTX 3060',
  load: 0,
  used: 2 * giB,
  total: 8 * giB,
  encode: 41,
  decode: 8,
}
const host = {
  ...view,
  id: 'local',
  online: true,
  used: 768,
  system: { cpu: 17.54, ram: 32 * giB, available: 8 * giB, sampledAt: view.now, adapters: [board] },
}
const hostPage = (rows, lang = 'zh-CN', connected = true) =>
  m.layout('node', { ...view, nodes: rows }, lib, lang, 'dark', true, connected)
test('five labelled, CSP-safe meters use GPU samples even when the NVENC preset is disabled', () => {
  for (const lang of m.locales) {
    const out = hostPage([host], lang)
    const t = m.translator(lang)
    assert.equal(out.match(/role="meter"/g)?.length, 5)
    assert.equal(out.match(/class="node-track"/g)?.length, 5)
    assert.equal(out.match(/class="node-arc"/g)?.length, 4)
    assert.ok(!out.includes('node-compare'))
    for (const text of [
      '17.5%',
      '0%',
      '25%',
      '75%',
      '41%',
      '8%',
      t('memoryGPU'),
      t('driverLoad'),
      t('driverDecode'),
      t('disabled'),
      '2 GiB / 8 GiB',
      '24 GiB / 32 GiB',
      board.name,
      'stroke-dashoffset="75"',
      'aria-valuenow="0"',
    ])
      assert.ok(out.includes(text), text)
    assert.doesNotMatch(out, /style=|NaN|Infinity|<progress/)
  }
})
test('zero, 100%, missing and invalid counters are distinct', () => {
  for (const value of [null, undefined, Infinity, NaN, -1, 101]) assert.equal(m.displayPercent(value), '—')
  assert.equal(m.displayPercent(0), '0%')
  assert.equal(m.displayPercent(0.024), '<0.1%')
  assert.equal(m.displayPercent(99.989), '>99.9%')
  assert.equal(m.ratio(0, 10), 0)
  assert.equal(m.ratio(10, 10), 100)
  for (const pair of [
    [0, 0],
    [0, -1],
    [-1, 5],
    [null, 10],
    [1, null],
    [2, 1],
  ])
    assert.equal(m.ratio(...pair), null)
  const data = { ...host, system: { cpu: 100, ram: 4, available: 0, adapters: [] } }
  assert.deepEqual(m.counters(data), { cpu: 100, ram: 100, gpu: null, vram: null, workspace: 75 })
  const out = hostPage([data])
  assert.equal(out.match(/aria-valuenow="100"/g)?.length, 2)
  assert.equal(out.match(/role="img"/g)?.length, 2)
  assert.ok(out.includes('暂无数据') && !out.includes(board.name))
  assert.equal(m.counters({ ...host, system: { ram: 128, available: -1 } }).ram, null)
})
test('selection follows stable node IDs, not row order, local job history or duplicate labels', () => {
  const worker = { ...host, id: 'desktop-a', node: host.node }
  assert.equal(m.pickNode([host, worker], worker.id), worker)
  assert.equal(m.pickNode([worker, host], worker.id), worker)
  assert.equal(m.pickNode([worker, host], 'retired'), host)
  assert.equal(m.pickNode([worker], 'retired'), worker)
  assert.equal(m.nodeList({ ...view, history: [{ ...row, node: 'retired' }] }).length, 1)
  const out = hostPage([host, worker])
  assert.ok(out.includes('node-compare') && out.includes('执行节点'))
  assert.equal(out.match(/class="button node-choose"/g)?.length, 2)
  assert.equal(out.match(/data-label="显存"/g)?.length, 2)
  assert.equal(out.match(/class="node-ring"/g)?.length, 5)
})
test('offline, stale and disconnected nodes never show live usage or task progress', () => {
  const busy = { ...host, running: [{ ...row, state: 'running' }] }
  const stale = { ...busy, system: { ...busy.system, sampledAt: view.now - 15001 } }
  const offline = { ...busy, online: false }
  for (const [node, connected, label] of [
    [stale, true, '数据已过期'],
    [offline, true, '离线'],
    [busy, false, '连接中断'],
  ]) {
    const out = hostPage([node], 'zh-CN', connected)
    assert.ok(out.includes(label))
    assert.doesNotMatch(out, /node-ring|node-arc|RTX 3060|task-body|17.5%/)
  }
  assert.equal(
    m.nodeState({ ...host, id: 'remote', system: { ...host.system, sampledAt: undefined } }, true, view.now),
    'unavailableNode',
  )
  const combined = hostPage([host, { ...stale, id: 'second', node: 'office-1' }])
  assert.ok(combined.includes('office-1') && combined.includes('数据已过期'))
  assert.equal(combined.match(/data-label="GPU" class="tasks-num-cell">—/g)?.length, 1)
})
test('separate adapter selection and busiest per-node counters never mix memory amounts', () => {
  const second = { ...board, index: 5, name: 'Other GPU', load: 81, used: giB, total: 16 * giB }
  const devices = [second, board]
  const multi = { ...host, system: { ...host.system, adapters: devices } }
  assert.equal(m.pickAdapter(devices, 5), second)
  assert.equal(m.pickAdapter(devices, 0), board)
  assert.equal(m.pickAdapter(devices, 99), second)
  assert.equal(m.counters(multi).gpu, 81)
  assert.equal(m.counters(multi).vram, 25)
  assert.equal(m.counters(multi, second).vram, 6.25)
  assert.equal(m.counters(multi, board).gpu, 0)
  const out = hostPage([multi, { ...host, id: 'remote' }])
  assert.ok(out.includes('GPU 5 · Other GPU') && out.includes('最高占比'))
  assert.ok(out.includes('2 GiB / 8 GiB') && !out.includes('1 GiB / 16 GiB'))
})

test('server snapshot deadlines override legacy timing without comparing browser time', () => {
  const item = {id:'other', online:true, system:{sampledAt:100},validUntil:90100}
  assert.equal(m.nodeState(item,true,75100),'availableNode')
  assert.equal(m.nodeState(item,true,90100),'unavailableNode')
  assert.equal(m.nodeState({...item,validUntil:0},true,110),'unavailableNode')
  assert.equal(m.nodeState({...item,validUntil:undefined},true,15101),'unavailableNode')
})
test('intake controls and managed-only profiles are translated and cannot edit remote revisions',()=>{
  const remote={...lib,remote:true}
  assert.equal(m.canSave('course',item.settings,remote),false)
  for(const lang of m.locales){
   const t=m.translator(lang)
   const sample={...view,intake:{mode:'paused',revision:1,state:'ready',protocol:'managed',interval:30,lastReport:1000,rejected:2}}
   const html=m.layout('settings',sample,remote,lang,'dark')
   for(const key of ['localIntake','intakePaused','pausedHint','nodeReady','managedMode'])assert.ok(html.includes(t(key)),key)
   assert.ok(html.includes('intake-meta-grid') && html.includes(t('reportInterval')) && html.includes(t('beatPeriod',{seconds:'30'})))
   assert.ok(!html.includes(t('duplicate')))
   assert.ok(!html.includes(t('new')))
   const hostHtml=m.layout('host',sample,remote,lang,'light')
   assert.ok(hostHtml.includes(t('syncedPresets')))
   assert.ok(hostHtml.includes(t('managedHint')))
   const threadsLabel = `<span class="settings-info-label">${t('threads')}</span>`
   assert.ok(!hostHtml.includes(threadsLabel))
   assert.ok(m.layout('settings',sample,lib,lang,'light').includes(t('new')))
   assert.ok(m.layout('profiles',sample,lib,lang,'light').includes(threadsLabel))
  }
})
test('message placeholders match across locales',()=>{
 for(const [key,labels] of Object.entries(m.words)){
  const params = (text)=>text.match(/\{\w+\}/g)?.sort()??[]
  for(const value of labels) assert.deepEqual(params(value),params(labels[0]),key)
 }
})

test('Linux login keeps password spaces and sends credentials only in the session body', async (t) => {
  const fields = new FormData()
  fields.set('username', ' example ')
  fields.set('password', '  example password  ')
  fields.set('key', 'old key')
  const request = t.mock.method(globalThis, 'fetch', async () => Response.json({ token: 'session' }))
  await m.createSession({ linux: true, ssh: false }, fields)
  const [url, init] = request.mock.calls[0].arguments
  assert.equal(url, '/api/session')
  assert.equal(init.method, 'POST')
  assert.equal(init.headers.Authorization, undefined)
  assert.deepEqual(JSON.parse(init.body), { username: 'example', password: '  example password  ' })
  assert.equal(init.redirect, 'error')
  await m.createSession({ ssh: true }, fields)
  await m.createSession({ ssh: false }, fields)
  for (const call of request.mock.calls.slice(1)) assert.equal(call.arguments[1].body, undefined)
  assert.equal(request.mock.calls[1].arguments[1].headers.Authorization, undefined)
  assert.equal(request.mock.calls[2].arguments[1].headers.Authorization, 'Bearer old key')
})

test('console UX enhancements: segmented intake, meter thresholds, grouped capabilities, phase bar and history chips', () => {
  assert.equal(m.shortDuration(850), '850ms')
  assert.equal(m.shortDuration(9000), '9s')
  assert.equal(m.shortDuration(109000), '1m49s')
  assert.equal(m.meterTone(null), 'is-empty')
  assert.equal(m.meterTone(40), '')
  assert.equal(m.meterTone(65), 'is-mid')
  assert.equal(m.meterTone(78), 'is-warn')
  assert.equal(m.meterTone(93), 'is-danger')
  const segs = m.phaseBreakdown({ source: 20, encode: 80 })
  assert.equal(segs.length, 2)
  assert.equal(segs[0].pct, 20)
  assert.equal(segs[1].x, 20)

  const richNode = {
    ...host,
    system: { ...host.system, cpu: 84, adapters: [{ ...board, load: 92 }] },
  }
  const richView = {
    ...view,
    nodes: [richNode],
    intake: { mode: 'paused', revision: 3, state: 'ready', protocol: 'managed', interval: 30, rejected: 0 },
    history: [
      {
        ...row,
        state: 'interrupted',
        reason: 'source_changed',
        readback: false,
        reusedBytes: 4096,
        execution: { encode_backend: 'cpu', encode_fallback: 'gpu_busy' },
      },
    ],
  }
  const settingsHtml = m.layout('settings', richView, { ...lib, remote: true }, 'zh-CN', 'dark')
  assert.ok(settingsHtml.includes('role="radiogroup"'), 'segmented intake control')
  assert.ok(settingsHtml.includes('aria-checked="true"'), 'active intake option')
  const nodeHtml = m.layout('host', richView, { ...lib, remote: true }, 'zh-CN', 'dark')
  assert.ok(nodeHtml.includes('is-warn'), 'CPU 84% warning ring')
  assert.ok(nodeHtml.includes('is-danger'), 'GPU 92% danger ring')
  assert.ok(nodeHtml.includes('算力与编码') && nodeHtml.includes('存储与带宽') && nodeHtml.includes('内存与保护'))
  assert.ok(nodeHtml.includes('engine-bars'))
  assert.ok(!nodeHtml.includes('style='))

  const historyHtml = m.layout('history', richView, lib, 'zh-CN', 'light')
  assert.ok(!historyHtml.includes('task-reason-hint') && historyHtml.includes('title="原片已更改"'), 'history moves failure reason to tooltip')
  assert.ok(historyHtml.includes('回退 CPU'), 'history exposes fallback chip')
  assert.ok(historyHtml.includes('缓存复用'), 'history exposes reuse chip')
  assert.ok(historyHtml.includes('course-avc'), 'history exposes profile name chip')
  assert.ok(!historyHtml.includes('style='))
})

test('pairing URI parser, unbound guide, console hot-rotate and env read-only states', () => {
  const secretKey = 'k'.repeat(40)
  const payload = {
    url: 'https://nas.example:5301/nfm-dev/',
    instance_id: '1'.repeat(32),
    node_id: '9'.repeat(32),
    key: secretKey,
    label: '办公室 Linux',
  }
  const encoded = Buffer.from(JSON.stringify(payload), 'utf8').toString('base64url')
  const ok = m.parsePairingUri('nfm-worker://pair?v=1&data=' + encoded)
  assert.equal(ok.ok, true)
  assert.equal(ok.preview.url, 'https://nas.example:5301/nfm-dev')
  assert.equal(ok.preview.label, '办公室 Linux')
  assert.equal(ok.preview.instanceId, '1'.repeat(32))
  assert.ok(!JSON.stringify(ok).includes(secretKey), 'preview must never expose plaintext key')

  for (const bad of [
    '',
    'http://nas.example/nfm',
    'nfm-worker://pair?v=2&data=' + encoded,
    'nfm-worker://pair?v=1&data=' +
      Buffer.from(JSON.stringify({ url: 'http://nas.example/nfm', key: secretKey })).toString('base64url'),
    'nfm-worker://pair?v=1&data=' +
      Buffer.from(JSON.stringify({ url: 'https://nas.example/nfm', key: 'short' })).toString('base64url'),
    'nfm-worker://pair?v=1&data=' +
      Buffer.from(JSON.stringify({ url: 'https://nas.example/nfm', key: secretKey, instance_id: 'bad' })).toString('base64url'),
  ]) {
    assert.equal(m.parsePairingUri(bad).ok, false, bad)
  }

  for (const lang of m.locales) {
    const t = m.translator(lang)
    const unbound = {
      ...view,
      home: '',
      paired: false,
      pairingSource: 'none',
      intake: { mode: 'auto', revision: 1, state: 'waiting', protocol: 'managed', rejected: 0, reason: 'unpaired' },
    }
    const tasksHtml = m.layout('dashboard', unbound, lib, lang, 'light')
    assert.ok(tasksHtml.includes(t('pairTitle')))
    assert.ok(tasksHtml.includes(t('pairDefaultPausedNote')))
    assert.ok(tasksHtml.includes('nav-dot is-warn'))
    assert.ok(!tasksHtml.includes('style='))

    const consoleBound = {
      ...view,
      paired: true,
      pairingSource: 'console',
      serverURL: 'https://nas.example:5301/nfm-dev',
    }
    const consoleHtml = m.layout('settings', consoleBound, lib, lang, 'dark')
    assert.ok(consoleHtml.includes(t('pairSourceConsole')))
    assert.ok(consoleHtml.includes(t('pairRotateBtn')))
    assert.ok(!consoleHtml.includes(t('pairEnvReadonly')))
    assert.ok(!consoleHtml.includes('style='))

    const envBound = {
      ...view,
      paired: true,
      pairingSource: 'env',
      serverURL: 'https://nas.example:5301/nfm-dev',
    }
    const envHtml = m.layout('settings', envBound, lib, lang, 'dark')
    assert.ok(envHtml.includes(t('pairSourceEnv')))
    assert.ok(envHtml.includes(t('pairEnvReadonly')))
    assert.ok(!envHtml.includes(t('pairRotateBtn')))
    assert.ok(!envHtml.includes('style='))
  }
})

test('4-page IA separation: dashboard summary, host telemetry+presets, settings controls', () => {
  const richNode = {
    ...host,
    running: [{ ...row, state: 'running' }],
    system: { ...host.system, cpu: 76, adapters: [{ ...board, load: 91 }] },
  }
  const richView = {
    ...view,
    paired: true,
    pairingSource: 'console',
    serverURL: 'https://nas.example:5301/nfm-dev',
    running: [{ ...row, state: 'running' }],
    history: [row],
    nodes: [richNode],
    intake: { mode: 'auto', revision: 4, state: 'ready', protocol: 'managed', interval: 30, lastReport: view.now - 3000, rejected: 1 },
  }
  const remoteLib = { ...lib, remote: true }

  const dashHtml = m.layout('dashboard', richView, remoteLib, 'zh-CN', 'light')
  assert.ok(!dashHtml.includes('class="tasks-hero"'), 'dashboard drops top gradient hero card')
  assert.ok(dashHtml.includes('sidebar-conn-wrap') && dashHtml.includes('sidebar-conn-popover') && dashHtml.includes('sidebar-conn-pop-url'), 'sidebar shows hover connection popover')
  const connCardSlice = dashHtml.slice(dashHtml.indexOf('class="sidebar-conn-card"'), dashHtml.indexOf('class="sidebar-conn-popover"'))
  assert.ok(connCardSlice.includes('nav-dot is-ok'), 'healthy connection card dot stays green despite rejected preset')
  const hostNavSlice = dashHtml.slice(dashHtml.indexOf('<span>本机</span>'), dashHtml.indexOf('<span>设置</span>'))
  assert.ok(hostNavSlice.includes('nav-dot is-warn'), 'host nav dot keeps amber warning for rejected preset')
  assert.ok(dashHtml.includes('连接状态') && dashHtml.includes('https://nas.example:5301/nfm-dev') && dashHtml.includes('控制台配对') && dashHtml.includes('每 30 秒'), 'popover includes full connection metadata')
  assert.ok(!dashHtml.includes('tasks-polling-pill'), 'no redundant online pill')
  assert.ok(dashHtml.includes('dash-alert-bar'), 'rejected preset triggers standalone alert bar')
  assert.equal(dashHtml.match(/dash-card-btn/g)?.length, 2, 'hardware and tasks cards are clickable buttons')
  assert.equal(dashHtml.match(/tasks-toolbar-btn/g)?.length, 1, 'recent history header is clickable button')
  assert.ok(!dashHtml.includes('dash-card-foot') && !dashHtml.includes('查看全部') && !dashHtml.includes('本机已领取'))
  const cleanDash = m.layout(
    'dashboard',
    { ...richView, intake: { ...richView.intake, rejected: 0 } },
    remoteLib,
    'zh-CN',
    'light',
  )
  assert.ok(!cleanDash.includes('dash-alert-bar'), 'normal state hides alert bar')
  assert.ok(dashHtml.includes('dash-status-grid'))
  assert.ok(dashHtml.indexOf('硬件状态') < dashHtml.indexOf('任务与接单'), 'hardware card appears left of tasks & intake')
  assert.equal(m.translator('zh-CN')('history'), '记录')
  assert.equal(dashHtml.match(/class="dash-meter-track"/g)?.length, 4)
  assert.ok(!dashHtml.includes('<linearGradient'), 'horizontal meters use uniform threshold color')
  assert.ok(dashHtml.includes('dash-meter-row dash-meter-inline is-warn'), 'CPU 76% row uses warning threshold')
  assert.ok(dashHtml.includes('dash-meter-row dash-meter-inline is-danger'), 'GPU 91% row uses danger threshold')
  assert.ok(dashHtml.includes('task-body'), 'dashboard owns active task progress')
  assert.ok(dashHtml.includes('course-avc'), 'dashboard shows recent history')
  assert.ok(!dashHtml.includes('node-ring'), 'dashboard uses compact bars instead of big rings')
  assert.ok(!dashHtml.includes('style='))

  const hostHtml = m.layout('host', richView, remoteLib, 'zh-CN', 'dark')
  assert.equal(hostHtml.match(/class="node-ring"/g)?.length, 5)
  assert.ok(hostHtml.includes('Server 同步预设'))
  assert.ok(hostHtml.includes('1 个不兼容预设') || hostHtml.includes('本机无法执行 1 个预设修订'))
  assert.ok(!hostHtml.includes('task-body'), 'host page omits duplicate local active task card')
  assert.ok(!hostHtml.includes('role="radiogroup"'), 'host page omits intake control')
  assert.ok(!hostHtml.includes('更换密钥'), 'host page omits pairing controls')
  assert.ok(!hostHtml.includes('style='))

  const settingsManaged = m.layout('settings', richView, remoteLib, 'zh-CN', 'light')
  assert.ok(settingsManaged.includes('更换密钥'))
  assert.ok(settingsManaged.includes('role="radiogroup"'))
  assert.ok(!settingsManaged.includes('新建预设'), 'managed settings hides legacy preset editor')
  assert.ok(!settingsManaged.includes('style='))

  const settingsLegacy = m.layout('settings', richView, lib, 'zh-CN', 'light')
  assert.ok(settingsLegacy.includes('新建预设'), 'legacy settings keeps local preset editor')
  assert.ok(!settingsLegacy.includes('style='))
})

function samplePolicy(){
 const values={name:'privateAlias',jobs:[...m.kinds],hours:null,slots:1,cpuSet:'',numa:'auto',
 threads:18,encodeThreads:0,maxLoad:0,memory:0,timeout:14400,x264:true,x265:true,coordinate:false,
 gpu:false,device:0,preset:'p5',cq:34.5,gpuHold:900,gpuFree:0,gpuWait:0,gpuHours:null,
 disk:'default',quota:128*m.GiB,reserve:20*m.GiB,cacheHours:24,autoClean:true,reuse:true,
 rate:24*m.MiB,range:4*m.MiB,galleryWait:0}
 return {revision:1,values,defaults:values,pending:false,damaged:false,cpuList:'0-17,40-57',maxThreads:36,
 affinity:true,shared:false,coordinator:false,acceleration:false,hardware:[],disks:['default'],heif:true,encoders:['libx264'],filter:false,grant:['encoding'],reason:''}
}
test('policy presets follow available CPUs and custom values survive detection',()=>{
 assert.equal(m.cpuLimit('0-17,40-57',36),36)
 assert.equal(m.cpuLimit('2-9,40',36),9)
 assert.equal(m.cpuLimit('2-9,40',4),4)
 assert.deepEqual(m.preset('balanced',36),{threads:18,encodeThreads:18,maxLoad:75})
 assert.equal(m.preset('eco',1).threads,1)
 assert.equal(m.selectedTier(samplePolicy().values,36),'custom')
 for(const key of m.tiers) assert.equal(m.selectedTier({...samplePolicy().values,...m.preset(key,7)},7),key)
})
test('assessment, automatic compression and mixed legacy types',()=>{
 const jobs=m.updateKinds(['preview'],'automatic_encoding',true)
 assert.deepEqual(jobs,['assessment','automatic_encoding','preview'])
 assert.deepEqual(m.updateKinds(jobs,'assessment',false),['preview'])
 for(const v of [['encoding'],['verification','assessment'],['heif']])assert.equal(m.filterNeeded(v),true)
 for(const v of [[],m.kinds,['preview','heif'],['verification','preview']])assert.equal(m.filterNeeded(v),false)
})
test('three localized tabs keep related controls together with one shared save action', () => {
  const policy = samplePolicy()
  const groups = {
    connection: ['pairConnTitle', 'appearanceTitle', 'policyTasks', 'workHours'],
    performance: ['policyThreads', 'cpuAdvanced', 'gpuPolicy', 'gpuAdvanced'],
    storage: ['diskPolicy', 'policyTraffic', 'inspectCache'],
  }
  assert.deepEqual(m.tabs, Object.keys(groups))
  for (const labels of Object.values(m.words)) {
    const vars = (s) => (s.match(/\{\w+\}/g) || []).sort()
    for (const text of labels) assert.deepEqual(vars(text), vars(labels[0]))
  }
  for (const lang of m.locales) {
    const t = m.translator(lang)
    for (const section of m.tabs) {
      const html = m.layout('settings', { ...view, policy, section, paired: true, pairingSource: 'console' }, { ...lib, remote: true }, lang, 'dark').replaceAll('&amp;', '&')
      assert.equal(html.match(/class="settings-tab(?: active)?"/g)?.length, 3)
      assert.equal(html.match(/class="settings-tab active" aria-pressed="true"/g)?.length, 1)
      assert.equal(html.match(/form="policy-form"/g)?.length, 1)
      assert.ok(html.includes(t('policySave')) && html.includes(t('maintenance')))
      assert.ok(html.includes('hint-tip') && html.includes('role="tooltip"'))
      assert.ok(!html.includes('style=') && !html.includes('undefined'))
      assert.ok(!html.includes(t('probeTitle')) && !html.includes(t('exportChecks')) && !html.includes(t('policyReset')))
      for (const tab of m.tabs) {
        assert.ok(m.words['tab_' + tab] && html.includes(t('tab_' + tab)))
        for (const key of groups[tab]) assert.equal(html.includes(t(key)), tab === section, lang + '/' + section + '/' + key)
      }
      if (section === 'connection') {
        for (const k of m.kinds) assert.ok(html.includes(t(k)))
        assert.ok(html.includes('policy-general-layout') && html.includes('policy-general-top') && html.includes('policy-general-left') && html.includes('settings-appearance-card'))
        assert.ok(html.includes('pair-endpoint'))
      }
      if (section === 'performance') {
        assert.ok(html.includes(t('noGPU')) && html.includes('<fieldset disabled=""'))
        assert.ok(html.includes('policy-split') && !html.includes(t('scheduling')))
        assert.equal(html.match(/<details class="settings-accordion policy-advanced" open=""/g)?.length, 2)
        for (const key of [...m.tiers, 'custom']) assert.ok(html.includes(t('tier_' + key)))
      }
      if (section === 'storage') {
        assert.ok(html.includes('policy-split') && html.includes('policy-inline-card'))
      }
      const damaged = m.layout('settings', { ...view, policy: { ...policy, damaged: true }, section }, lib, lang, 'light')
      assert.ok(damaged.includes(t('policy_damaged')) && damaged.includes(t('maintenance')))
      assert.ok(damaged.includes('settings-save-bar is-problem'))
    }
  }
  const nodeCss = readFileSync(new URL('../src/node.css', import.meta.url), 'utf8')
  assert.ok(nodeCss.includes('.settings-save-bar.is-dirty') && nodeCss.includes('.settings-save-bar.is-problem') && nodeCss.includes('.policy-general-top') && nodeCss.includes('.policy-controls .settings-grid-two') && nodeCss.includes('.settings-appearance-card .settings-field select.language'))
})
test('host shortcuts target the right card and only expand the requested advanced controls', () => {
  const policy = samplePolicy()
  const t = m.translator('zh-CN')
  for (const [section, tab, card, advanced] of [
    ['compute', 'performance', 'policyThreads', 'cpuAdvanced'],
    ['acceleration', 'performance', 'gpuPolicy', 'gpuAdvanced'],
    ['transfer', 'storage', 'policyTraffic', null],
  ]) {
    assert.equal(m.tabFor(section), tab)
    const html = m.layout('settings', { ...view, policy, section }, lib, 'zh-CN', 'light')
    assert.match(html, new RegExp('class="settings-tab active"[^>]*>.*?</svg>' + t('tab_' + tab) + '</button>'))
    assert.ok(html.includes('tabindex="-1" aria-label="' + t(card) + '"'))
    const opened = [...html.matchAll(/<details[^>]* open=""[^>]*>(.*?)<\/summary>/g)]
    assert.equal(opened.length, advanced ? 2 : 0)
    if (advanced) assert.ok(opened.some((item) => item[1].includes(t(advanced))))
  }
  const shared = { ...policy, shared: true, coordinator: true, acceleration: true, values: { ...policy.values, coordinate: true, gpu: true } }
  const html = m.layout('settings', { ...view, section: 'performance', policy: shared }, lib, 'zh-CN', 'light')
  assert.ok(html.includes('NUMA 1') && !html.includes(t('processCpu')))
  for (const k of ['gpuQuality', 'gpuHours', 'minVRAM', 'busyWait']) assert.ok(html.includes(t(k)))
})
test('maintenance keeps five checks, diagnostic export and a separate reset confirmation', () => {
  const policy = samplePolicy()
  for (const lang of m.locales) {
    const t = m.translator(lang)
    const html = m.maintenance(policy, lang).replaceAll('&amp;', '&')
    assert.ok(html.includes('<dialog aria-label="' + t('maintenance') + '"'))
    for (const k of ['server', 'disk', 'tools', 'encoders', 'gpu']) assert.ok(html.includes(t('probe_' + k)))
    assert.ok(html.includes(t('gpuOff')) && html.includes(t('exportChecks')) && html.includes(t('runAllProbes')))
    assert.ok(html.includes('aria-haspopup="dialog">' + t('policyReset')))
    assert.ok(!html.includes(t('resetConfirm')) && !html.includes(t('clearCache')) && !html.includes('style='))
    const pending = m.maintenance({ ...policy, pending: true }, lang, { stale: true })
    assert.ok(pending.includes(t('policyPending')))
    assert.equal(pending.match(/<button type="button" class="button" disabled="" aria-label=/g)?.length, policy.values.gpu ? 5 : 4)
    assert.equal(pending.match(/<button type="button" class="primary" disabled="">/g)?.length, 1)
    assert.ok(pending.includes('aria-haspopup="dialog" disabled=""'))
    const report = { revision: policy.revision, results: { server: false, tools: true }, details: { tools: 'ffmpeg' } }
    const failed = m.maintenance(policy, lang, { report, error: 'offline' })
    assert.ok(failed.includes(t('probeFailed')) && failed.includes(t('probePassed')) && failed.includes('ffmpeg'))
    assert.equal(failed.split('>' + t('runProbe') + '</button>').length - 1, policy.values.gpu ? 3 : 2)
    const all = m.maintenance(policy, lang, { report: { ...report, results: {server:true, tools:true, disk:true, encoders:false, gpu:true} } })
    assert.ok(!all.includes('>' + t('runProbe') + '</button>') && all.includes(t('runAllProbes')))
    assert.ok(failed.includes('role="alert"') && failed.includes(t('offline')))
  }
  const nodeCss = readFileSync(new URL('../src/node.css', import.meta.url), 'utf8')
  assert.ok(nodeCss.includes('position: fixed') && nodeCss.includes('.settings-page:has(.settings-save-bar)') && nodeCss.includes('.hint-tip-bubble'))
})
test('diagnostic export is an allowlist with no host or credential details',()=>{
 const policy=samplePolicy()
 const sensitive='secret-identifier'
 policy.values.disk=sensitive
 policy.hardware=[{name:sensitive}]
 policy.serverURL='https://invalid.example/'
 policy.values.credential=sensitive
 const report=m.diagnostic(policy,{tools:true})
 assert.equal(report.checks.tools,true)
 assert.doesNotMatch(JSON.stringify(report),/secret-identifier|privateAlias|invalid\.example/)
})
test('dashboard uses full summary counts instead of truncated recent history', () => {
 const manyHistory = Array.from({ length: 6 }, (_, i) => ({ ...row, key: 'h-' + i, state: 'input_failed', readback: false }))
 const fullHtml = m.layout('dashboard', { ...view, running: [], history: [row, ...manyHistory] }, lib, 'zh-CN', 'light')
 assert.ok(fullHtml.includes('<div class="dash-stat-box is-attention"><span>异常 / 待核查</span><strong>6</strong></div>'))
 assert.ok(fullHtml.includes('<div class="dash-stat-box is-done"><span>已完成</span><strong>1</strong></div>'))
 const summaryHtml = m.layout('dashboard', { ...view, running: [], history: [row], summary: { total: 10, running: 1, attention: 8, completed: 1 } }, lib, 'zh-CN', 'light')
 assert.ok(summaryHtml.includes('<div class="dash-stat-box is-running"><span>进行中</span><strong>1</strong></div>'))
 assert.ok(summaryHtml.includes('<div class="dash-stat-box is-attention"><span>异常 / 待核查</span><strong>8</strong></div>'))
 assert.ok(summaryHtml.includes('<div class="dash-stat-box is-done"><span>已完成</span><strong>1</strong></div>'))
})
test('0.3.0: readable node_id pairing, tier overrides, form validation and Linux direct GPU mode', () => {
 const secretKey = 'k'.repeat(40)
 for (const nodeId of ['linux-120', 'office_mac.01', '9'.repeat(32)]) {
  const encoded = Buffer.from(JSON.stringify({ url: 'https://nas.example/nfm', node_id: nodeId, key: secretKey }), 'utf8').toString('base64url')
  const parsed = m.parsePairingUri('nfm-worker://pair?v=1&data=' + encoded)
  assert.equal(parsed.ok, true, nodeId)
  assert.equal(parsed.preview.nodeId, nodeId)
 }
 for (const badId of ['A', '-bad', 'has space', 'a/b']) {
  const encoded = Buffer.from(JSON.stringify({ url: 'https://nas.example/nfm', node_id: badId, key: secretKey }), 'utf8').toString('base64url')
  assert.equal(m.parsePairingUri('nfm-worker://pair?v=1&data=' + encoded).ok, false, badId)
 }
 assert.deepEqual(m.allTiers, ['eco', 'balanced', 'performance', 'custom'])
 assert.deepEqual(m.resolveTierPreset('balanced', 80, { balanced: { threads: 30, encodeThreads: 24, maxLoad: 60 } }), { threads: 30, encodeThreads: 24, maxLoad: 60 })
 const t = m.translator('zh-CN')
 const policy = samplePolicy()
 const res = m.validatePolicyForm(policy, { ...policy.values, name: '  ', maxLoad: 120, gpu: true, cq: 0 }, false, t)
 assert.ok(res.errors.name && res.errors.maxLoad && res.errors.cq && res.summary)
 const directGpu = { ...policy, shared: false, coordinator: false, acceleration: true, values: { ...policy.values, gpu: true } }
 const html = m.layout('settings', { ...view, section: 'performance', policy: directGpu }, lib, 'zh-CN', 'light')
 assert.ok(html.includes(t('gpuModeDirect')) && html.includes(t('gpuDirectHint')))
 assert.ok(!html.includes(t('holdLimit')) && !html.includes(t('busyWait')))
 assert.ok(m.maintenance(directGpu,'zh-CN').includes(t('gpuGrantRequired')))
 assert.ok(!html.includes('<fieldset disabled=""'))
})

test('history includes the same daily number as the Server and searches both labels', () => {
  const media = { ...row, taskNumber: 'M1224001-2026' }
  const index = { ...row, key: 'two', taskNumber: 'I1224002-2026', kind: 'preview' }
  const html = m.layout('history', { ...view, history: [media, index] }, lib, 'zh-HK', 'light')
  assert.ok(html.includes('12月24日 媒體工作1') && html.includes('12月24日 索引工作2'))
  for (const q of ['12/24 Task 1', '12/24 Media task 1', 'M1224001-2026']) {
    assert.deepEqual(m.filterHistory([media,index],q,'','',0,0,m.translator('en')),[media])
  }
})

test('Linux maintenance only offers installation with a verified manifest', () => {
  for (const lang of m.locales) {
    const t=m.translator(lang)
    const html=m.maintenance(samplePolicy(), lang, {lang,update:{status:'available',version:'0.3.0',build:3,current:'0.3.0',currentBuild:'2',
      channel:'internal',file:'linux.tar.gz',sizeBytes:512,sha256:'1'.repeat(64),notes:{[lang]:'test text'}}})
    assert.ok(html.includes(t('updateCheck')) && html.includes('test text') && html.includes('linux.tar.gz'))
    assert.ok(html.includes(t('updateLinux')) && !html.includes(t('updateDownload')))
    const auto=m.maintenance(samplePolicy(),lang,{lang,install:()=>{},installation:{phase:'idle',busy:true},update:{status:'available',version:'0.3.3',build:1,current:'0.3.1',currentBuild:'4',auto:true,sizeBytes:64,notes:{en:'test'}}})
    assert.ok(auto.includes(t('installLater')) && !auto.includes(t('updateLinux')))
  }
})

test('local review and deletion keep original evidence and exclude pending recovery', () => {
  const r = { ...row, key: 'k', ended: 10, reviewed: 11, state: 'failed', taskNumber: 'M1224001-2026', readback: false }
  assert.deepEqual(m.editable([r,{...r,protected:true},{...r,state:'running'}]),[{key:'k',ended:10,reviewed:11}])
  assert.equal(m.matchesGroup(r,'attention'),false)
  assert.equal(m.matchesGroup(r,'completed'),true)
  assert.equal(m.matchesGroup(r,'checked'),false)
  assert.equal(m.filterHistory([r],r.taskNumber,'failed','',0,12).length,0)
  assert.equal(m.filterHistory([r],'','reviewedLocal','',0,12).length,1)
})
