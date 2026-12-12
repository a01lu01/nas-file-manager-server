package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestPlacementRetry(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{store: db}
	s.config.MaxQueuedJobs = 100
	auth := requestAuth{}
	auth.principal.ID = "test"
	args := jobRequest{RootID: "test", Source: "folder/course.mov", TargetParent: "folder", TargetName: "course.mp4", SourceVersion: "v1", MediaVersion: "v2"}
	type response struct {
		code int
		job  store.Job
	}
	submit := func(args jobRequest, prior string) response {
		w := httptest.NewRecorder()
		s.submitPlacementJob(w, httptest.NewRequest("POST", "/place", nil), auth, args, "rev", prior)
		var job store.Job
		_ = json.Unmarshal(w.Body.Bytes(), &job)
		return response{w.Code, job}
	}
	for _, state := range []string{"failed", "stopped"} {
		t.Run(state, func(t *testing.T) {
			args.MediaID = store.ID()
			initial := submit(args, "")
			if initial.code != http.StatusAccepted || initial.job.ID == "" {
				t.Fatal(initial)
			}
			prior := initial.job
			if state == "stopped" {
				if _, err := db.Cancel(t.Context(), prior.ID, auth.principal.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				prior.State = "failed"
				prior.ErrorCode = "io_failure"
				prior.Result = json.RawMessage(`{"phase":"copying"}`)
				if err := db.SaveJob(t.Context(), prior); err != nil {
					t.Fatal(err)
				}
			}
			if replay := submit(args, ""); replay.code != http.StatusOK || replay.job.ID != prior.ID || replay.job.State != state {
				t.Fatal(replay)
			}
			invalid := args
			invalid.MediaVersion = "different"
			if out := submit(invalid, prior.ID); out.code != http.StatusConflict {
				t.Fatal(out)
			}
			if state == "stopped" {
				args.TargetParent = "another"
			}
			concurrent := make(chan response, 2)
			for range 2 {
				go func(a jobRequest) { concurrent <- submit(a, prior.ID) }(args)
			}
			first, second := <-concurrent, <-concurrent
			if first.code == http.StatusOK {
				first, second = second, first
			}
			if first.code != http.StatusAccepted || second.code != http.StatusOK || first.job.State != "queued" || first.job.ID == prior.ID || first.job.ID != second.job.ID {
				t.Fatal(first, second)
			}
			latest, err := db.LatestMediaPlacement(t.Context(), auth.principal.ID, args.RootID, args.MediaID)
			if err != nil || latest.ID != first.job.ID {
				t.Fatal(latest, err)
			}
			if out := submit(args, latest.ID); out.code != http.StatusConflict {
				t.Fatal(out)
			}
			latest.State = "failed"
			if err := db.SaveJob(t.Context(), latest); err != nil {
				t.Fatal(err)
			}
			if replay := submit(args, prior.ID); replay.code != http.StatusOK || replay.job.State != "failed" {
				t.Fatal(replay)
			}
			if next := submit(args, latest.ID); next.code != http.StatusAccepted || next.job.ID == latest.ID {
				t.Fatal(next)
			}
			if stale := submit(args, prior.ID); stale.code != http.StatusConflict {
				t.Fatal(stale)
			}
		})
	}
	for _, tc := range []struct {
		state, result string
		bytes         int64
	}{
		{"needs_verification", "{}", 0}, {"partial", "{}", 0}, {"succeeded", "{}", 0},
		{"stopped", `{"phase":"publish_pending"}`, 0}, {"failed", `{"target_path":"output.mp4"}`, 0},
		{"failed", `{"phase":"temporary_cleanup_pending"}`, 0}, {"failed", "{}", 1},
	} {
		args.MediaID = store.ID()
		prior := submit(args, "").job
		prior.State, prior.Result, prior.ConfirmedBytes = tc.state, json.RawMessage(tc.result), tc.bytes
		if err := db.SaveJob(t.Context(), prior); err != nil {
			t.Fatal(err)
		}
		if out := submit(args, prior.ID); out.code != http.StatusConflict {
			t.Fatal(tc, out)
		}
	}
	args.MediaID = store.ID()
	if out := submit(args, store.ID()); out.code != http.StatusConflict {
		t.Fatal(out)
	}
}
