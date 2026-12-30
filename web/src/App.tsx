import { lazy, Suspense, useEffect, useState, type FormEvent } from 'react';
import { Cpu, ChevronRight, Files, HardDrive, ListTodo, LogOut, LockKeyhole, LoaderCircle, Activity, Share2, Settings as SettingsIcon, KeyRound } from 'lucide-react';
import { initialLanguage, translator, type Language, type Translate } from './i18n';
import { post, reason, request, type FileLocations } from './api';
import { formatServerVersion, observeServerVersion } from './brand';
import { applyTheme, initialTheme, type Theme } from './theme';
import { activeVolumes, initialSelectedVolume } from './volume-paths';
import { countVolumeFolders } from './files/file-model';
import { Empty, ErrorMessage, LanguageSelect, ThemeToggle } from './components';
import { FileBrowser } from './FileBrowser';
import { Tasks } from './Tasks';
import type { MediaReviewTarget } from './MediaTasks';
import { Shares } from './Shares';
import { Monitoring } from './Monitoring';
import brandIcon from './assets/nfm-server-icon.png';
const Settings = lazy(() => import('./Settings').then(module => ({ default: module.Settings })));
const MediaCenter = lazy(() => import('./MediaCenter'));
const ApiCenter = lazy(() => import('./ApiCenter').then(module => ({ default: module.ApiCenter })));

type Session = { username: string; settings?: boolean };

function Brand({ t }: { t: Translate }) {
  const [rawVersion, setRawVersion] = useState(() =>
    document.querySelector<HTMLMetaElement>('meta[name="nfm-server-version"]')?.content,
  );
  useEffect(() => observeServerVersion(setRawVersion), []);
  const formatted = formatServerVersion(rawVersion, t);
  return <div className="brand">
    <img className="brand-symbol" src={brandIcon} alt="" aria-hidden="true" width={38} height={38} />
    <div className="brand-caption">
      <span>NFM <strong>Server</strong></span>
      {formatted ? <small className="brand-version" title={formatted.title}>{formatted.label}</small> : null}
    </div>
  </div>;
}

