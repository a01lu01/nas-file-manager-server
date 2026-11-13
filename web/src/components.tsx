import { useEffect, useRef, type ReactNode } from 'react';
import { X, Folder, ChevronRight, Home, LoaderCircle, AlertCircle } from 'lucide-react';
import type { Language, Translate } from './i18n';

export function LanguageSelect({ value, onChange, t }: { value: Language; onChange: (value: Language) => void; t: Translate }) {
  return <select aria-label={t('language')} className="language" value={value} onChange={event => onChange(event.target.value as Language)}>
    <option value="zh-CN">简体中文</option><option value="zh-HK">繁體中文（香港）</option><option value="en">English</option>
  </select>;
}

export function Modal({ title, children, onClose, busy = false, t }: { title: string; children: ReactNode; onClose: () => void; busy?: boolean; t: Translate }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => { const dialog = ref.current!; dialog.showModal(); return () => dialog.close(); }, []);
  return <dialog ref={ref} aria-label={title} onCancel={event => { event.preventDefault(); if (!busy) onClose(); }}>
    <div className="modal-title"><h2>{title}</h2><button autoFocus className="icon-button" disabled={busy} aria-label={t('close')} onClick={onClose}><X size={19} /></button></div>
    {children}
  </dialog>;
}

export function Breadcrumb({ root, path, navigate, t }: { root: string; path: string; navigate: (path: string) => void; t: Translate }) {
  const segments = path === '.' ? [] : path.split('/');
  return <nav className="breadcrumb" aria-label={t('localFolder')}><button title={root || t('root')} onClick={() => navigate('.')}><Home size={17} /><span>{root || t('root')}</span></button>
    {segments.map((segment, index) => <span className="crumb" key={index}><ChevronRight size={15} /><button aria-current={index === segments.length - 1 ? 'page' : undefined} onClick={() => navigate(segments.slice(0, index + 1).join('/'))}>{segment}</button></span>)}
  </nav>;
}

export function Empty({ children, loading = false }: { children: ReactNode; loading?: boolean }) {
  return <div className="empty">{loading ? <LoaderCircle className="spin" size={28} /> : <Folder size={38} strokeWidth={1.4} />}<p>{children}</p></div>;
}

export function ErrorMessage({ code, t }: { code: string; t: Translate }) {
  return <div role="alert" className="error"><AlertCircle size={18} /><span>{t(code)}</span></div>;
}
