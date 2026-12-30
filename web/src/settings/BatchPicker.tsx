import { useEffect, useState, useRef } from 'react';
import { createPortal } from 'react-dom';
import { ChevronRight, Folder, X } from 'lucide-react';
import type { Translate } from '../i18n';
import { query, request, reason, type Volume, type VolumeLocation } from '../api';
import { ListSearch, OptionSwitch } from '../admin-ui';
import { Breadcrumb, Modal, ErrorMessage } from '../components';
import {
  chooseLocation,
  locationChoices,
  overlaps,
  watchLocations,
  watchKey,
  type StorageWatch,
  type SettingsResponse,
  validateSettings,
} from './settings-model';

export const flags = [
  ['jobs', 'settingsWatchJobs'],
  ['finalize', 'settingsWatchFinalize'],
  ['media', 'settingsWatchMedia'],
] as const;
type Place = ReturnType<typeof watchLocations>[number] & {
  choice: import('./settings-model').LocationChoice;
};
type Entry = { place: Place; dir: string; label: string };
const key = (e: Entry) => JSON.stringify([e.place.key, e.dir]);
const loc = (e: Entry) => chooseLocation(e.place.choice, e.dir);
const path = (...s: (string | undefined)[]) => s.filter(Boolean).join('/');

export function BatchPicker({
  config,
  volumes,
  volume,
  watches = [],
  initial = [],
  onClose,
  onAdd,
  t,
}: {
  config: SettingsResponse;
  volumes: Volume[];
  volume?: Volume;
  watches?: StorageWatch[];
  initial?: Place[];
  onClose: () => void;
  onAdd: (items: VolumeLocation[], added: StorageWatch[]) => void;
  t: Translate;
}) {
  const mode = !volume;
  const submitted = useRef(false);
  const roots: Place[] = volume
    ? locationChoices(config, volume.id)
        .filter(
          (c) => !config.storage_policy || config.volume_folders?.[volume.id]?.some((x) => x.id === c.id),
        )
        .map((choice) => ({
          key: choice.id,
          choice,
          source: { volume_id: volume.id, root_id: choice.id, location_directory: '' },
        }))
    : watchLocations(config, volumes);
  const [checked, setChecked] = useState<Entry[]>(() =>
    initial.slice(0, 128 - watches.length).map((place) => ({ place, dir: '', label: place.choice.label })),
  );
  const [place, setPlace] = useState<Place>();
  const [dir, setDir] = useState('');
  const [filter, setFilter] = useState('');
  const [after, setAfter] = useState('');
  const [attempt, bump] = useState(0);
  const [page, setPage] = useState<{ folders: string[]; more: boolean }>({ folders: [], more: false });
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [opts, setOpts] = useState({ jobs: true, media: true, finalize: true });
  const [aliases, setAliases] = useState<Record<string, string>>({});
  const [review, setReview] = useState(false);
  useEffect(() => {
    if (!place) return;
    const ctrl = new AbortController();
    request<typeof page>(
      'admin/settings/folders?' +
        query({
          volume_id: place.source.volume_id,
          root_id: place.source.root_id,
          path: path(place.source.location_directory, dir) || '.',
          after,
        }),
      { signal: ctrl.signal },
    )
      .then((data) => {
        if (!ctrl.signal.aborted)
          setPage((old) => (after ? { ...data, folders: [...old.folders, ...data.folders] } : data));
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) setError(reason(e));
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoading(false);
      });
    return () => ctrl.abort();
  }, [place, dir, after, attempt]);
  function navigate(next?: Place, relative = '') {
    setPlace(next);
    setDir(relative);
    setAfter('');
    setFilter('');
    setError('');
    setLoading(!!next);
    setPage({ folders: [], more: false });
    bump((n) => n + 1);
  }
  const items = place
    ? page.folders.map((label) => ({ place, dir: path(dir, label), label }))
    : roots.map((place) => ({ place, dir: '', label: place.choice.label }));
  const visible = items.filter((e) => e.label.toLowerCase().includes(filter.trim().toLowerCase()));
  const picked = new Set(checked.map(key));
  function blocked(e: Entry) {
    if (e.place.choice.scoped) return 'settingsFolderScoped';
    if (mode && watches.length + checked.length >= 128) return 'watchQuota';
    if (mode && e.dir.split('/').some((p) => /^(@|#recycle$|\.nfm-)/i.test(p))) return 'invalid_path';
    const used = volume
      ? volumes.some((v) =>
          v.locations.some((l) => l.root_id === e.place.choice.id && overlaps(l.directory || '', e.dir)),
        )
      : watches.some((w) => watchKey(w) === e.place.key && overlaps(w.directory, e.dir));
    return used || checked.some((other) => other.place.key === e.place.key && overlaps(other.dir, e.dir))
      ? 'settingsFolderOverlap'
      : '';
  }
  function toggle(e: Entry) {
    setChecked((prev) => (picked.has(key(e)) ? prev.filter((x) => key(x) !== key(e)) : [...prev, e]));
  }
  const all = visible
    .filter((e) => !picked.has(key(e)) && !blocked(e))
    .slice(0, mode ? Math.max(0, 128 - watches.length - checked.length) : undefined);
  const locations = checked.map((e) => ({ ...loc(e), path: aliases[key(e)] ?? loc(e).path }));
  const added = checked.map((e) => ({ ...e.place.source, directory: e.dir, ...opts }));
  const issue = validateSettings(
    config,
    volume
      ? {
          storage_watches: watches,
          volumes: volumes.map((v) =>
            v === volume ? { ...v, locations: [...v.locations, ...locations] } : v,
          ),
        }
      : { volumes, storage_watches: [...watches, ...added] },
  );
  return createPortal(
    <Modal title={t(volume ? 'settingsAddLocation' : 'settingsAddWatch')} onClose={onClose} t={t}>
      <div className="batch-picker">
        <div className="location-tools">
          <button
            type="button"
            className="text-button"
            onClick={() => {
              setReview(false);
              navigate();
            }}
          >
            {volume?.label || t('locations')}
          </button>
          <button
            type="button"
            className="button"
            aria-live="polite"
            aria-pressed={review}
            onClick={() => setReview(!review)}
          >
            {t('pickedTotal', { n: checked.length })}
          </button>
        </div>
        {review ? (
          <div className="batch-list">
            {checked.map((e, i) => (
              <div className="batch-item" key={key(e)}>
                <div>
                  {path(e.place.choice.label, e.dir)}
                  {volume && (
                    <label className="settings-field">
                      <span>{t('settingsVolumePath')}</span>
                      <input
                        aria-label={t('settingsVolumePath')}
                        value={locations[i].path}
                        onChange={(v) => setAliases({ ...aliases, [key(e)]: v.target.value })}
                      />
                    </label>
                  )}
                </div>
                <button
                  type="button"
                  className="icon-button"
                  aria-label={t('delete')}
                  onClick={() => toggle(e)}
                >
                  <X size={16} />
                </button>
              </div>
            ))}
          </div>
        ) : (
          <>
            {place && (
              <Breadcrumb
                t={t}
                root={place.choice.label}
                path={dir || '.'}
                navigate={(s) => navigate(place, s === '.' ? '' : s)}
              />
            )}
            <ListSearch label={t('search')} value={filter} change={setFilter} />
            <button
              type="button"
              className="text-button"
              disabled={!all.length}
              onClick={() => setChecked([...checked, ...all])}
            >
              {t('batchVisible', { n: all.length })}
            </button>
            <div className="batch-list" aria-busy={loading}>
              {visible.map((e) => {
                const selected = picked.has(key(e)),
                  why = selected ? '' : blocked(e);
                return (
                  <div className="batch-item" key={key(e)}>
                    <input
                      type="checkbox"
                      aria-label={e.label}
                      checked={selected}
                      disabled={!!why}
                      onChange={() => toggle(e)}
                    />
                    <button
                      type="button"
                      disabled={e.place.choice.scoped}
                      onClick={() => navigate(e.place, e.dir)}
                    >
                      <Folder size={16} />
                      <span>
                        {e.label}
                        {why && <small>{t(why)}</small>}
                        {volume && selected && (
                          <small>
                            {t('settingsVolumePath')} · {aliases[key(e)] ?? loc(e).path}
                          </small>
                        )}
                      </span>
                      <ChevronRight size={16} />
                    </button>
                  </div>
                );
              })}
              {loading ? (
                t('loading')
              ) : error ? (
                <>
                  <ErrorMessage t={t} code={error} />
                  <button
                    type="button"
                    className="text-button"
                    onClick={() => {
                      setLoading(true);
                      setError('');
                      bump((n) => n + 1);
                    }}
                  >
                    {t('retry')}
                  </button>
                </>
              ) : page.more ? (
                <button
                  type="button"
                  className="text-button"
                  onClick={() => {
                    setLoading(true);
                    setAfter(page.folders.at(-1)!);
                  }}
                >
                  {t('loadMore')}
                </button>
              ) : (
                !visible.length && t('settingsNoFolders')
              )}
            </div>
          </>
        )}
        {mode && (
          <>
            <div className="bulk-options">
              {flags.map(([f, label]) => (
                <OptionSwitch
                  key={f}
                  label={t(label)}
                  checked={opts[f]}
                  change={(value) => setOpts({ ...opts, [f]: value })}
                />
              ))}
            </div>
            <small>
              {t(opts.finalize ? 'watchWritable' : opts.media ? 'watchReadOnly' : 'watchNoLocal')}
            </small>
          </>
        )}
        {!!checked.length && issue && <p role="alert">{t(issue.messageKey)}</p>}
        <div className="modal-actions">
          <button type="button" className="button" onClick={onClose}>
            {t('cancel')}
          </button>
          <button
            type="button"
            className="primary"
            disabled={!checked.length || !!issue}
            onClick={() => {
              if (submitted.current || issue || !checked.length) return;
              submitted.current = true;
              onAdd(locations, added);
            }}
          >
            {t(mode ? 'batchListen' : 'batchAdd', { n: checked.length })}
          </button>
        </div>
      </div>
    </Modal>,
    document.body,
  );
}