export function App() {
  const [language, setLanguage] = useState<Language>(initialLanguage);
  const [theme, setTheme] = useState<Theme>(initialTheme);
  const t = translator(language);
  const [session, setSession] = useState<Session>();
  const [checking, setChecking] = useState(true);
  const [locations, setLocations] = useState<FileLocations>();
  const roots = locations?.roots;
  const [page, setPage] = useState<'files' | 'shares' | 'tasks' | 'monitoring' | 'settings' | 'mediaCenter' | 'apiCenter'>('files');
  const [mediaID, setMediaID] = useState('');
  const [mediaRules, setMediaRules] = useState(false);
  const [mediaHistory, setMediaHistory] = useState(false);
  const [reviewTarget, setReviewTarget] = useState<MediaReviewTarget>();
  function openMedia(id = '', history = false) {
    setReviewTarget(undefined);
    setMediaID(id);
    setMediaHistory(history);
    setPage('mediaCenter');
  }
  function openReview(root: string, id: string) {
    setReviewTarget({ root, id });
    setPage('tasks');
  }
  const [error, setError] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [reload, setReload] = useState(0);
  const [selectedVolumeID, setSelectedVolumeID] = useState('');
  const [volumeSwitchTick, setVolumeSwitchTick] = useState(0);
  useEffect(() => {
    document.documentElement.lang = language;
    try { localStorage.setItem('nfm-server-language', language); } catch { /* Optional preference storage. */ }
  }, [language]);
  useEffect(() => {
    applyTheme(theme);
  }, [theme]);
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
      if (!controller.signal.aborted) {
        setLocations(value);
        setError('');
        const availableVolumes = activeVolumes(value.volumes);
        setSelectedVolumeID(current => {
          if (current && availableVolumes.some(item => item.id === current)) return current;
          return initialSelectedVolume(value.volumes)?.id ?? '';
        });
      }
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
  const toggleTheme = () => setTheme(current => current === 'dark' ? 'light' : 'dark');
  const availableVolumes = activeVolumes(locations?.volumes);
  const activeVolID = availableVolumes.some(item => item.id === selectedVolumeID)
    ? selectedVolumeID
    : (initialSelectedVolume(locations?.volumes)?.id ?? '');

  if (checking) return <main className="startup"><Empty loading>{t('loading')}</Empty></main>;
  if (!session) return <main className="login-page"><div className="login-language"><LanguageSelect t={t} value={language} onChange={setLanguage} /><ThemeToggle theme={theme} onToggle={toggleTheme} t={t} /></div><section className="login-panel"><Brand t={t} /><h1>{t('signIn')}</h1><p>{t('loginHint')}</p><form onSubmit={signIn}><label className="field">{t('username')}<input autoComplete="username" required maxLength={256} value={username} onChange={event => setUsername(event.target.value)} /></label><label className="field">{t('password')}<input type="password" autoComplete="current-password" required maxLength={1024} value={password} onChange={event => setPassword(event.target.value)} /></label>{error ? <ErrorMessage code={error} t={t} /> : null}<button className="primary sign-in" disabled={busy}>{busy ? <LoaderCircle className="spin" size={18} /> : <LockKeyhole size={17} />}{t(busy ? 'loginBusy' : 'signIn')}<ChevronRight size={17} /></button></form></section></main>;
  return <div className="app-shell"><aside className="sidebar"><Brand t={t} /><nav className="main-nav">
    {availableVolumes.length > 1 ? <div className="main-nav-group">
      <button className={page === 'files' ? 'active' : ''} onClick={() => setPage('files')}><Files size={19} />{t('files')}</button>
      <div className="main-nav-sub" role="group" aria-label={t('filesVolumesNav')}>
        {availableVolumes.map(volume => <button
          key={volume.id}
          type="button"
          className={page === 'files' && activeVolID === volume.id ? 'active' : ''}
          aria-current={page === 'files' && activeVolID === volume.id ? 'true' : undefined}
          onClick={() => {
            setPage('files');
            setSelectedVolumeID(volume.id);
            setVolumeSwitchTick(tick => tick + 1);
          }}
        >
          <HardDrive size={14} />
          <span>{volume.label || volume.id}</span>
          <span className="main-nav-sub-count">{countVolumeFolders(volume)}</span>
        </button>)}
      </div>
    </div> : <button className={page === 'files' ? 'active' : ''} onClick={() => setPage('files')}><Files size={19} />{t('files')}</button>}
    <button className={page === 'shares' ? 'active' : ''} aria-current={page === 'shares' ? 'page' : undefined} onClick={() => setPage('shares')}><Share2 size={19} />{t('shares')}</button>
    <button className={page === 'tasks' ? 'active' : ''} onClick={() => { setReviewTarget(undefined); setPage('tasks'); }}><ListTodo size={19} />{t('tasks')}</button>
    {roots?.some(item => item.monitoring && item.permissions.includes('read')) ? <button className={page === 'monitoring' ? 'active' : ''} onClick={() => setPage('monitoring')}><Activity size={19} />{t('monitoring')}</button> : null}
    {session.settings && <button className={page==='mediaCenter'?'active':''} aria-current={page==='mediaCenter'?'page':undefined} onClick={()=>openMedia()}><Cpu size={19}/>{t('mediaCenter')}</button>}
    {session.settings ? <button className={page === 'settings' ? 'active' : ''} aria-current={page === 'settings' ? 'page' : undefined} onClick={() => {setMediaRules(false);setPage("settings")}}><SettingsIcon size={19} />{t('settings')}</button> : null}
    {session.settings ? <button className={page === 'apiCenter' ? 'active' : ''} aria-current={page === 'apiCenter' ? 'page' : undefined} onClick={() => setPage('apiCenter')}><KeyRound size={19} />{t('apiCenter')}</button> : null}
  </nav><div className="sidebar-footer"><div className="sidebar-controls"><LanguageSelect t={t} value={language} onChange={setLanguage} /><ThemeToggle theme={theme} onToggle={toggleTheme} t={t} /></div><span>{session.username}</span><button className="text-button" disabled={busy} onClick={signOut}><LogOut size={17} />{t('signOut')}</button></div></aside><div className="workspace"><main className="main-content"><header className="page-heading"><h1>{t(page)}</h1></header>{error ? <><ErrorMessage code={error} t={t} /><button className="text-button" onClick={() => setReload(value => value + 1)}>{t('retry')}</button></> : null}
    <div hidden={page !== 'files'}>
      {roots ? <FileBrowser
        key={session.username}
        roots={roots}
        volumes={locations?.volumes}
        selectedVolumeID={activeVolID}
        volumeSwitchTick={volumeSwitchTick}
        onVolumeChange={setSelectedVolumeID}
        t={t}
        language={language}
      /> : error ? null : <Empty loading>{t('loading')}</Empty>}
    </div>
    {page === 'shares' ? <Shares roots={roots ?? []} t={t} language={language} /> : null}
    {page === 'tasks' ? <Tasks openMedia={session.settings ? openMedia : undefined}
      reviewTarget={reviewTarget} onCloseReview={() => setReviewTarget(undefined)}
      returnToHistory={session.settings ? () => openMedia('', true) : undefined}
      roots={roots ?? []} t={t} language={language} /> : null}
    {page === 'monitoring' ? <Monitoring roots={roots ?? []} t={t} language={language} /> : null}
    {page === 'settings' && session.settings ? <Suspense fallback={<Empty loading>{t('loading')}</Empty>}><Settings t={t} mediaRules={mediaRules} /></Suspense> : null}
    {page === 'mediaCenter' && session.settings && <Suspense fallback={<Empty loading>{t('loading')}</Empty>}><MediaCenter t={t} roots={roots??[]} initialID={mediaID} initialHistory={mediaHistory}
      openReview={openReview} rules={()=>{setMediaRules(true);setPage('settings')}}/></Suspense>}
    {page === 'apiCenter' && session.settings ? <Suspense fallback={<Empty loading>{t('loading')}</Empty>}><ApiCenter language={language} /></Suspense> : null}
  </main></div></div>;
}
