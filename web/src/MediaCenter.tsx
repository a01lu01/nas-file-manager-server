import { useEffect, useState, useRef, type ReactNode } from 'react';
import {
  Activity,
  SlidersHorizontal,
  ListOrdered,
  History,
  RefreshCw,
  Plus,
  Server,
  KeyRound,
  ChevronRight,
  Check,
} from 'lucide-react';
import type { Translate } from './i18n';
import { bytes, request, post, reason, query, type Root, type VideoMapping } from './api';
import { Modal, ErrorMessage, Empty } from './components';
import {
  nodeName,
  nodeState,
  kinds,
  phases,
  editablePreset,
  waitingReason,
  nextAllow,
  type Kind,
  type NodeInfo,
  type Dashboard,
  type Task,
  type Policy,
  type Preset,
} from './media-center-model';

const endpoint = 'admin/media-center';
const views = [
  ['mcNodes', Activity],
  ['mcQueue', ListOrdered],
  ['mcHistory', History],
  ['mcRules', SlidersHorizontal],
] as const;
const date = (ms?: number) => (ms ? new Date(ms).toLocaleString() : '—');
const size = (value?: number | null) => (value == null ? '—' : bytes(value));
const percent = (value?: number | null) => (value == null ? '—' : Math.round(value) + '%');
const profile = (p: { name: string; revision: string }) => p.name + ' · ' + p.revision.slice(0, 10);
function actions(t: Translate, close: () => void, disabled: boolean, submit = 'save') {
  return (
    <div className="modal-actions">
      <button type="button" className="button" onClick={close}>
        {t('cancel')}
      </button>
      <button className="primary" disabled={disabled}>
        {t(submit)}
      </button>
    </div>
  );
}
type Update = (payload: Record<string, unknown>) => Promise<void>;
type EditorProps = { t: Translate; busy: boolean; save: Update; close: () => void };
function NodeForm({
  node,
  all,
  rootName,
  t,
  close,
  busy,
  save,
}: EditorProps & { node?: NodeInfo; all: string[]; rootName: (id: string) => string }) {
  const [p, set] = useState<Policy>(
    node?.policy ?? {
      state: 'paused',
      mode: 'managed',
      roots: [],
      allow: ['verification', 'encoding'],
      gpu: false,
    },
  );
  const patch = (v: Partial<Policy>) => set((old) => ({ ...old, ...v }));
  const roots = node?.allowed_roots ?? all;
  return (
    <form
      className="mc-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (
          node &&
          p.state === 'disabled' &&
          node.policy.state !== 'disabled' &&
          !window.confirm(t('mcCareful'))
        )
          return;
        void save({ op: node ? 'policy' : 'register', id: node?.principal, policy: p });
      }}
    >
      <label>
        {t('mcLabel')}
        <input maxLength={40} value={p.label ?? ''} onChange={(e) => patch({ label: e.target.value })} />
      </label>
      <div className="mc-inline">
        <label>
          {t('mcMode')}
          <select disabled={!!node} value={p.mode} onChange={(e) => patch({ mode: e.target.value })}>
            <option value="managed">{t('mcManaged')}</option>
            <option value="observe">{t('mcObserve')}</option>
          </select>
        </label>
        <label>
          {t('mcAction')}
          <select value={p.state} onChange={(e) => patch({ state: e.target.value })}>
            <option value="paused">{t('mcPaused')}</option>
            <option value="ready">{t('mcReady')}</option>
            <option value="disabled">{t('mcDisabled')}</option>
          </select>
        </label>
      </div>
      <fieldset>
        <legend>{t('mcRoots')}</legend>
        {roots.map((r) => (
          <label key={r}>
            <input
              type="checkbox"
              checked={p.roots.includes(r)}
              onChange={(e) =>
                patch({ roots: e.target.checked ? [...p.roots, r] : p.roots.filter((x) => x !== r) })
              }
            />
            {rootName(r)}
          </label>
        ))}
      </fieldset>
      <fieldset>
        <legend>{t('mcKinds')}</legend>
        {(Object.keys(kinds) as Kind[]).map((k) => (
          <label key={k}>
            <input
              type="checkbox"
              checked={p.allow.includes(k)}
              onChange={(e) => patch({ allow: nextAllow(p.allow, k, e.target.checked) })}
            />
            {t(kinds[k])}
          </label>
        ))}
      </fieldset>
      {p.mode === 'managed' && (
        <label className="mc-check">
          <input type="checkbox" checked={p.gpu} onChange={(e) => patch({ gpu: e.target.checked })} />
          {t('mcGPU')}
        </label>
      )}
      {actions(t, close, busy || p.roots.length === 0 || p.roots.length > 32)}
    </form>
  );
}
function PresetForm({ t, busy, save, close, initial }: EditorProps & { initial?: Preset }) {
  const [p, set] = useState(() => editablePreset(initial));
  const [name, setName] = useState(initial?.name ?? 'course-avc');
  return (
    <form
      className="mc-form"
      onSubmit={(e) => {
        e.preventDefault();
        void save({ op: 'preset', profile: { name, settings: p } });
      }}
    >
      <label>
        {t('mcPreset')}
        <input
          required
          maxLength={36}
          pattern="[a-z0-9]+(-[a-z0-9]+)*"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </label>
      <div className="mc-inline">
        <label>
          {t('mcCores')}
          <select value={p.encoder} onChange={(e) => set({ ...p, encoder: e.target.value })}>
            <option>libx264</option>
            <option>libx265</option>
          </select>
        </label>
        <label>
          {t('mcSpeed')}
          <select value={p.preset} onChange={(e) => set({ ...p, preset: e.target.value })}>
            {'ultrafast superfast veryfast faster fast medium slow slower veryslow placebo'
              .split(' ')
              .map((s) => (
                <option key={s}>{s}</option>
              ))}
          </select>
        </label>
        {(
          [
            ['crf', 'CRF', 51],
            ['threads', 'mcThreads', 512],
            ['max_short_edge', 'mcShort', 8192],
            ['max_fps', 'mcFPS', 240],
            ['keyframe_interval_seconds', 'mcInterval', 60],
          ] as const
        ).map(([key, label, max]) => (
          <label key={key}>
            {label === 'CRF' ? label : t(label)}
            <input
              required
              type="number"
              min={key === 'threads' ? 1 : 0}
              max={max}
              step={key === 'max_short_edge' ? 2 : 1}
              value={p[key]}
              onChange={(e) => set({ ...p, [key]: Number(e.target.value) })}
            />
          </label>
        ))}
      </div>
      <p>{t('mcPresetNote')}</p>
      {actions(t, close, busy, 'mcAddPreset')}
    </form>
  );
}
function DispatchForm({
  t,
  roots,
  d,
  close,
  busy,
  submit,
}: {
  t: Translate;
  roots: Root[];
  d: Dashboard;
  busy: boolean;
  close: () => void;
  submit: (v: VideoMapping, p: Preset, key: string) => void;
}) {
  const choices = roots.filter(
    (r) => r.capabilities?.includes('media.verification.manage') && d.roots.includes(r.id),
  );
  const [root, pick] = useState(choices[0]?.id ?? '');
  const [term, search] = useState('');
  const [selection, choose] = useState('');
  const [videos, setList] = useState<VideoMapping[]>([]);
  const [index, setIndex] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, err] = useState('');
  const [token] = useState(() => crypto.randomUUID());
  useEffect(() => {
    if (!root) return;
    const ctrl = new AbortController();
    setLoading(true);
    setList([]);
    choose('');
    err('');
    const timer = setTimeout(() => {
      request<{ videos: VideoMapping[] }>('videos?' + query({ root, q: term.trim() }), { signal: ctrl.signal })
        .then((v) => {
          if (!ctrl.signal.aborted) setList(v.videos.filter((item) => item.state === 'tracked' && item.path));
        })
        .catch((e) => {
          if (!ctrl.signal.aborted) err(reason(e));
        })
        .finally(() => {
          if (!ctrl.signal.aborted) setLoading(false);
        });
    }, 250);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  }, [root, term]);
  const video = videos.find((x) => x.id === selection && x.root_id === root);
  return (
    <form
      className="mc-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (video) submit(video, d.presets[index], token + '-' + video.id + '-' + index);
      }}
    >
      <select aria-label={t('mcRoots')} value={root} onChange={(e) => pick(e.target.value)}>
        {choices.map((r) => (
          <option value={r.id} key={r.id}>
            {r.label || r.id}
          </option>
        ))}
      </select>
      <input
        type="search"
        placeholder={t('mcSearch')}
        aria-label={t('mcSearch')}
        value={term}
        onChange={(e) => search(e.target.value)}
      />
      {error ? (
        <ErrorMessage t={t} code={error} />
      ) : loading ? (
        <p>{t('loading')}</p>
      ) : !videos.length ? (
        <p>{t('mcEmpty')}</p>
      ) : (
        <div className="mc-list">
          {videos.map((v) => (
            <label className="mc-check" key={v.id}>
              <input type="radio" name="video" checked={selection === v.id} onChange={() => choose(v.id)} />
              {v.path}
            </label>
          ))}
        </div>
      )}
      <label>
        {t('mcPreset')}
        <select value={index} onChange={(e) => setIndex(Number(e.target.value))}>
          {d.presets.map((p, i) => (
            <option key={i} value={i}>
              {profile(p)}
            </option>
          ))}
        </select>
      </label>
      <p>{t('mcStaged')}</p>
      {actions(t, close, busy || !video || !d.presets[index], 'mcStart')}
    </form>
  );
}
function Fact({ title, children, value }: { title: string; children: ReactNode; value?: number | null }) {
  const fill = value != null && Number.isFinite(value) ? Math.min(100, Math.max(0, value)) : null;
  return (
    <div>
      <dt>
        {fill != null && (
          <svg className="mc-meter" viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
            <circle cx="12" cy="12" r="9" />
            <circle
              cx="12"
              cy="12"
              r="9"
              pathLength="100"
              strokeDasharray={`${fill} 100`}
              transform="rotate(-90 12 12)"
            />
          </svg>
        )}
        {title}
      </dt>
      <dd>{children}</dd>
    </div>
  );
}
export function NodePanel({
  n,
  t,
  edit,
  rotate,
}: {
  n: NodeInfo;
  t: Translate;
  edit: () => void;
  rotate: () => void;
}) {
  const b = n.snapshot?.report;
  const state = nodeState(n);
  return (
    <article className="mc-panel">
      <header>
        <Server size={19} />
        <strong>{nodeName(n)}</strong>
        <span className={'mc-badge ' + state}>{t(state)}</span>
      </header>
      <small>
        {n.principal}
        {b?.version && b.build ? ' · ' + b.version + ' (' + b.build + ')' : ''}
      </small>
      {b ? (
        <>
          <dl>
            <Fact title="CPU" value={b.system.cpu}>
              {percent(b.system.cpu)}
            </Fact>
            <Fact
              title={t('mcMemory')}
              value={b.system.ram > 0 ? (100 * b.system.available) / b.system.ram : null}
            >
              {b.system.ram > 0 ? size(b.system.available) + ' / ' + size(b.system.ram) : '—'}
            </Fact>
            <Fact title={t('mcSlots')} value={n.online && b.slots > 0 ? (100 * b.free_slots) / b.slots : null}>
              {n.online ? b.free_slots : '—'} / {b.slots}
            </Fact>
            <Fact title={t('mcBudget')}>{size(b.work_available_bytes)}</Fact>
            <Fact title={t('mcData')}>{size(b.disk_free_bytes)}</Fact>
            <Fact title={t('mcAction')}>
              {t(b.intake === 'auto' ? 'mcAutoLocal' : b.intake === 'manual' ? 'mcManualLocal' : 'mcPaused')}
            </Fact>
            {b.system.adapters?.map((g) => (
              <Fact key={g.index} value={g.load} title={'GPU ' + g.index + ' · ' + g.name}>
                {percent(g.load)} · {size(g.used)} / {size(g.total)}
              </Fact>
            ))}
          </dl>
          {(b.system.limits?.milliCpu != null ||
            b.system.limits?.memoryBytes != null ||
            b.system.limits?.cpus) && (
            <small>
              {t('mcProcessBudget')} · CPU{' '}
              {b.system.limits?.milliCpu != null ? b.system.limits.milliCpu / 1000 : '—'}
              {b.system.limits?.cpus && ' (' + b.system.limits.cpus + ')'} · {t('mcMemory')}{' '}
              {size(b.system.limits?.remainingBytes)} / {size(b.system.limits?.memoryBytes)}
            </small>
          )}
          {!!b.profiles?.length && (
            <small>
              {t('mcCurrent')} · {b.profiles.map(profile).join(', ')}
            </small>
          )}
          {!!b.rejected?.length && (
            <small>
              {t('mcRejected')} · {b.rejected.map(profile).join(', ')}
            </small>
          )}
          <small>
            {t('mcLastSample')} · {date(b.system.sampledAt)}
          </small>
          <small>
            {t('mcSample')} · {date(n.snapshot?.received_ms)}
          </small>
        </>
      ) : null}
      <footer>
        {n.policy.mode !== 'legacy' && (
          <button className="button" onClick={edit}>
            <SlidersHorizontal size={15} />
            {t('mcNodeAccess')}
          </button>
        )}
        {n.rotatable && (
          <button className="text-button" onClick={rotate}>
            <KeyRound size={15} />
            {t('mcRotate')}
          </button>
        )}
      </footer>
    </article>
  );
}
function TaskList({
  d,
  t,
  history,
  rootName,
  inspect,
  save,
  busy,
}: {
  d: Dashboard;
  t: Translate;
  history: boolean;
  rootName: (s: string) => string;
  inspect: (s: string) => void;
  save: Update;
  busy: boolean;
}) {
  const [filter, set] = useState<Record<string, string>>({});
  const filtered = d.tasks.filter((task) => history !== ['queued', 'leased'].includes(task.state));
  const rows = filtered.filter(
    (task) =>
      (!filter.root || task.root === filter.root) &&
      (!filter.worker || task.worker === filter.worker) &&
      (!filter.kind || task.kind === filter.kind) &&
      (!filter.state || task.state === filter.state),
  );
  const node = (id: string) => d.nodes.find((n) => n.principal === id);
  return (
    <>
      <div className="mc-toolbar">
        {(
          [
            ['root', 'mcRoots'],
            ['worker', 'mcNode'],
            ['kind', 'mcKinds'],
            ['state', 'mcStatus'],
          ] as const
        ).map(([key, label]) => (
          <label key={key}>
            {t(label)}
            <select onChange={(e) => set({ ...filter, [key]: e.target.value })} value={filter[key] ?? ''}>
              <option value="">{t('mcAll')}</option>
              {[...new Set([...filtered.map((v) => v[key]), filter[key]])].filter(Boolean).map((v) => (
                <option key={v} value={v}>
                  {key === 'root'
                    ? rootName(v)
                    : key === 'worker'
                      ? node(v)?.policy.label || v
                      : t(key === 'state' ? phases[v] : kinds[v as Kind])}
                </option>
              ))}
            </select>
          </label>
        ))}
      </div>
      {!rows.length ? (
        <Empty>{t('mcEmpty')}</Empty>
      ) : (
        <div className="mc-panel mc-table">
          {rows.map((task) => {
            const worker = node(task.worker);
            const active =
              task.state === 'leased' && worker?.online
                ? worker.snapshot?.report.running?.find((r) => r.task_id === task.id)
                : undefined;
            return (
              <div className="mc-row" key={task.id}>
                <button className="mc-identity" onClick={() => inspect(task.id)}>
                  <strong>
                    {t(kinds[task.kind])} · {rootName(task.root)}
                  </strong>
                  <small>
                    {task.id.slice(0, 12)} · {date(task.updated_ms)}
                  </small>
                </button>
                <div>
                  {worker ? nodeName(worker) : task.worker || '—'}
                  <small>{task.profile ? profile(task.profile) : t(kinds[task.kind])}</small>
                </div>
                <div>
                  <span className="mc-badge">{t(phases[active?.phase || task.state] ?? 'mcUnknown')}</span>
                  {active && active.total > 0 && (
                    <progress aria-label={t('mcTask')} value={active.done} max={active.total} />
                  )}
                  <small>
                    {task.state === 'queued'
                      ? t(waitingReason(task, d))
                      : task.outcome
                        ? t(phases[task.outcome] ?? 'mcUnknown')
                        : ''}
                  </small>
                </div>
                <footer>
                  {task.state === 'queued' && (
                    <select
                      disabled={busy}
                      value={task.priority}
                      aria-label={t('mcPriority')}
                      onChange={(e) =>
                        void save({ op: 'priority', id: task.id, priority: Number(e.target.value) })
                      }
                    >
                      {['mcLow', 'mcNormal', 'mcHigh'].map((s, i) => (
                        <option key={s} value={i - 1}>
                          {t(s)}
                        </option>
                      ))}
                    </select>
                  )}
                  {!history && (
                    <button
                      className="text-button"
                      disabled={busy}
                      onClick={() =>
                        window.confirm(t('cancelTask') + '?') && void save({ op: 'cancel', id: task.id })
                      }
                    >
                      {t('cancelTask')}
                    </button>
                  )}
                  {['cancelled', 'attempts_exhausted'].includes(task.state) && (
                    <button
                      className="text-button"
                      disabled={busy}
                      onClick={() => void save({ op: 'retry', id: task.id })}
                    >
                      {t('retry')}
                    </button>
                  )}
                  <button className="icon-button" aria-label={t('details')} onClick={() => inspect(task.id)}>
                    <ChevronRight size={17} />
                  </button>
                </footer>
              </div>
            );
          })}
        </div>
      )}
      <small>{t('mcLimits')}</small>
    </>
  );
}

