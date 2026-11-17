package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"time"
)

type videoProbeRecord struct {
	ID          string `json:"id"`
	AssetID     string `json:"asset_id"`
	CreatedPath string `json:"created_path"`
}

type videoProbeView struct {
	ID                string `json:"id"`
	AssetID           string `json:"asset_id"`
	Path              string `json:"path"`
	State             string `json:"state"`
	Reason            string `json:"reason"`
	Revision          int64  `json:"mapping_revision"`
	Published         bool   `json:"published"`
	MediaVerification string `json:"media_verification"`
	CanVerify         bool   `json:"can_verify"`
}

func (p *probe) videoObservation(name string) observation {
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		for _, item := range p.observations() {
			if item.Path == name && item.InspectionReady {
				return item
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	panic("video_candidate_not_ready")
}

func (p *probe) inspectVideo(item observation) {
	p.call("video_header_inspection", "POST", "file-monitoring/candidates/"+item.ID+"/inspect", map[string]any{"root_id": "nas-test", "version": item.Version}, nil, 200, nil)
}

func (p *probe) registerVideo(item observation, expected int) videoProbeRecord {
	var result struct {
		ID      string `json:"video_id"`
		AssetID string `json:"asset_id"`
	}
	p.call("video_register", "POST", "videos", map[string]any{"root_id": "nas-test", "candidate_id": item.ID, "version": item.Version}, nil, expected, &result)
	if len(result.ID) != 32 || len(result.AssetID) != 32 {
		panic("video_registration_missing_identity")
	}
	record := videoProbeRecord{ID: result.ID, AssetID: result.AssetID, CreatedPath: item.Path}
	if expected == 201 {
		p.videoRecords = append(p.videoRecords, record)
	}
	return record
}

func (p *probe) getVideo(id string) (videoProbeView, bool) {
	var result videoProbeView
	before := len(p.checks)
	// Location confirmations can race one monitor transaction. Only that
	// compare-and-swap response is retried by this read-only wait helper.
	var raced bool
	func() {
		defer func() {
			if failure := recover(); failure != nil {
				if value, ok := failure.(map[string]any); ok && value["status"] == 409 && value["code"] == "video_mapping_changed" {
					raced = true
					return
				}
				panic(failure)
			}
		}()
		p.call("video_resolve", "GET", "videos/"+id+"?root=nas-test", nil, nil, 200, &result)
	}()
	p.checks = p.checks[:before]
	if raced {
		return result, false
	}
	if result.ID != id || result.Published || result.MediaVerification != "header_only" {
		panic("video_unexpected_publication_or_identity")
	}
	return result, true
}

func (p *probe) waitVideo(label, id, name, state string) videoProbeView {
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		value, ok := p.getVideo(id)
		if ok && value.Path == name && value.State == state {
			p.checks = append(p.checks, label)
			return value
		}
		time.Sleep(200 * time.Millisecond)
	}
	panic("video_location_did_not_settle")
}

func (p *probe) renameVideoObject(oldName, newName string, expected qaObject) {
	file, err := p.share.OpenMetadata(path.Join(prefix, oldName), true)
	if err != nil {
		panic("video_rename_open_failed")
	}
	defer file.Close()
	if probeFileID(file) != expected.fileID {
		panic("video_rename_identity_changed")
	}
	if err = file.RenameNoReplace(path.Join(prefix, newName)); err != nil {
		panic("video_rename_failed")
	}
}

func (p *probe) renameVideoWebDAV(oldName, newName string, expected qaObject) {
	file, err := p.share.OpenMetadata(path.Join(prefix, oldName), false)
	if err != nil {
		panic("video_dav_source_open_failed")
	}
	identity := probeFileID(file)
	file.Close()
	if identity != expected.fileID {
		panic("video_dav_source_identity_changed")
	}
	source := url.URL{Scheme: "https", Host: "osdzhuoyue.synology.me:5300", Path: "/docker/" + path.Join(prefix, oldName)}
	target := source
	target.Path = "/docker/" + path.Join(prefix, newName)
	request, err := http.NewRequest("MOVE", source.String(), nil)
	if err != nil {
		panic("video_dav_request_invalid")
	}
	request.SetBasicAuth(p.input.Username, p.input.Password)
	request.Header.Set("Destination", target.String())
	request.Header.Set("Overwrite", "F")
	response, err := p.webdav.Do(request)
	if err != nil {
		panic("video_dav_move_failed")
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	response.Body.Close()
	if response.StatusCode != 201 && response.StatusCode != 204 {
		panic("video_dav_move_rejected")
	}
	file, err = p.share.OpenMetadata(path.Join(prefix, newName), false)
	if err != nil {
		panic("video_dav_target_open_failed")
	}
	defer file.Close()
	if probeFileID(file) != expected.fileID {
		panic("video_dav_move_object_changed")
	}
}

func (p *probe) checkVideoMappings(run string) map[string]any {
	folder := "read-write/r6-video-" + run
	target := "read-write/r6-target-" + run
	owned := map[string]qaObject{}
	directories := map[string]qaObject{}
	defer func() {
		failure := recover()
		cleanupFailed := false
		remove := func(name string, item qaObject) {
			defer func() {
				if recover() != nil {
					cleanupFailed = true
				}
			}()
			p.removeQAObject(name, item)
		}
		for name, item := range owned {
			remove(name, item)
		}
		for name, item := range directories {
			remove(name, item)
		}
		p.videoFilesCleaned = !cleanupFailed
		if failure != nil {
			panic(failure)
		}
		if cleanupFailed {
			panic("video_qa_cleanup_requires_review")
		}
		p.checks = append(p.checks, "video_generated_files_identity_and_content_checked_then_cleaned")
	}()
	for _, name := range []string{folder, target} {
		file, err := p.share.MkdirHandle(path.Join(prefix, name))
		if err != nil {
			panic("video_fixture_directory_create_failed")
		}
		directories[name] = qaObject{fileID: probeFileID(file)}
		file.Close()
	}
	p.waitHistory("video_directory_watched", "created", "", folder, true)
	data := make([]byte, 20)
	binary.BigEndian.PutUint32(data[:4], 20)
	copy(data[4:], "ftypqt  \x00\x00\x00\x00qt  ")
	create := func(name string, data []byte) {
		file, err := p.share.OpenFileNoFollow(path.Join(prefix, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			panic("video_fixture_create_failed")
		}
		fileID := probeFileID(file)
		written, writeErr := file.Write(data)
		digest := sha256.Sum256(data[:written])
		owned[name] = qaObject{fileID: fileID, size: int64(written), digest: hex.EncodeToString(digest[:])}
		if writeErr != nil || written != len(data) {
			file.Close()
			panic("video_fixture_write_failed")
		}
		if err = file.Sync(); err != nil {
			file.Close()
			panic("video_fixture_sync_failed")
		}
		if err = file.Close(); err != nil {
			panic("video_fixture_close_failed")
		}
	}
	name := folder + "/original.mov"
	create(name, data)
	item := p.videoObservation(name)
	p.call("video_requires_inspection", "POST", "videos", map[string]any{"root_id": "nas-test", "candidate_id": item.ID, "version": item.Version}, nil, 409, nil)
	p.inspectVideo(item)
	video := p.registerVideo(item, 201)
	if again := p.registerVideo(item, 200); again.ID != video.ID || again.AssetID != video.AssetID {
		panic("video_duplicate_registration_changed_id")
	}
	p.waitVideo("video_initial_source", video.ID, name, "tracked")
	second := folder + "/second.mov"
	final := folder + "/third.mov"
	p.renameVideoObject(name, second, owned[name])
	owned[second] = owned[name]
	delete(owned, name)
	p.renameVideoObject(second, final, owned[second])
	owned[final] = owned[second]
	delete(owned, second)
	p.waitVideo("video_two_rapid_renames_keep_identity", video.ID, final, "tracked")
	renamed := folder + "-renamed"
	p.renameVideoObject(folder, renamed, directories[folder])
	directories[renamed] = directories[folder]
	delete(directories, folder)
	current := renamed + "/third.mov"
	owned[current] = owned[final]
	delete(owned, final)
	p.waitVideo("video_parent_rename_keeps_identity", video.ID, current, "tracked")
	moved := target + "/moved.mov"
	p.renameVideoObject(current, moved, owned[current])
	owned[moved] = owned[current]
	delete(owned, current)
	p.waitVideo("video_cross_directory_move_keeps_identity", video.ID, moved, "tracked")
	davName := target + "/webdav-renamed.mov"
	p.renameVideoWebDAV(moved, davName, owned[moved])
	owned[davName] = owned[moved]
	delete(owned, moved)
	moved = davName
	p.waitVideo("video_webdav_move_keeps_identity", video.ID, moved, "tracked")
	copyName := target + "/copy.mov"
	create(copyName, data)
	copyItem := p.videoObservation(copyName)
	p.inspectVideo(copyItem)
	copyVideo := p.registerVideo(copyItem, 201)
	if copyVideo.ID == video.ID {
		panic("video_copy_inherited_original_id")
	}
	copyView := p.waitVideo("video_copy_has_independent_id", copyVideo.ID, copyName, "tracked")
	p.call("video_stale_revision_rejected", "POST", "videos/"+video.ID+"/verify", map[string]any{"root_id": "nas-test", "mapping_revision": 1}, nil, 409, nil)
	p.call("video_other_root_rejected", "GET", "videos/"+video.ID+"?root=ungranted", nil, nil, 403, nil)
	file, err := p.share.OpenFileNoFollow(path.Join(prefix, moved), os.O_RDWR, 0)
	if err != nil {
		panic("video_edit_open_failed")
	}
	if probeFileID(file) != owned[moved].fileID {
		file.Close()
		panic("video_edit_identity_changed")
	}
	before, err := io.ReadAll(io.LimitReader(file, int64(len(data))+1))
	if err != nil || string(before) != string(data) {
		file.Close()
		panic("video_edit_content_changed")
	}
	if _, err = file.Seek(0, io.SeekEnd); err != nil {
		file.Close()
		panic("video_edit_seek_failed")
	}
	addition := []byte("NFM controlled version change")
	written, writeErr := file.Write(addition)
	changed := append(append([]byte{}, data...), addition[:written]...)
	digest := sha256.Sum256(changed)
	owned[moved] = qaObject{fileID: owned[moved].fileID, size: int64(len(changed)), digest: hex.EncodeToString(digest[:])}
	if writeErr != nil || written != len(addition) {
		file.Close()
		panic("video_edit_write_failed")
	}
	if err = file.Sync(); err != nil {
		file.Close()
		panic("video_edit_sync_failed")
	}
	file.Close()
	changedView := p.waitVideo("video_changed_source_requires_verification", video.ID, moved, "needs_verification")
	if changedView.CanVerify {
		panic("video_changed_content_was_position_verifiable")
	}
	changedItem := p.videoObservation(moved)
	p.inspectVideo(changedItem)
	p.call("video_other_source_cannot_relocate_id", "POST", "videos/"+copyVideo.ID+"/relocate", map[string]any{"root_id": "nas-test", "candidate_id": changedItem.ID, "version": changedItem.Version, "mapping_revision": copyView.Revision}, nil, 409, nil)
	var page struct {
		Videos []videoProbeView `json:"videos"`
	}
	p.call("video_authorized_catalog", "GET", "videos?root=nas-test", nil, nil, 200, &page)
	matched := 0
	for _, value := range page.Videos {
		if value.ID == video.ID || value.ID == copyVideo.ID {
			matched++
			if value.Published {
				panic("video_header_only_asset_published")
			}
		}
	}
	if matched != 2 {
		panic("video_catalog_missing_registered_sources")
	}
	return map[string]any{"root_id": "nas-test", "registered_sources": len(p.videoRecords), "directory_scope": []string{folder, renamed, target}, "initial_asset_id": video.AssetID, "copy_asset_id": copyVideo.AssetID, "media_verification": "header_only", "published": false, "sample_bytes": len(data), "native_protocol": "signed_smb_and_https_webdav"}
}
