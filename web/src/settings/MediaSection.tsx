import { Film } from 'lucide-react';
import type { Translate } from '../i18n';
import type { SettingsResponse } from './settings-model';

interface MediaSectionProps {
  t: Translate;
  config: SettingsResponse;
  dispatch: Record<string, string>;
  busy: boolean;
  onChangeDispatch: (root: string, mode: 'automatic' | 'manual') => void;
}

export function MediaSection({
  t,
  config,
  dispatch,
  busy,
  onChangeDispatch,
}: MediaSectionProps) {
  function rootLabel(id: string) {
    return config.roots.find(root => root.id === id)?.label || id;
  }

  return (
    <div className="settings-stack">
      <section className="settings-card">
        <div className="settings-card-header">
          <div className="settings-card-title">
            <Film size={18} aria-hidden="true" />
            <div>
              <h3>{t('settingsMedia')}</h3>
              <p className="settings-card-desc">{t('settingsMediaHint')}</p>
            </div>
          </div>
        </div>

        <div className="settings-card-body">
          <div className="settings-toggle-list">
            {Object.entries(config.media_defaults).map(([root, defaultMode]) => {
              const mode = dispatch[root] ?? defaultMode;
              const automatic = mode === 'automatic';
              return (
                <label className="settings-toggle-row" key={root}>
                  <div className="settings-toggle-text">
                    <strong>{rootLabel(root)} · {t('settingsAutoDispatch')}</strong>
                    <span>{t(automatic ? 'settingsMediaAutoDesc' : 'settingsMediaManualDesc')}</span>
                  </div>
                  <span className="settings-switch">
                    <input
                      type="checkbox"
                      role="switch"
                      disabled={busy}
                      checked={automatic}
                      onChange={event => onChangeDispatch(root, event.target.checked ? 'automatic' : 'manual')}
                    />
                    <span className="settings-switch-track" aria-hidden="true" />
                  </span>
                </label>
              );
            })}
          </div>
        </div>
      </section>
    </div>
  );
}
