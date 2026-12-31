import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { createRoot } from 'react-dom/client'
import { Empty, ErrorMessage } from '../../../web/src/components'
import { applyTheme, initialTheme, type Theme } from '../../../web/src/theme'
import { Login, Shell, Refresh } from './shell'
import { call, createSession, type Info, type Page, type View, type Library } from './model'
import { languageOf, translator } from './text'
import { Dashboard } from './dashboard'
import { RecordWriter } from './tasks'
import { TaskPage } from './tasks'
import { Node } from './node'
import { SettingsPage } from './settings'
import type { Section } from './policy-model'
// Keep Server's cascade order for the shared shell and controls.
import '../../../web/src/tasks/tasks.css'
import '../../../web/src/settings.css'
import '../../../web/src/styles.css'
import '../../../web/src/theme.css'
import './node.css'

const prefix = 'nfm.media.'
const session = prefix + 'session'

function Console() {
  const [lang, language] = useState(() => {
    try {
      return languageOf(localStorage.getItem(prefix + 'lang') || navigator.language)
    } catch {
      return languageOf(navigator.language)
    }
  })
  const [theme, setTheme] = useState<Theme>(() => {
    try {
      const saved = localStorage.getItem(prefix + 'theme')
      if (saved === 'dark' || saved === 'light') return saved
    } catch {
      /* Optional preference */
    }
    return initialTheme()
  })
  const [token, setToken] = useState(() => sessionStorage.getItem(session) ?? '')
  const [info, setInfo] = useState<Info>()
  const [page, navigate] = useState<Page>('dashboard')
  const [section, setSection] = useState<Section>('connection')
  const [node, setNode] = useState('')
  const [view, show] = useState<View>()
  const [lib, setLibrary] = useState<Library>()
  const [notice, message] = useState('')
  const [pending, sending] = useState(false)
  const [loading, reading] = useState(false)
  const [stamp, update] = useState(0)
  const refresh = () => update((n) => n + 1)
  const t = translator(lang)
  useEffect(() => {
    document.documentElement.lang = lang
    applyTheme(theme)
    document.title = token ? t(page) + ' · NFM Media' : 'NFM Media'
    try {
      localStorage.setItem(prefix + 'lang', lang)
      localStorage.setItem(prefix + 'theme', theme)
    } catch {
      /* Keep the active theme if preferences cannot be stored. */
    }
  }, [theme, lang, page, token])
  const logout = useCallback(
    (expired: boolean) => {
      if (!expired) void call('session', token, 'DELETE').catch(() => {})
      sessionStorage.removeItem(session)
      show(undefined)
      setNode('')
      setLibrary(undefined)
      navigate('dashboard')
      setToken('')
      message(expired ? 'session_expired' : '')
    },
    [token],
  )
  useEffect(() => {
    let timer: number | undefined, active: AbortController | undefined
    async function fetchPage() {
      if (document.hidden || active) return
      const current = (active = new AbortController())
      const signal = current.signal
      let delay = 12000
      reading(true)
      try {
        if (!info) {
          const result = await call<Info>('info', '', 'GET', undefined, signal)
          if (signal.aborted) return
          setInfo(result)
        }
        if (!token) {
          if (!signal.aborted) message((n) => (n === 'offline' ? '' : n))
          return
        }
        const query =
          page === 'history'
            ? '?history=all'
            : page === 'host' || page === 'dashboard'
              ? '?node=1'
              : page === 'settings'
                ? '?settings=1'
                : ''
        const needProfiles = page === 'host' || page === 'settings'
        const [v, p] = await Promise.all([
          call<View>('overview' + query, token, 'GET', undefined, signal),
          needProfiles ? call<Library>('profiles', token, 'GET', undefined, signal) : undefined,
        ])
        if (signal.aborted) return
        show(v)
        setNode(v.node)
        if (p) setLibrary(p)
        message('')
        delay =
          page === 'history'
            ? 30000
            : page === 'settings'
              ? 15000
              : page === 'host'
                ? 5000
                : v.running.length
                  ? 2500
                  : 5000
      } catch (e) {
        if (signal.aborted) return
        if ((e as Error).message === 'session_expired') logout(true)
        else message('offline')
      } finally {
        if (!signal.aborted) {
          reading(false)
          active = undefined
          if (token) timer = window.setTimeout(fetchPage, delay)
        }
      }
    }
    function stop() {
      window.clearTimeout(timer)
      active?.abort()
      active = undefined
    }
    function visibility() {
      stop()
      if (!document.hidden) void fetchPage()
    }
    void fetchPage()
    document.addEventListener('visibilitychange', visibility)
    return () => {
      stop()
      document.removeEventListener('visibilitychange', visibility)
    }
  }, [token, page, stamp, logout, info])
  async function login(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (pending || !info) return
    const form = e.currentTarget
    const fields = new FormData(form)
    sending(true)
    message('')
    try {
      const res = await createSession(info, fields)
      sessionStorage.setItem(session, res.token)
      setToken(res.token)
    } catch (err) {
      const why = (err as Error).message
      const loginErrors = [
        'invalid_key',
        'invalid_credentials',
        'login_busy',
        'login_unavailable',
        'sessions_full',
      ]
      message(loginErrors.includes(why) ? why : 'offline')
    } finally {
      const secret = form.elements.namedItem(info.linux ? 'password' : 'key')
      if (secret instanceof HTMLInputElement) secret.value = ''
      sending(false)
    }
  }
  function go(next: Page, section: Section = 'connection') {
    if (next === 'settings') setSection(section)
    if (page === next) {
      if (next === 'settings') window.scrollTo(0, 0)
      return
    }
    navigate(next)
    message('')
    window.scrollTo(0, 0)
  }
  const common = {
    info,
    lang,
    t,
    theme,
    language,
    toggleTheme: () => setTheme((current) => (current === 'dark' ? 'light' : 'dark')),
  }
  const controls = { loading, refresh, t }
  if (!info && !notice)
    return (
      <main className="startup">
        <Empty loading>{t('loading')}</Empty>
      </main>
    )
  if (!token)
    return <Login {...common} onSubmit={login} pending={pending} notice={notice} refresh={refresh} />
  return (
    <RecordWriter.Provider value={async edit => {
      try { await call('history', token, 'POST', edit) } finally { refresh() }
    }}>
    <Shell
      info={info}
      t={t}
      lang={lang}
      view={view}
      node={node}
      page={page}
      go={go}
      onOpenConnection={() => go('settings', 'connection')}
      signOut={() => logout(false)}
      runningCount={view?.running.length ?? 0}
      intake={view?.intake}
      paired={view?.paired ?? info?.paired}
      online={!notice}
    >
      {notice && (
        <div className="settings-error-bar">
          <ErrorMessage code={notice} t={t} />
          {!view && <Refresh {...controls} />}
        </div>
      )}
      {view?.warnings.map((code) => (
        <ErrorMessage key={code} t={t} code={code} />
      ))}
      {!view && !notice && <Empty loading>{t('loading')}</Empty>}
      {view && page === 'dashboard' && (
        <Dashboard
          {...controls}
          view={view}
          lang={lang}
          online={!notice}
          token={token}
          expire={() => logout(true)}
          openHistory={() => go('history')}
          openHost={() => go('host')}
          openSettings={() => go('settings')}
        />
      )}
      {view && page === 'history' && (
        <TaskPage
          {...controls}
          view={view}
          lang={lang}
          online={!notice}
          token={token}
          expire={() => logout(true)}
          openNode={() => go('settings')}
        />
      )}
      {view && page === 'host' && (
        <Node
          {...controls}
          configure={(target) => go('settings', target)}
          view={view}
          lib={lib}
          lang={lang}
          online={!notice}
        />
      )}
      {view && page === 'settings' && (
        <SettingsPage
          section={section}
          selectSection={setSection}
          {...controls}
          view={view}
          lib={lib}
          lang={lang}
          language={language}
          theme={theme}
          setTheme={setTheme}
          online={!notice}
          token={token}
          expire={() => logout(true)}
        />
      )}
    </Shell>
    </RecordWriter.Provider>
  )
}
createRoot(document.getElementById('root')!).render(<Console />)
