import { useState, useEffect } from 'react';
import { CardHeading, FolderGroup, ListSearch, OptionSwitch, StatusBadge } from '../admin-ui';
import { Activity, ChevronDown, FolderOpen, Plus, Trash2 } from 'lucide-react';
import type { Volume } from '../api';
import type { Translate } from '../i18n';
import { RestartButton } from './RestartButton';
import { FolderPicker } from './FolderPicker';
import { BatchPicker, flags } from './BatchPicker';
import {
  activeWatch,
  watchKey,
  watchLocations,
  watchReason,
  type WatchStatus, type WatchBudgets,
  type StorageWatch,
  type SettingsResponse,
} from './settings-model';

const columns = ['watchJobsShort', 'watchSubmitShort', 'watchMediaShort'] as const;
function watchCell(actual: WatchStatus | undefined, index: number, init: boolean) {
  const field = flags[index][0];
  if (!actual) return { label: '', tone: '' } as const;
  if (!actual[field]) return { label: 'stateOff', tone: '' } as const;
  if (actual[(['active_jobs', 'active_finalize', 'active_media'] as const)[index]])
    return { label: 'settingsWatchRunning', tone: 'ok' } as const;
  if (field === 'media' && init) return { label: 'watchInitializing', tone: 'active' } as const;
  if (field === 'media' && actual.watch_count) return { label: 'watchPartial', tone: 'warn' } as const;
  const reason =
    field === 'media' ? actual.media_reason : field === 'finalize' ? actual.finalize_reason : undefined;
  return {
    label:
      reason && ['write_denied', 'read_denied', 'watch_denied'].includes(reason)
        ? 'locUnavailable'
        : 'settingsWatchNotReady',
    tone: 'danger',
  } as const;
}

