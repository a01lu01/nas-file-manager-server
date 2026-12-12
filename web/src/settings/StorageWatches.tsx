import { useState, useEffect } from 'react';
import { Activity, ChevronDown, Plus, Trash2 } from 'lucide-react';
import type { Volume } from '../api';
import type { Translate } from '../i18n';
import { FolderPicker } from './FolderPicker';
import { BatchPicker, flags } from './BatchPicker';
import {
  activeWatch,
  watchKey,
  watchLocations,
  watchReason,
  type StorageWatch,
  type SettingsResponse,
} from './settings-model';

export function StorageWatches({
  t,
  config,
  volumes,
  watches,
  busy,
  invalidFieldId,
  onChange,
  onMount,
}: {
  t: Translate;
  config: SettingsResponse;
  volumes: Volume[];
  watches: StorageWatch[];
  busy: boolean;
  invalidFieldId?: string;
  onChange: (w: StorageWatch[]) => void;
  onMount?: () => void;
}) {
  const [picker, setPicker] = useState<'batch' | 'directory' | 'media'>();
  const [open, setOpen] = useState(-1);
  const [filter, setFilter] = useState('watchAll');
  const [query, setQuery] = useState('');
  const [closed, setClosed] = useState<string[]>([]);
  const [recent, setRecent] = useState<StorageWatch[]>([]);
  useEffect(() => {
    if (invalidFieldId?.startsWith('storage-watch-')) {
      setOpen(Number(invalidFieldId.slice(14)));
      setQuery('');
      setFilter('watchAll');
      setClosed([]);
    }
  }, [invalidFieldId]);
  const places = watchLocations(config, volumes);
  const list = watches.map((w, i) => {
    const place = places.find((p) => p.key === watchKey(w));
    const label = place?.choice.label || t('settingsFolderUnavailable');
    const full = [place?.choice.path, w.directory].filter(Boolean).join('/');
    const actual = config.storage_policy?.active?.find(
      (a) => watchKey(a) === watchKey(w) && a.directory === w.directory,
    );
    const pending = !activeWatch(config, w);
    const saved = config.settings.storage_watches?.some(
      (a) =>
        watchKey(a) === watchKey(w) &&
        a.directory === w.directory &&
        a.jobs === w.jobs &&
        a.media === w.media &&
        a.finalize === w.finalize &&
        (a.media_directory || '') === (w.media_directory || ''),
    );
    const media = actual?.media_state;
    const init = media === 'initializing' || media === 'reconciling';
    const problem =
      !place ||
      (!!actual &&
        ((actual.jobs && !actual.active_jobs) ||
          (actual.media && !actual.active_media && !init) ||
          (actual.finalize && !actual.active_finalize))) ||
      (!actual && saved && !config.needs_restart);
    const status = pending ? t(saved ? 'watchPending' : 'watchUnsaved') : '';
    return { w, i, place, label, full, actual, init, problem, pending, status };
  });
  const shown = list.filter(
    (r) =>
      (filter === 'watchAll' || (filter === 'watchProblem' ? r.problem : r.pending)) &&
      (r.label + ' ' + r.full + ' ' + (r.w.media_directory || ''))
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  const reset = () => {
    setFilter('watchAll');
    setQuery('');
    setClosed([]);
  };
  return (
    <section className="settings-card">
      <div className="settings-card-header">
        <div className="settings-card-title">
          <Activity size={18} />
          <h3>
            {t('settingsWatches')} · {watches.length} / 128
          </h3>
        </div>
        <input
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={t('search')}
          aria-label={t('search')}
        />
      </div>
      <div className="settings-card-body">
        <p className="settings-location-hint">{t('settingsWatchScope')}</p>
        <div className="location-tools tabs">
          {['watchAll', 'watchProblem', 'watchPending'].map((name, n) => (
            <button type="button" key={name} aria-pressed={filter === name} onClick={() => setFilter(name)}>
              {t(name)} · {list.filter((r) => !n || (n === 1 ? r.problem : r.pending)).length}
            </button>
          ))}
        </div>
        {!places.length && (
          <button type="button" className="text-button" onClick={onMount}>
            {t('goMount')}
          </button>
        )}
        {!shown.length && (
          <p className="settings-location-hint">
            {t(watches.length ? 'settingsNoFolders' : 'settingsEmptyWatches')}
          </p>
        )}
        {Array.from(new Set(shown.map((r) => r.w.volume_id))).map((vol) => {
          const group = shown.filter((r) => r.w.volume_id === vol);
          const hidden = closed.includes(vol) && !query;
          return (
            <section className="location-group" key={vol}>
              <button
                type="button"
                className="location-tools"
                aria-expanded={!hidden}
                onClick={() => setClosed(hidden ? closed.filter((v) => v !== vol) : [...closed, vol])}
              >
                <ChevronDown size={15} />
                {vol} · {group.length}
              </button>
              {!hidden &&
                group.map(({ w, i, place, label, full, actual, init, problem, status }) => {
                  function update(patch: Partial<StorageWatch>) {
                    onChange(watches.map((other, k) => (i === k ? { ...w, ...patch } : other)));
                  }
                  const count = actual?.watch_limit
                    ? ' · ' + actual.watch_count + '/' + actual.watch_limit
                    : '';
                  const scope = [w.location_directory, w.directory].filter(Boolean).join('/');
                  return (
                    <div
                      key={watchKey(w) + '/' + w.directory}
                      className={'location-line' + (recent.includes(w) ? ' is-new' : '')}
                    >
                      <button
                        type="button"
                        className="location-summary watch-summary"
                        data-field-id={'storage-watch-' + i}
                        aria-expanded={open === i}
                        onClick={() => setOpen(open === i ? -1 : i)}
                      >
                        <span title={full}>
                          {[label, w.directory].filter(Boolean).join('/')}
                          {status && <small>{status}</small>}
                        </span>
                        {flags.map(([f], j) => {
                          const enabled = actual?.[f],
                            running =
                              actual?.[(['active_jobs', 'active_finalize', 'active_media'] as const)[j]];
                          const value = !actual
                            ? '—'
                            : !enabled
                              ? t('stateOff')
                              : running
                                ? t('settingsWatchRunning')
                                : f === 'media' && init
                                  ? t('watchInitializing')
                                  : f === 'media' && actual.watch_count
                                    ? t('watchPartial')
                                    : t('settingsWatchNotReady');
                          return (
                            <small
                              key={f}
                              className={enabled && !running && problem ? 'issue' : running ? 'ok' : ''}
                            >
                              {t(['watchJobsShort', 'watchSubmitShort', 'watchMediaShort'][j])}
                              <b>
                                {value}
                                {f === 'media' && enabled && !running && count}
                              </b>
                            </small>
                          );
                        })}
                        <ChevronDown size={16} />
                      </button>
                      {open === i && (
                        <div className="location-edit watch-details">
                          <span>
                            {t('settingsWatchSource')} · {full}
                          </span>
                          {!place && <p role="alert">{t('settingsWatchSourceMissing')}</p>}
                          {actual?.finalize_reason && (
                            <p role="status">
                              {t('settingsWatchFinalize')} · {t(watchReason(actual.finalize_reason))}
                            </p>
                          )}
                          {actual?.media && (
                            <p>
                              {t('watchProgress')}
                              {count}
                              {actual.media_reason && ' · ' + t(watchReason(actual.media_reason))}
                            </p>
                          )}
                          <div className="bulk-options">
                            {flags.map(([key, text]) => (
                              <label key={key}>
                                <input
                                  type="checkbox"
                                  checked={w[key]}
                                  disabled={busy}
                                  onChange={() =>
                                    update(
                                      key === 'media'
                                        ? { media: !w.media, media_directory: undefined }
                                        : { [key]: !w[key] },
                                    )
                                  }
                                />
                                {t(text)}
                              </label>
                            ))}
                          </div>
                          <div className="location-tools">
                            <button
                              type="button"
                              className="button"
                              disabled={!place || busy}
                              onClick={() => setPicker('directory')}
                            >
                              {w.directory || t('settingsWatchEntire')}
                            </button>
                            {w.media && (
                              <button
                                type="button"
                                className="button"
                                disabled={busy || !place}
                                onClick={() => setPicker('media')}
                              >
                                {t('onlyMedia')} · {w.media_directory || t('settingsWatchEntire')}
                              </button>
                            )}
                            <button
                              type="button"
                              className="text-button"
                              disabled={busy}
                              onClick={() => {
                                setOpen(-1);
                                onChange(watches.filter((_, idx) => idx !== i));
                              }}
                            >
                              <Trash2 size={16} />
                              {t('settingsRemoveWatch')}
                            </button>
                          </div>
                          {place && picker && picker !== 'batch' && (
                            <FolderPicker
                              t={t}
                              choice={{
                                ...place.choice,
                                path: [place.choice.path, picker === 'media' && w.directory]
                                  .filter(Boolean)
                                  .join('/'),
                              }}
                              volume={vol}
                              sourceBase={picker === 'media' ? scope : w.location_directory}
                              initial={picker === 'media' ? w.media_directory : w.directory}
                              onClose={() => setPicker(undefined)}
                              onSelect={(loc) => {
                                update(
                                  picker === 'media'
                                    ? { media_directory: loc.directory }
                                    : { directory: loc.directory || '', media_directory: undefined },
                                );
                                setPicker(undefined);
                              }}
                            />
                          )}
                        </div>
                      )}
                    </div>
                  );
                })}
            </section>
          );
        })}
        {!!recent.length && (filter !== 'watchAll' || query) && (
          <button type="button" className="text-button" onClick={reset}>
            {t('batchRecent')}
          </button>
        )}
        <button
          type="button"
          className="location-add"
          disabled={busy || !places.length || watches.length >= 128}
          onClick={() => setPicker('batch')}
        >
          <Plus size={15} />
          {t('settingsAddWatch')}
        </button>
        {picker === 'batch' && (
          <BatchPicker
            config={config}
            volumes={volumes}
            watches={watches}
            t={t}
            onClose={() => setPicker(undefined)}
            onAdd={(_, added) => {
              onChange([...watches, ...added]);
              setRecent(added);
              setClosed([]);
              setPicker(undefined);
            }}
          />
        )}
      </div>
    </section>
  );
}
