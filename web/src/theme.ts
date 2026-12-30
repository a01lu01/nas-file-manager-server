export type Theme = 'light' | 'dark';

export const THEME_STORAGE_KEY = 'nfm-server-theme';

export function initialTheme(): Theme {
  try {
    const saved = localStorage.getItem(THEME_STORAGE_KEY);
    if (saved === 'light' || saved === 'dark') return saved;
  } catch {
    // 禁用本地存储时忽略并回退到系统偏好
  }
  if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
    if (window.matchMedia('(prefers-color-scheme: dark)').matches) return 'dark';
  }
  return 'light';
}

export function applyTheme(theme: Theme) {
  if (typeof document === 'undefined') return;
  document.documentElement.dataset.theme = theme;
  document.documentElement.style.colorScheme = theme;
  const meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"]');
  if (meta) {
    meta.content = theme === 'dark' ? '#11141e' : '#f6f7fb';
  }
  try {
    localStorage.setItem(THEME_STORAGE_KEY, theme);
  } catch {
    // 存储受限时保留内存主题态即可
  }
}
