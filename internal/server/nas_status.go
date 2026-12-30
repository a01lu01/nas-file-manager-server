package server

import (
	"cmp"
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"
)

const (
	nasSampleInterval = 10 * time.Second
	nasStaleAfter     = 2 * nasSampleInterval
	nasAvailable      = "available"
	nasUnavailable    = "unavailable"
	nasStale          = "stale"
)

type nasStatusReading[T any] struct {
	Status    string `json:"status"`
	SampledMS int64  `json:"sampled_ms,omitempty"`
	Value     *T     `json:"value,omitempty"`
}

func (r nasStatusReading[T]) refresh(value *T, at int64) nasStatusReading[T] {
	if value != nil {
		return nasStatusReading[T]{Status: nasAvailable, SampledMS: at, Value: value}
	}
	if r.Value != nil {
		r.Status = nasStale
		return r
	}
	return nasStatusReading[T]{Status: nasUnavailable}
}

func (r nasStatusReading[T]) at(now int64) nasStatusReading[T] {
	if r.Status == nasAvailable && now-r.SampledMS >= nasStaleAfter.Milliseconds() {
		r.Status = nasStale
	}
	return r
}

type nasCPUUsage struct {
	UsagePercent float64 `json:"usage_percent"`
}

type nasCapacity struct {
	TotalBytes     uint64 `json:"total_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
}

type nasMemoryUsage struct {
	nasCapacity
	UsagePercent float64 `json:"usage_percent"`
}

type nasVolumeReading struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
	nasStatusReading[nasCapacity]
}

type nasStatusSnapshot struct {
	Scope                 string                               `json:"scope"`
	SampleIntervalSeconds int                                  `json:"sample_interval_seconds"`
	StaleAfterSeconds     int                                  `json:"stale_after_seconds"`
	SampledMS             int64                                `json:"sampled_ms,omitempty"`
	CPU                   nasStatusReading[nasCPUUsage]        `json:"cpu"`
	Memory                nasStatusReading[nasMemoryUsage]     `json:"memory"`
	Storage               nasStatusReading[[]nasVolumeReading] `json:"storage"`
}

type nasVolumeObservation struct {
	id, label string
	capacity  *nasCapacity
}

type nasStatusObservation struct {
	cpu     *nasCPUUsage
	memory  *nasMemoryUsage
	volumes []nasVolumeObservation
}

type nasStatusSampler struct {
	source func() nasStatusObservation
	latest atomic.Pointer[nasStatusSnapshot]
}

func newNASStatusSampler(source func() nasStatusObservation) *nasStatusSampler {
	s := &nasStatusSampler{source: source}
	s.latest.Store(&nasStatusSnapshot{
		Scope: "nas_host", SampleIntervalSeconds: int(nasSampleInterval / time.Second), StaleAfterSeconds: int(nasStaleAfter / time.Second),
		CPU: nasStatusReading[nasCPUUsage]{Status: nasUnavailable}, Memory: nasStatusReading[nasMemoryUsage]{Status: nasUnavailable},
		Storage: nasStatusReading[[]nasVolumeReading]{Status: nasUnavailable},
	})
	return s
}

func (s *nasStatusSampler) update(observation nasStatusObservation, at time.Time) {
	next := *s.latest.Load()
	next.SampledMS = at.UnixMilli()
	next.CPU = next.CPU.refresh(observation.cpu, next.SampledMS)
	next.Memory = next.Memory.refresh(observation.memory, next.SampledMS)
	var storage *[]nasVolumeReading
	if len(observation.volumes) > 0 {
		previous := make(map[string]nasStatusReading[nasCapacity])
		if next.Storage.Value != nil {
			for _, volume := range *next.Storage.Value {
				previous[volume.ID] = volume.nasStatusReading
			}
		}
		volumes := make([]nasVolumeReading, 0, len(observation.volumes))
		for _, volume := range observation.volumes {
			volumes = append(volumes, nasVolumeReading{
				ID: volume.id, Label: volume.label,
				nasStatusReading: previous[volume.id].refresh(volume.capacity, next.SampledMS),
			})
		}
		storage = &volumes
	}
	next.Storage = next.Storage.refresh(storage, next.SampledMS)
	s.latest.Store(&next)
}

func (s *nasStatusSampler) run(ctx context.Context) {
	ticks := time.NewTicker(nasSampleInterval)
	defer ticks.Stop()
	for ctx.Err() == nil {
		started := time.Now()
		s.update(s.source(), started)
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}
	}
}

func (s *nasStatusSampler) snapshot(at time.Time) nasStatusSnapshot {
	result := *s.latest.Load()
	now := at.UnixMilli()
	result.CPU, result.Memory, result.Storage = result.CPU.at(now), result.Memory.at(now), result.Storage.at(now)
	if result.Storage.Value != nil {
		volumes := slices.Clone(*result.Storage.Value)
		for i := range volumes {
			volumes[i].nasStatusReading = volumes[i].nasStatusReading.at(now)
			if result.Storage.Status == nasStale && volumes[i].Status == nasAvailable {
				volumes[i].Status = nasStale
			}
		}
		result.Storage.Value = &volumes
	}
	return result
}

type nasVolumeTarget struct {
	path, label string
	exactMount  bool
}

func (s *Server) nasVolumeTargets() []nasVolumeTarget {
	labels, rootLabels := map[string]string{}, map[string]string{}
	for _, volume := range s.config.Volumes {
		labels[volume.ID] = volume.Label
		for _, location := range volume.Locations {
			rootLabels[location.RootID] = volume.Label
		}
	}
	targets := map[string]nasVolumeTarget{}
	add := func(name, label string, exact bool) {
		if name == "" {
			return
		}
		name = filepath.Clean(name)
		entry := targets[name]
		entry.path = name
		if entry.label == "" {
			entry.label = label
		}
		entry.exactMount = entry.exactMount || exact
		targets[name] = entry
	}
	add(s.config.DataDirectory, "", false)
	for _, root := range s.config.Roots {
		if root.Backend != "nas_smb" {
			add(root.Path, rootLabels[root.ID], false)
		}
	}
	for _, delegation := range s.config.UploadDelegations {
		add(delegation.Path, rootLabels[delegation.RootID], false)
	}
	if s.config.FileMonitoring != nil {
		for _, root := range s.config.FileMonitoring.Roots {
			add(root.Path, rootLabels[root.RootID], false)
			for _, watch := range root.WatchDirectories {
				add(watch.Path, rootLabels[root.RootID], false)
			}
		}
	}
	for _, watch := range s.storageWatches {
		if watch.Finalize || watch.Media {
			add(watch.target, labels[watch.VolumeID], true)
		}
	}
	result := make([]nasVolumeTarget, 0, len(targets))
	for _, target := range targets {
		result = append(result, target)
	}
	slices.SortFunc(result, func(a, b nasVolumeTarget) int { return cmp.Compare(a.path, b.path) })
	return result
}

func (s *Server) nasStatusAllowed(auth requestAuth) bool {
	return s.settingsAllowed(auth) || auth.usesApplicationKey() && auth.principal.NASStatusRead
}

func (s *Server) getNASStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	auth, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	if !s.nasStatusAllowed(auth) {
		setCallStage(r, "auth")
		if auth.usesApplicationKey() {
			setCallPermissionDeny(r, "application_grant", "check_app_grant")
		}
		fail(w, r, "permission_denied")
		return
	}
	setCallStage(r, "read")
	send(w, http.StatusOK, s.nasStatus.snapshot(time.Now()))
}
