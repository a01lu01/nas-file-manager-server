// This opt-in NAS check accepts a credential only on stdin and emits stable
// check names and reason codes. It is excluded from the release binary.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/a01lu01/nas-file-manager-server/internal/config"
	"github.com/a01lu01/nas-file-manager-server/internal/server"
)

type inputRequest struct{ Username, Password, Server, Share, Root, UID string }

func run(input inputRequest) map[string]any {
	checks := map[string]any{}
	dir, err := os.MkdirTemp("", "nfm-user-api-")
	if err != nil {
		return map[string]any{"failed": "fixture"}
	}
	defer os.RemoveAll(dir)
	identity := filepath.Join(dir, "identity")
	os.Mkdir(identity, 0700)
	os.WriteFile(filepath.Join(identity, "passwd"), []byte(input.Username+":x:"+input.UID+":100::/:/sbin/nologin\n"), 0600)
	os.WriteFile(filepath.Join(identity, "group"), []byte("users:x:100:\n"), 0600)
	c := config.Config{PublicURL: "http://127.0.0.1", ListenAddress: "127.0.0.1:8787", DataDirectory: filepath.Join(dir, "state"), ConcurrentJobs: 1, MaxQueuedJobs: 100, MaxUploadBytes: 1 << 20, MaxActiveUploads: 10,
		NAS:   &config.NAS{Server: input.Server, IdentityDirectory: identity, SessionMinutes: 5, MaxSessions: 4, MaxConnections: 4, Rules: []config.NASRule{{Users: []string{input.Username}, Grants: []config.Grant{{RootID: "test", Permissions: []string{"list", "read", "upload", "copy", "delete", "jobs"}}}}}},
		Roots: []config.Root{{ID: "test", Backend: "nas_smb", SMB: &config.SMBRoot{Share: input.Share, Prefix: input.Root}}}}
	app, err := server.New(c, "")
	if err != nil {
		return map[string]any{"failed": "server_new", "code": err.Error()}
	}
	defer app.Close()
	httpServer := httptest.NewServer(app)
	defer httpServer.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 35 * time.Second}
	call := func(method, endpoint string, body any) (int, map[string]any) {
		var reader io.Reader
		if body != nil {
			encoded, _ := json.Marshal(body)
			reader = bytes.NewReader(encoded)
		}
		request, _ := http.NewRequest(method, httpServer.URL+endpoint, reader)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-NFM-Request", "1")
		request.Header.Set("Idempotency-Key", fmt.Sprintf("qa-%d", time.Now().UnixNano()))
		response, err := client.Do(request)
		if err != nil {
			return 0, map[string]any{"code": "client_error"}
		}
		defer response.Body.Close()
		var result map[string]any
		json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&result)
		return response.StatusCode, result
	}
	check := func(name string, actual, expected int, body map[string]any) bool {
		checks[name] = map[string]any{"status": actual, "expected": expected, "error": body["error"]}
		return actual == expected
	}
	status, body := call("POST", "/api/v1/session", map[string]string{"username": input.Username, "password": input.Password})
	input.Password = ""
	if !check("login", status, 200, body) {
		return checks
	}
	status, body = call("GET", "/api/v1/files?root=test&path=read-write", nil)
	if !check("list_read_write", status, 200, body) {
		return checks
	}
	status, body = call("GET", "/api/v1/files?root=test&path=denied", nil)
	if !check("denied_directory", status, 403, body) {
		return checks
	}
	name := fmt.Sprintf("web-check-%d", time.Now().UnixNano())
	status, body = call("POST", "/api/v1/directories", map[string]string{"root_id": "test", "path": "read-write/" + name})
	if !check("mkdir", status, 201, body) {
		return checks
	}
	status, body = call("POST", "/api/v1/uploads", map[string]any{"root_id": "test", "path": "read-write/" + name + "/text.txt", "size_bytes": 16})
	if !check("register_upload", status, 201, body) {
		return checks
	}
	id, _ := body["id"].(string)
	raw, _ := http.NewRequest("PUT", httpServer.URL+"/api/v1/uploads/"+id+"/content?offset=0", bytes.NewReader([]byte("NFM upload check")))
	raw.Header.Set("X-NFM-Request", "1")
	response, err := client.Do(raw)
	if err != nil {
		return checks
	}
	var received map[string]any
	json.NewDecoder(response.Body).Decode(&received)
	response.Body.Close()
	if !check("write_chunk", response.StatusCode, 200, received) {
		return checks
	}
	status, body = call("POST", "/api/v1/uploads/"+id+"/complete", map[string]any{})
	if !check("publish_upload", status, 200, body) {
		return checks
	}
	download, _ := http.NewRequest("GET", httpServer.URL+"/api/v1/files/content?root=test&path=read-write/"+name+"/text.txt", nil)
	download.Header.Set("Range", "bytes=4-9")
	response, err = client.Do(download)
	if err != nil {
		return checks
	}
	content, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 206 || string(content) != "upload" {
		checks["range_read"] = "failed"
		return checks
	}
	checks["range_read"] = "passed"
	status, body = call("POST", "/api/v1/uploads", map[string]any{"root_id": "test", "path": "read-write/" + name + "/cancel-me.txt", "size_bytes": 1})
	if !check("register_cancel_upload", status, 201, body) {
		return checks
	}
	cancelID := body["id"].(string)
	status, body = call("POST", "/api/v1/uploads/"+cancelID+"/cancel", map[string]any{})
	if !check("cancel_owned_upload", status, 200, body) {
		return checks
	}

	_, sourceFile := call("GET", "/api/v1/files/stat?root=test&path=read-write/"+name+"/text.txt", nil)
	sourceVersion := sourceFile["version"]
	status, body = call("POST", "/api/v1/file-copies", map[string]any{"root_id": "test", "source_path": "read-write/" + name + "/text.txt", "source_version": sourceVersion, "target_parent": "read-write/" + name, "target_name": "text.txt"})
	if !check("copy_existing_target_submit", status, 202, body) {
		return checks
	}
	copyID := body["id"].(string)
	for range 100 {
		time.Sleep(50 * time.Millisecond)
		_, body = call("GET", "/api/v1/jobs/"+copyID, nil)
		if body["state"] != "running" && body["state"] != "queued" {
			break
		}
	}
	result, _ := body["result"].(map[string]any)
	if body["state"] != "succeeded" || result["target_path"] != "read-write/"+name+"/text (1).txt" {
		checks["copy_existing_target"] = "failed"
		return checks
	}
	checks["copy_existing_target"] = "passed"
	_, sourceFile = call("GET", "/api/v1/files/stat?root=test&path=read-write/"+name+"/text.txt", nil)
	if sourceFile["version"] != sourceVersion {
		checks["existing_target_preserved"] = "failed"
		return checks
	}
	checks["existing_target_preserved"] = "passed"
	status, body = call("GET", "/api/v1/files/stat?root=test&path=read-write/"+name, nil)
	if !check("stat_for_copy", status, 200, body) {
		return checks
	}
	version := body["version"]
	status, body = call("POST", "/api/v1/file-copies", map[string]any{"root_id": "test", "source_path": "read-write/" + name, "source_version": version, "target_parent": "read-write", "target_name": name + "-copy"})
	if !check("submit_copy", status, 202, body) {
		return checks
	}
	job := body["id"].(string)
	for range 100 {
		time.Sleep(50 * time.Millisecond)
		_, body = call("GET", "/api/v1/jobs/"+job, nil)
		if body["state"] != "running" && body["state"] != "queued" {
			break
		}
	}
	checks["copy_job"] = map[string]any{"state": body["state"], "error_code": body["error_code"]}
	if body["state"] != "succeeded" {
		return checks
	}
	for _, suffix := range []string{"", "-copy"} {
		_, body = call("GET", "/api/v1/files/stat?root=test&path=read-write/"+name+suffix, nil)
		status, body = call("POST", "/api/v1/file-deletions", map[string]any{"root_id": "test", "source_path": "read-write/" + name + suffix, "source_version": body["version"]})
		if !check("submit_delete"+suffix, status, 202, body) {
			return checks
		}
		job = body["id"].(string)
		for range 100 {
			time.Sleep(50 * time.Millisecond)
			_, body = call("GET", "/api/v1/jobs/"+job, nil)
			if body["state"] != "running" && body["state"] != "queued" {
				break
			}
		}
		checks["delete_job"+suffix] = map[string]any{"state": body["state"], "error_code": body["error_code"]}
		if body["state"] != "succeeded" {
			return checks
		}
	}
	status, body = call("POST", "/api/v1/uploads", map[string]any{"root_id": "test", "path": "read-only/" + name, "size_bytes": 0})
	check("read_only_upload_denied", status, 403, body)
	status, body = call("POST", "/api/v1/session/logout", map[string]any{})
	check("logout", status, 200, body)
	status, body = call("GET", "/api/v1/session", nil)
	check("revoked_token", status, 401, body)
	checks["completed"] = true
	return checks
}

func main() {
	var input inputRequest
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 8192))
	if decoder.Decode(&input) != nil {
		os.Exit(1)
	}
	result := run(input)
	json.NewEncoder(os.Stdout).Encode(result)
	if result["completed"] != true {
		os.Exit(1)
	}
}
