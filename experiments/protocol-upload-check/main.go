// This opt-in probe targets only the approved disposable NAS fixture. The
// credential arrives on stdin and is never included in its report.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	smb "github.com/cloudsoda/go-smb2"
)

const base = "https://osdzhuoyue.synology.me:5301/nfm-dev/api/v1/"
const prefix = "nfm-server-dev-20261113/files/identity-probe"

type input struct {
	Username     string
	Password     string
	TLSPin       string
	WebDAVPin    string
	RecoveryTask string
	CleanupTask  string
	Events       bool
	Monitoring   bool
	History      bool
	Videos       bool
}
type upload struct {
	ID        string `json:"id"`
	Temporary string `json:"temporary_path"`
	Final     string `json:"final_path"`
	State     string `json:"state"`
	Received  int64  `json:"received_bytes"`
}
type probe struct {
	input             input
	client            *http.Client
	webdav            *http.Client
	token             string
	clientID          string
	phase             string
	checks            []string
	finals            []string
	uploads           []string
	share             *smb.Share
	videoRecords      []videoProbeRecord
	videoFilesCleaned bool
}

func main() {
	p := &probe{phase: "input"}
	report := map[string]any{"status": "failed"}
	defer func() {
		if value := recover(); value != nil {
			report["phase"] = p.phase
			report["reason"] = value
		}
		report["checks"] = p.checks
		report["generated_final_files"] = p.finals
		report["registered_tasks"] = p.uploads
		if p.input.Videos {
			report["video_records"] = p.videoRecords
			report["video_files_cleaned"] = p.videoFilesCleaned
		}
		p.input.Password = ""
		p.token = ""
		json.NewEncoder(os.Stdout).Encode(report)
		if report["status"] != "passed" {
			os.Exit(1)
		}
	}()
	if json.NewDecoder(io.LimitReader(os.Stdin, 4096)).Decode(&p.input) != nil || p.input.Username != "nfm_server_test" || p.input.Password == "" || len(p.input.TLSPin) != 64 || len(p.input.WebDAVPin) != 64 {
		panic("invalid_probe_input")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, VerifyConnection: func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 {
			return errors.New("missing_peer")
		}
		sum := sha256.Sum256(state.PeerCertificates[0].Raw)
		if hex.EncodeToString(sum[:]) != p.input.TLSPin {
			return errors.New("nas_tls_pin_mismatch")
		}
		return nil
	}}
	p.client = &http.Client{Timeout: 35 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsConfig}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer p.client.CloseIdleConnections()
	webdavTransport := p.client.Transport.(*http.Transport).Clone()
	webdavTransport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, VerifyConnection: func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 {
			return errors.New("missing_peer")
		}
		sum := sha256.Sum256(state.PeerCertificates[0].Raw)
		if hex.EncodeToString(sum[:]) != p.input.WebDAVPin {
			return errors.New("nas_webdav_tls_pin_mismatch")
		}
		return nil
	}}
	p.webdav = &http.Client{Timeout: 35 * time.Second, Transport: webdavTransport, CheckRedirect: p.client.CheckRedirect}
	defer p.webdav.CloseIdleConnections()
	var nonce [8]byte
	rand.Read(nonce[:])
	run := hex.EncodeToString(nonce[:])
	p.clientID = "probe-" + run
	var service struct {
		Instance string `json:"instance_id"`
	}
	p.call("service_identity", "GET", "service", nil, nil, 200, &service)
	if service.Instance == "" {
		panic("missing_instance")
	}
	credential := map[string]string{"instance_id": "wrong", "client_id": p.clientID, "username": p.input.Username, "password": p.input.Password}
	p.call("instance_mismatch", "POST", "client-sessions", credential, nil, 412, nil)
	credential["instance_id"] = service.Instance
	var session struct {
		Token string `json:"access_token"`
	}
	p.call("native_session", "POST", "client-sessions", credential, nil, 200, &session)
	if !strings.HasPrefix(session.Token, "nfm-session.") {
		panic("native_token_invalid")
	}
	p.token = session.Token
	p.call("client_binding", "GET", "roots", nil, map[string]string{"X-NFM-Client": "wrong-client"}, 401, nil)
	token := p.token
	p.token = ""
	p.call("native_cookie_rejected", "GET", "roots", nil, map[string]string{"Cookie": "nfm_session=" + strings.TrimPrefix(token, "nfm-session.")}, 401, nil)
	p.token = token
	var capabilities struct {
		Values []string `json:"capabilities"`
	}
	p.call("delegation_capabilities", "GET", "capabilities", nil, nil, 200, &capabilities)
	if !contains(capabilities.Values, "uploads.smb_finalize") || !contains(capabilities.Values, "uploads.webdav_finalize") || !contains(capabilities.Values, "uploads.protocol_cleanup") {
		panic("delegation_not_enabled")
	}
	p.phase = "signed_smb_login"
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", "192.168.2.200:445")
	if err != nil {
		panic("smb_connection_failed")
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	dialer := smb.Dialer{Initiator: &smb.NTLMInitiator{User: p.input.Username, Password: p.input.Password}, Negotiator: smb.Negotiator{RequireMessageSigning: true}}
	nas, err := dialer.DialConn(ctx, conn, "192.168.2.200:445")
	if err != nil {
		panic("smb_login_failed")
	}
	defer nas.Logoff()
	p.share, err = nas.Mount("docker")
	if err != nil {
		panic("smb_mount_failed")
	}
	defer p.share.Umount()
	conn.SetDeadline(time.Now().Add(5 * time.Minute))
	if p.input.Videos {
		if !contains(capabilities.Values, "videos.catalog") {
			panic("video_catalog_not_enabled")
		}
		report["probe_run"] = run
		report["video_mapping"] = p.checkVideoMappings(run)
		p.call("native_revoke", "POST", "client-sessions/revoke", map[string]any{}, nil, 200, nil)
		p.call("native_revoked", "GET", "roots", nil, nil, 401, nil)
		report["status"] = "passed"
		return
	}
	if p.input.CleanupTask != "" {
		if p.input.CleanupTask != "13a2ddede4203e5e83eba6725bb5e147" {
			panic("unexpected_cleanup_fixture")
		}
		var cancelled upload
		p.call("empty_upload_cleanup", "POST", "protocol-uploads/"+p.input.CleanupTask+"/cancel", map[string]any{}, nil, 200, &cancelled)
		if cancelled.State != "cancelled" {
			panic("empty_cleanup_not_confirmed")
		}
	}
	if p.input.RecoveryTask != "" {
		if p.input.RecoveryTask != "00b7960939bbfb26565ba9423833bb38" {
			panic("unexpected_recovery_fixture")
		}
		var recovered upload
		p.call("durable_upload_recovery", "POST", "protocol-uploads/"+p.input.RecoveryTask+"/complete", map[string]any{}, nil, 200, &recovered)
		if recovered.State != "completed" || !strings.HasPrefix(recovered.Final, "upload-only/r1-protocol-") {
			panic("recovery_not_confirmed")
		}
		p.finals = append(p.finals, recovered.Final)
		p.verify("recovered", recovered.Final, bytes.Repeat([]byte("NFM protocol upload verified.\n"), 200))
	}
	for _, protocol := range []string{"smb", "webdav"} {
		data := bytes.Repeat([]byte("NFM protocol upload verified.\n"), 200)
		target := "upload-only/r1-protocol-" + run + "-" + protocol + ".bin"
		u := p.register(protocol, target, len(data), run+protocol)
		var replay upload
		p.call(protocol+"_idempotent", "POST", "protocol-uploads", map[string]any{"root_id": "nas-test", "path": target, "protocol": protocol, "size_bytes": len(data)}, map[string]string{"Idempotency-Key": run + protocol}, 200, &replay)
		if replay.ID != u.ID {
			panic("idempotency_created_another_task")
		}
		p.checkUploadEvent(protocol+"_event_before_data", u.ID, "", 0, 0)
		p.write(protocol, u.Temporary, data)
		var current upload
		p.call(protocol+"_received", "GET", "protocol-uploads/"+u.ID, nil, nil, 200, &current)
		if current.Received != int64(len(data)) {
			panic("actual_length_mismatch")
		}
		p.checkUploadEvent(protocol+"_event_before_commit", u.ID, "", 0, 0)
		p.call(protocol+"_complete", "POST", "protocol-uploads/"+u.ID+"/complete", map[string]any{}, nil, 200, &current)
		if current.State != "completed" || current.Final == "" {
			panic("publication_not_confirmed")
		}
		p.finals = append(p.finals, current.Final)
		p.checkUploadEvent(protocol+"_completion_event", u.ID, current.Final, int64(len(data)), 1)
		p.verify(protocol, current.Final, data)
		p.call(protocol+"_repeat_complete", "POST", "protocol-uploads/"+u.ID+"/complete", map[string]any{}, nil, 200, &replay)
		if replay.Final != current.Final {
			panic("repeat_changed_destination")
		}
		p.checkUploadEvent(protocol+"_event_replay", u.ID, current.Final, int64(len(data)), 1)
		if protocol == "smb" {
			second := p.register(protocol, target, len(data), run+"duplicate")
			p.write(protocol, second.Temporary, data)
			p.call("same_name_preserved", "POST", "protocol-uploads/"+second.ID+"/complete", map[string]any{}, nil, 200, &replay)
			if replay.Final == current.Final {
				panic("target_replaced")
			}
			p.finals = append(p.finals, replay.Final)
			p.checkUploadEvent("duplicate_completion_event", second.ID, replay.Final, int64(len(data)), 1)
			p.verify("duplicate", replay.Final, data)
		}
		cancelled := p.register(protocol, target+"-cancel", len(data)+1, run+protocol+"cancel")
		p.write(protocol, cancelled.Temporary, data)
		p.call(protocol+"_incomplete_rejected", "POST", "protocol-uploads/"+cancelled.ID+"/complete", map[string]any{}, nil, 409, nil)
		p.call(protocol+"_cancel", "POST", "protocol-uploads/"+cancelled.ID+"/cancel", map[string]any{}, nil, 200, &current)
		if current.State != "cancelled" || current.Final != "" {
			panic("cleanup_not_confirmed")
		}
		p.checkUploadEvent(protocol+"_cancelled_event", cancelled.ID, "", 0, 0)
		if _, err = p.share.Stat(path.Join(prefix, cancelled.Temporary)); !errors.Is(err, os.ErrNotExist) {
			panic("cancelled_payload_remains")
		}
	}
	if p.input.Monitoring {
		p.checkMonitoring(run)
	}
	if p.input.History {
		report["history_metrics"] = p.checkMonitoringHistory(run)
	}
	p.call("native_revoke", "POST", "client-sessions/revoke", map[string]any{}, nil, 200, nil)
	p.call("native_revoked", "GET", "roots", nil, nil, 401, nil)
	report["status"] = "passed"
}

