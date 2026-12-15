import { useState } from 'react';
import { FolderPlus, SlidersHorizontal } from 'lucide-react';
import { CardHeading } from '../admin-ui';
import { FolderPicker } from './FolderPicker';
import { RuleFields } from './RuleFields';
import { initialPlan, resolve, modeKey, scope, combine, inside, type Folder, type MediaPlan } from './media-plan';
import { FilterEditor } from './FilterEditor';
import type { MediaFilters } from './settings-model';
import { Film } from 'lucide-react';
import type { Translate } from '../i18n';
import type { ProfileRef, SettingsResponse } from './settings-model';

interface MediaSectionProps {
  filters?: MediaFilters;
  onFilters?: (value: MediaFilters) => void;
  t: Translate;
  config: SettingsResponse;
  dispatch: Record<string, string>;
  profiles?: Record<string, ProfileRef>;
  onProfile?: (root: string, profile: ProfileRef) => void;
  busy: boolean;
  onChangeDispatch: (root: string, mode: 'automatic' | 'manual') => void;
}

export function MediaSection({ t, config, busy, filters, onFilters }: MediaSectionProps) {
  const value = filters ?? config.settings.media_filters ?? { default: {} };
  const plan = initialPlan(config, value);
  const entries = plan.folders || [];
  const ids = Object.keys(config.media_defaults);
  const [adding, add] = useState(false);
  const [root, select] = useState('');
  const [name, type] = useState('');
  const [picker, pick] = useState(false);
  const [removing, remove] = useState<Folder>();
  const [created, setCreated] = useState('');
  const label = (id: string) => config.roots.find(r => r.id === id)?.label || id;
  const target = root && ids.includes(root) ? root : ids[0];
  const prefix = scope(config,target);
  const path = combine(prefix,name);
  const watch = config.storage_policy?.active?.find(w => w.resolved_id===target);
  const choice = config.roots.find(r=>r.id===target);
  const vol = watch?.volume_id || choice?.volume_id;
  const duplicate = entries.some(f=>f.root===target && f.directory===path);
  const valid = (!name || name==='.' || name.split('/').every(n => !!n && n!=='.' && n!=='..' && !/[\\\r\n]/.test(n)));
  const save = (patch: Partial<MediaPlan>) => onFilters?.({...value, plan:{...plan,...patch}});
  const update = (folders: Folder[]) => {remove(undefined);save({folders});};
  const speed = { ceiling:32, floor:4, busy:1, cool:10, ...plan };
  const first = (id:string) => resolve(plan,id,scope(config,id));
  const disabled = busy || !onFilters;
  return <div className="settings-stack">
    <section className="settings-card">
      <CardHeading icon={Film} title={t('settingsMedia')+' · '+t('mfGlobal')} description={t('mpGlobalHint')}/>
      <fieldset className="settings-card-body mf-fields" id="filter-root" disabled={disabled}>
        <RuleFields t={t} value={plan.global} config={config} change={global=>save({global})}/>
        <details className="mp-group">
          <summary>{t('mpAffected')} · {ids.length}</summary>
          {ids.map(id=><div className="mf-row" key={id}><strong>{label(id)} / {scope(config,id)}</strong>
            <span>{t(modeKey(first(id).mode))} · {first(id).profile?.name}</span></div>)}
        </details>
        {ids.some(id=>first(id).mode==='automatic') &&
          <p className="settings-inline-hint">{t('mpAutoWarning')} · {ids.filter(id=>first(id).mode==='automatic').map(label).join('、')}</p>}
      </fieldset>
    </section>
    <section className="settings-card">
      <CardHeading icon={FolderPlus} title={t('mpExceptions')+' · '+entries.length} description={t('mpFoldersHint')}/>
      <fieldset className="settings-card-body mf-fields" disabled={disabled}>
        {entries.map((f,i)=>{
          const other=resolve(plan,f.root,f.directory,f);
          const applied=resolve(plan,f.root,f.directory);
          const inactive=!ids.includes(f.root) || !inside(scope(config,f.root),f.directory);
          const key=JSON.stringify([f.root,f.directory]);
          return <details className="mp-group" key={key} open={key===created || undefined}>
            <summary>{label(f.root)} / {f.directory} · {inactive ? t('settingsFolderUnavailable') : t(modeKey(applied.mode))} · {applied.profile?.name}</summary>
            {!inactive && <RuleFields t={t} config={config} parent={other} value={f.options}
              change={options=>update(entries.map((x,n)=>n===i?{...x,options}:x))}/>}
            {removing===f ? <div className="mf-actions">
              <span>{t('mpRevert')} · {t(modeKey(other.mode))} · {other.profile?.name}</span>
              <button type="button" className="button" onClick={()=>remove(undefined)}>{t('cancel')}</button>
              <button type="button" className="text-button danger-text" onClick={()=>update(entries.filter(x=>x!==f))}>{t('mpRemove')}</button>
            </div> : <button type="button" className="text-button danger-text" onClick={()=>remove(f)}>{t('mpRemove')}</button>}
          </details>;
        })}
        {adding ? <div className="mf-stack">
          <div className="mf-grid">
            <label className="settings-field"><span>{t('mfScope')}</span>
              <select value={target} onChange={e=>{select(e.target.value);type('');}}>
                {ids.map(id=><option key={id} value={id}>{label(id)} / {scope(config,id)}</option>)}
              </select></label>
            <label className="settings-field"><span>{t('mfRelative')}</span>
              <input value={name} onChange={e=>type(e.target.value)} placeholder="."/></label>
          </div>
          {vol && picker && <FolderPicker t={t} volume={vol}
            choice={{ id:watch?.root_id || target, label:label(target), path:prefix }} sourceBase={prefix}
            initial={valid ? name : ''} onSelect={loc=>{type(loc.directory || '');pick(false);}}
            onClose={()=>pick(false)}/>}
          <div className="mf-actions">
            {vol && <button type="button" className="button" onClick={()=>pick(true)}>{t('settingsBrowseFolders')}</button>}
            <button type="button" className="button" onClick={()=>add(false)}>{t('cancel')}</button>
            <button type="button" className="primary" disabled={!valid || duplicate || !target} onClick={()=>{
              setCreated(JSON.stringify([target,path]));
              update([...entries,{root:target,directory:path,options:{}}]);add(false);type('');
            }}>{t('mpAdd')}</button>
            {duplicate && <span>{t('mpDuplicate')}</span>}
          </div>
        </div> : <button type="button" className="button" disabled={!target || entries.length>=128}
          onClick={()=>add(true)}><FolderPlus size={16}/>{t('mpAdd')}</button>}
      </fieldset>
    </section>
    <section className="settings-card">
      <CardHeading icon={SlidersHorizontal} title={t('mpService')} description={t('mpScope')}/>
      <fieldset className="settings-card-body mf-fields" disabled={disabled}>
        {(['aggregate','adaptive'] as const).map(k=><label key={k} className="settings-toggle-row">
          <span className="settings-toggle-text"><strong>{t('mp_'+k)}</strong><span>{t('mpHint_'+k)}</span>
            {k==='adaptive' && <span>{t('mpBypass')}</span>}</span>
          <span className="settings-switch"><input type="checkbox" role="switch" checked={plan[k] ?? k==='aggregate'}
            onChange={e=>save(k==='adaptive'?{...speed,adaptive:e.target.checked}:{aggregate:e.target.checked})}/>
            <span className="settings-switch-track" aria-hidden="true"/></span>
        </label>)}
        {plan.adaptive && <div className="mf-grid">
          {(['ceiling','floor','busy','cool'] as const).map(k=><label key={k} className="settings-field">
            <span>{t('mp_'+k)}</span><input type="number" min={1} max={k==='busy'?256:k==='cool'?600:4096} value={speed[k]||''}
              onChange={e=>save({[k]:Number(e.target.value)})}/></label>)}
        </div>}
      </fieldset>
    </section>
    {onFilters && config.output_storage && <FilterEditor t={t} config={config} disabled={busy} value={value} change={onFilters}/>}
  </div>;
}
