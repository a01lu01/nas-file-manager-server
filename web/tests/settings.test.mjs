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
  "export * from './src/settings/settings-model';",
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
    'settingsGalleryScanBlocked',
    'settingsGalleryUntitled',
    'settingsMediaHint',
    'settingsMediaAutoDesc',
    'settingsMediaManualDesc',
    'settingsRuleLimit',
    'settingsSummarySuffixes',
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
