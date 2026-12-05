import { ReaderError } from './doc-types';

/** Strict preflight before the permissive upstream parser allocates chain buffers.
 * Every FAT/DIFAT/mini-FAT chain is checked for cycles, out-of-file indices and
 * duplicate sector ownership. We intentionally reject ambiguous damaged files.
 */
export function preflightDoc(bytes: Uint8Array, maximumBytes = 50 * 1024 * 1024): void {
  const fail = () => { throw new ReaderError('invalid'); };
  if (!Number.isSafeInteger(maximumBytes) || maximumBytes <= 0 || maximumBytes > 100 * 1024 * 1024 || bytes.length < 512 || bytes.length > maximumBytes) throw new ReaderError('limit');
  if (![208,207,17,224,161,177,26,225].every((n, i) => bytes[i] === n)) fail();
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const u16 = (n: number) => dv.getUint16(n, true), u32 = (n: number) => dv.getUint32(n, true);
  const major = u16(26), shift = u16(30);
  if (u16(28) !== 0xfffe || u16(32) !== 6 || !((major === 3 && shift === 9) || (major === 4 && shift === 12)) || u32(56) !== 4096) fail();
  const size = 2 ** shift, count = Math.floor(bytes.length / size) - 1;
  const END = 0xfffffffe, FREE = 0xffffffff;
  const valid = (sid: number) => { if (sid >= count) fail(); return (sid + 1) * size; };
  if (count <= 0 || u32(44) > count || u32(64) > count || u32(72) > count) fail();
  const fatIds: number[] = [], reserved = new Set<number>();
  const addFat = (sid: number) => {
    if (sid === FREE || sid === END) return;
    valid(sid); if (reserved.has(sid)) fail(); reserved.add(sid); fatIds.push(sid);
  };
  for (let i = 0; i < 109; i++) addFat(u32(76 + i * 4));
  let difat = u32(68);
  for (let i = 0; i < u32(72); i++) {
    const base = valid(difat); if (reserved.has(difat)) fail(); reserved.add(difat);
    for (let k = 0; k < size / 4 - 1; k++) addFat(u32(base + k * 4));
    difat = u32(base + size - 4);
  }
  if ((difat !== END && difat !== FREE) || fatIds.length !== u32(44)) fail();
  const fat = (sid: number) => {
    valid(sid); const id = fatIds[Math.floor(sid / (size / 4))];
    if (id === undefined) return fail() as never;
    return u32(valid(id) + (sid % (size / 4)) * 4);
  };
  const used = new Set(reserved);
  function chain(start: number, length?: number): number[] {
    if (length === 0) return [];
    const result: number[] = [];
    while (start !== END && start !== FREE) {
      valid(start); if (used.has(start)) fail(); used.add(start); result.push(start);
      start = fat(start);
    }
    if (length != null && result.length !== Math.ceil(length / size)) fail();
    return result;
  }
  const dir = chain(u32(48));
  const entries: Array<{ name: string; type: number; start: number; size: number }> = [];
  for (const sector of dir) for (let off = valid(sector); off < valid(sector) + size; off += 128) {
    const type = bytes[off + 66]; if (type !== 2 && type !== 5) continue;
    const len = u16(off + 64); if (len < 2 || len > 64 || len % 2) fail();
    let name = ''; for (let c = 0; c < len - 2; c += 2) name += String.fromCharCode(u16(off + c));
    const length = u32(off + 120) + (major === 4 ? u32(off + 124) * 2 ** 32 : 0);
    if (length > bytes.length) fail();
    entries.push({ name, type, start: u32(off + 116), size: length });
  }
  const roots = entries.filter((e) => e.type === 5); if (roots.length !== 1) fail();
  const root = roots[0]; const miniStream = chain(root.start, root.size);
  const mf = chain(u32(60), u32(64) * size), miniUsed = new Set<number>();
  function stream(e: typeof entries[number]): Uint8Array {
    if (e.size >= 4096) {
      const ids = chain(e.start, e.size), out = new Uint8Array(e.size);
      ids.forEach((sid, i) => out.set(bytes.subarray(valid(sid), valid(sid) + Math.min(size, e.size - i * size)), i * size));
      return out;
    }
    const out = new Uint8Array(e.size); let sid = e.start, written = 0;
    while (written < e.size) {
      if (sid * 64 >= root.size || miniUsed.has(sid)) fail(); miniUsed.add(sid);
      const rootSid = miniStream[Math.floor(sid * 64 / size)]; if (rootSid === undefined) fail();
      const off = valid(rootSid) + sid * 64 % size, take = Math.min(64, e.size - written);
      out.set(bytes.subarray(off, off + take), written); written += take;
      const mfSid = mf[Math.floor(sid * 4 / size)]; if (mfSid === undefined) fail();
      sid = u32(valid(mfSid) + sid * 4 % size);
    }
    if (e.size && sid !== END && sid !== FREE) fail();
    return out;
  }
  const streams = new Map<string, Uint8Array>();
  for (const entry of entries.filter((e) => e.type === 2)) {
    const data = stream(entry); // validate all chains, including embedded objects
    if (['WordDocument', '0Table', '1Table'].includes(entry.name)) {
      if (streams.has(entry.name)) fail(); streams.set(entry.name, data);
    }
  }
  const wd = streams.get('WordDocument'); if (!wd || wd.length < 32) throw new ReaderError('unsupported');
  const wv = new DataView(wd.buffer, wd.byteOffset, wd.byteLength);
  if (wv.getUint16(0, true) !== 0xa5ec || wv.getUint16(2, true) < 0xc1 || (wv.getUint16(10, true) & 0x8100)) throw new ReaderError('unsupported');
  // Prevent model/HTML amplification before parsing (up to three text views).
  try {
    let p = 34 + wv.getUint16(32, true) * 2;
    const words = wv.getUint16(p, true); p += 2;
    if (words < 11 || p + words * 4 > wd.length) fail();
    let characters = 0;
    for (const i of [3,4,5,7,8,9,10]) characters += wv.getUint32(p + i * 4, true);
    if (characters > 1_000_000) throw new ReaderError('limit');
    p += words * 4 + 2;
    const table = streams.get(wv.getUint16(10, true) & 512 ? '1Table' : '0Table');
    if (!table) fail();
    const fc = wv.getUint32(p + 33 * 8, true), len = wv.getUint32(p + 33 * 8 + 4, true);
    if (!len || fc + len > table!.length) fail();
    const tv = new DataView(table!.buffer, table!.byteOffset, table!.byteLength);
    let offset = fc;
    while (offset < fc + len && table![offset] === 1) {
      const size = tv.getUint16(offset + 1, true); offset += 3 + size;
    }
    if (offset + 5 > fc + len || table![offset] !== 2) fail();
    const pieceBytes = tv.getUint32(offset + 1, true); offset += 5;
    if (pieceBytes < 4 || (pieceBytes - 4) % 12 || offset + pieceBytes > fc + len) fail();
    const pieces = (pieceBytes - 4) / 12;
    if (pieces > 100_000) throw new ReaderError('limit');
    let previous = tv.getUint32(offset, true); if (previous !== 0) fail();
    for (let i = 0; i < pieces; i++) {
      const next = tv.getUint32(offset + (i + 1) * 4, true);
      if (next < previous || next > 1_000_001) fail();
      const loc = tv.getUint32(offset + (pieces + 1) * 4 + i * 8 + 2, true);
      const compressed = !!(loc & 0x40000000), start = (loc & 0x3fffffff) / (compressed ? 2 : 1);
      if (!Number.isInteger(start) || start + (next - previous) * (compressed ? 1 : 2) > wd.length) fail();
      previous = next;
    }
    if (previous < characters) fail();
  } catch (e) { if (e instanceof ReaderError) throw e; fail(); }
}

