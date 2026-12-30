import { Globe, RotateCcw } from 'lucide-react';
import { useState } from 'react';
import { reason, request } from '../api';
import type { Translate } from '../i18n';

interface ShareAddressHeroProps {
  t: Translate;
  activeAddress: string;
  candidateAddress: string;
  ddnsAvailable?: boolean;
  value: string;
  busy: boolean;
  invalid?: boolean;
  onChange: (value: string) => void;
  onReset: () => void;
  onSubmit: () => void;
}

/**
 * 设置中心顶部「分享地址」渐变主卡，样式与 API 中心顶部介绍卡对齐。
 */
export function ShareAddressHero({
  t,
  activeAddress,
  candidateAddress,
  ddnsAvailable,
  value,
  busy,
  invalid,
  onChange,
  onReset,
  onSubmit,
}: ShareAddressHeroProps) {
  const [candidates, setCandidates] = useState<string[] | null>(null);
  const [finding, setFinding] = useState(false);
  const [discoveryError, setDiscoveryError] = useState('');

  async function discover() {
    if (finding) return;
    setFinding(true);
    setDiscoveryError('');
    setCandidates(null);
    try {
      const result = await request<{ candidates: string[] }>('admin/settings/share-address/ddns');
      setCandidates(result.candidates);
    } catch (error) {
      setDiscoveryError(reason(error));
    } finally {
      setFinding(false);
    }
  }

  return (
    <section className="settings-hero" aria-labelledby="settings-share-hero-title">
      <div className="settings-hero-intro">
        <div className="settings-hero-heading">
          <Globe size={18} aria-hidden="true" />
          <h2 id="settings-share-hero-title">{t('settingsShareAddress')}</h2>
          <span className="settings-apply-badge">{t('settingsAppliesRestart')}</span>
        </div>
        <p className="settings-hero-desc">{t('settingsShareAddressHint')}</p>
        <div className="settings-hero-active">
          <span>{t('settingsShareAddressActive')}</span>
          <code><bdi>{activeAddress}</bdi></code>
        </div>
      </div>

      <form
        className="settings-hero-controls"
        noValidate
        onSubmit={event => {
          event.preventDefault();
          onSubmit();
        }}
      >
        <div className="settings-hero-input-row">
          <label className="settings-field settings-hero-field">
            <span>{t('settingsShareAddressURL')}</span>
            <input
              type="url"
              data-field-id="share-base-url"
              aria-invalid={invalid || undefined}
              className={invalid ? 'is-invalid' : undefined}
              autoCapitalize="none"
              spellCheck={false}
              maxLength={512}
              disabled={busy}
              placeholder={candidateAddress}
              value={value}
              onChange={event => onChange(event.target.value.trim())}
            />
          </label>
          <button
            type="button"
            className="button settings-hero-reset"
            disabled={busy}
            onClick={onReset}
          >
            <RotateCcw size={15} aria-hidden="true" />
            {t('settingsShareAddressReset')}
          </button>
        </div>
        {ddnsAvailable ? <div className="settings-hero-input-row">
          <button className="button" type="button" disabled={busy || finding} onClick={() => void discover()}>
            {t(finding ? 'loading' : 'settingsShareAddressFindDDNS')}
          </button>
          {discoveryError ? <span role="status">{t(discoveryError)}</span> : null}
          {candidates && candidates.length === 0 ? <span role="status">{t('settingsShareAddressNoDDNS')}</span> : null}
          {candidates?.length ? <label className="settings-field settings-hero-field">
            <span>{t('settingsShareAddressDDNSCandidate')}</span>
            <select value={candidates.includes(value) ? value : ''} disabled={busy || finding}
              onChange={event => { if (event.target.value) onChange(event.target.value); }}>
              <option value="">{t('settingsShareAddressChooseDDNS')}</option>
              {candidates.map(candidate => <option value={candidate} key={candidate}>{candidate}</option>)}
            </select>
          </label> : null}
        </div> : null}
      </form>
    </section>
  );
}
