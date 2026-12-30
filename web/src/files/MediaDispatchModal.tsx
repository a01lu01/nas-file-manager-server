import { useEffect, useMemo, useState } from 'react';
import { Check, Cpu, Film, Image } from 'lucide-react';
import { bytes, join, post, query, reason, request, type Entry } from '../api';
import { Empty, ErrorMessage, Modal } from '../components';
import type { Translate } from '../i18n';
import type { Preset } from '../media-center-model';
import { classifyMediaDispatchEntries, type MediaSkipReason } from './file-model';
import { DispatchTargets, dispatchChoices, type TargetNode } from './DispatchTargets';

const MAX_DISPATCH_BATCH = 50;

interface EncodeOptions {
  heif_allowed?: boolean;
  video_allowed?: boolean;
  nodes?: TargetNode[];
  output_enabled: boolean;
  presets: Preset[];
}

interface DispatchOutcome {
  name: string;
  kind: 'video' | 'heif';
  ok: boolean;
  state?: string;
  error?: string;
}

const SKIP_REASON_KEYS: Record<MediaSkipReason, string> = {
  folder: 'mediaDispatchSkipFolder',
  unsupported: 'mediaDispatchSkipUnsupported',
  no_video_permission: 'mediaDispatchSkipNoVideoPerm',
  no_heif_permission: 'mediaDispatchSkipNoHeifPerm',
  output_disabled: 'mediaDispatchSkipOutputDisabled',
  no_presets: 'mediaDispatchSkipNoPresets',
};

function presetLabel(p: Preset) {
  return `${p.name} · ${p.revision.slice(0, 10)}`;
}

