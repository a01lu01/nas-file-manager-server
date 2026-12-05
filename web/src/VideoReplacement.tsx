import { useEffect, useRef, useState } from 'react';
import { bytes, post, query, reason, request, type VideoReplacementDetail } from './api';
import { ErrorMessage, Modal } from './components';
import type { Translate } from './i18n';

interface Choice { id: string; version: string; path: string; size_bytes: number }
interface ChoicePage { candidates: Choice[]; next_before: string; more: boolean }

export function VideoReplacementSummary({ detail, t }: { detail: VideoReplacementDetail; t: Translate }) {
  const replacement = detail.replacement;
  const closed = replacement?.state === 'kept_current';
  const sourceUnavailable = detail.source_ready === false;
  const status = sourceUnavailable ? 'source_unavailable' : replacement?.state ?? 'empty';
  let title = 'video_replacement_no_candidate';
  let description = 'video_replacement_hint';
  if (sourceUnavailable) {
    title = 'video_replacement_source_unavailable';
    description = 'video_replacement_source_unavailable_hint';
  } else if (replacement) {
    title = `video_replacement_state_${replacement.state}`;
    description = closed ? 'video_replacement_closed_description' : 'video_replacement_pending_description';
  }
  return <div className="video-replacement-summary">
    <div className="video-replacement-status" data-state={status} role="status">
      <strong>{t(title)}</strong>
      <p>{t(description)}</p>
    </div>
    <dl className="video-replacement-files">
      <div><dt>{t('video_replacement_original_file')}</dt><dd className="video-path">{detail.source_path}</dd></div>
      {replacement ? <div>
        <dt>{t(closed ? 'video_replacement_previous_file' : 'video_replacement_pending_file')}</dt>
        <dd className="video-path">{replacement.output_path
          ? <>{replacement.output_path}{replacement.output_size_bytes === undefined ? null : <span className="muted"> · {bytes(replacement.output_size_bytes)}</span>}</>
          : <span className="muted">{t('video_replacement_output_unavailable')}</span>}</dd>
      </div> : null}
    </dl>
    {replacement?.stale_mapping ? <p className="muted">{t('video_replacement_stale')}</p> : null}
  </div>;
}

