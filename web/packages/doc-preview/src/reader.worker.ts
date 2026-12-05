import { parseDoc } from './doc-parser';
import { ReaderError } from './doc-types';
let opened = false;
self.onmessage = (event: MessageEvent<{type: string; id: string; buffer: ArrayBuffer; maxInputBytes?: number}>) => {
  const { type, id, buffer, maxInputBytes } = event.data ?? {};
  if (opened || type !== 'parse' || typeof id !== 'string' || !(buffer instanceof ArrayBuffer)) return;
  opened = true;
  const start = performance.now();
  try {
    const result = parseDoc(new Uint8Array(buffer), maxInputBytes);
    const transfer = [...new Set(result.images.map(i => i.bytes.buffer as ArrayBuffer))];
    self.postMessage({ type: 'result', id, result, parseMs: performance.now() - start }, { transfer });
  } catch (error) { self.postMessage({ type: 'error', id, code: error instanceof ReaderError ? error.code : 'invalid' }); }
};
self.postMessage({ type: 'ready' });
