import { useState, useEffect } from 'react';
import { CardHeading, FolderGroup, ListSearch, StatusBadge } from '../admin-ui';
import { ChevronDown, FolderOpen, HardDrive, Pencil, Plus, Trash2 } from 'lucide-react';
import type { Volume, VolumeLocation } from '../api';
import type { Translate } from '../i18n';
import { watchLocations, locationChoices, type SettingsResponse, type StorageWatch } from './settings-model';
import { BatchPicker } from './BatchPicker';
import { FolderPicker } from './FolderPicker';

export function StorageSection({
  t,
  config,
  volumes,
  watches = [],
  busy,
  invalidFieldId,
  onChangeVolumes,
  onWatches,
}: {
  t: Translate;
  config: SettingsResponse;
  volumes: Volume[];
  watches?: StorageWatch[];
  busy: boolean;
  invalidFieldId?: string;
  onChangeVolumes: (v: Volume[]) => void;
  onWatches?: (w: StorageWatch[]) => void;
}) {
  const [batch, setBatch] = useState<number | 'listen'>();
  const [query, setQuery] = useState('');
  const [open, setOpen] = useState('');
  const [pick, setPick] = useState('');
  const [recent, setRecent] = useState<VolumeLocation[]>([]);
  const [collapsed, collapse] = useState<number[]>([]);
  useEffect(() => {
    if (invalidFieldId?.startsWith('volume-')) {
      setQuery('');
      collapse([]);
      setOpen(invalidFieldId.replace(/-(id|label|root|path|locations)$/, ''));
    }
  }, [invalidFieldId]);
  const known = Object.keys(config.volume_folders || {});
  const initial = watchLocations(
    config,
    volumes.map((v) => ({ ...v, locations: v.locations.filter((l) => recent.includes(l)) })),
  );
  function change(i: number, patch: Partial<Volume>) {
    onChangeVolumes(volumes.map((v, j) => (j === i ? { ...v, ...patch } : v)));
  }
  const linked = (v: Volume, l: VolumeLocation) =>
    watches.filter(
      (w) => w.volume_id === v.id && w.root_id === l.root_id && w.location_directory === (l.directory || ''),
    );
  function addVolume() {
    const id = known.find((id) => !volumes.some((v) => v.id === id)) || '';
    onChangeVolumes([...volumes, { id, label: id ? '/' + id : '', locations: [] }]);
    setOpen('volume-' + volumes.length);
    setQuery('');
  }
  return (
    <section className="settings-card locations-card">
      <CardHeading
        icon={HardDrive}
        title={t('settingsVolumes')}
        count={volumes.length}
        description={t('settingsFolderReadOnly')}
      >
        <ListSearch
          label={t('locFind')}
          value={query}
          change={(value) => {
            collapse([]);
            setQuery(value);
          }}
        />
      </CardHeading>
      <div className="settings-card-body">
        <datalist id="storage-volumes">
          {known.map((id) => (
            <option key={id} value={id} />
          ))}
        </datalist>
        {!volumes.length && <p className="settings-empty-inline">{t('settingsEmptyVolumes')}</p>}
        {volumes.map((v, i) => {
          const id = 'volume-' + i,
            choices = locationChoices(config, v.id);
          const used = v.locations.some((l) => linked(v, l).length);
          const closed = collapsed.includes(i);
          const update = (row: number, next: VolumeLocation) =>
            change(i, { locations: v.locations.map((l, k) => (k === row ? next : l)) });
          const rows = v.locations
            .map((l, j) => {
              const choice = choices.find((c) => c.id === l.root_id);
              const real = choice
                ? [choice.label, l.directory].filter(Boolean).join('/')
                : t('settingsFolderUnavailable') + ' · ' + (l.path || l.root_id);
              return { l, j, choice, real };
            })
            .filter(({ l, real }) =>
              [real, l.path, v.label, v.id].join(' ').toLowerCase().includes(query.trim().toLowerCase()),
            );
          return (
            <FolderGroup
              key={id}
              label={v.label || v.id || t('settingsVolumes')}
              count={rows.length}
              closed={closed}
              toggle={() => {
                collapse(closed ? collapsed.filter((n) => n !== i) : [...collapsed, i]);
              }}
              action={
                <button
                  type="button"
                  className="text-button"
                  aria-expanded={!closed && open === id}
                  onClick={() => {
                    collapse(collapsed.filter((n) => n !== i));
                    setOpen(!closed && open === id ? '' : id);
                  }}
                >
                  <Pencil size={14} aria-hidden="true" />
                  {t('locEditVolume')}
                </button>
              }
            >
              {open === id && (
                <div className="location-edit">
                  <label className="settings-field">
                    <span>{t('settingsID')}</span>
                    <input
                      data-field-id={id + '-id'}
                      list="storage-volumes"
                      value={v.id}
                      disabled={used || busy}
                      maxLength={48}
                      onChange={(e) => change(i, { id: e.target.value })}
                    />
                  </label>
                  <label className="settings-field">
                    <span>{t('settingsLabel')}</span>
                    <input
                      data-field-id={id + '-label'}
                      value={v.label}
                      maxLength={256}
                      disabled={busy}
                      onChange={(e) => change(i, { label: e.target.value })}
                    />
                  </label>
                  <button
                    type="button"
                    className="text-button danger-text"
                    title={used ? t('usedByWatch') : t('locRemoveVolume')}
                    disabled={busy || used}
                    onClick={() => {
                      setOpen('');
                      collapse([]);
                      onChangeVolumes(volumes.filter((_, n) => n !== i));
                    }}
                  >
                    <Trash2 size={16} />
                    {t('locRemoveVolume')}
                  </button>
                </div>
              )}
              {!!rows.length && (
                <div className="location-head location-columns" aria-hidden="true">
                  <span>{t('settingsLocationsTitle')}</span>
                  <span>{t('settingsVolumePath')}</span>
                  <span>{t('locLinked')}</span>
                </div>
              )}
              {!rows.length && query.trim() && <p className="location-empty">{t('settingsNoFolders')}</p>}
              {rows.map(({ l, j, choice, real }) => {
                const field = id + '-loc-' + j;
                const refs = linked(v, l),
                  expanded = open === field;
                return (
                  <div
                    key={JSON.stringify([v.id, l.root_id, l.directory])}
                    className={'location-line' + (recent.includes(l) ? ' is-new' : '')}
                  >
                    <button
                      type="button"
                      className="location-summary location-columns"
                      aria-expanded={expanded}
                      onClick={() => setOpen(expanded ? '' : field)}
                      title={t('settingsBrowseFolders')+' · '+real}
                    >
                      <span className="location-name">
                        <FolderOpen size={17} aria-hidden="true" />
                        <span>{real}</span>
                        {recent.includes(l) && <StatusBadge tone="active">{t('locNew')}</StatusBadge>}
                      </span>
                      <span className="location-alias">
                        {l.path !== real ? l.path || '/' : <span aria-hidden="true">—</span>}
                      </span>
                      <span className="location-refs">
                        <span className="settings-count-pill">{refs.length}</span>
                        <span className="location-mobile-label">{t('locLinked')}</span>
                      </span>
                      <ChevronDown size={15} aria-hidden="true" />
                    </button>
                    {expanded && (
                      <div className="location-edit">
                        <div className="settings-field">
                          <span>{t('settingsWatchSource')}</span>
                          <button
                            type="button"
                            className="button"
                            disabled={busy || !choice || choice.scoped || !!refs.length}
                            data-field-id={field + '-root'}
                            onClick={() => setPick(field)}
                          >
                            {real}
                          </button>
                        </div>
                        {pick === field && choice && (
                          <FolderPicker
                            t={t}
                            volume={v.id}
                            choice={choice}
                            initial={l.directory}
                            onClose={() => setPick('')}
                            onSelect={(value) => {
                              update(j, value);
                              setPick('');
                            }}
                          />
                        )}
                        <label className="settings-field">
                          <span>{t('settingsVolumePath')}</span>
                          <input
                            data-field-id={field + '-path'}
                            value={l.path}
                            disabled={busy}
                            onChange={(e) => update(j, { ...l, path: e.target.value })}
                          />
                        </label>
                        <button
                          type="button"
                          className="text-button danger-text"
                          disabled={busy || !!refs.length}
                          title={refs.length ? t('usedByWatch') : undefined}
                          onClick={() => {
                            change(i, { locations: v.locations.filter((_, k) => k !== j) });
                            setOpen('');
                          }}
                        >
                          <Trash2 size={17} />
                          {t('locRemove')}
                        </button>
                        {!!refs.length && (
                          <small className="settings-location-hint">
                            {t('usedByWatch')} ·{' '}
                            {refs.map((w) => w.directory || t('settingsWatchEntire')).join('、')}
                          </small>
                        )}
                      </div>
                    )}
                  </div>
                );
              })}
              {recent.some((l) => v.locations.includes(l)) && (
                <div className="location-tools">
                  {query && (
                    <button type="button" className="text-button" onClick={() => setQuery('')}>
                      {t('batchRecent')}
                    </button>
                  )}
                  {!!initial.length && onWatches && (
                    <button
                      type="button"
                      className="text-button"
                      disabled={busy || watches.length >= 128}
                      onClick={() => setBatch('listen')}
                    >
                      {t('reuseLocations', { n: Math.min(initial.length, 128 - watches.length) })}
                    </button>
                  )}
                </div>
              )}
              <button
                type="button"
                className="location-add"
                data-field-id={id + '-locations'}
                disabled={busy || !v.id.trim()}
                onClick={() => setBatch(i)}
              >
                <Plus size={16} />
                {t('settingsAddLocation')}
              </button>
            </FolderGroup>
          );
        })}
        <div className="location-actions">
          <button type="button" className="button" disabled={busy} onClick={addVolume}>
            <Plus size={16} />
            {t('settingsAddVolume')}
          </button>
        </div>
        {batch !== undefined && (
          <BatchPicker
            config={config}
            volumes={volumes}
            t={t}
            volume={typeof batch === 'number' ? volumes[batch] : undefined}
            watches={watches}
            initial={batch === 'listen' ? initial : []}
            onClose={() => setBatch(undefined)}
            onAdd={(locs, added) => {
              if (batch === 'listen') {
                onWatches?.([...watches, ...added]);
                setRecent([]);
              } else {
                change(batch, { locations: [...volumes[batch].locations, ...locs] });
                setRecent(locs);
              }
              setBatch(undefined);
            }}
          />
        )}
      </div>
    </section>
  );
}
