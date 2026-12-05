import { useEffect, useState } from 'react';
import { request, reason } from './api';
import { Empty, ErrorMessage, Modal } from './components';
import type { Translate } from './i18n';

interface ViewingTotal {
  media: string; version: string; title: string; mode?: string; viewer?: string; name?: string;
  plays: number; active_ms: number; duration_ms: number; covered_ms: number;
}
interface Report { days: number; truncated: boolean; media: ViewingTotal[]; viewers: ViewingTotal[] }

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
    return <div className="table-scroll"><table className="data-table"><thead><tr>
      <th>{t('name')}</th>{viewers ? <th>{t('watchViewer')}</th> : null}<th>{t('watchPlays')}</th>
      <th>{t('watchTime')}</th>{viewers ? <th>{t('watchCompletion')}</th> : null}
    </tr></thead><tbody>{items.map(item => <tr key={[item.media, item.version, item.viewer].join(':')}>
      <td>{item.title}<br /><small>{t('watchVersion')} {item.version.slice(0, 8)}</small></td>
      {viewers ? <td>{item.name || item.viewer}<br /><small>{t('shareMode_' + item.mode)}</small></td> : null}
      <td>{item.plays}</td><td>{t('watchMinutes', { minutes: (item.active_ms / 60000).toFixed(1) })}</td>
      {viewers ? <td>{Math.round(100 * item.covered_ms / Math.max(1, item.duration_ms))}%</td> : null}
    </tr>)}</tbody></table></div>;
  }
  return <Modal title={t('watchStatistics')} t={t} onClose={close}>
    {error ? <ErrorMessage t={t} code={error} /> : !report ? <Empty loading>{t('loading')}</Empty> :
      <>
        <p className="muted">{t('watchWindow', { days: report.days })}{report.truncated ? ' ' + t('watchTruncated') : ''}</p>
        {report.media.length ? table(report.media, false) : <Empty>{t('watchEmpty')}</Empty>}
        {report.viewers.length ? <><h3>{t('watchViewerDetails')}</h3>{table(report.viewers, true)}</> : null}
      </>}
  </Modal>;
}
