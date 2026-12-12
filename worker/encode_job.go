package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

const encodedCheckState = "encoded.json"

func (w *workArea) inspectEncoding(ctx context.Context, api *apiClient, dir *os.Root, task lease, source evidence, buffer []byte) (checkReport, error) {
	if !api.outputs {
		return checkReport{}, fault("worker_capability_missing")
	}
	profile, err := w.c.selectProfile(task.Check.Profile.Name)
	if err != nil || profile.profileReference != task.Check.Profile {
		return checkReport{}, fault("encoding_profile_changed")
	}
	var encoded trialResult
	saved, err := readState(dir, encodedCheckState, &encoded)
	if err != nil {
		return checkReport{}, err
	}
	if !saved {
		encoded, err = w.encodeClaimedSource(ctx, dir, task, source, profile)
		if err != nil {
			if code := deterministicMediaFailure(err); code != "" {
				return checkReport{Status: "input_check_failed", Source: inputReport{source, encoded.Source}, FailedInput: "source",
					FailureCode: code, Observations: []string{}}, nil
			}
			return checkReport{}, err
		}
		if err := writeState(dir, encodedCheckState, encoded); err != nil {
			return checkReport{}, err
		}
	}
	if encoded.SourceSHA != source.DiskSHA256 || encoded.SourceBytes != source.Bytes || encoded.Profile.profileReference != profile.profileReference ||
		encoded.OutputBytes <= 0 || !hexToken(encoded.OutputSHA, 64) {
		return checkReport{}, fault("checkpoint_invalid")
	}
	stage(ctx, "verify")
	traceFrom(ctx).update(func(a *activity) { a.Execution = encoded.Execution; a.Output = encoded.OutputBytes })
	state := inputState{Bytes: encoded.OutputBytes, SHA256: encoded.OutputSHA}
	if _, err := verifyDisk(ctx, dir, "candidate.mp4", state); err != nil {
		return checkReport{}, err
	}
	file, err := openRegular(dir, "candidate.mp4", os.O_RDONLY)
	if err != nil {
		return checkReport{}, err
	}
	defer file.Close()
	candidate, err := w.uploadAndReadBack(ctx, api, task, file, encoded.OutputBytes, encoded.OutputSHA, buffer)
	if err != nil {
		return checkReport{}, err
	}
	return checkReport{Status: "checked_locally", Source: inputReport{source, encoded.Source},
		Candidate: inputReport{candidate, encoded.Candidate}, Observations: encoded.Observations, Execution: encoded.Execution}, nil
}

func (w *workArea) encodeClaimedSource(ctx context.Context, dir *os.Root, task lease, source evidence, profile selectedProfile) (trialResult, error) {
	target := filepath.Join(dir.Name(), "source.media")
	info, err := dir.Stat("source.media")
	if err != nil || info.Size() != source.Bytes {
		return trialResult{}, fault("local_file_changed")
	}
	// A process interrupted before the encoded receipt may own an incomplete local file.
	// The private attempt directory is locked and the receipt is written before any network upload.
	for _, name := range []string{"candidate.part", "candidate.mp4"} {
		entry, err := dir.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !entry.Mode().IsRegular() || !private(entry, 0o600) {
			return trialResult{}, fault("workspace_unexpected_file")
		}
		if err := dir.Remove(name); err != nil {
			return trialResult{}, err
		}
	}
	used, err := w.used()
	if err != nil {
		return trialResult{}, err
	}
	if source.Bytes > w.c.Quota-(4<<20) {
		return trialResult{}, fault("workspace_quota")
	}
	if err := w.reserve(source.Bytes+(4<<20), used); err != nil {
		return trialResult{}, err
	}
	return w.encodeInto(ctx, dir, target, task.Source.MediaType, info, source.DiskSHA256, profile)
}
