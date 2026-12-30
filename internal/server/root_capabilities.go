package server

import (
	"slices"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
)

func (s *Server) validSessionUID(uid uint32) bool {
	if s.config.NAS != nil && s.config.NAS.Platform == "ugos" {
		return uid >= 1000 && uid < 60000
	}
	return uid >= 1024
}
func (s *Server) protocolDelegationAllowed(auth requestAuth, root config.Root) bool {
	return auth.token != "" && s.validSessionUID(auth.uid) && !root.ReadOnly &&
		s.delegates[root.ID] != nil && permitted(auth.principal, root.ID, "upload")
}

func (s *Server) protocolMapped(auth requestAuth, rootID, protocol string) bool {
	return auth.clientID == "" || s.config.ClientDiscovery.SupportsUpload(rootID, protocol)
}

func (s *Server) rootCapabilities(auth requestAuth, root config.Root) []string {
	result := []string{}
	if auth.principal.Kind == "worker" {
		return result
	}
	id := root.ID
	canList := permitted(auth.principal, id, "list")
	if canList {
		result = append(result, "files.list")
	}
	if permitted(auth.principal, id, "read") {
		result = append(result, "files.stat", "files.range")
		if _, enabled := s.monitor.Status(id); enabled && !s.isApplicationMount(id) {
			result = append(result, "files.monitoring", "files.header_inspection")
			if canList {
				result = append(result, "files.monitoring_changes", "videos.catalog")
				if s.videoManagementActive(auth, id) {
					result = append(result, "videos.replacements")
					if s.mediaRootConfigured(id) {
						result = append(result, "media.verification.manage")
					}
				}
			}
		}
		if s.store.UploadEventsEnabled(id) {
			result = append(result, "events.uploads")
		}
	}
	if auth.usesApplicationKey() && root.Backend == "delegated_local" && canList {
		result = append(result, "files.search")
		if permitted(auth.principal, id, "read") {
			result = append(result, "files.archive")
			if s.videoSharingEnabled(id) && permitted(auth.principal, id, config.TrainingRead) {
				result = append(result, "training.read")
				if permitted(auth.principal, id, config.TrainingProgress) {
					result = append(result, "training.progress")
				}
			}
		}
	}
	if s.videoSharingActive(auth, id) {
		result = append(result, "shares.create", "shares.read_access", "shares.reuse_existing", "shares.file")
	}
	if root.ReadOnly {
		slices.Sort(result)
		return result
	}
	if permitted(auth.principal, id, "upload") {
		result = append(result, "uploads.http")
	}
	if s.settingsAllowed(auth) && s.mediaOperation(id, "", "heif") && s.mediaFileWriteAllowed(auth.principal, id) {
		result = append(result, "media.heif_export")
	}
	if s.protocolDelegationAllowed(auth, root) {
		if auth.clientID != "" && len(s.deferredKey) > 0 && root.Backend == "nas_smb" {
			for _, protocol := range []string{"smb", "webdav"} {
				if s.protocolMapped(auth, id, protocol) {
					result = append(result, "uploads."+protocol+"_deferred_finalize")
					if protocol == "webdav" {
						result = append(result, "uploads.webdav_deferred_cleanup")
					}
				}
			}
		}
		if permitted(auth.principal, id, "upload_finalize") {
			for _, protocol := range []string{"smb", "webdav"} {
				if s.protocolMapped(auth, id, protocol) {
					result = append(result, "uploads."+protocol+"_finalize")
				}
			}
		}
		if permitted(auth.principal, id, "upload_cleanup") {
			result = append(result, "uploads.protocol_cleanup")
		}
	}
	if permitted(auth.principal, id, "jobs") {
		if permitted(auth.principal, id, "delete") {
			result = append(result, "jobs.delete")
		}
		if permitted(auth.principal, id, "copy") {
			result = append(result, "jobs.copy")
		}
		if (root.Backend == "nas_smb" || s.isApplicationMount(id)) && permitted(auth.principal, id, "move") {
			result = append(result, "jobs.move")
		}
	}
	slices.Sort(result)
	return result
}
