import { useEffect, useState, useRef, type ReactNode } from 'react';
import {
  Activity,
  Clock3,
  Cpu,
  Settings2,
  Layers3,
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
import { MediaStorage, HistoryRun } from './MediaStorage';
import type { Translate } from './i18n';
import { bytes, request, post, reason, query, type Root, type VideoMapping } from './api';
import { CardHeading, StatusBadge, ListSearch, OptionSwitch } from './admin-ui';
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
type Confirm = (title: string, target: string, run: () => void) => void;
type EditorProps = { t: Translate; busy: boolean; save: Update; close: () => void };
function scopeLabel(label: string, prefix?: string) {
  return prefix ? `${label} / ${prefix}` : label;
}

function NodeForm({
  node,
  all,
  rootName,
  t,
  close,
  busy,
  save,
  confirm,
}: EditorProps & { confirm: Confirm; node?: NodeInfo; all: string[]; rootName: (id: string) => string }) {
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
        const submit = () => void save({ op: node ? 'policy' : 'register', id: node?.principal, policy: p });
        if (node && p.state === 'disabled' && node.policy.state !== 'disabled') {
          confirm(t('mcDisableNode'), nodeName(node), submit);
          return;
        }
        submit();
      }}
    >
      <label className="settings-field">
        <span>{t('mcLabel')}</span>
        <input maxLength={40} value={p.label ?? ''} onChange={(e) => patch({ label: e.target.value })} />
      </label>
      <div className="mc-inline">
        <label className="settings-field">
          <span>{t('mcMode')}</span>
          <select disabled={!!node} value={p.mode} onChange={(e) => patch({ mode: e.target.value })}>
            <option value="managed">{t('mcManaged')}</option>
            <option value="observe">{t('mcObserve')}</option>
          </select>
        </label>
        <label className="settings-field">
          <span>{t('mcAction')}</span>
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
        <OptionSwitch label={t('mcGPU')} checked={p.gpu} disabled={busy} change={(gpu) => patch({ gpu })} />
      )}
      {actions(t, close, busy || p.roots.length === 0 || p.roots.length > 160)}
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
      <label className="settings-field">
        <span>{t('mcPreset')}</span>
        <input
          required
          maxLength={36}
          pattern="[a-z0-9]+(-[a-z0-9]+)*"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </label>
      <div className="mc-inline">
        <label className="settings-field">
          <span>{t('mcCores')}</span>
          <select value={p.encoder} onChange={(e) => set({ ...p, encoder: e.target.value })}>
            <option>libx264</option>
            <option>libx265</option>
          </select>
        </label>
        <label className="settings-field">
          <span>{t('mcSpeed')}</span>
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
          <label key={key} className="settings-field">
            <span>{label === 'CRF' ? label : t(label)}</span>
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
  const prefix = d.watch_prefixes?.[root];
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
      request<{ videos: VideoMapping[] }>('videos?' + query({ root, q: term.trim() }), {
        signal: ctrl.signal,
      })
        .then((v) => {
          if (ctrl.signal.aborted) return;
          setList(
            v.videos.filter(
              (item) => item.state === 'tracked' && item.path && (!prefix || item.path.startsWith(prefix + '/')),
            ),
          );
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
  }, [root, term, prefix]);
  const video = videos.find((x) => x.id === selection && x.root_id === root);
  return (
    <form
      className="mc-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (video) submit(video, d.presets[index], token + '-' + video.id + '-' + index);
      }}
    >
      <label className="settings-field">
        <span>{t('mcRoots')}</span>
        <select aria-label={t('mcRoots')} value={root} onChange={(e) => pick(e.target.value)}>
          {choices.map((r) => (
            <option value={r.id} key={r.id}>
              {scopeLabel(r.label || r.id, d.watch_prefixes?.[r.id])}
            </option>
          ))}
        </select>
      </label>
      <ListSearch label={t('mcSearch')} value={term} change={search} />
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
      <label className="settings-field">
        <span>{t('mcPreset')}</span>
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
export function MediaOverview({
  d,
  t,
  tab,
  busy,
  refresh,
}: {
  d: Dashboard;
  t: Translate;
  tab: number;
  busy: boolean;
  refresh: () => void;
}) {
  const stats = [
    ['mcOnline', d.nodes.filter((n) => n.online).length + ' / ' + d.nodes.length, ''],
    ['mcFree', d.nodes.filter((n) => n.available).length, 'is-done'],
    ['mcQueued', d.tasks.filter((x) => x.state === 'queued').length, 'is-running'],
    ['mcTransfer', d.active_transfers + ' / ' + d.transfers, ''],
  ] as const;
  return (
    <section className="tasks-hero" aria-label={t('mcOverview')}>
      <div className="tasks-hero-intro">
        <div className="tasks-hero-heading">
          <Cpu size={18} aria-hidden="true" />
          <h2>{t('mcOverview')}</h2>
        </div>
        <p className="tasks-hero-desc">{t('mcOverviewHint')}</p>
        <div className="tasks-polling-meta">
          <span className="tasks-polling-pill">
            <span className={'tasks-polling-dot' + (busy ? '' : ' is-live')} aria-hidden="true" />
            {busy ? t('busy') : t('mcRefreshInterval', { n: refreshSeconds(tab) })}
          </span>
        </div>
      </div>
      <div className="tasks-hero-right">
        <dl className="tasks-kpi-grid">
          {stats.map(([key, value, tone]) => (
            <div key={key} className={'tasks-kpi ' + tone}>
              <dt className="tasks-kpi-label">{t(key)}</dt>
              <dd className="tasks-kpi-value">{value}</dd>
            </div>
          ))}
        </dl>
        <button className="button tasks-hero-refresh" disabled={busy} onClick={refresh}>
          <RefreshCw size={15} aria-hidden="true" />
          {t('refresh')}
        </button>
      </div>
    </section>
  );
}
const refreshSeconds = (tab: number) => (tab < 2 ? 5 : 30);
function taskTone(task: Task) {
  if (['attempts_exhausted', 'invalidated'].includes(task.state) || task.outcome === 'input_failed')
    return 'danger';
  if (task.outcome === 'needs_review' || task.outcome === 'encode_recommended') return 'warn';
  if (task.state === 'reported') return 'ok';
  return task.state === 'leased' ? 'active' : '';
}
function Fact({
  title,
  children,
  usage,
  hint,
}: {
  title: string;
  children?: ReactNode;
  usage?: number | null;
  hint?: string;
}) {
  const fill = usage != null && usage >= 0 && usage <= 100 ? usage : null;
  return (
    <div className="mc-fact" title={hint}>
      <dt>
        {fill != null && (
          <svg className="mc-meter" viewBox="0 0 40 40" width="40" height="40" aria-hidden="true">
            <circle cx="20" cy="20" r="17" />
            <circle
              cx="20"
              cy="20"
              r="17"
              pathLength="100"
              strokeDasharray={fill + ' 100'}
              transform="rotate(-90 20 20)"
            />
          </svg>
        )}
        {title}
      </dt>
      <dd>{children ?? percent(fill)}</dd>
    </div>
  );
}
function ratio(used?: number | null, total?: number | null) {
  return used != null && total != null && Number.isFinite(total) && total > 0 && used >= 0 && used <= total
    ? (100 * used) / total
    : null;
}
function Resources({
  b,
  online,
  t,
}: {
  b: NonNullable<NodeInfo['snapshot']>['report'];
  online: boolean;
  t: Translate;
}) {
  const { cpu, ram, available, adapters, limits } = b.system;
  const memoryUsage = available == null ? null : ratio(ram - available, ram);
  const devices = adapters?.length ? adapters : [undefined];
  return (
    <div className="mc-resources">
      <section>
        <h4>
          {t('mcHost')}
          {!online && <StatusBadge tone="warn">{t('mcStaleSample')}</StatusBadge>}
        </h4>
        <dl className="mc-metrics">
          <Fact title="CPU" usage={cpu} />
          {devices.map((gpu) => (
            <Fact
              key={'gpu-' + gpu?.index}
              title={devices.length > 1 ? 'GPU ' + gpu?.index : 'GPU'}
              hint={gpu && 'GPU ' + gpu.index + ' · ' + gpu.name}
              usage={gpu?.load}
            />
          ))}
          <Fact title={t('mcMemory')} usage={memoryUsage} />
          {devices.map((gpu) => (
            <Fact
              key={'vram-' + gpu?.index}
              title={devices.length > 1 ? t('mcVram') + ' ' + gpu?.index : t('mcVram')}
              usage={ratio(gpu?.used, gpu?.total)}
            />
          ))}
        </dl>
      </section>
      <section>
        <h4>{t('mcWorkspace')}</h4>
        <dl className="mc-metrics">
          <Fact title={t('mcSlots')}>
            {online ? b.free_slots : '—'} / {b.slots}
          </Fact>
          <Fact title={t('mcAction')}>
            {t(b.intake === 'auto' ? 'mcAutoLocal' : b.intake === 'manual' ? 'mcManualLocal' : 'mcPaused')}
          </Fact>
          <Fact title={t('mcBudget')}>{size(b.work_available_bytes)}</Fact>
          <Fact title={t('mcData')}>{size(b.disk_free_bytes)}</Fact>
        </dl>
        {limits && (limits.milliCpu != null || limits.cpus) && (
          <p className="mc-process">
            <strong>{t('mcProcessBudget')}</strong>
            <span>
              CPU {limits.milliCpu != null ? limits.milliCpu / 1000 : '—'}
              {limits.cpus && ' (' + limits.cpus + ')'}
            </span>
          </p>
        )}
      </section>
    </div>
  );
}

