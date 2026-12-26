package main

import (
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestClaimScopeIntersectionAndRenewal(t *testing.T) {
	w := policyFixture(t)
	a := w.currentArea()
	a.c.HEIFFmpeg = "/local/ffmpeg"
	p := w.library.list()[0]
	reply := allowedReply(w.node)
	reply.Profiles = []selectedProfile{p}
	reply.Kinds = []string{"assessment", "automatic_encoding", "preview", "encoding"}
	grant := func() {
		t.Helper()
		if err := w.acceptReply(time.Now(), testInstance, reply); err != nil {
			t.Fatal(err)
		}
	}
	grant()
	var mu sync.Mutex
	var requests []string
	api := testAPI(t, func(out http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, r.Header.Get("X-NFM-Task-Kinds"))
		out.WriteHeader(http.StatusNoContent)
	})
	api.filter, api.outputs, api.assessments, api.autoEncodes, api.reports = true, true, true, true, true
	check := func(expected ...string) {
		t.Helper()
		if _, _, _, err := a.requestLease(t.Context(), api, 1<<25); err != nil {
			t.Fatal(err)
		}
		if _, err := a.runGalleryImage(t.Context(), api, 0, 1<<20); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(requests, expected) {
			t.Fatalf("got %q, want %q", requests, expected)
		}
		requests = nil
	}
	check("encoding,assessment,automatic_encoding", "preview")
	a.c.local.Jobs = []string{"assessment", "automatic_encoding", "heif"}
	check("assessment,automatic_encoding")
	reply.Kinds = []string{"automatic_encoding", "heif"}
	grant()
	check("heif")
	if a.accepts("automatic_encoding") {
		t.Fatal("missing assessment grant")
	}
	if err := w.node.change("manual", 1); err != nil {
		t.Fatal(err)
	}
	reply.Kinds = taskKinds
	grant()
	check("heif")
	api.filter = false
	check()
	api.filter = true
	w.node.validUntil = time.Now().Add(-time.Minute)
	check()
	grant()
	a.c.local.Jobs = []string{"encoding", "verification"}
	check("verification,encoding")
	api.outputs = false
	check("verification")
	if err := w.node.change("paused", 2); err != nil {
		t.Fatal(err)
	}
	check()
}
