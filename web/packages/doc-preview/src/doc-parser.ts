import reader from './vendor/jsdoc/docToText.cjs';
import { preflightDoc } from './doc-cfb';
import { STORY_NAMES, MAX_OUTPUT_BYTES, ReaderError, type DocResult, type ImageData, type Paragraph, type Run, type StoryKey } from './doc-types';

type Dict = Record<string, unknown>;
const record = (v: unknown): Dict => v && typeof v === 'object' && !Array.isArray(v) ? v as Dict : {};
const finite = (v: unknown, min: number, max: number) => typeof v === 'number' && Number.isFinite(v) ? Math.max(min, Math.min(max, v)) : undefined;
const str = (v: unknown) => typeof v === 'string' ? v : '';

/** Bound serialized data BEFORE sending it to the UI. This is an output limit,
 * not a claim that the browser's total heap is capped at 100 MiB. */
export function checkOutputBudget(value: unknown, limit = MAX_OUTPUT_BYTES): void {
  let used = 0;
  const queue: unknown[] = [value], seen = new Set<object>();
  while (queue.length) {
    const v = queue.pop();
    if (typeof v === 'string') used += v.length * 2;
    else if (v && typeof v === 'object') {
      if (seen.has(v)) continue; seen.add(v); used += 32;
      if (v instanceof Uint8Array) used += v.byteLength;
      else for (const [key, child] of Object.entries(v)) { used += key.length * 2 + 8; queue.push(child); }
    } else used += 8;
    if (used > limit || queue.length > 200_000) throw new ReaderError('limit');
  }
}

/** Validate intrinsic dimensions before the browser decodes an embedded raster. */
export function imageDimensions(mime: string, b: Uint8Array): [number, number] | null {
  const v = new DataView(b.buffer, b.byteOffset, b.byteLength);
  if (mime === 'image/png') {
    if (b.length < 33 || ![137,80,78,71,13,10,26,10].every((x, i) => b[i] === x) || v.getUint32(8) !== 13 || v.getUint32(12) !== 0x49484452) return null;
    return [v.getUint32(16), v.getUint32(20)];
  }
  if (mime !== 'image/jpeg' || b[0] !== 255 || b[1] !== 216) return null;
  let p = 2;
  while (p + 4 <= b.length) {
    if (b[p++] !== 255) return null;
    while (b[p] === 255) p++;
    const marker = b[p++]; if (marker === 218 || marker === 217) break;
    if (marker === 1 || (marker >= 208 && marker <= 215)) continue;
    if (p + 2 > b.length) return null;
    const size = v.getUint16(p); if (size < 2 || p + size > b.length) return null;
    if ([192,193,194,195,197,198,199,201,202,203,205,206,207].includes(marker) && size >= 8) return [v.getUint16(p + 5), v.getUint16(p + 3)];
    p += size;
  }
  return null;
}

