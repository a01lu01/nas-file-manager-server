import { useEffect, useState } from 'react';
import { request, reason } from './api';
import { Empty, ErrorMessage, Modal } from './components';
import type { Translate } from './i18n';

interface ViewingTotal {
  media: string;
  version: string;
  title: string;
  mode?: string;
  viewer?: string;
  name?: string;
  plays: number;
  active_ms: number;
  duration_ms: number;
  covered_ms: number;
}
interface Report {
  days: number;
  truncated: boolean;
  media: ViewingTotal[];
  viewers: ViewingTotal[];
}

export function ShareStatistics({ id, t, close }: { id: string; t: Translate; close: () => void }) {
  const [report, setReport] = useState<Report>();
  const [error, setError] = useState('');
  useEffect(() => {
    const task = new AbortController();
    request<Report>('shares/' + encodeURIComponent(id) + '/statistics', { signal: task.signal })
      .then(data => { if (!task.signal.aborted) setReport(data); })
      .catch(error => { if (!task.signal.aborted) setError(reason(error)); });
    return () => task.abort();
  }, [id]);

  function table(items: ViewingTotal[], viewers: boolean) {
    return <div className="share-stats-table-wrap">
      <table className="share-stats-table">
        <thead>
          <tr>
            <th>{t('name')}</th>
            {viewers ? <th>{t('watchViewer')}</th> : null}
            <th className="is-num">{t('watchPlays')}</th>
            <th className="is-num">{t('watchTime')}</th>
            {viewers ? <th className="is-num">{t('watchCompletion')}</th> : null}
          </tr>
        </thead>
        <tbody>
          {items.map(item => <tr key={[item.media, item.version, item.viewer].join(':')}>
            <td>
              {item.title}
              <small>{t('watchVersion')} {item.version.slice(0, 8)}</small>
            </td>
            {viewers ? <td>
              {item.name || item.viewer}
              <small>{t('shareMode_' + item.mode)}</small>
            </td> : null}
            <td className="is-num">{item.plays}</td>
            <td className="is-num">{t('watchMinutes', { minutes: (item.active_ms / 60000).toFixed(1) })}</td>
            {viewers ? <td className="is-num">{Math.round(100 * item.covered_ms / Math.max(1, item.duration_ms))}%</td> : null}
          </tr>)}
        </tbody>
      </table>
    </div>;
  }

  const totalPlays = report ? report.media.reduce((sum, item) => sum + item.plays, 0) : 0;
  const totalMinutes = report ? (report.media.reduce((sum, item) => sum + item.active_ms, 0) / 60000).toFixed(1) : '0.0';
  const viewerCount = report ? report.viewers.length : 0;

  return <Modal title={t('watchStatistics')} t={t} onClose={close}>
    <div className="share-stats-panel">
      {error ? <ErrorMessage t={t} code={error} /> : !report ? <Empty loading>{t('loading')}</Empty> : <>
        <p className="muted">{t('watchWindow', { days: report.days })}{report.truncated ? ' ' + t('watchTruncated') : ''}</p>
        <div className="share-stats-kpi-grid">
          <div className="share-stats-kpi">
            <span>{t('shares_stats_total_plays')}</span>
            <strong>{totalPlays}</strong>
          </div>
          <div className="share-stats-kpi">
            <span>{t('shares_stats_total_minutes')}</span>
            <strong>{t('watchMinutes', { minutes: totalMinutes })}</strong>
          </div>
          <div className="share-stats-kpi">
            <span>{t('shares_stats_viewer_count')}</span>
            <strong>{viewerCount}</strong>
          </div>
        </div>
        {report.media.length ? table(report.media, false) : <Empty>{t('watchEmpty')}</Empty>}
        {report.viewers.length ? <>
          <h3 className="share-stats-subtitle">{t('watchViewerDetails')}</h3>
          {table(report.viewers, true)}
        </> : null}
      </>}
    </div>
  </Modal>;
}
