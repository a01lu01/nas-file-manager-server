import { useEffect, useState } from 'react';
import {
  ChevronLeft,
  ChevronRight,
  Cpu,
  Download,
  ExternalLink,
  File,
  FileArchive,
  FileCode2,
  FileSpreadsheet,
  FileText,
  Film,
  Image,
  Music,
  Share2,
} from 'lucide-react';
import { bytes, fileURL, join, type Entry } from '../api';
import { Empty, Modal } from '../components';
import type { Language, Translate } from '../i18n';
import { classifyEntry, isInlinePreviewable, type EntryKind } from './file-model';

const MAX_TEXT_PREVIEW_BYTES = 512 * 1024;

function PreviewKindIcon({ kind, size = 44 }: { kind: EntryKind; size?: number }) {
  if (kind === 'image') return <Image size={size} />;
  if (kind === 'video') return <Film size={size} />;
  if (kind === 'audio') return <Music size={size} />;
  if (kind === 'pdf') return <FileText size={size} />;
  if (kind === 'office') return <FileSpreadsheet size={size} />;
  if (kind === 'text') return <FileCode2 size={size} />;
  if (kind === 'archive') return <FileArchive size={size} />;
  return <File size={size} />;
}

export function FilePreviewModal({
  rootID,
  path,
  item,
  items,
  canShare,
  canRead,
  onNavigate,
  onShare,
  onDispatchMedia,
  onClose,
  t,
  language,
}: {
  rootID: string;
  path: string;
  item: Entry;
  items: readonly Entry[];
  canShare: boolean;
  canRead: boolean;
  onNavigate: (next: Entry) => void;
  onShare: (target: Entry) => void;
  onDispatchMedia?: (target: Entry) => void;
  onClose: () => void;
  t: Translate;
  language: Language;
}) {
  const kind = classifyEntry(item);
  const url = fileURL(rootID, join(path, item.name), item.version);
  const previewable = items.filter(isInlinePreviewable);
  const index = previewable.findIndex(entry => entry.name === item.name);
  const prevItem = index > 0 ? previewable[index - 1] : undefined;
  const nextItem = index >= 0 && index < previewable.length - 1 ? previewable[index + 1] : undefined;

  const [textContent, setTextContent] = useState<string>();
  const [textLoading, setTextLoading] = useState(false);
  const [mediaFailed, setMediaFailed] = useState(false);

  useEffect(() => {
    setMediaFailed(false);
    setTextContent(undefined);
    if (kind !== 'text' || item.size > MAX_TEXT_PREVIEW_BYTES) {
      setTextLoading(false);
      return;
    }
    const controller = new AbortController();
    setTextLoading(true);
    fetch(url, { credentials: 'same-origin', signal: controller.signal })
      .then(response => {
        if (!response.ok) throw new Error('preview_failed');
        return response.text();
      })
      .then(value => {
        if (!controller.signal.aborted) setTextContent(value);
      })
      .catch(() => {
        if (!controller.signal.aborted) setMediaFailed(true);
      })
      .finally(() => {
        if (!controller.signal.aborted) setTextLoading(false);
      });
    return () => controller.abort();
  }, [kind, item.name, item.size, url]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'ArrowLeft' && prevItem) {
        event.preventDefault();
        onNavigate(prevItem);
      } else if (event.key === 'ArrowRight' && nextItem) {
        event.preventDefault();
        onNavigate(nextItem);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [prevItem, nextItem, onNavigate]);

  const dateFormat = new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' });

  return <Modal title={item.name} t={t} onClose={onClose}>
    <div className="files-preview-panel">
      <div className="files-preview-stage">
        {kind === 'image' && !mediaFailed ? (
          <img className="files-preview-image" src={url} alt={item.name} onError={() => setMediaFailed(true)} />
        ) : kind === 'video' && !mediaFailed ? (
          <video className="files-preview-video" controls playsInline src={url} onError={() => setMediaFailed(true)} />
        ) : kind === 'audio' && !mediaFailed ? (
          <div className="files-preview-audio-box">
            <span className={`files-kind-icon is-large is-${kind}`}><PreviewKindIcon kind={kind} size={36} /></span>
            <strong>{item.name}</strong>
            <audio controls src={url} onError={() => setMediaFailed(true)} />
          </div>
        ) : kind === 'text' ? (
          item.size > MAX_TEXT_PREVIEW_BYTES ? (
            <div className="files-preview-placeholder">
              <span className={`files-kind-icon is-large is-${kind}`}><PreviewKindIcon kind={kind} size={36} /></span>
              <p>{t('filesPreviewTooLarge')}</p>
            </div>
          ) : textLoading ? (
            <Empty loading>{t('loading')}</Empty>
          ) : mediaFailed ? (
            <div className="files-preview-placeholder">
              <span className={`files-kind-icon is-large is-${kind}`}><PreviewKindIcon kind={kind} size={36} /></span>
              <p>{t('filesPreviewError')}</p>
            </div>
          ) : (
            <pre className="files-preview-code">{textContent ?? ''}</pre>
          )
        ) : (
          <div className="files-preview-placeholder">
            <span className={`files-kind-icon is-large is-${kind}`}><PreviewKindIcon kind={kind} size={36} /></span>
            <strong>{item.name}</strong>
            <p>{t(mediaFailed ? 'filesPreviewError' : 'filesPreviewUnsupported')}</p>
          </div>
        )}
      </div>

      <div className="files-preview-bar">
        <div className="files-preview-meta">
          <span>{bytes(item.size)}</span>
          <span>·</span>
          <span>{dateFormat.format(item.modified_ms)}</span>
          {previewable.length > 1 && index >= 0 ? <>
            <span>·</span>
            <span>{index + 1} / {previewable.length}</span>
          </> : null}
        </div>
        <div className="files-preview-actions">
          {previewable.length > 1 ? <>
            <button type="button" className="button" disabled={!prevItem} onClick={() => prevItem && onNavigate(prevItem)}>
              <ChevronLeft size={15} />
              {t('filesPreviewPrev')}
            </button>
            <button type="button" className="button" disabled={!nextItem} onClick={() => nextItem && onNavigate(nextItem)}>
              {t('filesPreviewNext')}
              <ChevronRight size={15} />
            </button>
          </> : null}
          {canShare ? <button type="button" className="button" onClick={() => onShare(item)}>
            <Share2 size={14} />
            {t('filesActionShare')}
          </button> : null}
          {onDispatchMedia ? <button type="button" className="button" onClick={() => onDispatchMedia(item)}>
            <Cpu size={14} />
            {t('mediaDispatchAction')}
          </button> : null}
          {canRead ? <>
            <a className="button" href={url} target="_blank" rel="noreferrer">
              <ExternalLink size={14} />
              {t('filesPreviewOpenTab')}
            </a>
            <a className="primary" href={url} download>
              <Download size={14} />
              {t('filesActionDownload')}
            </a>
          </> : null}
        </div>
      </div>
    </div>
  </Modal>;
}
