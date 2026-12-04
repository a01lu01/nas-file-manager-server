import { useEffect, useState } from 'react';
import { Play, RotateCw } from 'lucide-react';
import { bytes, post, query, reason, request, type Root } from './api';
import { Empty, ErrorMessage, Modal } from './components';
import type { Translate } from './i18n';

interface MediaTask {
  id: string;
  path: string;
  state: string;
  source_bytes: number;
  output_bytes?: number;
  can_approve?: boolean;
  decision?: string;
  report?: { outcome: string; observations: string[]; failure_code?: string };
}

export function MediaTasks({ roots, t }: { roots: Root[]; t: Translate }) {
  const available = roots.filter(item => item.monitoring && item.permissions.includes('video_manage'));
  const [selected, setSelected] = useState('');
  const root = available.find(item => item.id === selected)?.id ?? available[0]?.id ?? '';
  const [items, setItems] = useState<MediaTask[]>();
  const [reload, setReload] = useState(0);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!root) return;
    const controller = new AbortController();
    setItems(undefined);
    setError('');
    setPreview('');
    request<{items: MediaTask[]}>('media-tasks?' + query({root}), {signal: controller.signal})
      .then(value => { if (!controller.signal.aborted) setItems(value.items); })
      .catch(failure => { if (!controller.signal.aborted) setError(reason(failure)); });
    return () => controller.abort();
  }, [root, reload]);

  async function decide(task: MediaTask, decision: 'approved' | 'rework') {
    if (saving) return;
    setSaving(true);
    setError('');
    try {
      await post('media-tasks/' + encodeURIComponent(task.id) + '/review', {root_id: root, decision});
      setItems(current => current?.map(item => item.id === task.id ? {...item, decision} : item));
      setPreview('');
    } catch (failure) { setError(reason(failure)); }
    finally { setSaving(false); }
  }

  if (!root) return null;
  const reviewed = items?.find(item => item.id === preview);
  return <section className="media-tasks">
    <h2>{t('settingsMedia')}</h2>
    <div className="monitor-toolbar">
      <select className="root-select" aria-label={t('locations')} value={root} disabled={saving} onChange={event => setSelected(event.target.value)}>
        {available.map(item => <option key={item.id} value={item.id}>{item.label || item.id}</option>)}
      </select>
      <button className="button" disabled={saving} onClick={() => setReload(value => value + 1)}><RotateCw size={16} />{t('refresh')}</button>
    </div>
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {items?.length ? <div className="file-table-wrap"><table className="file-table video-table">
      <thead><tr><th>{t('video_source')}</th><th>{t('recordState')}</th><th>{t('size')}</th><th>{t('details')}</th></tr></thead>
      <tbody>{items.map(task => <tr key={task.id}>
        <td>{task.path}</td>
        <td>{task.decision ? t('mediaReview_' + task.decision) : task.output_bytes && task.report?.outcome !== 'input_failed'
          ? t('mediaReview_pending') : t('mediaTask_' + (task.report?.outcome ?? task.state))}</td>
        <td>{bytes(task.source_bytes)}{task.output_bytes ? ' → ' + bytes(task.output_bytes) : ''}</td>
        <td>{task.output_bytes && task.report?.outcome !== 'input_failed' ? <button className="button" disabled={saving} onClick={() => setPreview(task.id)}><Play size={16} />{t('mediaReview_preview')}</button>
          : task.report?.failure_code ? <span className="muted">{t(task.report.failure_code)}</span> : null}</td>
      </tr>)}</tbody>
    </table></div> : <Empty loading={!items && !error}>{t(!items && !error ? 'loading' : 'noTasks')}</Empty>}
    {reviewed ? <Modal title={t('mediaReview_preview')} t={t} onClose={() => { if (!saving) setPreview(''); }}>
      <p className="video-path">{reviewed.path}</p>
      <video className="review-video" controls playsInline preload="metadata" src={'./api/v1/media-tasks/' + encodeURIComponent(reviewed.id) + '/preview?' + query({root})} />
      {reviewed.report?.observations.length ? <ul>{reviewed.report.observations.map(value => <li key={value}>{t(value)}</li>)}</ul> : null}
      {error ? <ErrorMessage code={error} t={t} /> : null}
      {reviewed.decision ? <p role="status">{t('mediaReview_' + reviewed.decision)}</p> :
        <div className="dialog-actions">
          <button className="button" disabled={saving} onClick={() => decide(reviewed, 'rework')}>{t('mediaReview_rework')}</button>
          <button className="primary" disabled={saving || !reviewed.can_approve} onClick={() => decide(reviewed, 'approved')}>{t('mediaReview_approved')}</button>
        </div>}
    </Modal> : null}
  </section>;
}
