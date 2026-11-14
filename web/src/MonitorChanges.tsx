import { useEffect, useRef, useState } from 'react';
import { request, query, reason } from './api';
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
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const moreRequest = useRef<AbortController>();
  useEffect(() => {
    const controller = new AbortController();
    moreRequest.current?.abort();
    setBusy(true); setError(''); setPage(undefined);
    request<Page>(`file-monitoring/changes?${query({ root })}`, { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) setPage(value); })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => { controller.abort(); moreRequest.current?.abort(); };
  }, [root, revision]);

  async function loadMore() {
    if (busy || !page?.more) return;
    const controller = new AbortController(); moreRequest.current = controller;
    setBusy(true); setError('');
    try {
      const next = await request<Page>(`file-monitoring/changes?${query({ root, before: String(page.next_before) })}`, { signal: controller.signal });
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
    {page?.changes.length ? <ol className="monitor-change-list">{page.changes.map(item => <li key={item.sequence}>
      <div className="monitor-change-heading"><strong>{t(`monitor_change_${item.kind}`)}{item.kind === 'gap' ? '' : ` · ${t(item.directory ? 'monitor_folder' : 'monitor_file')}`}</strong><time dateTime={new Date(item.observed_ms).toISOString()}>{date.format(item.observed_ms)}</time></div>
      {item.old_path ? <p className="monitor-change-path"><span className="muted">{t('monitor_old_path')} </span>{item.old_path}</p> : null}
      {item.new_path ? <p className="monitor-change-path"><span className="muted">{t('monitor_new_path')} </span>{item.new_path}</p> : null}
      {item.reason ? <p className="muted">{t(`monitor_${item.reason}`)}</p> : null}
    </li>)}</ol> : <Empty loading={busy}>{t(busy ? 'loading' : 'monitor_history_empty')}</Empty>}
    {page?.more ? <div className="load-more"><button className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button></div> : null}
  </div>;
}
