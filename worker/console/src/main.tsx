import { useCallback, useEffect, useState, type FormEvent } from 'react'
import { createRoot } from 'react-dom/client'
import {
  ArrowUpRight,
  ChevronRight,
  Globe2,
  Layers3,
  LoaderCircle,
  LogOut,
  Menu,
  Moon,
  PlayCircle,
  RefreshCw,
  Server,
  SlidersHorizontal,
  Sun,
  X,
} from 'lucide-react'
import { call, type Info, type Page, type View, type Library } from './model'
import { locales, languageOf, translator, type Language } from './text'
import { History, Running } from './tasks'
import { Profiles } from './profiles'
import { Node } from './node'
import './style.css'

const tabs = { tasks: PlayCircle, history: Layers3, profiles: SlidersHorizontal, node: Server }
const languages = ['简体中文', '繁體中文（香港）', 'English']
const prefix = 'nfm.media.'
const session = prefix + 'session'

function Console() {
  const [lang, language] = useState(() =>
    languageOf(localStorage.getItem(prefix + 'lang') || navigator.language),
  )
  const [dark, theme] = useState(
    () =>
      (localStorage.getItem(prefix + 'theme') ??
        (matchMedia('(prefers-color-scheme:dark)').matches ? 'dark' : 'light')) === 'dark',
  )
  const [token, setToken] = useState(() => sessionStorage.getItem(session) ?? '')
  const [info, setInfo] = useState<Info>()
  const [page, navigate] = useState<Page>('tasks')
  const [opened, toggle] = useState(false)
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
    document.documentElement.dataset.theme = dark ? 'dark' : 'light'
    document.title = token ? t(page) + ' · NFM Media' : 'NFM Media'
    localStorage.setItem(prefix + 'lang', lang)
    localStorage.setItem(prefix + 'theme', dark ? 'dark' : 'light')
  }, [dark, lang, page, token])
  const logout = useCallback(
    (expired: boolean) => {
      if (!expired) void call('session', token, 'DELETE').catch(() => {})
      sessionStorage.removeItem(session)
      show(undefined)
      setLibrary(undefined)
      navigate('tasks')
      toggle(false)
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
        const query = page === 'history' ? '?history=all' : page === 'node' ? '?node=1' : ''
        const [v, p] = await Promise.all([
          call<View>('overview' + query, token, 'GET', undefined, signal),
          page === 'profiles' ? call<Library>('profiles', token, 'GET', undefined, signal) : undefined,
        ])
        if (signal.aborted) return
        show(v)
        if (p) setLibrary(p)
        message('')
        delay =
          page === 'history'
            ? 30000
            : page === 'profiles'
              ? 60000
              : page === 'node'
                ? 5000
                : v.running.length
                  ? 2500
                  : 10000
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
    const key = String(new FormData(form).get('key') || '').trim()
    sending(true)
    message('')
    try {
      const res = await call<{ token: string }>('session', key, 'POST')
      sessionStorage.setItem(session, res.token)
      setToken(res.token)
    } catch (err) {
      const why = (err as Error).message
      message(['invalid_key', 'sessions_full'].includes(why) ? why : 'offline')
    } finally {
      form.reset()
      sending(false)
    }
  }
  function go(next: Page) {
    toggle(false)
    if (page === next) return
    navigate(next)
    show(undefined)
    message('')
    window.scrollTo(0, 0)
  }
  const brand = (
    <div className="brand">
      <img src="/icon.png" width="40" height="40" alt="" />
      <div>
        <strong>
          NFM <span>Media</span>
        </strong>
        {info && (
          <small>
            {info.version} · {t('build')} {info.build}
          </small>
        )}
      </div>
    </div>
  )
  const locale = (
    <label className="locale">
      <Globe2 />
      <select aria-label={t('language')} value={lang} onChange={(e) => language(e.target.value as Language)}>
        {locales.map((key, i) => (
          <option key={key} value={key}>
            {languages[i]}
          </option>
        ))}
      </select>
    </label>
  )
  const mode = (
    <button role="switch" aria-checked={dark} onClick={() => theme(!dark)} className="switch bare">
      {dark ? <Sun /> : <Moon />}
      {t('dark')}
      <i />
    </button>
  )
  const retry = (
    <button onClick={refresh} disabled={loading} className="refresh" aria-label={t('refresh')}>
      <RefreshCw className={loading ? 'spin' : ''} />
      <span>{t('refresh')}</span>
    </button>
  )
  if (!token)
    return (
      <main className="welcome">
        <div className="entry panel">
          {brand}
          {info && (
            <form onSubmit={login}>
              {info.ssh ? (
                <p className="subtle">{t('ssh')}</p>
              ) : (
                <label>
                  {t('admin')}
                  <input
                    name="key"
                    type="password"
                    autoComplete="current-password"
                    required
                    maxLength={256}
                    disabled={pending}
                  />
                </label>
              )}
              {notice && <p role="alert">{t(notice)}</p>}
              <button className="primary" disabled={pending}>
                {t('enter')}
                {pending ? <LoaderCircle className="spin" /> : <ChevronRight />}
              </button>
            </form>
          )}
          {!info &&
            (notice ? (
              <div className="spread">
                <p role="alert">{t(notice)}</p>
                {retry}
              </div>
            ) : (
              <LoaderCircle className="spin" />
            ))}
          <div className="preferences">
            {mode}
            {locale}
          </div>
        </div>
      </main>
    )
  return (
    <div className="app">
      <aside>
        <div className="mobile">
          {brand}
          <button
            aria-label={t('options')}
            className="bare square menu"
            aria-expanded={opened}
            aria-controls="options"
            onClick={() => toggle(!opened)}
          >
            {opened ? <X /> : <Menu />}
          </button>
        </div>
        <nav>
          {(Object.keys(tabs) as Page[]).map((key) => {
            const Icon = tabs[key]
            return (
              <button key={key} aria-current={page === key ? 'page' : undefined} onClick={() => go(key)}>
                <Icon />
                {t(key)}
              </button>
            )
          })}
        </nav>
        <div className={'preferences ' + (opened ? 'open' : '')} id="options">
          {mode}
          {locale}
          <button onClick={() => logout(false)} className="bare">
            <LogOut />
            {t('logout')}
          </button>
        </div>
      </aside>
      <main>
        <header className="pageTitle">
          <h1>{t(page)}</h1>
          {view && !notice && (
            <span className="online">
              <i />
              {t('online')}
            </span>
          )}
          <div className="actions">
            {retry}
            {view?.home.startsWith('https://') && (
              <a href={view.home} target="_blank" rel="noreferrer">
                {t('nas')}
                <ArrowUpRight />
              </a>
            )}
          </div>
        </header>
        {notice && <p role="alert">{t(notice)}</p>}
        {view?.warnings.map((code) => (
          <p role="alert" key={code}>
            {t(code)}
          </p>
        ))}
        {!view && !notice && (
          <div className="empty">
            <LoaderCircle className="spin" aria-label={t('loading')} />
          </div>
        )}
        {view && page === 'tasks' && (
          <>
            <Running view={view} t={t} />
            <History view={view} t={t} lang={lang} all={() => go('history')} />
          </>
        )}
        {view && page === 'history' && <History view={view} t={t} lang={lang} />}
        {view && page === 'node' && <Node view={view} t={t} lang={lang} />}
        {view && page === 'profiles' && lib && (
          <Profiles t={t} token={token} lib={lib} refresh={refresh} expire={() => logout(true)} />
        )}
      </main>
    </div>
  )
}
createRoot(document.getElementById('root')!).render(<Console />)
