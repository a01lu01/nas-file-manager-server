import { useEffect, useState } from 'react';
import { Cpu, HardDrive, MemoryStick, RefreshCw, Server } from 'lucide-react';
import { bytes, reason, request } from '../api';
import { CardHeading, StatusBadge } from '../admin-ui';
import { Empty, ErrorMessage } from '../components';
import type { Translate } from '../i18n';
import type { NasStatusResponse, NasStatusState } from './settings-model';

const POLL_INTERVAL_MS = 10_000;

function stateTone(state: NasStatusState): 'ok' | 'warn' | '' {
  if (state === 'available') return 'ok';
  if (state === 'stale') return 'warn';
  return '';
}

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.min(100, Math.max(0, value));
}

function formatSampleTime(ms: number | undefined, t: Translate): string {
  if (typeof ms !== 'number' || !Number.isFinite(ms) || ms <= 0) {
    return t('nasStatusNeverSampled');
  }
  try {
    return new Intl.DateTimeFormat(undefined, {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    }).format(ms);
  } catch {
    return new Date(ms).toISOString();
  }
}

export function NasStatusView({
  data,
  loading,
  error,
  onRefresh,
  t,
}: {
  data?: NasStatusResponse;
  loading: boolean;
  error?: string;
  onRefresh?: () => void;
  t: Translate;
}) {
  const cpuValue = data?.cpu.value;
  const cpuPercent = cpuValue ? clampPercent(cpuValue.usage_percent) : undefined;
  const memValue = data?.memory.value;
  const memPercent = memValue ? clampPercent(memValue.usage_percent) : undefined;
  const volumes = data?.storage.value ?? [];

  return (
    <div className="settings-stack nas-status-page">
      <section className="settings-card">
        <div className="settings-card-body nas-status-overview">
          <div className="nas-status-overview-info">
            <span className="nas-status-host-badge">
              <Server size={15} aria-hidden="true" />
              <strong>{t('nasStatusHostTitle')}</strong>
            </span>
            <span className="nas-status-overview-meta">
              {t('nasStatusSampledAt', { time: formatSampleTime(data?.sampled_ms, t) })}
            </span>
            <span className="nas-status-overview-meta">
              {t('nasStatusRefreshInterval', { seconds: data?.sample_interval_seconds ?? 10 })}
            </span>
          </div>
          {onRefresh ? (
            <button type="button" className="button" disabled={loading} onClick={onRefresh}>
              <RefreshCw size={15} className={loading ? 'spin' : undefined} aria-hidden="true" />
              {t('refresh')}
            </button>
          ) : null}
        </div>
      </section>

      {error ? <ErrorMessage code={error} t={t} /> : null}

      {!data ? (
        error ? null : <Empty loading>{t('loading')}</Empty>
      ) : (
        <>
          <p className="settings-inline-hint">{t('nasStatusHostNote')}</p>

          <div className="nas-status-grid">
            <section className="settings-card nas-status-card">
              <div className="nas-status-card-head">
                <div className="nas-status-card-title">
                  <span className="nas-status-icon is-cpu" aria-hidden="true">
                    <Cpu size={17} />
                  </span>
                  <h3>{t('nasStatusCpu')}</h3>
                </div>
                <StatusBadge tone={stateTone(data.cpu.status)}>
                  {t('nasStatusState_' + data.cpu.status)}
                </StatusBadge>
              </div>
              <div className="settings-card-body nas-status-card-body">
                <div className="nas-status-metric">
                  <strong>
                    {cpuPercent !== undefined ? `${cpuValue!.usage_percent.toFixed(1)}%` : '—'}
                  </strong>
                  <span>{t('nasStatusUsage')}</span>
                </div>
                <div
                  className={`nas-status-bar is-${data.cpu.status}`}
                  role="progressbar"
                  aria-label={t('nasStatusCpu')}
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-valuenow={cpuPercent !== undefined ? Math.round(cpuPercent) : undefined}
                >
                  <span
                    className={cpuPercent !== undefined && cpuPercent >= 85 ? 'is-high' : undefined}
                    style={{ width: `${cpuPercent ?? 0}%` }}
                  />
                </div>
                <div className="nas-status-meta">
                  <span>{t('nasStatusSampledAt', { time: formatSampleTime(data.cpu.sampled_ms, t) })}</span>
                  {data.cpu.status === 'stale' ? (
                    <span className="nas-status-note is-warn">{t('nasStatusStaleHint')}</span>
                  ) : data.cpu.status === 'unavailable' ? (
                    <span className="nas-status-note">{t('nasStatusUnavailableHint')}</span>
                  ) : null}
                </div>
              </div>
            </section>

            <section className="settings-card nas-status-card">
              <div className="nas-status-card-head">
                <div className="nas-status-card-title">
                  <span className="nas-status-icon is-memory" aria-hidden="true">
                    <MemoryStick size={17} />
                  </span>
                  <h3>{t('nasStatusMemory')}</h3>
                </div>
                <StatusBadge tone={stateTone(data.memory.status)}>
                  {t('nasStatusState_' + data.memory.status)}
                </StatusBadge>
              </div>
              <div className="settings-card-body nas-status-card-body">
                <div className="nas-status-metric">
                  <strong>
                    {memPercent !== undefined ? `${memValue!.usage_percent.toFixed(1)}%` : '—'}
                  </strong>
                  <span>
                    {memValue ? `${bytes(memValue.used_bytes)} / ${bytes(memValue.total_bytes)}` : t('nasStatusUsage')}
                  </span>
                </div>
                <div
                  className={`nas-status-bar is-${data.memory.status}`}
                  role="progressbar"
                  aria-label={t('nasStatusMemory')}
                  aria-valuemin={0}
                  aria-valuemax={100}
                  aria-valuenow={memPercent !== undefined ? Math.round(memPercent) : undefined}
                >
                  <span
                    className={memPercent !== undefined && memPercent >= 85 ? 'is-high' : undefined}
                    style={{ width: `${memPercent ?? 0}%` }}
                  />
                </div>
                <dl className="nas-status-kv">
                  <div>
                    <dt>{t('nasStatusUsed')}</dt>
                    <dd>{memValue ? bytes(memValue.used_bytes) : '—'}</dd>
                  </div>
                  <div>
                    <dt>{t('nasStatusAvailable')}</dt>
                    <dd>{memValue ? bytes(memValue.available_bytes) : '—'}</dd>
                  </div>
                  <div>
                    <dt>{t('nasStatusTotal')}</dt>
                    <dd>{memValue ? bytes(memValue.total_bytes) : '—'}</dd>
                  </div>
                </dl>
                <div className="nas-status-meta">
                  <span>{t('nasStatusSampledAt', { time: formatSampleTime(data.memory.sampled_ms, t) })}</span>
                  {data.memory.status === 'stale' ? (
                    <span className="nas-status-note is-warn">{t('nasStatusStaleHint')}</span>
                  ) : data.memory.status === 'unavailable' ? (
                    <span className="nas-status-note">{t('nasStatusUnavailableHint')}</span>
                  ) : null}
                </div>
              </div>
            </section>
          </div>

          <section className="settings-card">
            <CardHeading icon={HardDrive} title={t('nasStatusStorage')} count={data.storage.value?.length}>
              <StatusBadge tone={stateTone(data.storage.status)}>
                {t('nasStatusState_' + data.storage.status)}
              </StatusBadge>
            </CardHeading>
            <div className="settings-card-body">
              {data.storage.status === 'unavailable' && !volumes.length ? (
                <Empty>{t('nasStatusUnavailableHint')}</Empty>
              ) : !volumes.length ? (
                <Empty>{t('nasStatusStorageEmpty')}</Empty>
              ) : (
                <div className="monitor-table-wrap nas-status-table-wrap">
                  <table className="monitor-data-table nas-status-table">
                    <thead>
                      <tr>
                        <th>{t('nasStatusColVolume')}</th>
                        <th className="monitor-col-center">{t('nasStatusColState')}</th>
                        <th>{t('nasStatusColUsage')}</th>
                        <th className="monitor-col-right">{t('nasStatusColUsed')}</th>
                        <th className="monitor-col-right">{t('nasStatusColAvailable')}</th>
                        <th className="monitor-col-right">{t('nasStatusColTotal')}</th>
                      </tr>
                    </thead>
                    <tbody>
                      {volumes.map(volume => {
                        const cap = volume.value;
                        const percent = cap && cap.total_bytes > 0
                          ? clampPercent((cap.used_bytes / cap.total_bytes) * 100)
                          : undefined;
                        return (
                          <tr key={volume.id}>
                            <td data-label={t('nasStatusColVolume')}>
                              <div className="nas-status-vol-cell">
                                <strong>{volume.label || volume.id}</strong>
                                {volume.label ? <code>{volume.id}</code> : null}
                              </div>
                            </td>
                            <td data-label={t('nasStatusColState')} className="monitor-col-center">
                              <StatusBadge tone={stateTone(volume.status)}>
                                {t('nasStatusState_' + volume.status)}
                              </StatusBadge>
                            </td>
                            <td data-label={t('nasStatusColUsage')}>
                              {percent !== undefined ? (
                                <div className="nas-status-vol-usage">
                                  <div
                                    className={`nas-status-bar is-${volume.status}`}
                                    role="progressbar"
                                    aria-label={volume.label || volume.id}
                                    aria-valuemin={0}
                                    aria-valuemax={100}
                                    aria-valuenow={Math.round(percent)}
                                  >
                                    <span
                                      className={percent >= 90 ? 'is-high' : undefined}
                                      style={{ width: `${percent}%` }}
                                    />
                                  </div>
                                  <span className="nas-status-vol-pct">{percent.toFixed(1)}%</span>
                                </div>
                              ) : (
                                <span className="nas-muted-dash">—</span>
                              )}
                            </td>
                            <td data-label={t('nasStatusColUsed')} className="monitor-col-right monitor-num-cell">
                              {cap ? bytes(cap.used_bytes) : '—'}
                            </td>
                            <td data-label={t('nasStatusColAvailable')} className="monitor-col-right monitor-num-cell">
                              {cap ? bytes(cap.available_bytes) : '—'}
                            </td>
                            <td data-label={t('nasStatusColTotal')} className="monitor-col-right monitor-num-cell">
                              {cap ? bytes(cap.total_bytes) : '—'}
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
              <div className="nas-status-meta nas-status-footnote">
                <span>{t('nasStatusStorageFootnote')}</span>
                <span>{t('nasStatusSampledAt', { time: formatSampleTime(data.storage.sampled_ms, t) })}</span>
              </div>
            </div>
          </section>
        </>
      )}
    </div>
  );
}

export function NasStatusSection({ t }: { t: Translate }) {
  const [data, setData] = useState<NasStatusResponse>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [tick, setTick] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    let active = false;

    async function load() {
      if (document.hidden || active || controller.signal.aborted) return;
      active = true;
      setLoading(true);
      try {
        const snapshot = await request<NasStatusResponse>('nas/status', { signal: controller.signal });
        if (!controller.signal.aborted) {
          setData(snapshot);
          setError('');
        }
      } catch (failure) {
        if (!controller.signal.aborted) {
          setError(reason(failure));
        }
      } finally {
        active = false;
        if (!controller.signal.aborted) {
          setLoading(false);
          if (!document.hidden) {
            timer = window.setTimeout(() => { void load(); }, POLL_INTERVAL_MS);
          }
        }
      }
    }

    function onVisibilityChange() {
      if (timer !== undefined) window.clearTimeout(timer);
      if (!document.hidden) void load();
    }

    document.addEventListener('visibilitychange', onVisibilityChange);
    void load();
    return () => {
      controller.abort();
      if (timer !== undefined) window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [tick]);

  return (
    <NasStatusView
      data={data}
      loading={loading}
      error={error}
      onRefresh={() => setTick(value => value + 1)}
      t={t}
    />
  );
}
