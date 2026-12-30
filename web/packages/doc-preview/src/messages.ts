export type Locale = 'zh-CN' | 'zh-HK' | 'en';
export const messages = {
  'zh-CN': {
    loading: '正在解析 DOC…', rendering: '正在显示文档…', ready: '文档已就绪',
    unsupported: '不支持此 DOC 的结构或加密方式。', invalid: 'DOC 文件损坏或格式无效。', limit: '文档超过安全处理上限。', timeout: '解析超过 30 秒，请重试或使用其他方式打开。', cancelled: '已取消', worker: '解析任务未能启动或意外退出。', render: '文档显示失败，请重试。',
    notice: '结构化阅读，不恢复原始分页。字体替代可能改变换行；不支持复杂环绕及 WMF／EMF。修订按接受全部修订显示。',
    imagePosition: '图片位置由顺序推测，可能不准确；未关联图片列于文末。', imageSkipped: '部分图片损坏或超过安全上限，未显示。', complexTable: '部分表格结构无法可靠恢复，已保留文字并简化显示。',
    body: '正文', headers: '页眉与页脚', footnotes: '脚注', endnotes: '尾注', annotations: '批注', textboxes: '文本框', headerTextboxes: '页眉文本框',
    tableMode: '表格查看方式', original: '原列宽', fit: '适配宽度', table: '表格，可横向滚动', unlinked: '提取图片（未确定正文位置）', image: '图片 {index}', imageFailed: '图片无法解码',
    viewer: '图片查看', close: '关闭图片', fitImage: '适配', originalImage: '原始尺寸', zoomIn: '放大', zoomOut: '缩小', pan: '放大后可拖动图片，或使用方向键平移',
  },
  'zh-HK': {
    loading: '正在解析 DOC…', rendering: '正在顯示文件…', ready: '文件已就緒',
    unsupported: '不支援此 DOC 的結構或加密方式。', invalid: 'DOC 檔案損毀或格式無效。', limit: '文件超出安全處理上限。', timeout: '解析超過 30 秒，請重試或使用其他方式開啟。', cancelled: '已取消', worker: '解析工作未能啟動或意外結束。', render: '文件顯示失敗，請重試。',
    notice: '結構化閱讀，不還原原始分頁。替代字型可能改變換行；不支援複雜文繞圖及 WMF／EMF。修訂按接受全部修訂顯示。',
    imagePosition: '圖片位置按順序推測，可能不準確；未關聯圖片列於文末。', imageSkipped: '部分圖片損毀或超出安全上限，未能顯示。', complexTable: '部分表格結構無法可靠還原，已保留文字並簡化顯示。',
    body: '正文', headers: '頁首及頁尾', footnotes: '註腳', endnotes: '章節附註', annotations: '註解', textboxes: '文字方塊', headerTextboxes: '頁首文字方塊',
    tableMode: '表格檢視方式', original: '原欄寬', fit: '配合寬度', table: '表格，可橫向捲動', unlinked: '擷取圖片（未確定正文位置）', image: '圖片 {index}', imageFailed: '圖片無法解碼',
    viewer: '圖片檢視', close: '關閉圖片', fitImage: '配合視窗', originalImage: '原始尺寸', zoomIn: '放大', zoomOut: '縮小', pan: '放大後可拖動圖片，或使用方向鍵平移',
  },
  en: {
    loading: 'Parsing DOC…', rendering: 'Rendering document…', ready: 'Document ready',
    unsupported: 'This DOC structure or encryption is not supported.', invalid: 'The DOC file is damaged or invalid.', limit: 'The document exceeds safe processing limits.', timeout: 'Parsing exceeded 30 seconds. Retry or open another way.', cancelled: 'Cancelled', worker: 'The parser could not start or stopped unexpectedly.', render: 'Could not display the document. Please retry.',
    notice: 'Structured reading, not original pagination. Font substitution may change wrapping. Complex floating layouts and WMF/EMF are not supported. All tracked changes are accepted for display.',
    imagePosition: 'Image positions are inferred from order and may be inaccurate. Unlinked images appear at the end.', imageSkipped: 'Some images are damaged or exceed safety limits and were not displayed.', complexTable: 'Some table structures could not be restored reliably. Text is retained in a simplified layout.',
    body: 'Body', headers: 'Headers and footers', footnotes: 'Footnotes', endnotes: 'Endnotes', annotations: 'Comments', textboxes: 'Text boxes', headerTextboxes: 'Header text boxes',
    tableMode: 'Table layout', original: 'Original columns', fit: 'Fit width', table: 'Table; scroll horizontally', unlinked: 'Extracted images (position unknown)', image: 'Image {index}', imageFailed: 'Image could not be decoded',
    viewer: 'Image viewer', close: 'Close image', fitImage: 'Fit', originalImage: 'Original size', zoomIn: 'Zoom in', zoomOut: 'Zoom out', pan: 'Drag a zoomed image or use arrow keys to pan',
  },
} satisfies Record<Locale, Record<string,string>>;
export type MessageKey = keyof typeof messages.en;
export type Translate = (code: string, params?: Record<string,string | number>) => string;
export function translator(locale: Locale = 'zh-CN', override?: (code: string, params?: Record<string,string | number>) => string | undefined): Translate {
  return (code, params) => {
    const text = override?.(code,params) ?? messages[locale]?.[code as MessageKey] ?? messages.en[code as MessageKey] ?? messages.en.render;
    return text.replace(/\{(\w+)\}/g, (all, key) => String(params?.[key] ?? all));
  };
}
