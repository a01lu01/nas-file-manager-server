import { lazy, Suspense, useEffect, useState, type FormEvent } from 'react';
import { ChevronRight, Files, HardDrive, ListTodo, LogOut, LockKeyhole, LoaderCircle, Activity, Share2, Settings as SettingsIcon, KeyRound } from 'lucide-react';
import { initialLanguage, translator, type Language } from './i18n';
import { post, reason, request, type FileLocations } from './api';
import { Empty, ErrorMessage, LanguageSelect } from './components';
import { FileBrowser } from './FileBrowser';
import { Tasks } from './Tasks';
import { MediaTasks } from './MediaTasks';
import { Shares } from './Shares';
import { Monitoring } from './Monitoring';
import { Settings } from './Settings';
const ApiCenter = lazy(() => import('./ApiCenter').then(module => ({ default: module.ApiCenter })));

type Session = { username: string; settings?: boolean };

function Brand() {
  const version = document.querySelector<HTMLMetaElement>('meta[name="nfm-server-version"]')?.content;
  return <div className="brand">
    <div className="brand-symbol"><HardDrive size={23} aria-hidden="true" /></div>
    <div className="brand-caption">
      <span>NFM <strong>Server</strong></span>
      {version ? <small className="brand-version">v{version}</small> : null}
    </div>
  </div>;
}

export function App() {
  const [language, setLanguage] = useState<Language>(initialLanguage);
  const t = translator(language);
  const [session, setSession] = useState<Session>();
  const [checking, setChecking] = useState(true);
  const [locations, setLocations] = useState<FileLocations>();
  const roots = locations?.roots;
  const [page, setPage] = useState<'files' | 'shares' | 'tasks' | 'monitoring' | 'settings' | 'apiCenter'>('files');
  const [error, setError] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [reload, setReload] = useState(0);
  useEffect(() => {
    document.documentElement.lang = language;
    try { localStorage.setItem('nfm-server-language', language); } catch { /* Optional preference storage. */ }
  }, [language]);
  useEffect(() => {
    const controller = new AbortController();
    request<Session>('session', { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) setSession(value); })
      .catch(error => { if (!controller.signal.aborted && reason(error) !== 'unauthorized') setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setChecking(false); });
    return () => controller.abort();
  }, []);
  useEffect(() => {
    const expired = () => { setSession(undefined); setLocations(undefined); setPassword(''); setError('unauthorized'); };
    window.addEventListener('nfm:session-expired', expired);
    return () => window.removeEventListener('nfm:session-expired', expired);
  }, []);
  useEffect(() => {
    if (!session) return;
    const controller = new AbortController();
    request<FileLocations>('roots', { signal: controller.signal }).then(value => {
      if (!controller.signal.aborted) { setLocations(value); setError(''); }
    }).catch(error => { if (!controller.signal.aborted) setError(reason(error)); });
    return () => controller.abort();
  }, [session, reload]);
  async function signIn(event: FormEvent) {
    event.preventDefault(); if (busy) return;
    setBusy(true); setError('');
    const credential = password; setPassword('');
    try { const value = await post<Session>('session', { username, password: credential }); setSession(value); setPage('files'); }
    catch (error) { setError(reason(error)); }
    finally { setBusy(false); }
  }
  async function signOut() {
    setBusy(true);
    try { await post('session/logout', {}); setSession(undefined); setLocations(undefined); setError(''); }
    catch (error) { setError(reason(error)); }
    finally { setBusy(false); }
  }
  if (checking) return <main className="startup"><Empty loading>{t('loading')}</Empty></main>;
  if (!session) return <main className="login-page"><div className="login-language"><LanguageSelect t={t} value={language} onChange={setLanguage} /></div><section className="login-panel"><Brand /><h1>{t('signIn')}</h1><p>{t('loginHint')}</p><form onSubmit={signIn}><label className="field">{t('username')}<input autoComplete="username" required maxLength={256} value={username} onChange={event => setUsername(event.target.value)} /></label><label className="field">{t('password')}<input type="password" autoComplete="current-password" required maxLength={1024} value={password} onChange={event => setPassword(event.target.value)} /></label>{error ? <ErrorMessage code={error} t={t} /> : null}<button className="primary sign-in" disabled={busy}>{busy ? <LoaderCircle className="spin" size={18} /> : <LockKeyhole size={17} />}{t(busy ? 'loginBusy' : 'signIn')}<ChevronRight size={17} /></button></form></section></main>;
  return <div className="app-shell"><aside className="sidebar"><Brand /><nav className="main-nav">
    <button className={page === 'files' ? 'active' : ''} onClick={() => setPage('files')}><Files size={19} />{t('files')}</button>
    <button className={page === 'shares' ? 'active' : ''} aria-current={page === 'shares' ? 'page' : undefined} onClick={() => setPage('shares')}><Share2 size={19} />{t('shares')}</button>
    <button className={page === 'tasks' ? 'active' : ''} onClick={() => setPage('tasks')}><ListTodo size={19} />{t('tasks')}</button>
    {roots?.some(item => item.monitoring && item.permissions.includes('read')) ? <button className={page === 'monitoring' ? 'active' : ''} onClick={() => setPage('monitoring')}><Activity size={19} />{t('monitoring')}</button> : null}
    {session.settings ? <button className={page === 'settings' ? 'active' : ''} aria-current={page === 'settings' ? 'page' : undefined} onClick={() => setPage('settings')}><SettingsIcon size={19} />{t('settings')}</button> : null}
    {session.settings ? <button className={page === 'apiCenter' ? 'active' : ''} aria-current={page === 'apiCenter' ? 'page' : undefined} onClick={() => setPage('apiCenter')}><KeyRound size={19} />{t('apiCenter')}</button> : null}
  </nav><div className="sidebar-footer"><LanguageSelect t={t} value={language} onChange={setLanguage} /><span>{session.username}</span><button className="text-button" disabled={busy} onClick={signOut}><LogOut size={17} />{t('signOut')}</button></div></aside><div className="workspace"><main className="main-content"><header className="page-heading"><h1>{t(page)}</h1></header>{error ? <><ErrorMessage code={error} t={t} /><button className="text-button" onClick={() => setReload(value => value + 1)}>{t('retry')}</button></> : null}
    <div hidden={page !== 'files'}>
      {roots ? <FileBrowser key={session.username} roots={roots} volumes={locations?.volumes} t={t} language={language} /> : error ? null : <Empty loading>{t('loading')}</Empty>}
    </div>
    {page === 'shares' ? <Shares roots={roots ?? []} t={t} language={language} /> : null}
    {page === 'tasks' ? <><Tasks t={t} language={language} /><MediaTasks roots={roots ?? []} t={t} /></> : null}
    {page === 'monitoring' ? <Monitoring roots={roots ?? []} t={t} language={language} /> : null}
    {page === 'settings' && session.settings ? <Settings t={t} /> : null}
    {page === 'apiCenter' && session.settings ? <Suspense fallback={<Empty loading>{t('loading')}</Empty>}><ApiCenter language={language} /></Suspense> : null}
  </main></div></div>;
}
