import { Moon, Palette, Settings as SettingsIcon, Sun } from 'lucide-react'
import { LanguageSelect } from '../../../web/src/components'
import type { Theme } from '../../../web/src/theme'
import type { Library, View } from './model'
import type { Language } from './text'
import { OpenNAS, Refresh, type Controls } from './shell'
import { PairingCard } from './pairing'
import { IntakePanel } from './intake'
import { Profiles } from './profiles'
import { PolicyEditor } from './policy'
import type { Section } from './policy-model'

type SettingsProps = Controls & {
  section: Section
  selectSection: (section: Section) => void
  view: View
  lib?: Library
  lang: Language
  language: (v: Language) => void
  theme: Theme
  setTheme: (next: Theme) => void
  online: boolean
  token: string
  expire: () => void
}

export function SettingsPage({
  section,
  selectSection,
  view,
  lib,
  t,
  lang,
  language,
  theme,
  setTheme,
  online,
  token,
  loading,
  refresh,
  expire,
}: SettingsProps) {
  const legacyEditable = lib && !lib.remote
  return (
    <div className="settings-page">
      <section className="settings-hero">
        <div className="settings-hero-intro">
          <div className="settings-hero-heading">
            <SettingsIcon size={18} aria-hidden="true" />
            <h2>{t('settingsTitle')}</h2>
            <span className="status">{view.node}</span>
          </div>
          <p className="settings-hero-desc">{t('settingsDesc')}</p>
        </div>
        <div className="settings-hero-input-row">
          <Refresh t={t} loading={loading} refresh={refresh} />
          <OpenNAS home={view.home} t={t} />
        </div>
      </section>

      <PolicyEditor
        policy={view.policy}
        {...{ section, selectSection, t, token, online, loading, refresh, expire }}
      >
        <PairingCard view={view} t={t} token={token} online={online} refresh={refresh} expire={expire} />

        {view.intake && (
          <IntakePanel
            value={view.intake}
            t={t}
            lang={lang}
            token={token}
            online={online}
            refresh={refresh}
            expire={expire}
          />
        )}

        {legacyEditable && (
          <Profiles
            embedded
            t={t}
            lib={lib}
            token={token}
            home={view.home}
            loading={loading}
            refresh={refresh}
            expire={expire}
          />
        )}

        <section className="settings-card">
          <div className="settings-card-header">
            <div className="settings-card-title">
              <Palette size={18} aria-hidden="true" />
              <div>
                <h3>{t('appearanceTitle')}</h3>
                <p className="settings-card-desc">{t('appearanceDesc')}</p>
              </div>
            </div>
          </div>
          <div className="settings-card-body">
            <div className="settings-grid-two">
              <label className="settings-field">
                <span>{t('language')}</span>
                <LanguageSelect t={t} value={lang} onChange={language} />
              </label>
              <div className="settings-field">
                <span>{t('themeLabel')}</span>
                <div className="intake-segment" role="radiogroup" aria-label={t('themeLabel')}>
                  <button
                    type="button"
                    role="radio"
                    aria-checked={theme === 'light'}
                    className={'intake-segment-btn theme-segment-opt' + (theme === 'light' ? ' is-active' : '')}
                    onClick={() => setTheme('light')}
                  >
                    <Sun size={14} aria-hidden="true" />
                    <span>{t('themeLight')}</span>
                  </button>
                  <button
                    type="button"
                    role="radio"
                    aria-checked={theme === 'dark'}
                    className={'intake-segment-btn theme-segment-opt' + (theme === 'dark' ? ' is-active' : '')}
                    onClick={() => setTheme('dark')}
                  >
                    <Moon size={14} aria-hidden="true" />
                    <span>{t('themeDark')}</span>
                  </button>
                </div>
              </div>
            </div>
          </div>
        </section>
      </PolicyEditor>
    </div>
  )
}
