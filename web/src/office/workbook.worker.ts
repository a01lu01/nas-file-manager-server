import { read, utils, type WorkBook, type WorkSheet } from 'xlsx';

let book: WorkBook | undefined;

function page(sheet: WorkSheet | undefined) {
  if (!sheet?.['!ref']) return { cells: [], truncated: false };
  const range = utils.decode_range(sheet['!ref']);
  const rows = Math.min(300, range.e.r - range.s.r + 1);
  const columns = Math.min(50, range.e.c - range.s.c + 1);
  const cells = Array.from({ length: rows }, (_, y) => Array.from({ length: columns }, (_, x) => {
    const value = sheet[utils.encode_cell({ r: y + range.s.r, c: x + range.s.c })];
    return value == null ? '' : utils.format_cell(value).slice(0, 4096);
  }));
  return { cells, truncated: !!sheet['!fullref'] || rows < range.e.r - range.s.r + 1 || columns < range.e.c - range.s.c + 1 };
}

self.addEventListener('message', (message: MessageEvent<{ bytes?: ArrayBuffer; sheet?: number }>) => {
  try {
    if (message.data.bytes) {
      book = read(message.data.bytes, { type: 'array', sheetRows: 301 });
      if (!book.SheetNames.length || book.SheetNames.length > 256) throw new Error('workbook_size');
    }
    if (!book) return;
    const index = message.data.sheet ?? 0;
    const name = book.SheetNames[index];
    self.postMessage({ ...page(book.Sheets[name]), sheets: book.SheetNames, index });
  } catch {
    self.postMessage({ failed: true });
  }
});
