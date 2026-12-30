import { useEffect, useRef, useState } from 'react';
import { HardDrive, ListFilter, RefreshCw } from 'lucide-react';
import { bytes, post, reason, request } from './api';
import { CardHeading } from './admin-ui';
import { ErrorMessage, Modal } from './components';
import { nodeName, type Dashboard, type EffectiveRuleEntry } from './media-center-model';
import type { Translate } from './i18n';

const endpoint = 'admin/media-center/';
export type Hold = { task: string; attempt: string; size: number; written: number; reason: string; proof?: string };
export type Capacity = {
  usage: { count: number; reserved: number; written: number; receiving: number; verified: number };
  available: number;
  capacity: number;
  reserve: number;
  retain_hours: number;
  max_upload: number;
  auto_reclaim?: boolean;
  items: Hold[];
};
export type Scan = {
  next: string;
  added: number;
  skipped: number;
  checked: number;
  excluded_output?: number;
  excluded_term?: number;
};
export type Estimate = {
  paused?: boolean;
  page: number;
  groups?: Record<string, number>;
  manual_confirm?: number;
  encode_count?: number;
  count: number;
  small: number;
  large: number;
  unconfirmed: number;
  excluded: number;
  excluded_output?: number;
  excluded_term?: number;
  bytes: number;
  largest: number;
  truncated: boolean;
  proof: string;
  remaining: number;
  active?: string;
};

