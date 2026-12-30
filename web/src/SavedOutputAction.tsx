import { useEffect, useRef, useState } from 'react';
import { Trash2 } from 'lucide-react';
import { bytes, post, query, reason, request } from './api';
import { ErrorMessage, Modal } from './components';
import type { Translate } from './i18n';

interface Plan {
  source: string; target: string; size_bytes: number; staged_bytes: number;
  attempt: string; proof: string; expires_ms: number; deleted: boolean; cleanup_pending: boolean;
}

export function SavedOutputAction({root, id, t, before, after, disabled}: {
  root: string; id: string; t: Translate; before?: () => void;
  after: (partial: boolean, released: number) => void; disabled?: boolean;
}) {
  const [open, show] = useState(false);
  const [plan, setPlan] = useState<Plan>();
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const submitting = useRef(false);
  const endpoint = 'media-tasks/' + encodeURIComponent(id) + '/delete-output';
  useEffect(() => {
    if (!open) return;
    const ctrl = new AbortController();
    request<Plan>(endpoint + '?' + query({root}), {signal:ctrl.signal})
      .then(data => { if (!ctrl.signal.aborted) setPlan(data); })
      .catch(e => { if (!ctrl.signal.aborted) setError(reason(e)); });
    return () => ctrl.abort();
  }, [open, endpoint, root]);
  async function remove() {
    if (!plan || submitting.current) return;
    submitting.current = true;
    setSaving(true);
    try {
      const {attempt, proof, expires_ms} = plan;
      const result = await post<Plan>(endpoint, {root_id:root, attempt, proof, expires_ms, confirm:true});
      show(false);
      after(result.cleanup_pending, result.cleanup_pending ? 0 : result.staged_bytes);
    } catch (e) { setError(reason(e)); setPlan(undefined); }
    finally { submitting.current = false; setSaving(false); }
  }
  return <>
    <button className="button danger-text" type="button" disabled={disabled} onClick={() => {
      before?.(); setError(''); setPlan(undefined); show(true);
    }}><Trash2 size={14} aria-hidden="true"/>{t('savedDelete')}</button>
    {open && <Modal title={t('savedDelete')} t={t} busy={saving} onClose={()=>show(false)}>
      <div className="media-discard-dialog">
        {error ? <ErrorMessage t={t} code={error}/> : !plan ? <p>{t('loading')}</p> : <>
          <dl className="media-discard-summary">
            <div><dt>{t('savedKeep')}</dt><dd>{plan.source}</dd></div>
            <div><dt>{t('savedTarget')}</dt><dd>{plan.target} · {bytes(plan.size_bytes)}</dd></div>
            {plan.staged_bytes > 0 && <div><dt>{t('savedStaged')}</dt><dd>{bytes(plan.staged_bytes)}</dd></div>}
          </dl>
          <p className="media-review-alert is-warn">{t(plan.deleted ? 'savedPartial' : 'savedWarning')}</p>
        </>}
        <div className="modal-actions">
          <button type="button" className="button" disabled={saving} onClick={()=>show(false)}>{t('cancel')}</button>
          <button type="button" className="danger" disabled={saving || !plan} onClick={()=>void remove()}>
            {t(plan?.deleted ? 'mediaDiscardAction' : 'savedDelete')}
          </button>
        </div>
      </div>
    </Modal>}
  </>;
}
