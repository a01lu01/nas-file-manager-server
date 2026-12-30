package server

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func (s *Server) settingsUser(name string) bool {
	policy := s.baseConfig.Administration
	return policy != nil && slices.ContainsFunc(policy.Users, func(user string) bool { return strings.EqualFold(user, name) })
}

func (s *Server) settingsAllowed(auth requestAuth) bool {
	return auth.principal.Kind == "administrator" || auth.token != "" && auth.clientID == "" && s.settingsUser(auth.name)
}

func (s *Server) settingsAccess(w http.ResponseWriter, r *http.Request) bool {
	_, ok := s.settingsAuth(w, r)
	return ok
}

func (s *Server) settingsAuth(w http.ResponseWriter, r *http.Request) (requestAuth, bool) {
	auth, ok := s.authenticate(w, r)
	if ok && !s.settingsAllowed(auth) {
		fail(w, r, "permission_denied")
		return requestAuth{}, false
	}
	return auth, ok
}

func readConfiguredSettings(ctx context.Context, db *store.Store) (config.Settings, string, error) {
	var settings config.Settings
	raw, err := db.ReadSettings(ctx)
	if raw != "" && err == nil {
		err = json.Unmarshal([]byte(raw), &settings)
	}
	return settings, raw, err
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.settingsAuth(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("section") == "watch_status" {
		if auth.token == "" || auth.clientID != "" || !s.settingsUser(auth.name) || s.baseConfig.Administration.StorageWatches == nil {
			fail(w, r, "permission_denied")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		send(w, 200, s.watchPolicy())
		return
	}
	saved, raw, err := readConfiguredSettings(r.Context(), s.store)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	roots := make([]map[string]string, 0, len(s.baseConfig.Roots))
	for _, root := range s.baseConfig.Roots {
		roots = append(roots, configuredLocation(s.baseConfig, root))
	}
	mounts := []map[string]string{}
	if policy := s.baseConfig.Administration; policy != nil {
		for _, mount := range policy.MonitorMounts {
			mounts = append(mounts, map[string]string{"id": mount.ID, "root_id": mount.RootID, "prefix": mount.Prefix})
		}
	}
	media := map[string]string{}
	refs := map[string]config.MediaEncodingProfile{}
	registration := map[string]config.VideoRegistration{}
	if monitoring := s.baseConfig.FileMonitoring; monitoring != nil {
		for _, entry := range monitoring.Roots {
			if entry.AutomaticMedia != nil {
				media[entry.RootID] = entry.AutomaticMedia.Dispatch
				refs[entry.RootID] = entry.AutomaticMedia.Profile
			}
			if entry.VideoRegistration != nil {
				registration[entry.RootID] = *entry.VideoRegistration
			}
		}
	}
	managed := map[string]string{}
	if monitoring := s.config.FileMonitoring; monitoring != nil {
		for _, entry := range monitoring.Roots {
			if !entry.ManagedWatch || entry.VideoRegistration == nil {
				continue
			}
			managed[entry.RootID] = entry.VideoRegistration.ManagedPrefix
			if entry.AutomaticMedia != nil {
				media[entry.RootID] = "manual"
				refs[entry.RootID] = entry.AutomaticMedia.Profile
			}
			r := registration[entry.RootID]
			r.InheritSuffixes = true
			r.OutputSuffixes = nil
			registration[entry.RootID] = r
			if _, base := configuredRoot(s.baseConfig, entry.RootID); !base {
				if root, ok := configuredRoot(s.config, entry.RootID); ok {
					roots = append(roots, configuredLocation(s.config, root))
				}
			}
		}
	}
	configured := s.baseConfig.Volumes
	if saved.Volumes != nil {
		configured = *saved.Volumes
	}
	watches := s.baseConfig.ManagedWatchDefaults()
	if saved.Watches != nil {
		watches = *saved.Watches
	}
	galleries := s.baseConfig.Galleries
	if saved.Galleries != nil {
		galleries = *saved.Galleries
	}
	reply := map[string]any{
		"gallery_locations": s.galleryLocations(auth, configured), "galleries": galleries, "registration_defaults": registration, "recording_defaults": config.DefaultRecordingSuffixes(), "managed_recordings": managed,
		"watches":  watches,
		"revision": config.KeyHash(raw), "needs_restart": config.KeyHash(raw) != s.settingsRevision,
		"settings": saved, "volumes": configured, "roots": roots, "monitor_mounts": mounts, "media_defaults": media, "media_profiles": refs, "media_presets": s.fleet.registry.Load().Presets,
	}
	bases := map[string]config.AutomaticMedia{}
	for id := range media {
		if rule := s.mediaBaseRule(id); rule != nil {
			bases[id] = *rule
			refs[id] = rule.Profile
			media[id] = rule.Dispatch
		}
	}
	reply["media_bases"] = bases
	reply["media_mail"] = s.config.SMTPSettings() != nil
	reply["media_mail_default"] = s.config.MediaVerification != nil && s.config.MediaVerification.ReviewMailTo != ""
	if m := s.baseConfig.MediaVerification; m != nil {
		reply["output_storage"] = m.OutputStorage
	}
	if auth.token != "" {
		reply["volume_folders"] = s.volumeCatalog()
		if auth.clientID == "" && s.settingsUser(auth.name) && s.restartAvailable() {
			reply["restart_available"] = true
			reply["mount_sync_needed"] = s.mountSyncNeeded(saved)
		}
		if a := s.baseConfig.Administration; a != nil && a.StorageWatches != nil {
			reply["storage_policy"] = s.watchPolicy()
		}
	}
	reply["account_management"] = s.accountAdmin != nil
	if s.baseConfig.VideoSharing != nil {
		reply["share_ddns_available"] = s.accountAdmin != nil
		reply["share_address"] = map[string]string{
			"candidate": s.baseConfig.ShareEndpoint(),
			"active":    s.config.ShareEndpoint(),
		}
	}
	send(w, http.StatusOK, reply)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.settingsAuth(w, r)
	if !ok {
		return
	}
	var input struct {
		Revision string          `json:"revision"`
		Settings config.Settings `json:"settings"`
	}
	if !decode(w, r, &input) {
		return
	}
	previous, raw, err := readConfiguredSettings(r.Context(), s.store)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if config.KeyHash(raw) != input.Revision {
		fail(w, r, "precondition_failed")
		return
	}
	if input.Settings.WatchBudgets == nil {
		input.Settings.WatchBudgets = previous.WatchBudgets
	}
	if q := input.Settings.WatchBudgets; q != nil && !reflect.DeepEqual(q, previous.WatchBudgets) {
		if auth.token == "" || auth.clientID != "" || !s.settingsUser(auth.name) {
			fail(w, r, "permission_denied")
			return
		}
		if n := systemWatchLimit(); n > 0 && q.Total > n {
			fail(w, r, "invalid_storage_watch")
			return
		}
	}
	if input.Settings.MediaFilters == nil {
		input.Settings.MediaFilters = previous.MediaFilters
	}
	if f := input.Settings.MediaFilters; f != nil {
		for id, v := range f.Roots {
			if s.config.FileMonitoring.AutomaticMediaFor(id) == nil && (previous.MediaFilters == nil || !reflect.DeepEqual(previous.MediaFilters.Roots[id], v)) {
				fail(w, r, "invalid_request")
				return
			}
		}
	}
	if input.Settings.MediaProfiles == nil {
		input.Settings.MediaProfiles = previous.MediaProfiles
	}
	for id, ref := range input.Settings.MediaProfiles {
		if ref == previous.MediaProfiles[id] {
			continue
		}
		rule := s.mediaBaseRule(id)
		if rule == nil || (ref != rule.Profile && !slices.ContainsFunc(s.fleet.registry.Load().Presets, func(p nodePreset) bool { return p.MediaEncodingProfile == ref })) {
			fail(w, r, "invalid_request")
			return
		}
	}
	if input.Settings.StorageWatches != nil && !reflect.DeepEqual(previous.StorageWatches, input.Settings.StorageWatches) &&
		(auth.token == "" || auth.clientID != "" || !s.settingsUser(auth.name)) {
		fail(w, r, "permission_denied")
		return
	}
	if input.Settings.RecordingSuffixes == nil {
		input.Settings.RecordingSuffixes = previous.RecordingSuffixes
	}
	if input.Settings.StorageWatches == nil {
		input.Settings.StorageWatches = previous.StorageWatches
	}
	catalog := s.volumeCatalog()
	// An offline share must not block changes to other settings.
	unchangedVolumes := reflect.DeepEqual(input.Settings.Volumes, previous.Volumes)
	resolved, _, _, err := s.resolveStorage(input.Settings, catalog, unchangedVolumes && reflect.DeepEqual(input.Settings.StorageWatches, previous.StorageWatches), func(string) (bool, bool) { return true, true })
	if err != nil {
		code := "invalid_request"
		if errors.Is(err, errWatch) {
			code = "invalid_storage_watch"
		}
		if errors.Is(err, config.ErrShareBaseURL) {
			code = "invalid_share_address"
		}
		fail(w, r, code)
		return
	}
	ctx, cancel := files.Deadline(r.Context())
	defer cancel()
	if err := s.checkNewGalleries(r, auth, previous, input.Settings); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if err := s.checkVolumeSelections(ctx, auth, catalog, previous, input.Settings); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if err := s.checkWatchAccess(ctx, auth, catalog, previous, input.Settings); err != nil {
		fail(w, r, files.Code(err))
		return
	}
	if plan := input.Settings.MediaFilters.Options(); plan != nil {
		plan.CleanupEpoch = cleanupEpoch(plan, previous.MediaFilters.Options())
		if !s.planAllowed(plan, previous.MediaFilters.Options(), resolved) {
			fail(w, r, "invalid_request")
			return
		}
	}
	s.stampMediaRules(&input.Settings, previous, resolved, time.Now().UnixMilli())
	encoded, err := json.Marshal(input.Settings)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	written, err := s.store.WriteSettings(r.Context(), raw, string(encoded))
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	if !written {
		fail(w, r, "precondition_failed")
		return
	}
	send(w, http.StatusOK, map[string]any{"revision": config.KeyHash(string(encoded)), "needs_restart": config.KeyHash(string(encoded)) != s.settingsRevision})
}

// Report per-feature runtime status without treating a local permission
// denial or a watch budget as a Compose configuration change.
func (s *Server) watchStatuses() []watchStatus {
	binds, known := watchBindings()
	rows := slices.Clone(s.storageWatches)
	for i := range rows {
		w := &rows[i]
		if !w.Finalize && !w.Media {
			continue
		}
		rw, found := binds[w.target]
		w.Binding = "mounted"
		switch {
		case !known:
			w.Binding = "unknown"
		case !found:
			w.Binding = "missing"
		case !rw:
			w.Binding = "readonly"
		}
		if w.Finalize && !w.ActiveFinalize {
			w.FinalizeReason = "write_denied"
			if w.Binding != "mounted" {
				w.FinalizeReason = w.Binding
			}
		}
		if !w.Media {
			continue
		}
		if s.config.FileMonitoring != nil {
			w.WatchLimit = s.config.FileMonitoring.MaxDirectories
		}
		if w.DisableMonitoring && w.MediaReadable {
			w.MediaState = "manual"
			w.ActiveMedia = true
			continue
		}
		w.MediaState = "unavailable"
		if !w.ActiveMedia {
			w.MediaReason = "read_denied"
			if !found {
				w.MediaReason = w.Binding
			}
			continue
		}
		st, ok := s.monitor.Status(w.ResolvedID)
		w.WatchCount = st.WatchCount
		w.Previous, w.Waiting, w.Restored, w.Checked = st.PreviousComplete, st.WaitingDirectories, st.Restored, st.Checked
		w.Yield, w.Recheck = st.YieldReason, st.RecoveryRequired
		if st.StartedMS > 0 {
			end := st.VerifiedMS
			if end == 0 {
				end = time.Now().UnixMilli()
			}
			w.Elapsed = max(0, end-st.StartedMS)
		}
		w.ActiveMedia = ok && s.monitor.Scoped(w.ResolvedID) && st.State == "watching"
		if ok {
			w.MediaState = st.State
			if st.State == "degraded" {
				w.MediaReason = st.GapCode
				if w.MediaReason == "" {
					w.MediaReason = st.ErrorCode
				}
			}
		}
	}
	return rows
}

func (s *Server) mediaBaseRule(id string) *config.AutomaticMedia {
	if r := s.baseConfig.FileMonitoring.AutomaticMediaFor(id); r != nil {
		return r
	}
	if s.config.FileMonitoring.AutomaticMediaFor(id) != nil && s.baseConfig.MediaVerification != nil {
		return s.baseConfig.MediaVerification.WatchTemplate
	}
	return nil
}

// Only the server stamps the cutover. Comparing against the running rules
// also handles an edit that is reverted before restarting.
func (s *Server) stampMediaRules(next *config.Settings, old config.Settings, resolved config.Config, now int64) {
	next.MediaSince = maps.Clone(old.MediaSince)
	if next.MediaSince == nil {
		next.MediaSince = map[string]int64{}
	}
	s.stampFolders(next, resolved, now)
	if resolved.FileMonitoring == nil {
		return
	}
	for _, e := range resolved.FileMonitoring.Roots {
		if e.AutomaticMedia == nil {
			continue
		}
		id := e.RootID
		active := s.config.FileMonitoring.AutomaticMediaFor(id)
		if active != nil && *active == *e.AutomaticMedia && s.mediaFilters.Assess(id) == next.MediaFilters.Assess(id) && reflect.DeepEqual(s.mediaFilters.Options().Resolve(id, active.Directory).Mode, next.MediaFilters.Options().Resolve(id, active.Directory).Mode) {
			if v := s.mediaSince[id]; v > 0 {
				if next.MediaSince == nil {
					next.MediaSince = map[string]int64{}
				}
				next.MediaSince[id] = v
			} else {
				delete(next.MediaSince, id)
			}
			continue
		}
		if next.MediaSince == nil {
			next.MediaSince = map[string]int64{}
		}
		next.MediaSince[id] = now
	}
}
