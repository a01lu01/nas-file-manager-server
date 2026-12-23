package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sampleLease() lease {
	var task lease
	task.Check.ID = strings.Repeat("1", 32)
	task.Check.VideoID = strings.Repeat("2", 32)
	task.Check.ReplacementID = strings.Repeat("3", 32)
	task.Check.MappingRevision = 2
	task.Check.State = "leased"
	task.AttemptID = strings.Repeat("a", 32)
	task.RangeLimit = maxRange
	task.Source = inputDescriptor{8, strings.Repeat("e", 64), "video/quicktime"}
	task.Candidate = inputDescriptor{4, strings.Repeat("f", 64), "video/mp4"}
	return task
}

func testAPI(t *testing.T, handler http.HandlerFunc) *apiClient {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	api, err := newAPI(server.URL+"/nfm-dev/", strings.Repeat("k", 43))
	if err != nil {
		t.Fatal(err)
	}
	api.http.Transport = server.Client().Transport
	return api
}

func rangeResponse(w http.ResponseWriter, example inputDescriptor, offset int64, data string) {
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, offset+int64(len(data))-1, example.Bytes))
	w.Header().Set("ETag", fmt.Sprintf("%q", example.Version))
	w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	w.WriteHeader(206)
	fmt.Fprint(w, data)
}

func TestWorkerRequiresScopedCapabilityAndHonorsNoTask(t *testing.T) {
	instance := strings.Repeat("c", 32)
	api := testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("k", 43) {
			t.Error("missing dedicated key")
		}
		switch r.URL.Path {
		case "/nfm-dev/api/v1/capabilities":
			fmt.Fprintf(w, `{"api_version":1,"instance_id":%q,"capabilities":["media.verification.worker"]}`, instance)
		case "/nfm-dev/api/v1/media-checks/claim":
			if r.Header.Get("X-NFM-Work-Bytes") != "1024" {
				t.Error("missing workspace admission limit")
			}
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})
	if got, err := api.instance(t.Context()); got != instance || err != nil {
		t.Fatal(got, err)
	}
	if task, _, retry, err := api.claim(t.Context(), 1024); task.Check.ID != "" || retry != 45*time.Second || err != nil {
		t.Fatal(task, retry, err)
	}
}

func TestWorkerRejectsHTTPRedirectAndOversizeJSON(t *testing.T) {
	var called atomic.Bool
	api := testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/nfm-dev/api/v1/capabilities" {
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
			return
		}
		called.Store(true)
	})
	if _, err := api.instance(t.Context()); codeOf(err) != "server_rejected" || called.Load() {
		t.Fatal(err, called.Load())
	}
	if _, err := newAPI("http://example.test", strings.Repeat("k", 43)); codeOf(err) != "server_url_invalid" {
		t.Fatal(err)
	}
	if err := decodeLimited(strings.NewReader(strings.Repeat(" ", maxJSONBytes+1)), &struct{}{}); codeOf(err) != "response_invalid" {
		t.Fatal(err)
	}
}

func TestLeaseDeadlineUsesServerClock(t *testing.T) {
	serverDate := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	headers := http.Header{"Date": {serverDate.Format(http.TimeFormat)}}
	start := time.Now().Add(-time.Second)
	deadline, err := leaseDeadline(start, headers, serverDate.Add(leaseLength+500*time.Millisecond).UnixMilli(), leaseLength, time.Second)
	if err != nil || deadline.Sub(start) != leaseLength-500*time.Millisecond {
		t.Fatal(deadline, err)
	}
	if _, err := leaseDeadline(start, headers, serverDate.UnixMilli(), leaseLength, time.Second); codeOf(err) != "lease_time_invalid" {
		t.Fatal(err)
	}
	if _, err := leaseDeadline(start, headers, serverDate.Add(leaseLength+2*time.Second).UnixMilli(), leaseLength, time.Second); codeOf(err) != "lease_time_invalid" {
		t.Fatalf("overlong NAS lease status: %v", err)
	}
}

func TestLeaseRevocationStopsActiveWork(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	keepLease(ctx, func(context.Context) (time.Time, error) {
		return time.Time{}, &apiFault{status: 409, code: "media_check_lease_lost"}
	}, time.Now().Add(time.Minute), time.Millisecond, cancel)
	if codeOf(context.Cause(ctx)) != "media_check_lease_lost" {
		t.Fatal(context.Cause(ctx))
	}
}

