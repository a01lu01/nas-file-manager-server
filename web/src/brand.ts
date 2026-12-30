import type { Translate } from './i18n';

export interface ParsedServerVersion {
  version: string;
  build?: string;
  revision?: string;
  raw: string;
}

/**
 * 解析 `<meta name="nfm-server-version">` 注入的版本字符串。
 * 支持 `0.2.0+build.1.abc123def456`、旧格式 `0.1.0-dev+abc123` 以及纯版本号 `0.2.0`。
 */
export function parseServerVersion(raw?: string): ParsedServerVersion | null {
  const trimmed = raw?.trim();
  if (!trimmed) return null;

  const plus = trimmed.indexOf('+');
  if (plus < 0) {
    return { version: trimmed, raw: trimmed };
  }

  const version = trimmed.slice(0, plus).trim();
  const meta = trimmed.slice(plus + 1).trim();
  if (!meta) {
    return { version, raw: trimmed };
  }

  const buildMatch = /^build\.([0-9A-Za-z-]+)(?:\.(.+))?$/.exec(meta);
  if (buildMatch) {
    return {
      version,
      build: buildMatch[1],
      revision: buildMatch[2] || undefined,
      raw: trimmed,
    };
  }

  return { version, revision: meta, raw: trimmed };
}

export function formatServerVersion(raw: string | undefined, t: Translate): { label: string; title: string } | null {
  const parsed = parseServerVersion(raw);
  if (!parsed) return null;
  if (parsed.build) {
    const label = t('brandVersionBuild', { version: parsed.version, build: parsed.build });
    const title = parsed.revision ? `${label} (${parsed.revision})` : label;
    return { label, title };
  }
  const label = `v${parsed.raw}`;
  return { label, title: parsed.raw };
}

/** The shell can outlive the container that supplied its initial meta tag. */
export function serverRelease(value: unknown): string | undefined {
  if (!value || typeof value !== 'object') return;
  const { status, version, build, revision } = value as Record<string, unknown>;
  if (status !== 'ok' || typeof version !== 'string' || !/^\d+\.\d+\.\d+(?:-[\w.-]+)?$/.test(version)) return;
  if ((typeof build !== 'string' && typeof build !== 'number') || !/^\d+$/.test(String(build))) return;
  const short = typeof revision === 'string' ? revision.replace(/^snapshot-/, '').slice(0, 12) : '';
  return `${version}+build.${build}${/^[\w-]+$/.test(short) ? '.' + short : ''}`;
}

export function observeServerVersion(update: (version: string) => void) {
  let pending: AbortController | undefined;
  async function refresh() {
    if (document.visibilityState === 'hidden' || pending) return;
    const request = new AbortController();
    pending = request;
    const timer = setTimeout(() => request.abort(), 8000);
    try {
      const response = await fetch('./healthz', {
        cache: 'no-store', credentials: 'omit', redirect: 'error', signal: request.signal,
      });
      const version = response.ok && serverRelease(await response.json());
      if (version && !request.signal.aborted) update(version);
    } catch {
      // Keep the last verified value during a restart or offline period.
    } finally {
      clearTimeout(timer);
      pending = undefined;
    }
  }
  function restored(event: PageTransitionEvent) {
    if (event.persisted) void refresh();
  }
  document.addEventListener('visibilitychange', refresh);
  window.addEventListener('pageshow', restored);
  window.addEventListener('online', refresh);
  void refresh();
  return () => {
    document.removeEventListener('visibilitychange', refresh);
    window.removeEventListener('pageshow', restored);
    window.removeEventListener('online', refresh);
    pending?.abort();
  };
}
