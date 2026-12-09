import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Download, RotateCcw, Search } from 'lucide-react';
import { query, reason, request } from './api';
import { ErrorMessage } from './components';
import type { Translate } from './i18n';

export interface RecordFilter {
  q: string;
  directory: string;
  state: string;
  from: string;
  through: string;
}
export const emptyRecordFilter: RecordFilter = { q: '', directory: '', state: '', from: '', through: '' };

function dateBoundary(value: string, followingDay = false) {
  if (!value) return '';
  const date = new Date(value + 'T00:00:00');
  if (followingDay) date.setDate(date.getDate() + 1);
  return String(date.getTime());
}

interface CursorPage { more: boolean; next_before: string | number }

function recordsURL(endpoint: string, root: string, filter: RecordFilter, before: string | number) {
  return endpoint + '?' + query({ root, before: String(before), q: filter.q, directory: filter.directory,
    state: filter.state, from_ms: dateBoundary(filter.from), until_ms: dateBoundary(filter.through, true) });
}

export async function recordPage<P extends CursorPage>(
  endpoint: string, root: string, filter: RecordFilter, rows: (page: P) => readonly unknown[],
  signal: AbortSignal, before: string | number = '',
): Promise<P> {
  for (;;) {
    const page = await request<P>(recordsURL(endpoint, root, filter, before), { signal });
    if (rows(page).length || !page.more) return page;
    if (!page.next_before || page.next_before === before) throw new Error('storage_failure');
    before = page.next_before;
  }
}

function csvRow(values: readonly (string | number | undefined)[]) {
  return values.map(value => {
    const cell = value === undefined ? '' : String(value);
    const safe = /^[\s\uFEFF]*[=+@-]/u.test(cell) ? "'" + cell : cell;
    return '"' + safe.replaceAll('"', '""') + '"';
  }).join(',') + '\r\n';
}

export async function exportRecords<P extends CursorPage, Row>(
  endpoint: string, root: string, filter: RecordFilter, rows: (page: P) => readonly Row[],
  headers: string[], cells: (row: Row) => readonly (string | number | undefined)[], signal: AbortSignal,
) {
  const parts = ['\uFEFF', csvRow(headers)];
  let before: string | number = '';
  for (;;) {
    const page: P = await recordPage<P>(endpoint, root, filter, rows, signal, before);
    parts.push(rows(page).map(row => csvRow(cells(row))).join(''));
    if (!page.more) break;
    if (!page.next_before || page.next_before === before) throw new Error('storage_failure');
    before = page.next_before;
  }
  if (signal.aborted) return;
  const url = URL.createObjectURL(new Blob(parts, { type: 'text/csv;charset=utf-8' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = endpoint.replaceAll('/', '-') + '.csv';
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export function RecordFilters({ scope, value, states, embedded = false, onChange, onExport, t }: {
  scope: string;
  value: RecordFilter;
  states: readonly { value: string; label: string }[];
  embedded?: boolean;
  onChange: (filter: RecordFilter) => void;
  onExport: (signal: AbortSignal) => Promise<unknown>;
  t: Translate;
}) {
  const exportRequest = useRef<AbortController>();
  const [exporting, setExporting] = useState(false);
  const [error, setError] = useState('');
  const [resetCount, setResetCount] = useState(0);
  useEffect(() => {
    return () => { exportRequest.current?.abort(); };
  }, [scope, value]);

  function apply(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    setError('');
    onChange({ q: String(fields.get('q') ?? '').trim(), directory: String(fields.get('directory') ?? '').trim(),
      state: String(fields.get('state') ?? ''), from: String(fields.get('from') ?? ''), through: String(fields.get('through') ?? '') });
  }

  function reset() {
    setError('');
    setResetCount(count => count + 1);
    onChange(emptyRecordFilter);
  }

  async function download() {
    if (exportRequest.current) {
      exportRequest.current.abort();
      return;
    }
    const controller = new AbortController();
    exportRequest.current = controller;
    setExporting(true);
    setError('');
    try { await onExport(controller.signal); }
    catch (failure) { if (!controller.signal.aborted) setError(reason(failure)); }
    finally {
      if (exportRequest.current === controller) {
        exportRequest.current = undefined;
        setExporting(false);
      }
    }
  }

  const hasFilter = Boolean(value.q || value.directory || value.state || value.from || value.through);

  if (embedded) {
    return <>
      <form className="monitor-filters" onSubmit={apply} key={`${scope}-${resetCount}`}>
        <label className="monitor-filter-field is-search">
          <span>{t('recordQuery')}</span>
          <div className="monitor-search-box">
            <Search size={15} />
            <input name="q" type="search" defaultValue={value.q} maxLength={512} placeholder={t('recordQuery')} />
          </div>
        </label>
        <label className="monitor-filter-field">
          <span>{t('recordDirectory')}</span>
          <input name="directory" defaultValue={value.directory} maxLength={4096} placeholder={t('recordDirectory')} />
        </label>
        <label className="monitor-filter-field">
          <span>{t('recordState')}</span>
          <select name="state" defaultValue={value.state}>
            <option value="">{t('recordAll')}</option>
            {states.map(item => <option key={item.value} value={item.value}>{item.label}</option>)}
          </select>
        </label>
        <label className="monitor-filter-field is-date">
          <span>{t('recordFrom')}</span>
          <input name="from" type="date" defaultValue={value.from} />
        </label>
        <label className="monitor-filter-field is-date">
          <span>{t('recordThrough')}</span>
          <input name="through" type="date" defaultValue={value.through} />
        </label>
        <div className="monitor-filters-actions">
          <button type="submit" className="button"><Search size={15} />{t('search')}</button>
          <button type="button" className="button" disabled={!hasFilter} onClick={reset}><RotateCcw size={15} />{t('recordReset')}</button>
          <button type="button" className="button" onClick={download}><Download size={15} />{t(exporting ? 'recordStopExport' : 'recordExport')}</button>
        </div>
      </form>
      {error ? <div className="monitor-filters-error"><ErrorMessage code={error} t={t} /></div> : null}
    </>;
  }

  return <>
    <form className="record-filters" onSubmit={apply} key={scope}>
      <label>{t('recordQuery')}<input name="q" type="search" defaultValue={value.q} maxLength={512} /></label>
      <label>{t('recordDirectory')}<input name="directory" defaultValue={value.directory} maxLength={4096} /></label>
      <label>{t('recordState')}<select name="state" defaultValue={value.state}>
        <option value="">{t('recordAll')}</option>
        {states.map(item => <option key={item.value} value={item.value}>{item.label}</option>)}
      </select></label>
      <label>{t('recordFrom')}<input name="from" type="date" defaultValue={value.from} /></label>
      <label>{t('recordThrough')}<input name="through" type="date" defaultValue={value.through} /></label>
      <button className="button"><Search size={16} />{t('search')}</button>
      <button type="button" className="button" onClick={download}><Download size={16} />{t(exporting ? 'recordStopExport' : 'recordExport')}</button>
    </form>
    {error ? <ErrorMessage code={error} t={t} /> : null}
  </>;
}
