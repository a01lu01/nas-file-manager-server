package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExecutionReportNegotiation(t *testing.T) {
	for _, tc := range []struct {
		name              string
		advertised, bound bool
		videotoolbox      bool
		actual, want      string
	}{
		{"old-server", false, true, false, "cpu", ""},
		{"not-managed", true, false, false, "cpu", ""},
		{"fallback", true, true, false, "cpu", "cpu"},
		{"gpu", true, true, false, "nvdec-nvenc", "nvdec-nvenc"},
		{"amf", true, true, false, "amf", "amf"},
		{"qsv", true, true, false, "qsv", "qsv"},
		{"videotoolbox-old-server", true, true, false, "videotoolbox", ""},
		{"videotoolbox-supported", true, true, true, "videotoolbox", "videotoolbox"},
		{"unrecognized", true, true, false, "other", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == apiPrefix+"/capabilities" {
					caps := []string{"media.verification.worker", "media.verification.report", nodeCapability}
					if tc.advertised {
						caps = append(caps, "media.worker.execution.v1")
					}
					if tc.videotoolbox {
						caps = append(caps, videoToolboxCapability)
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"api_version": 1, "instance_id": strings.Repeat("a", 32), "capabilities": caps})
					return
				}
				var body struct {
					Report map[string]any `json:"report"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				got, ok := body.Report["execution_backend"]
				if ok != (tc.want != "") || ok && got != tc.want {
					t.Errorf("backend = %v, want %q", got, tc.want)
				}
				_, _ = io.WriteString(w, `{"id":"job","state":"reported","mapping_revision":1,"report":{"outcome":"decoded"}}`)
			}))
			defer srv.Close()
			c := &apiClient{base: srv.URL, http: srv.Client()}
			if _, err := c.instance(t.Context()); err != nil {
				t.Fatal(err)
			}
			if tc.bound {
				c.registered = strings.Repeat("b", 32)
			}
			if _, err := c.submitReport(t.Context(), checkReport{CheckID: "job", Revision: 1, Execution: encodeExecution{Backend: tc.actual}}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
