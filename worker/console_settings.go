package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"time"
)

type policyView struct {
	Version      string          `json:"version"`
	Build        string          `json:"build"`
	Revision     uint64          `json:"revision"`
	Values       localSettings   `json:"values"`
	Defaults     localSettings   `json:"defaults"`
	Pending      bool            `json:"pending"`
	Damaged      bool            `json:"damaged"`
	CPUList      string          `json:"cpuList"`
	MaxThreads   int             `json:"maxThreads"`
	Affinity     bool            `json:"affinity"`
	Shared       bool            `json:"shared"`
	Coordinator  bool            `json:"coordinator"`
	Acceleration bool            `json:"acceleration"`
	Hardware     []adapterSample `json:"hardware"`
	Disks        []string        `json:"disks"`
	HEIF         bool            `json:"heif"`
	Encoders     []string        `json:"encoders"`
	Filter       bool            `json:"filter"`
	Grant        []string        `json:"grant"`
	Reason       string          `json:"reason"`
}

func (w *workArea) policyView(ctx context.Context) policyView {
	p := w.policy
	p.mu.Lock()
	saved, pending, damaged, a := p.saved, p.next != nil, p.damaged, p.live
	p.mu.Unlock()
	defaults := w.defaults()
	v := policyView{Version: version, Build: buildNumber, Revision: saved.Revision, Values: saved.Values, Defaults: defaults,
		Pending: pending, Damaged: damaged, CPUList: w.c.CPUList, MaxThreads: w.cpuBudget(""),
		Shared: w.shared != nil, Coordinator: w.shared != nil && w.shared.client != nil, Acceleration: defaults.GPU || w.directNVENC(),
		HEIF: w.heifEnabled(), Encoders: append([]string{}, w.node.tools...), Filter: w.hasFilter(),
		Affinity: runtime.GOOS == "linux" && w.shared == nil, Disks: []string{"default"}}
	for id := range w.c.WorkDisks {
		if id != "default" {
			if _, err := w.diskSettings(id); err == nil {
				v.Disks = append(v.Disks, id)
			}
		}
	}
	slices.Sort(v.Disks[1:])
	stats := w.samples.sample(ctx)
	v.Hardware = append([]adapterSample{}, stats.Adapters...)
	v.Reason = a.newWorkBlock(time.Now(), stats.CPU)
	if !v.Filter && (a.needsVideoFilter(v.Values) || a.needsImageFilter(v.Values)) {
		v.Reason = "policy_filter"
	}
	w.node.mu.RLock()
	if w.node.protocol == "managed" && w.node.status == "ready" && time.Now().Before(w.node.validUntil) {
		v.Grant = append([]string{}, w.node.kinds...)
	}
	w.node.mu.RUnlock()
	return v
}

