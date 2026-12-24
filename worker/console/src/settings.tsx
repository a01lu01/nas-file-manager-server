import { Settings as SettingsIcon } from 'lucide-react'
import type { Library, View } from './model'
import { OpenNAS, Refresh, type Controls } from './shell'
import { PairingCard } from './pairing'
import { IntakePanel } from './intake'
import { Profiles } from './profiles'
import { PolicyEditor } from './policy'
import type { Section } from './policy-model'

type SettingsProps = Controls & {
  initial?: Section
  view: View
  lib?: Library
  lang: string
  online: boolean
  token: string
  expire: () => void
}

export function SettingsPage({
  initial,
  view,
  lib,
  t,
  lang,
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

      <PolicyEditor initial={initial} policy={view.policy} {...{ t, token, online, refresh, expire }}>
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
      </PolicyEditor>
    </div>
  )
}
