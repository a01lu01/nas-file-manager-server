import { FilterEditor } from './FilterEditor';
import type { MediaFilters } from './settings-model';
import { Film } from 'lucide-react';
import type { Translate } from '../i18n';
import type { ProfileRef, SettingsResponse } from './settings-model';

interface MediaSectionProps {
  filters?: MediaFilters;
  onFilters?: (value: MediaFilters) => void;
  t: Translate;
  config: SettingsResponse;
  dispatch: Record<string, string>;
  profiles?: Record<string, ProfileRef>;
  onProfile?: (root: string, profile: ProfileRef) => void;
  busy: boolean;
  onChangeDispatch: (root: string, mode: 'automatic' | 'manual') => void;
}

export function MediaSection({
  t,
  config,
  dispatch,
  busy,
  onChangeDispatch,
  filters,
  onFilters,
  profiles,
  onProfile,
}: MediaSectionProps) {
  function rootLabel(id: string) {
    return config.roots.find((root) => root.id === id)?.label || id;
  }

  return (
    <div className="settings-stack">
      {onFilters && <FilterEditor t={t} config={config} disabled={busy} label={rootLabel}
        value={filters ?? config.settings.media_filters ?? { default: {} }} change={onFilters} />}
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
              const preset =
                profiles?.[root] ?? config.settings.media_profiles?.[root] ?? config.media_profiles?.[root];
              const options = [config.media_profiles?.[root], preset, ...(config.media_presets ?? [])]
                .filter((p): p is ProfileRef => Boolean(p))
                .filter(
                  (p, i, all) => all.findIndex((x) => x.revision === p.revision && x.name === p.name) === i,
                );
              return (
                <div key={root}>
                  <label className="settings-toggle-row" key={root}>
                    <div className="settings-toggle-text">
                      <strong>
                        {rootLabel(root)} · {t('settingsAutoDispatch')}
                      </strong>
                      <span>{t(automatic ? 'settingsMediaAutoDesc' : 'settingsMediaManualDesc')}</span>
                    </div>
                    <span className="settings-switch">
                      <input
                        type="checkbox"
                        role="switch"
                        disabled={busy}
                        checked={automatic}
                        onChange={(event) =>
                          onChangeDispatch(root, event.target.checked ? 'automatic' : 'manual')
                        }
                      />
                      <span className="settings-switch-track" aria-hidden="true" />
                    </span>
                  </label>
                  {preset && onProfile && (
                    <label className="settings-field">
                      {t('mcPreset')}
                      <select
                        disabled={busy}
                        value={options.findIndex(
                          (x) => x.revision === preset.revision && x.name === preset.name,
                        )}
                        onChange={(e) => {
                          const { name, revision } = options[Number(e.target.value)];
                          onProfile(root, { name, revision });
                        }}
                      >
                        {options.map((p, i) => (
                          <option key={i} value={i}>
                            {p.name} · {p.revision.slice(0, 10)}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      </section>
    </div>
  );
}