func readSettingsRequest(w http.ResponseWriter, r *http.Request, dest any) bool {
	if r.Header.Get("Content-Type") != "application/json" {
		deny(w, 415, "policy_invalid")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || d.Decode(&struct{}{}) != io.EOF {
		deny(w, 400, "policy_invalid")
		return false
	}
	return true
}

// Require a full edit, so a stale client cannot clear newer controls by
// omission. A reset uses the original process configuration, never the DOM.
type policyEdit struct {
	Revision uint64          `json:"revision"`
	Values   json.RawMessage `json:"values"`
	Reset    bool            `json:"reset"`
}

func (e policyEdit) decode() (localSettings, error) {
	var v localSettings
	if e.Reset && len(e.Values) == 0 {
		return v, nil
	}
	d := json.NewDecoder(bytes.NewReader(e.Values))
	d.DisallowUnknownFields()
	if e.Reset || d.Decode(&v) != nil {
		return v, fault("policy_invalid")
	}
	var fields, keys map[string]json.RawMessage
	blank, _ := json.Marshal(localSettings{})
	if json.Unmarshal(blank, &keys) != nil || json.Unmarshal(e.Values, &fields) != nil {
		return v, fault("policy_invalid")
	}
	for k := range keys {
		raw, ok := fields[k]
		if !ok || k != "hours" && k != "gpuHours" && string(raw) == "null" {
			return v, fault("policy_invalid")
		}
	}
	return v, nil
}

func (c *mediaConsole) settingsAPI(out http.ResponseWriter, r *http.Request) {
	w := c.work
	if w.policy == nil || w.node == nil {
		deny(out, 503, "policy_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	switch r.URL.Path {
	case "/api/settings/cache":
		var request struct {
			Revision uint64 `json:"revision"`
			Action   string `json:"action"`
			Confirm  bool   `json:"confirm"`
		}
		if !readSettingsRequest(out, r, &request) {
			return
		}
		if request.Action != "inspect" && request.Action != "clear" || (request.Action == "clear") != request.Confirm {
			deny(out, 400, "policy_invalid")
			return
		}
		result, err := w.inspectCache(ctx, request.Revision, request.Confirm)
		if err != nil {
			deny(out, 409, safeReason(err))
			return
		}
		respond(out, 200, result)
		return
	case "/api/settings/checks":
		var req struct {
			Probe string `json:"probe"`
		}
		if !readSettingsRequest(out, r, &req) {
			return
		}
		result, err := w.selfCheck(ctx, req.Probe)
		if err != nil {
			deny(out, 400, safeReason(err))
			return
		}
		respond(out, 200, result)
		return
	}
	if r.Method == http.MethodPost {
		var update policyEdit
		if !readSettingsRequest(out, r, &update) {
			return
		}
		v, err := update.decode()
		if err == nil {
			err = w.savePolicy(update.Revision, v, update.Reset)
		}
		if err != nil {
			code, status := safeReason(err), 400
			switch code {
			case "policy_changed", "policy_busy", "policy_disk_busy", "policy_damaged":
				status = 409
			case "policy_write", "work_mount_changed":
				status = 503
			}
			deny(out, status, code)
			return
		}
	}
	respond(out, 200, w.policyView(ctx))
}

func (w *workArea) inspectCache(ctx context.Context, revision uint64, remove bool) (cacheSummary, error) {
	var total cacheSummary
	p := w.policy
	// Prevent a rebind between validating the current instance and removing its
	// disposable copies. Never use a user-supplied path or Server instance.
	if !p.writer.TryLock() {
		return total, fault("policy_busy")
	}
	defer p.writer.Unlock()
	w.pairingMu.Lock()
	defer w.pairingMu.Unlock()
	p.mu.Lock()
	if p.saved.Revision != revision {
		p.mu.Unlock()
		return total, fault("policy_changed")
	}
	if p.installHold || p.maintenance || p.active > 0 || p.next != nil || p.damaged || p.live.hasCheckpoint() {
		p.mu.Unlock()
		return total, fault("policy_busy")
	}
	a := p.live
	p.maintenance = true
	p.mu.Unlock()
	defer func() { p.mu.Lock(); p.maintenance = false; p.mu.Unlock() }()
	w.node.mu.RLock()
	instance := w.node.identity.Instance
	w.node.mu.RUnlock()
	if instance == "" {
		instance = w.pairedInstance
	}
	if !hexToken(instance, 32) {
		return total, fault("policy_identity")
	}
	if _, err := a.free(); err != nil {
		return total, err
	}
	w.sweepMu.Lock()
	defer w.sweepMu.Unlock()
	if err := a.walkReceipts(ctx, instance, nil, time.Now().UnixMilli(), remove, &total); err != nil {
		return total, fault("policy_cache_error")
	}
	if remove && a.board != nil {
		if n, err := a.used(); err == nil {
			a.board.observedSize(n)
		}
	}
	return total, nil
}

type probeResult struct {
	Skipped bool     `json:"skipped,omitempty"`
	OK      bool     `json:"ok"`
	Details []string `json:"details,omitempty"`
}

func (w *workArea) selfCheck(ctx context.Context, kind string) (probeResult, error) {
	a := w.currentArea()
	c := a.c
	var details []string
	switch kind {
	case "server":
		api := w.currentPairedAPI()
		if api == nil {
			return probeResult{}, fault("unpaired")
		}
		client := *api
		w.node.mu.RLock()
		bound := w.node.identity.Instance
		w.node.mu.RUnlock()
		if _, err := client.discoverInstance(ctx, bound); err != nil {
			return probeResult{}, err
		}
	case "tools":
		if err := c.checkTools(ctx); err != nil {
			return probeResult{}, err
		}
		details = []string{canonicalToolVersion(c.ToolVersion)}
	case "encoders":
		details = c.availableEncoders(ctx)
		if w.node != nil {
			w.node.mu.RLock()
			for _, enc := range w.node.hwEncoders {
				if !slices.Contains(details, enc) {
					details = append(details, enc)
				}
			}
			w.node.mu.RUnlock()
		}
		if len(details) == 0 {
			return probeResult{}, fault("encoder_unavailable")
		}
	case "disk":
		if _, err := a.free(); err != nil {
			return probeResult{}, err
		}
		var nonce [12]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return probeResult{}, fault("policy_write")
		}
		name := ".write-" + hex.EncodeToString(nonce[:])
		f, err := openRegular(a.root, name, os.O_RDWR|os.O_CREATE|os.O_EXCL)
		if err != nil {
			return probeResult{}, fault("policy_write")
		}
		var buf [12]byte
		_, writeErr := f.Write(nonce[:])
		syncErr := f.Sync()
		_, readErr := f.ReadAt(buf[:], 0)
		closeErr := f.Close()
		removeErr := a.root.Remove(name)
		if writeErr != nil || syncErr != nil || readErr != nil || closeErr != nil || removeErr != nil || buf != nonce {
			return probeResult{}, fault("policy_write")
		}
	case "gpu":
		// No current Server grants GPU work outside a specific dispatch.
		// Never borrow the authority of a running job for a synthetic probe.
		if c.local == nil || !c.local.GPU {
			return probeResult{}, fault("policy_gpu")
		}
		return probeResult{Skipped: true}, nil
	default:
		return probeResult{}, fault("policy_invalid")
	}
	return probeResult{OK: true, Details: details}, nil
}
