import { useState } from 'react';
import { Clipboard } from 'lucide-react';
import type { Translate } from './i18n';

export function CopyValue({ value, label, t }: { value: string; label: string; t: Translate }) {
  const [status, setStatus] = useState('');
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setStatus('apiClipboardCopied');
    } catch {
      setStatus('apiCopyManual');
    }
  }
  return <div className="api-copy">
    <button type="button" className="button" onClick={() => void copy()}><Clipboard size={15} aria-hidden="true" />{label}</button>
    <span className="api-copy-status" role="status">{status ? t(status) : ''}</span>
  </div>;
}
