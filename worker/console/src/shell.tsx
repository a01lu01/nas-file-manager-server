import type { FormEvent, ReactNode } from 'react'
import {
  ChevronRight,
  ExternalLink,
  History,
  LayoutDashboard,
  LoaderCircle,
  LockKeyhole,
  LogOut,
  RotateCw,
  Server,
  Settings,
} from 'lucide-react'
import { LanguageSelect, ThemeToggle, ErrorMessage } from '../../../web/src/components'
import { formatServerVersion } from '../../../web/src/brand'
import type { Theme } from '../../../web/src/theme'
import type { Info, Intake, Page } from './model'
import type { Language, T } from './text'

const tabs = {
  dashboard: LayoutDashboard,
  history: History,
  host: Server,
  settings: Settings,
}

interface Common {
  info?: Info
  t: T
  lang: Language
  language: (v: Language) => void
  theme: Theme
  toggleTheme: () => void
}
interface Frame extends Common {
  page: Page
  node?: string
  runningCount?: number
  intake?: Intake
  paired?: boolean
  online?: boolean
  go: (page: Page) => void
  signOut: () => void
  children: ReactNode
}

function Brand({ info, t }: Pick<Common, 'info' | 't'>) {
  const formatted = formatServerVersion(info ? info.version + '+build.' + info.build : undefined, t)
  return (
    <div className="brand">
      <img className="brand-symbol" src="/icon.png" alt="" aria-hidden="true" width={38} height={38} />
      <div className="brand-caption">
        <span>
          NFM <strong>Media</strong>
        </span>
        {formatted && (
          <small className="brand-version" title={formatted.title}>
            {formatted.label}
          </small>
        )}
      </div>
    </div>
  )
}

function Preferences({ t, lang, language, theme, toggleTheme }: Common) {
  return (
    <>
      <LanguageSelect t={t} value={lang} onChange={language} />
      <ThemeToggle theme={theme} onToggle={toggleTheme} t={t} />
    </>
  )
}

export function Shell(props: Frame) {
  const { page, go, node, runningCount = 0, intake, paired, online = true, signOut, t, children } = props
  const dotTone = !online
    ? 'is-danger'
    : paired === false
      ? 'is-warn'
      : !intake
        ? 'is-ok'
        : intake.mode === 'paused' || intake.mode === 'manual' || intake.rejected > 0
          ? 'is-warn'
          : intake.state === 'disabled' || intake.state === 'expired'
            ? 'is-danger'
            : 'is-ok'
  return (
    <div className="app-shell">
      <aside className="sidebar">
        <Brand {...props} />
        <nav className="main-nav">
          {(Object.keys(tabs) as Page[]).map((key) => {
            const Icon = tabs[key]
            return (
              <button
                key={key}
                className={page === key ? 'active' : ''}
                aria-current={page === key ? 'page' : undefined}
                onClick={() => go(key)}
              >
                <Icon size={19} />
                <span>{t(key)}</span>
                {key === 'dashboard' && runningCount > 0 && (
                  <span className="nav-pill" aria-label={t('running')}>
                    {runningCount}
                  </span>
                )}
                {key === 'host' && <span className={'nav-dot ' + dotTone} aria-hidden="true" />}
                {key === 'settings' && paired === false && (
                  <span className="nav-dot is-warn" aria-hidden="true" />
                )}
              </button>
            )
          })}
        </nav>
        <div className="sidebar-footer">
          <div className="sidebar-controls">
            <Preferences {...props} />
          </div>
          <span>{node}</span>
          {paired === false ? (
            <span className="nav-intake-hint">{t('unpaired')}</span>
          ) : intake ? (
            <span className="nav-intake-hint">
              {t(
                intake.mode === 'paused'
                  ? 'intakePaused'
                  : intake.mode === 'manual'
                    ? 'intakeManual'
                    : 'intakeAuto',
              )}
            </span>
          ) : null}
          <button className="text-button" onClick={signOut} aria-label={t('logout')}>
            <LogOut size={17} />
            {t('logout')}
          </button>
        </div>
      </aside>
      <div className="workspace">
        <main className="main-content">
          <header className="page-heading">
            <h1>{t(page)}</h1>
          </header>
          {children}
        </main>
      </div>
    </div>
  )
}

export function Login(
  props: Common & {
    onSubmit: (e: FormEvent<HTMLFormElement>) => void
    pending: boolean
    notice: string
    refresh: () => void
  },
) {
  const { pending, notice, info, onSubmit, t, refresh } = props
  return (
    <main className="login-page">
      <div className="login-language">
        <Preferences {...props} />
      </div>
      <section className="login-panel">
        <Brand {...props} />
        <h1>{t('signIn')}</h1>
        {info && <p>{t(info.linux ? 'linuxHint' : info.ssh ? 'ssh' : 'signHint')}</p>}
        <form onSubmit={onSubmit}>
          {info?.linux && (
            <label className="field">
              {t('username')}
              <input
                name="username"
                autoComplete="username"
                autoCapitalize="none"
                spellCheck={false}
                required
                maxLength={256}
                disabled={pending}
              />
            </label>
          )}
          {info && !info.ssh && (
            <label className="field">
              {t(info.linux ? 'password' : 'admin')}
              <input
                name={info.linux ? 'password' : 'key'}
                type="password"
                autoComplete="current-password"
                required
                maxLength={info.linux ? 512 : 256}
                disabled={pending}
              />
            </label>
          )}
          {notice && <ErrorMessage code={notice} t={t} />}
          {info ? (
            <button className="primary sign-in" disabled={pending}>
              {pending ? <LoaderCircle className="spin" size={18} /> : <LockKeyhole size={17} />}
              {t(pending ? 'signing' : info?.linux ? 'login' : 'enter')}
              <ChevronRight size={17} />
            </button>
          ) : (
            <button className="button" type="button" onClick={refresh}>
              <RotateCw size={15} />
              {t('refresh')}
            </button>
          )}
        </form>
      </section>
    </main>
  )
}

export interface Controls {
  t: T
  refresh: () => void
  loading: boolean
}
export function Refresh({ t, loading, refresh }: Controls) {
  return (
    <button className="button tasks-hero-refresh" type="button" disabled={loading} onClick={refresh}>
      <RotateCw size={15} className={loading ? 'spin' : ''} aria-hidden="true" />
      {t('refresh')}
    </button>
  )
}
export function OpenNAS({ home, t }: { home: string; t: T }) {
  return home.startsWith('https://') ? (
    <a className="button" href={home} rel="noreferrer" target="_blank">
      <ExternalLink size={15} />
      {t('nas')}
    </a>
  ) : null
}