export function StorageWatches({
  t,
  config,
  volumes,
  watches,
  busy,
  dirty = false,
  invalidFieldId,
  onChange,
  onMount,budgets,onBudget,
}: {
  budgets?: WatchBudgets; onBudget?:(value:WatchBudgets)=>void;
  t: Translate;
  config: SettingsResponse;
  volumes: Volume[];
  watches: StorageWatch[];
  busy: boolean;
  dirty?: boolean;
  invalidFieldId?: string;
  onChange: (w: StorageWatch[]) => void;
  onMount?: () => void;
}) {
  const [picker, setPicker] = useState<'batch' | 'directory' | 'media' | 'rule'>();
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
  const quota = config.storage_policy?.quota;
  const limits=budgets??{root:quota?.root_limit??16384,total:quota?.limit??65536};
  const lowSystemLimit = !!quota && quota.system_limit > 0 && quota.system_limit < quota.recommended;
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
        a.media === w.media && !!a.disable_heif === !!w.disable_heif && !!a.disable_encoding === !!w.disable_encoding && !!a.disable_monitoring === !!w.disable_monitoring &&
        a.finalize === w.finalize && a.paused_media_directory === w.paused_media_directory &&
        JSON.stringify(a.media_rules ?? []) === JSON.stringify(w.media_rules ?? []) &&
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
    <section className="settings-card locations-card">
      <CardHeading
        icon={Activity}
        title={t('settingsWatches')}
        count={watches.length + ' / 128'}
        description={t('settingsWatchScope')}
      >
        <ListSearch
          label={t('locFindWatch')}
          value={query}
          change={(value) => {
            setClosed([]);
            setQuery(value);
          }}
        />
      </CardHeading>
      <div className="settings-card-body">
        {quota && config.storage_policy?.active?.some(a => a.media) && (
          <div className={lowSystemLimit ? 'settings-banner settings-banner-warning settings-restart-banner' : 'settings-info-strip'}>
            <span>
              {t('watchOverall', { count: quota.registered, limit: quota.limit })}
              {' · '}{quota.system_limit ? t('watchSystem', { count: quota.system_limit }) : t('watchSystemUnknown')}
              {lowSystemLimit && ' · ' + t('watchRecommend', { limit: quota.recommended })}
              {lowSystemLimit && !quota.can_raise && ' · ' + t('watchAskHost')}
            </span>
            {lowSystemLimit && quota.can_raise && !config.needs_restart && !config.mount_sync_needed && (
              <RestartButton t={t} config={config} dirty={dirty} busy={busy} pending={false} raiseWatchLimit />
            )}
          </div>
        )}
        {config.storage_policy?.can_authorize?<RestartButton authorize config={config} busy={busy} dirty={dirty} pending={false} t={t}/>:list.some(item=>['read_denied','write_denied'].includes(item.actual?.media_reason??item.actual?.finalize_reason??''))&&<p>{t('watchManualGrant')}</p>}
        {quota && onBudget && <details className="settings-info-strip">
          <summary>{t('watchCapacity',{root:limits.root,total:limits.total,other:quota.other??0,free:Math.max(0,limits.total-quota.registered)})}</summary>
          <div className="bulk-options">
            {(['root','total'] as const).map(k=><label key={k}>{t(k==='root'?'watchRootQuota':'watchServiceQuota')}
              <input className="input" type="number" min={1} max={k==='root'?32768:98304} value={limits[k]||''} disabled={busy}
                onChange={e=>onBudget({...limits,[k]:Number(e.currentTarget.value)})}/></label>)}
          </div>
          <p>{t('watchEstimate')}</p>
        </details>}
        <div className="tasks-tabs location-filters" role="group" aria-label={t('settingsWatches')}>
          {['watchAll', 'watchProblem', 'watchPending'].map((name, n) => (
            <button
              type="button"
              key={name}
              className={'tasks-tab' + (filter === name ? ' active' : '')}
              aria-pressed={filter === name}
              onClick={() => {
                setClosed([]);
                setFilter(name);
              }}
            >
              {t(name)}{' '}
              <span
                className={'tasks-tab-pill' + (n === 1 && list.some((r) => r.problem) ? ' is-attention' : '')}
              >
                {list.filter((r) => !n || (n === 1 ? r.problem : r.pending)).length}
              </span>
            </button>
          ))}
        </div>
        {!places.length && (
          <button type="button" className="text-button" onClick={onMount}>
            {t('goMount')}
          </button>
        )}
        {!shown.length && (
          <div className="location-empty">
            {t(watches.length ? 'settingsNoFolders' : 'settingsEmptyWatches')}
            {(query || filter !== 'watchAll') && (
              <button type="button" className="text-button" onClick={reset}>
                {t('locReset')}
              </button>
            )}
          </div>
        )}
        {Array.from(new Set(shown.map((r) => r.w.volume_id))).map((vol) => {
          const group = shown.filter((r) => r.w.volume_id === vol);
          const hidden = closed.includes(vol);
          const volumeName = volumes.find((v) => v.id === vol)?.label || vol;
          return (
            <FolderGroup
              key={vol}
              label={volumeName}
              count={group.length}
              closed={hidden}
              toggle={() => {
                setClosed(hidden ? closed.filter((v) => v !== vol) : [...closed, vol]);
              }}
            >
              <div className="location-head watch-summary" aria-hidden="true">
                <span>{t('locName')}</span>
                {columns.map((key) => (
                  <span key={key}>{t(key)}</span>
                ))}
              </div>
              {group.map(({ w, i, place, label, full, actual, init, problem, status }) => {
                function update(patch: Partial<StorageWatch>) {
                  onChange(watches.map((other, k) => (i === k ? { ...w, ...patch } : other)));
                }
                const count = actual?.watch_limit
                  ? ' · ' + (actual.watch_count ?? 0) + '/' + actual.watch_limit
                  : '';
                const scope = [w.location_directory, w.directory].filter(Boolean).join('/');
                const path = [label, w.directory].filter(Boolean).join('/');
                const short = path.startsWith(volumeName + '/') ? path.slice(volumeName.length + 1) : path;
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
                      <span className="location-name" title={full}>
                        <FolderOpen size={17} aria-hidden="true" />
                        <span title={path}>{short}</span>
                        {status && <StatusBadge tone={problem ? 'warn' : 'active'}>{status}</StatusBadge>}
                      </span>
                      {columns.map((key, j) => {
                        const { label, tone } = watchCell(actual, j, init);
                        return (
                          <span className="watch-cell" key={key}>
                            <span className="location-mobile-label">{t(key)}</span>
                            {label ? (
                              <StatusBadge tone={tone}>
                                {t(label)}
                                {label === 'watchInitializing' && ' · ' + (actual?.watch_count ?? 0)}
                                {label === 'watchPartial' && (actual?.media_reason === 'watch_denied'
                                  ? ' · ' + t('watchChildShort') : count)}
                              </StatusBadge>
                            ) : (
                              '—'
                            )}
                          </span>
                        );
                      })}
                      <ChevronDown size={16} />
                    </button>
                    {open === i && (
                      <div className="location-edit watch-details">
                        <div className="settings-info-strip">
                          <span className="settings-info-label">{t('settingsWatchSource')}</span>
                          <span className="settings-info-value">{full}</span>
                        </div>
                        {!place && <p role="alert">{t('settingsWatchSourceMissing')}</p>}
                        {actual?.finalize_reason && (
                          <p className="location-reason" role="status">
                            {t('settingsWatchFinalize')} · {t(watchReason(actual.finalize_reason))}
                          </p>
                        )}
                        {actual?.media && !actual.disable_monitoring && (
                          <p className={actual.media_reason ? 'location-reason' : ''}>
                            {t('watchProgress')}
                            {count}
                            {actual.media_reason && ' · ' + t(watchReason(actual.media_reason))}
                            <br/>{t('watchDetail',{previous:actual.previous_count??'—',waiting:actual.waiting_directories??0,restored:actual.restored??0,checked:actual.checked??0,seconds:Math.round((actual.elapsed_ms??0)/1000)})}
                            {actual.recheck_pending && ' · '+t('watchRecheck')}
                            {actual.yield_reason && ' · '+t('watchYield')}
                          </p>
                        )}
                        <div className="bulk-options">
                          {flags.map(([key, text]) => (
                            <OptionSwitch
                              key={key}
                              checked={w[key]}
                              disabled={busy}
                              label={t(text)}
                              change={(next) =>
                                update(
                                  key === 'media'
                                    ? { media: next, media_directory: next ? w.paused_media_directory : undefined, paused_media_directory: next ? undefined : w.media_directory }
                                    : { [key]: next },
                                )
                              }
                            />
                          ))}
                        </div>
                        {w.media && <>
                          <div className="bulk-options">
                            <OptionSwitch checked={!w.disable_monitoring} disabled={busy} label={t('mediaWatchLinks')} change={on=>update({disable_monitoring: !on})}/>
                            <OptionSwitch checked={!w.disable_encoding} disabled={busy} label={t('mediaAllowEncode')} change={on=>update({disable_encoding: !on})}/>
                            <OptionSwitch checked={!w.disable_heif} disabled={busy} label={t('mediaAllowHEIF')} change={on=>update({disable_heif: !on})}/>
                          </div>
                          {(w.media_rules ?? []).map((rule, idx) => {
                            const change = (patch: Partial<typeof rule>) => update({
                              media_rules: w.media_rules?.map((value, j) => j === idx ? { ...value, ...patch } : value),
                            });
                            return <div className="bulk-options" key={rule.directory}>
                              <strong>{rule.directory}</strong>
                              <OptionSwitch checked={!w.disable_encoding && !rule.disable_encoding} disabled={busy || w.disable_encoding} label={t('mediaAllowEncode')} change={on => change({ disable_encoding: !on })} />
                              <OptionSwitch checked={!w.disable_heif && !rule.disable_heif} disabled={busy || w.disable_heif} label={t('mediaAllowHEIF')} change={on => change({ disable_heif: !on })} />
                              <button className="text-button" type="button" disabled={busy} onClick={() => update({media_rules: w.media_rules?.filter((_, j) => j !== idx)})}>{t('mediaRuleReset')}</button>
                            </div>;
                          })}
                          <button className="button" type="button" disabled={busy || !place || (w.media_rules?.length ?? 0) >= 64} onClick={() => setPicker('rule')}>{t('mediaRuleAdd')}</button>
                          {!w.disable_heif && <p className="settings-inline-hint">{t('mediaHEIFNote')}</p>}
                        </>}
                        <div className="location-tools">
                          <button
                            type="button"
                            className="button"
                            disabled={!place || busy || !!w.media_rules?.length}
                            onClick={() => setPicker('directory')}
                          >
                            {w.directory || t('settingsWatchEntire')}
                          </button>
                          {w.media && (
                            <button
                              type="button"
                              className="button"
                              disabled={busy || !place || !!w.media_rules?.length}
                              onClick={() => setPicker('media')}
                            >
                              {t('onlyMedia')} · {w.media_directory || t('settingsWatchEntire')}
                            </button>
                          )}
                          <button
                            type="button"
                            className="text-button danger-text"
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
                              path: [place.choice.path, picker !== 'directory' && w.directory, picker === 'rule' && w.media_directory]
                                .filter(Boolean)
                                .join('/'),
                            }}
                            volume={vol}
                            sourceBase={picker === 'rule' ? [scope, w.media_directory].filter(Boolean).join('/') : picker === 'media' ? scope : w.location_directory}
                            initial={picker === 'rule' ? '' : picker === 'media' ? w.media_directory : w.directory}
                            onClose={() => setPicker(undefined)}
                            onSelect={(loc) => {
                              if (picker === 'rule') {
                                const directory = loc.directory || '';
                                if (!directory || w.media_rules?.some(rule => rule.directory.toLowerCase() === directory.toLowerCase())) return;
                                update({media_rules: [...(w.media_rules ?? []), { directory, disable_heif: true, disable_encoding: true }]});
                                setPicker(undefined);
                                return;
                              }
                              update(
                                picker === 'media'
                                  ? { media_directory: loc.directory, media_rules: loc.directory === w.media_directory ? w.media_rules : undefined }
                                  : { directory: loc.directory || '', media_directory: undefined, paused_media_directory: undefined, media_rules: undefined },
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
            </FolderGroup>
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
