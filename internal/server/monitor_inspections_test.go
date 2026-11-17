package server

import (
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/files"
	"github.com/a01lu01/nas-file-manager-server/internal/media"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
)

func TestInspectionViewRequiresBothCurrentVersions(t *testing.T) {
	item := store.MonitorCandidate{Identity: "local-id", Version: "local", SizeBytes: 100, ModifiedMS: 10, State: "awaiting_verification",
		Inspection: &store.MonitorInspection{LocalVersion: "local", ReadVersion: "read", Revision: media.InspectionRevision, Result: media.Result{Status: "header_recognized"}}}
	local := files.Info{Identity: "local-id", Version: "local", Size: 100, ModifiedMS: 10}
	readable := files.Info{Identity: "read-id", Version: "read", Size: 100, ModifiedMS: 10}
	if currentInspection(item, local, readable) == nil {
		t.Fatal("current inspection hidden")
	}
	for _, change := range []func(*store.MonitorCandidate, *files.Info, *files.Info){
		func(i *store.MonitorCandidate, _ *files.Info, _ *files.Info) { i.State = "writing" },
		func(_ *store.MonitorCandidate, l *files.Info, _ *files.Info) { l.Version = "changed" },
		func(_ *store.MonitorCandidate, _ *files.Info, r *files.Info) { r.Version = "changed" },
		func(_ *store.MonitorCandidate, l *files.Info, _ *files.Info) { l.Identity = "replacement" },
		func(_ *store.MonitorCandidate, _ *files.Info, r *files.Info) { r.Size++ },
		func(_ *store.MonitorCandidate, _ *files.Info, r *files.Info) { r.ModifiedMS++ },
	} {
		i, l, r := item, local, readable
		change(&i, &l, &r)
		if currentInspection(i, l, r) != nil {
			t.Fatal("stale inspection was visible", i, l, r)
		}
	}
}