export function MediaDispatchModal({
  rootID,
  path,
  entries,
  canVideo,
  canHeif,
  onClose,
  onCompleted,
  t,
}: {
  rootID: string;
  path: string;
  entries: readonly Entry[];
  canVideo: boolean;
  canHeif: boolean;
  onClose: () => void;
  onCompleted: (summary: { succeeded: number; failed: number }) => void;
  t: Translate;
}) {
  const [options, setOptions] = useState<EncodeOptions>();
  const [targets, setTargets] = useState<string[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [presetIndex, setPresetIndex] = useState(0);
  const [checkedNames, setCheckedNames] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [progress, setProgress] = useState<{ done: number; total: number }>();
  const [outcomes, setOutcomes] = useState<DispatchOutcome[]>();
  const [batchKey] = useState(() => crypto.randomUUID());

  useEffect(() => {
    setTargets([]);
    const ctrl = new AbortController();
    setLoading(true);
    setLoadError('');
    request<EncodeOptions>(`files/media-encode/options?${query({ root: rootID, directory: path })}`, {
      signal: ctrl.signal,
    })
      .then((value) => {
        if (ctrl.signal.aborted) return;
        setOptions({
          output_enabled: Boolean(value.output_enabled),
          heif_allowed: value.heif_allowed,
          video_allowed: value.video_allowed,
          nodes: Array.isArray(value.nodes) ? value.nodes : [],
          presets: Array.isArray(value.presets) ? value.presets : [],
        });
      })
      .catch((failure) => {
        if (!ctrl.signal.aborted) {
          setLoadError(reason(failure));
          setOptions({ output_enabled: false, presets: [] });
        }
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setLoading(false);
      });
    return () => ctrl.abort();
  }, [rootID, path, canVideo, canHeif]);

  const classified = useMemo(() => {
    const outputEnabled = Boolean(options?.output_enabled);
    const hasPresets = Boolean(options?.presets.length);
    return classifyMediaDispatchEntries(entries, {
      canVideo: canVideo && options?.video_allowed !== false,
      canHeif: canHeif && options?.heif_allowed !== false,
      outputEnabled,
      hasPresets,
    });
  }, [entries, canVideo, canHeif, options]);

  useEffect(() => {
    if (loading) return;
    setCheckedNames(classified.dispatchable.slice(0, MAX_DISPATCH_BATCH).map((item) => item.entry.name));
  }, [loading, classified.dispatchable]);

  const selectedItems = classified.dispatchable.filter((item) => checkedNames.includes(item.entry.name));
  const selectedVideos = selectedItems.filter((item) => item.kind === 'video');
  const selectedImages = selectedItems.filter((item) => item.kind === 'heif');
  const presets = options?.presets ?? [];
  const activePreset = presets[presetIndex];
  const choices = dispatchChoices(options?.nodes ?? [], targets, {
    video: selectedVideos.length > 0, heif: selectedImages.length > 0, preset: activePreset,
  });
  const invalidTargets = choices.invalid;
  const overLimit = selectedItems.length > MAX_DISPATCH_BATCH;
  const selectableCount = Math.min(classified.dispatchable.length, MAX_DISPATCH_BATCH);
  const allChecked = selectableCount > 0 && checkedNames.length >= selectableCount;

  function toggleItem(name: string) {
    setCheckedNames((prev) => (prev.includes(name) ? prev.filter((item) => item !== name) : [...prev, name]));
  }

  function toggleAll() {
    if (allChecked) {
      setCheckedNames([]);
    } else {
      setCheckedNames(classified.dispatchable.slice(0, MAX_DISPATCH_BATCH).map((item) => item.entry.name));
    }
  }

  async function submitDispatch() {
    if (busy || invalidTargets || !selectedItems.length || overLimit) return;
    if (selectedVideos.length > 0 && !activePreset) return;
    setBusy(true);
    setProgress({ done: 0, total: selectedItems.length });
    const results: DispatchOutcome[] = [];
    for (let i = 0; i < selectedItems.length; i += 1) {
      const item = selectedItems[i];
      const fullPath = join(path, item.entry.name);
      const idemKey = `${batchKey}-${i}-${item.kind}-${item.entry.version}`.slice(0, 128);
      try {
        if (item.kind === 'video') {
          const res = await post<{ state?: string }>(
            'files/media-encode',
            {
              root_id: rootID,
              ...(targets.length ? { target_nodes: targets } : {}),
              path: fullPath,
              version: item.entry.version,
              profile: { name: activePreset.name, revision: activePreset.revision },
            },
            undefined,
            idemKey,
          );
          results.push({ name: item.entry.name, kind: 'video', ok: true, state: res.state });
        } else {
          const res = await post<{ state?: string }>(
            'files/heif-export',
            {
              root_id: rootID,
              ...(targets.length ? { target_nodes: targets } : {}),
              path: fullPath,
              version: item.entry.version,
            },
            undefined,
            idemKey,
          );
          if (res.state === 'failed' || res.state === 'attempts_exhausted') {
            results.push({ name: item.entry.name, kind: 'heif', ok: false, error: 'heifFailed' });
          } else {
            results.push({ name: item.entry.name, kind: 'heif', ok: true, state: res.state });
          }
        }
      } catch (failure) {
        results.push({ name: item.entry.name, kind: item.kind, ok: false, error: reason(failure) });
      }
      setProgress({ done: i + 1, total: selectedItems.length });
    }
    setOutcomes(results);
    setBusy(false);
    const succeeded = results.filter((r) => r.ok).length;
    const failed = results.length - succeeded;
    onCompleted({ succeeded, failed });
  }

  return (
    <Modal title={t('mediaDispatchTitle')} t={t} busy={busy} onClose={onClose}>
      <div className="mc-form">
        {loadError ? <ErrorMessage code={loadError} t={t} /> : null}
        {loading ? (
          <Empty loading>{t('loading')}</Empty>
        ) : outcomes ? (
          <>
            <p className="settings-banner settings-banner-success" role="status">
              <Check size={15} />
              {t('mediaDispatchSummary', {
                ok: outcomes.filter((r) => r.ok).length,
                failed: outcomes.filter((r) => !r.ok).length,
              })}
            </p>
            <div className="mc-list">
              {outcomes.map((item) => (
                <div key={item.name} className="files-dispatch-row">
                  <span className="files-dispatch-name">{item.name}</span>
                  <span className={`files-mini-tag ${item.ok ? 'is-ok' : 'is-warn'}`}>
                    {item.ok ? t('mediaDispatchQueued') : t(item.error || 'storage_failure')}
                  </span>
                </div>
              ))}
            </div>
            <div className="modal-actions">
              <button type="button" className="primary" onClick={onClose}>
                {t('close')}
              </button>
            </div>
          </>
        ) : (
          <>
            <p className="modal-description">{t('mediaDispatchHint')}</p>
            <div className="files-dispatch-stats">
              <span className="files-mini-tag is-brand">
                <Film size={12} aria-hidden="true" />
                {t('mediaDispatchVideoCount', { count: selectedVideos.length })}
              </span>
              <span className="files-mini-tag is-ok">
                <Image size={12} aria-hidden="true" />
                {t('mediaDispatchImageCount', { count: selectedImages.length })}
              </span>
              {classified.skipped.length > 0 ? (
                <span className="files-mini-tag is-warn">
                  {t('mediaDispatchSkippedCount', { count: classified.skipped.length })}
                </span>
              ) : null}
            </div>

            {classified.videos.length > 0 && presets.length > 0 ? (
              <label className="settings-field">
                <span>{t('mcPreset')}</span>
                <select
                  aria-label={t('mcPreset')}
                  disabled={busy}
                  value={presetIndex}
                  onChange={(e) => setPresetIndex(Number(e.target.value))}
                >
                  {presets.map((p, idx) => (
                    <option key={p.name + p.revision} value={idx}>
                      {presetLabel(p)}
                    </option>
                  ))}
                </select>
              </label>
            ) : null}

            {choices.nodes.length > 0 && classified.dispatchable.length > 0 && (
              <DispatchTargets choices={choices} onChange={setTargets} busy={busy} t={t} />
            )}

            {classified.dispatchable.length > 0 ? (
              <>
                <div className="files-dispatch-header">
                  <strong>{t('mediaDispatchEligible', { count: classified.dispatchable.length })}</strong>
                  {classified.dispatchable.length > 1 ? (
                    <button type="button" className="text-button" disabled={busy} onClick={toggleAll}>
                      {t(allChecked ? 'mcClearAllRoots' : 'mcSelectAllRoots')}
                    </button>
                  ) : null}
                </div>
                <div className="mc-list">
                  {classified.dispatchable.map((item) => (
                    <label className="mc-check" key={item.entry.name}>
                      <input
                        type="checkbox"
                        disabled={busy}
                        checked={checkedNames.includes(item.entry.name)}
                        onChange={() => toggleItem(item.entry.name)}
                      />
                      <span className="files-dispatch-name">{item.entry.name}</span>
                      <span className={`files-mini-tag ${item.kind === 'video' ? 'is-brand' : 'is-ok'}`}>
                        {t(item.kind === 'video' ? 'mediaDispatchKindVideo' : 'mediaDispatchKindHeif')}
                      </span>
                      <small>{bytes(item.entry.size)}</small>
                    </label>
                  ))}
                </div>
                {overLimit ? (
                  <p className="settings-inline-hint">
                    {t('mediaDispatchBatchLimit', { max: MAX_DISPATCH_BATCH })}
                  </p>
                ) : null}
              </>
            ) : (
              <p className="settings-inline-hint">{t('mediaDispatchEmpty')}</p>
            )}

            {classified.skipped.length > 0 ? (
              <details className="mc-details">
                <summary>{t('mediaDispatchSkippedList', { count: classified.skipped.length })}</summary>
                <div className="mc-list">
                  {classified.skipped.map((item) => (
                    <div key={item.entry.name} className="files-dispatch-row">
                      <span className="files-dispatch-name">{item.entry.name}</span>
                      <small>{t(SKIP_REASON_KEYS[item.reason])}</small>
                    </div>
                  ))}
                </div>
              </details>
            ) : null}

            {busy && progress ? (
              <div className="mc-progress" role="status">
                <progress value={progress.done} max={progress.total} />
                <span>
                  {progress.done} / {progress.total}
                </span>
              </div>
            ) : null}

            <div className="modal-actions">
              <button type="button" className="button" disabled={busy} onClick={onClose}>
                {t('cancel')}
              </button>
              <button
                type="button"
                className="primary"
                disabled={
                  busy ||
                  invalidTargets ||
                  selectedItems.length === 0 ||
                  overLimit ||
                  (selectedVideos.length > 0 && !activePreset)
                }
                onClick={() => void submitDispatch()}
              >
                <Cpu size={14} aria-hidden="true" />
                {busy
                  ? t('busy')
                  : t('mediaDispatchSubmit', { count: selectedItems.length })}
              </button>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}
