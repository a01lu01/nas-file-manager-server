export interface Root {
  id: string;
  label: string;
  read_only: boolean;
  permissions: string[];
  capabilities?: string[];
  monitoring?: boolean;
  video_sharing?: boolean;
  video_publishing?: boolean;
}
export interface VolumeLocation { root_id: string; path: string; directory?: string }
export interface Volume { id: string; label: string; locations: VolumeLocation[] }
export interface FileLocations { roots: Root[]; volumes?: Volume[] }
export interface Entry { name: string; directory: boolean; size: number; modified_ms: number; version: string }
export interface FileVideoBinding { video_id: string; mapping_revision: number; current: boolean; published: boolean }
export interface Listing { items: Entry[]; more: boolean; next_after: string; video_mappings?: Record<string, FileVideoBinding> }
export interface ShareLink {
  id: string; url: string; expires_ms: number;
  access_mode?: ShareAccessMode; passcode_required?: boolean; allow_download?: boolean;
}
export interface FileShareChoice {
  video_id: string;
  path: string;
  mapping_revision: number;
  source_ready: boolean;
  current: boolean;
  bound: boolean;
  published: boolean;
  encoding_check_id?: string;
  using_encoding?: boolean;
  share?: ShareLink;
}
export type ShareKind = 'video' | 'folder' | 'image' | 'office' | 'file';
export const shareOffice = /\.(?:docx?|xlsx?|pptx?)$/i;
export const shareImage = /\.(?:jpe?g|png|gif|webp|avif)$/i;
export function shareRevokeEndpoint(kind: ShareKind, videoID?: string) {
  return kind === 'video' ? 'videos/' + videoID + '/share/revoke' : (kind === 'office' || kind === 'file' ? 'image' : kind) + '-shares/revoke';
}
export interface FileShareOptions { kind: ShareKind; choices?: FileShareChoice[]; share?: ShareLink }
export interface SharedFile extends ShareLink { kind: ShareKind; reused?: boolean; video_id?: string; mapping_revision?: number }
export type ShareAccessMode = 'anonymous' | 'registered' | 'account';
export interface ManagedShare {
  id: string;
  kind: ShareKind;
  status: 'active' | 'expired' | 'revoked';
  root_id: string;
  video_id?: string;
  name?: string;
  path?: string;
  url?: string;
  created_ms: number;
  expires_ms: number;
  access_mode?: ShareAccessMode;
  passcode_required?: boolean;
  allow_download?: boolean;
}
export interface ManagedSharePage { items: ManagedShare[]; next_after?: string }
export interface Job {
  task_number?: string;
  id: string; kind: 'copy' | 'move' | 'delete' | 'acl' | 'heif_export' | 'media_place' | 'media_cleanup'; state: string; error_code?: string; updated_ms: number;
  confirmed_items: number; confirmed_bytes: number;
  request: { root_id: string; source_path: string; target_parent?: string; target_name?: string; retain_hours?: number };
  result?: { phase?: string; target_path?: string; target_identity?: string; target_version?: string; active_bytes?: number; active_size?: number };
}
export interface Upload {
  task_number?: string;
  id: string; root_id: string; path: string; expected_size: number; received_bytes?: number;
  state: string; error_code?: string; final_path?: string; updated_ms: number;
}
export interface TaskActivity {
  task_number?: string;
  id: string;
  kind: 'copy' | 'move' | 'delete' | 'acl' | 'upload' | 'upload_finalize' | 'protocol_upload' |
    'media_verification' | 'media_encoding' | 'gallery_scan' | 'gallery_image' | 'monitor_scan' |
    'upload_cleanup' | 'heif_export' | 'media_place' | 'media_cleanup';
  state: string;
  label?: string;
  path?: string;
  protocol?: 'smb' | 'webdav';
  error_code?: string;
  cleanup_error_code?: string;
  expected_size?: number;
  scanned_entries?: number;
  updated_ms: number;
  other_account?: boolean;
}
export interface VideoMapping {
  id: string;
  asset_id: string;
  root_id: string;
  path?: string;
  state: 'tracked' | 'location_pending' | 'needs_verification' | 'missing';
  reason?: string;
  mapping_revision: number;
  size_bytes?: number;
  media_type?: string;
  created_ms: number;
  updated_ms: number;
  media_verification: 'unverified' | 'header_only';
  published: boolean;
  can_verify: boolean;
  can_manage_replacement?: boolean;
  can_manage_publication?: boolean;
}
export interface VideoPublication {
  mapping_revision: number;
  published?: "original" | "encoded";
  can_publish: boolean;
  can_share: boolean;
  encoding_check_id?: string;
  share: { id: string; url: string; expires_ms: number } | null;
}
export interface VideoReplacement {
  id: string;
  state: 'pending_media_check' | 'kept_current';
  stale_mapping: boolean;
  output_path?: string;
  output_size_bytes?: number;
  created_ms: number;
  decided_ms?: number;
  can_reopen?: boolean;
}
export interface VideoReplacementDetail {
  mapping_revision: number;
  source_path: string;
  source_ready?: boolean;
  replacement: VideoReplacement | null;
}
export class APIError extends Error {
  constructor(public code: string) { super(code); }
}