func TestOrdinaryDirectoryCannotReplaceHDDMount(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux dedicated worker requires a separate mount point")
	}
	mount := t.TempDir()
	if _, err := openWorkArea(settings{Mount: mount, Directory: filepath.Join(mount, "work")}); codeOf(err) != "work_mount_missing" {
		t.Fatal(err)
	}
}

func testWork(t *testing.T, task lease) (*workArea, *os.Root) {
	t.Helper()
	rootPath := t.TempDir()
	info, err := os.Stat(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	work := &workArea{root: root, lock: lock, mount: info, c: settings{Mount: rootPath, Directory: rootPath, Quota: 1 << 20, Rate: 1 << 30}}
	t.Cleanup(work.close)
	dir, err := work.attempt(task)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dir.Close() })
	return work, dir
}

func TestTransferResumesOnlyVerifiedPrefix(t *testing.T) {
	task := sampleLease()
	work, dir := testWork(t, task)
	if err := dir.WriteFile("source.part", []byte("abcdunconfirmed"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := inputState{task.Source.Version, 4, fmt.Sprintf("%x", sha256.Sum256([]byte("abcd")))}
	if err := writeState(dir, "source.transfer.json", state); err != nil {
		t.Fatal(err)
	}
	api := testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=4-7" || r.Header.Get("If-Match") != fmt.Sprintf("%q", task.Source.Version) ||
			r.Header.Get("X-NFM-Media-Attempt") != task.AttemptID {
			t.Error("changed resume identity or offset")
		}
		rangeResponse(w, task.Source, 4, "efgh")
	})
	got, err := work.transfer(t.Context(), api, dir, task, "source", task.Source, make([]byte, 4))
	want := fmt.Sprintf("%x", sha256.Sum256([]byte("abcdefgh")))
	if err != nil || got.Bytes != 8 || got.TransferSHA256 != want || got.DiskSHA256 != want {
		t.Fatal(got, err)
	}
}

func TestCorruptLocalCheckpointDoesNotContinueDownloading(t *testing.T) {
	task := sampleLease()
	work, dir := testWork(t, task)
	if err := dir.WriteFile("source.part", []byte("wrong bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	state := inputState{task.Source.Version, 4, fmt.Sprintf("%x", sha256.Sum256([]byte("abcd")))}
	if err := writeState(dir, "source.transfer.json", state); err != nil {
		t.Fatal(err)
	}
	_, err := work.transfer(t.Context(), nil, dir, task, "source", task.Source, make([]byte, 4))
	if codeOf(err) != "local_digest_mismatch" {
		t.Fatal(err)
	}
}

func TestShortRangeRetriesSameOffset(t *testing.T) {
	task := sampleLease()
	var requests atomic.Int32
	api := testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-3" {
			t.Error("offset advanced after short read")
		}
		if requests.Add(1) == 1 {
			w.Header().Set("Content-Range", "bytes 0-3/8")
			w.Header().Set("ETag", fmt.Sprintf("%q", task.Source.Version))
			w.Header().Set("Content-Length", "4")
			w.WriteHeader(206)
			fmt.Fprint(w, "ab")
			return
		}
		rangeResponse(w, task.Source, 0, "abcd")
	})
	buf := make([]byte, 4)
	if err := api.fetchChunk(t.Context(), task, "source", task.Source, 0, buf); err != nil || string(buf) != "abcd" || requests.Load() != 2 {
		t.Fatal(err, string(buf), requests.Load())
	}
}

func TestChangedRangeVersionIsRejected(t *testing.T) {
	task := sampleLease()
	api := testAPI(t, func(w http.ResponseWriter, r *http.Request) {
		another := task.Source
		another.Version = strings.Repeat("0", 64)
		rangeResponse(w, another, 0, "abcd")
	})
	if err := api.fetchChunk(t.Context(), task, "source", task.Source, 0, make([]byte, 4)); codeOf(err) != "range_metadata_mismatch" {
		t.Fatal(err)
	}
}

func TestScopeAndQuotaForAttempts(t *testing.T) {
	task := sampleLease()
	work, dir := testWork(t, task)
	if err := work.reserveInputs(dir, task, work.c.Quota-11); codeOf(err) != "workspace_quota" {
		t.Fatal(err)
	}
	task.AttemptID = "../another-job"
	if _, err := work.attempt(task); codeOf(err) != "claim_invalid" {
		t.Fatal(err)
	}
}
