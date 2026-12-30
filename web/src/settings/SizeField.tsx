import { useEffect, useState } from 'react';
import { Check } from 'lucide-react';
import type { Translate } from '../i18n';
import type { PendingSizeEntry } from './media-plan';
import { formatExactSizeInput, formatSizeDisplay, parseSizeInput } from './size-input';

/**
 * 统一 38px 复合原片体积输入控件：
 * - 仅在用户输入与已确认值不同或报错时显示「确认」按钮，支持回车确认并阻止表单误提交。
 * - 最大体积填 0 显示内联「不限」徽章；目录规则留空确认恢复继承。
 * - 通过 pendingEntry / onPendingChange 跨范围保留未确认输入。
 */
export function SizeField({
  id,
  t,
  label,
  value,
  fallback,
  allowZero = false,
  hasParent = false,
  minBoundBytes,
  hint,
  pendingEntry,
  onPendingChange,
  onConfirm,
  onRestoreInherit,
}: {
  id: string;
  t: Translate;
  label: string;
  value?: number;
  fallback?: number;
  allowZero?: boolean;
  hasParent?: boolean;
  minBoundBytes?: number;
  hint?: string;
  pendingEntry?: PendingSizeEntry;
  onPendingChange?: (entry: { text: string; error?: string } | null) => void;
  onConfirm: (next?: number) => void;
  onRestoreInherit?: () => void;
}) {
  const formatted = formatExactSizeInput(value);
  const [text, setText] = useState<string>(pendingEntry?.text ?? formatted);
  const [localError, setLocalError] = useState<string>(pendingEntry?.error ?? '');
  const [confirmation, setConfirmation] = useState<{ bytes?: number; note: string }>();
  const confirmedNote = confirmation && value === confirmation.bytes ? confirmation.note : '';

  const isDirty = pendingEntry !== undefined || (text.trim() !== formatted.trim() && !confirmedNote);

  useEffect(() => {
    if (pendingEntry !== undefined) {
      setText(pendingEntry.text);
      setLocalError(pendingEntry.error ?? '');
    } else {
      setText(formatExactSizeInput(value));
      setLocalError('');
    }
  }, [value, pendingEntry?.text, pendingEntry?.error]);

  const fallbackInfo = fallback !== undefined ? formatSizeDisplay(fallback) : { primary: '' };
  const placeholder = allowZero
    ? hasParent && fallback !== undefined
      ? fallback === 0
        ? `${t('mpInherit')} · ${t('mfNoLimit')}`
        : `${t('mpInherit')} · ${fallbackInfo.primary}`
      : t('mfMaxPlaceholder')
    : hasParent && fallback !== undefined
      ? `${t('mpInherit')} · ${fallbackInfo.primary}`
      : t('mfMinPlaceholder');

  function handleInput(next: string) {
    setText(next);
    setLocalError('');
    setConfirmation(undefined);
    if (next.trim() === formatted.trim()) {
      onPendingChange?.(null);
    } else {
      onPendingChange?.({ text: next });
    }
  }

  function applyConfirm() {
    const result = parseSizeInput(text, { allowZero, allowEmpty: hasParent });
    if (!result.ok) {
      setLocalError(result.error);
      onPendingChange?.({ text, error: result.error });
      return;
    }
    if (allowZero && result.kind === 'bytes' && minBoundBytes !== undefined && result.bytes < minBoundBytes) {
      setLocalError('max_lt_min');
      onPendingChange?.({ text, error: 'max_lt_min' });
      return;
    }
    setLocalError('');
    onPendingChange?.(null);
    const setConfirmedNote = (note: string) => setConfirmation({ bytes: result.bytes, note });
    if (result.kind === 'inherit') {
      setConfirmedNote(t('mfSizeEchoInherit'));
      onConfirm(undefined);
    } else if (result.kind === 'unlimited') {
      setConfirmedNote(t('mfSizeEchoUnlimited'));
      onConfirm(0);
    } else if (result.decimal && result.approxMiB) {
      setConfirmedNote(
        t('mfSizeEchoApprox', { value: `${result.value} ${result.unitLabel}`, approx: result.approxMiB }),
      );
      onConfirm(result.bytes);
    } else {
      setConfirmedNote(t('mfSizeEchoExact', { value: `${result.value} ${result.unitLabel}` }));
      onConfirm(result.bytes);
    }
  }

  const showConfirmBtn = isDirty || Boolean(localError);
  const errorText =
    localError === 'max_lt_min'
      ? t('maErrMaxLtMin', { min: formatExactSizeInput(minBoundBytes) })
      : localError
        ? t(`mfSizeErr_${localError}`)
        : '';
  const showUnlimitedBadge = allowZero && !isDirty && (value === 0 || (value === undefined && fallback === 0));

  const currentEcho =
    !isDirty && !localError && !confirmedNote && value !== undefined
      ? value === 0
        ? t('mfSizeEchoUnlimited')
        : (() => {
            const info = formatSizeDisplay(value);
            return info.approx
              ? t('mfSizeEchoApprox', { value: info.primary, approx: info.approx })
              : t('mfSizeEchoExact', { value: info.primary });
          })()
      : '';

  return (
    <div className="mf-size-field">
      <div className="mf-size-label-row">
        <label className="mf-size-label" htmlFor={id}>{label}</label>
        {hasParent && value !== undefined && onRestoreInherit ? (
          <button
            type="button"
            className="text-button"
            onClick={() => {
              setText('');
              setLocalError('');
              setConfirmation(undefined);
              onPendingChange?.(null);
              onRestoreInherit();
            }}
          >
            {t('mpInherit')}
          </button>
        ) : null}
      </div>
      <div className={`mf-composite${errorText ? ' is-invalid' : ''}`}>
        <input
          id={id}
          data-field-id={id}
          type="text"
          inputMode="decimal"
          aria-label={label}
          aria-invalid={Boolean(errorText) || undefined}
          value={text}
          placeholder={placeholder}
          onChange={e => handleInput(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Enter' && showConfirmBtn) {
              e.preventDefault();
              applyConfirm();
            }
          }}
        />
        {showUnlimitedBadge ? <span className="mf-composite-addon">{t('mfNoLimit')}</span> : null}
        {showConfirmBtn ? (
          <button type="button" className="mf-composite-btn" onClick={applyConfirm}>
            <Check size={14} aria-hidden="true" />
            {t('mfSizeConfirm')}
          </button>
        ) : null}
      </div>
      {errorText ? (
        <p className="mf-size-feedback is-error" role="alert">{errorText}</p>
      ) : isDirty ? (
        <p className="mf-size-feedback is-pending" role="status">{t('mfSizePendingHint')}</p>
      ) : confirmedNote ? (
        <p className="mf-size-feedback is-confirmed" role="status">
          {t('mfSizeConfirmedPrefix', { result: confirmedNote })}
        </p>
      ) : currentEcho ? (
        <p className="mf-size-feedback is-confirmed" role="status">
          {t('mfSizeConfirmedPrefix', { result: currentEcho })}
        </p>
      ) : hint ? (
        <p className="settings-inline-hint mf-size-hint">{hint}</p>
      ) : null}
    </div>
  );
}
