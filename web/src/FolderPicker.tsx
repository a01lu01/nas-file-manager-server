import { useEffect, useState } from 'react';
import { Folder, ArrowUp } from 'lucide-react';
import { type Entry, type Root, type Listing, join, parentOf, query, reason, request } from './api';
import { Breadcrumb, Empty, ErrorMessage } from './components';
import type { Translate } from './i18n';

export function FolderPicker({ root, initialPath, sources, onChoose, t, busy, action = 'copy' }: { action?: 'copy' | 'move'; root: Root; initialPath: string; sources: string[]; onChoose: (path: string) => void; t: Translate; busy: boolean }) {
  const [path, setPath] = useState(initialPath);
  const [items, setItems] = useState<Entry[]>([]);
  const [cursor, setCursor] = useState('');
  const [more, setMore] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [after, setAfter] = useState('');
  const invalid = sources.some(source => path === source || path.startsWith(`${source}/`));
  useEffect(() => {
    const controller = new AbortController(); setLoading(true); setError('');
    request<Listing>(`files?${query({ root: root.id, path, after, limit: '200' })}`, { signal: controller.signal })
      .then(value => { if (controller.signal.aborted) return; setItems(previous => after ? [...previous, ...value.items] : value.items); setCursor(value.next_after); setMore(value.more); })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [root.id, path, after]);
  function navigate(value: string) { setItems([]); setAfter(''); setPath(value); }
  return <><Breadcrumb root={root.label} path={path} navigate={navigate} t={t} />
    {path !== '.' ? <button className="text-button" onClick={() => navigate(parentOf(path))}><ArrowUp size={16} />{t('back')}</button> : null}
    {error ? <ErrorMessage code={error} t={t} /> : null}
    <div className="folder-picker">{loading && !items.length ? <Empty loading>{t('loading')}</Empty> : items.filter(item => item.directory).map(item => <button key={item.name} onClick={() => navigate(join(path, item.name))}><Folder size={19} /><span>{item.name}</span></button>)}
      {!loading && !items.some(item => item.directory) ? <Empty>{t('empty')}</Empty> : null}
      {more ? <button disabled={loading} onClick={() => setAfter(cursor)}>{t('loadMore')}</button> : null}
    </div>
    <div className="modal-actions"><button className="primary" disabled={invalid || busy || loading || !!error} onClick={() => onChoose(path)}>{t(busy ? 'busy' : action === 'move' ? 'moveHere' : 'copyHere')}</button></div>
  </>;
}
