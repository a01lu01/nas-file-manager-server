import { useEffect, useRef, useState } from 'react';
import { ScanLine, X } from 'lucide-react';
import { bytes, post, reason } from './api';
import { ErrorMessage } from './components';
import type { Language, Translate } from './i18n';

export interface Inspection {
  status: 'header_recognized' | 'empty' | 'unrecognized' | 'invalid_header' | 'budget_exceeded';
  media_type?: string;
  kind?: 'image' | 'video';
  width?: number;
  height?: number;
  bytes_read: number;
  checked_ms: number;
  revision: number;
}

interface Props {
  root: string;
  id: string;
  version: string;
  state: string;
  ready: boolean;
  inspection?: Inspection;
  disabled: boolean;
  t: Translate;
  language: Language;
  onInspected?: (inspection: Inspection) => void;
}

const formats: Record<string, string> = {
  'image/jpeg': 'JPEG', 'image/png': 'PNG', 'image/gif': 'GIF', 'image/webp': 'WebP',
  'image/bmp': 'BMP', 'image/x-icon': 'ICO', 'image/heif': 'HEIF', 'image/avif': 'AVIF',
  'video/mp4': 'MP4', 'video/quicktime': 'QuickTime', 'video/webm': 'WebM',
  'video/avi': 'AVI', 'video/mpeg': 'MPEG',
};

export function HeaderInspection({ root, id, version, state, ready, inspection, disabled, t, language, onInspected }: Props) {
  const scope = `${root}\0${id}\0${version}`;
  const active = useRef<AbortController>();
  const [pending, setPending] = useState('');
  const [checked, setChecked] = useState<{ scope: string; value: Inspection }>();
  const [failure, setFailure] = useState<{ scope: string; code: string }>();
  useEffect(() => {
    setChecked(undefined); setFailure(undefined);
    return () => { active.current?.abort(); active.current = undefined; };
  }, [root, id, version, state, ready]);
  const eligible = state === 'awaiting_verification' || state === 'confirmed_upload';
  const current = checked?.scope === scope ? checked.value : inspection;
  const result = eligible && ready ? current : undefined;
  const busy = pending === scope;
  const error = failure?.scope === scope ? failure.code : '';
  async function inspect() {
    if (disabled || !eligible || !ready || active.current) return;
    const controller = new AbortController();
    active.current = controller;
    setPending(scope); setFailure(undefined);
    try {
      const response = await post<{ inspection: Inspection; cached: boolean }>(`file-monitoring/candidates/${encodeURIComponent(id)}/inspect`, { root_id: root, version }, controller.signal);
      if (!controller.signal.aborted && active.current === controller) {
        setChecked({ scope, value: response.inspection });
        onInspected?.(response.inspection);
      }
    } catch (error) {
      if (!controller.signal.aborted && active.current === controller) setFailure({ scope, code: reason(error) });
    } finally {
      if (active.current === controller) { active.current = undefined; setPending(''); }
    }
  }
  if (!eligible) return null;
  const action = busy ? 'monitor_inspecting' : 'monitor_inspect';
  const label = ready ? action : 'monitor_inspection_waiting';
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' });
  return <div className="header-inspection">
    {result ? <div className="inspection-result">
      <p>{t(`monitor_inspection_${result.status}`)}{result.media_type ? ` · ${formats[result.media_type] ?? result.media_type}` : ''}{result.width && result.height ? ` · ${result.width} × ${result.height}` : ''}</p>
      <p className="muted">{t('monitor_inspection_details', { size: bytes(result.bytes_read), time: date.format(result.checked_ms) })}</p>
    </div> : null}
    <div className="inspection-actions">
      <button className="button" disabled={disabled || busy || !ready} onClick={inspect}><ScanLine size={15} />{t(label)}</button>
      {busy ? <button className="button" onClick={() => active.current?.abort()}><X size={15} />{t('cancel')}</button> : null}
    </div>
    {error ? <ErrorMessage code={error} t={t} /> : null}
  </div>;
}