func (p *probe) checkUploadEvent(label, id, final string, size int64, expected int) {
	if !p.input.Events {
		return
	}
	var page struct {
		Events []struct {
			SourceID string `json:"source_id"`
			Path     string `json:"path"`
			Version  string `json:"version"`
			ObjectID string `json:"object_id"`
			Size     int64  `json:"size_bytes"`
		} `json:"events"`
		More bool `json:"more"`
	}
	p.call(label, "GET", "upload-events?root=nas-test&limit=200", nil, nil, 200, &page)
	if page.More {
		panic("probe_requires_a_small_event_fixture")
	}
	count := 0
	for _, event := range page.Events {
		if event.SourceID != id {
			continue
		}
		count++
		if event.Path != final || event.Size != size || event.Version == "" || len(event.ObjectID) != 64 {
			panic("publication_event_mismatch")
		}
		var info struct {
			Version string `json:"version"`
		}
		p.call(label+"_nas_version", "GET", "files/stat?"+url.Values{"root": []string{"nas-test"}, "path": []string{final}}.Encode(), nil, nil, 200, &info)
		if info.Version != event.Version {
			panic("event_version_differs_from_nas")
		}
	}
	if count != expected {
		panic("publication_event_count_mismatch")
	}
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func (p *probe) call(phase, method, endpoint string, body any, extra map[string]string, expected int, target any) {
	p.phase = phase
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	r, err := http.NewRequest(method, base+endpoint, bytes.NewReader(data))
	if err != nil {
		panic("request_invalid")
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-NFM-Client", p.clientID)
	if p.token != "" {
		r.Header.Set("Authorization", "Bearer "+p.token)
	}
	for key, value := range extra {
		r.Header.Set(key, value)
	}
	response, err := p.client.Do(r)
	if err != nil {
		panic("request_failed")
	}
	defer response.Body.Close()
	result, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		panic("response_read_failed")
	}
	if response.StatusCode != expected {
		var failure struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		json.Unmarshal(result, &failure)
		panic(map[string]any{"status": response.StatusCode, "expected": expected, "code": failure.Error.Code})
	}
	if value, ok := target.(*upload); ok {
		*value = upload{}
	}
	if target != nil && json.Unmarshal(result, target) != nil {
		panic("response_invalid")
	}
	p.checks = append(p.checks, phase)
}

func (p *probe) register(protocol, target string, size int, key string) upload {
	var result upload
	p.call(protocol+"_register", "POST", "protocol-uploads", map[string]any{"root_id": "nas-test", "path": target, "protocol": protocol, "size_bytes": size}, map[string]string{"Idempotency-Key": key}, 201, &result)
	p.uploads = append(p.uploads, result.ID)
	if result.State != "registered" || !strings.HasPrefix(result.Temporary, "upload-only/.nfm-upload-") || path.Base(result.Temporary) != "content.uploading" {
		panic("temporary_path_invalid")
	}
	return result
}

func (p *probe) write(protocol, name string, data []byte) {
	p.phase = protocol + "_write"
	if protocol == "smb" {
		file, err := p.share.OpenFileNoFollow(path.Join(prefix, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err != nil {
			panic("smb_create_denied")
		}
		_, err = file.Write(data)
		if err == nil {
			err = file.Sync()
		}
		closed := file.Close()
		if err != nil || closed != nil {
			panic("smb_write_failed")
		}
	} else {
		// Empty PUT then a complete PUT matches the existing App's truncation path.
		for _, content := range [][]byte{nil, data} {
			u := url.URL{Scheme: "https", Host: "osdzhuoyue.synology.me:5300", Path: path.Join("/docker", prefix, name)}
			r, _ := http.NewRequest("PUT", u.String(), bytes.NewReader(content))
			r.SetBasicAuth(p.input.Username, p.input.Password)
			response, err := p.webdav.Do(r)
			if err != nil {
				panic("webdav_request_failed")
			}
			io.Copy(io.Discard, io.LimitReader(response.Body, 65536))
			response.Body.Close()
			if response.StatusCode != 201 && response.StatusCode != 204 {
				panic(map[string]any{"webdav_status": response.StatusCode})
			}
		}
	}
	p.checks = append(p.checks, p.phase)
}

func (p *probe) verify(label, name string, expected []byte) {
	p.phase = label + "_readback_and_permission"
	data, err := p.share.ReadFile(path.Join(prefix, name))
	if err != nil || !bytes.Equal(data, expected) {
		panic("content_mismatch")
	}
	file, err := p.share.OpenMetadata(path.Join(prefix, name), true)
	if err == nil {
		file.Close()
		panic("delete_permission_broadened")
	}
	var response *smb.ResponseError
	denied := errors.Is(err, os.ErrPermission)
	if errors.As(err, &response) {
		denied = denied || response.Code == 0xc0000022 || response.Code == 0xc0000061
	}
	if !denied {
		panic("delete_denial_not_confirmed")
	}
	p.checks = append(p.checks, p.phase)
}
