package main

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path"
	"strings"
	"time"
)

type observation struct {
	ID              string `json:"id"`
	Path            string `json:"path"`
	State           string `json:"state"`
	Uploader        string `json:"uploader"`
	Observed        int64  `json:"observed_ms"`
	Version         string `json:"version"`
	InspectionReady bool   `json:"inspection_ready"`
}

func (p *probe) observations() []observation {
	all := []observation{}
	cursor := ""
	for range 50 {
		var page struct {
			Candidates []observation `json:"candidates"`
			More       bool          `json:"more"`
			Next       string        `json:"next_before"`
		}
		count := len(p.checks)
		p.call("monitor_candidates", "GET", "file-monitoring/candidates?root=nas-test&before="+cursor, nil, nil, 200, &page)
		p.checks = p.checks[:count]
		all = append(all, page.Candidates...)
		if !page.More {
			return all
		}
		if page.Next == "" || page.Next == cursor {
			panic("monitor_cursor_stalled")
		}
		cursor = page.Next
	}
	panic("monitor_probe_fixture_too_large")
}

func (p *probe) waitObservation(label, name, state string) observation {
	p.phase = label
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var matches []observation
		for _, item := range p.observations() {
			if item.Path == name {
				matches = append(matches, item)
			}
		}
		p.phase = label
		if len(matches) > 1 {
			panic("duplicate_current_path_candidates")
		}
		if len(matches) == 1 && matches[0].State == state {
			p.checks = append(p.checks, label)
			return matches[0]
		}
		time.Sleep(time.Second)
	}
	panic("monitor_observation_timed_out")
}

func (p *probe) renameObserved(oldName, newName string) {
	file, err := p.share.OpenMetadata(path.Join(prefix, oldName), true)
	if err != nil {
		panic("monitor_rename_open_failed")
	}
	err = file.RenameNoReplace(path.Join(prefix, newName))
	closed := file.Close()
	if err != nil || closed != nil {
		panic("monitor_rename_failed")
	}
}

func (p *probe) checkMonitoring(run string) {
	p.phase = "monitor_coverage"
	var coverage struct {
		State   string `json:"state"`
		Scanned int64  `json:"scanned_entries"`
		Gap     bool   `json:"reconciliation_pending"`
	}
	p.call("monitor_coverage", "GET", "file-monitoring?root=nas-test", nil, nil, 200, &coverage)
	if coverage.State != "watching" || coverage.Gap {
		panic("monitor_coverage_incomplete")
	}
	for _, name := range p.finals {
		item := p.waitObservation("monitor_confirmed_protocol_publication", name, "confirmed_upload")
		if item.Uploader != "current_account" {
			panic("monitor_confirmed_owner_mismatch")
		}
	}
	folder := "read-write/monitor-" + run
	if err := p.share.Mkdir(path.Join(prefix, folder), 0700); err != nil {
		panic("monitor_create_directory_failed")
	}
	owned := map[string][32]byte{}
	defer func() {
		for name, expected := range owned {
			data, err := p.share.ReadFile(path.Join(prefix, name))
			if err != nil || sha256.Sum256(data) != expected {
				panic("monitor_cleanup_object_changed")
			}
			if err = p.share.Remove(path.Join(prefix, name)); err != nil {
				panic("monitor_cleanup_file_failed")
			}
		}
		if err := p.share.Remove(path.Join(prefix, folder)); err != nil {
			panic("monitor_cleanup_directory_failed")
		}
		p.checks = append(p.checks, "monitor_generated_data_cleaned")
	}()
	data := []byte("NFM external monitoring fixture.\n")
	name := folder + "/immediate.mp4"
	p.write("smb", name, data)
	owned[name] = sha256.Sum256(data)
	item := p.waitObservation("monitor_new_directory_window", name, "awaiting_verification")
	if item.Uploader != "unknown" {
		panic("external_upload_owner_was_guessed")
	}

	pausedName := folder + "/paused.mp4"
	file, err := p.share.OpenFileNoFollow(path.Join(prefix, pausedName), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		panic("monitor_paused_create_failed")
	}
	defer file.Close()
	if _, err = file.Write(data); err != nil {
		panic("monitor_paused_write_failed")
	}
	if err = file.Sync(); err != nil {
		panic("monitor_paused_sync_failed")
	}
	owned[pausedName] = sha256.Sum256(data)
	p.waitObservation("monitor_open_writer_seen", pausedName, "writing")
	time.Sleep(6 * time.Second)
	p.waitObservation("monitor_long_pause_not_promoted", pausedName, "writing")
	if err = file.Close(); err != nil {
		panic("monitor_paused_close_failed")
	}
	p.waitObservation("monitor_close_requires_verification", pausedName, "awaiting_verification")

	temporary := folder + "/temporary.mp4.uploading"
	p.write("smb", temporary, data)
	owned[temporary] = sha256.Sum256(data)
	p.waitObservation("monitor_temporary_name", temporary, "writing")
	final := folder + "/temporary.mp4"
	p.renameObserved(temporary, final)
	delete(owned, temporary)
	owned[final] = sha256.Sum256(data)
	p.waitObservation("monitor_temporary_rename", final, "awaiting_verification")
	webdavName := folder + "/webdav.mp4"
	p.write("webdav", webdavName, data)
	owned[webdavName] = sha256.Sum256(data)
	p.waitObservation("monitor_external_webdav_write", webdavName, "awaiting_verification")

	before := p.waitObservation("monitor_before_read", name, "awaiting_verification")
	if read, err := p.share.ReadFile(path.Join(prefix, name)); err != nil || !bytes.Equal(read, data) {
		panic("monitor_readback_mismatch")
	}
	time.Sleep(2200 * time.Millisecond)
	after := p.waitObservation("monitor_read_does_not_emit_write", name, "awaiting_verification")
	if before.Observed != after.Observed {
		panic("read_reemitted_observation")
	}

	newFolder := folder + "-renamed"
	p.renameObserved(folder, newFolder)
	renamedFiles := map[string][32]byte{}
	for oldName, digest := range owned {
		renamedFiles[newFolder+strings.TrimPrefix(oldName, folder)] = digest
	}
	owned = renamedFiles
	folder = newFolder
	renamed := p.waitObservation("monitor_directory_rename", folder+"/immediate.mp4", "awaiting_verification")
	if renamed.ID != item.ID {
		panic("directory_rename_changed_object_id")
	}
	for _, value := range p.observations() {
		if strings.Contains(value.Path, ".nfm-upload-") || strings.Contains(value.Path, ".nfm-internal") || strings.HasPrefix(value.Path, "denied/") {
			panic("monitor_private_path_disclosure")
		}
	}
	p.checks = append(p.checks, "monitor_private_and_denied_paths_filtered")
}
