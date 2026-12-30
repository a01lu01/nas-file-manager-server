package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func withDirect(t *testing.T) *fixture {
	f := newFixture(t)
	f.cfg.Principals[0].Grants[0].Permissions = append(f.cfg.Principals[0].Grants[0].Permissions, "oa_direct", "oa_files")
	f.app.setCredentials(f.cfg.Principals)
	return f
}
func intakeSample() string {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 3)))
	return b.String()
}
func TestIntakeMatrix(t *testing.T) {
	for _, mode := range []string{"single", "resumable"} {
		for _, commit := range []string{"auto", "manual"} {
			for _, method := range []string{"header", "url"} {
				t.Run(strings.Join([]string{mode, commit, method}, "-"), func(t *testing.T) {
					f := withDirect(t)
					req := func(m, p, k, b string, status int, h map[string]string) []byte {
						t.Helper()
						s, body, _ := f.request(m, "/api/v1/"+p, k, b, h)
						if s != status {
							t.Fatalf("%s: %d want %d: %.240s", m, s, status, body)
						}
						return body
					}
					data := intakeSample()
					payload := fmt.Sprintf(`{"batch_id":"batch","items":[{"item_id":"test","root_id":"test","path":"会议.png","size_bytes":%d,"max_size_bytes":10485760,"validate_content":true,"mode":"%s","commit_mode":"%s","allowed_mime_types":["image/png"]},{"item_id":"denied","root_id":"other","path":"bad.jpg","size_bytes":8,"max_size_bytes":9,"mode":"single","commit_mode":"auto","allowed_mime_types":["image/jpeg"],"validate_content":true}]}`, len(data), mode, commit)
					var group struct{ Items []map[string]any }
					raw := req("POST", "oa/uploads", f.key, payload, 200, nil)
					if json.Unmarshal(raw, &group) != nil || len(group.Items) != 2 || group.Items[0]["state"] != "registered" || group.Items[1]["error_code"] != "permission_denied" || bytes.Contains(raw, []byte(".nfm-internal")) {
						t.Fatal(string(raw))
					}
					id := group.Items[0]["id"].(string)
					if !bytes.Contains(req("POST", "oa/uploads", f.key, payload, 200, nil), []byte(id)) {
						t.Fatal("retry created new upload")
					}
					ticket := func() (string, string, string) {
						var ticket struct{ Token, ID, Endpoint string }
						b := req("POST", "transfer-tickets", f.key, `{"purpose":"upload","upload_id":"`+id+`","delivery":"`+method+`"}`, 201, nil)
						if json.Unmarshal(b, &ticket) != nil || ticket.ID == "" || (ticket.Token == "") != (method == "url") {
							t.Fatal("ticket")
						}
						return ticket.Endpoint, ticket.Token, ticket.ID
					}
					url, tok, tid := ticket()
					req("POST", url, tok, "", 403, nil)
					if mode == "single" {
						var b bytes.Buffer
						mp := multipart.NewWriter(&b)
						fw, _ := mp.CreateFormFile("file", "do-not-use.txt")
						fw.Write([]byte(data))
						mp.Close()
						req("POST", url, tok, b.String(), 200, map[string]string{"Content-Type": mp.FormDataContentType()})
					} else {
						req("PUT", url+"?offset=0", tok, data[:7], 200, nil)
						req("DELETE", "transfer-tickets/"+tid, f.key, "", 200, nil)
						req("PUT", url+"?offset=7", tok, data[7:], 401, nil)
						url, tok, _ = ticket()
						req("PUT", url+"?offset=0", tok, data[7:], 409, nil)
						req("PUT", url+"?offset=7", tok, data[7:], 200, nil)
					}
					if commit == "manual" {
						if _, e := os.Stat(filepath.Join(f.root, "会议.png")); !os.IsNotExist(e) {
							t.Fatal("premature publication")
						}
						b := req("GET", "uploads/"+id, f.key, "", 200, nil)
						if !bytes.Contains(b, []byte(`"state":"ready"`)) {
							t.Fatal(string(b))
						}
						req("POST", url, tok, "", 403, nil)
						req("POST", "uploads/"+id+"/complete", f.key, "", 200, nil)
					}
					b := req("POST", "uploads/"+id+"/complete", f.key, "", 200, nil)
					if !bytes.Contains(b, []byte(`"state":"completed"`)) || !bytes.Contains(b, []byte(`"version":`)) {
						t.Fatal(string(b))
					}
					if b, err := os.ReadFile(filepath.Join(f.root, "会议.png")); err != nil || string(b) != data {
						t.Fatal("corrupt result", err)
					}
					var res struct {
						Items []struct{ Endpoint, Token string }
					}
					b = req("POST", "transfer-tickets/batch", f.key, `{"items":[{"root_id":"test","path":"会议.png","purpose":"preview","variant":"screen","delivery":"`+method+`"}]}`, 200, nil)
					if json.Unmarshal(b, &res) != nil || len(res.Items) != 1 || res.Items[0].Endpoint == "" {
						t.Fatal("preview unavailable")
					}
					preview := res.Items[0]
					if !bytes.HasPrefix(req("GET", preview.Endpoint, preview.Token, "", 200, nil), []byte{255, 216}) {
						t.Fatal("no JPEG")
					}
				})
			}
		}
	}
}
func TestIntakeExpiryAndContent(t *testing.T) {
	f := withDirect(t)
	for i, op := range []string{"expire", "failed", "cancel"} {
		payload := fmt.Sprintf(`{"batch_id":"b","items":[{"item_id":"file%d","root_id":"test","path":"test.jpg","size_bytes":4,"max_size_bytes":1024,"validate_content":true,"mode":"resumable","commit_mode":"manual","allowed_mime_types":["image/jpeg"]}]}`, i)
		_, b, _ := f.request("POST", "/api/v1/oa/uploads", f.key, payload, nil)
		var out struct{ Items []struct{ ID string } }
		if json.Unmarshal(b, &out) != nil || len(out.Items) != 1 {
			t.Fatal(string(b))
		}
		id := out.Items[0].ID
		switch op {
		case "expire":
			f.app.sweepIntakes(context.Background(), time.Now().UnixMilli()+2*dayMS)
		case "failed":
			st, _, _ := f.request("PUT", "/api/v1/uploads/"+id+"/content?offset=0", f.key, "fake", nil)
			if st != 422 {
				t.Fatal(st)
			}
		case "cancel":
			f.request("POST", "/api/v1/uploads/"+id+"/cancel", f.key, "", nil)
		}
		u, e := f.app.store.GetUpload(context.Background(), id, "oa")
		if e != nil || u.Policy.Cleanup != "completed" || u.State == "ready" {
			t.Fatal(u, e)
		}
		if _, e = os.Stat(filepath.Join(f.root, u.TempPath)); !os.IsNotExist(e) {
			t.Fatal("private file remains")
		}
	}
}
func TestOfficeIntakeBudget(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	total := 0
	for k, v := range map[string]string{"[Content_Types].xml": `<Types><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`, "_rels/.rels": `<Relationships><Relationship Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`, "word/document.xml": "<document/>", "media/blob": strings.Repeat("x", 64000)} {
		w, _ := z.Create(k)
		w.Write([]byte(v))
		total += len(v)
	}
	z.Close()
	for _, tc := range []struct {
		name  string
		limit int
		want  string
	}{{"file.docx", total, ""}, {"file.docx", total - 1, "expanded_size_exceeded"}, {"file.xlsx", total, "invalid_document_structure"}} {
		if code := validateOfficeArchive(context.Background(), bytes.NewReader(b.Bytes()), int64(b.Len()), tc.name, int64(tc.limit)); code != tc.want {
			t.Fatal(code)
		}
	}
}

