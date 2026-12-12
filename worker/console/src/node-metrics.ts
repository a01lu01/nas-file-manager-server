import type { Adapter, NodeSnapshot, View } from './model'

// Build 4 sends only the local machine. A history row is not a heartbeat.
export function nodeList(view: View): NodeSnapshot[] {
  return view.nodes?.length ? view.nodes : [{ ...view, id: 'local', online: true }]
}

export function pickNode(nodes: NodeSnapshot[], id: string) {
  return nodes.find((n) => n.id === id) ?? nodes.find((n) => n.id === 'local') ?? nodes[0]
}

export function nodeState(node: NodeSnapshot, connected: boolean, now: number) {
  if (!connected) return 'noConnection'
  if (!node.online) return 'offlineNode'
  // Both timestamps are supplied by the hub, never the browser's wall clock.
  const at = node.system.sampledAt
  if (node.validUntil != null) {
    if (!Number.isFinite(node.validUntil) || node.validUntil <= now || !at || at > now)
      return 'unavailableNode'
  } else if ((at == null && node.id !== 'local') || (at != null && (at <= 0 || now - at > 15000)))
    return 'unavailableNode'
  return 'availableNode'
}

export function reading(value: number | null | undefined) {
  return value != null && Number.isFinite(value) && value >= 0 && value <= 100 ? value : null
}

export function ratio(used: number | null | undefined, total: number | null | undefined) {
  if (used == null || total == null || !Number.isFinite(total) || total <= 0) return null
  return reading(100 * (used / total))
}

export function displayPercent(input: number | null | undefined) {
  const value = reading(input)
  if (value === null) return '—'
  if (value > 0 && value < 0.1) return '<0.1%'
  if (value < 100 && value > 99.9) return '>99.9%'
  return Math.round(value * 10) / 10 + '%'
}

function maxReading(values: (number | null)[]) {
  const known = values.filter((value): value is number => value !== null)
  return known.length ? Math.max(...known) : null
}

export function pickAdapter(devices: Adapter[], index: number) {
  return devices.find((device) => device.index === index) ?? devices[0]
}

export function counters(node: NodeSnapshot, selected?: Adapter) {
  const { cpu, ram, available, adapters } = node.system
  const devices = selected ? [selected] : (adapters ?? [])
  return {
    cpu: reading(cpu),
    ram: ratio(ram - available, ram),
    gpu: maxReading(devices.map((device) => reading(device.load))),
    vram: maxReading(devices.map((device) => ratio(device.used, device.total))),
    workspace: ratio(node.used, node.quota),
  }
}
