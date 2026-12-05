export const STORY_NAMES = {
  body: '正文', headers: '页眉与页脚', footnotes: '脚注', endnotes: '尾注',
  annotations: '批注', textboxes: '文本框', headerTextboxes: '页眉文本框',
} as const;
export type StoryKey = keyof typeof STORY_NAMES;
export type ImageData = { mime: 'image/png' | 'image/jpeg'; bytes: Uint8Array; width?: number; height?: number };
export type Run = {
  text?: string; b?: boolean; i?: boolean; u?: boolean; strike?: boolean;
  size?: number; font?: string; color?: number; va?: 'super' | 'sub';
  imageIndex?: number; reference?: { code: string; index?: number };
  highlight?: number; spacing?: number; uStyle?: 'solid' | 'double' | 'dotted' | 'dashed' | 'wavy';
};
export type Paragraph = {
  kind: 'p' | 'cell' | 'rowEnd'; runs: Run[]; align: number; inTable?: boolean; tableDepth?: number;
  marker?: string; level?: number;
  pp?: { indL?: number; indR?: number; ind1?: number; spB?: number; spA?: number; line?: number; lineMult?: number; shd?: number; borders?: Partial<Record<'top' | 'right' | 'bottom' | 'left', Border>> };
  tblw?: number[]; tblShd?: Array<number | null>;
  tblMerge?: Array<{ h?: 'start' | 'cont'; v?: 'restart' | 'cont' }>;
};
export type Border = { color: number; width: number; style: 'solid' | 'double' | 'dotted' | 'dashed' };
export type Notice = { code: string; params?: Record<string, string | number> };
export type DocResult = {
  stories: Array<{ key: StoryKey; text: string; paragraphs: Paragraph[] }>;
  images: ImageData[]; warnings: Notice[];
};
export const PARSE_TIMEOUT_MS = 30_000;
export const MAX_OUTPUT_BYTES = 100 * 1024 * 1024;
export type ReaderErrorCode = 'unsupported' | 'invalid' | 'limit' | 'timeout' | 'cancelled' | 'worker' | 'render';
export const READER_ERRORS: Record<ReaderErrorCode, string> = {
  unsupported: '无法解析此 DOC：可能加密、版本过旧或包含尚不支持的结构。不会自动回退到字节扫描。',
  invalid: 'DOC 文件结构损坏或不完整，已停止解析。',
  limit: '文档结构或展开内容超过安全上限，已停止解析；未显示截断内容。',
  timeout: '解析超过 30 秒，已终止本次任务。可以换一个文件或重新选择方案。',
  cancelled: '本次解析已取消。', worker: '浏览器解析任务未能启动或意外退出，请重试。', render: '文档显示失败，请重试。',
};
export class ReaderError extends Error {
  constructor(readonly code: ReaderErrorCode, readonly params: Record<string, string | number> = {}) { super(code); this.name = 'DocPreviewError'; }
}
