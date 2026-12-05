import { useEffect, useRef, useState } from 'react';
import { post, query, reason, request, type VideoPublication } from './api';
import { ErrorMessage, Modal } from './components';
import type { Language, Translate } from './i18n';

export function VideoPublicationDialog({ root, videoID, language, t, onClose }: {
  root: string; videoID: string; language: Language; t: Translate; onClose: () => void;
}) {
  const video = `videos/${encodeURIComponent(videoID)}`;
  const endpoint = `${video}/publication?${query({ root })}`;
  const requestRef = useRef<AbortController>();
  const [detail, setDetail] = useState<VideoPublication>();
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [reload, setReload] = useState(0);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    requestRef.current = controller;
    setLoading(true);
    setDetail(undefined);
    setNotice('');
    setError('');
    request<VideoPublication>(endpoint, { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) setDetail(value); })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => {
        if (requestRef.current === controller) { requestRef.current = undefined; setLoading(false); }
      });
    return () => { requestRef.current?.abort(); requestRef.current = undefined; };
  }, [endpoint, reload]);

  async function change(path: string, body: object) {
    if (requestRef.current) return;
    const controller = new AbortController();
    requestRef.current = controller;
    setSaving(true);
    setError('');
    setNotice('');
    try {
      await post(path, { root_id: root, ...body }, controller.signal);
      const latest = await request<VideoPublication>(endpoint, { signal: controller.signal });
      if (!controller.signal.aborted) setDetail(latest);
    } catch (error) {
      if (!controller.signal.aborted) { setDetail(undefined); setError(reason(error)); }
    } finally {
      if (requestRef.current === controller) { requestRef.current = undefined; setSaving(false); }
    }
  }

  async function copyLink(url: string) {
    try {
      await navigator.clipboard.writeText(url);
      setNotice('video_share_copied');
    } catch {
      setNotice('video_share_copy_failed');
    }
  }

  const disabled = loading || saving;
  return <Modal title={t('video_publication_title')} onClose={onClose} busy={saving} t={t}>
    <div className="video-replacement-panel">
      {loading || saving ? <p role="status" className="muted">{t(saving ? 'busy' : 'loading')}</p> : null}
      {error ? <ErrorMessage code={error} t={t} /> : null}
      {detail ? <>
        <div className="video-replacement-status">
          <strong>{t(`video_publication_${detail.published || 'none'}`)}</strong>
          <p>{t('video_publication_hint')}</p>
          <p>{t('video_publication_retain_original')}</p>
        </div>
        {detail.can_publish ? <div className="video-table-actions">
          {detail.published !== 'original' ? <button className="button" disabled={disabled}
            onClick={() => void change(`${video}/publication`, { mapping_revision: detail.mapping_revision, target: 'original' })}>
            {t(detail.published === 'encoded' ? 'video_publication_restore' : 'video_publication_start')}
          </button> : null}
          {detail.encoding_check_id ? <button className="primary" disabled={disabled}
            onClick={() => void change(`${video}/publication`, { mapping_revision: detail.mapping_revision, target: 'encoded', check_id: detail.encoding_check_id })}>
            {t('video_publication_switch')}
          </button> : <p className="muted">{t('video_publication_no_output')}</p>}
        </div> : null}
        {detail.can_share && detail.share ? <div className="video-replacement-files">
          <label htmlFor="published-video-url">{t('video_share_link')}</label>
          <input id="published-video-url" value={detail.share.url} readOnly onFocus={event => event.currentTarget.select()} />
          <p className="muted">{t('video_share_expires', {
            date: new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }).format(detail.share.expires_ms),
          })}</p>
          <div className="video-table-actions">
            <button className="button" disabled={disabled} onClick={() => void copyLink(detail.share!.url)}>{t('copy')}</button>
            <a className="button" href={detail.share.url} target="_blank" rel="noreferrer">{t('video_share_open')}</a>
            <button className="button" disabled={disabled}
              onClick={() => void change(`${video}/share/revoke`, { share_id: detail.share!.id })}>{t('video_share_revoke')}</button>
          </div>
          {notice ? <p role="status">{t(notice)}</p> : null}
        </div> : null}
        {detail.can_share && !detail.share && detail.published ? <button className="button" disabled={disabled}
          onClick={() => void change(`${video}/share`, { mapping_revision: detail.mapping_revision })}>{t('video_share_create')}</button> : null}
      </> : null}
    </div>
    <div className="modal-actions">
      <button className="button" disabled={disabled} onClick={() => setReload(value => value + 1)}>{t('refresh')}</button>
      <button className="button" disabled={saving} onClick={onClose}>{t('close')}</button>
    </div>
  </Modal>;
}
