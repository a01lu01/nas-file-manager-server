package monitor

import (
	"testing"
	"time"
)

func drainQueue(q *sourceQueue) []sourceEvent {
	var events []sourceEvent
	for {
		event, ok, _ := q.pop()
		if !ok {
			return events
		}
		events = append(events, event)
	}
}

func TestQueueCoalescesBurstAndPreservesControlOrder(t *testing.T) {
	q := newSourceQueue(8)
	q.push(sourceEvent{Watch: 1, Name: "video.mp4", Kind: writeEvent | createEvent})
	for range 100000 {
		q.push(sourceEvent{Watch: 1, Name: "video.mp4", Kind: writeEvent})
	}
	q.push(sourceEvent{Watch: 1, Name: "video.mp4", Kind: closeEvent})
	q.push(sourceEvent{Watch: 1, Name: "video.mp4", Kind: writeEvent})
	q.push(sourceEvent{Watch: 1, Name: "video.mp4", Kind: removeEvent | moveFromEvent, Cookie: 17})
	q.push(sourceEvent{Watch: 1, Name: "renamed.mp4", Kind: moveEvent, Cookie: 17})
	metrics := q.snapshot()
	if metrics.Coalesced != 99999 || metrics.QueueDropped != 0 || metrics.Depth != 6 {
		t.Fatal(metrics)
	}
	events := drainQueue(q)
	wanted := []eventKind{writeEvent | createEvent, writeEvent, closeEvent, writeEvent, removeEvent | moveFromEvent, moveEvent}
	if len(events) != len(wanted) {
		t.Fatal(events)
	}
	for index, kind := range wanted {
		if events[index].Kind != kind {
			t.Fatal(index, events[index])
		}
	}
	if events[4].Cookie != events[5].Cookie || events[4].Epoch != events[5].Epoch {
		t.Fatal("move correlation lost")
	}
}

func TestQueuePressurePrioritizesControlsAndReportsBoundedGaps(t *testing.T) {
	q := newSourceQueue(4)
	for _, name := range []string{"a", "b", "c"} {
		q.push(sourceEvent{Watch: 1, Name: name, Kind: writeEvent})
	}
	gap, ok, _ := q.pop()
	if !ok || gap.Kind != overflowEvent || !gap.Scoped || gap.HistoryLost || gap.Dropped != 1 {
		t.Fatal(gap)
	}
	q.push(sourceEvent{Watch: 1, Name: "a", Kind: closeEvent})
	q.push(sourceEvent{Watch: 1, Name: "a", Kind: removeEvent | moveFromEvent, Cookie: 1})
	q.push(sourceEvent{Watch: 1, Name: "b", Kind: moveEvent, Cookie: 1})
	q.push(sourceEvent{Watch: 1, Name: "b", Kind: removeEvent})
	q.push(sourceEvent{Watch: 1, Name: "extra", Kind: createEvent})
	metrics := q.snapshot()
	if metrics.Depth > 4 || metrics.QueueDropped != 4 {
		t.Fatal(metrics)
	}
	events := drainQueue(q)
	if events[0].Kind != overflowEvent || !events[0].HistoryLost || events[0].Epoch <= 1 {
		t.Fatal(events)
	}
	for _, event := range events[1:] {
		if pureWrite(event) {
			t.Fatal("control capacity was used by a pending write", events)
		}
	}
}

func TestKernelOverflowStartsANewHistoryEpoch(t *testing.T) {
	q := newSourceQueue(8)
	q.push(sourceEvent{Watch: 1, Name: "old", Kind: removeEvent | moveFromEvent, Cookie: 1})
	q.push(sourceEvent{Kind: overflowEvent, Dropped: 1, Reason: "kernel_overflow"})
	q.push(sourceEvent{Watch: 1, Name: "new", Kind: moveEvent, Cookie: 1})
	events := drainQueue(q)
	if len(events) != 3 || !events[0].HistoryLost || events[1].Epoch == events[2].Epoch || q.snapshot().KernelOverflows != 1 {
		t.Fatal(events, q.snapshot())
	}
}

func TestQueueDispatcherCancelsWhileConsumerIsBlocked(t *testing.T) {
	q := newSourceQueue(8)
	q.push(sourceEvent{Watch: 1, Name: "file", Kind: closeEvent})
	stop := make(chan struct{})
	output := make(chan sourceEvent)
	done := make(chan struct{})
	go func() { q.dispatch(stop, output); close(done) }()
	close(stop)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked dispatcher leaked")
	}
	if _, open := <-output; open {
		t.Fatal("output remained open")
	}
}

func TestMetadataCoalescingKeepsTheUnderlyingWriteSignal(t *testing.T) {
	q := newSourceQueue(8)
	q.push(sourceEvent{Watch: 1, Name: "video.mp4", Kind: writeEvent})
	q.push(sourceEvent{Watch: 1, Name: "video.mp4", Kind: metadataEvent})
	events := drainQueue(q)
	if len(events) != 1 || events[0].Kind&writeEvent == 0 || events[0].Kind&metadataEvent == 0 {
		t.Fatal(events)
	}
}
