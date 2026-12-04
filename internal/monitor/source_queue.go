package monitor

import (
	"container/list"
	"sync"
	"time"
)

type eventKey struct {
	watch int
	name  string
}

type sourceQueue struct {
	mu         sync.Mutex
	items      list.List
	writes     map[eventKey]*list.Element
	writeCount int
	capacity   int
	epoch      uint64
	sequence   uint64
	gap        *sourceEvent
	metrics    sourceMetrics
	wake       chan struct{}
	closed     bool
}

func newSourceQueue(capacity int) *sourceQueue {
	return &sourceQueue{capacity: capacity, epoch: 1, writes: map[eventKey]*list.Element{}, wake: make(chan struct{}, 1)}
}

func pureWrite(event sourceEvent) bool {
	return event.Kind&(writeEvent|metadataEvent) != 0 && event.Kind&^(writeEvent|metadataEvent|directoryEvent) == 0
}

func (q *sourceQueue) notify() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *sourceQueue) rememberGap(event sourceEvent) {
	if event.HistoryLost {
		q.epoch++
		clear(q.writes)
	}
	event.Kind = overflowEvent
	event.Epoch = q.epoch
	if q.gap == nil {
		q.gap = &event
		return
	}
	q.gap.Dropped += event.Dropped
	q.gap.Epoch = q.epoch
	q.gap.When = event.When
	if !event.Scoped || !q.gap.Scoped || event.Watch != q.gap.Watch {
		q.gap.Scoped = false
	}
	if event.HistoryLost {
		q.gap.HistoryLost = true
		q.gap.Reason = event.Reason
	}
}

func (q *sourceQueue) discard(event sourceEvent) {
	q.metrics.QueueDropped++
	q.rememberGap(sourceEvent{Watch: event.Watch, When: event.When, Dropped: 1, Scoped: pureWrite(event), HistoryLost: !pureWrite(event), Reason: "queue_overflow"})
}

func (q *sourceQueue) remove(element *list.Element) sourceEvent {
	event := element.Value.(sourceEvent)
	q.items.Remove(element)
	if pureWrite(event) {
		q.writeCount--
		key := eventKey{event.Watch, event.Name}
		if q.writes[key] == element {
			delete(q.writes, key)
		}
	}
	return event
}

func (q *sourceQueue) push(event sourceEvent) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	if event.When.IsZero() {
		event.When = time.Now()
	}
	defer q.notify()
	if event.Kind&overflowEvent != 0 {
		event.Dropped = max(1, event.Dropped)
		event.HistoryLost = true
		if event.Reason == "kernel_overflow" {
			q.metrics.KernelOverflows += event.Dropped
		} else {
			q.metrics.Faults += event.Dropped
		}
		q.rememberGap(event)
		return
	}
	q.sequence++
	event.Sequence = q.sequence
	event.Epoch = q.epoch
	key := eventKey{event.Watch, event.Name}
	if pureWrite(event) {
		if existing := q.writes[key]; existing != nil {
			event.Kind |= existing.Value.(sourceEvent).Kind
			existing.Value = event
			q.metrics.Coalesced++
			return
		}
		if q.writeCount >= max(1, q.capacity/2) {
			q.discard(event)
			return
		}
	}
	if q.items.Len() >= q.capacity {
		var disposable *list.Element
		for element := q.items.Front(); element != nil; element = element.Next() {
			if pureWrite(element.Value.(sourceEvent)) {
				disposable = element
				break
			}
		}
		if disposable == nil {
			q.discard(event)
			return
		}
		q.discard(q.remove(disposable))
	}
	if pureWrite(event) {
		q.writeCount++
		q.writes[key] = q.items.PushBack(event)
	} else {
		clear(q.writes)
		q.items.PushBack(event)
	}
}

func (q *sourceQueue) pop() (sourceEvent, bool, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.gap != nil {
		event := *q.gap
		q.gap = nil
		return event, true, false
	}
	if first := q.items.Front(); first != nil {
		return q.remove(first), true, false
	}
	return sourceEvent{}, false, q.closed
}

func (q *sourceQueue) snapshot() sourceMetrics {
	q.mu.Lock()
	defer q.mu.Unlock()
	result := q.metrics
	result.Depth = q.items.Len()
	result.Epoch = q.epoch
	return result
}

func (q *sourceQueue) finish() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.notify()
}

func (q *sourceQueue) dispatch(stop <-chan struct{}, output chan<- sourceEvent) {
	defer close(output)
	for {
		event, ok, done := q.pop()
		if done {
			return
		}
		if ok {
			select {
			case output <- event:
			case <-stop:
				return
			}
			continue
		}
		select {
		case <-q.wake:
		case <-stop:
			return
		}
	}
}
