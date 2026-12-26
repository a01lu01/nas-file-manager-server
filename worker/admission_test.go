package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

func recordingAPI(t *testing.T, a activeCheck, handle func(http.ResponseWriter, *http.Request)) *apiClient {
	return testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/capabilities") {
			fmt.Fprintf(w, `{"api_version":1,"instance_id":%q,"capabilities":["media.verification.worker","media.verification.report"]}`, a.Instance)
			return
		}
		handle(w, r)
	})
}

func TestOversizedCheckpointFreesSlotWithoutRenewal(t *testing.T) {
	task := sampleLease()
	task.Source.Bytes = 10 << 20
	work, dir := testWork(t, task)
	work.c.Quota = 8 << 20
	active := activeCheck{strings.Repeat("a", 32), task}
	if err := writeState(work.root, "active.json", active); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile("source.part", []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	api := recordingAPI(t, active, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/claim") {
			t.Errorf("should not renew blocked lease: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if _, err := work.runOnce(t.Context(), api); codeOf(err) != "workspace_quota" {
		t.Fatal(err)
	}
	if _, err := work.root.Stat("active.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("slot still active", err)
	}
	if data, err := dir.ReadFile("source.part"); err != nil || string(data) != "partial" {
		t.Fatal("unconfirmed input lost", err)
	}
	if res, err := work.runOnce(t.Context(), api); err != nil || res.Status != "no_task" {
		t.Fatal(res, err)
	}
}

func TestResumeReleasesOnlyInvalidAttempts(t *testing.T) {
	for _, tc := range []struct {
		code   string
		status int
		keep   bool
	}{
		{"source_changed", http.StatusConflict, false},
		{"not_found", http.StatusNotFound, false},
		{"precondition_failed", http.StatusPreconditionFailed, false},
		{"timeout", http.StatusGatewayTimeout, true},
	} {
		t.Run(tc.code, func(t *testing.T) {
			task := sampleLease()
			work, dir := testWork(t, task)
			work.c.Quota = 16 << 20
			active := activeCheck{testInstance, task}
			if err := writeState(work.root, "active.json", active); err != nil {
				t.Fatal(err)
			}
			if err := dir.WriteFile("source.part", []byte("partial"), 0600); err != nil {
				t.Fatal(err)
			}
			api := recordingAPI(t, active, func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/renew") {
					t.Errorf("unexpected request %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"error":{"code":%q}}`, tc.code)
			})
			if _, err := work.runOnce(t.Context(), api); codeOf(err) != tc.code {
				t.Fatalf("renew error = %v, want %s", err, tc.code)
			}
			var saved activeCheck
			found, err := readState(work.root, "active.json", &saved)
			if err != nil || found != tc.keep || found && saved.Task.AttemptID != task.AttemptID {
				t.Fatalf("checkpoint found=%t, attempt=%q, err=%v", found, saved.Task.AttemptID, err)
			}
			if data, err := dir.ReadFile("source.part"); err != nil || string(data) != "partial" {
				t.Fatal("partial input changed", err)
			}
		})
	}
}

func TestSavedReportPrecedesQuotaAndRetention(t *testing.T) {
	for _, kind := range []string{"verification", "encoding"} {
		t.Run(kind, func(t *testing.T) {
			task := sampleLease()
			candidate := "candidate.media"
			if kind == "encoding" {
				candidate = "candidate.mp4"
				task.Check.Kind = kind
				task.Candidate = inputDescriptor{}
				task.Check.Profile = profileReference{Name: "trial-avc", Revision: strings.Repeat("a", 64)}
			}
			w, dir := testWork(t, task)
			w.c.CacheHours = 24
			active := activeCheck{strings.Repeat("d", 32), task}
			if err := writeState(w.root, "active.json", active); err != nil {
				t.Fatal(err)
			}
			makeInput := func(name string, size int64) inputReport {
				if err := dir.WriteFile(name, make([]byte, size), 0600); err != nil {
					t.Fatal(err)
				}
				digest := strings.Repeat("c", 64)
				return inputReport{Bytes: evidence{Bytes: size, TransferSHA256: digest, DiskSHA256: digest}}
			}
			r := checkReport{SchemaVersion: 1, Status: "checked_locally", Instance: active.Instance, CheckID: task.Check.ID, AttemptID: task.AttemptID, Revision: task.Check.MappingRevision, Source: makeInput("source.media", 8), Candidate: makeInput(candidate, 4)}
			if err := writeState(dir, "report.json", r); err != nil {
				t.Fatal(err)
			}
			if err := dir.WriteFile("note.bin", []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			used, err := w.used()
			if err != nil {
				t.Fatal(err)
			}
			w.c.Quota = used
			api := recordingAPI(t, active, func(resp http.ResponseWriter, req *http.Request) {
				if !strings.HasSuffix(req.URL.Path, "/report") {
					t.Errorf("unexpected %s", req.URL.Path)
				}
				fmt.Fprintf(resp, `{"id":%q,"mapping_revision":%d,"state":"reported","report":{"outcome":"decoded"}}`, r.CheckID, r.Revision)
			})
			res, err := w.runOnce(t.Context(), api)
			if err != nil || res.Status != "report_recorded" {
				t.Fatal(res, err)
			}
			sweep := func(hours int, instance string) {
				t.Helper()
				if e := w.sweepCache(t.Context(), instance, time.Now().Add(time.Duration(hours)*time.Hour)); e != nil {
					t.Fatal(e)
				}
			}
			sweep(23, active.Instance)
			if err := writeState(w.root, "active-2.json", active); err != nil {
				t.Fatal(err)
			}
			sweep(25, active.Instance)
			if err := w.root.Remove("active-2.json"); err != nil {
				t.Fatal(err)
			}
			sweep(26, strings.Repeat("f", 32))
			if _, err := dir.Stat("source.media"); err != nil {
				t.Fatal("premature removal", err)
			}
			sweep(27, active.Instance)
			for _, file := range []string{"source.media", candidate, cacheReceiptName} {
				if _, err := dir.Stat(file); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("%s retained: %v", file, err)
				}
			}
			for _, file := range []string{"report.json", "note.bin"} {
				if _, err := dir.Stat(file); err != nil {
					t.Fatal(file, err)
				}
			}
		})
	}
}

func TestCompletedCacheKeepsChangedFiles(t *testing.T) {
	task := sampleLease()
	w, dir := testWork(t, task)
	w.c.CacheHours = 1
	active := activeCheck{strings.Repeat("c", 32), task}
	digest := strings.Repeat("f", 64)
	input := inputReport{Bytes: evidence{Bytes: 4, DiskSHA256: digest, TransferSHA256: digest}}
	for _, name := range []string{"source.media", "candidate.media"} {
		if err := dir.WriteFile(name, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := checkReport{CheckID: task.Check.ID, AttemptID: task.AttemptID, Source: input, Candidate: input}
	if err := w.recordCacheReceipt(active, r); err != nil {
		t.Fatal(err)
	}
	if _, err := dir.Stat(cacheReceiptName); err != nil {
		t.Fatal(err)
	}
	if err := dir.WriteFile("candidate.media", []byte("updated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.sweepCache(t.Context(), active.Instance, time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if data, err := dir.ReadFile("candidate.media"); err != nil || string(data) != "updated" {
		t.Fatal("changed file not protected", err)
	}
	if _, err := dir.Stat("source.media"); err != nil {
		t.Fatal("partial cleanup on mismatch", err)
	}
}

func TestBudgetRespectsOtherSlot(t *testing.T) {
	task := sampleLease()
	w, dir := testWork(t, task)
	w.c.Quota = 12 << 20
	if err := dir.WriteFile("source.media", make([]byte, 32), 0600); err != nil {
		t.Fatal(err)
	}
	w.shared = &sharedScheduler{}
	w.slots.reserved = map[string]int64{path.Join(task.Check.ID, task.AttemptID): 2 << 20}
	budget, err := w.workBudget(32)
	if err != nil || budget != 6<<20 {
		t.Fatal(budget, err)
	}
}
