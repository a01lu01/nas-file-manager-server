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
