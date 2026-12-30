export class PreviewReadError extends Error {
  constructor(readonly reason: 'too_large' | 'unavailable') { super(reason); }
}

export const maxDocumentBytes = 50 * 1024 * 1024;

export function sharedDocumentSource(fragment: string, base: URL) {
  const values = new URLSearchParams(fragment);
  const name = values.get('name') ?? '';
  const format = /\.(docx?|xlsx?|pptx?)$/i.exec(name)?.[1].toLowerCase();
  const raw = values.get('source');
  if (!raw || !format) return;
  try {
    const prefix = new URL('./', base);
    const source = new URL(raw, base);
    const route = source.pathname.slice(prefix.pathname.length);
    if (source.origin !== base.origin || !source.pathname.startsWith(prefix.pathname)
        || !/^(?:(?:image-content|folder-content)\/[A-Za-z0-9_.-]+|api\/v1\/direct\/[a-f0-9]{32}\.[a-f0-9]{64})$/.test(route)
        || source.username || source.password || source.searchParams.has('download')) return;
    if (route.startsWith('api/') && (source.search || source.hash)) return;
    return { source, format };
  } catch {
    return;
  }
}

export async function readOffice(source: URL, signal: AbortSignal) {
  const response = await fetch(source, { signal, redirect: 'error', cache: 'no-store', referrerPolicy: 'no-referrer', credentials: 'same-origin' });
  if (response.status === 413 || Number(response.headers.get('Content-Length')) > maxDocumentBytes) {
    throw new PreviewReadError('too_large');
  }
  if (!response.ok || !response.body) throw new PreviewReadError('unavailable');
  const reader = response.body.getReader();
  const chunks: Uint8Array<ArrayBuffer>[] = [];
  let length = 0;
  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) break;
      length += value.byteLength;
      if (length > maxDocumentBytes) throw new PreviewReadError('too_large');
      chunks.push(value);
    }
  } finally {
    await reader.cancel().catch(() => undefined);
    reader.releaseLock();
  }
  return new Blob(chunks);
}
