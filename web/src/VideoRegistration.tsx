import { useEffect, useRef, useState } from 'react';
import { Link2 } from 'lucide-react';
import { post, reason, type VideoMapping } from './api';
import { ErrorMessage } from './components';
import type { Translate } from './i18n';

interface Props {
  root: string;
  id: string;
  version: string;
  ready: boolean;
  video: boolean;
  videoID?: string;
  revision?: number;
  disabled: boolean;
  t: Translate;
  onRegistered: (id: string, revision: number, state: string) => void;
}

export function VideoRegistration({ root, id, version, ready, video, videoID, revision, disabled, t, onRegistered }: Props) {
  const [pending, setPending] = useState('');
  const [failure, setFailure] = useState<{ scope: string; code: string }>();
  const active = useRef<AbortController>();
  const scope = `${root}\0${id}\0${version}`;
  const busy = pending === scope;
  useEffect(() => () => { active.current?.abort(); active.current = undefined; }, [root, id, version, ready]);
  async function register() {
    if (!ready || !video || disabled || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setPending(scope); setFailure(undefined);
    try {
      if (videoID && revision) {
        const value = await post<VideoMapping>(`videos/${encodeURIComponent(videoID)}/relocate`, { root_id: root, candidate_id: id, version, mapping_revision: revision }, controller.signal);
        if (!controller.signal.aborted && active.current === controller) onRegistered(value.id, value.mapping_revision, value.state);
      } else {
        const value = await post<{ video_id: string; mapping_revision: number; state: string }>('videos', { root_id: root, candidate_id: id, version }, controller.signal);
        if (!controller.signal.aborted && active.current === controller) onRegistered(value.video_id, value.mapping_revision, value.state);
      }
    } catch (error) {
      if (!controller.signal.aborted && active.current === controller) setFailure({ scope, code: reason(error) });
    } finally {
      if (active.current === controller) { active.current = undefined; setPending(''); }
    }
  }
  if (!video || !ready) return null;
  let action = videoID ? 'video_relocate' : 'video_register';
  if (busy) action = 'video_registering';
  return <div className="video-registration">
    <button className="button" disabled={disabled || busy} onClick={register}><Link2 size={15} />{t(action)}</button>
    {videoID ? <p className="muted video-id">{t('video_identifier', { id: videoID })}</p> : null}
    {failure?.scope === scope ? <ErrorMessage code={failure.code} t={t} /> : null}
  </div>;
}
