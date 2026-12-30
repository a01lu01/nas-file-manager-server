export const MAX_SAFE_BYTES = Number.MAX_SAFE_INTEGER;
export const KiB = 1024;
export const MiB = 1024 ** 2;
export const GiB = 1024 ** 3;
export const TiB = 1024 ** 4;
export const KB = 1000;
export const MB = 1000 ** 2;
export const GB = 1000 ** 3;
export const TB = 1000 ** 4;
export const DEFAULT_OUTPUT_QUOTA_BYTES = 10 * GiB;
export const TERM_LIST_MAX_BYTES = 1024;

export type SizeParseError = 'invalid' | 'invalid_unit' | 'must_be_positive' | 'negative' | 'overflow';

export type SizeParseResult =
  | {
      ok: true;
      kind: 'inherit';
      bytes: undefined;
      decimal: false;
      unitLabel: '';
      approxMiB?: undefined;
    }
  | {
      ok: true;
      kind: 'unlimited';
      bytes: 0;
      decimal: false;
      unitLabel: '';
      approxMiB?: undefined;
    }
  | {
      ok: true;
      kind: 'bytes';
      bytes: number;
      decimal: boolean;
      value: number;
      unitLabel: string;
      approxMiB?: string;
    }
  | {
      ok: false;
      error: SizeParseError;
    };

const UNIT_MAP: Record<string, { factor: number; label: string; decimal: boolean }> = {
  '': { factor: MiB, label: 'MiB', decimal: false },
  b: { factor: 1, label: 'B', decimal: false },
  byte: { factor: 1, label: 'B', decimal: false },
  bytes: { factor: 1, label: 'B', decimal: false },
  k: { factor: KiB, label: 'KiB', decimal: false },
  kib: { factor: KiB, label: 'KiB', decimal: false },
  kb: { factor: KB, label: 'KB', decimal: true },
  m: { factor: MiB, label: 'MiB', decimal: false },
  mib: { factor: MiB, label: 'MiB', decimal: false },
  mb: { factor: MB, label: 'MB', decimal: true },
  g: { factor: GiB, label: 'GiB', decimal: false },
  gib: { factor: GiB, label: 'GiB', decimal: false },
  gb: { factor: GB, label: 'GB', decimal: true },
  t: { factor: TiB, label: 'TiB', decimal: false },
  tib: { factor: TiB, label: 'TiB', decimal: false },
  tb: { factor: TB, label: 'TB', decimal: true },
};

const SIZE_PATTERN = /^([+-]?\d+(?:\.\d+)?)\s*([a-zA-Z]*)$/;

export function formatBinaryApprox(value: number): string {
  const mib = value / MiB;
  if (mib >= 1024) {
    return `${(value / GiB).toFixed(2)} GiB`;
  }
  if (mib >= 1) {
    return `${mib.toFixed(2)} MiB`;
  }
  if (value >= 1024) {
    return `${(value / KiB).toFixed(2)} KiB`;
  }
  return `${value} B`;
}

export function formatPlainNumber(n: number): string {
  if (!Number.isFinite(n)) return '';
  if (Number.isInteger(n)) return String(n);
  const fixed = n.toFixed(6).replace(/\.?0+$/, '');
  return fixed;
}

export function parseSizeInput(
  raw: string,
  opts: { allowZero?: boolean; allowEmpty?: boolean } = {},
): SizeParseResult {
  const trimmed = raw.trim();
  if (!trimmed) {
    if (opts.allowEmpty) {
      return { ok: true, kind: 'inherit', bytes: undefined, decimal: false, unitLabel: '' };
    }
    return { ok: false, error: 'invalid' };
  }
  if (/[eE]/.test(trimmed)) {
    return { ok: false, error: 'invalid' };
  }
  const match = SIZE_PATTERN.exec(trimmed);
  if (!match) {
    return { ok: false, error: 'invalid' };
  }
  const numText = match[1];
  const unitRaw = match[2].toLowerCase();
  if (numText.startsWith('-')) {
    return { ok: false, error: 'negative' };
  }
  const num = Number(numText);
  if (!Number.isFinite(num) || num < 0) {
    return { ok: false, error: 'invalid' };
  }
  const unit = UNIT_MAP[unitRaw];
  if (!unit) {
    return { ok: false, error: 'invalid_unit' };
  }
  if (num === 0) {
    if (opts.allowZero) {
      return { ok: true, kind: 'unlimited', bytes: 0, decimal: false, unitLabel: '' };
    }
    return { ok: false, error: 'must_be_positive' };
  }
  const product = num * unit.factor;
  if (!Number.isFinite(product) || product > MAX_SAFE_BYTES) {
    return { ok: false, error: 'overflow' };
  }
  const rounded = Math.round(product);
  if (!Number.isSafeInteger(rounded) || rounded > MAX_SAFE_BYTES) {
    return { ok: false, error: 'overflow' };
  }
  if (rounded <= 0) {
    return { ok: false, error: opts.allowZero ? 'invalid' : 'must_be_positive' };
  }
  return {
    ok: true,
    kind: 'bytes',
    bytes: rounded,
    decimal: unit.decimal,
    value: num,
    unitLabel: unit.label,
    approxMiB: unit.decimal ? formatBinaryApprox(rounded) : undefined,
  };
}

const MAJOR_UNITS: { factor: number; label: string }[] = [
  { factor: TiB, label: 'TiB' },
  { factor: GiB, label: 'GiB' },
  { factor: MiB, label: 'MiB' },
  { factor: TB, label: 'TB' },
  { factor: GB, label: 'GB' },
  { factor: MB, label: 'MB' },
];

