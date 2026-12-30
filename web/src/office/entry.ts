import { assertOfficeArchiveUnpackedBudget, assertOleCompoundBudget, checkOfficeRead } from './archive-budget';
import { PreviewReadError, readOffice, sharedDocumentSource } from './read';
import './style.css';

const language = /^(?:zh-Hant|zh-HK|zh-TW)/i.test(navigator.language) ? 'zh-HK'
  : /^zh/i.test(navigator.language) ? 'zh-CN' : 'en';
const strings = {
  en: { loading: 'Opening document…', unavailable: 'This document could not be previewed. Check the link, format, or document password.', too_large: 'This document exceeds the preview size limit.', sheet: 'Worksheet', truncated: 'Showing the first 300 rows and 50 columns.', legacy: 'Text preview. Original slide layouts may differ.' },
  'zh-CN': { loading: '正在打开文档…', unavailable: '无法预览此文档，请检查链接、文件格式或文档密码。', too_large: '此文档超过预览大小限制。', sheet: '工作表', truncated: '仅显示前 300 行、50 列。', legacy: '当前为文字预览，幻灯片版式可能不同。' },
  'zh-HK': { loading: '正在開啟文件…', unavailable: '無法預覽此文件，請檢查連結、檔案格式或文件密碼。', too_large: '此文件超出預覽大小限制。', sheet: '工作表', truncated: '只顯示前 300 列、50 欄。', legacy: '現為文字預覽，投影片版面或有差異。' },
}[language];
document.documentElement.lang = language;

const status = document.querySelector<HTMLElement>('#status')!;
const host = document.querySelector<HTMLElement>('#preview')!;
let controller: AbortController | undefined;

async function documentFrame(signal: AbortSignal, title: string) {
  const frame = document.createElement('iframe');
  frame.title = title;
  frame.sandbox.add('allow-same-origin');
  frame.srcdoc = `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data: blob:; font-src data: blob:; form-action 'none'; base-uri 'none'">
<style>body{margin:0;min-width:0} .docx-wrapper{overflow:auto;align-items:flex-start!important} *{box-sizing:border-box}</style><main></main>`;
  await new Promise<void>((resolve, reject) => {
    const aborted = () => reject(new DOMException('Preview canceled', 'AbortError'));
    signal.addEventListener('abort', aborted, { once: true });
    frame.addEventListener('load', () => {
      signal.removeEventListener('abort', aborted);
      resolve();
    }, { once: true });
    host.replaceChildren(frame);
  });
  checkOfficeRead(signal);
  const page = frame.contentDocument;
  if (!page) throw new PreviewReadError('unavailable');
  page.addEventListener('click', event => {
    if (event.composedPath().some(node => (node as Element).localName === 'a')) event.preventDefault();
  });
  return page.querySelector<HTMLElement>('main')!;
}

async function renderDocx(buffer: ArrayBuffer, signal: AbortSignal) {
  const [{ renderAsync }] = await Promise.all([import('docx-preview'), assertOfficeArchiveUnpackedBudget(buffer, signal)]);
  const detached = document.implementation.createHTMLDocument();
  const body = detached.createElement('div'), style = detached.createElement('div');
  await renderAsync(buffer, body, style, { className: 'docx', inWrapper: true, breakPages: true, useBase64URL: true, renderAltChunks: false });
  checkOfficeRead(signal);
  const { sanitizeDocx } = await import('./sanitize-docx');
  sanitizeDocx(body, style);
  const frame = await documentFrame(signal, 'DOCX');
  frame.append(...style.childNodes, ...body.childNodes);
  const wrapper = frame.querySelector<HTMLElement>('.docx-wrapper');
  const view = frame.ownerDocument.defaultView;
  if (!wrapper || !view?.ResizeObserver) return;
  function fit() {
    if (!wrapper || !view) return;
    const page = wrapper.querySelector<HTMLElement>('.docx');
    if (!page) return;
    wrapper.style.zoom = String(Math.min(1, view.innerWidth / Math.max(1, page.offsetWidth + 32)));
  }
  const observer = new view.ResizeObserver(fit);
  observer.observe(frame.ownerDocument.documentElement);
  signal.addEventListener('abort', () => observer.disconnect(), { once: true });
  fit();
}

