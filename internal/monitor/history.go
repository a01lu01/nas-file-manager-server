package monitor

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const movePairLifetime = 10 * time.Second

type pendingMove struct {
	name         string
	parent       string
	directory    bool
	epoch        uint64
	event        sourceEvent
	upload       uploadClosure
	deferRemoval bool
}

func (c *Controller) Directory(root, revision, identity string) (string, bool) {
	m, ok := c.roots[root]
	if !ok || m.state.Revision != revision {
		return "", false
	}
	m.snapshotMu.RLock()
	name, ok := m.directorySnapshot[identity]
	m.snapshotMu.RUnlock()
	if !ok {
		return "", false
	}
	info, err := m.stat(name)
	return name, err == nil && info.Directory && info.Identity == identity
}

func (c *Controller) HistoryPolicy(root string) (int, int, bool) {
	m, ok := c.roots[root]
	if !ok {
		return 0, 0, false
	}
	return m.policy.MaxChanges, m.policy.ChangeRetentionDays, true
}

func (m *rootMonitor) recordChange(change store.MonitorChange, event sourceEvent) {
	if len(m.history) >= m.policy.MaxPending {
		m.state.HistoryDroppedCount++
		m.historyGapPending = true
		m.dirty = true
		return
	}
	if event.When.IsZero() {
		event.When = time.Now()
	}
	sequence := event.Sequence
	m.historySequence++
	if sequence == 0 {
		sequence = m.historySequence
	}
	value := fmt.Sprintf("%s\x00%d\x00%d\x00%s\x00%s\x00%s", m.state.RunID, event.Epoch, sequence, change.Kind, change.OldPath, change.NewPath)
	digest := sha256.Sum256([]byte(value))
	change.ID = hex.EncodeToString(digest[:])
	change.RootID = m.state.RootID
	change.Revision = m.state.Revision
	change.RunID = m.state.RunID
	change.RunSequence = m.historySequence
	change.ObservedMS = event.When.UnixMilli()
	m.history = append(m.history, change)
	m.dirty = true
}

func (m *rootMonitor) recordHistoryGap(reason string, event sourceEvent) {
	for index := len(m.history) - 1; index >= 0; index-- {
		item := m.history[index]
		if item.Kind == "gap" && item.Reason == reason {
			return
		}
	}
	m.recordChange(store.MonitorChange{Kind: "gap", Reason: reason}, event)
}

func (m *rootMonitor) observeHistory(event sourceEvent, parent watchedDirectory, name string) uploadPromotion {
	if event.Epoch < m.historyEpoch {
		return uploadPromotion{}
	}
	if event.Kind&(createEvent|moveEvent|removeEvent) == 0 {
		return uploadPromotion{}
	}
	if event.Sequence > 0 {
		if event.Sequence <= m.historySeenSequence {
			return uploadPromotion{}
		}
		m.historySeenSequence = event.Sequence
	}
	if event.When.IsZero() {
		event.When = time.Now()
	}
	isDirectory := event.Kind&directoryEvent != 0
	if event.Kind&moveFromEvent != 0 {
		if event.Cookie == 0 {
			m.recordChange(store.MonitorChange{Kind: "path_changed", Directory: isDirectory, OldPath: name, OldParentIdentity: parent.identity, Reason: "unpaired_move"}, event)
			return uploadPromotion{}
		}
		if len(m.moves) >= m.policy.MaxPending {
			m.state.HistoryDroppedCount += int64(len(m.moves))
			m.clearMoves()
			m.recordHistoryGap("history_limit", event)
		}
		m.moves[event.Cookie] = pendingMove{name: name, parent: parent.identity, directory: isDirectory,
			epoch: event.Epoch, event: event, upload: m.uploadClosures[name]}
		return uploadPromotion{}
	}
	if event.Kind&moveEvent != 0 {
		previous, paired := m.moves[event.Cookie]
		m.finishMove(event.Cookie, previous)
		paired = paired && event.Cookie != 0 && previous.epoch == event.Epoch && previous.directory == isDirectory && event.When.Sub(previous.event.When) >= 0 && event.When.Sub(previous.event.When) <= movePairLifetime
		if !paired {
			m.recordChange(store.MonitorChange{Kind: "path_changed", Directory: isDirectory, NewPath: name, NewParentIdentity: parent.identity, Reason: "unpaired_move"}, event)
			return uploadPromotion{}
		}
		kind := "renamed"
		if path.Dir(previous.name) != path.Dir(name) {
			kind = "moved"
		}
		reason := ""
		if temporaryName(previous.name) {
			reason = "temporary_name_promoted"
		}
		change := store.MonitorChange{Kind: kind, Directory: isDirectory, OldPath: previous.name, NewPath: name, OldParentIdentity: previous.parent, NewParentIdentity: parent.identity, Reason: reason}
		if !isDirectory {
			if info, err := m.stat(name); err == nil && !info.Directory {
				change.DestinationIdentity, change.DestinationVersion = info.Identity, info.Version
			}
		}
		m.recordChange(change, event)
		return m.matchUploadPromotion(previous, parent, name, change.DestinationIdentity, change.DestinationVersion)
	}
	if event.Kind&createEvent != 0 {
		if !isDirectory && temporaryName(name) {
			return uploadPromotion{}
		}
		m.recordChange(store.MonitorChange{Kind: "created", Directory: isDirectory, NewPath: name, NewParentIdentity: parent.identity}, event)
	} else if event.Kind&removeEvent != 0 {
		m.recordChange(store.MonitorChange{Kind: "removed", Directory: isDirectory, OldPath: name, OldParentIdentity: parent.identity}, event)
	}
	return uploadPromotion{}
}

func (m *rootMonitor) finishMove(cookie uint32, move pendingMove) {
	if move.deferRemoval {
		m.queueRemoval(move.name, false)
	}
	delete(m.moves, cookie)
}

func (m *rootMonitor) clearMoves() {
	for cookie, move := range m.moves {
		m.finishMove(cookie, move)
	}
}

func (m *rootMonitor) expireMoves(now time.Time) {
	for cookie, move := range m.moves {
		if now.Sub(move.event.When) > movePairLifetime {
			m.recordChange(store.MonitorChange{Kind: "path_changed", Directory: move.directory, OldPath: move.name, OldParentIdentity: move.parent, Reason: "unpaired_move"}, move.event)
			m.finishMove(cookie, move)
		}
	}
}