export function NodePanel({
  n,
  t,
  edit,
  rotate,
  busy = false,
}: {
  n: NodeInfo;
  t: Translate;
  edit: () => void;
  rotate: () => void;
  busy?: boolean;
}) {
  const b = n.snapshot?.report;
  const state = nodeState(n);
  const current = n.online ? b : undefined;
  const tone = state === 'mcFree' ? 'ok' : state === 'mcPaused' || state === 'mcBusy' ? 'warn' : '';
  return (
    <article className="settings-card mc-node">
      <CardHeading icon={Server} title={nodeName(n)}>
        <div className="mc-badges">
          {n.online && <StatusBadge tone="active">{t('mcOnline')}</StatusBadge>}
          <StatusBadge tone={tone}>{t(state)}</StatusBadge>
          {!!b?.rejected?.length && (
            <StatusBadge tone="warn">
              {t('mcRejected')} · {b.rejected.length}
            </StatusBadge>
          )}
        </div>
      </CardHeading>
      {current && <Resources t={t} b={current} online />}
      {(n.snapshot || n.policy.mode !== 'legacy' || n.rotatable) && (
        <footer className="mc-node-actions">
          {n.snapshot && (
            <span className="mc-last">
              <Clock3 size={14} aria-hidden="true" />
              {t('mcSample')} · {date(n.snapshot.received_ms)}
            </span>
          )}
          {n.policy.mode !== 'legacy' && (
            <button className="button" onClick={edit} disabled={busy}>
              <SlidersHorizontal size={15} />
              {t('mcNodeAccess')}
            </button>
          )}
          {n.rotatable && (
            <button className="text-button" onClick={rotate} disabled={busy}>
              <KeyRound size={15} />
              {t('mcRotate')}
            </button>
          )}
        </footer>
      )}
      <details className="mc-details">
        <summary>
          <ChevronRight size={15} aria-hidden="true" />
          {t('mcNodeDetails')}
        </summary>
        {!n.online && b && <Resources t={t} b={b} online={false} />}
        <dl>
          <Fact title={t('mcNodeName')}>
            {n.principal}
            {b?.version && b.build ? ' · ' + b.version + ' (' + b.build + ')' : ''}
          </Fact>
          <Fact title={t('mcMode')}>
            {t(
              n.policy.mode === 'managed'
                ? 'mcManaged'
                : n.policy.mode === 'observe'
                  ? 'mcObserve'
                  : 'mcLegacy',
            )}
          </Fact>
          {b && <Fact title={t('mcLastSample')}>{date(b.system.sampledAt)}</Fact>}
          {!!b?.profiles?.length && <Fact title={t('mcCurrent')}>{b.profiles.map(profile).join(', ')}</Fact>}
          {!!b?.rejected?.length && <Fact title={t('mcRejected')}>{b.rejected.map(profile).join(', ')}</Fact>}
        </dl>
      </details>
    </article>
  );
}

