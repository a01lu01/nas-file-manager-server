package server

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

const maxWatchingDuration = int64(48 * time.Hour / time.Millisecond)

type watchingTicket struct {
	ID, Share, Media, Version, Title, Viewer, Mode, Access string
	Started, Expires                                       int64
}

func (s *Server) watchingEndpoint(r *http.Request, token, share, media, version, title string, expires int64) string {
	if r.Method != http.MethodGet {
		return ""
	}
	access, raw, err := s.shareAccess(r.Context(), share)
	viewer, ok := s.shareVisitor(r, share, access)
	if err != nil || !ok {
		return ""
	}
	ticket := watchingTicket{ID: store.ID(), Share: share, Media: media, Version: version, Title: title,
		Viewer: viewer.ID, Mode: access.Mode, Access: config.KeyHash(raw), Started: time.Now().UnixMilli(), Expires: expires}
	body, err := json.Marshal(ticket)
	if err != nil {
		return ""
	}
	proof := s.signVideoToken("watching-progress", base64.RawURLEncoding.EncodeToString(body))
	return s.shareRoute("/s/" + token + "/progress?watch=" + proof)
}

//go:embed share_statistics.js
var shareStatisticsJS []byte

func serveShareStatisticsJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodHead {
		_, _ = w.Write(shareStatisticsJS)
	}
}

type watchingInput struct {
	Sequence  int64                    `json:"sequence"`
	Duration  int64                    `json:"duration_ms"`
	Active    int64                    `json:"active_ms"`
	Intervals []store.WatchingInterval `json:"intervals"`
}

func (input watchingInput) valid(elapsed int64) bool {
	if input.Sequence < 1 || input.Duration < 1 || input.Duration > maxWatchingDuration ||
		input.Active < 200 || input.Active > elapsed+1000 || len(input.Intervals) < 1 || len(input.Intervals) > 128 {
		return false
	}
	for i, interval := range input.Intervals {
		if interval.From < 0 || interval.To <= interval.From || interval.To > input.Duration ||
			i > 0 && input.Intervals[i-1].To >= interval.From {
			return false
		}
	}
	return true
}

func (s *Server) saveWatchingProgress(w http.ResponseWriter, r *http.Request) {
	if !s.sameOrigin(r) && !sameOriginForAddress(r, s.config.ShareEndpoint()) {
		fail(w, r, "permission_denied")
		return
	}
	signed, ok := s.readVideoToken("watching-progress", r.URL.Query().Get("watch"), 4096)
	var ticket watchingTicket
	body, err := base64.RawURLEncoding.DecodeString(signed)
	now := time.Now()
	if !ok || err != nil || json.Unmarshal(body, &ticket) != nil || ticket.Expires <= now.UnixMilli() {
		fail(w, r, "not_found")
		return
	}
	ctx := r.Context()
	id, owner, root, _, open := s.shareTarget(ctx, r.PathValue("token"))
	if !open || id != ticket.Share {
		fail(w, r, "not_found")
		return
	}
	if _, ok := s.shareOwner(owner, root); !ok {
		fail(w, r, "not_found")
		return
	}
	access, raw, err := s.shareAccess(ctx, id)
	viewer, allowed := s.shareVisitor(r, id, access)
	if err != nil || !allowed || config.KeyHash(raw) != ticket.Access || viewer.ID != ticket.Viewer {
		fail(w, r, "permission_denied")
		return
	}
	var input watchingInput
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if !decode(w, r, &input) {
		return
	}
	if !input.valid(now.UnixMilli() - ticket.Started) {
		fail(w, r, "invalid_request")
		return
	}
	if viewer.ID == "" {
		viewer.ID = ticket.ID
	}
	view := store.ShareViewing{ID: ticket.ID, Share: id, Media: ticket.Media, Version: ticket.Version,
		Title: ticket.Title, Kind: ticket.Mode, Viewer: viewer.ID, Name: viewer.Name, Sequence: input.Sequence,
		Duration: input.Duration, Active: input.Active, Intervals: input.Intervals, Updated: now.UnixMilli()}
	if err := s.store.RecordShareViewing(ctx, view); err != nil {
		fail(w, r, "storage_failure")
		return
	}
	last := s.watchPruned.Load()
	if now.Unix()-last >= 300 && s.watchPruned.CompareAndSwap(last, now.Unix()) {
		_ = s.store.PruneShareViewings(ctx, now)
	}
	w.WriteHeader(http.StatusNoContent)
}

