package monitor

import (
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"time"
)

type eventKind uint32

const (
	writeEvent eventKind = 1 << iota
	closeEvent
	moveEvent
	removeEvent
	directoryEvent
	invalidEvent
	overflowEvent
	createEvent
	moveFromEvent
	metadataEvent
)

type sourceEvent struct {
	Watch       int
	Name        string
	Kind        eventKind
	Dropped     int64
	Cookie      uint32
	Epoch       uint64
	Sequence    uint64
	When        time.Time
	Scoped      bool
	HistoryLost bool
	Reason      string
}

type sourceMetrics struct {
	Epoch           uint64
	Coalesced       int64
	QueueDropped    int64
	KernelOverflows int64
	Faults          int64
	Depth           int
}

type eventSource interface {
	Add(files.File) (int, error)
	Remove(int)
	Events() <-chan sourceEvent
	Metrics() sourceMetrics
	Close() error
}