export function NodeList({
  nodes,
  t,
  busy,
  edit,
  rotate,
}: {
  nodes: NodeInfo[];
  t: Translate;
  busy: boolean;
  edit: (n: NodeInfo) => void;
  rotate: (n: NodeInfo) => void;
}) {
  if (!nodes.length)
    return (
      <div className="tasks-card">
        <Empty>{t('mcWorkersEmpty')}</Empty>
      </div>
    );
  const onlineCount = nodes.filter((n) => n.online).length;
  const ordered = [...nodes].sort((a, b) => Number(b.online) - Number(a.online));
  return (
    <div className="mc-grid">
      {ordered.map((n) => (
        <div
          className={n.online ? (onlineCount > 1 ? 'mc-connected' : 'mc-single') : 'mc-disconnected'}
          key={n.principal}
        >
          <NodePanel t={t} n={n} busy={busy} edit={() => edit(n)} rotate={() => rotate(n)} />
        </div>
      ))}
    </div>
  );
}

export function TaskList({
  d,
  t,
  history,
  rootName,
  confirm,
  inspect,
  save,
  busy,
}: {
  d: Dashboard;
  t: Translate;
  history: boolean;
  confirm: Confirm;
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
  const nodes = new Map(d.nodes.map((n) => [n.principal, n]));
  const workerName = (id: string) => {
    const n = nodes.get(id);
    return n ? nodeName(n) : id;
  };
  return (
    <>
      <section className={history ? 'monitor-card' : 'tasks-card'}>
        <div className="tasks-toolbar">
          {(
            [
              ['root', 'mcRoots'],
              ['worker', 'mcNode'],
              ['kind', 'mcKinds'],
              ['state', 'mcStatus'],
            ] as const
          ).map(([key, label]) => (
            <label key={key} className="tasks-filter-field">
              <span>{t(label)}</span>
              <select onChange={(e) => set({ ...filter, [key]: e.target.value })} value={filter[key] ?? ''}>
                <option value="">{t('mcAll')}</option>
                {[...new Set([...filtered.map((v) => v[key]), filter[key]])].filter(Boolean).map((v) => (
                  <option key={v} value={v}>
                    {key === 'root'
                      ? rootName(v)
                      : key === 'worker'
                        ? workerName(v)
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
          <div className={history ? 'monitor-table-wrap' : 'tasks-table-wrap'}>
            <table className={'mc-table ' + (history ? 'monitor-data-table' : 'tasks-table')}>
              <thead>
                <tr>
                  {['mcTask', 'mcNode', 'mcStatus', 'monitor_col_actions'].map((key) => (
                    <th key={key} scope="col">
                      {t(key)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((task) => {
                  const worker = nodes.get(task.worker);
                  const active =
                    task.state === 'leased' && worker?.online
                      ? worker.snapshot?.report.running?.find((r) => r.task_id === task.id)
                      : undefined;
                  return (
                    <tr
                      key={task.id}
                      className={taskTone(task) === 'danger' ? 'is-attention-row' : undefined}
                    >
                      <td>
                        <button className="mc-identity" onClick={() => inspect(task.id)}>
                          <strong>
                            {t(kinds[task.kind])} · {rootName(task.root)}
                          </strong>
                          <small>
                            {task.id.slice(0, 12)} · {date(task.updated_ms)}
                          </small>
                        </button>
                      </td>
                      <td data-label={t('mcNode')}>
                        <div>
                          {worker ? nodeName(worker) : task.worker || '—'}
                          <small>{task.profile ? profile(task.profile) : t(kinds[task.kind])}</small>
                        </div>
                      </td>
                      <td data-label={t('mcStatus')}>
                        <div>
                          <StatusBadge tone={taskTone(task)}>
                            {t(phases[active?.phase || task.state] ?? 'mcUnknown')}
                          </StatusBadge>
                          {active && active.total > 0 && (
                            <div className="mc-progress">
                              <progress aria-label={t('mcTask')} value={active.done} max={active.total} />
                              <span>
                                {percent(
                                  ratio(Math.min(active.total, Math.max(0, active.done)), active.total),
                                )}
                              </span>
                            </div>
                          )}
                          <small>
                            {task.state === 'queued'
                              ? t(waitingReason(task, d))
                              : task.outcome
                                ? t(phases[task.outcome] ?? 'mcUnknown')
                                : ''}
                          </small>
                        </div>
                      </td>
                      <td>
                        <div className="mc-row-actions">
                          {task.state === 'queued' && (
                            <span className="settings-field">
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
                            </span>
                          )}
                          {!history && (
                            <button
                              className="text-button danger-text"
                              disabled={busy}
                              onClick={() =>
                                confirm(
                                  t('cancelTask'),
                                  t(kinds[task.kind]) +
                                    ' · ' +
                                    rootName(task.root) +
                                    ' · ' +
                                    task.id.slice(0, 12),
                                  () => void save({ op: 'cancel', id: task.id }),
                                )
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
                          <button
                            className="icon-button"
                            aria-label={t('details')}
                            onClick={() => inspect(task.id)}
                          >
                            <ChevronRight size={17} />
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        <div className="tasks-pagination mc-footnote">{t('mcLimits')}</div>
      </section>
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
  const [form, show] = useState<Edit | undefined>(
    initialID ? { action: 'detail', id: initialID } : undefined,
  );
  const [secret, reveal] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [reload, refresh] = useState(0);
  const [notice, announce] = useState('');
  const gate = useRef(false);
  const [approval, ask] = useState<{ title: string; target: string; run: () => void }>();
  const confirm: Confirm = (title, target, run) => ask({ title, target, run });
  const rootName = (id: string) =>
    scopeLabel(roots.find((r) => r.id === id)?.label || id, d?.watch_prefixes?.[id]);
  const close = () => {
    if (!gate.current) {
      show(undefined);
      reveal('');
      setDetail(undefined);
      setError('');
    }
  };
  useEffect(() => {
    if (approval || secret || busy || (form && form.action !== 'detail')) return;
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
        if (!ctrl.signal.aborted) timer = window.setTimeout(load, (form ? 5 : refreshSeconds(tab)) * 1000);
      }
    }
    void load();
    return () => {
      ctrl.abort();
      window.clearTimeout(timer);
    };
  }, [reload, form, busy, secret, tab, approval]);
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
          <div className="mc-form mc-task-detail">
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
              <div className="mc-attempt" key={a.id}>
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
  const editor = { t, close, busy, save: update, confirm };
  const canStart =
    d.output_enabled &&
    d.presets.length > 0 &&
    roots.some((r) => d.roots.includes(r.id) && r.capabilities?.includes('media.verification.manage'));
  return (
    <div className="mc tasks-page">
      <MediaOverview t={t} d={d} tab={tab} busy={busy} refresh={() => refresh((x) => x + 1)} />
      <div className="mc-nav">
        <nav className="tasks-tabs" aria-label={t('mediaCenter')}>
          {views.map(([key, Icon], i) => (
            <button
              key={key}
              className={'tasks-tab' + (tab === i ? ' active' : '')}
              aria-pressed={tab === i}
              onClick={() => {
                view(i);
                announce('');
              }}
            >
              <Icon size={16} aria-hidden="true" />
              {t(key)}
            </button>
          ))}
        </nav>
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
      </div>
      {!form && problem}
      {notice && !form && !error && (
        <p className="settings-banner settings-banner-success" role="status">
          <Check size={15} />
          {t(notice)}
        </p>
      )}
      {!d.roots.length && <p className="settings-inline-hint">{t('mcNoRoots')}</p>}
      {tab === 0 && (
        <NodeList
          nodes={d.nodes}
          t={t}
          busy={busy}
          edit={(node) => show({ action: 'policy', node })}
          rotate={(node) =>
            confirm(t('mcRotate'), nodeName(node), () => void update({ op: 'rotate', id: node.principal }))
          }
        />
      )}
      {tab === 1 && !canStart && !!d.roots.length && (
        <p className="settings-inline-hint">{!d.presets.length ? t('mcNoPresets') : t('mcNoRoots')}</p>
      )}
      {(tab === 1 || tab === 2) && (
        <TaskList
          key={tab}
          d={d}
          t={t}
          history={tab === 2}
          confirm={confirm}
          rootName={rootName}
          inspect={(id) => show({ action: 'detail', id })}
          save={update}
          busy={busy}
        />
      )}
      {tab === 3 && (
        <>
          {d.output_enabled && <MediaStorage t={t} />}
          {d.has_rules && <HistoryRun t={t} d={d} rootName={rootName} />}
          <section className="settings-card">
            <CardHeading icon={Settings2} title={t('mcGrant')} description={t('mcStaged')}>
              {d.has_rules && (
                <button className="button" onClick={rules}>
                  {t('mcSetRules')}
                  <ChevronRight size={15} />
                </button>
              )}
            </CardHeading>
            {(!d.has_rules || d.max_transfers > 0) && (
              <div className="settings-card-body">
                {!d.has_rules && <p className="settings-inline-hint">{t('mcNoDispatch')}</p>}
                {d.max_transfers > 0 && (
                  <label className="settings-field mc-transfer">
                    <span>{t('mcTransfer')}</span>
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
            )}
          </section>
          <section className="settings-card">
            <CardHeading
              icon={Layers3}
              title={t('mcPreset')}
              count={d.presets.length + ' / 16'}
              description={t('mcPresetNote')}
            >
              <button
                className="button"
                disabled={d.presets.length >= 16}
                onClick={() => show({ action: 'preset' })}
              >
                <Plus size={14} />
                {t('mcAddPreset')}
              </button>
            </CardHeading>
            <div className="settings-card-body mc-presets">
              {!d.presets.length && <p className="settings-empty-inline">{t('mcNoPresets')}</p>}
              {d.presets.map((p) => (
                <button
                  className="mc-preset"
                  disabled={d.presets.length >= 16}
                  key={p.name + p.revision}
                  onClick={() => show({ action: 'preset', item: p })}
                >
                  <strong>
                    {p.name}
                    <span className="settings-count-pill">{p.revision.slice(0, 10)}</span>
                  </strong>
                  <span>
                    {p.settings.encoder} · {p.settings.preset} · CRF {p.settings.crf} · {p.settings.threads}{' '}
                    {t('mcThreads')}{' '}
                    {p.settings.max_short_edge ? ' · ' + p.settings.max_short_edge + ' px' : ''}{' '}
                    {p.settings.max_fps ? ' · ' + p.settings.max_fps + ' fps' : ''}
                  </span>
                  <ChevronRight size={15} />
                </button>
              ))}
            </div>
          </section>
        </>
      )}
      {form && (
        <Modal
          title={t(
            { register: 'mcNew', policy: 'mcNodeAccess', dispatch: 'mcStart', preset: 'mcPreset' }[
              form.action
            ],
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
      {approval && (
        <Modal title={approval.title} t={t} onClose={() => ask(undefined)}>
          <div className="mc-form">
            <strong>{approval.target}</strong>
            <p>{t('mcCareful')}</p>
            <div className="modal-actions">
              <button className="button" onClick={() => ask(undefined)}>
                {t('cancel')}
              </button>
              <button
                className="danger"
                disabled={busy}
                onClick={() => {
                  ask(undefined);
                  approval.run();
                }}
              >
                {approval.title}
              </button>
            </div>
          </div>
        </Modal>
      )}
      {secret && (
        <Modal title={t('mcKey')} t={t} onClose={close}>
          <div className="mc-form">
            <p>{t('mcKeyHint')}</p>
            <label className="settings-field">
              <input aria-label={t('mcKey')} readOnly onFocus={(e) => e.target.select()} value={secret} />
            </label>
            <div className="modal-actions">
              <button className="button" onClick={close}>
                {t('close')}
              </button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}