function Metrics({ entries }: { entries: [string, string | number][] }) {
  return (
    <dl className="mf-metrics">
      {entries.map(([name, value]) => (
        <div key={name}>
          <dt>{name}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}

export function formatSaveModeLabel(
  t: Translate,
  mode?: 'stage' | 'source' | 'directory',
  saveDirectory?: string,
): string {
  if (mode === 'source') return t('mpSaveMode_source');
  if (mode === 'directory') {
    const dir = saveDirectory?.trim();
    return dir ? `${t('mpSaveMode_directory')} · ${dir}` : t('mpSaveMode_directory');
  }
  return t('mpSaveMode_stage');
}

export function MediaStorageView({
  snapshot,
  page,
  error,
  saving,
  t,
  onRefresh,
  onPage,
  onChoose,
}: {
  snapshot?: Capacity;
  page: number;
  error: string;
  saving: boolean;
  t: Translate;
  onRefresh: () => void;
  onPage: (next: number) => void;
  onChoose: (item: Hold) => void;
}) {
  const usage = snapshot?.usage;
  return (
    <section className="settings-card">
      <CardHeading icon={HardDrive} title={t('mfStorage')} description={t('mfStorageHint')}>
        <button className="button" disabled={saving} onClick={onRefresh}>
          <RefreshCw size={15} />{t('refresh')}
        </button>
      </CardHeading>
      <div className="settings-card-body mf-stack">
        {error && <ErrorMessage t={t} code={error} />}
        {!snapshot && !error && <p role="status">{t('loading')}</p>}
        {usage && snapshot && (
          <>
            <Metrics
              entries={[
                [t('mfReserved'), bytes(usage.reserved) + ' / ' + bytes(snapshot.capacity)],
                [t('mfWritten'), bytes(usage.written)],
                [t('mfInFlight'), bytes(usage.receiving)],
                [t('mfVerified'), bytes(usage.verified)],
                [t('mfAvailable'), bytes(snapshot.available)],
                [t('mfReserve'), bytes(snapshot.reserve)],
                [t('mfSingle'), bytes(snapshot.max_upload)],
                [t('mfAutoReclaimStatus'), t(snapshot.auto_reclaim ? 'mpOn' : 'mpOff')],
              ]}
            />
            {!snapshot.available && <p role="status" className="settings-inline-hint">{t('mfWait')}</p>}
            <details className="mf-details">
              <summary>{t('mfPreview', { n: usage.count, hours: snapshot.retain_hours })}</summary>
              <p className="settings-inline-hint">{t('mfReclaimHint')}</p>
              <p className="settings-inline-hint">
                {t('mfThisPage', {
                  disk: bytes(snapshot.items.reduce((size, i) => size + (i.proof && i.reason !== 'resume' ? i.written : 0), 0)),
                  quota: bytes(snapshot.items.reduce((size, i) => size + (i.proof ? i.size : 0), 0)),
                })}
              </p>
              {snapshot.items.map(item => (
                <div className="mf-row" key={item.task + item.attempt}>
                  <div>
                    <strong>{item.task.slice(0, 10)} · {item.attempt.slice(0, 8)}</strong>
                    <small>{t('mfWritten')} {bytes(item.written)} / {bytes(item.size)}</small>
                  </div>
                  <span>{t('mfReason_' + item.reason)}</span>
                  {item.proof && (
                    <button className="button" disabled={saving} onClick={() => onChoose(item)}>
                      {t('mfReclaim')} · {bytes(item.size)}
                    </button>
                  )}
                </div>
              ))}
              {(page > 0 || usage.count > 25) && (
                <div className="mf-actions">
                  <button className="button" disabled={!page || saving} onClick={() => onPage(page - 1)}>{t('mfPrev')}</button>
                  <span>{page + 1} / {Math.ceil(usage.count / 25)}</span>
                  <button className="button" disabled={saving || (page + 1) * 25 >= usage.count} onClick={() => onPage(page + 1)}>{t('mfNext')}</button>
                </div>
              )}
            </details>
          </>
        )}
      </div>
    </section>
  );
}

export function MediaStorage({ t }: { t: Translate }) {
  const [snapshot, setSnapshot] = useState<Capacity>();
  const [page, setPage] = useState(0);
  const [version, refresh] = useState(0);
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [selected, choose] = useState<Hold>();
  const lock = useRef(false);
  useEffect(() => {
    const ctrl = new AbortController();
    setSnapshot(undefined);
    setError('');
    request<Capacity>(endpoint + 'storage?offset=' + page * 25, { signal: ctrl.signal })
      .then(data => {
        if (ctrl.signal.aborted) return;
        if (page && !data.items.length) setPage(page - 1);
        else setSnapshot(data);
      })
      .catch(err => {
        if (!ctrl.signal.aborted) setError(reason(err));
      });
    return () => ctrl.abort();
  }, [page, version]);

  async function reclaim(item: Hold) {
    if (lock.current || !item.proof) return;
    lock.current = true;
    setSaving(true);
    setError('');
    try {
      await post(endpoint + 'storage', { task: item.task, attempt: item.attempt, proof: item.proof, confirm: true });
      refresh(v => v + 1);
    } catch (err) {
      setError(reason(err));
    } finally {
      choose(undefined);
      setSaving(false);
      lock.current = false;
    }
  }

  return (
    <>
      <MediaStorageView
        snapshot={snapshot}
        page={page}
        error={error}
        saving={saving}
        t={t}
        onRefresh={() => refresh(v => v + 1)}
        onPage={setPage}
        onChoose={choose}
      />
      {selected && (
        <Modal t={t} title={t('mfReclaim')} busy={saving} onClose={() => choose(undefined)}>
          <p>{t(selected.reason === 'empty' ? 'mfEmptyWarn' : 'mfDeleteWarn', { size: bytes(selected.size) })}</p>
          <p className="settings-inline-hint">{selected.task} · {selected.attempt.slice(0, 8)}</p>
          <div className="modal-actions">
            <button className="button" disabled={saving} onClick={() => choose(undefined)}>{t('cancel')}</button>
            <button type="button" className="danger" disabled={saving} onClick={() => void reclaim(selected)}>{t('mfReclaim')}</button>
          </div>
        </Modal>
      )}
    </>
  );
}

export function HistoryPreviewMetrics({ data, t }: { data: Estimate; t: Translate }) {
  const hasBreakdown = data.excluded_output !== undefined || data.excluded_term !== undefined;
  return (
    <div className="mf-stack">
      <Metrics
        entries={[
          [t('mfCount'), data.count],
          [t('mfSize'), bytes(data.bytes)],
          [t('mfSmall'), data.small],
          [t('mfLarge'), data.large],
          [t('mfIncomplete'), data.unconfirmed],
          [t('mfExcluded'), data.excluded],
        ]}
      />
      {hasBreakdown ? (
        <p className="settings-inline-hint" role="note">
          {t('mhExcludedBreakdown', {
            output: data.excluded_output ?? 0,
            term: data.excluded_term ?? 0,
          })}
        </p>
      ) : null}
    </div>
  );
}

type Props = { d: Dashboard; rootName: (id: string) => string; t: Translate };
export function HistoryRun(props: Props) {
  const ids = Object.keys(props.d.rules ?? {});
  const [selection, select] = useState('');
  const id = ids.includes(selection) ? selection : ids[0];
  if (!id) return null;
  return (
    <section className="settings-card">
      <CardHeading icon={ListFilter} title={props.t('mfHistory')} description={props.t('mfHistoryHint')} />
      <div className="settings-card-body mf-stack">
        <label className="settings-field">
          <span>{props.t('mfScope')}</span>
          <select value={id} onChange={e => select(e.target.value)}>
            {ids.map(v => <option key={v} value={v}>{props.rootName(v)}</option>)}
          </select>
        </label>
        <BatchControls {...props} key={id + JSON.stringify(props.d.rules?.[id])} id={id} />
      </div>
    </section>
  );
}

function BatchControls({ d, id, t, rootName }: Props & { id: string }) {
  const base = d.rules![id];
  const [folder, setFolder] = useState('');
  const [data, setData] = useState<Estimate>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [review, setReview] = useState(false);
  const [stopped, setStopped] = useState(false);
  const gate = useRef(false);
  const dir = folder ? (base.directory === '.' ? folder : base.directory + '/' + folder) : base.directory;
  const matched: EffectiveRuleEntry | undefined = d.effective_rules?.[id]
    ?.filter(({ rule: v }) => v.directory === '.' || v.directory === dir || dir.startsWith(v.directory + '/'))
    .sort((a, b) => b.rule.directory.split('/').length - a.rule.directory.split('/').length || Number(a.rule.directory === '.') - Number(b.rule.directory === '.'))[0];
  const rule = matched?.rule ?? base;
  const minBytes = rule.min_bytes ?? base.min_bytes;
  const maxBytes = rule.max_bytes;
  const skipBitrate = rule.skip_bitrate_bps ?? base.skip_bitrate_bps;
  const profileRef = rule.profile ?? base.profile;
  const dispatchMode = rule.dispatch ?? base.dispatch;
  const automatic = data ? !!data.encode_count : dispatchMode === 'automatic';
  const [scan, setScan] = useState<Scan>();
  const [confirm, setConfirm] = useState(false);
  const [scanning, setScanning] = useState(false);
  const stop = useRef(false);
  const controller = useRef<AbortController | null>(null);
  useEffect(() => () => { stop.current = true; controller.current?.abort(); }, []);

  async function scanFolder() {
    if (gate.current) return;
    const ctrl = new AbortController();
    controller.current = ctrl;
    gate.current = true;
    stop.current = false;
    setBusy(true);
    setError('');
    setScanning(true);
    setData(undefined);
    setStopped(false);
    let next = scan?.next;
    try {
      do {
        const part: Scan = await post<Scan>(endpoint + 'history', {
          root: id, directory: dir, action: 'discover', proof: next,
        }, ctrl.signal);
        setScan(part);
        next = part.next;
        if (next) await new Promise(resolve => setTimeout(resolve, 200));
      } while (next && !stop.current);
    } catch (err) {
      setError(reason(err));
      setScan(undefined);
    } finally {
      gate.current = false;
      setBusy(false);
      setScanning(false);
    }
  }

  const nodes = d.nodes.filter(n => n.policy.roots.includes(id));
  const required = (data?.largest ?? 0) * (automatic ? 2 : 1);
  async function run(action: 'preview' | 'start' | 'stop' | 'pause' | 'resume', page = data?.page ?? 0) {
    if (gate.current || (action !== 'preview' && !data?.proof)) return;
    gate.current = true;
    setBusy(true);
    setError('');
    setStopped(false);
    try {
      const value = await post<Estimate>(endpoint + 'history', {
        root: id,
        directory: dir,
        page,
        confirm,
        action: action === 'start' && data?.truncated ? 'start_page' : action,
        proof: action === 'preview' ? undefined : data?.proof,
      });
      setData(action === 'stop' ? undefined : value);
      setStopped(action === 'stop');
    } catch (err) {
      setData(undefined);
      setError(reason(err));
    } finally {
      setBusy(false);
      setReview(false);
      setConfirm(false);
      gate.current = false;
    }
  }

  const ruleMetrics: [string, string | number][] = [
    [t('mpRule'), rule.directory],
    [t('mfCurrent'), bytes(minBytes) + ' – ' + (maxBytes ? bytes(maxBytes) : t('mfNoLimit'))],
    [t('mfRate'), skipBitrate / 1e6 + ' Mbps'],
    [t('mcPreset'), profileRef.name + ' · ' + profileRef.revision.slice(0, 8)],
    [t('mfNew'), t(dispatchMode === 'automatic' ? 'mfAutomatic' : (matched ? !matched.manual : dispatchMode !== 'manual' || d.assess_manual?.[id]) ? 'mfAssess' : 'mfHold')],
  ];
  if (matched) {
    ruleMetrics.push([t('mpSaveMode'), formatSaveModeLabel(t, matched.save_mode, matched.save_directory)]);
    if (matched.exclude_terms) {
      ruleMetrics.push([t('mpExcludeTermsShort'), matched.exclude_terms]);
    }
  }

  const scanHasBreakdown = scan && (scan.excluded_output !== undefined || scan.excluded_term !== undefined);

  return (
    <>
      {d.needs_restart && <p className="settings-inline-hint">{t('mfRestart')}</p>}
      <Metrics entries={ruleMetrics} />
      {nodes.map(n => (
        <div className="mf-row" key={n.principal}>
          <strong>{nodeName(n)}</strong>
          <span>
            {t('mfWork')} · {n.online && n.snapshot?.report.work_available_bytes != null
              ? bytes(n.snapshot.report.work_available_bytes) : '—'}
          </span>
        </div>
      ))}
      <label className="settings-field">
        <span>{t('mfRelative')}</span>
        <input
          value={folder}
          placeholder={base.directory === '.' ? t('mfScope') : base.directory}
          disabled={busy || !!scan?.next}
          onChange={e => {
            setScan(undefined);
            setFolder(e.target.value);
            setData(undefined);
            setStopped(false);
            setError('');
          }}
        />
      </label>
      <div className="mf-actions">
        <button className="button" disabled={busy} onClick={() => void run('preview')}>{t('mfEstimate')}</button>
        <button className="button" disabled={busy || d.needs_restart || matched?.history === false || !!data?.remaining} onClick={() => void scanFolder()}>
          {t(scan?.next ? 'mhResume' : 'mhScan')}
        </button>
        {scanning && <button className="button" onClick={() => { stop.current = true; }}>{t('mhPause')}</button>}
        {!busy && scan?.next && (
          <button
            className="button"
            onClick={() => {
              setBusy(true);
              void post(endpoint + 'history', { root: id, directory: dir, action: 'cancel_scan', proof: scan.next })
                .catch(err => setError(reason(err)))
                .finally(() => { setBusy(false); setScan(undefined); });
            }}
          >
            {t('cancel')}
          </button>
        )}
        {scan && (
          <span role="status">
            {t('mhProgress', { n: scan.checked, added: scan.added, skipped: scan.skipped })}
            {scanHasBreakdown
              ? ' · ' + t('mhExcludedBreakdown', { output: scan.excluded_output ?? 0, term: scan.excluded_term ?? 0 })
              : ''}
          </span>
        )}
        {matched && !matched.history && <span role="status">{t('mpHistoryOff')}</span>}
        {stopped && <span role="status">{t('mfStopped')}</span>}
      </div>
      {error && <ErrorMessage code={error} t={t} />}
      {data && (data.remaining ? (
        <>
          <p role="status">{t('mfRemaining', { dir: data.active ?? dir, n: data.remaining })}</p>
          <button className="button" disabled={busy || (!!data.paused && d.needs_restart)} onClick={() => void run(data.paused ? 'resume' : 'pause')}>
            {t(data.paused ? 'mhResume' : 'mhPause')}
          </button>
          <button className="button" disabled={busy} onClick={() => void run('stop')}>{t('mfStop')}</button>
        </>
      ) : (
        <>
          <HistoryPreviewMetrics data={data} t={t} />
          {Object.entries(data.groups ?? {}).map(([group, n]) => (
            <div className="mf-row" key={group}><strong>{group}</strong><span>{n}</span></div>
          ))}
          {!!data.count && <p>{t('mhConditional', { n: data.encode_count ?? 0 })}</p>}
          {(data.truncated || data.page > 0) && (
            <div className="mf-actions">
              <button className="button" disabled={busy || !data.page} onClick={() => void run('preview', data.page - 1)}>{t('shares_prev')}</button>
              <span>{t('mhPage', { n: data.page + 1 })}</span>
              <button className="button" disabled={busy || !data.truncated} onClick={() => void run('preview', data.page + 1)}>{t('shares_next')}</button>
            </div>
          )}
          {!!data.count && <p className="settings-inline-hint">{t('mfNeed', { size: bytes(required) })}</p>}
          {!!required && !nodes.some(n => n.online && (n.snapshot?.report.work_available_bytes ?? 0) >= required) && (
            <p className="settings-inline-hint">{t('mfWorkerWait')}</p>
          )}
          <button className="primary" disabled={busy || !data.count || !!scan?.next || d.needs_restart} onClick={() => setReview(true)}>
            {t(automatic ? 'mfRun' : 'mfRunAssess')}
          </button>
        </>
      ))}
      {review && data && (
        <Modal title={t('mfConfirm')} t={t} busy={busy} onClose={() => { setReview(false); setConfirm(false); }}>
          <strong>{rootName(id)} · {dir}</strong>
          {!!data.manual_confirm && (
            <label>
              <input type="checkbox" checked={confirm} onChange={e => setConfirm(e.target.checked)} />
              {' '}{t('mhConfirm', { n: data.manual_confirm })}
            </label>
          )}
          <p>{t(automatic ? 'mfStartInfo' : 'mfAssessInfo', { n: data.count, size: bytes(data.bytes) })}</p>
          <div className="modal-actions">
            <button className="button" disabled={busy} onClick={() => { setReview(false); setConfirm(false); }}>{t('cancel')}</button>
            <button
              className="primary"
              disabled={busy || d.needs_restart || (!!data.manual_confirm && !confirm)}
              onClick={() => void run('start')}
            >
              {t(automatic ? 'mfRun' : 'mfRunAssess')}
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
