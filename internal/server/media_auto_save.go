package server

import (
	"encoding/json"
	"path"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

// The administrator's directory rule can use an existing writable local
// mapping. An automatic assessment has no user's SMB session to borrow.
func (s *Server) automaticPlacementRoot(id string) *files.Root {
	definition, ok := s.definition(id)
	if !ok || definition.ReadOnly {
		return nil
	}
	if definition.Backend == "nas_smb" {
		return s.delegates[id]
	}
	return s.roots[id]
}

// The persisted auto_save_source bit identifies an automatic placement job,
// including directory mode. Never promote a legacy manual destination.
func automaticTarget(opt config.MediaOptions, source string) (string, string, bool) {
	name, _ := suggestedOutput(opt, source)
	switch opt.ResolvedSaveMode() {
	case "source":
		return path.Dir(source), name, true
	case "directory":
		if opt.ValidSaveTarget() {
			return *opt.SaveDirectory, name, true
		}
	}
	return "", "", false
}

func (s *Server) automaticPlacement(check store.MediaCheck, report store.MediaReport, opt config.MediaOptions, observedPath string) *store.Job {
	if check.Kind != store.MediaKindEncode || check.State == "reported" || report.FailedInput != "" {
		return nil
	}
	source := check.Inputs.Source
	if check.AutomaticReview() {
		if observedPath == "" {
			return nil
		}
		source.Path = observedPath
	} else {
		opt = s.mediaFilters.Options().Resolve(check.RootID, source.Path)
	}
	parent, name, enabled := automaticTarget(opt, source.Path)
	if !enabled || belowMinimum(opt, source.SizeBytes, report.Candidate.SizeBytes) {
		return nil
	}
	target := path.Join(parent, name)
	if _, err := files.Path(name, false); err != nil || path.Base(name) != name ||
		target == source.Path || !sharePathAllowed(target) || !s.mediaPathsAllowed(check.RootID, source.Path, target) {
		return nil
	}
	revision, version := source.ReadRevision, source.ReadVersion
	if check.AutomaticReview() {
		root := s.automaticPlacementRoot(check.RootID)
		if root == nil {
			return nil
		}
		info, err := root.Stat(source.Path)
		if err != nil || info.Directory || info.Identity != source.Identity || info.Version != source.Version {
			return nil
		}
		revision, version = root.Revision, info.Version
	} else {
		owner, ok := s.mediaOwner(check)
		if !ok || !s.mediaFileWriteAllowed(owner, check.RootID) {
			return nil
		}
	}
	request := jobRequest{RootID: check.RootID, Source: source.Path, SourceVersion: version,
		TargetParent: parent, TargetName: name, MediaID: check.ID, MediaVersion: report.Candidate.Version,
		AutoSaveSource: true, MediaWatchRevision: source.RootRevision}
	body, err := json.Marshal(request)
	if err != nil {
		return nil
	}
	return &store.Job{Request: body, RootRevision: revision}
}

func (x *execution) usesAutomaticPlacementRoot() bool {
	return x.job.Kind == "media_place" && x.job.Owner == store.AutomaticPlacementOwner && x.request.AutoSaveSource
}
