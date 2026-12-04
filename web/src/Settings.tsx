import { useEffect, useState } from 'react';
import { Plus, Save, Trash2 } from 'lucide-react';
import { post, reason, request, type Volume } from './api';
import { Empty, ErrorMessage } from './components';
import type { Translate } from './i18n';

interface Watch { mount_id: string; directory: string }
interface Gallery { id:string; label:string; root_id:string; directory:string }
interface DirectoryRule { source_directory: string; output_directory: string }
interface Registration {
  output_suffixes?: string[];
  output_directories?: DirectoryRule[];
  automatic_replacements?: DirectoryRule[];
}
interface SettingsValues { share_base_url?: string; registration?: Record<string, Registration>; galleries?: Gallery[]; volumes?: Volume[]; watches?: Watch[]; dispatch?: Record<string, string> }
interface SettingsResponse {
  revision: string;
  needs_restart: boolean;
  settings: SettingsValues;
  share_address?: { candidate: string; active: string };
  volumes: Volume[] | null;
  galleries: Gallery[] | null;
  watches: Watch[];
  roots: { id: string; label: string }[];
  monitor_mounts: { id: string; root_id: string; prefix: string }[];
  media_defaults: Record<string, string>;
  registration_defaults: Record<string, Registration>;
}

export function Settings({ t }: { t: Translate }) {
  const [config, setConfig] = useState<SettingsResponse>();
  const [edited, setEdited] = useState<SettingsValues>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);
  const [refresh, setRefresh] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    request<SettingsResponse>('admin/settings', { signal: controller.signal })
      .then(result => { if (!controller.signal.aborted) { setConfig(result); setEdited({}); } })
      .catch(error => { if (!controller.signal.aborted) setError(reason(error)); });
    return () => controller.abort();
  }, [refresh]);

  if (!config) return error ? <ErrorMessage code={error} t={t} /> : <Empty loading>{t('loading')}</Empty>;
  const volumes = edited.volumes ?? config.volumes ?? [];
  const galleries = edited.galleries ?? config.galleries ?? [];
  const watches = edited.watches ?? config.watches ?? [];
  const registration = { ...config.settings.registration, ...edited.registration };
  const dispatch = { ...config.settings.dispatch, ...edited.dispatch };

  function change(values: SettingsValues) {
    setSaved(false);
    setEdited(previous => ({ ...previous, ...values }));
  }
  function updateVolume(index: number, update: Partial<Volume>) {
    change({ volumes: volumes.map((volume, current) => current === index ? { ...volume, ...update } : volume) });
  }
  function rootLabel(id: string) {
    return config?.roots.find(root => root.id === id)?.label || id;
  }
  async function save() {
    if (busy || !config) return;
    setBusy(true);
    setError('');
    setSaved(false);
    try {
      const result = await post<{revision: string; needs_restart: boolean}>('admin/settings',
        { revision: config.revision, settings: { ...config.settings, ...edited, dispatch, registration } });
      setConfig({ ...config, ...result, settings: { ...config.settings, ...edited, dispatch, registration }, volumes, watches, galleries });
      setEdited({});
      setSaved(true);
    } catch (failure) { setError(reason(failure)); }
    finally { setBusy(false); }
  }

  return <form className="settings-form" onSubmit={event => { event.preventDefault(); void save(); }}>
    {error ? <><ErrorMessage code={error} t={t} /><button type="button" className="button" disabled={busy} onClick={() => { setError(''); setRefresh(value => value + 1); }}>{t('refresh')}</button></> : null}
    {config.needs_restart || saved ? <p className="notice" role="status">{t(config.needs_restart ? 'settingsRestart' : 'settingsSaved')}</p> : null}
    {config.share_address ? <fieldset disabled={busy}>
      <legend>{t('settingsShareAddress')}</legend>
      <p className="muted">{t('settingsShareAddressHint')}</p>
      <label>{t('settingsShareAddressURL')}
        <input type="url" autoCapitalize="none" spellCheck={false} maxLength={512}
          placeholder={config.share_address.candidate}
          value={edited.share_base_url ?? config.settings.share_base_url ?? config.share_address.candidate}
          onChange={event => change({ share_base_url: event.target.value.trim() })} />
      </label>
      <p className="muted">{t('settingsShareAddressActive')} <bdi>{config.share_address.active}</bdi></p>
      <button type="button" className="button" onClick={() => change({ share_base_url: '' })}>{t('settingsShareAddressReset')}</button>
    </fieldset> : null}
    <fieldset disabled={busy}>
      <legend>{t('settingsVolumes')}</legend>
      {volumes.map((volume, index) => <div className="settings-group" key={index}>
        <div className="settings-row">
          <label>{t('settingsID')}<input required value={volume.id} maxLength={48} onChange={event => updateVolume(index, { id: event.target.value })} /></label>
          <label>{t('settingsLabel')}<input required value={volume.label} maxLength={256} onChange={event => updateVolume(index, { label: event.target.value })} placeholder="/volume1" /></label>
          <button type="button" className="icon-button" aria-label={t('delete')} onClick={() => change({ volumes: volumes.filter((_, current) => current !== index) })}><Trash2 size={17} /></button>
        </div>
        {volume.locations.map((location, row) => <div className="settings-row" key={row}>
          <label>{t('locations')}<select required value={location.root_id} onChange={event =>
            updateVolume(index, { locations: volume.locations.map((item, current) => current === row ? { ...item, root_id: event.target.value } : item) })}>
            <option value="">{t('settingsChoose')}</option>{config.roots.map(root => <option key={root.id} value={root.id}>{root.label || root.id}</option>)}
          </select></label>
          <label>{t('settingsVolumePath')}<input value={location.path} maxLength={4096} onChange={event =>
            updateVolume(index, { locations: volume.locations.map((item, current) => current === row ? { ...item, path: event.target.value } : item) })} /></label>
          <button type="button" className="icon-button" aria-label={t('delete')} onClick={() => updateVolume(index, { locations: volume.locations.filter((_, current) => current !== row) })}><Trash2 size={17} /></button>
        </div>)}
        <button type="button" className="button" onClick={() => updateVolume(index, { locations: [...volume.locations, { root_id: '', path: '' }] })}><Plus size={16} />{t('settingsAddLocation')}</button>
      </div>)}
      <button type="button" className="button" onClick={() => change({ volumes: [...volumes, { id: '', label: '', locations: [{ root_id: '', path: '' }] }] })}><Plus size={16} />{t('settingsAddVolume')}</button>
    </fieldset>
    <fieldset disabled={busy}>
      <legend>{t('settingsWatches')}</legend>
      <p className="muted">{t('settingsWatchHint')}</p>
      {watches.map((watch, index) => <div className="settings-row" key={index}>
        <label>{t('locations')}<select required value={watch.mount_id} onChange={event =>
          change({ watches: watches.map((item, row) => row === index ? { ...item, mount_id: event.target.value } : item) })}>
          <option value="">{t('settingsChoose')}</option>{config.monitor_mounts.map(mount => <option key={mount.id} value={mount.id}>{rootLabel(mount.root_id)}{mount.prefix ? ' / ' + mount.prefix : ''}</option>)}
        </select></label>
        <label>{t('recordDirectory')}<input value={watch.directory} maxLength={4096} onChange={event =>
          change({ watches: watches.map((item, row) => row === index ? { ...item, directory: event.target.value } : item) })} /></label>
        <button type="button" className="icon-button" aria-label={t('delete')} onClick={() => change({ watches: watches.filter((_, row) => row !== index) })}><Trash2 size={17} /></button>
      </div>)}
      {config.monitor_mounts.length ? <button type="button" className="button" onClick={() => change({ watches: [...watches, { mount_id: '', directory: '' }] })}><Plus size={16} />{t('settingsAddWatch')}</button> :
        <p className="muted">{t('settingsNoWatches')}</p>}
    </fieldset>
    <fieldset disabled={busy}>
      <legend>{t('settingsGalleries')}</legend>
      {galleries.map((gallery, index) => {
        function update(fields: Partial<Gallery>) {
          change({ galleries: galleries.map((item, row) => row === index ? { ...item, ...fields } : item) });
        }
        return <div className="settings-row" key={index}>
          <label>{t('settingsID')}<input required value={gallery.id} onChange={event => update({id:event.target.value})} /></label>
          <label>{t('settingsLabel')}<input required value={gallery.label} onChange={event => update({label:event.target.value})} /></label>
          <label>{t('locations')}<select required value={gallery.root_id} onChange={event => update({root_id:event.target.value})}>
            <option value="">{t('settingsChoose')}</option>{config.roots.map(root => <option key={root.id} value={root.id}>{root.label || root.id}</option>)}
          </select></label>
          <label>{t('recordDirectory')}<input value={gallery.directory} onChange={event => update({directory:event.target.value})} /></label>
          <button type="button" className="icon-button" aria-label={t('delete')} onClick={() => change({galleries:galleries.filter((_,row) => row !== index)})}><Trash2 size={17}/></button>
        </div>;
      })}
      <button type="button" className="button" onClick={() => change({galleries:[...galleries,{id:'',label:'',root_id:'',directory:''}]})}><Plus size={16}/>{t('settingsGalleryAdd')}</button>
    </fieldset>
    {Object.keys(config.registration_defaults).length ? <fieldset disabled={busy}>
      <legend>{t('settingsRegistration')}</legend>
      <p className="muted">{t('settingsRegistrationHint')}</p>
      {Object.entries(config.registration_defaults).map(([root, defaults]) => {
        const rule = registration[root] ?? defaults;
        function update(values: Partial<Registration>) {
          change({ registration: { ...registration, [root]: { ...rule, ...values } } });
        }
        return <details className="settings-group" key={root}>
          <summary>{rootLabel(root)}</summary>
          <fieldset><legend>{t('settingsSuffixes')}</legend>
            {(rule.output_suffixes ?? []).map((suffix, index, values) => <div className="settings-row" key={index}>
              <label>{t('settingsSuffix')}<input required value={suffix} maxLength={64} onChange={event =>
                update({ output_suffixes: values.map((value, row) => row === index ? event.target.value : value) })} /></label>
              <button type="button" className="icon-button" aria-label={t('delete')} onClick={() =>
                update({ output_suffixes: values.filter((_, row) => row !== index) })}><Trash2 size={17} /></button>
            </div>)}
            <button type="button" className="button" onClick={() =>
              update({ output_suffixes: [...(rule.output_suffixes ?? []), ''] })}><Plus size={16} />{t('settingsSuffixAdd')}</button>
          </fieldset>
          {(['output_directories', 'automatic_replacements'] as const).map(key => {
            const rules = rule[key] ?? [];
            return <fieldset key={key}><legend>{t('settingsRule_' + key)}</legend>
              {rules.map((entry, index) => {
                function changeDirectory(fields: Partial<DirectoryRule>) {
                  update({ [key]: rules.map((item, row) => row === index ? { ...item, ...fields } : item) });
                }
                return <div className="settings-row" key={index}>
                  <label>{t('settingsSourceDir')}<input required value={entry.source_directory} onChange={event =>
                    changeDirectory({ source_directory: event.target.value })} /></label>
                  <label>{t('settingsOutputDir')}<input required value={entry.output_directory} onChange={event =>
                    changeDirectory({ output_directory: event.target.value })} /></label>
                  <button type="button" className="icon-button" aria-label={t('delete')} onClick={() =>
                    update({ [key]: rules.filter((_, row) => row !== index) })}><Trash2 size={17} /></button>
                </div>;
              })}
              <button type="button" className="button" disabled={rules.length >= 16} onClick={() =>
                update({ [key]: [...rules, { source_directory: '', output_directory: '' }] })}><Plus size={16} />{t('settingsRuleAdd')}</button>
            </fieldset>;
          })}
        </details>;
      })}
    </fieldset> : null}
    {Object.keys(config.media_defaults).length ? <fieldset disabled={busy}>
      <legend>{t('settingsMedia')}</legend>
      {Object.entries(config.media_defaults).map(([root, mode]) => <label className="settings-check" key={root}>
        <input type="checkbox" checked={(dispatch[root] ?? mode) === 'automatic'} onChange={event =>
          change({ dispatch: { ...dispatch, [root]: event.target.checked ? 'automatic' : 'manual' } })} />
        <span>{rootLabel(root)} · {t('settingsAutoDispatch')}</span>
      </label>)}
    </fieldset> : null}
    <button type="submit" className="primary" disabled={busy || Object.keys(edited).length === 0}><Save size={17} />{t('settingsSave')}</button>
  </form>;
}
