import { useEffect, useState } from 'react';
import { Check, SlidersHorizontal } from 'lucide-react';
import { CardHeading } from '../admin-ui';
import { bytes } from '../api';
import type { Translate } from '../i18n';
import type { MediaFilters, SettingsResponse } from './settings-model';
import {
  DEFAULT_OUTPUT_QUOTA_BYTES,
  GiB,
  effectiveOutputQuotaBytes,
  formatConfirmedSizeEcho,
  formatExactSizeInput,
  formatSizeDisplay,
  parseSizeInput,
  type SizeParseResult,
} from './size-input';

export function Quantity({ label, unit: fixedUnit, value, fallback, onEdit, off }: {
  label: string; unit?: number; value?: number; fallback?: number;
  onEdit: (v?: number) => void; off?: boolean;
}) {
  const [draft, setDraft] = useState<{ text: string; unit: number }>();
  const displayed = value ?? fallback ?? (1024 ** 2);
  const unit = draft?.unit ?? fixedUnit ?? (displayed < 1024 ? 1 : displayed < (1024 ** 2) ? 1024 : (1024 ** 2));
  const suffix = fixedUnit === undefined ? (unit === 1 ? ' · B' : unit === 1024 ? ' · KiB' : ' · MiB') : '';
  const show = (n?: number) => n === undefined ? '' : String(n / unit);
  return (
    <label className="settings-field">
      <span>{label}{suffix}</span>
      <input type="number" min={unit === 1 ? 1 : 1 / unit} step={unit === 1 ? 1 : 'any'}
        disabled={off} placeholder={show(fallback)}
        value={off ? '' : draft?.text ?? show(value)}
        onBlur={() => setDraft(undefined)}
        onChange={event => {
          const raw = event.target.value;
          setDraft({ text: raw, unit });
          const n = Number(raw) * unit;
          onEdit(raw === '' ? undefined : n <= 0 ? -1 : unit === 1 ? n : Math.round(n) || -1);
        }} />
    </label>
  );
}

/**
 * 原片体积输入与确认控件：支持 `100 mb`、`100 MiB`、`100m`、纯数字（MiB）与小数，
 * 确认后才回写精确整数字节值，未确认状态通过 onPendingChange 上报父级拦截保存。
 */
export function SizeInput({
  t,
  label,
  value,
  fallback,
  allowZero = false,
  hasParent = false,
  hint,
  onConfirm,
  onPendingChange,
}: {
  t: Translate;
  label: string;
  value?: number;
  fallback?: number;
  allowZero?: boolean;
  hasParent?: boolean;
  hint?: string;
  onConfirm: (next?: number) => void;
  onPendingChange?: (pending: boolean) => void;
}) {
  const formattedValue = formatExactSizeInput(value);
  const [draft, setDraft] = useState<string>(formattedValue);
  const [dirty, setDirty] = useState(false);
  const [parseError, setParseError] = useState('');
  const [lastEcho, setLastEcho] = useState<Extract<SizeParseResult, { ok: true }> | null>(null);

  useEffect(() => {
    setDraft(formatExactSizeInput(value));
    setDirty(false);
    setParseError('');
    setLastEcho(null);
    onPendingChange?.(false);
  }, [value]);

  useEffect(() => () => {
    onPendingChange?.(false);
  }, []);

  const fallbackInfo = fallback !== undefined ? formatSizeDisplay(fallback) : { primary: '' };
  const placeholder = allowZero
    ? (hasParent && fallback !== undefined
        ? (fallback === 0 ? `${t('mpInherit')} · ${t('mfNoLimit')}` : `${t('mpInherit')} · ${fallbackInfo.primary}`)
        : t('mfMaxPlaceholder'))
    : (hasParent && fallback !== undefined
        ? `${t('mpInherit')} · ${fallbackInfo.primary}`
        : t('mfMinPlaceholder'));

  function handleChange(nextText: string) {
    setDraft(nextText);
    setDirty(true);
    setParseError('');
    setLastEcho(null);
    onPendingChange?.(true);
  }

  function applyConfirm() {
    const result = parseSizeInput(draft, { allowZero, allowEmpty: hasParent });
    if (!result.ok) {
      setParseError(`mfSizeErr_${result.error}`);
      onPendingChange?.(true);
      return;
    }
    setParseError('');
    setDirty(false);
    setLastEcho(result);
    onPendingChange?.(false);
    onConfirm(result.bytes);
  }

  function handleInherit() {
    setDraft('');
    setDirty(false);
    setParseError('');
    setLastEcho(null);
    onPendingChange?.(false);
    onConfirm(undefined);
  }

  const echo = lastEcho
    ? (lastEcho.kind === 'unlimited'
        ? { text: t('mfSizeEchoUnlimited') }
        : lastEcho.kind === 'inherit'
          ? { text: t('mfSizeEchoInherit') }
          : (() => {
              const info = formatConfirmedSizeEcho(lastEcho);
              return {
                text: info.approx
                  ? t('mfSizeEchoApprox', { value: info.primary, approx: info.approx })
                  : t('mfSizeEchoExact', { value: info.primary }),
              };
            })())
    : value !== undefined
      ? (() => {
          if (value === 0) return { text: t('mfSizeEchoUnlimited') };
          const info = formatSizeDisplay(value);
          return {
            text: info.approx
              ? t('mfSizeEchoApprox', { value: info.primary, approx: info.approx })
              : t('mfSizeEchoExact', { value: info.primary }),
          };
        })()
      : null;

  return (
    <div className="mf-size-field">
      <div className="mf-size-label-row">
        <span className="mf-size-label">{label}</span>
        {hasParent && value !== undefined ? (
          <button type="button" className="text-button" onClick={handleInherit}>
            {t('mpInherit')}
          </button>
        ) : null}
      </div>
      <div className="mf-size-row">
        <input
          type="text"
          inputMode="decimal"
          aria-label={label}
          aria-invalid={Boolean(parseError) || undefined}
          value={draft}
          placeholder={placeholder}
          onChange={e => handleChange(e.target.value)}
          onKeyDown={e => {
            if (e.key === 'Enter' && dirty) {
              e.preventDefault();
              applyConfirm();
            }
          }}
        />
        <button
          type="button"
          className={`button mf-size-confirm${dirty ? ' is-pending' : ''}`}
          disabled={!dirty && !parseError}
          onClick={applyConfirm}
        >
          <Check size={14} aria-hidden="true" />
          {t('mfSizeConfirm')}
        </button>
      </div>
      {parseError ? (
        <p className="mf-size-feedback is-error" role="alert">{t(parseError)}</p>
      ) : dirty ? (
        <p className="mf-size-feedback is-pending" role="status">{t('mfSizePendingHint')}</p>
      ) : echo ? (
        <p className="mf-size-feedback is-confirmed" role="status">
          {t('mfSizeConfirmedPrefix', { result: echo.text })}
        </p>
      ) : null}
      {hint ? <p className="settings-inline-hint mf-size-hint">{hint}</p> : null}
    </div>
  );
}

