import { useState } from 'react'
import { Activity, Check, Cpu, Server, SlidersHorizontal } from 'lucide-react'
import { bytes, meterTone, stamp, type Library, type NodeSnapshot, type View } from './model'
import { counters, displayPercent, nodeList, nodeState, pickAdapter, pickNode } from './node-metrics'
import { Refresh, OpenNAS, type Controls } from './shell'
import { Copy, Running } from './tasks'
import type { T } from './text'
import type { Section } from './policy-model'

type NodeProps = Controls & {
  configure?: (target: Section) => void
  view: View
  lib?: Library
  lang: string
  online: boolean
}

function Availability({ state, t }: { state: ReturnType<typeof nodeState>; t: T }) {
  return (
    <span
      className={'status ' + (state === 'availableNode' ? 'status-completed' : 'status-needs_verification')}
    >
      {t(state)}
    </span>
  )
}

function Compare({
  nodes,
  selected,
  choose,
  t,
  online,
  now,
}: {
  nodes: NodeSnapshot[]
  selected: string
  choose: (id: string) => void
  t: T
  online: boolean
  now: number
}) {
  const labels = [t('node'), t('nodeStatus'), t('usedSlots'), 'CPU', t('ram'), 'GPU', t('memoryGPU')]
  return (
    <section className="settings-card">
      <div className="settings-card-header">
        <div className="settings-card-title">
          <Server size={18} aria-hidden="true" />
          <div>
            <h3>
              {t('hosts')} <span className="settings-count-pill">{nodes.length}</span>
            </h3>
            {nodes.some((n) => (n.system.adapters?.length ?? 0) > 1) && (
              <p className="settings-card-desc">{t('peakAdapter')}</p>
            )}
          </div>
        </div>
      </div>
      <div className="tasks-table-wrap node-compare">
        <table className="tasks-table" aria-label={t('hosts')}>
          <thead>
            <tr>
              {labels.map((name) => (
                <th key={name} scope="col">
                  {name}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {nodes.map((node) => {
              const state = nodeState(node, online, now)
              const live = state === 'availableNode'
              const metrics = counters(node)
              const active = node.id === selected
              return (
                <tr key={node.id} data-active={active}>
                  <td>
                    <button
                      className="button node-choose"
                      type="button"
                      aria-pressed={active}
                      onClick={() => choose(node.id)}
                    >
                      {active ? (
                        <Check size={15} aria-hidden="true" />
                      ) : (
                        <Server size={15} aria-hidden="true" />
                      )}
                      <span>
                        {node.node}
                        {node.id === 'local' && ' · ' + t('host')}
                      </span>
                    </button>
                  </td>
                  <td data-label={labels[1]}>
                    <Availability state={state} t={t} />
                  </td>
                  <td data-label={labels[2]}>{live ? node.running.length + ' / ' + node.capacity : '—'}</td>
                  {[metrics.cpu, metrics.ram, metrics.gpu, metrics.vram].map((value, i) => (
                    <td key={labels[i + 3]} data-label={labels[i + 3]} className="tasks-num-cell">
                      {displayPercent(live ? value : null)}
                    </td>
                  ))}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </section>
  )
}

function Ring({ title, value, detail }: { title: string; value: number | null; detail: string }) {
  const text = displayPercent(value)
  const tone = meterTone(value)
  return (
    <div className={'node-reading' + (tone ? ' ' + tone : '')}>
      <div
        className="node-ring"
        role={value === null ? 'img' : 'meter'}
        aria-label={value === null ? title + ' · ' + detail : title}
        aria-valuemin={value === null ? undefined : 0}
        aria-valuemax={value === null ? undefined : 100}
        aria-valuenow={value ?? undefined}
        aria-valuetext={value === null ? undefined : text}
      >
        <svg viewBox="0 0 100 100" aria-hidden="true" focusable="false">
          <circle className="node-track" cx="50" cy="50" r="46" />
          {value !== null && value > 0 && (
            <circle
              className="node-arc"
              cx="50"
              cy="50"
              r="46"
              pathLength="100"
              strokeLinecap={value < 2.5 || value > 97.5 ? 'butt' : 'round'}
              strokeDasharray="100 100"
              strokeDashoffset={100 - value}
              transform="rotate(-90 50 50)"
            />
          )}
        </svg>
        <div className="node-ring-text" aria-hidden="true">
          <strong>{text}</strong>
          <span>{title}</span>
        </div>
      </div>
      <span className="settings-card-desc">{detail}</span>
    </div>
  )
}

function EngineBar({ label, value }: { label: string; value: number }) {
  const tone = meterTone(value)
  const width = Math.min(100, Math.max(0, value))
  return (
    <div className={'engine-row' + (tone ? ' ' + tone : '')}>
      <span className="settings-info-label">{label}</span>
      <svg className="engine-track" viewBox="0 0 100 6" preserveAspectRatio="none" aria-hidden="true">
        {width > 0 && <rect className="engine-fill" x="0" y="0" width={width} height="6" />}
      </svg>
      <span className="settings-info-value">{displayPercent(value)}</span>
    </div>
  )
}

function Resources({ node, t, lang }: { node: NodeSnapshot; t: T; lang: string }) {
  const [device, choose] = useState(0)
  const { ram, available, adapters = [], sampledAt } = node.system
  const card = pickAdapter(adapters, device)
  const metrics = counters(node, card)
  const noSample = t('noSample')
  const pair = (used: number, total: number) => bytes(used) + ' / ' + bytes(total)
  return (
    <section className="settings-card">
      <div className="settings-card-header">
        <div className="settings-card-title">
          <Activity size={18} aria-hidden="true" />
          <div>
            <h3>{t('utilization')}</h3>
            <p className="settings-card-desc">{t('nodeMetricsHint')}</p>
          </div>
        </div>
        <div className="settings-hero-input-row">
          {sampledAt ? (
            <span className="settings-card-desc">
              {t('updated', { time: new Date(sampledAt).toLocaleTimeString(lang, { hour12: false }) })}
            </span>
          ) : null}
          {adapters.length > 1 && (
            <label className="settings-field">
              {t('device')}
              <select value={card.index} onChange={(e) => choose(Number(e.target.value))}>
                {adapters.map((d) => (
                  <option key={d.index} value={d.index}>
                    GPU {d.index} · {d.name}
                  </option>
                ))}
              </select>
            </label>
          )}
        </div>
      </div>
      <div className="settings-card-body">
        <div className="node-rings">
          <Ring
            title="CPU"
            value={metrics.cpu}
            detail={metrics.cpu === null ? t('loadingSample') : t('wholeHost')}
          />
          <Ring
            title={t('ram')}
            value={metrics.ram}
            detail={metrics.ram === null ? noSample : pair(ram - available, ram)}
          />
          <Ring title="GPU" value={metrics.gpu} detail={card?.name || noSample} />
          <Ring
            title={t('memoryGPU')}
            value={metrics.vram}
            detail={
              metrics.vram === null || card?.used == null || card.total == null
                ? noSample
                : pair(card.used, card.total)
            }
          />
          <Ring
            title={t('workspace')}
            value={metrics.workspace}
            detail={metrics.workspace === null ? t('noEstimate') : pair(node.used, node.quota)}
          />
        </div>
        {card && (card.encode != null || card.decode != null) && (
          <div className="engine-bars">
            <span className="engine-title">{t('engineActivity')}</span>
            {card.encode != null && <EngineBar label={t('driverLoad')} value={card.encode} />}
            {card.decode != null && <EngineBar label={t('driverDecode')} value={card.decode} />}
          </div>
        )}
      </div>
    </section>
  )
}

function Capabilities({
  node: v,
  t,
  configure,
}: {
  node: NodeSnapshot
  t: T
  configure?: NodeProps['configure']
}) {
  const groups: [string, Section, [string, string][]][] = [
    [
      'capGroupCompute',
      'compute',
      [
        ['FFmpeg', v.tool],
        [t('decoder'), String(v.threads)],
        [t('processCpu'), v.cpus || '—'],
        [t('cpuQuota'), v.system.limits?.milliCpu ? String(v.system.limits.milliCpu / 1000) + ' CPU' : '—'],
        [t('encoder'), v.encoders.join(' · ') || '—'],
        ...(v.encodeThreads ? [[t('threadCap'), String(v.encodeThreads)] as [string, string]] : []),
      ],
    ],
    [
      'section_acceleration',
      'acceleration',
      [
        ['NVENC', v.gpu ? v.gpu + (v.gpuCQ != null ? ' · CQ ' + v.gpuCQ : '') : t('disabled')],
        [
          t('memoryGPU'),
          v.system.adapters?.length
            ? v.system.adapters.map((a) => bytes(a.total ?? undefined)).join(' · ')
            : '—',
        ],
      ],
    ],
    [
      'capGroupStorage',
      'storage',
      [
        [t('disk'), bytes(v.free)],
        [t('quota'), bytes(v.quota)],
        [t('reserve'), bytes(v.reserve)],
        [t('retention'), v.cacheHours != null ? v.cacheHours + ' h' : '—'],
      ],
    ],
    [
      'section_transfer',
      'transfer',
      [
        [t('transferRate'), v.rate ? bytes(v.rate) + '/s' : '—'],
        [t('blockSize'), bytes(v.range)],
        [t('pollTime'), v.galleryWait != null ? v.galleryWait + ' s' : '—'],
        ['HEIC / HEIF', t(v.heif ? 'enabled' : 'disabled')],
      ],
    ],
    [
      'capGroupMemory',
      'performance',
      [
        [t('processRam'), bytes(v.system.limits?.memoryBytes)],
        [t('ramHeadroom'), bytes(v.system.limits?.remainingBytes)],
        [t('memoryReserve'), v.memoryReserve ? bytes(v.memoryReserve) : t('disabled')],
      ],
    ],
  ]
  return (
    <section className="settings-card">
      <div className="settings-card-header">
        <div className="settings-card-title">
          <Cpu size={18} aria-hidden="true" />
          <h3>
            {t('nodeCapacity')}
            {v.container && <span className="settings-count-pill">{t('container')}</span>}
          </h3>
        </div>
      </div>
      <div className="settings-card-body cap-groups">
        {groups.map(([groupKey, target, items]) => (
          <div key={groupKey} className="cap-group">
            <div className="policy-heading">
              <h4 className="cap-group-title">{t(groupKey)}</h4>
              {configure && (
                <button type="button" className="text-button" onClick={() => configure(target)}>
                  {t('policyConfigure')}
                </button>
              )}
            </div>
            <div className="settings-grid-two">
              {items.map(([key, value]) => (
                <div key={key} className="settings-info-strip">
                  <span className="settings-info-label">{key}</span>
                  <span className="settings-info-value">{value}</span>
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
    </section>
  )
}

const presetFields = ['max_short_edge', 'max_fps', 'keyframe_interval_seconds'] as const

function ManagedPresets({
  lib,
  rejected = 0,
  home,
  t,
}: {
  lib: Library
  rejected?: number
  home: string
  t: T
}) {
  return (
    <section className="settings-card" aria-label={t('syncedPresets')}>
      <div className="settings-card-header">
        <div className="settings-card-title">
          <SlidersHorizontal size={18} aria-hidden="true" />
          <div>
            <h3>
              {t('syncedPresets')} <span className="settings-count-pill">{lib.items.length}</span>
            </h3>
            <p className="settings-card-desc">{t('managedHint')}</p>
          </div>
        </div>
        {home && <OpenNAS home={home} t={t} />}
      </div>
      <div className="settings-card-body profile-compact-body">
        {rejected > 0 && (
          <div role="status" className="pair-note">
            {t('unsupportedProfiles', { count: String(rejected) })}
          </div>
        )}
        {!lib.items.length ? (
          <p className="settings-card-desc">{t('noProfiles')}</p>
        ) : (
          <div className="managed-preset-list">
            {lib.items.map((p) => {
              const s = p.settings
              return (
                <div key={p.name + p.revision} className="managed-preset-item">
                  <div className="managed-preset-head">
                    <strong>{p.name}</strong>
                    <span className="task-chip">
                      {s.encoder} · CRF {s.crf} · {s.preset}
                    </span>
                  </div>
                  <div className="managed-preset-meta">
                    {presetFields.map((key) => (
                      <span key={key} className="settings-card-desc">
                        {t(key)}: {s[key] || t(key === 'keyframe_interval_seconds' ? 'default' : 'unlimited')}
                      </span>
                    ))}
                  </div>
                  <div className="profile-rev-row">
                    <span className="settings-info-label">{t('shortRev')}</span>
                    <Copy t={t} value={p.revision} />
                  </div>
                </div>
              )
            })}
          </div>
        )}
      </div>
    </section>
  )
}

export function Node({ configure, view, lib, t, lang, refresh, loading, online }: NodeProps) {
  const [picked, choose] = useState('local')
  const nodes = nodeList(view)
  const node = pickNode(nodes, picked)
  const state = nodeState(node, online, view.now)
  const live = state === 'availableNode'
  const local = node.id === 'local'
  return (
    <div className="settings-page">
      {nodes.length > 1 && (
        <Compare nodes={nodes} selected={node.id} choose={choose} t={t} online={online} now={view.now} />
      )}
      <section className="settings-hero">
        <div className="settings-hero-intro">
          <div className="settings-hero-heading">
            <Server size={18} aria-hidden="true" />
            <h2 className="node-hostname">{node.node}</h2>
            {local && <span className="status">{t('host')}</span>}
            <Availability state={state} t={t} />
          </div>
          {live && (
            <p className="settings-hero-desc">
              {t('usedSlots')} {node.running.length} / {node.capacity}
            </p>
          )}
          <div className="settings-hero-active">
            <span>{t(local ? 'lastNAS' : 'lastSample')}</span>
            <code>{stamp(local ? view.lastNAS : (node.system.sampledAt ?? 0), lang)}</code>
          </div>
        </div>
        <div className="settings-hero-input-row">
          {local && configure && (
            <button type="button" className="button" onClick={() => configure('connection')}>
              <SlidersHorizontal size={15} aria-hidden="true" />
              {t('policyConfigure')}
            </button>
          )}
          <Refresh {...{ t, loading, refresh }} />
          <OpenNAS home={view.home} t={t} />
        </div>
      </section>
      {live && (
        <>
          <Resources key={node.id} node={node} t={t} lang={lang} />
          {!local && <Running view={{ now: view.now, running: node.running }} t={t} remote={true} />}
          <Capabilities node={node} t={t} configure={local ? configure : undefined} />
        </>
      )}
      {local && lib?.remote && (
        <ManagedPresets lib={lib} rejected={view.intake?.rejected ?? 0} home={view.home} t={t} />
      )}
    </div>
  )
}
