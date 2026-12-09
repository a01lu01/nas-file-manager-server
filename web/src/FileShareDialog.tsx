import { useEffect, useRef, useState } from 'react';
import { Copy, ExternalLink, LoaderCircle } from 'lucide-react';
import { post, query, reason, request, shareRevokeEndpoint, type FileShareOptions, type SharedFile, type ShareAccessMode, type ShareKind } from './api';
import { ErrorMessage, Modal } from './components';
import type { Language, Translate } from './i18n';

const day = 86_400_000;

function dateInput(ms: number) {
  const local = new Date(ms);
  return new Date(ms - local.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
}

export interface ShareTarget {
  kind: ShareKind;
  root: string;
  path: string;
  name: string;
  version: string;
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
  const [period, setPeriod] = useState('7');
  const [mode, setMode] = useState<ShareAccessMode>('anonymous');
  const [code, setCode] = useState('');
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
      .catch(error => { if (!operation.signal.aborted) setError(reason(error)); })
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
        setCode('');
        submission.current = undefined;
        onChanged();
      }
      setCopied(false);
    } catch (error) {
      if (!operation.signal.aborted) setError(reason(error));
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

  const shownExpiry = link ? new Intl.DateTimeFormat(language, { dateStyle: 'medium', timeStyle: 'short' }).format(link.expires_ms) : '';
  return <Modal title={t('file_share_' + kind)} t={t} busy={busy} onClose={onClose}>
    <p className="share-target">{target.name}</p>
    {!shared && !confirmRevoke ? <p className="modal-description">{t('file_share_' + kind + '_hint')}</p> : null}
    {error ? <ErrorMessage code={error} t={t} /> : null}
    {loading ? <p className="share-result-actions" role="status"><LoaderCircle size={16} className="spin" />{t('loading')}</p> : null}
    {!shared && !confirmRevoke && choices.length ? <fieldset className="share-choices" disabled={busy}>
      <legend>{t('file_share_version')}</legend>
      {choices.map(choice => <div key={choice.video_id}>
        <label><input type="radio" name="share-target" checked={selection === choice.video_id} onChange={() => setSelection(choice.video_id)} />
          <span>{t(choice.current ? 'file_share_this_version' : 'file_share_replace', { name: choice.path })}
          {!choice.source_ready ? <small>{t('file_share_source_missing')}</small> : null}</span></label>
        {choice.encoding_check_id ? <label><input type="radio" name="share-target" checked={selection === 'encoding:' + choice.video_id} onChange={() => setSelection('encoding:' + choice.video_id)} />
          <span>{t('file_share_encoded')}</span></label> : null}
      </div>)}
      {!choices.some(choice => choice.bound) ? <label><input type="radio" name="share-target" checked={selection === 'new'} onChange={() => setSelection('new')} />
        <span>{t('file_share_new_video')}</span></label> : null}
    </fieldset> : null}
    {!shared && !confirmRevoke && !loading && !!selection && selectedLink ? <label className="share-rule-check">
      <input type="checkbox" checked={newLink} disabled={busy} onChange={event => setNewLink(event.target.checked)} />{t('shareCreateNewLink')}
    </label> : null}
    {!shared && !confirmRevoke && !loading && !!selection && createLink ? <fieldset className="share-rules" disabled={busy}>
      <legend>{t('shareRules')}</legend>
      <label className="field">{t('shareDuration')}<select value={period} onChange={event => {
        const value = event.target.value;
        setPeriod(value);
        if (value !== 'custom') setExpiry(Date.now() + Number(value) * day);
      }}>
        {['1','7','30'].map(days => <option key={days} value={days}>{t('shareDurationDays', { days })}</option>)}
        <option value="custom">{t('shareCustomExpiry')}</option>
      </select></label>
      {period === 'custom' ? <label className="field">{t('shareCustomExpiry')}<input type="datetime-local" value={Number.isFinite(expiry) ? dateInput(expiry) : ''}
        onChange={event => setExpiry(new Date(event.target.value).getTime())} /></label> : null}
      <label className="field">{t('shareAccess')}<select value={mode} onChange={event => setMode(event.target.value as ShareAccessMode)}>
        {(['anonymous','registered','account'] as const).map(value => <option key={value} value={value}>{t('shareMode_' + value)}</option>)}
      </select></label>
      <label className="field">{t('shareOptionalPasscode')}<input type="password" autoComplete="new-password" maxLength={64} value={code} onChange={event => setCode(event.target.value)} /></label>
      <label className="share-rule-check"><input type="checkbox" checked={download} onChange={event => setDownload(event.target.checked)} />{t('shareAllowDownload')}</label>
    </fieldset> : null}
    {link && !confirmRevoke ? <div className="share-result">
      <label className="field">{t('file_share_link')}<input ref={linkInput} readOnly value={link.url} onFocus={event => event.target.select()} /></label>
      <p className="muted">{t('file_share_expires', { time: shownExpiry })}</p>
      <p className="muted">{t('shareMode_' + (link.access_mode ?? 'anonymous'))}{link.passcode_required ? ' · ' + t('sharePasscodeRequired') : ''}{link.allow_download ? ' · ' + t('shareAllowDownload') : ''}</p>
      <div className="share-result-actions">
        <button className="button" type="button" disabled={busy} onClick={() => { void copyLink(); }}><Copy size={16} />{t(copied ? 'file_share_copied' : 'file_share_copy')}</button>
        <a className="button" href={link.url} target="_blank" rel="noreferrer"><ExternalLink size={16} />{t('file_share_open')}</a>
        <button className="text-button danger-text" type="button" disabled={busy} onClick={() => setConfirmRevoke(true)}>{t('file_share_revoke')}</button>
      </div>
    </div> : null}
    {confirmRevoke ? <p className="modal-description">{t('file_share_revoke_hint')}</p> : null}
    <div className="modal-actions">
      <button className="button" type="button" disabled={busy} onClick={confirmRevoke ? () => setConfirmRevoke(false) : onClose}>{t(confirmRevoke ? 'cancel' : 'close')}</button>
      {confirmRevoke ? <button className="danger" type="button" disabled={busy} onClick={() => { void mutate(true); }}>{t('file_share_revoke')}</button> : null}
      {!confirmRevoke && !shared ? <button className="primary" type="button" disabled={busy || loading || !options || !selection || (!createLink && !ongoingReplacement)}
        onClick={() => { void mutate(false); }}>{t(busy ? 'busy' : ongoingReplacement ? 'file_share_publish_version' : 'file_share')}</button> : null}
    </div>
  </Modal>;
}