async function renderSlides(buffer: ArrayBuffer, signal: AbortSignal) {
  const [{ PptxViewer }] = await Promise.all([import('@aiden0z/pptx-renderer'), assertOfficeArchiveUnpackedBudget(buffer, signal)]);
  const frame = await documentFrame(signal, 'PPTX');
  const viewer = await PptxViewer.open(buffer, frame, {
    renderMode: 'list', lazySlides: true, lazyMedia: true,
    listOptions: { windowed: true, initialSlides: 2, batchSize: 3, showSlideLabels: true },
  });
  if (signal.aborted) { viewer.destroy(); checkOfficeRead(signal); }
  signal.addEventListener('abort', () => viewer.destroy(), { once: true });
}

function renderWorkbook(buffer: ArrayBuffer, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const worker = new Worker(new URL('./workbook.worker.ts', import.meta.url), { type: 'module' });
    const close = () => { worker.terminate(); reject(new DOMException('Preview canceled', 'AbortError')); };
    signal.addEventListener('abort', close, { once: true });
    const select = document.createElement('select');
    select.setAttribute('aria-label', strings.sheet);
    const grid = document.createElement('div');
    grid.className = 'grid';
    select.onchange = () => worker.postMessage({ sheet: Number(select.value) });
    host.replaceChildren(select, grid);
    const failed = () => { worker.terminate(); reject(new PreviewReadError('unavailable')); };
    worker.onerror = failed;
    worker.onmessage = ({ data }: MessageEvent<{ sheets: string[]; index: number; cells: string[][]; truncated: boolean; failed?: boolean }>) => {
      if (signal.aborted) return;
      if (data.failed) { failed(); return; }
      if (!select.options.length) {
        data.sheets.forEach((title, index) => select.add(new Option(title, String(index))));
      }
      if (data.index !== Number(select.value)) return;
      const table = document.createElement('table'), body = table.createTBody();
      for (const values of data.cells) {
        const row = body.insertRow();
        for (const value of values) row.insertCell().textContent = value;
      }
      const note = document.createElement('p');
      note.textContent = data.truncated ? strings.truncated : '';
      grid.replaceChildren(note, table);
      resolve();
    };
    worker.postMessage({ bytes: buffer }, [buffer]);
  });
}

async function start() {
  const input = sharedDocumentSource(location.hash.slice(1), new URL(location.href));
  if (!input) { status.textContent = strings.unavailable; return; }
  controller?.abort();
  const operation = new AbortController();
  controller = operation;
  const signal = operation.signal;
  status.textContent = strings.loading;
  const timer = setTimeout(() => {
    if (!signal.aborted) {
      operation.abort();
      host.replaceChildren();
      status.textContent = strings.unavailable;
    }
  }, 30000);
  try {
    const blob = await readOffice(input.source, signal);
    if (input.format === 'doc') {
      const [{ mountDocPreview }] = await Promise.all([import('@nfm/doc-preview'), import('@nfm/doc-preview/style.css')]);
      checkOfficeRead(signal);
      const preview = mountDocPreview(host, { input: blob, locale: language, signal, tableMode: 'fit', tableControls: true });
      await preview.ready;
    } else {
      const buffer = await blob.arrayBuffer();
      if (input.format === 'docx') await renderDocx(buffer, signal);
      else if (input.format === 'pptx') await renderSlides(buffer, signal);
      else if (input.format === 'ppt') {
        assertOleCompoundBudget(buffer);
        const { extractLegacyOfficeText } = await import('./legacy-doc');
        checkOfficeRead(signal);
        const extracted = extractLegacyOfficeText(buffer);
        if (!extracted.paragraphs.length) throw new PreviewReadError('unavailable');
        const note = document.createElement('p'), text = document.createElement('pre');
        note.textContent = strings.legacy;
        text.textContent = extracted.paragraphs.join('\n\n');
        host.replaceChildren(note, text);
      } else {
        if (input.format === 'xlsx') await assertOfficeArchiveUnpackedBudget(buffer, signal);
        else assertOleCompoundBudget(buffer);
        checkOfficeRead(signal);
        await renderWorkbook(buffer, signal);
      }
    }
    if (!signal.aborted) status.textContent = '';
  } catch (error) {
    if (!signal.aborted) {
      operation.abort();
      host.replaceChildren();
      status.textContent = error instanceof PreviewReadError ? strings[error.reason] : strings.unavailable;
    }
  } finally {
    clearTimeout(timer);
  }
}

addEventListener('pagehide', () => { controller?.abort(); host.replaceChildren(); });
addEventListener('pageshow', event => { if (event.persisted) void start(); });
void start();
