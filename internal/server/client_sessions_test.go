package server

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/nas"
)

func TestServiceIdentityAndNativeSessionPreconditions(t *testing.T) {
	f := newFixture(t)
	status, body, _ := f.request("GET", "/api/v1/service", "", "", nil)
	var info struct {
		InstanceID string `json:"instance_id"`
		Trust      string `json:"trust_required"`
	}
	json.Unmarshal(body, &info)
	if status != 200 || info.InstanceID != f.app.store.InstanceID || info.Trust == "" || strings.Contains(string(body), f.root) {
		t.Fatal(status, string(body))
	}
	f.app.stopJobs()
	f.app.jobWorkers.Wait()
	f.app.nas = nas.New(config.NAS{MaxConnections: 1})
	for _, test := range []struct {
		input   string
		headers map[string]string
		status  int
	}{
		{`{"instance_id":"different","client_id":"native-test","username":"user","password":"secret"}`, map[string]string{"Content-Type": "application/json"}, 412},
		{`{"instance_id":"` + info.InstanceID + `","client_id":"x","username":"user","password":"secret"}`, map[string]string{"Content-Type": "application/json"}, 400},
		{`{}`, map[string]string{"Content-Type": "application/json", "Origin": "https://other.example"}, 403},
	} {
		status, body, _ = f.request("POST", "/api/v1/client-sessions", "", test.input, test.headers)
		if status != test.status || strings.Contains(string(body), "secret") {
			t.Fatal(status, string(body))
		}
	}
	status, _, _ = f.request("GET", "/api/v1/roots", "nfm-session."+strings.Repeat("a", 43), "", map[string]string{"X-NFM-Client": "native-test"})
	if status != 401 {
		t.Fatal("accepted unknown native token", status)
	}
	status, _, _ = f.request("POST", "/api/v1/client-sessions/revoke", f.key, "{}", nil)
	if status != 403 {
		t.Fatal("legacy API key revoked another session", status)
	}
}
