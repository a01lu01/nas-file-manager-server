package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	smb "github.com/cloudsoda/go-smb2"
)

type historyRow struct {
	Sequence  int64  `json:"sequence"`
	Kind      string `json:"kind"`
	Directory bool   `json:"directory"`
	OldPath   string `json:"old_path"`
	NewPath   string `json:"new_path"`
}

type monitoringCounters struct {
	State          string `json:"state"`
	Coalesced      int64  `json:"coalesced_count"`
	QueueDropped   int64  `json:"queue_dropped_count"`
	KernelOverflow int64  `json:"kernel_overflow_count"`
	HistoryDropped int64  `json:"history_dropped_count"`
	Scanned        int64  `json:"scanned_entries"`
}

type qaObject struct {
	fileID uint64
	size   int64
	digest string
}

func (p *probe) historyRows() []historyRow {
	var result []historyRow
	before := int64(0)
	for range 50 {
		var page struct {
			Changes []historyRow `json:"changes"`
			More    bool         `json:"more"`
			Next    int64        `json:"next_before"`
		}
		count := len(p.checks)
		p.call("monitor_change_page", "GET", "file-monitoring/changes?root=nas-test&before="+strconv.FormatInt(before, 10), nil, nil, 200, &page)
		p.checks = p.checks[:count]
		result = append(result, page.Changes...)
		if !page.More {
			return result
		}
		if page.Next < 1 || page.Next == before {
			panic("history_cursor_stalled")
		}
		before = page.Next
	}
	panic("history_fixture_too_large")
}

func (p *probe) waitHistory(label, kind, oldName, newName string, directory bool) {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		count := 0
		for _, row := range p.historyRows() {
			if row.Kind == kind && row.OldPath == oldName && row.NewPath == newName && row.Directory == directory {
				count++
			}
		}
		p.phase = label
		if count == 1 {
			p.checks = append(p.checks, label)
			return
		}
		if count > 1 {
			panic("duplicate_change_history")
		}
		time.Sleep(time.Second)
	}
	panic("change_history_missing")
}

func probeFileID(file *smb.File) uint64 {
	info, err := file.Stat()
	if err != nil {
		panic("qa_object_stat_failed")
	}
	value, ok := info.(*smb.FileStat)
	if !ok || value.FileId == 0 {
		panic("qa_object_identity_unavailable")
	}
	return value.FileId
}

func (p *probe) removeQAObject(name string, expected qaObject) {
	if !strings.HasPrefix(name, "read-write/r4-") && !strings.HasPrefix(name, "read-write/r6-video-") && !strings.HasPrefix(name, "read-write/r6-target-") {
		panic("qa_cleanup_scope_invalid")
	}
	file, err := p.share.OpenControl(path.Join(prefix, name), true)
	if err != nil {
		panic("qa_cleanup_open_failed")
	}
	defer file.Close()
	if probeFileID(file) != expected.fileID {
		panic("qa_cleanup_identity_changed")
	}
	resolved, err := file.ResolvedName()
	if err != nil || !strings.HasSuffix(path.Clean("/"+strings.ReplaceAll(resolved, "\\", "/")), "/"+path.Join(prefix, name)) {
		panic("qa_cleanup_location_changed")
	}
	info, err := file.Stat()
	if err != nil {
		panic("qa_cleanup_stat_failed")
	}
	if expected.digest != "" {
		if !info.Mode().IsRegular() || info.Size() != expected.size {
			panic("qa_cleanup_size_changed")
		}
		digest := sha256.New()
		if _, err = file.Seek(0, io.SeekStart); err != nil {
			panic("qa_cleanup_seek_failed")
		}
		if _, err = io.CopyBuffer(digest, io.LimitReader(file, expected.size+1), make([]byte, 256<<10)); err != nil || hex.EncodeToString(digest.Sum(nil)) != expected.digest {
			panic("qa_cleanup_content_changed")
		}
	} else if !info.IsDir() {
		panic("qa_cleanup_type_changed")
	}
	if err = file.RemoveNoAttributeChange(); err != nil {
		panic("qa_cleanup_delete_failed")
	}
}

