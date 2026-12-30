import { PARSE_TIMEOUT_MS, READER_ERRORS, ReaderError, type DocResult, type ReaderErrorCode } from './doc-types';
export interface ReaderWorker {
  onmessage: ((event: MessageEvent) => void) | null;
  onerror: ((event: ErrorEvent) => void) | null;
  onmessageerror: ((event: MessageEvent) => void) | null;
  postMessage(message: unknown, transfer: Transferable[]): void;
  terminate(): void;
}
export type ParsedDoc = { result: DocResult; initMs: number; parseMs: number };
export function parseInput(input: Blob | ArrayBuffer, signal: AbortSignal, factory: () => ReaderWorker, budget = PARSE_TIMEOUT_MS,
  observe?: (stage: 'worker_ready' | 'parse_start' | 'parsed') => void, maximumBytes = 50 * 1024 * 1024): Promise<ParsedDoc> {
  return new Promise((resolve,reject) => {
    const notify = (stage: 'worker_ready' | 'parse_start' | 'parsed') => {try {observe?.(stage);} catch { /* diagnostic callback is optional */ }};
    let worker: ReaderWorker | undefined, ended = false, ready = false, initMs = 0;
    const started = performance.now(), id = `${Date.now()}-${Math.random()}`;
    const finish = (error?: ReaderError, value?: ParsedDoc) => {
      if (ended) return; ended = true; clearTimeout(timer); signal.removeEventListener('abort',cancel);
      if (worker) { worker.onmessage = worker.onerror = worker.onmessageerror = null; worker.terminate(); worker = undefined; }
      if (error) reject(error); else resolve(value!);
    };
    const cancel = () => finish(new ReaderError('cancelled'));
    const timer = setTimeout(() => finish(new ReaderError('timeout')),budget);
    signal.addEventListener('abort',cancel,{once:true});
    if (signal.aborted) { cancel(); return; }
    const size = input instanceof ArrayBuffer ? input.byteLength : input.size;
    if (!Number.isSafeInteger(maximumBytes) || maximumBytes <= 0 || maximumBytes > 100 * 1024 * 1024 || size <= 0 || size > maximumBytes) { finish(new ReaderError(size ? 'limit' : 'invalid')); return; }
    try {
      worker = factory();
      worker.onmessage = event => {
        if (ended) return;
        const data = event.data;
        if (data?.type === 'ready' && !ready) {
          ready = true; initMs = performance.now()-started;
          notify('worker_ready');
          // Caller-owned ArrayBuffers must NEVER be detached.
          void Promise.resolve().then(() => input instanceof ArrayBuffer ? input.slice(0) : input.arrayBuffer()).then(buffer => {
            if (ended) return;
            notify('parse_start');
            worker!.postMessage({type:'parse', id, buffer, ...(maximumBytes !== 50 * 1024 * 1024 ? { maxInputBytes: maximumBytes } : {})},[buffer]);
          }).catch(() => finish(new ReaderError('invalid')));
        } else if (ready && data?.id === id) {
          if (data.type === 'result' && data.result && Number.isFinite(data.parseMs)) { notify('parsed'); finish(undefined,{result:data.result,initMs,parseMs:data.parseMs}); }
          else if (data.type === 'error') finish(new ReaderError(Object.hasOwn(READER_ERRORS,data.code) ? data.code as ReaderErrorCode : 'worker'));
        }
      };
      worker.onerror = () => finish(new ReaderError('worker'));
      worker.onmessageerror = () => finish(new ReaderError('worker'));
    } catch { finish(new ReaderError('worker')); }
  });
}