const BINARY_MAJOR_UNITS: { factor: number; label: string }[] = [
  { factor: TiB, label: 'TiB' },
  { factor: GiB, label: 'GiB' },
  { factor: MiB, label: 'MiB' },
];

const MINOR_UNITS: { factor: number; label: string }[] = [
  { factor: KiB, label: 'KiB' },
  { factor: KB, label: 'KB' },
];

function exactScaled(value: number, units: { factor: number; label: string }[]): string | undefined {
  for (const unit of units) {
    if (value < unit.factor) continue;
    const scaled = value / unit.factor;
    for (const digits of [1, 2]) {
      const candidate = Number(scaled.toFixed(digits));
      if (Math.round(candidate * unit.factor) === value) {
        return `${candidate.toFixed(digits).replace(/\.?0+$/, '')} ${unit.label}`;
      }
    }
  }
  return undefined;
}

/**
 * 格式化精确整数字节值，禁止科学计数法且不损失任何字节精度。
 */
export function formatExactSizeInput(value?: number): string {
  if (value === undefined) return '';
  if (value === 0) return '0';
  if (!Number.isSafeInteger(value) || value < 0) return '';
  // 1) 优先匹配大单位整除（确保 100 MB -> "100 MB"，100 MiB -> "100 MiB"）
  for (const unit of MAJOR_UNITS) {
    if (value >= unit.factor && value % unit.factor === 0) {
      return `${value / unit.factor} ${unit.label}`;
    }
  }
  // 2) 其次匹配二进制大单位的精确 1～2 位小数（确保 2.5 MiB -> "2.5 MiB"）
  const binaryMajor = exactScaled(value, BINARY_MAJOR_UNITS);
  if (binaryMajor) return binaryMajor;
  // 3) 再次匹配 KiB / KB 整除或精确 1～2 位小数（确保 512 KiB -> "512 KiB"）
  for (const unit of MINOR_UNITS) {
    if (value >= unit.factor && value % unit.factor === 0) {
      return `${value / unit.factor} ${unit.label}`;
    }
  }
  const minor = exactScaled(value, MINOR_UNITS);
  if (minor) return minor;
  // 4) 兜底保留精确字节数
  return `${value} B`;
}

export function formatConfirmedSizeEcho(result: Extract<SizeParseResult, { ok: true }>): {
  primary: string;
  approx?: string;
} {
  if (result.kind === 'inherit' || result.kind === 'unlimited') {
    return { primary: '' };
  }
  return {
    primary: `${formatPlainNumber(result.value)} ${result.unitLabel}`,
    approx: result.approxMiB,
  };
}

/**
 * 格式化十进制与精确字节对应的只读提示，避免把近似值回写到配置中。
 */
export function formatSizeDisplay(value?: number): { primary: string; approx?: string } {
  if (value === undefined) return { primary: '' };
  if (value === 0) return { primary: '0' };
  const exact = formatExactSizeInput(value);
  const parsed = parseSizeInput(exact, { allowZero: true });
  if (parsed.ok && parsed.kind === 'bytes' && parsed.decimal && parsed.approxMiB) {
    return { primary: exact, approx: parsed.approxMiB };
  }
  return { primary: exact };
}

export function validTermList(raw?: string): boolean {
  if (raw === undefined || raw === '') return true;
  if (/[\\/\u0000-\u001f\u007f-\u009f]/.test(raw)) return false;
  return new TextEncoder().encode(raw).length <= TERM_LIST_MAX_BYTES;
}

export function splitTerms(raw?: string): string[] {
  if (!raw) return [];
  return raw
    .split(',')
    .map(item => item.trim())
    .filter(Boolean);
}

/**
 * 将旧后缀 exclude 规则显式合并入新的包含匹配 exclude_terms，大小写不敏感去重。
 */
export function mergeExcludeTerms(existing: string | undefined, legacy: string | undefined): string {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const term of [...splitTerms(existing), ...splitTerms(legacy)]) {
    const key = term.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    result.push(term);
  }
  return result.join(',');
}

/**
 * 校验相对保存目录：允许 `.` 表示授权根本身，禁止越级、反斜杠、控制字符和系统保留前缀。
 */
export function validSaveDirectory(dir?: string): boolean {
  if (dir === undefined) return false;
  const trimmed = dir.trim();
  if (!trimmed) return false;
  if (trimmed === '.') return true;
  if (trimmed.startsWith('/') || trimmed.endsWith('/') || /[\\\u0000-\u001f\u007f-\u009f]/.test(trimmed)) {
    return false;
  }
  return trimmed.split('/').every(part => !!part && part !== '.' && part !== '..' && !/^(@|#recycle$|\.nfm-)/i.test(part));
}

/**
 * 计算固定 GiB 显示的额度值（回退顺序：已保存 > 顶层 output_storage > 启用回传时的 10 GiB 默认）。
 */
export function effectiveOutputQuotaBytes(
  savedCapacityBytes: number | undefined,
  storageCapacityBytes: number | undefined,
  outputEnabled: boolean,
): number | undefined {
  if (savedCapacityBytes !== undefined && savedCapacityBytes > 0) return savedCapacityBytes;
  if (storageCapacityBytes !== undefined && storageCapacityBytes > 0) return storageCapacityBytes;
  if (outputEnabled) return DEFAULT_OUTPUT_QUOTA_BYTES;
  return undefined;
}
