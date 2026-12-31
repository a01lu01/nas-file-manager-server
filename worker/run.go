package main

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"time"
)

type activeCheck struct {
	Instance string `json:"instance_id"`
	Task     lease  `json:"lease"`
}

type inputReport struct {
	Bytes evidence   `json:"file"`
	Media inspection `json:"media"`
}

type checkReport struct {
	SchemaVersion int               `json:"schema_version"`
	Status        string            `json:"status"`
	Instance      string            `json:"instance_id"`
	CheckID       string            `json:"check_id"`
	AttemptID     string            `json:"attempt_id"`
	Revision      int64             `json:"mapping_revision"`
	Source        inputReport       `json:"source"`
	Candidate     inputReport       `json:"candidate"`
	Observations  []string          `json:"observations"`
	FailedInput   string            `json:"failed_input,omitempty"`
	FailureCode   string            `json:"failure_code,omitempty"`
	ToolVersion   string            `json:"tool_version"`
	CompletedMS   int64             `json:"completed_ms"`
	Execution     encodeExecution   `json:"encoding_execution,omitzero"`
	Assessment    *assessmentResult `json:"assessment,omitempty"`
}

type runResult struct {
	TaskNumber taskNumber `json:"-"`
	Status     string     `json:"status"`
	CheckID    string     `json:"check_id,omitempty"`
	RetryAfter int        `json:"retry_after_seconds,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
}

func keepLease(ctx context.Context, renew func(context.Context) (time.Time, error), expires time.Time, interval time.Duration, lost context.CancelCauseFunc) {
	wait := interval
	for {
		remaining := time.Until(expires)
		if remaining <= 0 {
			lost(fault("media_check_lease_lost"))
			return
		}
		if pause(ctx, min(wait, remaining/2)) != nil {
			return
		}
		call, cancel := context.WithDeadline(ctx, expires)
		rpc, timeout := context.WithTimeout(call, 8*time.Second)
		renewed, err := renew(rpc)
		timeout()
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			expires, wait = renewed, interval
			continue
		}
		if !canRetry(err) && !errors.Is(err, context.DeadlineExceeded) {
			lost(err)
			return
		}
		wait = 2 * time.Second
	}
}

func (w *workArea) reserveInputs(dir *os.Root, task lease, used int64) error {
	if task.Source.Bytes > w.c.Quota || task.Candidate.Bytes > w.c.Quota-task.Source.Bytes {
		return fault("workspace_quota")
	}
	required := task.Source.Bytes + task.Candidate.Bytes
	for _, role := range []string{"source", "candidate"} {
		if role == "candidate" && (task.encoding() || task.assessing()) {
			continue
		}
		input := task.Source
		if role == "candidate" {
			input = task.Candidate
		}
		state, err := readInputState(dir, role, input)
		if err != nil {
			return err
		}
		required -= state.Bytes
	}
	return w.reserve(required+(2<<20), used)
}

func (w *workArea) finish(ctx context.Context, api *apiClient, active activeCheck, report checkReport, checkpoint string) (runResult, error) {
	validStatus := report.Status == "checked_locally" || report.Status == "input_check_failed"
	if report.Assessment != nil || active.Task.assessing() {
		validStatus = active.Task.Check.Assessment != nil && report.Status == "assessed_locally" && report.Assessment != nil
	}
	if report.SchemaVersion != 1 || !validStatus || report.Instance != active.Instance ||
		report.CheckID != active.Task.Check.ID || report.AttemptID != active.Task.AttemptID ||
		report.Revision != active.Task.Check.MappingRevision {
		return runResult{}, fault("checkpoint_invalid")
	}
	traceFrom(ctx).record(report)
	stage(ctx, "report")
	result := runResult{Status: "local_report_saved", CheckID: report.CheckID}
	if report.FailureCode != "" {
		result.Outcome = "input_failed"
	}
	if api.reports {
		outcome, err := api.submitReport(ctx, report)
		switch {
		case err == nil:
			result.Status, result.Outcome = "report_recorded", outcome
		case codeOf(err) == "media_check_lease_lost", codeOf(err) == "source_changed":
			result.Status = "report_stale"
		default:
			return runResult{}, err
		}
	}
	// A saved report is safe to resend. Do not require another local copy
	// before the server receives it when the working disk is full.
	if err := writeState(w.root, path.Join(report.CheckID, "latest-report.json"), report); err != nil {
		return runResult{}, err
	}
	if result.Status == "report_recorded" && (result.Outcome == "decoded" || result.Outcome == "encode_recommended") {
		if err := w.recordCacheReceipt(active, report); err != nil {
			return runResult{}, err
		}
	}
	if result.Status == "report_recorded" && report.Assessment != nil && report.Assessment.Outcome != "encode_recommended" {
		for _, name := range []string{"source.media", "source.transfer.json"} {
			err := w.root.Remove(path.Join(active.Task.Check.ID, active.Task.AttemptID, name))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return runResult{}, err
			}
		}
	}
	if err := w.root.Remove(checkpoint); err != nil {
		return runResult{}, err
	}
	return result, nil
}

func (w *workArea) inspectCheck(ctx context.Context, api *apiClient, active activeCheck, dir *os.Root, expires time.Time) (checkReport, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	heartbeat, stopHeartbeat := context.WithCancel(ctx)
	done := make(chan struct{})
	renew := func(call context.Context) (time.Time, error) { return api.renew(call, active.Task) }
	go func() {
		defer close(done)
		keepLease(heartbeat, renew, expires, 30*time.Second, stop)
	}()
	defer func() {
		stopHeartbeat()
		<-done
	}()

	task := active.Task
	buffer := make([]byte, min(w.c.RangeBytes, task.RangeLimit))
	var stats probeStats
	early, err := w.earlyAssessment(ctx, api, active, dir, &stats)
	var source evidence
	if err == nil && early == nil {
		source, err = w.sourceInput(ctx, api, dir, active, buffer)
	}
	if err != nil {
		return checkReport{}, err
	}
	// Check the external tool's directory still refers to the same open attempt.
	full := filepath.Join(w.c.Directory, task.Check.ID, task.AttemptID)
	pathInfo, statErr := os.Lstat(full)
	dirInfo, openErr := dir.Stat(".")
	if statErr != nil || openErr != nil || !os.SameFile(pathInfo, dirInfo) {
		return checkReport{}, fault("work_mount_changed")
	}
	var report checkReport
	switch {
	case early != nil:
		report = checkReport{Status: "assessed_locally", Assessment: early}
	case task.assessing():
		report, err = w.assessRecording(ctx, dir, task, source)
	case task.encoding():
		if task.Check.Assessment != nil {
			report, err = w.assessRecording(ctx, dir, task, source)
			if err != nil || report.Assessment == nil || report.Assessment.Outcome != "encode_recommended" {
				break
			}
		}
		report, err = w.inspectEncoding(ctx, api, dir, task, source, buffer)
	default:
		report, err = w.inspectPair(ctx, api, dir, task, source, buffer)
	}
	if err != nil {
		return checkReport{}, err
	}
	stopHeartbeat()
	<-done
	if err := context.Cause(ctx); err != nil {
		return checkReport{}, err
	}
	if _, err := renew(ctx); err != nil {
		return checkReport{}, err
	}
	if _, err := w.free(); err != nil {
		return checkReport{}, err
	}
	if err := context.Cause(ctx); err != nil {
		return checkReport{}, err
	}
	if a := report.Assessment; a != nil {
		a.RangeRequests = stats.requests
		a.RangeBytes = stats.bytes
		a.ProbeFallback = stats.fallback
	}
	report.SchemaVersion, report.Instance, report.CheckID = 1, active.Instance, task.Check.ID
	report.AttemptID, report.Revision = task.AttemptID, task.Check.MappingRevision
	report.ToolVersion, report.CompletedMS = canonicalToolVersion(w.c.ToolVersion), time.Now().UnixMilli()
	return report, nil
}

func (w *workArea) inspectPair(ctx context.Context, api *apiClient, dir *os.Root, task lease, source evidence, buffer []byte) (checkReport, error) {
	candidate, err := w.transfer(ctx, api, dir, task, "candidate", task.Candidate, buffer)
	if err != nil {
		return checkReport{}, err
	}
	tools, release, err := w.cpuTools(ctx)
	if err != nil {
		return checkReport{}, err
	}
	defer release()
	stage(ctx, "verify")
	sourceMedia, err := tools.inspect(ctx, dir.Name(), "source.media", task.Source.MediaType)
	failedInput, failureCode := "", deterministicMediaFailure(err)
	var candidateMedia inspection
	switch {
	case failureCode != "":
		failedInput = "source"
	case err == nil:
		candidateMedia, err = tools.inspect(ctx, dir.Name(), "candidate.media", task.Candidate.MediaType)
		if failureCode = deterministicMediaFailure(err); failureCode != "" {
			failedInput = "candidate"
		}
	}
	if err != nil && failureCode == "" {
		return checkReport{}, err
	}
	flags, status := []string{}, "input_check_failed"
	if failedInput == "" {
		flags = append(flags, compareMedia(sourceMedia, candidateMedia)...)
		status = "checked_locally"
	}
	return checkReport{Status: status, Source: inputReport{source, sourceMedia}, Candidate: inputReport{candidate, candidateMedia},
		Observations: flags, FailedInput: failedInput, FailureCode: failureCode}, nil
}

// Detach only the slot pointer. The server will fence the old lease at expiry.
// Partial inputs, receipts, and all NAS files remain untouched.
func (w *workArea) onAdmissionError(checkpoint string, err error) (runResult, error) {
	switch codeOf(err) {
	case "work_disk_space", "workspace_quota":
		if removeErr := w.root.Remove(checkpoint); removeErr != nil {
			return runResult{}, removeErr
		}
	}
	return runResult{}, err
}

func (w *workArea) runOnce(ctx context.Context, api *apiClient) (runResult, error) {
	return w.runSlot(ctx, api, "active.json")
}

func (w *workArea) runSlot(ctx context.Context, api *apiClient, checkpoint string) (runResult, error) {
	// Validate the mounted working directory even when replaying a report.
	if _, err := w.free(); err != nil {
		return runResult{}, err
	}
	instance, err := api.instance(ctx)
	if err != nil {
		return runResult{}, err
	}
	w.board.observedNAS()
	if w.node.managed() {
		if !api.reports {
			return runResult{}, fault("worker_capability_missing")
		}
		copy := *api
		copy.registered = w.node.nodeID()
		if api.renewals != nil {
			renewals := *api.renewals
			renewals.registered = copy.registered
			copy.renewals = &renewals
		}
		api = &copy
	}
	if w.node != nil && w.node.protocol != "legacy" {
		s := w.node.state(time.Now())
		if !api.nodes && s.State != "legacy" {
			return runResult{}, fault("node_protocol_required")
		}
		if api.nodes && s.State == "legacy" {
			return runResult{Status: "waiting", RetryAfter: 5}, nil
		}
	}
	ctx, detach, err := w.node.attach(ctx, instance)
	if err != nil {
		return runResult{}, err
	}
	defer detach()
	var active activeCheck
	found, err := readState(w.root, checkpoint, &active)
	if err != nil {
		return runResult{}, err
	}
	var expires time.Time
	if found {
		if !active.Task.valid() || active.Instance != instance {
			return runResult{}, fault("workspace_instance_mismatch")
		}
		if a := active.Task.Dispatch; a != nil {
			if !w.node.managed() || !w.node.owns(a.NodeID) {
				return runResult{}, fault("node_identity_mismatch")
			}
		}
		traceFrom(ctx).startLease(active.Task)
		var yielding string
		if pending, e := readState(w.root, checkpoint+".yield", &yielding); e != nil {
			return runResult{}, e
		} else if pending && yielding == historyKey(active.Task.Check.ID, active.Task.AttemptID) {
			return w.returnLease(ctx, api, active.Task, checkpoint)
		}
		reportPath := path.Join(active.Task.Check.ID, active.Task.AttemptID, "report.json")
		var report checkReport
		saved, err := readState(w.root, reportPath, &report)
		if err != nil {
			return runResult{}, err
		}
		if saved {
			return w.finish(ctx, api, active, report, checkpoint)
		}
		// A restart may recover a checkpoint before the first heartbeat.
		// Wait for a current grant instead of yielding on a transient gap.
		if w.node.managed() {
			state := w.node.state(time.Now())
			if state.State != "ready" {
				return runResult{Status: "waiting", RetryAfter: 5}, nil
			}
		}
	}
	if !found && checkpoint == "active-2.json" && w.shared == nil {
		// Without an active, explicitly authorized first GPU job the extra
		// consumer stays dormant. No second preview or assessment polls.
		reason := "dualPermission"
		if api.reportBackend {
			reason = "dualPrimary"
			if w.dualNVENC() && w.owner().slots.primaryGPU.Load() {
				reason = w.secondBlock(readAdapters(ctx), availableRAM(), api.filter)
			}
		}
		if reason != "" {
			w.setSecondWait(reason)
			return runResult{Status: "waiting", RetryAfter: 5}, nil
		}
		w.setSecondWait("dualQueue")
		ctx = context.WithValue(ctx, additionalSlot{}, true)
	}
	if !found && w.node != nil {
		if open, _, _ := w.owner().desk.mode(time.Now()); !open {
			return runResult{Status: "waiting", RetryAfter: 5}, nil
		}
		s := w.node.state(time.Now())
		if s.Mode == "paused" || s.State != "ready" && s.State != "legacy" {
			return runResult{Status: "waiting", RetryAfter: 5}, nil
		}
		var cpu *float64
		if w.c.local != nil && w.c.local.MaxLoad > 0 {
			cpu = w.owner().samples.sample(ctx).CPU
		}
		if w.newWorkBlock(time.Now(), cpu) != "" {
			if secondEncode(ctx) {
				w.setSecondWait("dualPolicy")
			}
			return runResult{Status: "waiting", RetryAfter: 5}, nil
		}
		if err := w.checkLocalBudget(); err != nil {
			return runResult{}, err
		}
	}
	if err := w.sweepCache(ctx, instance, time.Now()); err != nil {
		return runResult{}, err
	}
	used, err := w.used()
	if err != nil {
		if found {
			return w.onAdmissionError(checkpoint, err)
		}
		return runResult{}, err
	}
	w.board.observedSize(used)
	if !found {
		budget, err := w.workBudget(used)
		if err != nil {
			return runResult{}, err
		}
		if budget == 0 {
			if secondEncode(ctx) {
				w.setSecondWait("dualDisk")
			}
			if err := w.reserve(taskOverhead+1, used); err != nil {
				return runResult{}, err
			}
			// Capacity is reserved for another local slot.
			return runResult{Status: "no_task", RetryAfter: 5}, nil
		}
		task, deadline, retry, err := w.claim(ctx, api, budget)
		if err != nil {
			if secondEncode(ctx) {
				w.setSecondWait("dualServer")
			}
			return runResult{}, err
		}
		if task.Check.ID == "" {
			// Either slot may use an idle interval, but allow a single image
			// consumer (including long-poll) per worker.
			if !secondEncode(ctx) && w.canPollImages() && budget > imageOutputReserve && (w.accepts("preview") || w.accepts("heif") && w.heifEnabled()) && w.owner().imageMu.TryLock() {
				completed, err := w.runGalleryImage(ctx, api, used, budget-imageOutputReserve)
				w.owner().imageMu.Unlock()
				if err != nil {
					return runResult{}, err
				}
				if completed {
					return runResult{Status: "gallery_image_recorded"}, nil
				}
				if w.c.GalleryWaitSeconds > 0 {
					retry = min(retry, time.Second)
				}
			}
			return runResult{Status: "no_task", RetryAfter: int(retry.Seconds())}, nil
		}
		traceFrom(ctx).startLease(task)
		if err := w.admit(task, true); err != nil {
			return runResult{}, w.decline(ctx, api, task, err)
		}
		var old checkReport
		previous, err := readState(w.root, path.Join(task.Check.ID, "latest-report.json"), &old)
		if err != nil {
			return runResult{}, err
		}
		if !api.reports && previous && old.Instance == instance && old.CheckID == task.Check.ID && old.Revision == task.Check.MappingRevision {
			return runResult{Status: "local_report_saved", CheckID: task.Check.ID}, nil
		}
		expires = deadline
		active = activeCheck{instance, task}
		if err := writeState(w.root, checkpoint, active); err != nil {
			return runResult{}, err
		}
	}
	dir, err := w.attempt(active.Task)
	if err != nil {
		return runResult{}, err
	}
	defer dir.Close()
	if err := w.reserveInputs(dir, active.Task, used); err != nil {
		return w.onAdmissionError(checkpoint, err)
	}
	release, err := w.reserveTask(active.Task, used)
	if err != nil {
		return w.onAdmissionError(checkpoint, err)
	}
	defer release()
	// Recheck before renewing. An unsupported profile or exhausted memory
	// must not leave a recovering slot renewing indefinitely.
	if err := w.admit(active.Task, false); err != nil {
		result := w.decline(ctx, api, active.Task, err)
		if codeOf(result) == "yield_unconfirmed" {
			return runResult{}, result
		}
		if rm := w.root.Remove(checkpoint); rm != nil {
			return runResult{}, rm
		}
		return runResult{}, result
	}
	if found {
		expires, err = api.renew(ctx, active.Task)
		if err != nil && isUnrecoverableInputError(err) {
			if rm := w.root.Remove(checkpoint); rm != nil && !errors.Is(rm, os.ErrNotExist) {
				return runResult{}, rm
			}
			if codeOf(err) == "media_check_lease_lost" {
				return runResult{Status: "previous_attempt_expired", CheckID: active.Task.Check.ID}, nil
			}
			return runResult{}, err
		}
		if err != nil {
			return runResult{}, err
		}
	}
	ctx = w.assignBackend(ctx, api, active.Task)
	if checkpoint == "active.json" && w.dualNVENC() && active.Task.encoding() && w.gpuAllowed(ctx, "nvenc") && active.Task.Dispatch.Profile.Settings.Encoder == "libx264" {
		ctx = context.WithValue(ctx, primaryTrial{}, &w.owner().slots)
	}
	inspect, stopWork := context.WithCancelCause(ctx)
	trace := traceFrom(ctx)
	if trace != nil && w.owner().desk != nil && w.node.managed() && active.Task.Dispatch != nil {
		trace.update(func(a *activity) { trace.stopWork = stopWork; a.CanYield = true })
	}
	report, err := w.inspectCheck(inspect, api, active, dir, expires)
	sealYield(inspect)
	requested := codeOf(context.Cause(inspect)) == "user_paused"
	stopWork(nil)
	if requested {
		return w.returnLease(ctx, api, active.Task, checkpoint)
	}

	if err != nil {
		if isUnrecoverableInputError(err) {
			if codeOf(err) != "media_check_lease_lost" {
				// 尽力向支持运行中 yield 的服务端主动归还租约；若服务端尚未放开运行中 yield，仍必须清理本地 active.json 释放执行槽。
				_ = w.decline(ctx, api, active.Task, err)
			}
			if rm := w.root.Remove(checkpoint); rm != nil && !errors.Is(rm, os.ErrNotExist) {
				return runResult{}, rm
			}
			return runResult{}, err
		}
		return w.onAdmissionError(checkpoint, err)
	}
	if err := writeState(dir, "report.json", report); err != nil {
		return runResult{}, err
	}
	return w.finish(ctx, api, active, report, checkpoint)
}

// isUnrecoverableInputError 判断错误是否属于无法通过原地重试恢复的输入/租约失效（避免无限续租死锁单槽）。
func isUnrecoverableInputError(err error) bool {
	switch codeOf(err) {
	case "source_changed", "not_found", "precondition_failed", "media_check_lease_lost":
		return true
	default:
		return false
	}
}
