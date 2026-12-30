package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"testing"
)

func TestOAAttachmentHistory(t *testing.T) {
	f := withDirect(t)
	api := func(method, p, body string, want int) []byte {
		t.Helper()
		st, b, _ := f.request(method, "/api/v1/"+p, f.key, body, map[string]string{"Idempotency-Key": "restore-version-1"})
		if st != want {
			t.Fatalf("status %s %d: %s", p, st, b)
		}
		return b
	}
	history := "oa/attachments/report/versions"
	first := intakeSample()
	var next bytes.Buffer
	png.Encode(&next, image.NewRGBA(image.Rect(0, 0, 4, 6)))
	for i, data := range []string{first, next.String(), "invalid"} {
		payload := fmt.Sprintf(`{"batch_id":"proof","items":[{"item_id":"p%d","attachment_id":"report","root_id":"test","path":"report.png","size_bytes":%d,"max_size_bytes":1024,"validate_content":true,"mode":"resumable","commit_mode":"manual","allowed_mime_types":["image/png"]}]}`, i, len(data))
		var resp struct{ Items []struct{ ID string } }
		if json.Unmarshal(api("POST", "oa/uploads", payload, 200), &resp) != nil || len(resp.Items) != 1 || resp.Items[0].ID == "" {
			t.Fatal("registration")
		}
		item := "uploads/" + resp.Items[0].ID
		if i == 2 {
			api("PUT", item+"/content?offset=0", data, 422)
			break
		}
		api("PUT", item+"/content?offset=0", data, 200)
		api("POST", item+"/complete", "", 200)
		api("POST", item+"/complete", "", 200)
	}
	if bytes.Count(api("GET", history, "", 200), []byte(`"number":`)) != 2 {
		t.Fatal("failed submission created history")
	}
	if string(api("GET", history+"/1/content", "", 200)) != first || string(api("GET", history+"/2/content", "", 200)) != next.String() {
		t.Fatal("wrong contents")
	}
	for range 2 {
		api("POST", history+"/1/restore", "", 200)
	}
	raw := api("GET", history, "", 200)
	if !bytes.Contains(raw, []byte(`"restored_from":1`)) || bytes.Count(raw, []byte(`"number":`)) != 3 || bytes.Count(raw, []byte(`"current":true`)) != 1 || string(api("GET", history+"/3/content", "", 200)) != first {
		t.Fatal(string(raw))
	}
	f.cfg.Principals[0].Grants[0].Permissions = []string{"upload", "read"}
	f.app.setCredentials(f.cfg.Principals)
	api("GET", history+"/1/content", "", 403)
	if bytes.Contains(api("GET", history, "", 200), []byte("report.png")) {
		t.Fatal("revoked path disclosed")
	}
}
