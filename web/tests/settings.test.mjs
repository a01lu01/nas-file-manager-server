import { test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { build } from 'esbuild';

const entry = [
  "import React from 'react';",
  "import { renderToStaticMarkup } from 'react-dom/server';",
  "import { translator } from './src/i18n';",
  "import { ShareAddressHero } from './src/settings/ShareAddressHero';",
  "import { StorageSection } from './src/settings/StorageSection';",
  "import { GalleriesSection } from './src/settings/GalleriesSection';",
  "import { MonitoringVideoSection } from './src/settings/MonitoringVideoSection';",
  "import { MediaSection } from './src/settings/MediaSection';",
  "import { HistoryRun } from './src/MediaStorage';",
  "export function renderRun(language, props){return renderToStaticMarkup(React.createElement(HistoryRun,{...props,t:translator(language)}))}",
  "export * from './src/settings/settings-model';",
  "export * from './src/settings/media-plan';",
  "export * from './src/media-center-model';",
  "import {NodePanel,NodeList,TaskList,MediaOverview} from './src/MediaCenter';",
  "export function renderDashboard(view,language,props){return renderToStaticMarkup(React.createElement({NodeList,TaskList,MediaOverview}[view],{...props,t:translator(language)}))}",
  "export function renderNode(language,n){return renderToStaticMarkup(React.createElement(NodePanel,{n,t:translator(language)}))}",
  "export { translator };",
  "export function renderShareHero(language, props) {",
  "  return renderToStaticMarkup(React.createElement(ShareAddressHero, { ...props, t: translator(language) }));",
  "}",
  "export function renderStorage(language, props) {",
  "  return renderToStaticMarkup(React.createElement(StorageSection, { ...props, t: translator(language) }));",
  "}",
  "export function renderGalleries(language, props) {",
  "  return renderToStaticMarkup(React.createElement(GalleriesSection, { ...props, t: translator(language) }));",
  "}",
  "export function renderMonitoring(language, props) {",
  "  return renderToStaticMarkup(React.createElement(MonitoringVideoSection, { ...props, t: translator(language) }));",
  "}",
  "export function renderMedia(language, props) {",
  "  return renderToStaticMarkup(React.createElement(MediaSection, { ...props, t: translator(language) }));",
  "}",
].join('\n');

const built = await build({
  stdin: { contents: entry, resolveDir: fileURLToPath(new URL('..', import.meta.url)), loader: 'tsx' },
  bundle: true,
  write: false,
  format: 'esm',
  platform: 'browser',
  define: { 'process.env.NODE_ENV': '"production"' },
});

const loaded = await import('data:text/javascript;base64,' + Buffer.from(built.outputFiles[0].text).toString('base64'));
const {
  availableSections,
  buildSavePayload,
  dirtySummary,
  effectiveSettings,
  registrationSummary,
  renderGalleries,
  renderMedia,
  renderMonitoring,
  renderShareHero,
  renderStorage,
  translator,
  validateSettings,
} = loaded;

const languages = ['en', 'zh-CN', 'zh-HK'];

function sampleConfig(overrides = {}) {
  return {
    revision: 'rev-1',
    needs_restart: false,
    account_management: true,
    settings: {
      share_base_url: 'https://nas.example.test/nfm-dev/',
    },
    share_address: {
      candidate: 'https://nas.example.test/nfm-dev/',
      active: 'https://nas.example.test/nfm-dev/',
    },
    volumes: [
      { id: 'volume1', label: '/volume1', locations: [{ root_id: 'root-a', path: 'TeamA' }] },
    ],
    galleries: [
      { id: 'gal-1', label: 'Photos', root_id: 'root-a', directory: 'Album' },
    ],
    watches: [
      { mount_id: 'mnt-1', directory: 'recordings' },
    ],
    roots: [
      { id: 'root-a', label: 'Teaching Root' },
      { id: 'root-b', label: 'Media Root' },
    ],
    monitor_mounts: [
      { id: 'mnt-1', root_id: 'root-a', prefix: 'Classes' },
    ],
    media_defaults: {
      'root-a': 'manual',
    },
    registration_defaults: {
      'root-a': {
        output_suffixes: ['.compressed.mp4'],
        output_directories: [{ source_directory: 'raw', output_directory: 'out' }],
        automatic_replacements: [],
      },
    },
    ...overrides,
  };
}

test('all new settings and nas account keys are localized in three languages', () => {
  const keys = [
    'save',
    'settingsNavStorage',
    'settingsNavStorageDesc',
    'settingsNavGalleries',
    'settingsNavGalleriesDesc',
    'settingsNavMonitoring',
    'settingsNavMonitoringDesc',
    'settingsNavMedia',
    'settingsNavMediaDesc',
    'settingsNavAccounts',
    'settingsNavAccountsDesc',
    'settingsAppliesRestart',
    'settingsAppliesImmediate',
    'settingsUnsavedCount',
    'settingsDiscard',
    'settingsFieldRequired',
    'settingsEmptyVolumes',
    'settingsEmptyGalleries',
    'settingsEmptyWatches',
    'settingsLocationsTitle',
    'settingsBrowseFolders',
    'settingsSelectFolder',
    'settingsNoFolders',
    'settingsFolderScoped',
    'settingsFolderUnavailable',
    'settingsFolderOverlap',
    'settingsFolderReadOnly',
    'settingsWatchScope',
    'settingsWatchMountFirst',
    'settingsWatchEntire',
    'settingsWatchJobs',
    'settingsWatchFinalize',
    'settingsWatchMedia',
    'settingsWatchSource',
    'settingsWatchRunning',
    'settingsWatchNotReady',
    'settingsWatchPending',
    'settingsWatchCheckMount',
    'settingsWatchApply',
    'settingsRemoveWatch',
    'settingsWatchSourceMissing',
    'settingsWatchEmptyFlags',
    'invalid_storage_watch',
    'settingsGalleryScanBlocked',
    'settingsGalleryUntitled',
    'settingsMediaHint',
    'settingsMediaAutoDesc',
    'settingsMediaManualDesc',
    'settingsRuleLimit',
    'settingsSummarySuffixes',
    'settingsSuffixGlobal',
    'settingsSuffixExample',
    'settingsSuffixExact',
    'settingsCrossRules',
    'settingsRecordingScope',
    'settingsRelativeFolders',
    'settingsManualMatchHint',
    'settingsAutomaticMatchHint',
    'settingsSummaryManual',
    'settingsSummaryAuto',
    'settingsAccountsHint',
    'settingsSharesHint',
    'settingsManagePermissions',
    'settingsSearchAccounts',
  ];

  for (const language of languages) {
    const t = translator(language);
    const fallback = t('__missing_key__');
    for (const key of keys) {
      assert.notEqual(t(key), fallback, `Missing ${key} for ${language}`);
    }
  }
});

test('availableSections toggles media and accounts based on backend capabilities', () => {
  assert.deepEqual(availableSections(sampleConfig()), [
    'storage',
    'galleries',
    'monitoring',
    'media',
    'accounts',
  ]);
  assert.deepEqual(
    availableSections(sampleConfig({ media_defaults: {}, account_management: false })),
    ['storage', 'galleries', 'monitoring'],
  );
});

test('dirtySummary detects changes per section and resets when reverted', () => {
  const config = sampleConfig();
  assert.deepEqual(dirtySummary(config, {}), {
    sections: [],
    count: 0,
    hasChanges: false,
    galleryEdited: false,
  });

  const editedVolumes = dirtySummary(config, {
    volumes: [{ id: 'volume1', label: '/volume1', locations: [{ root_id: 'root-a', path: 'TeamB' }] }],
  });
  assert.deepEqual(editedVolumes, {
    sections: ['storage'],
    count: 1,
    hasChanges: true,
    galleryEdited: false,
  });

  // Reverting back to the baseline value should clear dirty state.
  const revertedVolumes = dirtySummary(config, {
    volumes: [{ id: 'volume1', label: '/volume1', locations: [{ root_id: 'root-a', path: 'TeamA' }] }],
  });
  assert.equal(revertedVolumes.hasChanges, false);

  const multi = dirtySummary(config, {
    share_base_url: 'https://cdn.example.test/nfm-dev/',
    galleries: [],
    dispatch: { 'root-a': 'automatic' },
  });
  assert.deepEqual(multi.sections, ['storage', 'galleries', 'media']);
  assert.equal(multi.count, 3);
  assert.equal(multi.galleryEdited, true);
});

test('buildSavePayload preserves untouched fields and keeps explicit empty share_base_url', () => {
  const config = sampleConfig();
  const payload = buildSavePayload(config, { share_base_url: '' });
  assert.equal(payload.share_base_url, '');
  assert.equal(payload.volumes, undefined);
  assert.equal(payload.galleries, undefined);
  assert.equal(payload.watches, undefined);

  const withReg = buildSavePayload(config, {
    registration: {
      'root-a': {
        output_suffixes: ['.mp4'],
        output_directories: [],
        automatic_replacements: [{ source_directory: 'a', output_directory: 'b' }],
      },
    },
  });
  assert.deepEqual(withReg.registration['root-a'], {
    output_suffixes: ['.mp4'],
    output_directories: [],
    automatic_replacements: [{ source_directory: 'a', output_directory: 'b' }],
  });
});

test('validateSettings performs cross-section validation and allows valid empty subpaths', () => {
  const config = sampleConfig();

  // Valid empty location.path and gallery.directory
  assert.equal(
    validateSettings(config, {
      volumes: [{ id: 'v1', label: '/volume1', locations: [{ root_id: 'root-a', path: '' }] }],
      galleries: [{ id: 'g1', label: 'Photos', root_id: 'root-a', directory: '' }],
    }),
    null,
  );

  // Invalid non-HTTPS share URL
  assert.deepEqual(validateSettings(config, { share_base_url: 'http://nas.local/nfm' }), {
    section: 'storage',
    fieldId: 'share-base-url',
    messageKey: 'invalid_share_address',
  });

  // Missing volume location root
  assert.deepEqual(
    validateSettings(config, {
      volumes: [{ id: 'v1', label: '/volume1', locations: [{ root_id: '', path: '' }] }],
    }),
    { section: 'storage', fieldId: 'volume-0-loc-0-root', messageKey: 'settingsFieldRequired' },
  );

  // Missing gallery root
  assert.deepEqual(
    validateSettings(config, {
      galleries: [{ id: 'g1', label: 'Photos', root_id: '', directory: '' }],
    }),
    { section: 'galleries', fieldId: 'gallery-0-root', messageKey: 'settingsFieldRequired' },
  );

  // Missing watch mount
  assert.deepEqual(
    validateSettings(config, {
      watches: [{ mount_id: '', directory: 'sub' }],
    }),
    { section: 'monitoring', fieldId: 'watch-0-mount', messageKey: 'settingsFieldRequired' },
  );

  // Missing registration suffix and rule output directory
  assert.deepEqual(
    validateSettings(config, {
      registration: { 'root-a': { output_suffixes: [''] } },
    }),
    { section: 'monitoring', fieldId: 'reg-root-a-suffix-0', messageKey: 'settingsFieldRequired' },
  );
  assert.deepEqual(
    validateSettings(config, {
      registration: {
        'root-a': {
          output_suffixes: ['.mp4'],
          automatic_replacements: [{ source_directory: 'src', output_directory: ' ' }],
        },
      },
    }),
    { section: 'monitoring', fieldId: 'reg-root-a-automatic_replacements-0-out', messageKey: 'settingsFieldRequired' },
  );
});

test('all section components render localized markup without errors', () => {
  const config = sampleConfig();
  const values = effectiveSettings(config, {});
  assert.deepEqual(registrationSummary(values.registration['root-a']), {
    suffixes: 1,
    manual: 1,
    automatic: 0,
  });

  assert.equal(translator('zh-CN')('settingsNavStorage'), '存储挂载');
  assert.equal(translator('zh-HK')('settingsNavStorage'), '儲存掛載');
  assert.equal(translator('en')('settingsNavStorage'), 'Storage Mounts');

  for (const language of languages) {
    const t = translator(language);
    const heroHtml = renderShareHero(language, {
      activeAddress: config.share_address.active,
      candidateAddress: config.share_address.candidate,
      value: values.shareBaseUrl,
      busy: false,
      onChange() {},
      onReset() {},
      onSubmit() {},
    });
    assert.ok(
      heroHtml.includes(t('settingsShareAddress')) &&
        heroHtml.includes(t('settingsShareAddressActive')) &&
        heroHtml.includes(t('settingsShareAddressReset')) &&
        heroHtml.includes('data-field-id="share-base-url"'),
    );

    const storageHtml = renderStorage(language, {
      config,
      volumes: values.volumes,
      busy: false,
      onChangeVolumes() {},
    });
    assert.ok(!storageHtml.includes(t('settingsShareAddress')) && storageHtml.includes(t('settingsAddVolume')));

    const galleriesHtml = renderGalleries(language, {
      config,
      galleries: values.galleries,
      busy: false,
      scanDisabled: false,
      scanningId: '',
      scanFeedback: null,
      onChangeGalleries() {},
      onScanGallery() {},
    });
    assert.ok(galleriesHtml.includes(t('settingsGalleries')) && galleriesHtml.includes(t('galleryScan')));

    const monitoringHtml = renderMonitoring(language, {
      config,
      watches: values.watches,
      registration: values.registration,
      busy: false,
      onChangeWatches() {},
      onChangeRegistration() {},
    });
    assert.ok(monitoringHtml.includes(t('settingsWatches')) && monitoringHtml.includes('Teaching Root'));

    const mediaHtml = renderMedia(language, {
      config,
      dispatch: values.dispatch,
      busy: false,
      onChangeDispatch() {},
    });
    assert.ok(mediaHtml.includes(t('settingsMedia')) && mediaHtml.includes('role="switch"'));
  }
});

test('volume choices show only this volume, preserve scoped roots and prefill relative source paths', () => {
  const config = sampleConfig({
    roots: [
      {id: 'root-a', label: '原位置', path: '教学部', volume_id: 'volume1'},
      {id: 'pilot', label: '受限位置', path: 'docker/测试目录', volume_id: 'volume1'},
      {id: 'other', label: '其他卷', volume_id: 'volume2'},
      {id: 'local', label: 'API 位置'},
    ],
    volume_folders: {volume1: [
      {id: 'root-a', path: '教学部'},
      {id: 'dsm-folder-1', path: '课程资料'},
      {id: 'dsm-folder-2', path: 'docker', scoped: true},
    ], volume2: [{id: 'other', path: '其他卷'}]},
  });
  const choices = loaded.locationChoices(config, 'volume1');
  assert.deepEqual(choices.map(c => c.id).sort(), ['dsm-folder-1', 'dsm-folder-2', 'pilot', 'root-a']);
  const pick = (id, child) => loaded.chooseLocation(choices.find(c => c.id === id), child);
  assert.equal(pick('root-a').path, '教学部');
  assert.equal(config.volumes[0].locations[0].path, 'TeamA');
  assert.equal(pick('pilot').path, 'docker/测试目录');
  assert.equal(pick('dsm-folder-2').root_id, '');
  const a = pick('dsm-folder-1', '培训课/中文 A');
  const b = pick('dsm-folder-1', '培训课/中文 B');
  assert.equal(a.path, '课程资料/培训课/中文 A');
  a.path = '自定义/别名';
  const volumes = [{...config.volumes[0], locations: [a, b]}];
  assert.equal(validateSettings(config, {volumes}), null);
  assert.deepEqual(buildSavePayload(config, {volumes}).volumes, volumes);
  for (const language of languages) {
    const html = renderStorage(language, {config, volumes, busy: false, onChangeVolumes() {}});
    assert.match(html, /课程资料\/培训课\/中文 A/);
    assert.match(html, /自定义\/别名/);
    assert.doesNotMatch(html, /其他卷|API 位置/);
    assert.ok(html.includes(translator(language)('settingsBrowseFolders')));
  }
  volumes[0].locations.push({...pick('dsm-folder-1', '培训课'), path: '新别名'});
  assert.equal(validateSettings(config, {volumes}).messageKey, 'settingsFolderOverlap');
  volumes[0].locations = [a, {...b, path: '自定义'}];
  assert.equal(validateSettings(config, {volumes}).messageKey, 'settingsFolderOverlap');
  volumes[0].locations = [{...a, path: '../课程'}];
  assert.equal(validateSettings(config, {volumes}).messageKey, 'invalid_path');
});

test('legacy roots still work without a share index and unavailable locations keep their saved names', () => {
  const config = sampleConfig();
  const choices = loaded.locationChoices(config, 'volume1');
  assert.equal(choices.length, 2);
  assert.equal(loaded.chooseLocation(choices[0]).path, 'TeamA');
  assert.equal(loaded.chooseLocation(choices[1]).path, 'Media Root');
  const volumes = [{...config.volumes[0], locations: [{root_id: 'offline', path: '旧目录'}]}];
  const html = renderStorage('zh-CN', {config, volumes, busy: false, onChangeVolumes() {}});
  assert.match(html, /文件夹不可用 · 旧目录/);
  assert.deepEqual(buildSavePayload(config, {volumes}).volumes, volumes);
});

test('storage watches select mounted sources, follow a display rename and round trip toggles', () => {
  const config = sampleConfig({
    volume_folders: { volume1: [
      {id: 'root-a', path: '培训', watchable: true},
      {id: 'root-b', path: '未挂载', watchable: true},
      {id: 'system', path: 'docker', scoped: true},
    ] },
    storage_policy: { active: null },
  });
  const volumes = [{...config.volumes[0], locations: [{root_id:'root-a', path:'展示名', directory:'英语'}]}];
  const locs = loaded.watchLocations(config, volumes);
  assert.equal(locs.length, 1);
  assert.equal(locs[0].choice.label, '/volume1/展示名');
  assert.equal(locs[0].choice.path, '培训/英语');
  const watch = {...locs[0].source, directory:'2026', jobs:true, finalize:true, media:false};
  const edited = {volumes, storage_watches:[watch]};
  assert.equal(validateSettings(config,edited), null);
  assert.equal(dirtySummary(config,edited).sections.includes('monitoring'), true);
  assert.deepEqual(buildSavePayload(config,edited).storage_watches,[watch]);
  volumes[0].locations[0].path='业务/培训';
  assert.equal(validateSettings(config,edited), null);
  assert.equal(validateSettings(config,{...edited,storage_watches:[watch,{...watch,directory:'2026/子'}]}).messageKey,'settingsFolderOverlap');
  assert.equal(validateSettings(config,{...edited,storage_watches:[{...watch,directory:'../出界'}]}).messageKey,'invalid_path');
  assert.equal(validateSettings(config,{...edited,storage_watches:[{...watch,finalize:false,jobs:false}]}).messageKey,'settingsWatchEmptyFlags');
  config.settings.storage_watches=[watch];
  assert.equal(validateSettings(config,{volumes:[]}).messageKey,'settingsWatchSourceMissing');
  assert.deepEqual(buildSavePayload(config,{storage_watches:[]}).storage_watches, []);
  config.storage_policy.active = [{...watch, active_jobs:true, active_finalize:false, active_media:false}];
  assert.equal(loaded.activeWatch(config,{...watch, directory:'别处'}), undefined);
  for (const language of languages) {
    const html = renderMonitoring(language, {config,volumes,storageWatches:[watch],watches:config.watches,
      registration:{},busy:false,onChangeStorageWatches(){},onChangeWatches(){},onChangeRegistration(){}});
    const t=translator(language);
    assert.ok(html.includes('/volume1/业务/培训') && html.includes('培训/英语/2026'));
    assert.ok(html.includes(t('settingsWatchNotReady')) && html.includes(t('settingsWatchRunning')));
    assert.ok(!html.includes('未挂载') && !html.includes('mnt-1') && !html.includes('docker'));
  }
});

test('watch coverage explains access and quota separately and tracks the media subdirectory', () => {
  const w = { volume_id:'volume1', root_id:'root', directory:'courses', media:true, jobs:true, finalize:true };
  assert.equal(loaded.overlaps('courses','courses/2026'),true);
  assert.equal(loaded.overlaps('courses','coursesABC'),false);
  assert.equal(loaded.watchReason('watch_total_limit'),'watchTotalLimit');
  assert.equal(loaded.watchReason('write_denied'),'watchWriteDenied');
  assert.equal(loaded.watchReason('watch_system_limit'),'watchSysLimit');
  assert.equal(loaded.activeWatch({storage_policy:{active:[w]}},{...w,media_directory:'2026'}),undefined);
});

test('media center uses separate heartbeat status, intake and exact revision checks',()=>{
  const p={name:'course-avc',revision:'a'.repeat(64)};
  const node={principal:'server-worker',online:true,available:true,
    policy:{state:'ready',mode:'managed',roots:['test'],allow:['verification','encoding'],node_id:'node'},
    snapshot:{received_ms:1234,report:{system:{available:300,ram:1000,adapters:[{name:'GPU',index:0,load:10}]},profiles:[p],name:'<server>',slots:1,free_slots:1,intake:'auto'}}};
  assert.equal(loaded.nodeState(node),'mcFree');
  assert.equal(loaded.nodeState({...node,online:false}),'mcOffline');
  assert.equal(loaded.nodeState({...node,policy:{...node.policy,state:'paused'}}),'mcPaused');
  assert.equal(loaded.nodeState({...node,policy:{mode:'legacy'}}),'mcLegacy');
  const task={root:'test',kind:'encoding',profile:p};
  assert.equal(loaded.waitingReason(task,{nodes:[node]}),'mcWaiting');
  assert.equal(loaded.waitingReason({...task,profile:{...p,revision:'b'.repeat(64)}},{nodes:[node]}),'mcNoProfile');
  assert.equal(loaded.waitingReason({...task,root:'other'},{nodes:[node]}),'mcNoNode');
  for(const lang of ['en','zh-CN','zh-HK']){
    const html=loaded.renderNode(lang,node);
    assert.match(html,/&lt;server&gt;/);
    assert.match(html,/GPU 0/);
    assert.match(html,/stroke-dasharray="10 100"/);
    const withLimits = structuredClone(node);
    withLimits.snapshot.report.system.limits={cpus:'1-3', milliCpu:1500, memoryBytes:2**30, remainingBytes:0};
    const constrained=loaded.renderNode(lang,withLimits);
    assert.ok(constrained.includes('CPU 1.5 (1-3)') && constrained.includes(loaded.translator(lang)('mcProcessBudget')));
    assert.doesNotMatch(constrained, /GiB|剩余内存|剩餘記憶體|Remaining memory/);
    assert.doesNotMatch(html,/NaN|undefined/);
    assert.ok(html.includes(loaded.translator(lang)('mcFree')));
  }
});

test('node host memory reports occupied percent and matching meter, with no meter for missing samples', () => {
  const gib = 2 ** 30;
  function render(lang, ram, available) {
    return loaded.renderNode(lang, {
      principal: 'worker', online: true, available: true,
      policy: { state: 'ready', mode: 'managed', node_id: 'node' },
      snapshot: { received_ms: 1234, report: { system: { ram, available }, slots: 1, free_slots: 1, intake: 'auto' } },
    });
  }
  for (const [lang, label] of [['zh-CN', '内存'], ['zh-HK', '記憶體'], ['en', 'Memory']]) {
    const html = render(lang, 125 * gib, 107 * gib);
    assert.ok(html.includes(label + '</dt><dd>14%</dd>'));
    assert.match(html, /stroke-dasharray="14\.4 100"/);
    assert.doesNotMatch(html, /107 GiB|86%/);
  }
  for (const [available, usage] of [[0, 100], [100, 0]]) {
    const html = render('en', 100, available);
    assert.ok(html.includes('Memory</dt><dd>' + usage + '%</dd>'));
    assert.ok(html.includes('stroke-dasharray="' + usage + ' 100"'));
  }
  for (const [ram, available] of [[0, 0], [100, -1], [100, 101], [100, null], [100, undefined], [NaN, 1], [Infinity, 1]]) {
    const html = render('en', ram, available);
    assert.ok(html.includes('Memory</dt><dd>—</dd>'));
    assert.doesNotMatch(html, /mc-meter|NaN|Infinity/);
  }
});

test('host resources show only usage percentages, including per-device VRAM', () => {
  const gib = 2 ** 30;
  const system = {
    cpu: 31, ram: 125 * gib, available: 107 * gib,
    adapters: [{ name: 'Device', index: 0, load: 25, used: 3 * gib, total: 8 * gib }],
    limits: { memoryBytes: 2 * gib, remainingBytes: gib },
  };
  const node = {
    principal: 'worker', online: true, available: true, policy: { state: 'ready', mode: 'managed' },
    snapshot: { received_ms: 1234, report: { system, slots: 1, free_slots: 1, intake: 'auto' } },
  };
  for (const lang of ['zh-CN', 'zh-HK', 'en']) {
    const t = translator(lang);
    const html = loaded.renderNode(lang, node);
    const host = html.split('class="mc-metrics">')[1].split('</dl>')[0];
    const metrics = [...host.matchAll(/([^<>]+)<\/dt><dd>([^<]+)<\/dd>/g)].map((m) => m.slice(1));
    assert.deepEqual(metrics, [['CPU', '31%'], ['GPU', '25%'], [t('mcMemory'), '14%'], [t('mcVram'), '38%']]);
    assert.match(host, /stroke-dasharray="37\.5 100"/);
    assert.doesNotMatch(html, /GiB|mc-process/);
  }
  system.adapters.push({ index: 1, name: 'Other', load: 0, used: 0, total: 0 });
  const multiple = loaded.renderNode('en', node);
  assert.ok(multiple.includes('GPU 1</dt><dd>0%</dd>'));
  assert.ok(multiple.includes('GPU memory 1</dt><dd>—</dd>'));
  assert.ok(multiple.includes('GPU memory 0</dt><dd>38%</dd>'));
});

test('enabling automatic encoding requires assessment, new profiles survive unrelated settings edits',()=>{
  const enabled=loaded.nextAllow([], 'automatic_encoding',true);
  assert.ok(enabled.includes('assessment'));
  assert.deepEqual(loaded.nextAllow(enabled,'assessment',false),[]);
  const cfg=sampleConfig();
  const old={name:'class',revision:'a'.repeat(64)};
  cfg.settings.media_profiles={root:old};
  assert.deepEqual(buildSavePayload(cfg,{}).media_profiles,{root:old});
  assert.equal(dirtySummary(cfg,{media_profiles:{root:{...old,revision:'b'.repeat(64)}}}).sections.includes('media'),true);
});

test('batch selection is capped, isolated and never removes a previous watch',()=>{
 const cfg=sampleConfig();
 const volumes=[{id:'volume1',label:'NAS',locations:[{root_id:'share',path:'alias',directory:'base'}]}];
 cfg.storage_policy={active:[]};
 cfg.volume_folders={volume1:[{id:'share',path:'real',watchable:true}]};
 const [place]=loaded.watchLocations(cfg,volumes);
 assert.equal(place.choice.path,'real/base');
 assert.equal(place.choice.label,'NAS/alias');
 const list=Array.from({length:128},(_,i)=>({...place.source,directory:'course/'+i,jobs:true,media:false,finalize:false}));
 assert.equal(loaded.withWatches(cfg,volumes,list.slice(0,120),list.slice(120))?.length,128);
 assert.equal(loaded.withWatches(cfg,volumes,list,[{...list[0],directory:'other'}]),null);
 assert.equal(loaded.withWatches(cfg,volumes,[list[0]],[{...list[0],directory:'course/0/sub'}]),null);
 assert.equal(loaded.withWatches(cfg,volumes,[],[{...list[0],media:true,media_directory:'../bad'}]),null);
 assert.equal(loaded.withWatches(cfg,volumes,[],[{...list[0],jobs:false}]),null);
 assert.equal(list[0].directory,'course/0');
});

test('editing existing presets preserves absent limits and never restores defaults',()=>{
  const original={encoder:'libx264',crf:0,threads:2,preset:'fast'};
  const edited=loaded.editablePreset({settings:original});
  assert.equal('threads' in edited, false);
  assert.deepEqual(edited,{encoder:'libx264',crf:0,preset:'fast',max_fps:0,max_short_edge:0,keyframe_interval_seconds:0});
  assert.equal(loaded.editablePreset().max_fps,30);
  assert.equal(loaded.editablePreset({settings:{...original,max_fps:24}}).max_fps,24);
});

test('mapped locations and watches share a searchable, expandable layout with per-feature status', () => {
  const config = sampleConfig({
    volume_folders: { volume1: [{ id: 'root-a', path: 'Courses', watchable: true }] },
    storage_policy: { active: [] },
  });
  const volumes = [{ ...config.volumes[0], locations: [{root_id:'root-a', path:'Campus'}] }];
  const source = loaded.watchLocations(config, volumes)[0].source;
  const watches = ['a','b'].map(directory => ({...source,directory,jobs:true,media:true,finalize:true}));
  config.settings.storage_watches = watches;
  config.storage_policy.active = [
    {...watches[0],active_jobs:true,active_finalize:false,finalize_reason:'write_denied',active_media:true},
    {...watches[1],active_jobs:true,active_finalize:true,active_media:false,media_reason:'watch_limit',watch_count:12,watch_limit:12},
  ];
  for (const lang of languages) {
    const t = translator(lang);
    const loc = renderStorage(lang,{config,volumes,watches,busy:false,onChangeVolumes(){}});
    const mon = renderMonitoring(lang,{config,volumes,storageWatches:watches,watches:config.watches,registration:{},busy:false,onChangeStorageWatches(){},onChangeWatches(){},onChangeRegistration(){}});
    for(const page of [loc,mon]) {
      assert.match(page, /search admin-search/);
      assert.match(page, /settings-accordion-title/);
      assert.match(page, /settings-count-pill/);
      assert.match(page, /location-add/);
    }
    assert.ok(loc.includes(t('locFind')) && loc.includes('Courses') && loc.includes('Campus'));
    assert.ok(mon.includes(t('locFindWatch')) && mon.includes(t('locUnavailable')) && mon.includes(t('watchPartial')));
    assert.ok(mon.includes('12/12') && !mon.includes('undefined/'));
    assert.equal((mon.match(/class="location-head watch-summary"/g)??[]).length, 1);
    assert.equal((mon.match(/class="watch-cell"/g)??[]).length, 6);
    assert.ok(mon.includes('monitor-badge is-danger') && mon.includes('monitor-badge is-warn'));
    assert.ok(mon.lastIndexOf(t('settingsAddWatch')) > mon.lastIndexOf('storage-watch-1'));
  }
});

test('overview and node cards use the shared theme and distinguish offline readings', () => {
  const report = { name: 'worker-a', system: { sampledAt: 20, cpu: 0, available: 80, ram: 100,
    adapters: [{ index: 0, name: 'Device <1>', load: 10, used: 7, total: 10 }] },
    intake: 'auto', slots: 1, free_slots: 1, profiles: [], running: [] };
  const online = { principal: 'id-a', policy: {mode:'managed',state:'ready'}, online:true, available:true,
    snapshot: {received_ms:30, report} };
  const legacy = { principal:'old', policy:{mode:'legacy'}, online:false, available:false };
  const d = { nodes:[legacy,online], tasks:[{state:'queued'}], active_transfers:0, transfers:1 };
  for (const lang of languages) {
    const t = translator(lang);
    const html = loaded.renderDashboard('MediaOverview',lang,{d,tab:0});
    assert.match(html,/class="tasks-hero"/);
    assert.equal((html.match(/class="tasks-kpi-value"/g) ?? []).length,4);
    assert.ok(html.includes(t('mcRefreshInterval',{n:5})));
    const history = loaded.renderDashboard('MediaOverview',lang,{d,tab:2});
    assert.ok(history.includes(t('mcRefreshInterval',{n:30})));
    const list = loaded.renderDashboard('NodeList',lang,d);
    assert.match(list,/mc-single/);
    assert.match(list,/Device &lt;1&gt;/);
    assert.match(list,/stroke-dasharray="70 100"/);
    assert.ok(list.includes(t('mcLegacy')) && list.includes(t('mcVram')));
    assert.ok(list.indexOf('worker-a') < list.indexOf(t('mcLegacy')));
    assert.ok(list.includes(t('mcHost')) && list.includes(t('mcWorkspace')));
    const two = loaded.renderDashboard('NodeList',lang,{nodes:[online,{...online,principal:'b'}]});
    assert.equal((two.match(/class="mc-connected"/g)??[]).length,2);
    const stale = loaded.renderNode(lang,{...online,online:false,available:false});
    assert.ok(stale.indexOf(t('mcStaleSample'))>stale.indexOf('<details'));
    assert.doesNotMatch(list + stale,/NaN|undefined|Infinity/);
  }
});
test('queue and history tables keep attempts and task controls apart', () => {
  const task={root:'Root',state:'leased',id:'a1b2',worker:'node1',priority:0,kind:'verification',updated_ms:10};
  const node={principal:'node1',online:true,policy:{mode:'managed',roots:['Root'],allow:['verification'],state:'ready'},
    available:false,snapshot:{report:{name:'Worker',running:[{task_id:'a1b2',phase:'verify',done:1,total:4}]}}};
  const d={nodes:[node],tasks:[task,{...task,id:'pending',state:'queued'},{...task,id:'history',state:'reported',outcome:'needs_review'}]};
  for(const lang of languages){
    const t=translator(lang);
    const render=history=>loaded.renderDashboard('TaskList',lang,{d,history,rootName:id=>id});
    const queue=render(false), past=render(true);
    assert.match(queue,/tasks-table/);
    assert.match(queue,/25%/);
    assert.match(queue,/pending/);
    assert.ok(queue.includes(t('mcPriority'))&&queue.includes(t('cancelTask')));
    assert.match(past,/monitor-data-table/);
    assert.match(past,/monitor-badge is-warn/);
    assert.ok(past.includes(t('mcReview'))&&!past.includes(t('cancelTask')));
    assert.doesNotMatch(past,/a1b2|<progress/);
    assert.doesNotMatch(queue+past,/NaN|undefined/);
  }
});

test('watch usage and quota adjustment follow host support and do not confuse denied children with capacity',()=>{
  const config=sampleConfig({volume_folders:{volume1:[{id:'root-a',path:'Books',watchable:true}]},storage_policy:{active:[]},restart_available:true});
  const volumes=[{...config.volumes[0],locations:[{root_id:'root-a',path:'Library'}]}];
  const w={...loaded.watchLocations(config,volumes)[0].source,directory:'books',jobs:true,media:true,finalize:false};
  config.settings.storage_watches=[w];
  config.storage_policy.active=[{...w,active_jobs:true,active_media:false,media_reason:'watch_denied',watch_count:24,watch_limit:16384}];
  const quota=config.storage_policy.quota={registered:33,limit:65536,system_limit:8192,recommended:131072,can_raise:true};
  assert.equal(loaded.watchReason('watch_denied'),'watchChildDenied');
  for(const lang of languages){
    const t=translator(lang);
    const render=()=>renderMonitoring(lang,{config,volumes,storageWatches:[w],watches:config.watches,registration:{},busy:false,onChangeStorageWatches(){},onChangeWatches(){},onChangeRegistration(){}});
    quota.system_limit=8192;quota.can_raise=true;
    const html=render();
    assert.ok(html.includes('65536')&&html.includes('8192')&&html.includes(t('watchChildShort'))&&html.includes(t('watchRaise')));
    quota.can_raise=false;
    assert.ok(!render().includes(t('watchRaise')) && render().includes(t('watchAskHost')));
    quota.system_limit=262144;
    assert.ok(!render().includes(t('watchAskHost')) && !render().includes('131072'));
  }
});

test('all active media watches use a single suffix policy, even with a legacy override', () => {
  const cfg = sampleConfig({
    managed_recordings: { 'root-a': 'class', 'root-b': '.' },
    recording_defaults: ['_压缩', '-压缩', '-1', '_1'],
    registration_defaults: { 'root-a': { inherit_suffixes: true }, 'root-b': { inherit_suffixes: true } },
  });
  const edits = { recording_suffixes: ['_smaller'], registration: { 'root-b': { output_suffixes: [] } } };
  const values = effectiveSettings(cfg, edits);
  assert.deepEqual(values.registration['root-a'].output_suffixes, ['_smaller']);
  assert.deepEqual(values.registration['root-b'].output_suffixes, ['_smaller']);
  const saved = buildSavePayload(cfg, edits);
  assert.deepEqual(saved.recording_suffixes, ['_smaller']);
  assert.equal(saved.registration['root-b'].inherit_suffixes, true);
  assert.equal(saved.registration['root-b'].output_suffixes, undefined);
  assert.equal(validateSettings(cfg, { recording_suffixes: ['图'.repeat(43)] }).messageKey, 'settingsSuffixInvalid');
  assert.deepEqual(buildSavePayload(cfg, { recording_suffixes: [] }).recording_suffixes, []);
  assert.equal(saved.registration['root-a'], undefined);
  assert.ok(dirtySummary(cfg, edits).count);
  assert.equal(validateSettings(cfg, { recording_suffixes: ['_1','_1'] }).messageKey, 'settingsSuffixInvalid');
  assert.equal(validateSettings(cfg, { registration: { 'root-a': {automatic_replacements: [
    {source_directory: 'class/raw', output_directory: 'classes/result'}
  ] } } }).messageKey,'settingsOutsideRecording');
  for (const language of languages) {
    const html = renderMonitoring(language, { config: cfg, ...values, busy: false, onChangeSuffixes() {} });
    assert.match(html, /_smaller/);
    assert.doesNotMatch(html, /settingsAutoTree|settingsInheritSuffixes|settingsSuffixGlobal|\{path\}/);
  }
});

test('eleven watched roots render one global editor and reveal only the invalid cross-folder rule', () => {
  const roots = Array.from({length: 11}, (_, i) => ({id: 'level-' + i, label: 'Folder ' + i}));
  const config = sampleConfig({
    roots, monitor_mounts: [], watches: [], storage_policy: {active: []},
    managed_recordings: Object.fromEntries(roots.map(r => [r.id, '.'])),
    recording_defaults: ['_压缩', '-压缩', '-1', '_1'],
    registration_defaults: { ...Object.fromEntries(roots.map(r => [r.id, {inherit_suffixes:true}])), dormant: {} },
    settings: { registration: {
      'level-0': {output_suffixes: ['_old'], output_directories: [{source_directory:'a', output_directory:'b'}]},
      dormant: {output_suffixes: ['_local']},
    }},
  });
  const edits = {registration: {'level-10': {automatic_replacements: [{source_directory:'class/raw', output_directory:''}]}}};
  const values = effectiveSettings(config, edits);
  const invalidFieldId = validateSettings(config, edits).fieldId;
  assert.equal(invalidFieldId, 'reg-level-10-automatic_replacements-0-out');
  assert.equal(dirtySummary(config, {registration:{'level-0':values.registration['level-0']}}).count, 0);
  const onlyGlobal = buildSavePayload(config, {recording_suffixes: []});
  assert.deepEqual(onlyGlobal.registration['level-0'].output_directories, config.settings.registration['level-0'].output_directories);
  assert.deepEqual(onlyGlobal.registration.dormant.output_suffixes, ['_local']);
  assert.deepEqual(effectiveSettings(config, onlyGlobal).registration['level-0'].output_suffixes, []);
  for (const language of languages) {
    const t = translator(language);
    const props = { config, ...values, busy:false, onChangeSuffixes() {} };
    const html = renderMonitoring(language, props);
    assert.equal(html.match(/settings-suffix-chip/g)?.length, 4);
    assert.equal(html.match(/settings-accordion-trigger/g)?.length, 1);
    assert.ok(html.includes(t('settingsCrossRules')) && html.includes('aria-expanded="false"'));
    assert.ok(!html.includes('_old') && !html.includes('class/raw') && !html.includes('{suffix}'));
    assert.ok(html.includes(t('settingsSummaryManual',{count:1})) && html.includes(t('settingsSummaryAuto',{count:1})));
    const open = renderMonitoring(language, {...props, invalidFieldId});
    assert.ok(open.includes('aria-expanded="true"') && open.includes('aria-invalid="true"'));
    assert.ok(!open.includes('dormant') && open.includes(t('settingsRelativeFolders')));
    assert.ok(open.includes(invalidFieldId) && open.includes('class/raw') && !open.includes('{path}'));
    assert.ok(open.includes(t('settingsRule_automatic_replacements')) && open.includes(t('settingsRule_output_directories')));
    const empty = renderMonitoring(language, {...props, recordingSuffixes: []});
    assert.ok(empty.includes(t('settingsSuffixExact')) && !empty.includes('settings-suffix-chip'));
  }
});

test('recording size, explicit unlimited and inherited thresholds round-trip without changing dispatch', () => {
  const base = { min_bytes: 10, max_bytes: 128 * 2 ** 20, skip_bitrate_bps: 2000000 };
  const config = sampleConfig({media_bases: {'root-a': base}});
  const media_filters = { default: { max_bytes: 512 * 2 ** 20 }, roots: { 'root-a': { max_bytes: 0, assess_manual: true } } };
  assert.equal(validateSettings(config, { media_filters }), null);
  assert.deepEqual(dirtySummary(config,{media_filters}).sections, ['media']);
  const payload = buildSavePayload(config, { media_filters });
  assert.deepEqual(payload.media_filters, media_filters);
  assert.equal(payload.dispatch, undefined);
  config.settings.media_filters = media_filters;
  assert.deepEqual(buildSavePayload(config, {}).media_filters, media_filters);
  for (const filter of [{min_bytes: 0}, {max_bytes: 1}, {skip_bitrate_bps: -1}, {min_bytes: 129 * 2 ** 20}]) {
    assert.equal(validateSettings(config, {media_filters: {default: filter}})?.section, 'media');
  }
  for (const fields of [{capacity_bytes: 0}, {retain_hours: 0}, {retain_hours: 1.5}, {retain_hours: 8761}]) {
    assert.equal(validateSettings(config, {media_filters: {default: {}, ...fields}})?.section, 'media');
  }
});

test('media filters and historical runs show active limits, worker budgets, manual mode and pending changes', () => {
  const base = { directory: 'course', dispatch: 'manual', min_bytes: 1, max_bytes: 128 * 2 ** 20,
    skip_bitrate_bps: 2500000, profile: {name: 'course', revision: 'a'.repeat(64)} };
  const config = sampleConfig({media_bases: {'root-a': base}, output_storage: {capacity_bytes: 256 * 2 ** 20, reserve_bytes: 2 ** 30}});
  for (const language of languages) {
    const t = translator(language);
    const html = renderMedia(language, {config, dispatch: {}, onFilters() {}, onChangeDispatch() {}, busy: false});
    assert.ok(html.includes(t('mfFilters')) && html.includes(t('mfCapacity')) && html.includes('placeholder="128"'));
    const d = { rules: {'root-a': base}, nodes: [{policy: {roots: ['root-a']}, online:true, principal:'test', snapshot: { report: { work_available_bytes: 3 * 2 ** 30 } }}], needs_restart: true };
    const run = loaded.renderRun(language, {d, rootName: () => 'Root <safe>'});
    for (const key of ['mfEstimate', 'mfRestart', 'mfHold', 'mfWork']) assert.ok(run.includes(t(key)), key);
    assert.ok(run.includes('128 MiB') && run.includes('2.5 Mbps') && run.includes('3.0 GiB') && run.includes('Root &lt;safe&gt;'));
    assert.ok(!run.includes(t('mfRun')));
  }
});

test('0.2.3 migration keeps manual watches and nested overrides without prefix leaks', () => {
  const base = {directory:'.', min_bytes:1, max_bytes:300, skip_bitrate_bps:500,profile:{name:'course',revision:'e'.repeat(64)}};
  const c=sampleConfig({media_bases:{one:base,two:base},media_defaults:{one:'manual',two:'automatic'},managed_recordings:{two:'course'}});
  const plan=loaded.initialPlan(c,{default:{},roots:{two:{max_bytes:0}}});
  assert.equal(loaded.resolve(plan,'one','a.mov').mode,'manual');
  assert.equal(loaded.resolve(plan,'two','course/1.mov').mode,'automatic');
  assert.equal(loaded.resolve(plan,'two','course/1.mov').size.max_bytes,0);
  plan.folders.push({root:'two',directory:'course/edit',options:{mode:'manual',history:false}});
  assert.equal(loaded.resolve(plan,'two','course/edit2').mode,'automatic');
  assert.equal(loaded.resolve(plan,'two','course/edit').history,false);
  assert.equal(loaded.resolve(plan,'two','course/edit/1').size.max_bytes,0);
  assert.equal(loaded.validPlan(c,plan),true);
  plan.global.criteria={rate:'ignore',match:'any',triggers:0};
  assert.equal(loaded.validPlan(c,plan),false);
  for(const language of languages){
    const t=translator(language);
    const html=renderMedia(language,{config:c,dispatch:{},onFilters(){},onChangeDispatch(){},busy:false});
    for(const key of ['aggregate','history','saving','naming','cleanup','notify','early','adaptive'])
      assert.ok(html.includes(t('mp_'+key)),key);
  }
});