func TestIntakeMaintenanceRecoversInterruptedWrites(t *testing.T) {
	f := withDirect(t)
	data := intakeSample()
	for i, mode := range []string{"resumable", "single"} {
		payload := fmt.Sprintf(`{"batch_id":"recovery","items":[{"item_id":"file%d","root_id":"test","path":"file.png","size_bytes":%d,"max_size_bytes":1024,"validate_content":true,"mode":"%s","commit_mode":"manual","allowed_mime_types":["image/png"]}]}`, i, len(data), mode)
		_, b, _ := f.request("POST", "/api/v1/oa/uploads", f.key, payload, nil)
		var out struct{ Items []struct{ ID string } }
		if json.Unmarshal(b, &out) != nil || len(out.Items) != 1 {
			t.Fatal(string(b))
		}
		id := out.Items[0].ID
		ctx := context.Background()
		u, e := f.app.store.GetUpload(ctx, id, "oa")
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(f.root, u.TempPath), []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
		f.app.sweepIntakes(ctx, time.Now().Add(2*time.Minute).UnixMilli())
		u, e = f.app.store.GetUpload(ctx, id, "oa")
		if e != nil || mode == "resumable" && u.State != "ready" || mode == "single" && u.State != "failed" {
			t.Fatal(e, u.State)
		}
	}
}

