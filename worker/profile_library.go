package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// The existing NAS claim endpoint accepts up to 16 (name, revision) pairs.
// Never evict a definition that may still be bound to a queued job.
const profileLimit = 16
const profilesFile = "console-profiles.json"

type profileLibrary struct {
	mu     sync.RWMutex
	writer sync.Mutex
	root   *os.Root
	base   int
	items  []selectedProfile
	broken bool
	cpus   int
}
type profileEdit struct {
	Name     string          `json:"name"`
	Base     string          `json:"base"`
	Settings encodingProfile `json:"settings"`
}

func (p *profileLibrary) normalize(name string, settingsValue encodingProfile) (selectedProfile, error) {
	if !validProfileName(name) || settingsValue.Threads < 1 || !settingsValue.valid(p.cpus) {
		return selectedProfile{}, fault("profile_invalid")
	}
	return (settings{EncodingProfiles: map[string]encodingProfile{name: settingsValue}}).selectProfile(name)
}
func loadLibrary(root *os.Root, c settings) *profileLibrary {
	n, _ := cpuCount(c.CPUList)
	p := &profileLibrary{root: root, cpus: n, items: []selectedProfile{}}
	for _, ref := range c.profileReferences() {
		selected, _ := c.selectProfile(ref.Name)
		p.items = append(p.items, selected)
	}
	p.base = len(p.items)
	var stored []selectedProfile
	if _, err := readState(root, profilesFile, &stored); err != nil {
		p.broken = true
		return p
	}
	for _, item := range stored {
		normalized, err := p.normalize(item.Name, item.Settings)
		if err != nil || normalized.profileReference != item.profileReference {
			p.broken = true
			break
		}
		if _, exists := p.get(item.profileReference); exists {
			continue
		}
		if len(p.items) >= profileLimit {
			p.broken = true
			break
		}
		p.items = append(p.items, normalized)
	}
	// Keep valid configuration-file profiles available if a sidecar was damaged.
	if p.broken {
		p.items = p.items[:p.base]
	}
	return p
}
func (p *profileLibrary) list() []selectedProfile {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Clone(p.items)
}
func (p *profileLibrary) get(ref profileReference) (selectedProfile, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for _, item := range p.items {
		if item.profileReference == ref {
			return item, true
		}
	}
	return selectedProfile{}, false
}
func (p *profileLibrary) save(edit profileEdit, encoders []string) (selectedProfile, error) {
	p.writer.Lock()
	defer p.writer.Unlock()
	if p.broken {
		return selectedProfile{}, fault("profile_storage")
	}
	candidate, err := p.normalize(edit.Name, edit.Settings)
	if err != nil {
		return selectedProfile{}, err
	}
	if !slices.Contains(encoders, candidate.Settings.Encoder) {
		return selectedProfile{}, fault("encoder_unavailable")
	}
	items := p.list()
	var head string
	for _, item := range items {
		if item.Name == edit.Name {
			head = item.Revision
		}
	}
	if head == candidate.Revision {
		return candidate, nil
	}
	if head != edit.Base {
		return selectedProfile{}, fault("profile_stale")
	}
	if _, ok := p.get(candidate.profileReference); ok {
		return selectedProfile{}, fault("profile_exists")
	}
	if len(items) >= profileLimit {
		return selectedProfile{}, fault("profile_limit")
	}
	items = append(items, candidate)
	if err := writeState(p.root, profilesFile, items[p.base:]); err != nil {
		return selectedProfile{}, fault("profile_storage")
	}
	p.mu.Lock()
	p.items = items
	p.mu.Unlock()
	return candidate, nil
}

func (w *workArea) profileRefs() []profileReference {
	if w.library == nil {
		return w.c.profileReferences()
	}
	items := w.library.list()
	refs := make([]profileReference, len(items))
	for i, item := range items {
		refs[i] = item.profileReference
	}
	return refs
}
func (w *workArea) boundProfile(ref profileReference) (selectedProfile, error) {
	if w.library != nil {
		if p, ok := w.library.get(ref); ok {
			return p, nil
		}
	} else if p, err := w.c.selectProfile(ref.Name); err == nil && p.profileReference == ref {
		return p, nil
	}
	return selectedProfile{}, fault("encoding_profile_unavailable")
}

func (c settings) availableEncoders(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := c.runTool(ctx, c.Directory, c.FFmpeg, 256<<10, "-hide_banner", "-encoders")
	if err != nil {
		return []string{}
	}
	return parseEncoders(string(out))
}
func parseEncoders(raw string) []string {
	encoders := []string{}
	for line := range strings.SplitSeq(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && strings.HasPrefix(fields[0], "V") && (fields[1] == "libx264" || fields[1] == "libx265") && !slices.Contains(encoders, fields[1]) {
			encoders = append(encoders, fields[1])
		}
	}
	slices.Sort(encoders)
	return encoders
}
