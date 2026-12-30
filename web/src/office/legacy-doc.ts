export interface LegacyOfficeTextPreview {
  source: "OLE Compound" | "Binary";
  paragraphs: string[];
  chars: number;
}

const LEGACY_OFFICE_MAGIC = [0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1];
const MAX_SCAN_BYTES = 8 * 1024 * 1024;
const MAX_RUNS = 512;
const MAX_CHARS = 100_000;

function isOleCompound(bytes: Uint8Array): boolean {
  return LEGACY_OFFICE_MAGIC.every((byte, index) => bytes[index] === byte);
}

function cleanLegacyText(text: string): string {
  return text
    .replace(/\r/g, "\n")
    .replace(/\u0007+/g, "\n")
    .replace(/[\u0000-\u0006\u0008\u000b\u000c\u000e-\u001f]+/g, " ")
    .replace(/[ \t]+/g, " ")
    .replace(/\n[ \t]+/g, "\n")
    .replace(/[ \t]+\n/g, "\n")
    .trim();
}

function isReadableCodePoint(code: number): boolean {
  if (code === 9 || code === 10 || code === 13) return true;
  if (code >= 32 && code <= 0x7e) return true;
  if (code >= 0x3000 && code <= 0x303f) return true;
  if (code >= 0x3400 && code <= 0x9fff) return true;
  if (code >= 0xff00 && code <= 0xffef) return true;
  return false;
}

function looksLikeUsefulText(text: string, minLength: number): boolean {
  if (text.length < minLength) return false;
  if (/^[\d\s.,:;_\-\\/()[\]{}]+$/.test(text)) return false;
  if (/[_＿]{2,}.*[年月日换]/.test(text)) return true;

  const useful =
    text.match(/[A-Za-z0-9\u3400-\u9fff\uff00-\uffef，。、“”‘’：；（）《》【】年月日申请部门姓名职位审核事项说明]/g)?.length ?? 0;
  const suspicious = text.match(/[\ue000-\uf8ff\u1100-\u11ff\uac00-\ud7af\u0590-\u08ff\u0400-\u04ff]/g)?.length ?? 0;
  if (suspicious > Math.max(2, useful * 0.12)) return false;
  if (/^([\u3400-\u9fff])\1([\u3400-\u9fff])\2$/.test(text)) return false;
  return useful / Math.max(1, text.length) > 0.42;
}

function extractUtf16TextRuns(bytes: Uint8Array, offset: number): string[] {
  const runs: string[] = [];
  let current = "";

  const flush = () => {
    const text = cleanLegacyText(current);
    if (looksLikeUsefulText(text, 4)) runs.push(text);
    current = "";
  };

  for (let index = offset; index + 1 < bytes.length && runs.length < MAX_RUNS; index += 2) {
    const code = bytes[index] | (bytes[index + 1] << 8);
    if (isReadableCodePoint(code) || code === 7) {
      current += String.fromCharCode(code);
      if (current.length > 20_000) flush();
    } else {
      flush();
    }
  }
  flush();
  return runs;
}

function extractSingleByteTextRuns(bytes: Uint8Array): string[] {
  const decoder = new TextDecoder("windows-1252");
  const runs: string[] = [];
  let current: number[] = [];

  const flush = () => {
    if (!current.length) return;
    const text = cleanLegacyText(decoder.decode(Uint8Array.from(current)));
    if (looksLikeUsefulText(text, 8)) runs.push(text);
    current = [];
  };

  for (const byte of bytes) {
    if (runs.length >= MAX_RUNS) break;
    if (byte === 9 || byte === 10 || byte === 13 || (byte >= 32 && byte <= 126)) {
      current.push(byte);
      if (current.length > 20_000) flush();
    } else {
      flush();
    }
  }
  flush();
  return runs;
}

function extractDecodedTextRuns(bytes: Uint8Array, encoding: string): string[] {
  try {
    const runs: string[] = [];
    for (const match of new TextDecoder(encoding).decode(bytes).matchAll(/[^\u0000-\u0006\u0008-\u001f]{8,20000}/g)) {
      const text = cleanLegacyText(match[0]);
      if (looksLikeUsefulText(text, 8)) runs.push(text);
      if (runs.length >= MAX_RUNS) break;
    }
    return runs;
  } catch {
    return [];
  }
}

function scoreLegacyRun(run: string): number {
  const text = cleanLegacyText(run);
  const useful = text.match(/[A-Za-z0-9\u3400-\u9fff\uff00-\uffef]/g)?.length ?? 0;
  const cjk = text.match(/[\u3400-\u9fff]/g)?.length ?? 0;
  const common =
    text.match(/员工|请假|申请|时间|部门|姓名|职位|事假|病假|年假|类别|事由|说明|审核|主管|人事|领导|备注/g)?.length ?? 0;
  const suspicious = text.match(/[\ue000-\uf8ff\u1100-\u11ff\uac00-\ud7af\u0590-\u08ff\u0400-\u04ff]/g)?.length ?? 0;
  const controls = text.match(/[\u0000-\u001f]/g)?.length ?? 0;
  return useful + cjk * 2 + common * 120 - suspicious * 80 - controls * 4;
}

function selectBestLegacyRuns(runs: string[]): string[] {
  const candidates = runs
    .map((run) => ({ run: cleanLegacyText(run), score: scoreLegacyRun(run) }))
    .filter((item) => item.run.length >= 12 && item.score > 0)
    .sort((a, b) => b.score - a.score);

  if (!candidates.length) return runs;
  const best = candidates[0];
  return candidates
    .filter((item, index) => index === 0 || (item.score >= best.score * 0.12 && item.run.length >= 50))
    .slice(0, 5)
    .map((item) => item.run);
}

function normalizeLegacyRuns(runs: string[]): string[] {
  const blacklist = /^(Microsoft|WordDocument|SummaryInformation|DocumentSummaryInformation|CompObj|ObjectPool|Data|Table|Root Entry)$/i;
  const paragraphs: string[] = [];
  let remaining = MAX_CHARS;
  for (const run of runs) {
    for (const raw of run.split(/\r?\n+/)) {
      const line = cleanLegacyText(raw);
      if (line.length < 2 || blacklist.test(line) || !looksLikeUsefulText(line, 2)) continue;
      paragraphs.push(line.slice(0, remaining));
      remaining -= line.length;
      if (remaining <= 0 || paragraphs.length >= 180) return paragraphs;
    }
  }
  return paragraphs;
}

export function extractLegacyOfficeText(arrayBuffer: ArrayBuffer): LegacyOfficeTextPreview {
  const bytes = new Uint8Array(arrayBuffer, 0, Math.min(arrayBuffer.byteLength, MAX_SCAN_BYTES));
  const utf16Runs = [...extractUtf16TextRuns(bytes, 0), ...extractUtf16TextRuns(bytes, 1)];
  let paragraphs = normalizeLegacyRuns(selectBestLegacyRuns(utf16Runs));

  if (paragraphs.join("").length < 30) {
    paragraphs = normalizeLegacyRuns(
      selectBestLegacyRuns([...extractDecodedTextRuns(bytes, "gb18030"), ...extractSingleByteTextRuns(bytes)])
    );
  }

  return {
    source: isOleCompound(bytes) ? "OLE Compound" : "Binary",
    paragraphs,
    chars: paragraphs.join("").length,
  };
}
