package monitor

import (
	"errors"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
)

type uploadClosure struct {
	parent, identity, version string
	generation                uint64
	when                      time.Time
}

type uploadPromotion struct {
	identity, version string
	generation        uint64
}

func (p uploadPromotion) matches(generation uint64, info files.Info) bool {
	return p.generation == generation && p.identity == info.Identity && p.version == info.Version
}

// Record write closure separately from the temporary-file probes. A client
// can finish, check the size and rename before the first probe runs.
func (m *rootMonitor) observeUploadClosure(event sourceEvent, parent watchedDirectory, name string) {
	if m.uploadClosures == nil || event.Kind&directoryEvent != 0 {
		return
	}
	final, ok := strings.CutSuffix(name, ".uploading")
	if !ok {
		return
	}
	if config.RecordingExtension(final) != ".mp4" || !m.uploadOutputs[path.Dir(final)] && !m.policy.VideoRegistrationFor(m.state.RootID).Managed(final) {
		rule := m.policy.AutomaticMediaFor(m.state.RootID)
		if rule == nil || !rule.IncludesPath(final) {
			return
		}
	}
	if event.Kind&(createEvent|writeEvent|removeEvent|moveEvent|closeEvent) != 0 {
		delete(m.uploadClosures, name)
	}
	if event.Kind&closeEvent == 0 || event.Epoch < m.historyEpoch || m.state.ReconciliationPending {
		return
	}
	when := event.When
	if when.IsZero() {
		when = time.Now()
	}
	if when.Before(m.uploadSince) {
		return
	}
	info, err := m.stat(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) || info.Directory {
		return
	}
	if len(m.uploadClosures) >= m.policy.MaxPending {
		clear(m.uploadClosures)
	}
	m.uploadClosures[name] = uploadClosure{
		parent: parent.identity, identity: info.Identity, version: info.Version,
		generation: m.uploadGeneration, when: when,
	}
}

func (m *rootMonitor) matchUploadPromotion(from pendingMove, parent watchedDirectory, name, identity, version string) uploadPromotion {
	closed := from.upload
	if closed.when.IsZero() || m.state.ReconciliationPending || closed.generation != m.uploadGeneration ||
		from.directory || parent.identity != from.parent || parent.identity != closed.parent ||
		from.name != name+".uploading" || identity == "" || version == "" {
		return uploadPromotion{}
	}
	age := from.event.When.Sub(closed.when)
	if age < 0 {
		return uploadPromotion{}
	}
	// If the temporary name was already gone at stat time, only the short,
	// ordered close and paired rename can establish continuity.
	if closed.identity == "" {
		if age > movePairLifetime {
			return uploadPromotion{}
		}
	} else if closed.identity != identity || closed.version != version {
		return uploadPromotion{}
	}
	return uploadPromotion{identity: identity, version: version, generation: m.uploadGeneration}
}
