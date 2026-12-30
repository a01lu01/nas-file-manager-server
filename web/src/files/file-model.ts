import type { Entry, Root, Volume } from '../api';
import { volumeDirectories } from '../volume-paths';

export type FileCategory = 'all' | 'folder' | 'image' | 'video' | 'document' | 'archive';
export type EntryKind = 'folder' | 'image' | 'video' | 'audio' | 'pdf' | 'office' | 'text' | 'archive' | 'file';

export interface DirectorySummary {
  total: number;
  folders: number;
  files: number;
  totalBytes: number;
}

export interface SharedFolderCard {
  name: string;
  mountPath: string;
  root?: Root;
  isDirectRoot: boolean;
}

const IMAGE_RE = /\.(?:jpe?g|png|gif|webp|avif|bmp|svg|heic|heif|ico)$/i;
const VIDEO_RE = /\.(?:mp4|mov|m4v|webm|mkv|avi|ts|mpeg|mpg)$/i;
const AUDIO_RE = /\.(?:mp3|wav|ogg|m4a|flac|aac|opus)$/i;
const PDF_RE = /\.pdf$/i;
const OFFICE_RE = /\.(?:docx?|xlsx?|pptx?|csv|odt|ods|odp)$/i;
const TEXT_RE = /\.(?:txt|md|markdown|json|ya?ml|xml|log|ini|conf|toml|env|sh|ts|tsx|js|jsx|css|html|go|py|rs|java|c|cpp|h|sql)$/i;
const ARCHIVE_RE = /\.(?:zip|tar|gz|tgz|bz2|xz|7z|rar|dmg|iso)$/i;

/** 根据文件名与目录属性识别文件类型 */
export function classifyEntry(entry: Pick<Entry, 'name' | 'directory'>): EntryKind {
  if (entry.directory) return 'folder';
  if (IMAGE_RE.test(entry.name)) return 'image';
  if (VIDEO_RE.test(entry.name)) return 'video';
  if (AUDIO_RE.test(entry.name)) return 'audio';
  if (PDF_RE.test(entry.name)) return 'pdf';
  if (OFFICE_RE.test(entry.name)) return 'office';
  if (TEXT_RE.test(entry.name)) return 'text';
  if (ARCHIVE_RE.test(entry.name)) return 'archive';
  return 'file';
}

/** 判断条目是否匹配快速分类胶囊筛选 */
export function matchesCategory(entry: Pick<Entry, 'name' | 'directory'>, category: FileCategory): boolean {
  if (category === 'all') return true;
  const kind = classifyEntry(entry);
  if (category === 'folder') return kind === 'folder';
  if (category === 'image') return kind === 'image';
  if (category === 'video') return kind === 'video' || kind === 'audio';
  if (category === 'document') return kind === 'pdf' || kind === 'office' || kind === 'text';
  return kind === 'archive';
}

/** 非目录文件均支持点击弹出预览或信息卡片 */
export function isInlinePreviewable(entry: Pick<Entry, 'name' | 'directory'>): boolean {
  return !entry.directory;
}

/** 汇总当前已加载目录项统计信息 */
export function summarizeEntries(entries: readonly Entry[]): DirectorySummary {
  let folders = 0;
  let files = 0;
  let totalBytes = 0;
  for (const item of entries) {
    if (item.directory) {
      folders += 1;
    } else {
      files += 1;
      totalBytes += item.size;
    }
  }
  return {
    total: entries.length,
    folders,
    files,
    totalBytes,
  };
}

/** 计算存储卷顶层包含的共享文件夹数量 */
export function countVolumeFolders(volume: Volume): number {
  return volumeDirectories(volume, '.').length || volume.locations.length;
}

/** 列出指定存储卷在某挂载路径下的共享文件夹卡片元数据 */
export function listVolumeSharedFolders(
  volume: Volume,
  directory: string,
  roots: readonly Root[],
): SharedFolderCard[] {
  const rootsById = new Map(roots.map(root => [root.id, root]));
  const names = volumeDirectories(volume, directory);
  if (names.length > 0) {
    const prefix = directory === '.' ? '' : `${directory}/`;
    return names.map(name => {
      const mountPath = `${prefix}${name}`;
      const matched = volume.locations.find(
        loc => loc.path === mountPath || loc.path.startsWith(`${mountPath}/`),
      );
      return {
        name,
        mountPath,
        root: matched ? rootsById.get(matched.root_id) : undefined,
        isDirectRoot: Boolean(matched && matched.path === mountPath),
      };
    });
  }

  return volume.locations.map(loc => {
    const root = rootsById.get(loc.root_id);
    const name = loc.path || root?.label || loc.root_id;
    return {
      name,
      mountPath: loc.path || '.',
      root,
      isDirectRoot: true,
    };
  });
}

