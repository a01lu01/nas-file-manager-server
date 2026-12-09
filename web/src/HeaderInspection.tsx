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
  slotOnly?: boolean;
  t: Translate;
  language: Language;
  onInspected?: (inspection: Inspection) => void;
  onError?: (code: string) => void;
}

const formats: Record<string, string> = {
  'image/jpeg': 'JPEG', 'image/png': 'PNG', 'image/gif': 'GIF', 'image/webp': 'WebP',
  'image/bmp': 'BMP', 'image/x-icon': 'ICO', 'image/heif': 'HEIF', 'image/avif': 'AVIF',
  'video/mp4': 'MP4', 'video/quicktime': 'QuickTime', 'video/webm': 'WebM',
  'video/avi': 'AVI', 'video/mpeg': 'MPEG',
};

function inspectionTone(status: Inspection['status']): string {
  if (status === 'header_recognized') return 'is-ok';
  if (status === 'unrecognized' || status === 'budget_exceeded') return 'is-warn';
  return 'is-danger';
}

export function InspectionBadge({ inspection, t, language }: {
  inspection?: Inspection;
  t: Translate;
  language: Language;
}) {
  if (!inspection) return null;
  const date = new Intl.DateTimeFormat(language, { dateStyle: 'short', timeStyle: 'medium' });
  const summary = [
    t(`monitor_inspection_${inspection.status}`),
    inspection.media_type ? (formats[inspection.media_type] ?? inspection.media_type) : '',
    inspection.width && inspection.height ? `${inspection.width} × ${inspection.height}` : '',
  ].filter(Boolean).join(' · ');
  return <div className="monitor-inspect-summary">
    <span className={`monitor-badge ${inspectionTone(inspection.status)}`}>{summary}</span>
    <span className="monitor-path-sub">{t('monitor_inspection_details', { size: bytes(inspection.bytes_read), time: date.format(inspection.checked_ms) })}</span>
  </div>;
}

export function HeaderInspection({ root, id, version, state, ready, inspection, disabled, slotOnly = false, t, language, onInspected, onError }: Props) {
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
    setPending(scope); setFailure(undefined); onError?.('');
    try {
      const response = await post<{ inspection: Inspection; cached: boolean }>(`file-monitoring/candidates/${encodeURIComponent(id)}/inspect`, { root_id: root, version }, controller.signal);
      if (!controller.signal.aborted && active.current === controller) {
        setChecked({ scope, value: response.inspection });
        onInspected?.(response.inspection);
      }
    } catch (error) {
      if (!controller.signal.aborted && active.current === controller) {
        const code = reason(error);
        setFailure({ scope, code });
        onError?.(code);
      }
    } finally {
      if (active.current === controller) { active.current = undefined; setPending(''); }
    }
  }
  if (slotOnly) {
    const canInspect = eligible && ready;
    const buttonLabel = busy ? 'monitor_inspecting' : (!eligible || ready ? 'monitor_action_inspect' : 'monitor_inspection_waiting');
    const title = eligible ? (ready ? t('monitor_inspect') : t('monitor_inspection_waiting')) : t('monitor_writing');
    return <div className="monitor-slot-item">
      <button type="button" className="button" title={title} disabled={disabled || busy || !canInspect} onClick={inspect}>
        <ScanLine size={14} />{t(buttonLabel)}
      </button>
      {busy ? <button type="button" className="button monitor-slot-cancel" aria-label={t('cancel')} title={t('cancel')} onClick={() => active.current?.abort()}>
        <X size={14} />
      </button> : null}
    </div>;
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
