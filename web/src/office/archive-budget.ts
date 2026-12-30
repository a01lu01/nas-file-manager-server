import { PreviewReadError } from './read';

const ENTRY_LIMIT = 64 * 1024 * 1024;
const ARCHIVE_LIMIT = 192 * 1024 * 1024;
const END_OF_CHAIN = 0xfffffffe;
const FREE_SECTOR = 0xffffffff;

interface EntryByteStream {
  on(event: 'data', listener: (chunk: Uint8Array) => void): this;
  on(event: 'error', listener: (error: unknown) => void): this;
  on(event: 'end', listener: () => void): this;
  pause(): this;
  resume(): this;
}

export function checkOfficeRead(signal?: AbortSignal) {
  if (signal?.aborted) throw new DOMException('Preview canceled', 'AbortError');
}

/** Inspect ZIP central-directory sizes before a parser expands document parts. */
export function assertOfficeArchiveBudget(buffer: ArrayBuffer) {
  const view = new DataView(buffer);
  const fail = (): never => { throw new PreviewReadError('too_large'); };
  let end = -1;
  for (let offset = buffer.byteLength - 22; offset >= Math.max(0, buffer.byteLength - 65557); offset--) {
    if (view.getUint32(offset, true) === 0x06054b50 && view.getUint16(offset + 20, true) === buffer.byteLength - offset - 22) { end = offset; break; }
  }
  if (end < 0) return fail();
  const count = view.getUint16(end + 10, true);
  const start = view.getUint32(end + 16, true);
  const bytes = view.getUint32(end + 12, true);
  if (view.getUint16(end + 4, true) || view.getUint16(end + 6, true) || count > 10000 || start + bytes > end) return fail();
  let offset = start;
  let expanded = 0;
  for (let entry = 0; entry < count; entry++) {
    if (offset + 46 > start + bytes || view.getUint32(offset, true) !== 0x02014b50) return fail();
    const size = view.getUint32(offset + 24, true);
    expanded += size;
    if (size > ENTRY_LIMIT || expanded > ARCHIVE_LIMIT) return fail();
    offset += 46 + view.getUint16(offset + 28, true) + view.getUint16(offset + 30, true) + view.getUint16(offset + 32, true);
    if (offset > start + bytes) return fail();
  }
  if (offset !== start + bytes) return fail();
}

/** Check emitted bytes before handing the same archive to the Office engines. */
export async function assertOfficeArchiveUnpackedBudget(buffer: ArrayBuffer, signal?: AbortSignal) {
  checkOfficeRead(signal);
  assertOfficeArchiveBudget(buffer);
  const { default: JSZip } = await import('jszip');
  const zip = await JSZip.loadAsync(buffer);
  let total = 0;
  for (const entry of Object.values(zip.files)) {
    checkOfficeRead(signal);
    if (entry.dir) continue;
    await new Promise<void>((resolve, reject) => {
      const source = entry as typeof entry & { internalStream(format: 'uint8array'): EntryByteStream };
      const stream = source.internalStream('uint8array');
      let expanded = 0;
      const cancel = () => fail(new DOMException('Preview canceled', 'AbortError'));
      const fail = (error: unknown) => {
        stream.pause();
        signal?.removeEventListener('abort', cancel);
        reject(error);
      };
      stream.on('data', chunk => {
        expanded += chunk.byteLength;
        total += chunk.byteLength;
        if (expanded > ENTRY_LIMIT || total > ARCHIVE_LIMIT) fail(new PreviewReadError('too_large'));
      });
      stream.on('error', fail);
      stream.on('end', () => {
        signal?.removeEventListener('abort', cancel);
        resolve();
      });
      signal?.addEventListener('abort', cancel, { once: true });
      stream.resume();
    });
  }
  checkOfficeRead(signal);
  return zip;
}

/** Bound sector traversal before SheetJS receives a compound document. */
export function assertOleCompoundBudget(buffer: ArrayBuffer) {
  const fail = (): never => { throw new PreviewReadError('unavailable'); };
  const view = new DataView(buffer);
  if (view.byteLength < 512 || view.getUint32(0, true) !== 0xe011cfd0 ||
      view.getUint32(4, true) !== 0xe11ab1a1 || view.getUint16(28, true) !== 0xfffe) fail();
  const major = view.getUint16(26, true);
  const shift = view.getUint16(30, true);
  if (!((major === 3 && shift === 9) || (major === 4 && shift === 12)) ||
      view.getUint16(32, true) !== 6) fail();
  const sectorSize = 2 ** shift;
  const sectors = view.byteLength / sectorSize - 1;
  if (!Number.isInteger(sectors) || sectors < 2) fail();
  const fatCount = view.getUint32(44, true);
  const difatCount = view.getUint32(72, true);
  if (!fatCount || fatCount > sectors || difatCount > sectors ||
      view.getUint32(48, true) >= sectors ||
      (view.getUint32(64, true) && view.getUint32(60, true) >= sectors)) fail();
  const fat: number[] = [];
  const metadata = new Set<number>();
  const register = (sector: number) => {
    if (sector >= sectors || metadata.has(sector)) fail();
    metadata.add(sector);
    return (sector + 1) * sectorSize;
  };
  const appendFat = (id: number) => {
    if (id === FREE_SECTOR) return;
    register(id);
    fat.push(id);
  };
  for (let offset = 76; offset < 512 && fat.length < fatCount; offset += 4) appendFat(view.getUint32(offset, true));
  let nextDifat = view.getUint32(68, true);
  for (let index = 0; index < difatCount; index++) {
    const start = register(nextDifat);
    const link = start + sectorSize - 4;
    for (let offset = start; offset < link && fat.length < fatCount; offset += 4) appendFat(view.getUint32(offset, true));
    nextDifat = view.getUint32(link, true);
  }
  if (fat.length !== fatCount || (difatCount && nextDifat !== END_OF_CHAIN)) fail();
  const entriesPerSector = sectorSize / 4;
  if (fat.length * entriesPerSector < sectors) fail();
  const next = (sector: number) => view.getUint32(
    (fat[Math.floor(sector / entriesPerSector)] + 1) * sectorSize + (sector % entriesPerSector) * 4, true,
  );
  const visited = new Uint8Array(sectors);
  for (let sector = 0; sector < sectors; sector++) {
    let current = sector;
    while (current < sectors && visited[current] === 0) {
      visited[current] = 1;
      current = next(current);
    }
    if (current < sectors ? visited[current] === 1 : current < 0xfffffffc) fail();
    current = sector;
    while (current < sectors && visited[current] === 1) {
      visited[current] = 2;
      current = next(current);
    }
  }
}
