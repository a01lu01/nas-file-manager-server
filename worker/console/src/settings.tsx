import { Moon, Palette, Sun } from 'lucide-react'
import { LanguageSelect } from '../../../web/src/components'
import type { Theme } from '../../../web/src/theme'
import type { Library, View } from './model'
import type { Language } from './text'
import { type Controls } from './shell'
import { PairingCard } from './pairing'
import { IntakePanel } from './intake'
import { Profiles } from './profiles'
import { PolicyEditor } from './policy'
import { HintTip } from './policy-fields'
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
  const footer = (
    <>
      {legacyEditable && (
        <div className="policy-span-full">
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
        </div>
      )}

      <section className="settings-card settings-appearance-card">
        <div className="settings-card-header">
          <div className="settings-card-title">
            <Palette size={18} aria-hidden="true" />
            <div>
              <h3>
                {t('appearanceTitle')}
                <HintTip text={t('appearanceDesc')} align="start" />
              </h3>
            </div>
          </div>
        </div>
        <div className="settings-card-body">
          <div className="settings-grid-two settings-appearance-grid">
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
    </>
  )
  return (
    <div className="settings-page">
      <PolicyEditor
        lang={lang}
        policy={view.policy}
        footer={footer}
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
      </PolicyEditor>
    </div>
  )
}
