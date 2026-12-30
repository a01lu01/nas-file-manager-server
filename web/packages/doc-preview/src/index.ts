import { ReaderError, type Notice } from './doc-types';
import { Lifetime } from './lifecycle';
import { parseInput } from './session';
import { renderDoc, type ImageRequest, type TableMode, type TableControl } from './render';
import { translator, type Locale, type Translate } from './messages';
export { ReaderError as DocPreviewError } from './doc-types';
export { messages, translator } from './messages';
export type { Locale, Translate, ImageRequest, Notice, TableMode };
export type PreviewStatus = { phase: 'loading' | 'rendering' | 'ready' | 'cancelled' | 'error'; code?: string; params?: Record<string,string | number> };
export type PreviewMetrics = { initMs: number; parseMs: number; renderMs: number };
export type PreviewDiagnostic = { stage: 'worker_ready' | 'parse_start' | 'parsed' | 'render_start' | 'render_batch' | 'layout_ready'; count?: number };
export type PreviewOptions = {
  input: Blob | ArrayBuffer; maxInputBytes?: number; locale?: Locale; signal?: AbortSignal;
  translate?: (code: string, params?: Record<string,string | number>) => string | undefined;
  onStatus?: (status: PreviewStatus) => void; onWarning?: (warning: Notice) => void;
  onImage?: (image: ImageRequest) => void;
  onImageLayer?: (close: (() => void) | null) => void;
  onDiagnostic?: (event: PreviewDiagnostic) => void;
  tableMode?: TableMode; tableControls?: boolean;
};
export type PreviewHandle = { ready: Promise<PreviewMetrics>; dispose: () => void; setTableMode: (mode: TableMode) => void };
/** Host owns download/authentication. This module only reads the supplied local bytes. */
export function mountDocPreview(container: HTMLElement, options: PreviewOptions): PreviewHandle {
  const life=new Lifetime(), shell=document.createElement('div'); shell.className='nfm-doc-preview';
  let tableMode: TableMode=options.tableMode??'original', tableControl: TableControl | undefined;
  const setTableMode = (mode: TableMode) => { if(!life.signal.aborted && (mode==='original'||mode==='fit')) {tableMode=mode; tableControl?.setTableMode(mode);} };
  life.add(() => {tableControl=undefined;});
  shell.setAttribute('lang',options.locale??'zh-CN');
  const t=translator(options.locale,options.translate), status=(s: PreviewStatus) => {try {options.onStatus?.(s);} catch { /* host notification cannot leak resources */ }};
  const diagnostic = (event: PreviewDiagnostic) => { if(!life.signal.aborted) {try {options.onDiagnostic?.(event);} catch { /* observation is not part of parsing */ }} };
  life.add(() => shell.remove());
  const dispose=() => life.dispose(), abort=() => {dispose(); status({phase:'cancelled',code:'cancelled'});};
  options.signal?.addEventListener('abort',abort,{once:true}); life.add(() => options.signal?.removeEventListener('abort',abort));
  const ready=(async () => {
    try {
      if(options.signal?.aborted) life.dispose(); life.check(); container.append(shell); status({phase:'loading'});
      const {result,initMs,parseMs}=await parseInput(options.input,life.signal,() => new Worker(new URL('./reader.worker.js',import.meta.url),{type:'module'}),undefined,stage => diagnostic({stage}), options.maxInputBytes);
      life.check(); status({phase:'rendering'}); const started=performance.now();
      diagnostic({stage:'render_start'});
      tableControl=await renderDoc(shell,result,t,life,{...options,tableMode,onBatch:count => diagnostic({stage:'render_batch',count})}); life.check();
      tableControl.setTableMode(tableMode);
      diagnostic({stage:'layout_ready'});
      status({phase:'ready'}); return {initMs,parseMs,renderMs:performance.now()-started};
    } catch(error) {
      const reason=error instanceof ReaderError?error:new ReaderError('render');
      dispose(); status({phase:reason.code==='cancelled'?'cancelled':'error',code:reason.code,params:reason.params}); throw reason;
    }
  })();
  // A consumer may unmount before attaching its own ready handler.
  void ready.catch(() => {});
  return {ready,dispose,setTableMode};
}
