import { useState } from 'react';
import { Plus } from 'lucide-react';
import { appPermissions } from './api-center-model';
import { overrideFor, rootTitle, togglePermission, type ApiRoot, type MountPolicy } from './api-scope';
import type { Translate } from './i18n';

function PermissionGrid({ items, update, t }: { items: string[]; update: (items: string[]) => void; t: Translate }) {
  return <div className="api-policy-grid">
    {appPermissions.map(item => <label className="api-check" key={item}>
      <input type="checkbox" checked={items.includes(item)} onChange={() => update(togglePermission(items, item))} />
      {t('apiPermission_' + item)}
    </label>)}
  </div>;
}

export function ApiMountPolicy({ policy, roots, onChange, t }: {
  policy: MountPolicy; roots: ApiRoot[]; onChange: (policy: MountPolicy) => void; t: Translate;
}) {
  const [selected, setSelected] = useState('');
  const { permissions, overrides } = policy;
  const available = roots.filter(root => !overrides.some(g => g.root_id === root.id));
  const chosen = available.find(root => root.id === selected);
  const inheriting = available.length;
  return <section className="api-policy">
    <fieldset className="api-policy-default">
      <legend>{t('apiGlobalRights')} <span className="api-app-state">{t('apiInherit')} · {inheriting}</span></legend>
      <p className="api-help">{t('apiGlobalHint')}</p>
      <PermissionGrid items={permissions} update={items => onChange({ ...policy, permissions: items })} t={t} />
      <p className="api-help">{t('apiDependencyHint')}</p>
      {permissions.some(item => item === 'delete' || item === 'move') &&
        <p className="api-policy-warning" role="status">{t('apiAllWriteWarning')}</p>}
    </fieldset>
    <details className="api-policy-exceptions">
      <summary>{t('apiAdvancedRights')} <span className="api-app-state">{overrides.length}</span></summary>
      <p className="api-help">{t('apiOverrideHint')}</p>
      {available.length > 0 && <div className="api-policy-picker">
        <label className="api-application-search">{t('apiOverrideRoot')}
          <select value={chosen?.id ?? ''} onChange={event => setSelected(event.target.value)}>
            <option value="">{t('apiSelectMount')}</option>
            {available.map(root => <option key={root.id} value={root.id}>{rootTitle(root)}</option>)}
          </select>
        </label>
        <button className="button" type="button" disabled={!chosen} onClick={() => {
          if (!chosen) return;
          onChange(overrideFor(policy, chosen.id, permissions));
          setSelected('');
        }}><Plus size={15} aria-hidden="true" />{t('apiAddOverride')}</button>
      </div>}
      {overrides.map(({ root_id: id, permissions: items }) => {
        const mount = roots.find(root => root.id === id);
        const note = !mount ? 'apiUnavailableRoot' : !mount.available ? 'apiMountInactive' :
          mount.read_only ? 'apiReadOnly' : !mount.sharing_enabled && items.includes('video_share') ? 'apiSharingOff' : '';
        return <fieldset key={id} className="api-policy-rule">
          <legend>{mount ? rootTitle(mount) : id}</legend>
          {note && <p className="api-help">{t(note)}</p>}
          {mount && <PermissionGrid items={items} t={t} update={value => onChange(overrideFor(policy, id, value))} />}
          <div className="api-actions">
            {!items.length ? <strong className="api-policy-warning">{t('apiBlocked')}</strong> :
              <button className="text-button" type="button" onClick={() => onChange(overrideFor(policy, id, []))}>{t('apiBlockMount')}</button>}
            <button className="text-button" type="button" onClick={() => onChange(overrideFor(policy, id))}>{t('apiRestoreGlobal')}</button>
          </div>
        </fieldset>;
      })}
    </details>
  </section>;
}
