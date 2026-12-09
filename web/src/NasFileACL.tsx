import { useEffect, useRef, useState, type FormEvent } from 'react';
import { FolderLock } from 'lucide-react';
import { post, query, reason, request, type Job } from './api';
import { ErrorMessage } from './components';
import type { Translate } from './i18n';

export interface ACLRoot { id: string; label: string }
interface Rule {
  owner_type: string;
  owner_name: string;
  permission_type: string;
  level?: number;
}
interface Snapshot {
  acl: Rule[];
  is_inherited: boolean;
  change_permission: boolean;
  revision: string;
  version: string;
  directory: boolean;
}

export function NasFileACL({ roots, groups, t }: { roots: ACLRoot[]; groups: string[]; t: Translate }) {
  const [root, setRoot] = useState(roots[0]?.id ?? '');
  const [name, setName] = useState('');
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [ownerType, setOwnerType] = useState<'user' | 'group'>('user');
  const [owner, setOwner] = useState('');
  const [mode, setMode] = useState('');
  const [inherit, setInherit] = useState('');
  const [recursive, setRecursive] = useState(false);
  const [job, setJob] = useState<Job>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const running = useRef<AbortController>();
  const submission = useRef<{ body: string; key: string }>();
  useEffect(() => () => running.current?.abort(), []);

  async function perform(save: boolean) {
    if (running.current || !root || !name.trim()) return;
    const call = new AbortController();
    running.current = call;
    setBusy(true);
    setError('');
    try {
      if (save && snapshot) {
        const body = {
          root_id: root,
          source_path: name,
          source_version: snapshot.version,
          acl: { acl_revision: snapshot.revision, recursive,
            ...(mode ? { owner_type: ownerType, owner_name: owner, mode } : {}),
            ...(inherit ? { inherited: inherit === 'enabled' } : {}),
          },
        };
        const serialized = JSON.stringify(body);
        if (submission.current?.body !== serialized) submission.current = { body: serialized, key: crypto.randomUUID() };
        const created = await post<Job>('nas/files/acl', body, call.signal, submission.current.key);
        if (call.signal.aborted) return;
        setJob(created);
        setSnapshot(undefined);
        submission.current = undefined;
      } else {
        setJob(undefined);
        const value = await request<Snapshot>('nas/files/acl?' + query({ root, path: name }), { signal: call.signal });
        if (call.signal.aborted) return;
        setSnapshot(value);
        setMode('');
        setInherit('');
        setRecursive(false);
      }
    } catch (failure) {
      if (!call.signal.aborted) setError(reason(failure));
    } finally {
      running.current = undefined;
      if (!call.signal.aborted) setBusy(false);
    }
  }

  function inspect(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    void perform(false);
  }

  return <section className="settings-card">
    <div className="settings-card-header"><div className="settings-card-title">
      <FolderLock size={18} aria-hidden="true" />
      <div><h3>{t('nasFileACL')}</h3><p className="settings-card-desc">{t('nasFileACLHint')}</p></div>
    </div></div>
    <div className="settings-card-body settings-stack">
      <form className="settings-grid-two" onSubmit={inspect}>
        <label className="settings-field">{t('locations')}
          <select value={root} disabled={busy} onChange={event => { setRoot(event.target.value); setSnapshot(undefined); }}>
            {roots.map(item => <option key={item.id} value={item.id}>{item.label}</option>)}
          </select>
        </label>
        <label className="settings-field">{t('nasFileACLPath')}
          <input required value={name} disabled={busy} onChange={event => { setName(event.target.value); setSnapshot(undefined); }} />
        </label>
        <button className="button" disabled={busy || !name.trim()}>{t('nasFileACLRead')}</button>
      </form>
      {error ? <ErrorMessage code={error} t={t} /> : null}
      {job ? <p className="notice" role="status">{t('nasFileACLQueued')} · <code>{job.id}</code></p> : null}
      {snapshot ? <>
        <div className="settings-badge-row">
          <span className="settings-badge">{t(snapshot.is_inherited ? 'nasACLInherited' : 'nasACLExplicit')}</span>
          {snapshot.acl.map((rule, index) => <span className="settings-badge" key={index}>
            {rule.owner_name || rule.owner_type} · {t(rule.permission_type === 'deny' ? 'nasACLDeny' : 'nasACLAllow')}
            {rule.level ? ' · ' + t('nasACLInherited') : ''}
          </span>)}
        </div>
        {snapshot.change_permission ? <form className="settings-stack" onSubmit={event => { event.preventDefault(); void perform(true); }}>
          <div className="settings-grid-two">
            <label className="settings-field">{t('nasFileACLRule')}
              <select disabled={busy} value={mode} onChange={event => setMode(event.target.value)}>
                <option value="">{t('nasACLKeep')}</option>
                {['read', 'modify', 'deny', 'remove'].map(value => <option key={value} value={value}>{t('nasACLMode_' + value)}</option>)}
              </select>
            </label>
            <label className="settings-field">{t('nasFileACLInheritance')}
              <select disabled={busy} value={inherit} onChange={event => setInherit(event.target.value)}>
                <option value="">{t('nasACLKeep')}</option>
                <option value="enabled">{t('nasACLInherited')}</option>
                <option value="disabled">{t('nasACLExplicit')}</option>
              </select>
            </label>
            {mode ? <>
              <label className="settings-field">{t('nasFileACLOwnerType')}
                <select disabled={busy} value={ownerType} onChange={event => { setOwnerType(event.target.value as 'user' | 'group'); setOwner(''); }}>
                  <option value="user">{t('username')}</option>
                  <option value="group">{t('nasGroups')}</option>
                </select>
              </label>
              <label className="settings-field">{t('nasFileACLOwner')}
                {ownerType === 'group' ? <select required value={owner} disabled={busy} onChange={event => setOwner(event.target.value)}>
                  <option value="">{t('nasFileACLOwner')}</option>
                  {groups.map(group => <option value={group} key={group}>{group}</option>)}
                </select> : <input required value={owner} disabled={busy} onChange={event => setOwner(event.target.value)} />}
              </label>
            </> : null}
          </div>
          {snapshot.directory ? <label className="settings-check-chip">
            <input type="checkbox" disabled={busy} checked={recursive} onChange={event => setRecursive(event.target.checked)} />
            {t('nasACLRecursive')}
          </label> : null}
          <div><button className="primary" disabled={busy || (!mode && !inherit) || Boolean(mode && !owner)}>
            {t('nasACLApply')}
          </button></div>
        </form> : null}
      </> : null}
    </div>
  </section>;
}
