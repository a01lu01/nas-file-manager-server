import { useState, type ReactNode } from 'react';
import { ChevronDown, FolderOpen, Plus } from 'lucide-react';
import { appPermissions } from './api-center-model';
import { overrideFor, rootTitle, togglePermission, type ApiRoot, type MountPolicy } from './api-scope';
import type { Translate } from './i18n';

function PermissionGrid({ items, update, t }: { items: string[]; update: (items: string[]) => void; t: Translate }) {
  return (
    <div className="api-chip-grid">
      {appPermissions.map(item => {
        const checked = items.includes(item);
        return (
          <label className={`settings-check-chip api-chip${checked ? ' is-selected' : ''}`} key={item}>
            <input type="checkbox" checked={checked} onChange={() => update(togglePermission(items, item))} />
            <span>{t('apiPermission_' + item)}</span>
          </label>
        );
      })}
    </div>
  );
}

export function ApiMountPolicy({ policy, roots, onChange, t, extraFooter }: {
  policy: MountPolicy; roots: ApiRoot[]; onChange: (policy: MountPolicy) => void; t: Translate; extraFooter?: ReactNode;
}) {
  const [selected, setSelected] = useState('');
  const { permissions, overrides } = policy;
  const available = roots.filter(root => !overrides.some(g => g.root_id === root.id));
  const chosen = available.find(root => root.id === selected);
  const inheriting = available.length;
  return (
    <section className="api-policy api-panel-section">
      <header className="api-panel-section-head">
        <div className="api-panel-section-title">
          <FolderOpen size={15} aria-hidden="true" />
          <h4>{t('apiGlobalRights')}</h4>
          <span className="settings-count-pill">{t('apiInherit')} · {inheriting}</span>
        </div>
      </header>
      <p className="api-help">{t('apiGlobalHint')}</p>
      <PermissionGrid items={permissions} update={items => onChange({ ...policy, permissions: items })} t={t} />
      <p className="api-help">{t('apiDependencyHint')}</p>
      {permissions.some(item => item === 'delete' || item === 'move') ? (
        <p className="api-policy-warning" role="status">{t('apiAllWriteWarning')}</p>
      ) : null}

      <details className="api-fold-card api-policy-exceptions">
        <summary>
          <ChevronDown size={15} aria-hidden="true" />
          <span>{t('apiAdvancedRights')}</span>
          <span className="settings-count-pill">{overrides.length}</span>
        </summary>
        <div className="api-fold-body">
          <p className="api-help">{t('apiOverrideHint')}</p>
          {available.length > 0 ? (
            <div className="api-policy-picker">
              <label className="api-doc-field">
                <span>{t('apiOverrideRoot')}</span>
                <select value={chosen?.id ?? ''} onChange={event => setSelected(event.target.value)}>
                  <option value="">{t('apiSelectMount')}</option>
                  {available.map(root => <option key={root.id} value={root.id}>{rootTitle(root)}</option>)}
                </select>
              </label>
              <button
                className="button"
                type="button"
                disabled={!chosen}
                onClick={() => {
                  if (!chosen) return;
                  onChange(overrideFor(policy, chosen.id, permissions));
                  setSelected('');
                }}
              >
                <Plus size={15} aria-hidden="true" />
                {t('apiAddOverride')}
              </button>
            </div>
          ) : null}
          {overrides.map(({ root_id: id, permissions: items }) => {
            const mount = roots.find(root => root.id === id);
            const note = !mount ? 'apiUnavailableRoot' : !mount.available ? 'apiMountInactive' :
              mount.read_only ? 'apiReadOnly' : !mount.sharing_enabled && items.some(item => ['video_share', 'training_read', 'training_progress'].includes(item)) ? 'apiSharingOff' : '';
            return (
              <div key={id} className="api-policy-rule-card">
                <header className="api-panel-section-head">
                  <h5>{mount ? rootTitle(mount) : id}</h5>
                  <div className="api-actions">
                    {!items.length ? (
                      <strong className="api-policy-warning">{t('apiBlocked')}</strong>
                    ) : (
                      <button className="text-button" type="button" onClick={() => onChange(overrideFor(policy, id, []))}>
                        {t('apiBlockMount')}
                      </button>
                    )}
                    <button className="text-button" type="button" onClick={() => onChange(overrideFor(policy, id))}>
                      {t('apiRestoreGlobal')}
                    </button>
                  </div>
                </header>
                {note ? <p className="api-help">{t(note)}</p> : null}
                {mount ? <PermissionGrid items={items} t={t} update={value => onChange(overrideFor(policy, id, value))} /> : null}
              </div>
            );
          })}
        </div>
      </details>

      {extraFooter}
    </section>
  );
}
