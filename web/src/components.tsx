import { useEffect, useRef, type ReactNode } from 'react';
import { X, Folder, ChevronRight, Home, LoaderCircle, AlertCircle, Moon, Sun } from 'lucide-react';
import type { Language, Translate } from './i18n';
import type { Theme } from './theme';

export function LanguageSelect({ value, onChange, t }: { value: Language; onChange: (value: Language) => void; t: Translate }) {
  return <select aria-label={t('language')} className="language" value={value} onChange={event => onChange(event.target.value as Language)}>
    <option value="zh-CN">简体中文</option><option value="zh-HK">繁體中文（香港）</option><option value="en">English</option>
  </select>;
}

export function ThemeToggle({ theme, onToggle, t }: { theme: Theme; onToggle: () => void; t: Translate }) {
  const isDark = theme === 'dark';
  const label = t(isDark ? 'themeSwitchToLight' : 'themeSwitchToDark');
  return <button
    type="button"
    className="theme-toggle"
    aria-label={label}
    title={label}
    aria-pressed={isDark}
    onClick={onToggle}
  >
    {isDark ? <Sun size={15} aria-hidden="true" /> : <Moon size={15} aria-hidden="true" />}
    <span>{t(isDark ? 'themeDark' : 'themeLight')}</span>
  </button>;
}

export function Modal({ title, children, onClose, busy = false, t }: { title: string; children: ReactNode; onClose: () => void; busy?: boolean; t: Translate }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => { const dialog = ref.current!; dialog.showModal(); return () => dialog.close(); }, []);
  return <dialog ref={ref} aria-label={title} onCancel={event => { event.preventDefault(); if (!busy) onClose(); }}>
    <div className="modal-title"><h2>{title}</h2><button autoFocus className="icon-button" disabled={busy} aria-label={t('close')} onClick={onClose}><X size={19} /></button></div>
    {children}
  </dialog>;
}

export function Breadcrumb({ root, path, navigate, onHome, disabled, t }: {
  root: string;
  path: string;
  navigate: (path: string) => void;
  onHome?: () => void;
  disabled?: boolean;
  t: Translate;
}) {
  const segments = path === '.' ? [] : path.split('/');
  const rootLabel = root || t('root');
  return <nav className="breadcrumb" aria-label={t('localFolder')}>
    {onHome ? <button type="button" disabled={disabled} onClick={onHome}><Home size={17} /><span>{t('files')}</span></button> : null}
    <span className="crumb">
      {onHome ? <ChevronRight size={15} aria-hidden="true" /> : null}
      <button type="button" title={rootLabel} disabled={disabled} aria-current={path === '.' ? 'page' : undefined} onClick={() => navigate('.')}>
        {onHome ? null : <Home size={17} />}<span>{rootLabel}</span>
      </button>
    </span>
    {segments.map((segment, index) => <span className="crumb" key={index}>
      <ChevronRight size={15} aria-hidden="true" />
      <button type="button" disabled={disabled} aria-current={index === segments.length - 1 ? 'page' : undefined}
        onClick={() => navigate(segments.slice(0, index + 1).join('/'))}>{segment}</button>
    </span>)}
  </nav>;
}

export function Empty({ children, loading = false }: { children: ReactNode; loading?: boolean }) {
  return <div className="empty">{loading ? <LoaderCircle className="spin" size={28} /> : <Folder size={38} strokeWidth={1.4} />}<p>{children}</p></div>;
}

export function ErrorMessage({ code, t }: { code: string; t: Translate }) {
  return <div role="alert" className="error"><AlertCircle size={18} /><span>{t(code)}</span></div>;
}