export const API_PREFIX = './api/v1/';

export async function request<T>(endpoint: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set('X-NFM-Request', '1');
  if (init.body && typeof init.body === 'string') headers.set('Content-Type', 'application/json');
  let response: Response;
  try {
    response = await fetch(API_PREFIX + endpoint, { ...init, headers, credentials: 'same-origin', redirect: 'error' });
  } catch (error) {
    if (init.signal?.aborted) throw error;
    throw new APIError('network_error');
  }
  if (!response.ok) {
    let code = 'storage_failure';
    try { const value = await response.json(); if (typeof value.error?.code === 'string') code = value.error.code; } catch { /* Proxy errors may have no JSON body. */ }
    if (response.status === 401 && endpoint !== 'session') window.dispatchEvent(new Event('nfm:session-expired'));
    throw new APIError(code);
  }
  return response.json() as Promise<T>;
}

export function post<T>(endpoint: string, body: unknown, signal?: AbortSignal, key?: string) {
  return request<T>(endpoint, { method: 'POST', body: JSON.stringify(body), signal, headers: key ? { 'Idempotency-Key': key } : undefined });
}
export function query(values: Record<string, string>) { return new URLSearchParams(values).toString(); }
export function join(parent: string, name: string) { return parent === '.' ? name : `${parent}/${name}`; }
export function parentOf(path: string) { const index = path.lastIndexOf('/'); return index < 0 ? '.' : path.slice(0, index); }
export function fileURL(root: string, path: string, version: string) { return `./api/v1/files/content?${query({ root, path, version })}`; }
export function reason(error: unknown) { return error instanceof APIError ? error.code : 'network_error'; }
export function bytes(value: number) {
  if (value < 1024) return `${value} B`;
  const units = ['KiB', 'MiB', 'GiB', 'TiB'];
  let scaled = value / 1024, unit = 0;
  while (scaled >= 1024 && unit < units.length - 1) { scaled /= 1024; unit++; }
  return `${scaled.toFixed(scaled >= 10 ? 0 : 1)} ${units[unit]}`;
}

export interface UploadSource { file: File; key: string; id?: string }

// A retry retains the same File object and idempotency key. Browser reloads
// never append an unverified replacement file to an existing partial upload.
export async function uploadSources(sources: UploadSource[], root: string, directory: string, signal: AbortSignal,
  onProgress: (name: string, sent: number, total: number) => void) {
  for (const source of sources) {
    if (signal.aborted) throw signal.reason;
    let upload: Upload;
    if (source.id) upload = await request<Upload>(`uploads/${source.id}`, { signal });
    else {
      upload = await post<Upload>('uploads', { root_id: root, path: join(directory, source.file.name), size_bytes: source.file.size }, signal, source.key);
      source.id = upload.id;
    }
    if (upload.state === 'completed') continue;
    if (['cancelled', 'failed', 'needs_verification', 'cancelling'].includes(upload.state)) throw new APIError(upload.error_code || 'upload_result_uncertain');
    let offset = upload.received_bytes ?? 0;
    if (offset < 0 || offset > source.file.size) throw new APIError('upload_result_uncertain');
    onProgress(source.file.name, offset, source.file.size);
    while (offset < source.file.size) {
      const chunk = source.file.slice(offset, Math.min(offset + 1024 * 1024, source.file.size));
      upload = await request<Upload>(`uploads/${upload.id}/content?offset=${offset}`, { method: 'PUT', body: chunk, signal });
      const next = upload.received_bytes;
      if (next === undefined || next <= offset || next > source.file.size) throw new APIError('upload_result_uncertain');
      offset = next;
      onProgress(source.file.name, offset, source.file.size);
    }
    await post(`uploads/${upload.id}/complete`, {}, signal);
  }
}