// The page and the file share one revocation boundary. A deployment under
// a reverse proxy must not lose the prefix or forward an application key.
func TestOAOfficePreviewPageAndRevocation(t *testing.T) {
	f := withDirect(t)
	const host = "https://preview.example.org/nfm-dev/"
	const origin = "https://oa.example.org"
	f.app.config.PublicURL = host
	for _, suffix := range []string{"doc", "docx", "xls", "xlsx", "ppt", "pptx"} {
		name := "演示+文档." + suffix
		content := "preview fixture " + suffix
		if err := os.WriteFile(filepath.Join(f.root, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		for _, delivery := range []string{"header", "url"} {
			body, _ := json.Marshal(map[string]string{"purpose": "preview", "root_id": "test", "path": name, "origin": origin, "delivery": delivery})
			status, b, _ := f.request("POST", "/api/v1/transfer-tickets", f.key, string(body), nil)
			var v struct {
				ID, Endpoint, Token string
				Page                string `json:"preview_url"`
			}
			if status != 201 || json.Unmarshal(b, &v) != nil || !strings.HasPrefix(v.Page, host+"office-preview.html#") || strings.Contains(v.Page, f.key) {
				t.Fatalf("%s %s ticket status %d", suffix, delivery, status)
			}
			_, frag, _ := strings.Cut(v.Page, "#")
			q, e := url.ParseQuery(frag)
			if e != nil || q.Get("name") != name || !strings.HasPrefix(q.Get("source"), "api/v1/direct/"+v.ID+".") {
				t.Fatal("incorrect page source")
			}
			src := "/" + q.Get("source")
			if st, data, _ := f.request("GET", src, "", "", nil); st != 200 || string(data) != content {
				t.Fatalf("page source %s %d", suffix, st)
			}
			direct := "/api/v1/" + v.Endpoint
			if st, _, hdr := f.request("OPTIONS", direct, "", "", map[string]string{"Origin": origin, "Access-Control-Request-Method": "GET"}); st != 204 || hdr.Get("Access-Control-Allow-Origin") != origin {
				t.Fatalf("preflight %d", st)
			}
			if st, _, _ := f.request("GET", direct, v.Token, "", map[string]string{"Origin": "https://other.example.org"}); st != 403 {
				t.Fatalf("different origin %d", st)
			}
			if st, data, _ := f.request("GET", direct, v.Token, "", map[string]string{"Origin": origin, "Range": "bytes=0-2"}); st != 206 || string(data) != "pre" {
				t.Fatalf("range %d", st)
			}
			if st, _, _ := f.request("DELETE", "/api/v1/transfer-tickets/"+v.ID, f.key, "", nil); st != 200 {
				t.Fatalf("revoke %d", st)
			}
			if st, _, _ := f.request("GET", src, "", "", nil); st != 401 {
				t.Fatal("page continued after revocation")
			}
		}
	}
}
