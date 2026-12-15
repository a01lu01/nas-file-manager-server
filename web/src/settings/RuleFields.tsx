import { Quantity } from './FilterEditor';
import type { Translate } from '../i18n';
import type { MediaFilter, ProfileRef, SettingsResponse } from './settings-model';
import { defaults, merge, modeKey, type Options, type Criteria } from './media-plan';

type Toggle = 'history' | 'saving' | 'naming' | 'cleanup' | 'notify' | 'early';
const switches: Toggle[] = ['history','saving','naming','cleanup','notify','early'];
type Props = {
  t: Translate; value: Options; parent?: Options; config: SettingsResponse; change: (options: Options) => void;
};
export function RuleFields({ t, value, parent, config, change }: Props) {
  const v = merge(parent || {}, value);
  const profiles = [parent?.profile, v.profile, ...config.media_presets || [], ...Object.values(config.media_profiles || {})]
    .filter((p): p is ProfileRef => !!p)
    .filter((p,i,all) => all.findIndex(x => x.name === p.name && x.revision === p.revision) === i);
  const update = (patch: Options) => change({ ...value, ...patch });
  const size = (patch: MediaFilter) => update({ size: { ...value.size, ...patch } });
  const settings = config.media_presets?.find(p=>p.revision===v.profile?.revision && p.name===v.profile?.name)?.settings;
  const supported = 9 | (!settings || settings.max_short_edge ? 2 : 0) | (!settings || settings.max_fps ? 4 : 0);
  const criteria = v.criteria || {...defaults, triggers:supported};
  const condition = (patch: Partial<Criteria>) => update({ criteria: { ...criteria, ...patch } });
  const revert = (key: keyof Options) => parent && value[key] !== undefined ?
    <button type="button" className="text-button" onClick={() => update({ [key]:undefined })}>{t('mpInherit')}</button> : null;
  function numeric(key:'minimum'|'hours', label:string, fallback:number, min:number, max:number) {
    return <label className="settings-field"><span>{label}</span>
      <input type="number" min={min} max={max} value={value[key] ?? ''} placeholder={String(parent?.[key] ?? fallback)}
        onChange={e => update({ [key]:e.target.value === '' ? undefined : Number(e.target.value) })}/></label>;
  }
  function text(key:'exclude'|'to'|'destination'|'suffix', label:string, hint:string) {
    return <div><label className="settings-field"><span>{label}</span>
      <input type={key === 'to' ? 'email' : 'text'} value={v[key] ?? ''} placeholder={hint}
        onChange={e => update({[key]:e.target.value})}/></label>{revert(key)}</div>;
  }
  return <div className="mf-stack">
    <strong>{t('mfFilters')}</strong>
    <div className="mf-grid">
      <label className="settings-field"><span>{t('mpFormat')}</span>
        <select value={value.extension ?? (parent ? '-' : '')} onChange={e => update({extension:e.target.value === '-' ? undefined : e.target.value})}>
          {parent && <option value="-">{t('mpInherit')} · {parent.extension?.toUpperCase() || 'MOV + MP4'}</option>}
          <option value="">MOV + MP4</option><option value="mov">MOV</option><option value="mp4">MP4</option>
        </select></label>
      {text('exclude', t('mpExclude'), '_small,-1')}
      <Quantity label={t('mfMin')+' · MiB'} unit={2**20} value={value.size?.min_bytes} fallback={v.size?.min_bytes} onEdit={min_bytes=>size({ min_bytes })}/>
      <Quantity label={t('mfMax')+' · MiB'} unit={2**20} value={value.size?.max_bytes} off={v.size?.max_bytes === 0} fallback={v.size?.max_bytes} onEdit={max_bytes=>size({ max_bytes })}/>
    </div>
    <label className="mf-check"><input type="checkbox" checked={v.size?.max_bytes === 0} onChange={e=>size({max_bytes:e.target.checked ? 0 : (parent?.size?.max_bytes || 1024**3)})}/>{t('mfUnlimited')}</label>
    {parent && value.size?.max_bytes !== undefined && <button type="button" className="text-button" onClick={()=>size({max_bytes:undefined})}>{t('mfMax')} · {t('mpInherit')}</button>}
    <details className="mp-group">
      <summary>{t('mpWhen')} · {t('mpMatch_'+criteria.match)} {parent && !value.criteria ? ' · '+t('mpInherit') : ''}</summary>
      <div className="mf-stack">
        <div className="mf-grid">
          {(['min_seconds','max_seconds'] as const).map(key=><label className="settings-field" key={key}>
            <span>{t('mp_'+key)} · s</span>
            <input type="number" min="0" max="604800" placeholder={t('mfNoLimit')} value={criteria[key] || ''}
              onChange={e => condition({[key]: Number(e.target.value)})}/></label>)}
          <label className="settings-field"><span>{t('mpCodec')}</span>
            <select value={criteria.codec || ''} onChange={e=>condition({codec:e.target.value})}>
              <option value="">H.264 + HEVC</option><option value="h264">H.264</option><option value="hevc">HEVC</option>
            </select></label>
        </div>
        <div className="mf-grid">
          <label className="settings-field"><span>{t('mpRate')}</span>
            <select value={criteria.rate} onChange={e=>{
              const rate=e.target.value;
              condition({rate,triggers:((criteria.triggers || 0)&14)|(rate==='trigger'?1:0),match:rate==='trigger'&&criteria.match==='eligible'?'any':criteria.match});
            }}>{['ignore','required','trigger'].map(x=><option key={x} value={x}>{t('mpRate_'+x)}</option>)}</select>
          </label>
          {criteria.rate!=='ignore' && <Quantity label={t('mpThreshold')+' · Mbps'} value={value.size?.skip_bitrate_bps} fallback={v.size?.skip_bitrate_bps}
            unit={1e6} onEdit={skip_bitrate_bps=>size({skip_bitrate_bps})}/>}
          <label className="settings-field"><span>{t('mpTrigger')}</span>
            <select value={criteria.match} onChange={e=>{
              const match=e.target.value;
              condition(match==='eligible'?{match,triggers:0,rate:criteria.rate==='trigger'?'ignore':criteria.rate}:{match});
            }}>{['any','all','eligible'].map(x=><option key={x} value={x}>{t('mpMatch_'+x)}</option>)}</select>
          </label>
        </div>
        {criteria.match!=='eligible' && <div className="mf-actions">
          {[2,4,8].map(bit=><label key={bit} className="mf-check">
            <input type="checkbox" disabled={!(supported&bit) && !((criteria.triggers || 0)&bit)} checked={!!((criteria.triggers || 0)&bit)} onChange={()=>condition({triggers:(criteria.triggers || 0)^bit})}/>
            {t('mpBit_'+bit)}</label>)}
          {!!((criteria.triggers || 0)&~supported) && <span role="alert">{t('mpUnavailable')}</span>}
          {!criteria.triggers && <span role="alert">{t('mpNoTrigger')}</span>}
        </div>}
        {revert('criteria')}
        {!parent && value.criteria && <button type="button" className="text-button" onClick={()=>update({criteria:undefined})}>{t('mpOriginal')}</button>}
      </div>
    </details>
    <div className="mf-grid">
      <label className="settings-field"><span>{t('mfNew')}</span>
        <select value={value.mode || ''} onChange={e=>update({mode:(e.target.value || undefined) as Options['mode']})}>
          {parent && <option value="">{t('mpInherit')} · {t(modeKey(parent.mode))}</option>}
          {['manual','assess','automatic'].map(m=><option key={m} value={m}>{t(modeKey(m))}</option>)}
        </select></label>
      <label className="settings-field"><span>{t('mcPreset')}</span>
        <select value={profiles.findIndex(p=>p.name===value.profile?.name && p.revision===value.profile?.revision)}
          onChange={e=>{ const p=profiles[Number(e.target.value)]; update({profile:p?{name:p.name,revision:p.revision}:undefined}); }}>
          {parent && <option value={-1}>{t('mpInherit')} · {parent.profile?.name}</option>}
          {profiles.map((p,i)=><option key={i} value={i}>{p.name} · {p.revision.slice(0,8)}</option>)}
        </select></label>
    </div>
    <div className="settings-toggle-list">
      {switches.map(key=><div key={key} className="mp-switch">
        <label className="settings-toggle-row">
          <span className="settings-toggle-text"><strong>{t('mp_'+key)}</strong><span>{t('mpHint_'+key)}</span></span>
          {parent ? <select value={String(value[key] ?? '')} onChange={e=>update({[key]:e.target.value===''?undefined:e.target.value==='true'})}>
            <option value="">{t('mpInherit')} · {t(parent[key]?'mpOn':'mpOff')}</option>
            <option value="true" disabled={key==='notify' && !config.media_mail}>{t('mpOn')}</option>
            <option value="false">{t('mpOff')}</option>
          </select> : <span className="settings-switch">
            <input type="checkbox" role="switch" checked={!!value[key]} disabled={key==='notify' && !config.media_mail && !value.notify} onChange={e=>update({[key]:e.target.checked})}/>
            <span className="settings-switch-track" aria-hidden="true"/>
          </span>}
        </label>
        {key==='saving' && v.saving && numeric('minimum', t('mpMinimum')+' · %',15,0,100)}
        {key==='naming' && v.naming && <div className="mf-grid">
          {text('destination',t('mpDestination'),t('mpSame'))}{text('suffix',t('mpSuffix'),' · NFM')}
        </div>}
        {key==='cleanup' && v.cleanup && numeric('hours',t('mpRetention')+' · h',24,1,8760)}
        {key==='notify' && (!config.media_mail ? <p className="settings-inline-hint">{t('mpNoMail')}</p> : v.notify &&
          <div className="mf-grid">
            {text('to',t('mpRecipient'),config.media_mail_default?t('mpInherit'):'review@example.org')}
            <div><label className="settings-field"><span>{t('mpEvents')}</span>
              <select value={String(!!v.notify_only_issues)} onChange={e=>update({notify_only_issues:e.target.value==='true'})}>
                <option value="false">{t('mpReady')}</option><option value="true">{t('mpIssues')}</option>
              </select></label>{revert('notify_only_issues')}</div>
          </div>)}
      </div>)}
    </div>
  </div>;
}
