package monitor

import "strings"

func withinScope(scope, name string) bool {
	return scope == "." || name == scope || strings.HasPrefix(name, scope+"/")
}

func (m *rootMonitor) queueRescan(scope string) {
	for queued := range m.rescans {
		if withinScope(queued, scope) {
			return
		}
		if withinScope(scope, queued) {
			delete(m.rescans, queued)
		}
	}
	if len(m.rescans) >= min(32, m.policy.MaxDirectories) {
		clear(m.rescans)
		scope = "."
	}
	m.rescans[scope] = true
}

func (m *rootMonitor) updateMetrics() {
	value := m.source.Metrics()
	if m.state.CoalescedCount != m.metricBase.Coalesced+value.Coalesced || m.state.QueueDroppedCount != m.metricBase.QueueDropped+value.QueueDropped || m.state.KernelOverflowCount != m.metricBase.KernelOverflows+value.KernelOverflows || m.state.OverflowCount != m.legacyOverflow+m.metricBase.QueueDropped+value.QueueDropped+m.metricBase.KernelOverflows+value.KernelOverflows+value.Faults {
		m.dirty = true
	}
	m.state.CoalescedCount = m.metricBase.Coalesced + value.Coalesced
	m.state.QueueDroppedCount = m.metricBase.QueueDropped + value.QueueDropped
	m.state.KernelOverflowCount = m.metricBase.KernelOverflows + value.KernelOverflows
	m.state.OverflowCount = m.legacyOverflow + m.state.QueueDroppedCount + m.state.KernelOverflowCount + value.Faults
	m.state.EventQueueDepth = value.Depth
}

func (m *rootMonitor) finishReconciliation() {
	if m.scanner.active() {
		return
	}
	if len(m.rescans) > 0 {
		for scope := range m.rescans {
			m.scanner.add(scope, m.policy.MaxDirectories)
		}
		clear(m.rescans)
		return
	}
	if !m.hardGap && !m.paused && m.state.ReconciliationPending {
		m.state.ReconciliationPending = false
		m.state.GapCode = ""
		m.scanEntries = 0
		m.dirty = true
	}
}
