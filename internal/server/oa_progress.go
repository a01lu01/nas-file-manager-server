package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

type courseRecord struct {
	Revision  int64                    `json:"revision"`
	Updated   int64                    `json:"updated_ms"`
	Position  int64                    `json:"position_ms"`
	Duration  int64                    `json:"duration_ms"`
	Intervals []store.WatchingInterval `json:"intervals"`
}
type courseProgressInput struct {
	Employee  string `json:"employee_id"`
	Version   string `json:"version"`
	Position  *int64 `json:"position_ms,omitempty"`
	Duration  int64  `json:"duration_ms,omitempty"`
	Revision  *int64 `json:"revision,omitempty"`
	Intervals []struct {
		From *int64 `json:"from_ms"`
		To   *int64 `json:"to_ms"`
	} `json:"intervals,omitempty"`
}

func (s *Server) oaProgress(w http.ResponseWriter, r *http.Request, a requestAuth, root string, c courseMedia, save bool) {
	var in courseProgressInput
	if !decode(w, r, &in) {
		return
	}
	if in.Employee == "" || len(in.Employee) > 128 || strings.TrimSpace(in.Employee) != in.Employee || strings.IndexFunc(in.Employee, unicode.IsControl) >= 0 ||
		(!save && (in.Position != nil || in.Duration != 0 || in.Revision != nil || len(in.Intervals) > 0)) {
		fail(w, r, "invalid_request")
		return
	}
	if in.Version != c.Version {
		fail(w, r, "precondition_failed")
		return
	}
	ctx := r.Context()
	// The OA application vouches for its own opaque subject. Public share
	// visitors, NAS usernames and app-to-app identifiers are never merged.
	key := "oa_learning/" + config.KeyHash(strings.Join([]string{a.principal.ID, root, c.VideoID, c.Version, in.Employee}, "\x00"))
	raw, e := s.store.ReadMetadata(ctx, key)
	var record courseRecord
	if e != nil || raw != "" && json.Unmarshal([]byte(raw), &record) != nil {
		fail(w, r, "storage_failure")
		return
	}
	if raw == "" {
		c.inspect(ctx, s.store)
		record.Duration = c.Duration
	}
	if save {
		if in.Revision == nil || in.Position == nil || in.Duration < 1 || in.Duration > maxWatchingDuration || *in.Position < 0 || *in.Position > in.Duration || len(in.Intervals) > 128 {
			fail(w, r, "invalid_request")
			return
		}
		if *in.Revision != record.Revision || record.Duration != 0 && record.Duration != in.Duration {
			fail(w, r, "precondition_failed")
			return
		}
		add := make([]store.WatchingInterval, 0, len(in.Intervals))
		for _, v := range in.Intervals {
			if v.From == nil || v.To == nil || *v.From < 0 || *v.To <= *v.From || *v.To > in.Duration {
				fail(w, r, "invalid_request")
				return
			}
			add = append(add, store.WatchingInterval{From: *v.From, To: *v.To})
		}
		record.Intervals = mergeWatching(record.Intervals, add)
		if len(record.Intervals) > 4096 {
			fail(w, r, "too_large")
			return
		}
		record.Duration = in.Duration
		record.Position = *in.Position
		record.Revision++
		record.Updated = time.Now().UnixMilli()
		data, _ := json.Marshal(record)
		if !s.trainingAllowed(a, root, true) {
			fail(w, r, "permission_denied")
			return
		}
		success, e := s.store.SaveCourseRecord(ctx, c.pub, key, raw, string(data))
		if e != nil {
			fail(w, r, "storage_failure")
			return
		}
		if !success {
			fail(w, r, "precondition_failed")
			return
		}
	}
	var watched, percent int64
	for _, part := range record.Intervals {
		watched += part.To - part.From
	}
	if record.Duration > 0 {
		percent = watched * 10000 / record.Duration
	}
	send(w, 200, map[string]any{"video_id": c.VideoID, "version": c.Version, "employee_id": in.Employee, "revision": record.Revision,
		"position_ms": record.Position, "duration_ms": record.Duration, "watched_ms": watched, "completion_percent": float64(percent) / 100, "updated_ms": record.Updated})
}
