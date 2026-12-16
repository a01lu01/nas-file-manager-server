import { appPermissions, type AppPermission } from './api-center-model';

export interface ApiRoot {
  id: string;
  label: string;
  locations?: { volume: string; path: string; directory: string }[];
  mounted?: boolean;
  catalog_only?: boolean;
  read_only?: boolean;
  available?: boolean;
  sharing_enabled?: boolean;
  permissions?: string[];
  capabilities?: string[];
}
export interface Grant { root_id: string; permissions: string[] }
export interface Application { id: string; label: string; enabled: boolean; show_mounts?: boolean; managed: boolean; grants: Grant[] | null }
export interface Registry {
  applications: Application[];
  roots: ApiRoot[];
  browse_only?: ApiRoot[];
  account_operations?: Record<string, string[]>;
  revision: string;
  version: string;
  build: string;
  instance_id: string;
}

export function rootTitle(root: ApiRoot) {
  const paths = root.locations?.map(l => [l.volume.replace(/\/$/, ''), l.path].filter(Boolean).join('/') +
    (l.directory ? ' ↔ ' + l.directory : '')) ?? [];
  if (root.mounted && paths.length) return paths.join(' · ');
  return [...paths, root.label !== root.id && root.label, root.id].filter(Boolean).join(' · ');
}

export function grantOptions(root: ApiRoot): readonly AppPermission[] {
  return root.mounted ? ['list', 'read', 'upload'] : appPermissions;
}

export function grantIssue(root: ApiRoot | undefined, permissions: string[]) {
  if (!root || root.available === false) return 'apiUnavailableRoot';
  if (permissions.some(permission => !grantOptions(root).includes(permission as AppPermission))) return 'apiUnsupportedGrant';
  if (root.read_only && permissions.some(p => ['copy', 'delete', 'upload'].includes(p))) return 'apiReadOnly';
  if (permissions.some(p => ['copy', 'delete'].includes(p)) && !permissions.includes('jobs')) return 'apiJobsDependency';
  if (permissions.includes('video_share')) {
    if (!root.sharing_enabled) return 'apiSharingOff';
    if (!permissions.includes('list') || !permissions.includes('read')) return 'apiShareGrantHint';
  }
  return '';
}

export function rights(app: Application, id: string) {
  return app.grants?.find(g => g.root_id === id)?.permissions ?? [];
}

export type Change = { field: string; before: string; local: string; remote: string; chooseLocal: (draft: Application) => Application };

// Review server changes one field at a time. A permission set is one field:
// accepting an unrelated label edit must never reinstate a revoked permission.
export function reviewDraft(before: Application, local: Application, remote?: Application) {
  if (!remote?.managed || remote.id !== before.id) return undefined;
  const changes: Change[] = [];
  const merged = { ...local };
  for (const field of ['label', 'enabled', 'show_mounts'] as const) {
    if (before[field] === remote[field] || local[field] === remote[field]) continue;
    changes.push({ field, before: String(before[field]), local: String(local[field]), remote: String(remote[field]),
      chooseLocal: draft => ({ ...draft, [field]: local[field] }) });
    Object.assign(merged, { [field]: remote[field] });
  }
  const ids = new Set([before, remote].flatMap(a => a.grants?.map(g => g.root_id) ?? []));
  for (const id of ids) {
    const [old, mine, next] = [before, local, remote].map(a => [...rights(a, id)].sort().join(', '));
    if (old === next || mine === next) continue;
    const replace = (draft: Application, from: Application) => [
      ...(draft.grants ?? []).filter(g => g.root_id !== id), ...(from.grants ?? []).filter(g => g.root_id === id),
    ];
    changes.push({ field: 'root · ' + id, before: old, local: mine, remote: next,
      chooseLocal: draft => ({ ...draft, grants: replace(draft, local) }) });
    merged.grants = replace(merged, remote);
  }
  return { changes, merged };
}