func (p *probe) checkMonitoringHistory(run string) map[string]any {
	var before, after monitoringCounters
	p.call("history_counters_before", "GET", "file-monitoring?root=nas-test", nil, nil, 200, &before)
	folder := "read-write/r4-history-" + run
	target := "read-write/r4-target-" + run
	owned := map[string]qaObject{}
	directories := map[string]qaObject{}
	defer func() {
		failure := recover()
		cleanupFailed := false
		remove := func(name string, object qaObject) {
			defer func() {
				if recover() != nil {
					cleanupFailed = true
				}
			}()
			p.removeQAObject(name, object)
		}
		for name, object := range owned {
			remove(name, object)
		}
		for name, object := range directories {
			remove(name, object)
		}
		if failure != nil {
			panic(failure)
		}
		if cleanupFailed {
			panic("qa_cleanup_requires_review")
		}
		p.checks = append(p.checks, "history_generated_objects_identity_checked_and_cleaned")
	}()
	for _, name := range []string{folder, target} {
		file, err := p.share.MkdirHandle(path.Join(prefix, name))
		if err != nil {
			panic("history_directory_create_failed")
		}
		directories[name] = qaObject{fileID: probeFileID(file)}
		file.Close()
	}
	p.waitHistory("history_directory_creation", "created", "", folder, true)
	name := folder + "/first.mp4"
	file, err := p.share.OpenFileNoFollow(path.Join(prefix, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		panic("history_burst_create_failed")
	}
	fileID := probeFileID(file)
	defer file.Close()
	block := make([]byte, 32<<10)
	for index := range block {
		block[index] = byte(index % 251)
	}
	digest := sha256.New()
	written := int64(0)
	owned[name] = qaObject{fileID: fileID, digest: hex.EncodeToString(digest.Sum(nil))}
	for range 2048 {
		count, writeErr := file.Write(block)
		written += int64(count)
		digest.Write(block[:count])
		owned[name] = qaObject{fileID: fileID, size: written, digest: hex.EncodeToString(digest.Sum(nil))}
		if writeErr != nil || count != len(block) {
			file.Close()
			panic("history_burst_write_failed")
		}
	}
	if err = file.Sync(); err != nil {
		file.Close()
		panic("history_burst_sync_failed")
	}
	if err = file.Close(); err != nil {
		panic("history_burst_close_failed")
	}
	owned[name] = qaObject{fileID: fileID, size: 64 << 20, digest: hex.EncodeToString(digest.Sum(nil))}
	stamp := time.Now().Add(-time.Hour)
	if err = p.share.Chtimes(path.Join(prefix, name), stamp, stamp); err != nil {
		panic("history_post_close_metadata_failed")
	}
	p.waitObservation("history_post_close_metadata_settles", name, "awaiting_verification")
	second := folder + "/second.mp4"
	final := folder + "/final.mp4"
	p.renameObserved(name, second)
	p.renameObserved(second, final)
	owned[final] = owned[name]
	delete(owned, name)
	p.waitHistory("history_first_rapid_rename", "renamed", name, second, false)
	p.waitHistory("history_second_rapid_rename", "renamed", second, final, false)
	renamedFolder := folder + "-renamed"
	p.renameObserved(folder, renamedFolder)
	directories[renamedFolder] = directories[folder]
	delete(directories, folder)
	current := renamedFolder + "/final.mp4"
	owned[current] = owned[final]
	delete(owned, final)
	p.waitHistory("history_folder_rename", "renamed", folder, renamedFolder, true)
	p.waitHistory("history_old_parent_resolves_after_rename", "renamed", name, second, false)
	moved := target + "/moved.mp4"
	p.renameObserved(current, moved)
	owned[moved] = owned[current]
	delete(owned, current)
	p.waitHistory("history_cross_directory_move", "moved", current, moved, false)
	p.waitObservation("history_final_candidate_settles", moved, "awaiting_verification")
	p.call("history_counters_after", "GET", "file-monitoring?root=nas-test", nil, nil, 200, &after)
	if after.QueueDropped != before.QueueDropped || after.KernelOverflow != before.KernelOverflow || after.HistoryDropped != before.HistoryDropped {
		panic("history_burst_lost_events")
	}
	if after.Scanned-before.Scanned > 100 {
		panic("history_burst_caused_excessive_reconciliation")
	}
	p.checks = append(p.checks, "history_burst_no_new_queue_kernel_or_history_drops")
	return map[string]any{"bytes": 64 << 20, "coalesced_delta": after.Coalesced - before.Coalesced, "queue_drop_delta": after.QueueDropped - before.QueueDropped, "kernel_overflow_delta": after.KernelOverflow - before.KernelOverflow, "history_drop_delta": after.HistoryDropped - before.HistoryDropped, "reconciliation_entries_delta": after.Scanned - before.Scanned}
}
