import type { Paragraph } from './doc-types';
export type Cell = { paragraphs: Paragraph[]; colSpan: number; rowSpan: number; width?: number; shade?: number; left?: number; right?: number; vertical?: 'restart' | 'cont' };
export type Table = { type: 'table'; rows: Cell[][]; columns: number[]; uncertain: boolean };
export type Block = { type: 'paragraph'; paragraph: Paragraph } | Table;
type RawRow = { cells: Paragraph[][]; meta: Paragraph };

/** Group horizontal continuations BEFORE matching vertical spans. Never discard continuation text. */
export function buildTable(rows: RawRow[]): Table {
  const boundaries = [...new Set(rows.flatMap(r => r.meta.tblw ?? []))].sort((a,b) => a-b);
  const columns = boundaries.slice(1).map((n,i) => (n-boundaries[i])/20);
  let previous = new Map<string, Cell>(), uncertain = false;
  const result = rows.map(({cells,meta}) => {
    const groups: Cell[] = []; let horizontal: Cell | undefined;
    cells.forEach((paragraphs,i) => {
      const left = meta.tblw?.[i], right = meta.tblw?.[i+1], merge = meta.tblMerge?.[i];
      const valid = left != null && right != null && right > left;
      const colSpan = valid ? Math.max(1,boundaries.indexOf(right)-boundaries.indexOf(left)) : 1;
      const width = valid ? (right-left)/20 : undefined;
      if (!valid && meta.tblw) uncertain = true;
      if (merge?.h === 'cont' && horizontal) {
        horizontal.paragraphs.push(...paragraphs); horizontal.colSpan += colSpan; horizontal.right = right;
        if (horizontal.width != null && width != null) horizontal.width += width;
        if (horizontal.vertical !== merge.v) uncertain = true;
      } else {
        if (merge?.h === 'cont') uncertain = true;
        const cell: Cell = { paragraphs, colSpan, rowSpan: 1, width, left, right, vertical: merge?.v, shade: meta.tblShd?.[i] ?? undefined };
        groups.push(cell); horizontal = merge?.h === 'start' ? cell : undefined;
      }
    });
    const next = new Map<string,Cell>(), visible: Cell[] = [];
    groups.forEach((cell,i) => {
      const key = cell.left != null && cell.right != null ? `${cell.left}:${cell.right}` : `column:${i}:${cell.colSpan}`;
      const above = previous.get(key);
      if (cell.vertical === 'cont' && above) {
        above.rowSpan++; above.paragraphs.push(...cell.paragraphs); next.set(key,above);
      } else {
        if (cell.vertical === 'cont') uncertain = true;
        visible.push(cell);
        if (cell.vertical === 'restart' || cell.vertical === 'cont') next.set(key,cell);
      }
    });
    previous = next; return visible;
  });
  return { type: 'table', rows: result, columns, uncertain };
}

export function* blocks(paragraphs: Paragraph[]): Generator<Block> {
  let rows: RawRow[] = [], cells: Paragraph[][] = [], pending: Paragraph[] = [];
  const flush = (): Table | undefined => {
    if (pending.length) cells.push(pending);
    if (cells.length) rows.push({ cells, meta: cells.at(-1)!.at(-1)! });
    const result = rows.length ? buildTable(rows) : undefined;
    rows = []; cells = []; pending = []; return result;
  };
  for (const p of paragraphs) {
    if (p.kind === 'p' && !p.inTable) {
      const table = flush(); if (table) yield table;
      yield { type: 'paragraph', paragraph: p }; continue;
    }
    pending.push(p);
    if (p.kind !== 'p') { cells.push(pending); pending = []; }
    if (p.kind === 'rowEnd') { rows.push({ cells, meta: p }); cells = []; }
  }
  const table = flush(); if (table) yield table;
}

export function tableScale(mode: 'original' | 'fit', available: number, width: number): number {
  return mode === 'fit' && Number.isFinite(available) && Number.isFinite(width) && available > 0 && width > 0 ? Math.min(1, available / width) : 1;
}
export function lineHeight(line?: number, multiple?: number): string | undefined {
  if (!line) return undefined;
  // Exact negative spacing is intentionally softened to prevent overlapping/cropped glyphs.
  return multiple ? String(Math.max(1,Math.min(6,Math.abs(line)/240))) : `max(1.2em, ${Math.min(288,Math.abs(line)/20)}pt)`;
}
export const color = (n: number) => `rgb(${n & 255},${n >> 8 & 255},${n >> 16 & 255})`;
