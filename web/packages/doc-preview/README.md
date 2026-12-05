# DOC 结构化预览模块（E 实验版）

纯浏览器、只读、本地解析；零运行时第三方依赖。不获取 NAS 地址、不下载文档、不认证、不写缓存、不打开外部链接。不执行宏、解析器 HTML 或任意文档 CSS。

## 接入

将本目录复制到宿主项目，运行 `npm install`、`npm run build`，再通过 `file:` 依赖使用。也可以在本目录构建后运行 `npm pack`，安装该归档。构建需要 Node、TypeScript 5.8.3、esbuild 0.25.12；运行时不需要它们。

```ts
import { mountDocPreview, DocPreviewError } from '@nfm/doc-preview';
import '@nfm/doc-preview/style.css';

const controller = new AbortController();
const preview = mountDocPreview(container, {
  input: fileOrBuffer, // Blob/File 或 ArrayBuffer，不接受 URL
  locale: 'zh-HK',   // zh-CN（默认）/ zh-HK / en
  signal: controller.signal,
  onStatus: status => console.log(status.phase),
  onWarning: warning => console.log(warning.code),
  translate: (code, params) => undefined, // 返回 undefined 使用默认文案
  // onImage: ({url,index,alt,signal}) => hostViewer(...), // 可选，接管图片查看
});
try {
  const { initMs, parseMs, renderMs } = await preview.ready;
} catch (error) {
  if (error instanceof DocPreviewError && error.code !== 'cancelled') {
    // 宿主按稳定原因码翻译或显示 PreviewUnavailable。
  }
}
// 换文件、关闭或卸载：这两个操作均可重复调用。
controller.abort();
preview.dispose();
```

容器需有确定高度（例如 `height: 70vh`）。模块只增加自己的子节点，销毁时不删除宿主其他内容。CSS 限定在 `.nfm-doc-preview`，不修改全局样式。不同文档必须先销毁旧 handle，再挂载新 handle；ready 完成不代表图片全部解码。

包输出浏览器 ESM `dist/index.js`、相邻 `dist/reader.worker.js`、`dist/style.css` 及 `dist/types/`。Worker URL 相对模块定位；Vite 消费者会将其生成独立资源，无须额外 CommonJS 配置。不能只复制 index.js 而遗漏 Worker/CSS。原生 ESM 使用时同样保留相邻资源路径。

## 状态、错误、资源所有权

- 状态：`loading / rendering / ready / cancelled / error`；错误为 `code + params`，不传底层异常原文。
- 错误码：`unsupported / invalid / limit / timeout / cancelled / worker / render`。
- 警告：`imageSkipped / imagePosition / complexTable`，正文内显示并经 `onWarning` 返回。
- 宿主 ArrayBuffer 会复制后发送，不被 detach；Blob 生成的内部缓冲区才转移。Worker 结果中的独立图片缓冲区转移到主线程，随后创建本地 Blob URL。
- 30 秒解析预算包含 Worker 初始化及 Blob 读取；到时终止 Worker。Blob.arrayBuffer 本身不支持中途取消，迟到结果不会发送给 Worker，也不会显示。
- 每 100 个显示单元让出主线程；包括表格行、单元格段落及单段中的 runs。取消会停止剩余显示任务。
- dispose 终止解析、清理定时器、事件监听、ResizeObserver、动画帧、DOM 与图片 URL；已完成模型不进入全局缓存。
- `onImage` 获得的 URL 归模块所有，仅在该挂载存活期间有效。宿主须监听 signal 关闭自己的查看层，不应重复解析或自行撤销模块 URL。

## 能力与限制

补充行距、高亮、字间距、下划线、段落底色/边框；以明确的单元格归属组合多段内容，先横向后纵向合并并保留合并文字。已知列宽保持不变；适配模式整体缩放，不修改列宽或重新解析。原字体声明加系统回退，不带字体包。绝对/负行距会放宽到可读行高，不恢复可能裁字的“精确”行距。

不承诺原始分页、复杂浮动环绕、嵌套表格完整还原或 WMF/EMF 转换。图片位置仍是上游顺序推测，未关联图片置于文末。复杂合并无法确认时保留文字并提示，不静默忽略。

保留 50 MiB 输入、100 MiB 估算输出、100 万字符、10 万 runs/pieces、256 张图片、每图 1600 万像素/边长 16384 上限。输出预算不是浏览器总内存上限。

## 可审计来源

上游 JSDoc：`https://github.com/Alpaq92/JSDoc`，提交 `821695a884e0c0bb8592a635d9524bb3e116cd67`，0BSD，许可证位于 `src/vendor/jsdoc/LICENSE`。本包只编译读取代码。

`provenance/e-reader.patch` 是完整源码差异；`e-reader.json` 保存原文件、生成器、补丁、生成文件 SHA-256。`scripts/patch-reader.mjs` 在本实验仓库内可重新生成；复制包后的普通构建不需要它或 D 的源码。`d-baseline.json` 用于确认原 D/A 未被修改。

本模块尚未进入正式 App。移动 WebView 的兼容性、真实文档视觉与触控仍待后续验收。
