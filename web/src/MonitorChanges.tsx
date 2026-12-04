import { useEffect, useRef, useState } from 'react';
import { reason } from './api';
import { emptyRecordFilter, exportRecords, RecordFilters, recordPage } from './RecordFilters';
import { Empty, ErrorMessage } from './components';
import type { Language, Translate } from './i18n';

interface Change {
  sequence: number;
  kind: string;
  directory: boolean;
  old_path?: string;
  new_path?: string;
  observed_ms: number;
  reason?: string;
}
interface Page {
  changes: Change[];
  more: boolean;
  next_before: number;
  removed_count: number;
  retention_days: number;
  max_records: number;
}

export function MonitorChanges({ root, revision, t, language }: { root: string; revision: number; t: Translate; language: Language }) {
  const [page, setPage] = useState<Page>();
  const [filter, setFilter] = useState(emptyRecordFilter);
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const moreRequest = useRef<AbortController>();
  useEffect(() => {
    const controller = new AbortController();
    moreRequest.current?.abort();
    setBusy(true); setError(''); setPage(undefined);
    recordPage<Page>('file-monitoring/changes', root, filter, value => value.changes, controller.signal)
      .then(value => { if (!controller.signal.aborted) setPage(value); })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => { controller.abort(); moreRequest.current?.abort(); };
  }, [root, revision, filter]);

  async function loadMore() {
    if (busy || !page?.more) return;
    const controller = new AbortController(); moreRequest.current = controller;
    setBusy(true); setError('');
    try {
      const next = await recordPage<Page>('file-monitoring/changes', root, filter, value => value.changes, controller.signal, page.next_before);
      if (!controller.signal.aborted) setPage(previous => {
        const known = new Set(previous?.changes.map(item => item.sequence));
        return { ...next, changes: [...(previous?.changes ?? []), ...next.changes.filter(item => !known.has(item.sequence))] };
      });
    } catch (error) { if (!controller.signal.aborted) setError(reason(error)); }
    finally { if (!controller.signal.aborted) setBusy(false); }
  }

  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' });
  return <div className="monitor-history">
    <p className="muted monitor-help">{t('monitor_history_hint')}</p>
    {page ? <p className="muted">{t('monitor_history_retention', { days: page.retention_days, count: page.max_records })}{page.removed_count ? ` ${t('monitor_history_pruned', { count: page.removed_count })}` : ''}</p> : null}
    {error ? <ErrorMessage code={error} t={t} /> : null}
    <RecordFilters scope={root} value={filter} states={['created', 'renamed', 'moved', 'deleted', 'location_changed', 'gap'].map(value => ({ value, label: t(`monitor_change_${value}`) }))}
      onChange={setFilter} t={t} onExport={signal => exportRecords<Page, Change>('file-monitoring/changes', root, filter, result => result.changes,
        [t('recordState'), t('monitor_old_path'), t('monitor_new_path'), t('monitor_observed')],
        item => [t(`monitor_change_${item.kind}`), item.old_path, item.new_path, new Date(item.observed_ms).toISOString()], signal)} />
    {page?.changes.length ? <div className="file-table-wrap"><table className="file-table monitor-table">
      <thead><tr><th>{t('recordState')}</th><th>{t('monitor_old_path')}</th><th>{t('monitor_new_path')}</th><th className="column-date">{t('monitor_observed')}</th></tr></thead>
      <tbody>{page.changes.map(item => <tr key={item.sequence}>
        <td>{t(`monitor_change_${item.kind}`)}{item.reason ? <p className="muted">{t(`monitor_${item.reason}`)}</p> : null}</td>
        <td className="monitor-path">{item.old_path || '—'}</td><td className="monitor-path">{item.new_path || '—'}</td>
        <td className="column-date"><time dateTime={new Date(item.observed_ms).toISOString()}>{date.format(item.observed_ms)}</time></td>
      </tr>)}</tbody>
    </table></div> : <Empty loading={busy}>{t(busy ? 'loading' : 'monitor_history_empty')}</Empty>}
    {page?.more ? <div className="load-more"><button className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button></div> : null}
  </div>;
}
