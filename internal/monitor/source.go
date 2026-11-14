package monitor

import "github.com/a01lu01/nas-file-manager-server/internal/files"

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
)

type sourceEvent struct {
	Watch   int
	Name    string
	Kind    eventKind
	Dropped int64
}

type eventSource interface {
	Add(files.File) (int, error)
	Remove(int)
	Events() <-chan sourceEvent
	Close() error
}
