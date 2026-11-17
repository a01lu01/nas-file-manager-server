import { useEffect, useState, type FormEvent } from 'react';
import { ChevronRight, Files, HardDrive, ListTodo, LogOut, LockKeyhole, LoaderCircle, Activity, Link2 } from 'lucide-react';
import { initialLanguage, translator, type Language } from './i18n';
import { post, reason, request, type Root } from './api';
import { Empty, ErrorMessage, LanguageSelect } from './components';
import { FileBrowser } from './FileBrowser';
import { Tasks } from './Tasks';
import { Monitoring } from './Monitoring';
import { VideoMappings } from './VideoMappings';

export function App() {
  const [language, setLanguage] = useState<Language>(initialLanguage);
  const t = translator(language);
  const [session, setSession] = useState<{ username: string }>();
  const [checking, setChecking] = useState(true);
  const [roots, setRoots] = useState<Root[]>([]);
  const [page, setPage] = useState<'files' | 'tasks' | 'monitoring' | 'videos'>('files');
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
    request<{ username: string }>('session', { signal: controller.signal })
      .then(value => { if (!controller.signal.aborted) setSession(value); })
      .catch(error => { if (!controller.signal.aborted && reason(error) !== 'unauthorized') setError(reason(error)); })
      .finally(() => { if (!controller.signal.aborted) setChecking(false); });
    return () => controller.abort();
  }, []);
  useEffect(() => {
    const expired = () => { setSession(undefined); setRoots([]); setPassword(''); setError('unauthorized'); };
    window.addEventListener('nfm:session-expired', expired);
    return () => window.removeEventListener('nfm:session-expired', expired);
  }, []);
  useEffect(() => {
    if (!session) return;
    const controller = new AbortController();
    request<{ roots: Root[] }>('roots', { signal: controller.signal }).then(value => {
      if (!controller.signal.aborted) { setRoots(value.roots); setError(''); }
    }).catch(error => { if (!controller.signal.aborted) setError(reason(error)); });
    return () => controller.abort();
  }, [session, reload]);
  async function signIn(event: FormEvent) {
    event.preventDefault(); if (busy) return;
    setBusy(true); setError('');
    const credential = password; setPassword('');
    try { const value = await post<{ username: string }>('session', { username, password: credential }); setSession(value); setPage('files'); }
    catch (error) { setError(reason(error)); }
    finally { setBusy(false); }
  }
  async function signOut() {
    setBusy(true);
    try { await post('session/logout', {}); setSession(undefined); setRoots([]); setError(''); }
    catch (error) { setError(reason(error)); }
    finally { setBusy(false); }
  }
  if (checking) return <main className="startup"><Empty loading>{t('loading')}</Empty></main>;
  if (!session) return <main className="login-page"><div className="login-language"><LanguageSelect t={t} value={language} onChange={setLanguage} /></div><section className="login-panel"><div className="brand"><div className="brand-symbol"><HardDrive size={24} /></div><span>NFM <strong>Server</strong></span></div><h1>{t('signIn')}</h1><p>{t('loginHint')}</p><form onSubmit={signIn}><label className="field">{t('username')}<input autoComplete="username" required maxLength={256} value={username} onChange={event => setUsername(event.target.value)} /></label><label className="field">{t('password')}<input type="password" autoComplete="current-password" required maxLength={1024} value={password} onChange={event => setPassword(event.target.value)} /></label>{error ? <ErrorMessage code={error} t={t} /> : null}<button className="primary sign-in" disabled={busy}>{busy ? <LoaderCircle className="spin" size={18} /> : <LockKeyhole size={17} />}{t(busy ? 'loginBusy' : 'signIn')}<ChevronRight size={17} /></button></form></section></main>;
  return <div className="app-shell"><aside className="sidebar"><div className="brand"><div className="brand-symbol"><HardDrive size={23} /></div><span>NFM <strong>Server</strong></span></div><nav className="main-nav"><button className={page === 'files' ? 'active' : ''} onClick={() => setPage('files')}><Files size={19} />{t('files')}</button><button className={page === 'tasks' ? 'active' : ''} onClick={() => setPage('tasks')}><ListTodo size={19} />{t('tasks')}</button><button className={page === 'monitoring' ? 'active' : ''} onClick={() => setPage('monitoring')}><Activity size={19} />{t('monitoring')}</button><button className={page === 'videos' ? 'active' : ''} onClick={() => setPage('videos')}><Link2 size={19} />{t('videos')}</button></nav><div className="sidebar-footer"><LanguageSelect t={t} value={language} onChange={setLanguage} /><span>{session.username}</span><button className="text-button" disabled={busy} onClick={signOut}><LogOut size={17} />{t('signOut')}</button></div></aside><div className="workspace"><main className="main-content"><header className="page-heading"><h1>{t(page)}</h1></header>{error ? <><ErrorMessage code={error} t={t} /><button className="text-button" onClick={() => setReload(value => value + 1)}>{t('retry')}</button></> : null}
    <div hidden={page !== 'files'}>{roots.length ? <FileBrowser key={session.username} roots={roots} t={t} language={language} /> : <Empty>{t('noRoots')}</Empty>}</div>
    {page === 'tasks' ? <Tasks t={t} language={language} /> : null}
    {page === 'monitoring' ? <Monitoring roots={roots} t={t} language={language} /> : null}
    {page === 'videos' ? <VideoMappings roots={roots} t={t} language={language} /> : null}
  </main></div></div>;
}
