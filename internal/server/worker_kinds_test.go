package server

import (
	"encoding/json"
	"github.com/a01lu01/nas-file-manager-server/internal/store"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWorkerRequestedKinds(t *testing.T) {
	for _, tt := range []struct {
		headers     []string
		valid, auto bool
	}{
		{nil, true, true}, {[]string{""}, false, false}, {[]string{"heif,unknown"}, false, false}, {[]string{"verification,verification"}, false, false}, {[]string{"encoding", "preview"}, false, false}, {[]string{"automatic_encoding"}, true, false}, {[]string{"assessment, automatic_encoding"}, true, true},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", nil)
		for _, v := range tt.headers {
			r.Header.Add("X-NFM-Task-Kinds", v)
		}
		k, ok := readWorkerKinds(w, r)
		if ok != tt.valid || !ok && w.Code != 400 || ok && k.allows(nodeGrant{}, "automatic_encoding") != tt.auto {
			t.Fatalf("%v => %v %d", tt, k, w.Code)
		}
		if ok && k.allows(nodeGrant{policy: nodePolicy{ID: "n", Allow: []string{"automatic_encoding"}}}, "automatic_encoding") {
			t.Fatal("assessment grant bypass")
		}
	}
}

func TestWorkerImageFilterAndNumber(t *testing.T) {
	for _, variant := range []string{"cover", store.HEIFExport} {
		t.Run(variant, func(t *testing.T) {
			f, h, _ := nodeFixture(t)
			h.HEIF = true
			var reply nodeReply
			if err := json.Unmarshal(nodeCall(t, f, nodeURL, f.workerKey, h, 200, nil), &reply); err != nil {
				t.Fatal(err)
			}
			headers := map[string]string{"X-NFM-Node-ID": reply.NodeID, "X-NFM-Work-Bytes": "100000"}
			d, err := f.app.store.QueueGalleryDerivative(t.Context(), store.GalleryDerivative{ID: store.ID(), RootID: "test", Owner: "admin", Path: "test.heic", Variant: variant, Size: 100}, time.Now().UnixMilli())
			if err != nil || d.TaskNumber == "" {
				t.Fatal(err)
			}
			claim := func(k, q string, want int) []byte {
				t.Helper()
				headers["X-NFM-Task-Kinds"] = k
				code, b, _ := f.request("POST", "/api/v1/media-worker/gallery-images/claim?heif="+q, f.workerKey, "", headers)
				if code != want {
					t.Fatalf("%s expected %d got %d %s", k, want, code, b)
				}
				return b
			}
			claim("heif,", "1", 400)
			if variant == "cover" {
				claim("heif", "1", 204)
			} else {
				claim("preview", "1", 204)
				claim("heif", "0", 204)
			}
			body := claim("preview,heif", "1", 200)
			var view struct {
				ID     string
				Number string `json:"task_number"`
			}
			if json.Unmarshal(body, &view) != nil || view.ID != d.ID || view.Number != d.TaskNumber {
				t.Fatal(string(body))
			}
		})
	}
}
