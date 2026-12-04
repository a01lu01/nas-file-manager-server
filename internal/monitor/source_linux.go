//go:build linux

package monitor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"golang.org/x/sys/unix"
)

type linuxSource struct {
	fd     int
	events chan sourceEvent
	stop   chan struct{}
	worker sync.WaitGroup
	once   sync.Once
	queue  *sourceQueue
}

func newSource() (eventSource, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	s := &linuxSource{fd: fd, events: make(chan sourceEvent), stop: make(chan struct{}), queue: newSourceQueue(1024)}
	s.worker.Go(s.read)
	s.worker.Go(func() { s.queue.dispatch(s.stop, s.events) })
	return s, nil
}

func (s *linuxSource) Add(file files.File) (int, error) {
	handle, ok := file.(interface{ Fd() uintptr })
	if !ok {
		return 0, files.ErrUnsupported
	}
	// The already-opened directory was resolved inside os.Root. Following this
	// proc descriptor avoids a second lookup through a mutable NAS pathname.
	name := fmt.Sprintf("/proc/self/fd/%d", handle.Fd())
	mask := uint32(unix.IN_CREATE | unix.IN_MODIFY | unix.IN_CLOSE_WRITE | unix.IN_ATTRIB | unix.IN_MOVED_TO | unix.IN_MOVED_FROM | unix.IN_DELETE | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF | unix.IN_UNMOUNT | unix.IN_ONLYDIR)
	return unix.InotifyAddWatch(s.fd, name, mask)
}

func (s *linuxSource) Remove(watch int)           { unix.InotifyRmWatch(s.fd, uint32(watch)) }
func (s *linuxSource) Events() <-chan sourceEvent { return s.events }
func (s *linuxSource) Metrics() sourceMetrics     { return s.queue.snapshot() }
func (s *linuxSource) Close() error {
	s.once.Do(func() { close(s.stop); s.worker.Wait(); unix.Close(s.fd) })
	return nil
}

func (s *linuxSource) read() {
	defer s.queue.finish()
	buffer := make([]byte, 64<<10)
	for {
		select {
		case <-s.stop:
			return
		default:
		}
		count, err := unix.Read(s.fd, buffer)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) {
			unix.Poll([]unix.PollFd{{Fd: int32(s.fd), Events: unix.POLLIN}}, 200)
			continue
		}
		if err != nil {
			s.queue.push(sourceEvent{Kind: overflowEvent, Dropped: 1, Reason: "source_unavailable"})
			return
		}
		for position := 0; position+16 <= count; {
			watch := int(int32(binary.NativeEndian.Uint32(buffer[position:])))
			mask := binary.NativeEndian.Uint32(buffer[position+4:])
			cookie := binary.NativeEndian.Uint32(buffer[position+8:])
			length := int(binary.NativeEndian.Uint32(buffer[position+12:]))
			if length > count-position-16 {
				s.queue.push(sourceEvent{Kind: overflowEvent, Dropped: 1, Reason: "source_unavailable"})
				break
			}
			name := strings.TrimRight(string(buffer[position+16:position+16+length]), "\x00")
			position += 16 + length
			kind := eventKind(0)
			if mask&(unix.IN_CREATE|unix.IN_MODIFY) != 0 {
				kind |= writeEvent
			}
			if mask&unix.IN_ATTRIB != 0 {
				kind |= metadataEvent
			}
			if mask&unix.IN_CREATE != 0 {
				kind |= createEvent
			}
			if mask&unix.IN_CLOSE_WRITE != 0 {
				kind |= closeEvent
			}
			if mask&unix.IN_MOVED_TO != 0 {
				kind |= moveEvent
			}
			if mask&(unix.IN_DELETE|unix.IN_MOVED_FROM) != 0 {
				kind |= removeEvent
			}
			if mask&unix.IN_MOVED_FROM != 0 {
				kind |= moveFromEvent
			}
			if mask&unix.IN_ISDIR != 0 {
				kind |= directoryEvent
			}
			if mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF|unix.IN_UNMOUNT|unix.IN_IGNORED) != 0 {
				kind |= invalidEvent
			}
			if mask&unix.IN_Q_OVERFLOW != 0 {
				kind |= overflowEvent
			}
			if kind != 0 {
				reason := ""
				if kind&overflowEvent != 0 {
					reason = "kernel_overflow"
				}
				s.queue.push(sourceEvent{Watch: watch, Name: name, Kind: kind, Cookie: cookie, Dropped: 1, Reason: reason})
			}
		}
	}
}