type Edit = {
  action: 'register' | 'policy' | 'preset' | 'dispatch' | 'detail';
  node?: NodeInfo;
  item?: Preset;
  id?: string;
};
export default function MediaCenter({
  t,
  roots,
  initialID,
  rules,
}: {
  t: Translate;
  roots: Root[];
  initialID: string;
  rules: () => void;
}) {
  const [tab, view] = useState<number>(initialID ? 1 : 0);
  const [d, setData] = useState<Dashboard>();
  const [detail, setDetail] = useState<Task>();
  const [form, show] = useState<Edit | undefined>(initialID ? { action: 'detail', id: initialID } : undefined);
  const [secret, reveal] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [reload, refresh] = useState(0);
  const [notice, announce] = useState('');
  const gate = useRef(false);
  const rootName = (id: string) => roots.find((r) => r.id === id)?.label || id;
  const close = () => {
    if (!gate.current) {
      show(undefined);
      reveal('');
      setDetail(undefined);
      setError('');
    }
  };
  useEffect(() => {
    if (secret || busy || (form && form.action !== 'detail')) return;
    const ctrl = new AbortController();
    let timer: number;
    async function load() {
      try {
        if (document.visibilityState !== 'hidden') {
          const latest = await request<Dashboard>(
            endpoint +
              '?' +
              query({ ...(form?.id ? { id: form.id } : {}), ...(tab < 2 || form?.id ? { watch: '1' } : {}) }),
            {
              signal: ctrl.signal,
            },
          );
          if (ctrl.signal.aborted) return;
          if (form?.id) {
            setDetail(latest.tasks[0]);
            if (!latest.tasks.length) {
              setError('not_found');
              return;
            }
          } else setData(latest);
          setError('');
        }
      } catch (e) {
        if (!ctrl.signal.aborted) setError(reason(e));
      } finally {
        if (!ctrl.signal.aborted) timer = window.setTimeout(load, tab < 2 || form ? 5000 : 30000);
      }
    }
    void load();
    return () => {
      ctrl.abort();
      window.clearTimeout(timer);
    };
  }, [reload, form, busy, secret, tab]);
  async function update(
    command: Record<string, unknown>,
    dispatch?: { v: VideoMapping; p: Preset; key: string },
  ) {
    if (!d || gate.current) return;
    gate.current = true;
    setBusy(true);
    setError('');
    announce('');
    try {
      if (dispatch) {
        const { v, p, key } = dispatch;
        await post(
          'videos/' + encodeURIComponent(v.id) + '/encoding/checks',
          {
            root_id: v.root_id,
            mapping_revision: v.mapping_revision,
            profile: { name: p.name, revision: p.revision },
          },
          undefined,
          key,
        );
        view(1);
        announce('mcQueuedOK');
      } else {
        const result = await post<{ key?: string }>(endpoint, { ...command, revision: d.revision });
        if (result.key) reveal(result.key);
        announce('mcApplied');
      }
      show(undefined);
      refresh((x) => x + 1);
    } catch (e) {
      setError(reason(e));
    } finally {
      gate.current = false;
      setBusy(false);
    }
  }
  const problem = error && <ErrorMessage code={error} t={t} />;
  if (form?.action === 'detail')
    return (
      <Modal title={t('details')} t={t} onClose={close}>
        {problem}
        {detail ? (
          <div className="mc-form">
            <strong>
              {t(kinds[detail.kind])} · {rootName(detail.root)}
            </strong>
            <small>{detail.id}</small>
            <p>
              {t(phases[detail.state] ?? 'mcUnknown')} · {date(detail.updated_ms)}
            </p>
            {detail.profile && (
              <p>
                {t('mcPreset')} · {profile(detail.profile)}
              </p>
            )}
            <p>
              {t('mcResult')} · {detail.output ? t(phases[detail.output] ?? 'mcUnknown') : '—'}
            </p>
            {(detail.kind === 'encoding' || detail.kind === 'automatic_encoding') && (
              <p>
                {t('mcActualBackend')} ·{' '}
                {detail.execution_backend === 'cpu'
                  ? 'CPU'
                  : detail.execution_backend === 'nvdec-nvenc'
                    ? 'GPU · NVDEC / NVENC'
                    : t('mcUnknown')}
              </p>
            )}
            <strong>{t('mcAttempts')}</strong>
            {detail.attempts?.map((a) => (
              <div key={a.id}>
                <span>
                  {a.worker} · {t(phases[a.state] ?? 'mcUnknown')}
                </span>
                <small>
                  {date(a.started_ms)}{' '}
                  {a.ended_ms ? ' · ' + Math.round((a.ended_ms - a.started_ms) / 1000) + ' s' : ''}
                </small>
              </div>
            )) ?? '—'}
          </div>
        ) : (
          !error && <Empty loading>{t('loading')}</Empty>
        )}
      </Modal>
    );
  if (!d)
    return (
      <>
        {problem || <Empty loading>{t('loading')}</Empty>}
        <button className="text-button" onClick={() => refresh((x) => x + 1)}>
          {t('retry')}
        </button>
      </>
    );
  const editor = { t, close, busy, save: update };
  const stats = [
    ['mcOnline', d.nodes.filter((n) => n.online).length + ' / ' + d.nodes.length],
    ['mcFree', d.nodes.filter((n) => n.available).length],
    ['mcQueued', d.tasks.filter((x) => x.state === 'queued').length],
    ['mcTransfer', d.active_transfers + ' / ' + d.transfers],
  ] as const;
  const canStart =
    d.output_enabled &&
    d.presets.length > 0 &&
    roots.some((r) => d.roots.includes(r.id) && r.capabilities?.includes('media.verification.manage'));
  return (
    <div className="mc">
      <dl className="mc-stats">
        {stats.map(([key, value]) => (
          <Fact key={key} title={t(key)}>
            {value}
          </Fact>
        ))}
      </dl>
      <div className="mc-toolbar">
        <nav aria-label={t('mediaCenter')}>
          {views.map(([key, Icon], i) => (
            <button
              key={key}
              aria-pressed={tab === i}
              onClick={() => {
                view(i);
                announce('');
              }}
            >
              <Icon size={16} />
              {t(key)}
            </button>
          ))}
        </nav>
        <footer>
          <button className="button" disabled={busy} onClick={() => refresh((x) => x + 1)}>
            <RefreshCw size={15} />
            {t('refresh')}
          </button>
          {tab === 0 && (
            <button
              className="primary"
              disabled={busy || !d.roots.length}
              onClick={() => show({ action: 'register' })}
            >
              <Plus size={16} />
              {t('mcNew')}
            </button>
          )}
          {tab === 1 && (
            <button
              className="primary"
              disabled={busy || !canStart}
              onClick={() => show({ action: 'dispatch' })}
            >
              <Plus size={16} />
              {t('mcStart')}
            </button>
          )}
        </footer>
      </div>
      {!form && problem}
      {notice && !form && !error && (
        <p role="status">
          <Check size={15} />
          {t(notice)}
        </p>
      )}
      {!d.roots.length && <p>{t('mcNoRoots')}</p>}
      {tab === 0 && (
        <div className="mc-grid">
          {d.nodes.map((n) => (
            <NodePanel
              key={n.principal}
              n={n}
              t={t}
              edit={() => show({ action: 'policy', node: n })}
              rotate={() => {
                if (window.confirm(t('mcCareful'))) void update({ op: 'rotate', id: n.principal });
              }}
            />
          ))}
        </div>
      )}
      {tab === 1 && !canStart && <small>{!d.presets.length ? t('mcPresetNote') : t('mcNoRoots')}</small>}
      {(tab === 1 || tab === 2) && (
        <TaskList
          key={tab}
          d={d}
          t={t}
          history={tab === 2}
          rootName={rootName}
          inspect={(id) => show({ action: 'detail', id })}
          save={update}
          busy={busy}
        />
      )}
      {tab === 3 && (
        <>
          <div className="mc-panel">
            <header>
              <strong>{t('mcRules')}</strong>
              {d.has_rules && (
                <button className="button" onClick={rules}>
                  {t('mcSetRules')}
                  <ChevronRight size={15} />
                </button>
              )}
            </header>
            {!d.has_rules && <p>{t('mcNoDispatch')}</p>}
            <p>{t('mcStaged')}</p>
            {d.max_transfers > 0 && (
              <label>
                {t('mcTransfer')}{' '}
                <select
                  disabled={busy}
                  value={d.transfers}
                  onChange={(e) => void update({ op: 'transfers', transfers: Number(e.target.value) })}
                >
                  {Array.from({ length: d.max_transfers }, (_, i) => (
                    <option key={i}>{i + 1}</option>
                  ))}
                </select>
              </label>
            )}
          </div>
          <div className="mc-panel">
            <header>
              <strong>{t('mcPreset')}</strong>
              <button
                className="button"
                disabled={d.presets.length >= 16}
                onClick={() => show({ action: 'preset' })}
              >
                <Plus size={14} />
                {t('mcAddPreset')}
              </button>
            </header>
            <p>{t('mcPresetNote')}</p>
            {d.presets.map((p) => (
              <button
                className="mc-preset"
                disabled={d.presets.length >= 16}
                key={p.name + p.revision}
                onClick={() => show({ action: 'preset', item: p })}
              >
                <strong>{profile(p)}</strong>
                <span>
                  {p.settings.encoder} · {p.settings.preset} · CRF {p.settings.crf} · {p.settings.threads}{' '}
                  {t('mcThreads')} {p.settings.max_short_edge ? ' · ' + p.settings.max_short_edge + ' px' : ''}{' '}
                  {p.settings.max_fps ? ' · ' + p.settings.max_fps + ' fps' : ''}
                </span>
                <ChevronRight size={15} />
              </button>
            ))}
          </div>
        </>
      )}
      {form && (
        <Modal
          title={t(
            { register: 'mcNew', policy: 'mcNodeAccess', dispatch: 'mcStart', preset: 'mcPreset' }[form.action],
          )}
          t={t}
          busy={busy}
          onClose={close}
        >
          {problem}
          {(form.action === 'register' || form.action === 'policy') && (
            <NodeForm {...editor} node={form.node} all={d.roots} rootName={rootName} />
          )}
          {form.action === 'preset' && <PresetForm {...editor} initial={form.item} />}
          {form.action === 'dispatch' && (
            <DispatchForm
              t={t}
              d={d}
              roots={roots}
              busy={busy}
              close={close}
              submit={(v, p, key) => void update({}, { v, p, key })}
            />
          )}
        </Modal>
      )}
      {secret && (
        <Modal title={t('mcKey')} t={t} onClose={close}>
          <div className="mc-form">
            <p>{t('mcKeyHint')}</p>
            <input aria-label={t('mcKey')} readOnly onFocus={(e) => e.target.select()} value={secret} />
            <button className="button" onClick={close}>
              {t('close')}
            </button>
          </div>
        </Modal>
      )}
    </div>
  );
}