/**
 * 固定 GiB 显示的全局回传额度输入框，支持小数；未编辑时保留原始精确字节数。
 */
function QuotaGiBInput({
  label,
  value,
  fallback,
  onEdit,
}: {
  label: string;
  value?: number;
  fallback?: number;
  onEdit: (next?: number) => void;
}) {
  const [draft, setDraft] = useState<string>();
  const show = (n?: number) => (n === undefined || n <= 0 ? '' : String(Number((n / GiB).toFixed(4))));
  return (
    <label className="settings-field">
      <span>{label}</span>
      <input
        type="number"
        min={0.01}
        step="any"
        placeholder={show(fallback ?? DEFAULT_OUTPUT_QUOTA_BYTES)}
        value={draft ?? show(value)}
        onBlur={() => setDraft(undefined)}
        onChange={event => {
          const raw = event.target.value;
          setDraft(raw);
          if (raw.trim() === '') {
            onEdit(undefined);
            return;
          }
          const num = Number(raw);
          if (!Number.isFinite(num) || num <= 0) {
            onEdit(-1);
            return;
          }
          const rounded = Math.round(num * GiB);
          onEdit(Number.isSafeInteger(rounded) && rounded > 0 ? rounded : -1);
        }}
      />
    </label>
  );
}

export function FilterEditor({ t, value, config, disabled, change }: {
  t: Translate; value: MediaFilters; config: SettingsResponse;
  disabled: boolean; change: (v: MediaFilters) => void;
}) {
  const storage = config.output_storage;
  const fallbackQuota = effectiveOutputQuotaBytes(undefined, storage?.capacity_bytes, Boolean(storage));
  return (
    <section className="settings-card">
      <CardHeading icon={SlidersHorizontal} title={t('mfStorage')} description={t('mfStorageHint')} />
      <fieldset className="settings-card-body mf-fields" disabled={disabled}>
        {storage && <>
          <div className="mf-grid">
            <QuotaGiBInput
              label={`${t('mfCapacity')} · GiB`}
              value={value.capacity_bytes}
              fallback={fallbackQuota}
              onEdit={capacity_bytes => change({ ...value, capacity_bytes })}
            />
            <Quantity
              label={t('mfHours')}
              unit={1}
              value={value.retain_hours}
              fallback={24}
              onEdit={retain_hours => change({ ...value, retain_hours })}
            />
          </div>
          <label className="settings-toggle-row mf-auto-reclaim">
            <span className="settings-toggle-text">
              <strong>{t('mfAutoReclaim')}</strong>
              <span>{t('mfAutoReclaimHint')}</span>
            </span>
            <span className="settings-switch">
              <input
                type="checkbox"
                role="switch"
                checked={!!value.auto_reclaim}
                onChange={e => change({ ...value, auto_reclaim: e.target.checked })}
              />
              <span className="settings-switch-track" aria-hidden="true" />
            </span>
          </label>
          <p className="settings-inline-hint">
            {t('mfPrivateHint', { reserve: bytes(storage.reserve_bytes) })}
          </p>
        </>}
      </fieldset>
    </section>
  );
}