export function VideoReplacementDialog({ root, videoID, t, onClose }: { root: string; videoID: string; t: Translate; onClose: () => void }) {
  const endpoint = `videos/${encodeURIComponent(videoID)}/replacement`;
  const [detail, setDetail] = useState<VideoReplacementDetail>();
  const [choices, setChoices] = useState<ChoicePage>();
  const [selection, setSelection] = useState<Choice>();
  const [confirmed, setConfirmed] = useState(false);
  const [keepRequested, setKeepRequested] = useState('');
  const [reload, setReload] = useState(0);
  const [busy, setBusy] = useState<'loading' | 'saving' | ''>('loading');
  const [error, setError] = useState('');
  const pending = useRef<AbortController>();

  useEffect(() => {
    const controller = new AbortController();
    pending.current = controller;
    setBusy('loading'); setError('');
    request<VideoReplacementDetail>(`${endpoint}?${query({ root })}`, { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) setDetail(value); })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); })
      .finally(() => {
        if (pending.current === controller) { pending.current = undefined; setBusy(''); }
      });
    return () => { pending.current?.abort(); pending.current = undefined; };
  }, [endpoint, root, reload]);

  async function run(mode: 'loading' | 'saving', action: (signal: AbortSignal) => Promise<void>) {
    if (pending.current) return;
    const controller = new AbortController();
    pending.current = controller;
    setBusy(mode); setError('');
    try { await action(controller.signal); }
    catch (error) { if (!controller.signal.aborted) setError(reason(error)); }
    finally { if (pending.current === controller) { pending.current = undefined; setBusy(''); } }
  }

  function listChoices(before = '') {
    void run('loading', async signal => {
      const next = await request<ChoicePage>(`file-monitoring/candidates?${query({ root, purpose: 'video_replacement', video_id: videoID, before })}`, { signal });
      if (signal.aborted) return;
      setChoices(previous => {
        const byID = new Map((before ? previous?.candidates ?? [] : []).map(item => [item.id, item]));
        for (const item of next.candidates) byID.set(item.id, item);
        return { ...next, candidates: [...byID.values()] };
      });
    });
  }

  const selected = choices?.candidates.find(item => item.id === selection?.id && item.version === selection?.version);
  function propose() {
    if (!detail || detail.source_ready === false || !selected || !confirmed || detail.replacement?.state === 'pending_media_check') return;
    void run('saving', async signal => {
      const value = await post<VideoReplacementDetail>(endpoint, { root_id: root, mapping_revision: detail.mapping_revision,
        candidate_id: selected.id, version: selected.version, confirmed: true }, signal);
      if (!signal.aborted) { setDetail(value); setChoices(undefined); setSelection(undefined); setConfirmed(false); }
    });
  }

  const replacement = detail?.replacement;
  const sourceUnavailable = detail?.source_ready === false;
  const active = replacement?.state === 'pending_media_check' ? replacement : undefined;
  const confirmingKeep = Boolean(active && active.id === keepRequested);

  function reopen() {
    if (!detail || sourceUnavailable || replacement?.state !== 'kept_current' || !replacement.can_reopen) return;
    void run('saving', async signal => {
      const value = await post<VideoReplacementDetail>(`${endpoint}/reopen`, { root_id: root, mapping_revision: detail.mapping_revision,
        replacement_id: replacement.id }, signal);
      if (!signal.aborted) { setDetail(value); setChoices(undefined); setSelection(undefined); setConfirmed(false); }
    });
  }

  function keep() {
    if (!detail || !active || !confirmingKeep) return;
    void run('saving', async signal => {
      const value = await post<VideoReplacementDetail>(`${endpoint}/keep`, { root_id: root, mapping_revision: detail.mapping_revision,
        replacement_id: active.id }, signal);
      if (!signal.aborted) { setDetail(value); setKeepRequested(''); }
    });
  }

  function refresh() {
    setDetail(undefined); setChoices(undefined); setSelection(undefined); setConfirmed(false); setKeepRequested('');
    setReload(value => value + 1);
  }

  return <Modal title={t('video_replacement_title')} onClose={onClose} busy={busy === 'saving'} t={t}>
    <div className="video-replacement-panel">
      {busy ? <p role="status" className="muted">{t('loading')}</p> : null}
      {error ? <div><ErrorMessage t={t} code={error} /><button className="button" disabled={!!busy} onClick={refresh}>{t('refresh')}</button></div> : null}
      {detail ? <VideoReplacementSummary detail={detail} t={t} /> : null}
      {confirmingKeep ? <p className="modal-description" role="status">{t('video_replacement_keep_hint')}</p> : null}
      {detail && !sourceUnavailable && !active ? <>
        {choices ? <fieldset className="video-replacement-choices" disabled={!!busy}>
          <legend>{t('video_replacement_choose')}</legend>
          {choices.candidates.length ? choices.candidates.map(item => <label key={item.id}>
            <input name="video-replacement" type="radio" checked={selected?.id === item.id}
              onChange={() => { setSelection(item); setConfirmed(false); }} />
            <span className="video-path">{item.path} <span className="muted">· {bytes(item.size_bytes)}</span></span>
          </label>) : <p className="muted">{t('video_replacement_empty')}</p>}
          {choices.more ? <button className="button" onClick={() => listChoices(choices.next_before)}>{t('loadMore')}</button> : null}
        </fieldset> : <button className="button" disabled={!!busy} onClick={() => listChoices()}>{t(replacement ? 'video_replacement_choose_other' : 'video_replacement_choose')}</button>}
        {selected ? <label className="video-replacement-confirm"><input type="checkbox" checked={confirmed}
          disabled={!!busy} onChange={event => setConfirmed(event.target.checked)} />{t('video_replacement_confirm')}</label> : null}
      </> : null}
      {detail ? <div className="video-replacement-actions">
        {confirmingKeep ? <>
          <button className="button" disabled={!!busy} onClick={() => setKeepRequested('')}>{t('cancel')}</button>
          <button className="primary" disabled={!!busy} onClick={keep}>{t('video_replacement_keep_confirm')}</button>
        </> : <>
          <button className="button" disabled={busy === 'saving'} onClick={onClose}>{t('video_replacement_close_window')}</button>
          {sourceUnavailable && !error ? <button className="button" disabled={!!busy} onClick={refresh}>{t('refresh')}</button> : null}
          {active ? <button className="button" disabled={!!busy} onClick={() => setKeepRequested(active.id)}>{t('video_replacement_keep')}</button> : null}
          {!sourceUnavailable && replacement?.can_reopen ? <button className={choices ? 'button' : 'primary'} disabled={!!busy} onClick={reopen}>{t('video_replacement_reopen')}</button> : null}
          {choices && !sourceUnavailable && !active ? <button className="primary" disabled={!!busy || !selected || !confirmed} onClick={propose}>{t('video_replacement_propose')}</button> : null}
        </>}
      </div> : null}
    </div>
  </Modal>;
}
