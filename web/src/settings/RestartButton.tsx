import { useEffect, useRef, useState } from 'react';
import { AlertTriangle, CheckCircle2, LoaderCircle, Power } from 'lucide-react';
import { Modal } from '../components';
import type { Translate } from '../i18n';
import { applyRestart, canRestart, receipt, restartLabels, type RestartState } from './restart';
import { activeWatch, watchLocations, watchKey, type SettingsResponse } from './settings-model';

export function RestartButton({ t, config, busy, dirty, pending, raiseWatchLimit = false, authorize=false }: {
  raiseWatchLimit?: boolean;
  authorize?:boolean;
  t: Translate;
  config: SettingsResponse;
  busy: boolean;
  dirty: boolean;
  pending: boolean;
}) {
  const [selected,setSelected]=useState<number[]>([]);
  const [phase, setPhase] = useState<RestartState | 'confirm'>();
  const request = useRef<AbortController>();
  useEffect(() => () => request.current?.abort(), []);
  if (!config.restart_available) return null;
  const running = phase === 'checking' || phase === 'restarting';
  const enabled = canRestart(config.restart_available, dirty, busy);
  const label = t(authorize ? "watchGrant" : raiseWatchLimit ? 'watchRaise' : pending ? 'restartApply' : 'restartOnly');
  const watches = (config.settings.storage_watches ?? []).filter(w => w.media || w.finalize);
  const sources = watchLocations(config, config.volumes ?? []);
  const candidates=(config.settings.storage_watches??[]).map((w,i)=>({w,i,a:activeWatch(config,w)}))
    .filter(({w,a})=>(w.media||w.finalize)&&(!a||a.finalize_reason==='write_denied'||a.media_reason==='read_denied'||a.binding==='missing'));
  if(authorize&&!candidates.length)return null;
  const close = () => {
    if (phase === 'ready' || phase === 'partial' || phase === 'restored') window.location.reload();
    else if (!running) setPhase(undefined);
  };

  async function start() {
    if (request.current || !enabled || phase !== 'confirm') return;
    const controller = new AbortController();
    request.current = controller;
    const update = (state: RestartState) => { if (!controller.signal.aborted) setPhase(state); };
    try { update(await applyRestart(config.revision, receipt(), controller.signal, update, undefined, raiseWatchLimit,authorize?selected:undefined)); }
    catch { update('failed'); }
    finally { request.current = undefined; }
  }

  return <>
    <button type="button" className={pending ? 'primary' : 'button'} disabled={!enabled}
      title={dirty ? t('restartSaveFirst') : label} onClick={() => {setSelected([]);setPhase('confirm')}}>
      <Power size={15} aria-hidden="true" />{label}
    </button>
    {phase && <Modal title={raiseWatchLimit || authorize ? label : t('restartTitle')} busy={running} t={t} onClose={close}>
      {phase === 'confirm' ? <>
        <p>{authorize?t('watchGrantNote'):raiseWatchLimit ? t('watchRaiseExplain', { limit: config.storage_policy?.quota?.recommended ?? 0 }) : t('restartExplanation')}</p>
        {authorize&&candidates.map(({i,w})=>{
          const source=sources.find(s=>s.key===watchKey(w));
          return <label key={i} className="settings-info-strip"><input type="checkbox" checked={selected.includes(i)}
            disabled={!source} onChange={e=>setSelected(e.target.checked?[...selected,i]:selected.filter(x=>x!==i))}/>
            <span>{[source?.choice.path??t('settingsFolderUnavailable'),w.directory,!w.finalize&&w.media_directory].filter(Boolean).join('/')} · {t(w.finalize?'watchGrantWrite':'watchGrantRead')}</span>
          </label>})}
        {!authorize && !raiseWatchLimit && !!watches.length && <ul className="settings-restart-scopes">
          {watches.map((w, index) => {
            const source = sources.find(s => s.key === watchKey(w));
            return <li key={index}><span>{[source?.choice.path ?? t('settingsFolderUnavailable'), w.directory].filter(Boolean).join('/')}</span>
              <strong>{t(w.finalize ? 'restartWrite' : 'restartRead')}</strong></li>;
          })}
        </ul>}
        <p className="settings-banner settings-banner-warning">{t('restartWarning')}</p>
        <div className="modal-actions">
          <button className="button" type="button" onClick={close}>{t('cancel')}</button>
          <button className="primary" type="button" disabled={!enabled||(authorize&&(!selected.length||selected.some(i=>!candidates.some(c=>c.i===i))))} onClick={() => void start()}>{label}</button>
        </div>
      </> : <>
        <div className="settings-restart-progress" role="status" aria-live="polite">
          {running ? <LoaderCircle className="spin" size={20} aria-hidden="true" />
            : phase === 'ready' ? <CheckCircle2 size={20} aria-hidden="true" />
              : <AlertTriangle size={20} aria-hidden="true" />}
          <span>{t(restartLabels[phase])}</span>
        </div>
        {!running && <div className="modal-actions">
          {['ready', 'partial', 'restored', 'failed', 'timeout', 'revision_changed'].includes(phase)
            ? <button className="primary" type="button" onClick={() => window.location.reload()}>
              {t(['ready', 'partial', 'restored'].includes(phase) ? 'restartLogin' : 'refresh')}
            </button>
            : <button className="button" type="button" onClick={close}>{t('close')}</button>}
        </div>}
      </>}
    </Modal>}
  </>;
}
