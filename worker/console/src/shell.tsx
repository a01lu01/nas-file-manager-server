import { buildRevision } from './build-label'
import type { FormEvent, ReactNode } from 'react'
import {
  ChevronRight,
  ExternalLink,
  History,
  LayoutDashboard,
  Link2,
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
import { stamp, type Info, type Intake, type Page, type View } from './model'
import type { Language, T } from './text'

const tabs = {
  dashboard: LayoutDashboard,
  history: History,
  host: Server,
  settings: Settings,
}

export function connStatusKey(view: View | undefined, online: boolean): { key: string; tone: string } {
  if (!online) return { key: 'noConnection', tone: 'status-failed' }
  if (view?.paired === false) return { key: 'unpaired', tone: 'status-needs_verification' }
  const intake = view?.intake
  if (!intake) return { key: 'online', tone: 'status-completed' }
  switch (intake.state) {
    case 'ready':
      return { key: 'nodeReady', tone: 'status-completed' }
    case 'paused':
      return { key: 'nodePaused', tone: 'status-needs_verification' }
    case 'expired':
      return { key: 'nodeExpired', tone: 'status-failed' }
    case 'disabled':
      return { key: 'node_disabled', tone: 'status-failed' }
    case 'legacy':
      return { key: 'nodeLegacy', tone: 'status-completed' }
    default:
      return { key: 'nodeWaiting', tone: 'status-needs_verification' }
  }
}

interface Common {
  info?: Info
  t: T
  lang: Language
  language: (v: Language) => void
  theme: Theme
  toggleTheme: () => void
}
interface Frame extends Pick<Common, 'info' | 't'> {
  page: Page
  lang: string
  view?: View
  node?: string
  runningCount?: number
  intake?: Intake
  paired?: boolean
  online?: boolean
  go: (page: Page) => void
  onOpenConnection?: () => void
  signOut: () => void
  children: ReactNode
}

function Brand({ info, t }: Pick<Common, 'info' | 't'>) {
  const revision = info && buildRevision(info.version, info.build)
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
            {formatted.label}{revision && ' ' + revision}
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
  const {
    page,
    lang,
    view,
    info,
    go,
    onOpenConnection,
    node,
    runningCount = 0,
    intake,
    paired,
    online = true,
    signOut,
    t,
    children,
  } = props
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
  const conn = connStatusKey(view, online)
  const connDot =
    conn.tone === 'status-completed'
      ? 'is-ok'
      : conn.tone === 'status-failed'
        ? 'is-danger'
        : 'is-warn'
  const serverText = (view?.serverURL || info?.serverURL || view?.home || '').replace(/\/+$/, '')
  const intakeLabel =
    paired === false
      ? t('unpaired')
      : intake
        ? t(
            intake.mode === 'paused'
              ? 'intakePaused'
              : intake.mode === 'manual'
                ? 'intakeManual'
                : 'intakeAuto',
          )
        : ''
  const sourceKey =
    (view?.pairingSource || info?.pairingSource) === 'console'
      ? 'pairSourceConsole'
      : (view?.pairingSource || info?.pairingSource) === 'env'
        ? 'pairSourceEnv'
        : ''
  const lastReportTs = view?.intake?.lastReport || view?.lastNAS || 0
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
          <div className="sidebar-conn-wrap">
            <button
              type="button"
              className="sidebar-conn-card"
              onClick={onOpenConnection ?? (() => go('settings'))}
            >
              <div className="sidebar-conn-row">
                <span className={'nav-dot ' + connDot} aria-hidden="true" />
                <span className="sidebar-conn-title">{t(conn.key)}</span>
                <ChevronRight size={13} className="sidebar-conn-chevron" aria-hidden="true" />
              </div>
              {(node || intakeLabel) && (
                <span className="sidebar-conn-sub">
                  {[node, intakeLabel].filter(Boolean).join(' · ')}
                </span>
              )}
            </button>
            <div className="sidebar-conn-popover" role="region" aria-label={t('dashConn')}>
              <div className="sidebar-conn-pop-head">
                <span className="sidebar-conn-pop-title">
                  <Link2 size={14} aria-hidden="true" />
                  <strong>{t('dashConn')}</strong>
                </span>
                <span className={'status ' + conn.tone}>{t(conn.key)}</span>
              </div>
              <code className="sidebar-conn-pop-url">{serverText || '—'}</code>
              <dl className="sidebar-conn-pop-grid">
                <div>
                  <dt>{t('node')}</dt>
                  <dd>{node || '—'}</dd>
                </div>
                <div>
                  <dt>{t('pairingSource')}</dt>
                  <dd>{sourceKey ? t(sourceKey) : '—'}</dd>
                </div>
                <div>
                  <dt>{t('reportInterval')}</dt>
                  <dd>
                    {view?.intake?.interval
                      ? t('beatPeriod', { seconds: String(view.intake.interval) })
                      : '—'}
                  </dd>
                </div>
                <div>
                  <dt>{t('lastReport')}</dt>
                  <dd>{lastReportTs ? stamp(lastReportTs, lang) : '—'}</dd>
                </div>
              </dl>
              <div className="sidebar-conn-pop-actions">
                <button
                  type="button"
                  className="sidebar-conn-pop-foot"
                  onClick={onOpenConnection ?? (() => go('settings'))}
                >
                  <span>{t('connOpenSettings')}</span>
                  <ChevronRight size={13} aria-hidden="true" />
                </button>
                {view?.home?.startsWith('https://') && (
                  <a
                    className="sidebar-conn-pop-nas"
                    href={view.home}
                    rel="noreferrer"
                    target="_blank"
                  >
                    <ExternalLink size={12} aria-hidden="true" />
                    <span>{t('nas')}</span>
                  </a>
                )}
              </div>
            </div>
          </div>
          <button className="text-button" onClick={signOut} aria-label={t('logout')}>
            <LogOut size={17} />
            {t('logout')}
          </button>
        </div>
      </aside>
      <div className="workspace">
        <main className="main-content">{children}</main>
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
