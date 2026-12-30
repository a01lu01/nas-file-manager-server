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
export interface MountPolicy { permissions: string[]; overrides: Grant[] }
export interface Application { mount_policy?: MountPolicy; id: string; label: string; enabled: boolean; show_mounts?: boolean; managed: boolean; grants: Grant[] | null; account_operations?: string[]; nas_status_read?: boolean }
export interface Registry {
  applications: Application[];
  roots: ApiRoot[];
  browse_only?: ApiRoot[];
  account_operations?: Record<string, string[]>;
  account_management_enabled?: boolean;
  allowed_account_operations?: string[];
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
  return root.mounted ? appPermissions : appPermissions.filter(item => item !== 'move');
}

export function grantIssue(root: ApiRoot | undefined, permissions: string[]) {
  if (!root || root.available === false) return 'apiUnavailableRoot';
  if (permissions.some(permission => !grantOptions(root).includes(permission as AppPermission))) return 'apiUnsupportedGrant';
  if (root.read_only && permissions.some(p => ['copy', 'move', 'delete', 'upload'].includes(p))) return 'apiReadOnly';
  if (permissions.some(p => ['copy', 'move', 'delete'].includes(p)) && !permissions.includes('jobs')) return 'apiJobsDependency';
  if (permissions.includes('training_progress') && !permissions.includes('training_read')) return 'apiTrainingDependency';
  if (permissions.some(item => ['video_share', 'training_read'].includes(item))) {
    if (!root.sharing_enabled) return 'apiSharingOff';
    if (!permissions.includes('list') || !permissions.includes('read')) return 'apiShareGrantHint';
  }
  return '';
}

export function rights(app: Application, id: string) {
  return app.grants?.find(g => g.root_id === id)?.permissions ?? [];
}

// Old grants are exact exceptions, never a template for unrelated mounts.
export function withPolicy(app: Application, roots: ApiRoot[]): Application {
  if (!app.managed || app.mount_policy) return app;
  const staticIds = new Set(roots.filter(r => !r.mounted).map(r => r.id));
  const mapped = (g: Grant) => !staticIds.has(g.root_id) && /^api-mount-[a-f0-9]{32}$/.test(g.root_id);
  const grants = app.grants ?? [];
  return { ...app, grants: grants.filter(g => !mapped(g)), mount_policy: {
    permissions: [], overrides: grants.filter(mapped),
  } };
}

export function normalizeRegistry(value: Registry): Registry {
  return { ...value, applications: value.applications.map(a => withPolicy(a, value.roots)) };
}

export function togglePermission(items: string[], permission: AppPermission) {
  const selected = new Set(items);
  const tasks = ['copy', 'move', 'delete'];
  if (selected.delete(permission)) {
    if (permission === 'jobs') tasks.forEach(task => selected.delete(task));
    if (permission === 'list' || permission === 'read') {
      selected.delete('video_share'); selected.delete('training_read'); selected.delete('training_progress');
    }
    if (permission === 'training_read') selected.delete('training_progress');
  } else {
    selected.add(permission);
    if (tasks.includes(permission)) selected.add('jobs');
    if (permission === 'training_progress') selected.add('training_read');
    if (['video_share', 'training_read', 'training_progress'].includes(permission)) { selected.add('list'); selected.add('read'); }
  }
  return appPermissions.filter(item => selected.has(item));
}

export function overrideFor(policy: MountPolicy, id: string, selection?: string[]): MountPolicy {
  const overrides = policy.overrides.filter(g => g.root_id !== id);
  if (selection !== undefined) {
    const entry = { root_id: id, permissions: selection };
    return { ...policy, overrides: overrides.length === policy.overrides.length ? [...overrides, entry]
      : policy.overrides.map(g => g.root_id === id ? entry : g) };
  }
  return { ...policy, overrides };
}

function policyText(app: Application) {
  const p = app.mount_policy;
  if (!p) return '';
  return [p.permissions.slice().sort().join(', ') || '—', ...p.overrides.map(
    g => g.root_id + ' · ' + (g.permissions.slice().sort().join(', ') || '—')).sort()].join(' / ');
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
  const [oldStatus, mineStatus, nextStatus] = [before, local, remote].map(a => Boolean(a.nas_status_read));
  if (oldStatus !== nextStatus && mineStatus !== nextStatus) {
    changes.push({ field: 'nas_status_read', before: String(oldStatus), local: String(mineStatus), remote: String(nextStatus),
      chooseLocal: draft => ({ ...draft, nas_status_read: mineStatus }) });
    merged.nas_status_read = nextStatus;
  }
  // An exception and its inherited rights form one unit. Do not silently
  // merge a remote removal with a local increase in default permissions.
  const [oldPolicy, minePolicy, nextPolicy] = [before, local, remote].map(policyText);
  if (oldPolicy !== nextPolicy && minePolicy !== nextPolicy) {
    changes.push({ field: 'mount_policy', before: oldPolicy, local: minePolicy, remote: nextPolicy,
      chooseLocal: draft => ({ ...draft, mount_policy: local.mount_policy }) });
    merged.mount_policy = remote.mount_policy;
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
  const [oldOps, mineOps, nextOps] = [before, local, remote].map(a => [...(a.account_operations ?? [])].sort().join(', '));
  if (oldOps !== nextOps && mineOps !== nextOps) {
    changes.push({ field: 'account_operations', before: oldOps, local: mineOps, remote: nextOps,
      chooseLocal: draft => ({ ...draft, account_operations: local.account_operations }) });
    merged.account_operations = remote.account_operations;
  }
  return { changes, merged };
}
