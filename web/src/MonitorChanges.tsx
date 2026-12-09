import { useEffect, useRef, useState } from 'react';
import { History } from 'lucide-react';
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

const CHANGE_FILTER_KINDS = ['created', 'renamed', 'moved', 'removed', 'path_changed', 'gap'] as const;

function changeKindTone(kind: string): string {
  if (kind === 'created') return 'is-ok';
  if (kind === 'renamed' || kind === 'moved') return 'is-active';
  if (kind === 'path_changed') return 'is-warn';
  if (kind === 'removed' || kind === 'gap') return 'is-danger';
  return '';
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
  const numbers = new Intl.NumberFormat(language);
  const changes = page?.changes ?? [];

  return <div className="monitor-card monitor-history">
    <div className="monitor-card-note">
      <div className="monitor-card-note-text">
        <History size={15} />
        <span>{t('monitor_history_hint')}</span>
      </div>
      {page ? <span className="monitor-retention-pill">
        {t('monitor_history_retention', { days: page.retention_days, count: page.max_records })}
        {page.removed_count ? ` · ${t('monitor_history_pruned', { count: page.removed_count })}` : ''}
      </span> : null}
    </div>
    <RecordFilters
      embedded
      scope={root}
      value={filter}
      states={CHANGE_FILTER_KINDS.map(value => ({ value, label: t(`monitor_change_${value}`) }))}
      onChange={setFilter}
      t={t}
      onExport={signal => exportRecords<Page, Change>(
        'file-monitoring/changes',
        root,
        filter,
        result => result.changes,
        [t('monitor_old_path'), t('monitor_col_change_type'), t('monitor_new_path'), t('monitor_observed')],
        item => [item.old_path, t(`monitor_change_${item.kind}`), item.new_path, new Date(item.observed_ms).toISOString()],
        signal,
      )}
    />
    {error ? <div className="monitor-filters-error"><ErrorMessage code={error} t={t} /></div> : null}
    {changes.length ? <div className="monitor-table-wrap">
      <table className="monitor-data-table">
        <thead>
          <tr>
            <th>{t('monitor_old_path')}</th>
            <th>{t('monitor_col_change_type')}</th>
            <th>{t('monitor_new_path')}</th>
            <th className="monitor-col-center">{t('monitor_observed')}</th>
          </tr>
        </thead>
        <tbody>
          {changes.map(item => <tr key={item.sequence} className={item.kind === 'gap' || item.kind === 'removed' ? 'is-attention-row' : undefined}>
            <td data-label={t('monitor_old_path')}>
              <div className="monitor-path-cell">
                {item.old_path ? <span className="monitor-path-main">{item.old_path}</span> : <span className="monitor-empty-dash">—</span>}
              </div>
            </td>
            <td data-label={t('monitor_col_change_type')}>
              <div className="monitor-state-cell">
                <div className="monitor-meta-row">
                  <span className={`monitor-badge ${changeKindTone(item.kind)}`}>{t(`monitor_change_${item.kind}`)}</span>
                  <span className="monitor-mini-tag">{t(item.directory ? 'monitor_folder' : 'monitor_file')}</span>
                </div>
                {item.reason ? <p className="monitor-path-sub">{t(`monitor_${item.reason}`)}</p> : null}
              </div>
            </td>
            <td data-label={t('monitor_new_path')}>
              <div className="monitor-path-cell">
                {item.new_path ? <span className="monitor-path-main">{item.new_path}</span> : <span className="monitor-empty-dash">—</span>}
              </div>
            </td>
            <td data-label={t('monitor_observed')} className="monitor-time-cell monitor-col-center">
              <time dateTime={new Date(item.observed_ms).toISOString()}>{date.format(item.observed_ms)}</time>
            </td>
          </tr>)}
        </tbody>
      </table>
    </div> : <Empty loading={busy}>{t(busy ? 'loading' : 'monitor_history_empty')}</Empty>}
    <div className="monitor-footer">
      <div className="monitor-footer-meta">
        <span>{t('monitor_footer_loaded', { count: numbers.format(changes.length) })}</span>
        <span>·</span>
        <span>{t(page?.more ? 'monitor_footer_more' : 'monitor_footer_end')}</span>
      </div>
      {page?.more ? <button type="button" className="button" disabled={busy} onClick={loadMore}>{t('loadMore')}</button> : null}
    </div>
  </div>;
}
