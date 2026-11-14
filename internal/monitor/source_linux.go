//go:build linux

package monitor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"golang.org/x/sys/unix"
)

type linuxSource struct {
	fd      int
	events  chan sourceEvent
	stop    chan struct{}
	worker  sync.WaitGroup
	once    sync.Once
	dropped atomic.Int64
}

func newSource() (eventSource, error) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, err
	}
	s := &linuxSource{fd: fd, events: make(chan sourceEvent, 256), stop: make(chan struct{})}
	s.worker.Go(s.read)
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
func (s *linuxSource) Close() error {
	s.once.Do(func() { close(s.stop); s.worker.Wait(); unix.Close(s.fd) })
	return nil
}

func (s *linuxSource) offer(event sourceEvent) {
	select {
	case s.events <- event:
	default:
		s.dropped.Add(1)
	}
}

func (s *linuxSource) read() {
	defer close(s.events)
	buffer := make([]byte, 64<<10)
	for {
		select {
		case <-s.stop:
			return
		default:
		}
		if count := s.dropped.Swap(0); count > 0 {
			select {
			case s.events <- sourceEvent{Kind: overflowEvent, Dropped: count}:
			default:
				s.dropped.Add(count)
			}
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
			s.offer(sourceEvent{Kind: overflowEvent, Dropped: 1})
			return
		}
		for position := 0; position+16 <= count; {
			watch := int(int32(binary.NativeEndian.Uint32(buffer[position:])))
			mask := binary.NativeEndian.Uint32(buffer[position+4:])
			length := int(binary.NativeEndian.Uint32(buffer[position+12:]))
			if length > count-position-16 {
				s.offer(sourceEvent{Kind: overflowEvent, Dropped: 1})
				break
			}
			name := strings.TrimRight(string(buffer[position+16:position+16+length]), "\x00")
			position += 16 + length
			kind := eventKind(0)
			if mask&(unix.IN_CREATE|unix.IN_MODIFY|unix.IN_ATTRIB) != 0 {
				kind |= writeEvent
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
				s.offer(sourceEvent{Watch: watch, Name: name, Kind: kind, Dropped: 1})
			}
		}
	}
}