type viewingTotal struct {
	Media      string `json:"media"`
	Version    string `json:"version"`
	Title      string `json:"title"`
	Mode       string `json:"mode,omitempty"`
	Viewer     string `json:"viewer,omitempty"`
	Name       string `json:"name,omitempty"`
	Plays      int    `json:"plays"`
	ActiveMS   int64  `json:"active_ms"`
	DurationMS int64  `json:"duration_ms"`
	CoveredMS  int64  `json:"covered_ms"`
}

func mergeWatching(current, added []store.WatchingInterval) []store.WatchingInterval {
	merged := append(current, added...)
	slices.SortFunc(merged, func(a, b store.WatchingInterval) int {
		if a.From < b.From {
			return -1
		}
		if a.From > b.From {
			return 1
		}
		return 0
	})
	index := 0
	for _, interval := range merged {
		if index == 0 || merged[index-1].To < interval.From {
			merged[index] = interval
			index++
		} else if interval.To > merged[index-1].To {
			merged[index-1].To = interval.To
		}
	}
	return merged[:index]
}

func viewingTotals(items []store.ShareViewing) (media, viewers []viewingTotal) {
	type key struct{ media, version, kind, viewer string }
	type group struct {
		total     viewingTotal
		intervals []store.WatchingInterval
	}
	groups := map[key]*group{}
	get := func(k key, item store.ShareViewing) *group {
		result := groups[k]
		if result == nil {
			result = &group{total: viewingTotal{Media: item.Media, Version: item.Version, Title: item.Title,
				Mode: k.kind, Viewer: k.viewer, DurationMS: item.Duration}}
			if k.viewer != "" {
				result.total.Name = item.Name
			}
			groups[k] = result
		}
		result.total.Plays++
		result.total.ActiveMS += item.Active
		return result
	}
	for _, item := range items {
		get(key{media: item.Media, version: item.Version}, item)
		if item.Kind != "anonymous" {
			viewer := get(key{item.Media, item.Version, item.Kind, item.Viewer}, item)
			if viewer.total.DurationMS == item.Duration {
				viewer.intervals = append(viewer.intervals, item.Intervals...)
			}
		}
	}
	media, viewers = []viewingTotal{}, []viewingTotal{}
	for _, group := range groups {
		item := group.total
		for _, interval := range mergeWatching(group.intervals, nil) {
			item.CoveredMS += interval.To - interval.From
		}
		if item.Viewer == "" {
			media = append(media, item)
		} else {
			viewers = append(viewers, item)
		}
	}
	order := func(items []viewingTotal) {
		sort.Slice(items, func(i, j int) bool {
			a, b := items[i], items[j]
			if a.ActiveMS != b.ActiveMS {
				return a.ActiveMS > b.ActiveMS
			}
			if a.Media != b.Media {
				return a.Media < b.Media
			}
			if a.Version != b.Version {
				return a.Version < b.Version
			}
			return a.Viewer < b.Viewer
		})
	}
	order(media)
	order(viewers)
	return
}

func (s *Server) getShareStatistics(w http.ResponseWriter, r *http.Request) {
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !validVideoToken(id, 32) {
		fail(w, r, "not_found")
		return
	}
	ctx := r.Context()
	owner, root, err := s.store.ShareStatisticsOwner(ctx, id)
	if err != nil || owner != auth.principal.ID || !s.videoSharingActive(auth, root) {
		fail(w, r, "not_found")
		return
	}
	const sessionLimit = 1000
	viewings, err := s.store.ShareViewings(ctx, id, time.Now(), sessionLimit+1)
	if err != nil {
		fail(w, r, "storage_failure")
		return
	}
	truncated := len(viewings) > sessionLimit
	media, viewers := viewingTotals(viewings[:min(len(viewings), sessionLimit)])
	send(w, http.StatusOK, map[string]any{"media": media, "viewers": viewers,
		"days": store.ShareStatisticsDays, "truncated": truncated})
}