/** 按视觉宽度省略过长文件名的中间部分，保留首部字符与扩展名 */
export function truncateMiddleName(name: string, maxUnits = 22): string {
  const chars = Array.from(name);
  const unitOf = (ch: string) => (/[\u1100-\uFFFF]/.test(ch) ? 2 : 1);
  let total = 0;
  for (const ch of chars) total += unitOf(ch);
  if (total <= maxUnits) return name;

  const dot = name.lastIndexOf('.');
  const ext = dot > 0 && name.length - dot <= 8 ? name.slice(dot) : '';
  const tailTarget = ext ? Array.from(ext).reduce((acc, ch) => acc + unitOf(ch), 0) + 3 : 7;
  const budget = Math.max(8, maxUnits - 2);
  const tailBudget = Math.min(Math.floor(budget * 0.48), tailTarget);
  const headBudget = budget - tailBudget;

  let head = '';
  let headUsed = 0;
  for (const ch of chars) {
    const w = unitOf(ch);
    if (headUsed + w > headBudget) break;
    head += ch;
    headUsed += w;
  }

  let tail = '';
  let tailUsed = 0;
  for (let i = chars.length - 1; i >= 0; i -= 1) {
    const ch = chars[i];
    const w = unitOf(ch);
    if (tailUsed + w > tailBudget) break;
    tail = ch + tail;
    tailUsed += w;
  }

  return `${head}…${tail}`;
}

/** 过滤并排序文件列表（文件夹始终置前） */
export function filterAndSortEntries(
  items: readonly Entry[],
  opts: {
    query: string;
    category: FileCategory;
    sort: 'name' | 'date' | 'size';
    ascending: boolean;
    language: string;
  },
): Entry[] {
  const term = opts.query.trim().toLocaleLowerCase(opts.language);
  const collator = new Intl.Collator(opts.language, { numeric: true });
  return items
    .filter(item => {
      if (!matchesCategory(item, opts.category)) return false;
      if (!term) return true;
      return item.name.toLocaleLowerCase(opts.language).includes(term);
    })
    .sort((a, b) => {
      if (a.directory !== b.directory) return a.directory ? -1 : 1;
      const cmp =
        opts.sort === 'name'
          ? collator.compare(a.name, b.name)
          : opts.sort === 'date'
            ? a.modified_ms - b.modified_ms
            : a.size - b.size;
      return (opts.ascending ? cmp : -cmp) || collator.compare(a.name, b.name);
    });
}

export const MEDIA_VIDEO_DISPATCH_RE = /\.(?:mp4|mov)$/i;
export const MEDIA_HEIF_DISPATCH_RE = /\.(?:heic|heif)$/i;

export type MediaDispatchKind = 'video' | 'heif';
export type MediaSkipReason =
  | 'folder'
  | 'unsupported'
  | 'no_video_permission'
  | 'no_heif_permission'
  | 'output_disabled'
  | 'no_presets';

export interface MediaDispatchItem {
  entry: Entry;
  kind: MediaDispatchKind;
}

export interface MediaSkippedItem {
  entry: Entry;
  reason: MediaSkipReason;
}

/** 判断单个文件条目是否可作为当前目录权限下的媒体任务候选。 */
export function isMediaDispatchCandidate(
  entry: Pick<Entry, 'name' | 'directory'>,
  opts: { canVideo: boolean; canHeif: boolean },
): boolean {
  if (entry.directory) return false;
  if (opts.canVideo && MEDIA_VIDEO_DISPATCH_RE.test(entry.name)) return true;
  if (opts.canHeif && MEDIA_HEIF_DISPATCH_RE.test(entry.name)) return true;
  return false;
}

/** 将所选条目分类为视频压缩、图片转 JPEG 以及被跳过项（含明确跳过原因）。 */
export function classifyMediaDispatchEntries(
  entries: readonly Entry[],
  opts: {
    canVideo: boolean;
    canHeif: boolean;
    outputEnabled: boolean;
    hasPresets: boolean;
  },
): {
  dispatchable: MediaDispatchItem[];
  videos: MediaDispatchItem[];
  images: MediaDispatchItem[];
  skipped: MediaSkippedItem[];
} {
  const dispatchable: MediaDispatchItem[] = [];
  const videos: MediaDispatchItem[] = [];
  const images: MediaDispatchItem[] = [];
  const skipped: MediaSkippedItem[] = [];

  for (const entry of entries) {
    if (entry.directory) {
      skipped.push({ entry, reason: 'folder' });
      continue;
    }
    if (MEDIA_VIDEO_DISPATCH_RE.test(entry.name)) {
      if (!opts.canVideo) {
        skipped.push({ entry, reason: 'no_video_permission' });
      } else if (!opts.outputEnabled) {
        skipped.push({ entry, reason: 'output_disabled' });
      } else if (!opts.hasPresets) {
        skipped.push({ entry, reason: 'no_presets' });
      } else {
        const item: MediaDispatchItem = { entry, kind: 'video' };
        videos.push(item);
        dispatchable.push(item);
      }
      continue;
    }
    if (MEDIA_HEIF_DISPATCH_RE.test(entry.name)) {
      if (!opts.canHeif) {
        skipped.push({ entry, reason: 'no_heif_permission' });
      } else {
        const item: MediaDispatchItem = { entry, kind: 'heif' };
        images.push(item);
        dispatchable.push(item);
      }
      continue;
    }
    skipped.push({ entry, reason: 'unsupported' });
  }

  return { dispatchable, videos, images, skipped };
}