export function normalizeDoc(raw: unknown, extracted: unknown): DocResult {
  checkOutputBudget([raw, extracted]);
  const doc = record(raw), model = record(doc.model);
  const images: ImageData[] = [], warnings = new Set<string>();
  const mapped = new WeakMap<object, number | undefined>();
  function imageIndex(value: unknown): number | undefined {
    const im = record(value); if (mapped.has(im)) return mapped.get(im);
    const bytes = im.bytes;
    if (!(bytes instanceof Uint8Array) || !['image/png', 'image/jpeg'].includes(str(im.mime))) return undefined;
    const dims = imageDimensions(str(im.mime), bytes);
    if (!dims || dims.some((d) => d <= 0 || d > 16384) || dims[0] * dims[1] > 16_000_000) {
      warnings.add('imageSkipped'); mapped.set(im, undefined); return undefined;
    }
    const found = images.findIndex((existing) => existing.bytes.length === bytes.length && existing.bytes.every((n, i) => n === bytes[i]));
    if (found >= 0) { mapped.set(im, found); return found; }
    if (images.length >= 256) throw new ReaderError('limit');
    const index = images.length;
    images.push({ mime: im.mime as ImageData['mime'], bytes: bytes.slice(), width: finite(im.dxa, 20, 30000), height: finite(im.dya, 20, 30000) });
    mapped.set(im, index); return index;
  }
  let runCount = 0;
  function paragraph(value: unknown): Paragraph {
    const p = record(value), list = record(p.list), pp = record(p.pp);
    if (str(list.marker).length > 100 || (Array.isArray(p.tblw) && p.tblw.length > 257) ||
      (Array.isArray(p.tblShd) && p.tblShd.length > 256) || (Array.isArray(p.tblMerge) && p.tblMerge.length > 256)) throw new ReaderError('limit');
    const runs = (Array.isArray(p.runs) ? p.runs : []).map((value): Run => {
      if (++runCount > 100_000) throw new ReaderError('limit');
      const r = record(value);
      if (r.image) { const i = imageIndex(r.image); return i == null ? { reference: { code: 'imageSkipped' } } : { imageIndex: i }; }
      for (const [key, code] of [['ftnRef', 'footnotes'], ['endRef', 'endnotes'], ['comRef', 'annotations'], ['tbxRef', 'textboxes']]) {
        if (typeof r[key] === 'number') return { reference: { code, index: (finite(r[key], 0, 100000) ?? 0) + 1 } };
      }
      return {
        text: str(r.text), b: r.b === true, i: r.i === true, u: r.u === true, strike: r.strike === true,
        size: finite(r.size, 6, 72), font: str(r.font).replace(/[^\p{L}\p{N} _-]/gu, '').slice(0, 100),
        color: finite(r.color, 0, 0xffffff), va: r.va === 'super' || r.va === 'sub' ? r.va : undefined,
        highlight: finite(r.highlight, 0, 0xffffff), spacing: finite(r.spacing, -1, 24),
        uStyle: ['solid', 'double', 'dotted', 'dashed', 'wavy'].includes(str(r.uStyle)) ? r.uStyle as Run['uStyle'] : undefined,
      }; // URL, HTML, arbitrary CSS and object payloads are deliberately discarded.
    });
    return {
      runs, kind: p.kind === 'cell' || p.kind === 'rowEnd' ? p.kind : 'p', align: finite(p.align, 0, 3) ?? 0,
      inTable: p.inTable === true, tableDepth: finite(p.tableDepth, 0, 64),
      marker: str(list.marker).slice(0, 100), level: finite(list.ilvl, 0, 8),
      pp: {
        ...Object.fromEntries(['indL', 'indR', 'ind1', 'spB', 'spA'].map((k) => [k, finite(pp[k], -1440, 5760)])),
        line: finite(pp.line, -5760, 5760), lineMult: pp.lineMult === 1 ? 1 : 0, shd: finite(pp.shd, 0, 0xffffff),
        borders: Object.fromEntries(['top', 'right', 'bottom', 'left'].flatMap(side => {
          const b = record(record(pp.borders)[side]); if (!Object.keys(b).length) return [];
          return [[side, { color: finite(b.color, 0, 0xffffff) ?? 0xaaaaaa, width: finite(b.width, 0.25, 6) ?? 0.5,
            style: ({3: 'double', 6: 'dotted', 7: 'dashed'} as Record<number,string>)[Number(b.type)] ?? 'solid' }]];
        })),
      },
      tblw: Array.isArray(p.tblw) ? p.tblw.slice(0, 257).map((n) => finite(n, -32768, 32767) ?? 0) : undefined,
      tblShd: Array.isArray(p.tblShd) ? p.tblShd.slice(0, 256).map((n) => finite(n, 0, 0xffffff) ?? null) : undefined,
      tblMerge: Array.isArray(p.tblMerge) ? p.tblMerge.slice(0, 256).map((n) => {
        const m = record(n); return {
          h: m.h === 'start' || m.h === 'cont' ? m.h : undefined,
          v: m.v === 'restart' || m.v === 'cont' ? m.v : undefined,
        };
      }) : undefined,
    };
  }
  const stories = (Object.keys(STORY_NAMES) as StoryKey[]).map((key) => ({
    key, text: str(doc[key]), paragraphs: (Array.isArray(model[key]) ? model[key] : []).map(paragraph),
  }));
  if (Array.isArray(extracted)) for (const image of extracted) imageIndex(image);
  if (images.length) warnings.add('imagePosition');
  if (stories.some(s => s.paragraphs.some(p => (p.tableDepth ?? 0) > 1))) warnings.add('complexTable');
  const result = { stories, images, warnings: [...warnings].map(code => ({ code })) }; checkOutputBudget(result); return result;
}

export function parseDoc(bytes: Uint8Array, maximumBytes = 50 * 1024 * 1024): DocResult {
  try {
    preflightDoc(bytes, maximumBytes);
    const raw = reader.sections(bytes);
    if (!raw) throw new ReaderError('unsupported');
    checkOutputBudget(raw);
    return normalizeDoc(raw, record(raw).images);
  } catch (error) {
    if (error instanceof ReaderError) throw error;
    throw new ReaderError('invalid');
  }
}
