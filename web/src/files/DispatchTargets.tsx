import { Check, RotateCcw } from 'lucide-react';
import type { Translate } from '../i18n';
import type { Preset } from '../media-center-model';

const MAX_TARGETS = 32;

export interface TargetNode {
  id: string;
  label: string;
  state: string;
  online: boolean;
  root_allowed: boolean;
  video: boolean;
  heif: boolean;
  profiles?: Pick<Preset, 'name' | 'revision'>[];
}

type Requirements = { video: boolean; heif: boolean; preset?: Pick<Preset, 'name' | 'revision'> };

// Mirrors validDispatch. A paused or offline target may still be queued.
function unavailableReason(node: TargetNode, needs: Requirements) {
  if (!node.root_allowed) return 'dispatchNoRoot';
  if (node.state === 'draining') return 'mcDraining';
  if (needs.heif && !node.heif) return 'dispatchNoHeif';
  if (needs.video && !node.video) return 'dispatchNoVideo';
  if (needs.video && node.online && !node.profiles?.some(p =>
    p.name === needs.preset?.name && p.revision === needs.preset?.revision)) return 'dispatchNoPreset';
}

export function dispatchChoices(nodes: TargetNode[], targets: string[], needs: Requirements) {
  const selected = new Set(targets);
  const options = nodes.map(node => {
    const blocked = unavailableReason(node, needs);
    const status = blocked ?? (node.state !== 'ready' ? 'mcPaused' : node.online ? 'mcOnline' : 'mcOffline');
    return { id: node.id, label: node.label, checked: selected.has(node.id), blocked, status };
  });
  const validCount = options.filter(option => option.checked && !option.blocked).length;
  return {
    nodes: options,
    targets,
    invalid: validCount !== targets.length || targets.length > MAX_TARGETS,
    full: targets.length >= MAX_TARGETS,
  };
}

export function DispatchTargets({ choices, onChange, busy, t }: {
  choices: ReturnType<typeof dispatchChoices>;
  onChange: (ids: string[]) => void;
  busy: boolean;
  t: Translate;
}) {
  const { nodes, targets, invalid, full } = choices;
  const automatic = targets.length === 0;
  return (
    <section className="mc-form-section files-dispatch-targets" role="group" aria-label={t('dispatchTargets')}>
      <header className="mc-form-section-head">
        <div className="mc-form-section-title">
          <h4>{t('dispatchTargets')}</h4>
          {!automatic && <span className="settings-count-pill">{t('dispatchCount', { count: targets.length })}</span>}
        </div>
        {automatic ? (
          <span className="files-mini-tag is-brand"><Check size={13} aria-hidden="true" />{t('dispatchAuto')}</span>
        ) : (
          <button type="button" className="text-button" onClick={() => onChange([])} disabled={busy}>
            <RotateCcw size={13} aria-hidden="true" />{t('dispatchReset')}
          </button>
        )}
      </header>
      <div className="files-dispatch-options">
        {nodes.map(({ id, label, checked, blocked, status }) => {
          const disabled = busy || (!checked && (!!blocked || full));
          const tone = blocked || status === 'mcPaused' ? 'is-warn' : status === 'mcOnline' ? 'is-ok' : '';
          return (
            <label key={id} className={'settings-check-chip mc-chip files-dispatch-node'
              + (checked ? ' is-selected' : '') + (disabled ? ' is-disabled' : '')}>
              <input type="checkbox" checked={checked} disabled={disabled}
                onChange={() => onChange(checked ? targets.filter(target => target !== id) : [...targets, id])} />
              <span className="files-dispatch-name">{label}</span>
              <span className={'files-mini-tag ' + tone}>{t(status)}</span>
            </label>
          );
        })}
      </div>
      {invalid
        ? <div className="mc-form-validation" role="alert">{t('dispatchInvalid')}</div>
        : <small role="status">{automatic ? t('dispatchChoose') : t('dispatchPinned')}
          {full && ' ' + t('dispatchLimit', { max: MAX_TARGETS })}</small>}
    </section>
  );
}
