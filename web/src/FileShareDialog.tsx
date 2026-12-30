import { useEffect, useRef, useState } from 'react';
import {
  CalendarDays,
  Check,
  ChevronDown,
  Copy,
  Download,
  ExternalLink,
  Eye,
  EyeOff,
  File,
  FileText,
  Film,
  Folder,
  Image,
  KeyRound,
  Link2,
  LoaderCircle,
  Plus,
  UsersRound,
} from 'lucide-react';
import { bytes, post, query, reason, request, shareRevokeEndpoint, type FileShareOptions, type SharedFile, type ShareAccessMode, type ShareKind } from './api';
import { StatusBadge, OptionSwitch } from './admin-ui';
import { ErrorMessage, Modal } from './components';
import type { Language, Translate } from './i18n';
import './files/share-dialog.css';

const day = 86_400_000;

function dateInput(ms: number) {
  const local = new Date(ms);
  return new Date(ms - local.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

const KIND_ICONS = {
  folder: Folder,
  video: Film,
  image: Image,
  office: FileText,
  file: File,
} as const;

export interface ShareTarget {
  kind: ShareKind;
  root: string;
  path: string;
  name: string;
  version: string;
  size?: number;
}

function ShareTargetCard({ target, t }: { target: ShareTarget; t: Translate }) {
  const [expanded, setExpanded] = useState(false);
  const Icon = KIND_ICONS[target.kind] ?? File;
  const dot = target.name.lastIndexOf('.');
  const ext = target.kind !== 'folder' && dot > 0 && target.name.length - dot <= 9 ? target.name.slice(dot) : '';
  const stem = ext ? target.name.slice(0, target.name.length - ext.length) : target.name;
  const subParts = [t('shares_kind_' + target.kind)];
  if (target.kind !== 'folder' && typeof target.size === 'number' && target.size >= 0) {
    subParts.push(bytes(target.size));
  }
  return (
    <div className="share-dialog-file">
      <span className={`share-dialog-badge is-${target.kind}`} aria-hidden="true">
        <Icon size={19} />
      </span>
      <div className="share-dialog-file-meta">
        <button
          type="button"
          className="share-dialog-name"
          title={target.name}
          aria-label={target.name}
          aria-expanded={expanded}
          onClick={() => setExpanded(value => !value)}
        >
          {expanded ? (
            <span className="share-dialog-name-expanded">{target.name}</span>
          ) : (
            <>
              <span className="share-dialog-name-stem">{stem}</span>
              {ext ? <span className="share-dialog-name-ext">{ext}</span> : null}
            </>
          )}
        </button>
        <span className="share-dialog-sub">{subParts.join(' · ')}</span>
      </div>
    </div>
  );
}

export function FileShareDialog({ target, t, language, onClose, onChanged }: {
  target: ShareTarget;
  t: Translate;
  language: Language;
  onClose: () => void;
  onChanged: () => void;
}) {
  const { root, path, kind, version } = target;
  const [options, setOptions] = useState<FileShareOptions>();
  const [selection, setSelection] = useState('');
  const [shared, setShared] = useState<SharedFile>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [copied, setCopied] = useState(false);
  const [newLink, setNewLink] = useState(false);
  const [expiry, setExpiry] = useState(() => Date.now() + 7 * day);
  const [period, setPeriod] = useState<'1' | '7' | '30' | 'custom'>('7');
  const [mode, setMode] = useState<ShareAccessMode>('anonymous');
  const [code, setCode] = useState('');
  const [showCode, setShowCode] = useState(false);
  const [download, setDownload] = useState(kind === 'file');
  const submission = useRef<{ body: string; key: string }>();
  const [confirmRevoke, setConfirmRevoke] = useState(false);
  const [revision, setRevision] = useState(0);
  const pending = useRef<AbortController>();
  const linkInput = useRef<HTMLInputElement>(null);

  useEffect(() => () => pending.current?.abort(), []);
  useEffect(() => {
    const operation = new AbortController();
    setLoading(true);
    setError('');
    request<FileShareOptions>('files/share?' + query({ root, path, kind, version }), { signal: operation.signal })
      .then(result => {
        if (operation.signal.aborted) return;
        const current = result.choices?.find(choice => choice.current);
        const selected = current?.using_encoding ? (current.encoding_check_id ? 'encoding:' + current.video_id : '') : current?.video_id;
        setSelection(selected ?? (result.choices?.length ? '' : 'new'));
        setOptions(result);
      })
      .catch(err => { if (!operation.signal.aborted) setError(reason(err)); })
      .finally(() => { if (!operation.signal.aborted) setLoading(false); });
    return () => operation.abort();
  }, [root, path, kind, version, revision]);

  const choices = options?.choices ?? [];
  const useEncoding = selection.startsWith('encoding:');
  const selected = choices.find(choice => (useEncoding ? 'encoding:' + choice.video_id : choice.video_id) === selection);
  const current = choices.find(choice => choice.current);
  const selectedLink = selected?.share ?? options?.share;
  const link = shared ?? selectedLink;
  const linkedVideo = shared?.video_id ?? (selectedLink ? selected?.video_id : current?.video_id);
  const createLink = newLink || !selectedLink;
  const ongoingReplacement = selected && (!selected.current || useEncoding);

  async function mutate(revoke: boolean) {
    if (pending.current || loading || (revoke ? !link || (kind === 'video' && !linkedVideo) : !options || !selection)) return;
    const operation = new AbortController();
    pending.current = operation;
    setBusy(true);
    setError('');
    try {
      if (revoke && link) {
        const endpoint = shareRevokeEndpoint(kind, linkedVideo);
        await post(endpoint, { root_id: root, share_id: link.id }, operation.signal);
        if (operation.signal.aborted) return;
        setShared(undefined);
        setOptions(undefined);
        setNewLink(false);
        setConfirmRevoke(false);
        setRevision(value => value + 1);
      } else {
        const body = {
          kind, root_id: root, path, ...(version ? { version } : {}),
          ...(selected ? { video_id: selected.video_id, mapping_revision: selected.mapping_revision } : {}),
          ...(useEncoding && selected?.encoding_check_id ? { encoding_check_id: selected.encoding_check_id } : {}),
          ...(createLink ? { new_link: newLink, rules: { expires_ms: expiry, access_mode: mode, passcode: code, allow_download: download } } : {}),
        };
        if (createLink && (!Number.isSafeInteger(expiry) || expiry <= Date.now())) {
          setError('invalid_request');
          return;
        }
        const serialized = JSON.stringify(body);
        if (submission.current?.body !== serialized) submission.current = { body: serialized, key: crypto.randomUUID() };
        const result = await post<SharedFile>('files/share', body, operation.signal, createLink ? submission.current.key : undefined);
        if (operation.signal.aborted) return;
        setShared(result);
        setNewLink(false);
        setCode('');
        submission.current = undefined;
        onChanged();
      }
      setCopied(false);
    } catch (err) {
      if (!operation.signal.aborted) setError(reason(err));
    } finally {
      pending.current = undefined;
      if (!operation.signal.aborted) setBusy(false);
    }
  }

  async function copyLink() {
    if (!link) return;
    try {
      await navigator.clipboard.writeText(link.url);
      setCopied(true);
    } catch {
      linkInput.current?.focus();
      linkInput.current?.select();
    }
  }

  const showResult = Boolean(link && !newLink && !confirmRevoke);
  const dialogTitle = t(
    confirmRevoke
      ? 'file_share_revoke'
      : newLink
        ? 'shareDialogNewLink'
        : showResult
          ? 'file_share_link'
          : 'shareDialogCreateTitle',
  );
  const shownExpiry = link
    ? new Intl.DateTimeFormat(language, {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit',
        hour: '2-digit',
        minute: '2-digit',
        hour12: false,
      }).format(link.expires_ms)
    : '';
  const showRulesForm = !showResult && !confirmRevoke && !loading && Boolean(selection) && createLink;
  const expired = Boolean(link && link.expires_ms <= Date.now());

  return (
    <Modal title={dialogTitle} t={t} busy={busy} onClose={onClose}>
      <div className="share-dialog">
        <ShareTargetCard target={target} t={t} />

        {error ? <ErrorMessage code={error} t={t} /> : null}
        {loading ? (
          <p className="share-dialog-loading" role="status">
            <LoaderCircle size={16} className="spin" aria-hidden="true" />
            {t('loading')}
          </p>
        ) : null}

        {!showResult && !confirmRevoke && !loading && choices.length ? (
          <div className="share-dialog-section">
            <span className="share-dialog-section-title">{t('file_share_version')}</span>
            <div className="share-dialog-versions" role="radiogroup" aria-label={t('file_share_version')}>
              {choices.map(choice => (
                <div key={choice.video_id} className="share-dialog-versions">
                  <label className={`share-dialog-version${selection === choice.video_id ? ' is-selected' : ''}`}>
                    <input
                      type="radio"
                      name="share-target"
                      disabled={busy}
                      checked={selection === choice.video_id}
                      onChange={() => setSelection(choice.video_id)}
                    />
                    <span>
                      {t(choice.current ? 'file_share_this_version' : 'file_share_replace', { name: choice.path })}
                      {!choice.source_ready ? <small>{t('file_share_source_missing')}</small> : null}
                    </span>
                  </label>
                  {choice.encoding_check_id ? (
                    <label className={`share-dialog-version${selection === 'encoding:' + choice.video_id ? ' is-selected' : ''}`}>
                      <input
                        type="radio"
                        name="share-target"
                        disabled={busy}
                        checked={selection === 'encoding:' + choice.video_id}
                        onChange={() => setSelection('encoding:' + choice.video_id)}
                      />
                      <span>{t('file_share_encoded')}</span>
                    </label>
                  ) : null}
                </div>
              ))}
              {!choices.some(choice => choice.bound) ? (
                <label className={`share-dialog-version${selection === 'new' ? ' is-selected' : ''}`}>
                  <input
                    type="radio"
                    name="share-target"
                    disabled={busy}
                    checked={selection === 'new'}
                    onChange={() => setSelection('new')}
                  />
                  <span>{t('file_share_new_video')}</span>
                </label>
              ) : null}
            </div>
          </div>
        ) : null}

        {showRulesForm ? (
          <div className="share-dialog-form">
            <div className="share-dialog-field">
              <span>{t('shareDuration')}</span>
              <div className="share-dialog-segments" role="group" aria-label={t('shareDuration')}>
                {(['1', '7', '30', 'custom'] as const).map(item => (
                  <button
                    key={item}
                    type="button"
                    disabled={busy}
                    aria-pressed={period === item}
                    onClick={() => {
                      setPeriod(item);
                      if (item !== 'custom') setExpiry(Date.now() + Number(item) * day);
                    }}
                  >
                    {t(item === 'custom' ? 'shareDurationCustomShort' : 'shareDurationDays', { days: item })}
                  </button>
                ))}
              </div>
            </div>

            {period === 'custom' ? (
              <label className="share-dialog-field">
                <span>{t('shareCustomExpiry')}</span>
                <input
                  type="datetime-local"
                  disabled={busy}
                  value={Number.isFinite(expiry) ? dateInput(expiry) : ''}
                  onChange={event => setExpiry(new Date(event.target.value).getTime())}
                />
              </label>
            ) : null}

            <label className="share-dialog-field">
              <span>{t('shareAccess')}</span>
              <div className="share-dialog-select-wrap">
                <select
                  disabled={busy}
                  value={mode}
                  onChange={event => setMode(event.target.value as ShareAccessMode)}
                >
                  {(['anonymous', 'registered', 'account'] as const).map(value => (
                    <option key={value} value={value}>{t('shareMode_' + value)}</option>
                  ))}
                </select>
                <ChevronDown size={17} aria-hidden="true" />
              </div>
            </label>

            <label className="share-dialog-field">
              <span>{t('sharePasscodeLabel')}</span>
              <div className="share-dialog-passcode-wrap">
                <input
                  type={showCode ? 'text' : 'password'}
                  disabled={busy}
                  autoComplete="new-password"
                  maxLength={64}
                  placeholder={t('shareOptionalPlaceholder')}
                  value={code}
                  onChange={event => setCode(event.target.value)}
                />
                <button
                  type="button"
                  className="icon-button share-dialog-passcode-toggle"
                  aria-label={t(showCode ? 'hidePassword' : 'showPassword')}
                  onClick={() => setShowCode(value => !value)}
                >
                  {showCode ? <EyeOff size={16} aria-hidden="true" /> : <Eye size={16} aria-hidden="true" />}
                </button>
              </div>
            </label>

            <div className="share-dialog-switch-row">
              <OptionSwitch
                label={t('shareAllowDownload')}
                checked={download}
                disabled={busy}
                change={setDownload}
              />
            </div>

            {!newLink && !choices.length ? (
              <p className="share-dialog-hint">{t('file_share_' + kind + '_hint')}</p>
            ) : null}
          </div>
        ) : null}

        {showResult && link ? (
          <>
            <div className="share-dialog-state">
              <StatusBadge tone={expired ? 'warn' : 'ok'}>
                {t(expired ? 'shares_status_expired' : 'shares_status_active')}
              </StatusBadge>
              <button
                type="button"
                className="text-button"
                disabled={busy}
                onClick={() => {
                  setError('');
                  setCode('');
                  setPeriod('7');
                  setExpiry(Date.now() + 7 * day);
                  setMode('anonymous');
                  setDownload(kind === 'file');
                  setNewLink(true);
                }}
              >
                <Plus size={14} aria-hidden="true" />
                {t('shareDialogNewLink')}
              </button>
            </div>

            <div className="share-dialog-url">
              <Link2 size={17} aria-hidden="true" />
              <input
                ref={linkInput}
                readOnly
                aria-label={t('file_share_link')}
                value={link.url}
                onFocus={event => event.currentTarget.select()}
              />
            </div>

            <dl className="share-dialog-rules">
              <div>
                <dt><CalendarDays size={15} aria-hidden="true" />{t('shareUntilLabel')}</dt>
                <dd>{shownExpiry}</dd>
              </div>
              <div>
                <dt><UsersRound size={15} aria-hidden="true" />{t('shareAccess')}</dt>
                <dd>{t('shareMode_' + (link.access_mode ?? 'anonymous'))}</dd>
              </div>
              <div>
                <dt><KeyRound size={15} aria-hidden="true" />{t('sharePasscodeLabel')}</dt>
                <dd>{t(link.passcode_required ? 'sharePasscodeSet' : 'sharePasscodeNone')}</dd>
              </div>
              <div>
                <dt><Download size={15} aria-hidden="true" />{t('shareDownloadLabel')}</dt>
                <dd>{t(link.allow_download ? 'shareDownloadAllowed' : 'shareDownloadDisabled')}</dd>
              </div>
            </dl>

            <div className="share-dialog-result-tools">
              <a className="button" href={link.url} target="_blank" rel="noreferrer">
                <ExternalLink size={15} aria-hidden="true" />
                {t('file_share_open')}
              </a>
              <button
                type="button"
                className="text-button danger-text"
                disabled={busy}
                onClick={() => setConfirmRevoke(true)}
              >
                {t('file_share_revoke')}
              </button>
            </div>
          </>
        ) : null}

        {confirmRevoke ? (
          <p className="share-dialog-revoke-box" role="alert">
            {t('file_share_revoke_hint')}
          </p>
        ) : null}

        <div className="share-dialog-actions">
          <button
            className="button"
            type="button"
            disabled={busy}
            onClick={() => {
              if (confirmRevoke) setConfirmRevoke(false);
              else if (newLink) setNewLink(false);
              else onClose();
            }}
          >
            {t(confirmRevoke || newLink ? 'cancel' : showResult ? 'close' : 'cancel')}
          </button>

          {confirmRevoke ? (
            <button className="danger" type="button" disabled={busy} onClick={() => { void mutate(true); }}>
              {t('file_share_revoke')}
            </button>
          ) : showResult ? (
            <button
              className={`primary${copied ? ' is-copied' : ''}`}
              type="button"
              disabled={busy || expired}
              onClick={() => { void copyLink(); }}
            >
              {copied ? <Check size={15} aria-hidden="true" /> : <Copy size={15} aria-hidden="true" />}
              {t(copied ? 'file_share_copied' : 'file_share_copy')}
            </button>
          ) : (
            <button
              className="primary"
              type="button"
              disabled={busy || loading || !options || !selection || (!createLink && !ongoingReplacement)}
              onClick={() => { void mutate(false); }}
            >
              <Link2 size={15} aria-hidden="true" />
              {t(busy ? 'busy' : ongoingReplacement ? 'file_share_publish_version' : 'shareDialogCreateShort')}
            </button>
          )}
        </div>
      </div>
    </Modal>
  );
}
