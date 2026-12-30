import { SavedOutputAction } from './SavedOutputAction';
import { taskLabel } from './tasks/task-model';
import { useEffect, useState, useRef, type ReactNode } from 'react';
import {
  Activity,
  Clock3,
  Copy,
  Cpu,
  Settings2,
  Layers3,
  Pause,
  Play,
  Search,
  SlidersHorizontal,
  ListOrdered,
  History,
  RefreshCw,
  Plus,
  Server,
  KeyRound,
  ChevronRight,
  Check,
  Trash2,
} from 'lucide-react';
import { MediaStorage, HistoryRun } from './MediaStorage';
import type { Translate } from './i18n';
import { bytes, request, post, reason, query, type Root } from './api';
import { CardHeading, StatusBadge, OptionSwitch } from './admin-ui';
import { Modal, ErrorMessage, Empty } from './components';
import {
  buildPairingCode,
  formatDuration,
  formatExecutionBackend,
  formatSavings,
  isLegacyThreadedPreset,
  isTaskOutputReviewable,
  nodeHardwareSummary,
  nodeName,
  nodeState,
  PRESET_TEMPLATES,
  presetRuleUsageCount,
  presetSupportStats,
  kinds,
  phases,
  editablePreset,
  waitingDetail,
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
  const roots = node?.allowed_roots ?? all;
  const [p, set] = useState<Policy>(
    node?.policy ?? {
      state: 'paused',
      mode: 'managed',
      roots: [...all],
      allow: ['verification', 'encoding'],
      gpu: false,
    },
  );
  const patch = (v: Partial<Policy>) => set((old) => ({ ...old, ...v }));
  const allRootsSelected = roots.length > 0 && roots.every((r) => p.roots.includes(r));
  const kindKeys = Object.keys(kinds) as Kind[];
  return (
    <form
      className="mc-form mc-node-form"
      onSubmit={(e) => {
        e.preventDefault();
        const payload: Policy = node ? p : { ...p, mode: 'managed' };
        const submit = () =>
          void save({ op: node ? 'policy' : 'register', id: node?.principal, policy: payload });
        if (node && p.state === 'disabled' && node.policy.state !== 'disabled') {
          confirm(t('mcDisableNode'), nodeName(node), submit);
          return;
        }
        submit();
      }}
    >
      <div className="mc-node-form-body">
        <section className="mc-form-section">
          <header className="mc-form-section-head">
            <h4>{t('mcNodeInfo')}</h4>
          </header>
          <div className="settings-grid-two">
            <label className="settings-field">
              <span>{t('mcLabel')}</span>
              <input maxLength={40} value={p.label ?? ''} disabled={busy}
                onChange={(e) => patch({ label: e.target.value })} />
            </label>
            <label className="settings-field">
              <span>{t('mcNodeState')}</span>
              <select value={p.state} disabled={busy} onChange={(e) => patch({ state: e.target.value })}>
                <option value="paused">{t(node ? 'mcPaused' : 'mcInitialStatePaused')}</option>
                <option value="ready">{t(node ? 'mcReady' : 'mcInitialStateReady')}</option>
                <option value="disabled">{t('mcDisabled')}</option>
              </select>
            </label>
          </div>
        </section>

        <section className="mc-form-section">
          <header className="mc-form-section-head">
            <div className="mc-form-section-title">
              <h4>{t('mcRoots')}</h4>
              <span className="settings-count-pill" aria-live="polite">
                {p.roots.length} / {roots.length}
              </span>
            </div>
            {roots.length > 1 && (
              <button
                type="button"
                className="text-button"
                disabled={busy}
                onClick={() => patch({ roots: allRootsSelected ? [] : [...roots] })}
              >
                {t(allRootsSelected ? 'mcClearAllRoots' : 'mcSelectAllRoots')}
              </button>
            )}
          </header>
          <div className="mc-chip-grid is-roots">
            {roots.map((r) => {
              const checked = p.roots.includes(r);
              return (
                <label key={r} className={`settings-check-chip mc-chip${checked ? ' is-selected' : ''}`}>
                  <input
                    type="checkbox"
                    disabled={busy}
                    checked={checked}
                    onChange={(e) =>
                      patch({ roots: e.target.checked ? [...p.roots, r] : p.roots.filter((x) => x !== r) })
                    }
                  />
                  <span>{rootName(r)}</span>
                </label>
              );
            })}
          </div>
          {p.roots.length === 0 ? (
            <p className="mc-form-validation" role="alert">{t('mcRootsRequiredHint')}</p>
          ) : null}
        </section>

        <section className="mc-form-section">
          <header className="mc-form-section-head">
            <div className="mc-form-section-title">
              <h4>{t('mcKinds')}</h4>
              <span className="settings-count-pill">{p.allow.length} / {kindKeys.length}</span>
            </div>
          </header>
          <div className="mc-chip-grid">
            {kindKeys.map((k) => {
              const checked = p.allow.includes(k);
              return (
                <label key={k} className={`settings-check-chip mc-chip${checked ? ' is-selected' : ''}`}>
                  <input
                    type="checkbox"
                    disabled={busy}
                    checked={checked}
                    onChange={(e) => patch({ allow: nextAllow(p.allow, k, e.target.checked) })}
                  />
                  <span>{t(kinds[k])}</span>
                </label>
              );
            })}
          </div>
          {(!node || p.mode === 'managed') && (
            <div className="mc-form-section-foot">
              <OptionSwitch label={t('mcGPU')} checked={p.gpu} disabled={busy} change={(gpu) => patch({ gpu })} />
            </div>
          )}
        </section>
      </div>
      <div className="modal-actions mc-node-form-footer">
        <button type="button" className="button" disabled={busy} onClick={close}>
          {t('cancel')}
        </button>
        <button className="primary" disabled={busy || p.roots.length === 0 || p.roots.length > 160}>
          {t(node ? 'save' : 'mcNew')}
        </button>
      </div>
    </form>
  );
}
function PresetForm({
  t,
  busy,
  save,
  close,
  initial,
  limitReached = false,
}: EditorProps & { initial?: Preset; limitReached?: boolean }) {
  const [p, set] = useState(() => editablePreset(initial));
  const [name, setName] = useState(initial?.name ?? 'course-avc');
  const [activeTpl, setActiveTpl] = useState('');
  const slowPreset = ['slower', 'veryslow', 'placebo'].includes(p.preset);
  return (
    <form
      className="mc-form"
      onSubmit={(e) => {
        e.preventDefault();
        void save({ op: 'preset', profile: { name, settings: p } });
      }}
    >
      {!initial && (
        <div className="mc-form-section">
          <div className="mc-form-section-head">
            <h4>{t('mcPresetTemplates')}</h4>
          </div>
          <div className="mc-tpl-grid">
            {PRESET_TEMPLATES.map((tpl) => (
              <button
                key={tpl.id}
                type="button"
                className={`mc-tpl-card${activeTpl === tpl.id ? ' is-active' : ''}`}
                onClick={() => {
                  setActiveTpl(tpl.id);
                  setName(tpl.name);
                  set({ ...tpl.settings });
                }}
              >
                <strong>{t(tpl.labelKey)}</strong>
                <span>{t(tpl.hintKey)}</span>
              </button>
            ))}
          </div>
        </div>
      )}
      {limitReached && <p className="mc-preset-limit-note">{t('mcPresetLimitNote')}</p>}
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
          {slowPreset && <span className="mc-field-hint is-warn">{t('mcPresetSlowWarn')}</span>}
        </label>
        {(
          [
            ['crf', 'CRF', 51, 'mcPresetCrfHint'],
            ['max_short_edge', 'mcShort', 8192, 'mcPresetZeroUnlimited'],
            ['max_fps', 'mcFPS', 240, 'mcPresetZeroUnlimited'],
            ['keyframe_interval_seconds', 'mcInterval', 60, 'mcPresetZeroUnlimited'],
          ] as const
        ).map(([key, label, max, hintKey]) => (
          <label key={key} className="settings-field">
            <span>{label === 'CRF' ? label : t(label)}</span>
            <input
              required
              type="number"
              min={0}
              max={max}
              step={key === 'max_short_edge' ? 2 : 1}
              value={p[key]}
              onChange={(e) => set({ ...p, [key]: Number(e.target.value) })}
            />
            <span className="mc-field-hint">{t(hintKey)}</span>
          </label>
        ))}
      </div>
      <p>{t('mcPresetNote')}</p>
      {actions(t, close, busy || limitReached, initial ? 'mcPresetSaveCopy' : 'mcAddPreset')}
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
  const devices = adapters?.length ? adapters : [];
  return (
    <div className="mc-resources">
      <section>
        <h4>
          {t('mcHost')}
          {!online && <StatusBadge tone="warn">{t('mcStaleSample')}</StatusBadge>}
        </h4>
        <dl className={'mc-metrics' + (devices.length === 0 ? ' mc-metrics-compact' : '')}>
          <Fact title="CPU" usage={cpu} />
          {devices.map((gpu) => (
            <Fact
              key={'gpu-' + gpu.index}
              title={devices.length > 1 ? 'GPU ' + gpu.index : 'GPU'}
              hint={'GPU ' + gpu.index + ' · ' + gpu.name}
              usage={gpu.load}
            />
          ))}
          <Fact title={t('mcMemory')} usage={memoryUsage} />
          {devices.map((gpu) => (
            <Fact
              key={'vram-' + gpu.index}
              title={devices.length > 1 ? t('mcVram') + ' ' + gpu.index : t('mcVram')}
              usage={ratio(gpu.used, gpu.total)}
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
          <Fact title={t('mcLocalIntake')}>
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
  remove,
  toggleState,
  inspectTask,
  tasks,
  busy = false,
}: {
  n: NodeInfo;
  t: Translate;
  edit: () => void;
  rotate: () => void;
  remove?: () => void;
  toggleState?: () => void;
  inspectTask?: (id: string) => void;
  tasks?: Task[];
  busy?: boolean;
}) {
  const b = n.snapshot?.report;
  const state = nodeState(n);
  const current = n.online ? b : undefined;
  const tone = n.draining ? 'warn' : state === 'mcFree' ? 'ok' : state === 'mcPaused' || state === 'mcBusy' ? 'warn' : '';
  const activeCount = n.active_tasks ?? 0;
  const hwList = nodeHardwareSummary(n);
  const policyRoots = n.policy.roots ?? [];
  const policyAllow = n.policy.allow ?? [];
  const allowSummary = policyAllow.length
    ? policyAllow.map((k) => t(kinds[k])).join(' / ')
    : '—';
  const runningJobs = current?.running ?? [];
  const canQuickToggle =
    Boolean(toggleState) &&
    !n.draining &&
    n.policy.mode === 'managed' &&
    n.policy.state !== 'disabled';
  return (
    <article className={`settings-card mc-node${n.draining ? ' is-draining' : ''}`}>
      <CardHeading icon={Server} title={nodeName(n)}>
        <div className="mc-badges">
          {n.online && <StatusBadge tone="active">{t('mcOnline')}</StatusBadge>}
          <StatusBadge tone={tone}>
            {n.draining ? t('mcDrainingCount', { n: activeCount }) : t(state)}
          </StatusBadge>
          {n.policy.mode !== 'managed' && (
            <StatusBadge tone="warn">
              {t(n.policy.mode === 'observe' ? 'mcObserve' : 'mcLegacy')}
            </StatusBadge>
          )}
          {!!b?.rejected?.length && (
            <StatusBadge tone="warn">
              {t('mcRejected')} · {b.rejected.length}
            </StatusBadge>
          )}
        </div>
      </CardHeading>
      <div className="mc-node-capbar">
        {b?.version && b.build && (
          <span className="mc-cap-pill">
            {b.version} ({b.build})
          </span>
        )}
        {hwList.map((hw) => (
          <span key={hw} className={'mc-cap-pill' + (hw !== 'CPU' ? ' is-hw' : '')}>
            {hw}
          </span>
        ))}
        <span>
          {t('mcNodeCapSummary', { roots: policyRoots.length, kinds: allowSummary })}
        </span>
      </div>
      {n.draining ? (
        <p className="mc-draining-note" role="status">
          {t('mcDrainingHint', { n: activeCount })}
        </p>
      ) : null}
      {current && !n.draining && <Resources t={t} b={current} online />}
      {!n.draining && runningJobs.length > 0 && (
        <div className="mc-node-running-list">
          {runningJobs.map((job) => {
            const matched = tasks?.find((x) => x.id === job.task_id);
            const pct = job.total > 0 ? ratio(Math.min(job.total, Math.max(0, job.done)), job.total) : null;
            return (
              <button
                key={job.task_id}
                type="button"
                className="mc-node-running"
                onClick={() => inspectTask?.(job.task_id)}
              >
                <div className="mc-node-running-head">
                  <strong>
                    {matched?.file_name || taskLabel(matched?.task_number, t) || job.task_id.slice(0, 12)}
                  </strong>
                  <span className="mc-node-running-meta">
                    <StatusBadge tone="active">
                      {t(phases[job.phase] ?? 'mcRunningNow')}
                    </StatusBadge>
                    {pct != null && <span>{percent(pct)}</span>}
                  </span>
                </div>
                {pct != null && (
                  <progress aria-label={t('mcRunningNow')} value={job.done} max={job.total} />
                )}
              </button>
            );
          })}
        </div>
      )}
      <footer className="mc-node-actions">
        {n.snapshot && (
          <span className="mc-last">
            <Clock3 size={14} aria-hidden="true" />
            {t('mcSample')} · {date(n.snapshot.received_ms)}
          </span>
        )}
        {canQuickToggle && (
          <button type="button" className="button" onClick={toggleState} disabled={busy}>
            {n.policy.state === 'ready' ? <Pause size={14} /> : <Play size={14} />}
            {t(n.policy.state === 'ready' ? 'mcPauseIntake' : 'mcResumeIntake')}
          </button>
        )}
        {!n.draining && n.policy.mode !== 'legacy' && (
          <button className="button" onClick={edit} disabled={busy}>
            <SlidersHorizontal size={15} />
            {t('mcNodeAccess')}
          </button>
        )}
        {!n.draining && n.rotatable && (
          <button className="text-button" onClick={rotate} disabled={busy}>
            <KeyRound size={15} />
            {t('mcRotate')}
          </button>
        )}
        {remove && (
          <button type="button" className="text-button danger-text" onClick={remove} disabled={busy}>
            <Trash2 size={14} aria-hidden="true" />
            {t('mcRemoveNode')}
          </button>
        )}
      </footer>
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
          {n.policy.mode !== 'managed' && (
            <Fact title={t('mcMode')}>
              {t(n.policy.mode === 'observe' ? 'mcObserve' : 'mcLegacy')}
            </Fact>
          )}
          {b?.os && (
            <Fact title="OS / Arch">
              {b.os} / {b.arch ?? '—'}
            </Fact>
          )}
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
  remove,
  toggleState,
  inspectTask,
  tasks,
}: {
  nodes: NodeInfo[];
  t: Translate;
  busy: boolean;
  edit: (n: NodeInfo) => void;
  rotate: (n: NodeInfo) => void;
  remove?: (n: NodeInfo) => void;
  toggleState?: (n: NodeInfo) => void;
  inspectTask?: (id: string) => void;
  tasks?: Task[];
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
          <NodePanel
            t={t}
            n={n}
            busy={busy}
            edit={() => edit(n)}
            rotate={() => rotate(n)}
            remove={remove ? () => remove(n) : undefined}
            toggleState={toggleState ? () => toggleState(n) : undefined}
            inspectTask={inspectTask}
            tasks={tasks}
          />
        </div>
      ))}
    </div>
  );
}

function targetLabels(ids: string[], nodes: NodeInfo[]) {
  return ids.map((id) => {
    const node = nodes.find((n) => n.policy.node_id === id);
    return node ? nodeName(node) : id.slice(0, 10);
  }).join(' · ');
}

export function TaskList({
  d,
  t,
  history,
  rootName,
  confirm,
  inspect,
  deleted,
  openReview,
  save,
  busy,
}: {
  d: Dashboard;
  t: Translate;
  history: boolean;
  confirm: Confirm;
  rootName: (s: string) => string;
  inspect: (s: string) => void;
  deleted?: (partial:boolean)=>void;
  openReview?: (root: string, id: string) => void;
  save: Update;
  busy: boolean;
}) {
  const [filter, set] = useState<Record<string, string>>({});
  const [search, setSearch] = useState('');
  const [statusPill, setStatusPill] = useState<'all' | 'review' | 'done' | 'issue'>('all');
  const filtered = d.tasks.filter((task) => history !== ['queued', 'leased'].includes(task.state));
  const nodes = new Map(d.nodes.map((n) => [n.principal, n]));
  const workerName = (id: string) => {
    const n = nodes.get(id);
    return n ? nodeName(n) : id;
  };
  const isIssueTask = (task: Task) =>
    ['attempts_exhausted', 'invalidated'].includes(task.state) ||
    task.outcome === 'input_failed' ||
    Boolean(task.failure_code);
  const pillCounts = {
    all: filtered.length,
    review: filtered.filter((task) => isTaskOutputReviewable(task)).length,
    done: filtered.filter((task) => task.state === 'reported' && !isIssueTask(task)).length,
    issue: filtered.filter((task) => isIssueTask(task)).length,
  };
  const needle = search.trim().toLowerCase();
  const rows = filtered.filter((task) => {
    if (history) {
      if (statusPill === 'review' && !isTaskOutputReviewable(task)) return false;
      if (statusPill === 'done' && !(task.state === 'reported' && !isIssueTask(task))) return false;
      if (statusPill === 'issue' && !isIssueTask(task)) return false;
    }
    if (filter.root && task.root !== filter.root) return false;
    if (filter.worker && task.worker !== filter.worker) return false;
    if (filter.kind && task.kind !== filter.kind) return false;
    if (filter.state && task.state !== filter.state) return false;
    if (needle) {
      const haystack = [
        task.file_name ?? '',
        task.id,
        task.task_number,
        taskLabel(task.task_number, t),
        task.profile?.name ?? '',
        workerName(task.worker),
        rootName(task.root),
      ]
        .join(' ')
        .toLowerCase();
      if (!haystack.includes(needle)) return false;
    }
    return true;
  });
  return (
    <>
      <section className={history ? 'monitor-card' : 'tasks-card'}>
        {history && (
          <div className="mc-history-bar">
            <div className="mc-pill-group" role="tablist" aria-label={t('mcStatus')}>
              {(
                [
                  ['all', 'mcFilterAll'],
                  ['review', 'mcFilterReview'],
                  ['done', 'mcFilterDone'],
                  ['issue', 'mcFilterIssue'],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  role="tab"
                  aria-selected={statusPill === key}
                  className={`mc-filter-pill${statusPill === key ? ' is-active' : ''}`}
                  onClick={() => setStatusPill(key)}
                >
                  {t(label)}
                  <span className="mc-tab-count">{pillCounts[key]}</span>
                </button>
              ))}
            </div>
            <label className="mc-search-box">
              <Search size={14} aria-hidden="true" />
              <input
                type="search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t('mcSearchPlaceholder')}
                aria-label={t('mcSearchPlaceholder')}
              />
            </label>
          </div>
        )}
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
                  const progress = active && active.total > 0 ? active : undefined;
                  const waitInfo =
                    task.state === 'queued'
                      ? waitingDetail(task, d, rootName(task.root), t(kinds[task.kind]))
                      : undefined;
                  const detail = waitInfo
                    ? t(waitInfo.key, waitInfo.params)
                    : task.output === 'reclaimed' || task.output === 'discarded'
                      ? t(phases[task.output])
                      : task.outcome ? t(phases[task.outcome] ?? 'mcUnknown') : undefined;
                  const savings = formatSavings(task.source_bytes, task.output_bytes);
                  const durationLabel = formatDuration(task.duration_ms);
                  const backendLabel = formatExecutionBackend(task.execution_backend);
                  return (
                    <tr
                      key={task.id}
                      className={taskTone(task) === 'danger' ? 'is-attention-row' : undefined}
                    >
                      <td>
                        <button className="mc-identity" onClick={() => inspect(task.id)}>
                          <strong>
                            {task.file_name || `${t(kinds[task.kind])} · ${rootName(task.root)}`}
                          </strong>
                          <small>
                            {task.file_name
                              ? `${t(kinds[task.kind])} · ${rootName(task.root)} · `
                              : ''}
                            {task.source_bytes && !history ? `${bytes(task.source_bytes)} · ` : ''}
                            <span title={task.task_number}>{taskLabel(task.task_number, t) || task.id.slice(0, 12)}</span> · {date(task.updated_ms)}
                          </small>
                        </button>
                      </td>
                      <td data-label={t('mcNode')}>
                        <div>
                          {worker ? nodeName(worker) : task.worker || '—'}
                          {!!task.target_nodes?.length && (
                            <small>{t('dispatchTargets')} · {targetLabels(task.target_nodes, d.nodes)}</small>
                          )}
                          <small>{task.profile ? profile(task.profile) : t(kinds[task.kind])}</small>
                        </div>
                      </td>
                      <td data-label={t('mcStatus')} className="mc-status-cell">
                        <div className="mc-status-line">
                          {progress ? (
                            <div className="mc-progress">
                              <StatusBadge tone={taskTone(task)}>
                                {t(phases[active?.phase || task.state] ?? 'mcUnknown')}
                              </StatusBadge>
                              <progress aria-label={t('mcTask')} value={progress.done} max={progress.total} />
                              <span className="mc-progress-value">
                                {percent(
                                  ratio(Math.min(progress.total, Math.max(0, progress.done)), progress.total),
                                )}
                              </span>
                            </div>
                          ) : (
                            <StatusBadge tone={taskTone(task)}>
                              {t(phases[active?.phase || task.state] ?? 'mcUnknown')}
                            </StatusBadge>
                          )}
                          {detail && <span className="mc-status-chip">{detail}</span>}
                        </div>
                        {history && (task.source_bytes || durationLabel || backendLabel || task.failure_code) && (
                          <div className="mc-outcome-meta">
                            {task.source_bytes ? (
                              <span className={'mc-meta-chip' + (savings ? ' is-saved' : '')}>
                                {bytes(task.source_bytes)}
                                {task.output_bytes ? ` → ${bytes(task.output_bytes)}` : ''}
                                {savings ? ` (${t('mcSavedPercent', { p: savings.percent })})` : ''}
                              </span>
                            ) : null}
                            {durationLabel && <span className="mc-meta-chip">{durationLabel}</span>}
                            {backendLabel && <span className="mc-meta-chip">{backendLabel}</span>}
                            {task.failure_code && (
                              <span className="mc-meta-chip is-danger">{t(task.failure_code)}</span>
                            )}
                          </div>
                        )}
                      </td>
                      <td>
                        <div className="mc-row-actions">
                          {history && task.saved_output && deleted && <SavedOutputAction id={task.id} root={task.root} t={t} after={deleted} disabled={busy}/>}
                          {history && isTaskOutputReviewable(task) && openReview && (
                            <button type="button" className="button" onClick={() => openReview(task.root, task.id)}>
                              {t('mediaReview_open')}
                            </button>
                          )}
                          {task.kind !== 'heif' && task.state === 'queued' && (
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
                          {!history && (task.kind !== 'heif' || task.state === 'queued') && (
                            <button
                              className="text-button danger-text"
                              disabled={busy}
                              onClick={() =>
                                confirm(
                                  t('cancelTask'),
                                  (task.file_name || t(kinds[task.kind])) +
                                    ' · ' +
                                    rootName(task.root) +
                                    ' · ' +
                                    taskLabel(task.task_number, t) || task.id.slice(0, 12),
                                  () => void save({ op: 'cancel', id: task.id }),
                                )
                              }
                            >
                              {t('cancelTask')}
                            </button>
                          )}
                          {task.kind !== 'heif' && ['cancelled', 'attempts_exhausted'].includes(task.state) && (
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
  action: 'register' | 'policy' | 'preset' | 'detail';
  node?: NodeInfo;
  item?: Preset;
  id?: string;
};
type IssuedSecret = {
  key: string;
  node_id: string;
  label: string;
  server_instance: string;
  public_url: string;
};
export default function MediaCenter({
  t,
  roots,
  initialID,
  initialHistory,
  rules,
  openReview,
}: {
  t: Translate;
  roots: Root[];
  initialID: string;
  initialHistory?: boolean;
  rules: () => void;
  openReview: (root: string, id: string) => void;
}) {
  const [tab, view] = useState<number>(initialID ? 1 : initialHistory ? 2 : 0);
  const [d, setData] = useState<Dashboard>();
  const [detail, setDetail] = useState<Task>();
  const [form, show] = useState<Edit | undefined>(
    initialID ? { action: 'detail', id: initialID } : undefined,
  );
  const [secret, reveal] = useState<IssuedSecret>();
  const [copiedField, setCopiedField] = useState<'pair' | 'key' | 'task' | 'failed' | ''>('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [reload, refresh] = useState(0);
  const [notice, announce] = useState('');
  const gate = useRef(false);
  const [approval, ask] = useState<{ title: string; target: string; run: () => void }>();
  const [removingNode, setRemovingNode] = useState<NodeInfo>();
  const confirm: Confirm = (title, target, run) => ask({ title, target, run });
  const rootName = (id: string) =>
    scopeLabel(roots.find((r) => r.id === id)?.label || id, d?.watch_prefixes?.[id]);
  const close = () => {
    if (!gate.current) {
      show(undefined);
      reveal(undefined);
      setCopiedField('');
      setDetail(undefined);
      setError('');
    }
  };
  async function copySecretText(field: 'pair' | 'key' | 'task', value: string) {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedField(field);
    } catch {
      setCopiedField('failed');
    }
  }
  useEffect(() => {
    if (approval || removingNode || secret || busy || (form && form.action !== 'detail')) return;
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
  }, [reload, form, busy, secret, tab, approval, removingNode]);
  async function removeNode(node: NodeInfo) {
    if (!d || gate.current) return;
    gate.current = true;
    setBusy(true);
    setError('');
    announce('');
    try {
      const result = await post<{
        id: string;
        revision: string;
        state: 'removed' | 'draining';
        active_tasks: number;
      }>(endpoint, {
        op: 'remove',
        id: node.principal,
        revision: d.revision,
        confirm: true,
      });
      setData((old) =>
        old
          ? {
              ...old,
              revision: result.revision,
              nodes:
                result.state === 'removed'
                  ? old.nodes.filter((n) => n.principal !== node.principal)
                  : old.nodes.map((n) =>
                      n.principal === node.principal
                        ? { ...n, draining: true, active_tasks: result.active_tasks }
                        : n,
                    ),
            }
          : old,
      );
      setRemovingNode(undefined);
      announce(result.state === 'draining' ? 'mcNodeDrainingNotice' : 'mcNodeRemoved');
      refresh((x) => x + 1);
    } catch (e) {
      const code = reason(e);
      setRemovingNode(undefined);
      setError(code === 'conflict' ? 'mcRemoveConflict' : code);
      if (code === 'conflict') {
        refresh((x) => x + 1);
      }
    } finally {
      gate.current = false;
      setBusy(false);
    }
  }
  async function update(command: Record<string, unknown>) {
    if (!d || gate.current) return;
    gate.current = true;
    setBusy(true);
    setError('');
    announce('');
    try {
      const result = await post<{
        key?: string;
        id?: string;
        label?: string;
        server_instance?: string;
        public_url?: string;
      }>(endpoint, { ...command, revision: d.revision });
      if (result.key) {
        const nodeID = result.id || (typeof command.id === 'string' ? command.id : '');
        const policyLabel =
          typeof command.policy === 'object' && command.policy !== null
            ? (command.policy as Policy).label
            : undefined;
        reveal({
          key: result.key,
          node_id: nodeID,
          label: result.label || policyLabel || nodeID,
          server_instance: result.server_instance || d.server_instance || '',
          public_url:
            result.public_url ||
            d.public_url ||
            (typeof window !== 'undefined' ? window.location.origin : ''),
        });
        setCopiedField('');
      }
      announce('mcApplied');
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
  const nodeLookup = new Map((d?.nodes ?? []).map((n) => [n.principal, n]));
  const displayWorker = (id: string) => {
    const found = nodeLookup.get(id);
    return found ? nodeName(found) : id;
  };
  if (form?.action === 'detail') {
    const detailSavings = detail ? formatSavings(detail.source_bytes, detail.output_bytes) : null;
    const detailDuration = detail ? formatDuration(detail.duration_ms) : null;
    return (
      <Modal title={t('details')} t={t} onClose={close}>
        {problem}
        {detail ? (
          <div className="mc-form mc-task-detail">
            <div className="mc-detail-head">
              <div>
                <strong>
                  {detail.file_name || `${t(kinds[detail.kind])} · ${rootName(detail.root)}`}
                </strong>
                <small>
                  {t(kinds[detail.kind])} · {rootName(detail.root)} · {detail.task_number ? taskLabel(detail.task_number, t) + ' · ' : ''}{detail.id}
                </small>
              </div>
              <button
                type="button"
                className="text-button"
                onClick={() => void copySecretText('task', detail.id)}
              >
                {copiedField === 'task' ? <Check size={14} /> : <Copy size={14} />}
                {t(copiedField === 'task' ? 'mcCopied' : 'mcCopyTaskId')}
              </button>
            </div>
            <dl className="mc-detail-grid">
              <div>
                <dt>{t('mcStatus')}</dt>
                <dd>
                  <StatusBadge tone={taskTone(detail)}>
                    {t(phases[detail.state] ?? 'mcUnknown')}
                  </StatusBadge>
                </dd>
              </div>
              <div>
                <dt>{t('mcResult')}</dt>
                <dd>{detail.output ? t(phases[detail.output] ?? 'mcUnknown') : '—'}</dd>
              </div>
              {detail.source_bytes ? (
                <div>
                  <dt>{t('mcTaskSize')}</dt>
                  <dd>
                    {bytes(detail.source_bytes)}
                    {detail.output_bytes ? ` → ${bytes(detail.output_bytes)}` : ''}
                    {detailSavings ? ` (${t('mcSavedPercent', { p: detailSavings.percent })})` : ''}
                  </dd>
                </div>
              ) : null}
              {detailDuration && (
                <div>
                  <dt>{t('mcTaskElapsed')}</dt>
                  <dd>{detailDuration}</dd>
                </div>
              )}
              {!!detail.target_nodes?.length && (
                <div>
                  <dt>{t('dispatchTargets')}</dt>
                  <dd>{targetLabels(detail.target_nodes, d?.nodes ?? [])}</dd>
                  {detail.waiting_for_targets && <dd>{t('dispatchWaiting')}</dd>}
                </div>
              )}
              {detail.profile && (
                <div>
                  <dt>{t('mcPreset')}</dt>
                  <dd>{profile(detail.profile)}</dd>
                </div>
              )}
              {(detail.kind === 'encoding' || detail.kind === 'automatic_encoding') && (
                <div>
                  <dt>{t('mcActualBackend')}</dt>
                  <dd>{formatExecutionBackend(detail.execution_backend) ?? t('mcUnknown')}</dd>
                </div>
              )}
              {detail.failure_code && (
                <div>
                  <dt>{t('mcFailureReason')}</dt>
                  <dd>{t(detail.failure_code)}</dd>
                </div>
              )}
            </dl>
            <strong>{t('mcAttempts')}</strong>
            {detail.attempts?.length ? (
              detail.attempts.map((a) => (
                <div className="mc-attempt" key={a.id}>
                  <span className="mc-attempt-main">
                    <strong>{displayWorker(a.worker)}</strong>
                    <StatusBadge tone={a.state === 'reported' ? 'ok' : a.state === 'expired' || a.state === 'attempts_exhausted' ? 'danger' : ''}>
                      {t(phases[a.state] ?? 'mcUnknown')}
                    </StatusBadge>
                    {nodeLookup.has(a.worker) && <code>{a.worker.slice(0, 14)}</code>}
                  </span>
                  <small>
                    {date(a.started_ms)}
                    {a.ended_ms ? ' · ' + (formatDuration(a.ended_ms - a.started_ms) ?? '0 s') : ''}
                  </small>
                </div>
              ))
            ) : (
              <small>—</small>
            )}
            <div className="modal-actions">
              {isTaskOutputReviewable(detail) && (
                <button
                  type="button"
                  className="primary"
                  onClick={() => {
                    close();
                    openReview(detail.root, detail.id);
                  }}
                >
                  {t('mediaReview_open')}
                </button>
              )}
              {detail.kind !== 'heif' && ['cancelled', 'attempts_exhausted'].includes(detail.state) && (
                <button
                  type="button"
                  className="button"
                  disabled={busy}
                  onClick={() => void update({ op: 'retry', id: detail.id })}
                >
                  {t('retry')}
                </button>
              )}
              <button type="button" className="button" onClick={close}>
                {t('close')}
              </button>
            </div>
          </div>
        ) : (
          !error && <Empty loading>{t('loading')}</Empty>
        )}
      </Modal>
    );
  }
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
  const pairingCode = secret
    ? buildPairingCode({
        url: secret.public_url,
        instance_id: secret.server_instance,
        node_id: secret.node_id,
        key: secret.key,
        label: secret.label,
      })
    : '';
  const queueCount = d.tasks.filter((x) => ['queued', 'leased'].includes(x.state)).length;
  const reviewCount = d.tasks.filter(
    (x) => !['queued', 'leased'].includes(x.state) && isTaskOutputReviewable(x),
  ).length;
  const tabCounts = [
    `${d.nodes.filter((n) => n.online).length}/${d.nodes.length}`,
    String(queueCount),
    reviewCount > 0 ? String(reviewCount) : String(d.tasks.length - queueCount),
    String(d.presets.length),
  ];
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
              <span className={'mc-tab-count' + (i === 2 && reviewCount > 0 ? ' is-warn' : '')}>
                {tabCounts[i]}
              </span>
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
          tasks={d.tasks}
          edit={(node) => show({ action: 'policy', node })}
          rotate={(node) =>
            confirm(t('mcRotate'), nodeName(node), () => void update({ op: 'rotate', id: node.principal }))
          }
          toggleState={(node) =>
            void update({
              op: 'policy',
              id: node.principal,
              policy: {
                ...node.policy,
                state: node.policy.state === 'ready' ? 'paused' : 'ready',
              },
            })
          }
          inspectTask={(id) => show({ action: 'detail', id })}
          remove={(node) => {
            setError('');
            setRemovingNode(node);
          }}
        />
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
          deleted={partial=>{announce(partial?'savedPartial':'savedSuccess'); refresh(x=>x+1);}}
          openReview={openReview}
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
              {d.presets.length >= 16 && (
                <p className="mc-preset-limit-note">{t('mcPresetLimitNote')}</p>
              )}
              {!d.presets.length && <p className="settings-empty-inline">{t('mcNoPresets')}</p>}
              {d.presets.map((p) => {
                const stats = presetSupportStats(p, d.nodes);
                const ruleUses = presetRuleUsageCount(p, d);
                const legacy = isLegacyThreadedPreset(p);
                return (
                  <div className="mc-preset-row" key={p.name + p.revision}>
                    <button
                      type="button"
                      className="mc-preset"
                      onClick={() => show({ action: 'preset', item: p })}
                    >
                      <strong>
                        {p.name}
                        <span className="settings-count-pill">{p.revision.slice(0, 10)}</span>
                        {legacy && (
                          <span className="mc-meta-chip is-warn">{t('mcPresetLegacyThreads')}</span>
                        )}
                      </strong>
                      <span>
                        {p.settings.encoder} · {p.settings.preset} · CRF {p.settings.crf}
                        {p.settings.max_short_edge ? ' · ' + p.settings.max_short_edge + ' px' : ''}
                        {p.settings.max_fps ? ' · ' + p.settings.max_fps + ' fps' : ''}
                      </span>
                      <span className="mc-preset-stats">
                        <span
                          className={'mc-meta-chip' + (stats.online > 0 && stats.supported === 0 ? ' is-warn' : '')}
                        >
                          {stats.online > 0 && stats.supported === 0
                            ? t('mcPresetZeroSupport')
                            : t('mcPresetSupport', { ok: stats.supported, total: stats.online })}
                        </span>
                        {ruleUses > 0 && (
                          <span className="mc-meta-chip">{t('mcPresetRulesUsed', { n: ruleUses })}</span>
                        )}
                        <ChevronRight size={15} />
                      </span>
                    </button>
                    <button
                      type="button"
                      className="text-button danger-text mc-preset-remove"
                      disabled={busy || ruleUses > 0}
                      title={ruleUses > 0 ? t('mcPresetDeleteInUse') : t('mcPresetDelete')}
                      aria-label={t('mcPresetDelete')}
                      onClick={() =>
                        confirm(
                          t('mcPresetDeleteTitle'),
                          `${p.name} · ${p.revision.slice(0, 10)}`,
                          () =>
                            void update({
                              op: 'delete_preset',
                              profile: { name: p.name, revision: p.revision },
                            }),
                        )
                      }
                    >
                      <Trash2 size={14} aria-hidden="true" />
                    </button>
                  </div>
                );
              })}
            </div>
          </section>
        </>
      )}
      {form && (
        <Modal
          title={t(
            { register: 'mcNew', policy: 'mcNodeAccess', preset: 'mcPreset' }[form.action],
          )}
          t={t}
          busy={busy}
          onClose={close}
        >
          {problem}
          {(form.action === 'register' || form.action === 'policy') && (
            <NodeForm {...editor} node={form.node} all={d.roots} rootName={rootName} />
          )}
          {form.action === 'preset' && (
            <PresetForm {...editor} initial={form.item} limitReached={d.presets.length >= 16} />
          )}
        </Modal>
      )}
      {removingNode && (
        <Modal title={t('mcRemoveNodeTitle')} t={t} busy={busy} onClose={() => setRemovingNode(undefined)}>
          <div className="mc-form mc-remove-dialog">
            <dl className="mc-remove-summary">
              <div>
                <dt>{t('mcLabel')}</dt>
                <dd>{nodeName(removingNode)}</dd>
              </div>
              <div>
                <dt>{t('mcNodeName')}</dt>
                <dd><code>{removingNode.principal}</code></dd>
              </div>
              <div>
                <dt>{t('mcActiveTasks')}</dt>
                <dd>{removingNode.active_tasks ?? 0}</dd>
              </div>
            </dl>
            {(removingNode.active_tasks ?? 0) > 0 || removingNode.draining ? (
              <p className="mc-remove-alert" role="alert">
                {t('mcRemoveBusyWarn', { n: removingNode.active_tasks ?? 0 })}
              </p>
            ) : null}
            <p className="mc-remove-hint">{t('mcRemoveNodeHint')}</p>
            <div className="modal-actions mc-node-form-footer">
              <button type="button" className="button" disabled={busy} onClick={() => setRemovingNode(undefined)}>
                {t('cancel')}
              </button>
              <button
                type="button"
                className="danger"
                disabled={busy}
                onClick={() => void removeNode(removingNode)}
              >
                {t(removingNode.draining || (removingNode.active_tasks ?? 0) > 0 ? 'mcRemoveStopAndDrain' : 'mcRemoveConfirm')}
              </button>
            </div>
          </div>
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
          <div className="mc-form mc-pairing">
            <div className="mc-secret-banner">
              <KeyRound size={16} aria-hidden="true" />
              <span>{t('mcPairingCodeHint')}</span>
            </div>
            <div className="mc-secret-box is-primary">
              <div className="mc-secret-head">
                <span>{t('mcPairingCode')}</span>
                <button
                  type="button"
                  className={`primary${copiedField === 'pair' ? ' is-copied' : ''}`}
                  onClick={() => void copySecretText('pair', pairingCode)}
                >
                  {copiedField === 'pair' ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
                  {t(copiedField === 'pair' ? 'mcCopied' : 'mcCopyPairingCode')}
                </button>
              </div>
              <input readOnly aria-label={t('mcPairingCode')} onFocus={(e) => e.target.select()} value={pairingCode} />
            </div>
            <div className="mc-secret-box">
              <div className="mc-secret-head">
                <span>{t('mcRawKey')}</span>
                <button
                  type="button"
                  className={`button${copiedField === 'key' ? ' is-copied' : ''}`}
                  onClick={() => void copySecretText('key', secret.key)}
                >
                  {copiedField === 'key' ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
                  {t(copiedField === 'key' ? 'mcCopied' : 'mcCopyRawKey')}
                </button>
              </div>
              <input readOnly aria-label={t('mcRawKey')} onFocus={(e) => e.target.select()} value={secret.key} />
            </div>
            <p className="mc-secret-warn">{t('mcKeyHint')}</p>
            {copiedField === 'failed' ? (
              <div role="alert" className="mc-form-validation">{t('mcCopyFailed')}</div>
            ) : null}
            <div className="modal-actions mc-node-form-footer">
              <button type="button" className="button" onClick={close}>{t('close')}</button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}
