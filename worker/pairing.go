package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"time"
)

// 控制台配对状态持久化在锁定工作区根目录，通过 writeState 保证 0600 私有权限与原子落盘。
const pairingFile = "node-pairing.json"

type persistedPairing struct {
	Version    int    `json:"version"`
	ServerURL  string `json:"server_url"`
	APIKey     string `json:"api_key"`
	InstanceID string `json:"instance_id,omitempty"`
	PairedAtMS int64  `json:"paired_at_ms"`
}

type pairingCodePayload struct {
	URL        string `json:"url"`
	InstanceID string `json:"instance_id,omitempty"`
	NodeID     string `json:"node_id,omitempty"`
	Key        string `json:"key"`
	Label      string `json:"label,omitempty"`
}

type pairingRequest struct {
	PairingCode string `json:"pairingCode,omitempty"`
	ServerURL   string `json:"serverURL,omitempty"`
	APIKey      string `json:"apiKey,omitempty"`
	InstanceID  string `json:"instanceID,omitempty"`
}

type resolvedPairing struct {
	ServerURL  string
	APIKey     string
	InstanceID string
}

type startupPairing struct {
	Source     string // "env" | "console" | "none"
	ServerURL  string
	APIKey     string
	InstanceID string
}

type pairingResult struct {
	Paired        bool     `json:"paired"`
	PairingSource string   `json:"pairingSource"`
	ServerURL     string   `json:"serverURL"`
	InstanceID    string   `json:"instanceID,omitempty"`
	Rotated       bool     `json:"rotated"`
	Intake        nodeView `json:"intake"`
}

func consoleEnabled() bool {
	return os.Getenv("NFM_MEDIA_CONSOLE_SOCKET") != "" || os.Getenv("NFM_MEDIA_CONSOLE_ADDR") != ""
}

// 解析 Server 0.2.6+ 与桌面端共用的 nfm-worker://pair?v=1&data=... 一键配对码。
func parsePairingCode(raw string) (pairingCodePayload, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 2048 {
		return pairingCodePayload{}, fault("pair_code_invalid")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "nfm-worker" || u.Host != "pair" || u.User != nil || u.Fragment != "" {
		return pairingCodePayload{}, fault("pair_code_invalid")
	}
	q := u.Query()
	if q.Get("v") != "1" {
		return pairingCodePayload{}, fault("pair_code_invalid")
	}
	encoded := q.Get("data")
	if encoded == "" {
		return pairingCodePayload{}, fault("pair_code_invalid")
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		data, err = base64.URLEncoding.DecodeString(encoded)
		if err != nil {
			return pairingCodePayload{}, fault("pair_code_invalid")
		}
	}
	var payload pairingCodePayload
	if json.Unmarshal(data, &payload) != nil {
		return pairingCodePayload{}, fault("pair_code_invalid")
	}
	payload.URL = strings.TrimSpace(payload.URL)
	payload.Key = strings.TrimSpace(payload.Key)
	payload.InstanceID = strings.ToLower(strings.TrimSpace(payload.InstanceID))
	payload.NodeID = strings.ToLower(strings.TrimSpace(payload.NodeID))
	if _, err := newAPI(payload.URL, payload.Key); err != nil {
		return pairingCodePayload{}, err
	}
	if payload.InstanceID != "" && !hexToken(payload.InstanceID, 32) {
		return pairingCodePayload{}, fault("node_identity_invalid")
	}
	if payload.NodeID != "" && !validPairingNodeID(payload.NodeID) {
		return pairingCodePayload{}, fault("node_identity_invalid")
	}
	return payload, nil
}

// validPairingNodeID 同时兼容旧版 32 位小写十六进制与新版安全主体名格式（如 node-<18位hex>）。
func validPairingNodeID(id string) bool {
	if hexToken(id, 32) {
		return true
	}
	if len(id) < 2 || len(id) > 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isLower && !isDigit {
				return false
			}
			continue
		}
		if !isLower && !isDigit && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func resolvePairingRequest(req pairingRequest) (resolvedPairing, error) {
	code := strings.TrimSpace(req.PairingCode)
	serverURL := strings.TrimSpace(req.ServerURL)
	apiKey := strings.TrimSpace(req.APIKey)
	instanceID := strings.ToLower(strings.TrimSpace(req.InstanceID))
	if code != "" {
		parsed, err := parsePairingCode(code)
		if err != nil {
			return resolvedPairing{}, err
		}
		serverURL = parsed.URL
		apiKey = parsed.Key
		if instanceID == "" {
			instanceID = parsed.InstanceID
		}
	}
	if serverURL == "" {
		return resolvedPairing{}, fault("server_url_invalid")
	}
	if len(apiKey) < 32 || len(apiKey) > 256 || strings.ContainsAny(apiKey, " \t\r\n") {
		return resolvedPairing{}, fault("pair_key_invalid")
	}
	if instanceID != "" && !hexToken(instanceID, 32) {
		return resolvedPairing{}, fault("node_identity_invalid")
	}
	// 复用 newAPI 严格校验 https、无查询参数/片段/路径穿越等安全约束。
	api, err := newAPI(serverURL, apiKey)
	if err != nil {
		if codeOf(err) == "node_key_invalid" {
			return resolvedPairing{}, fault("pair_key_invalid")
		}
		return resolvedPairing{}, err
	}
	return resolvedPairing{
		ServerURL:  api.base,
		APIKey:     apiKey,
		InstanceID: instanceID,
	}, nil
}

// 启动凭据优先级：环境变量 > 控制台持久化配对 > 无（仅在启用控制台的 run 模式下进入待配对态）。
func loadStartupPairing(root *os.Root, allowUnpaired bool) (startupPairing, error) {
	envURL := strings.TrimSpace(os.Getenv("NFM_SERVER_URL"))
	envKeyFile := os.Getenv("NFM_API_KEY_FILE")
	envKeyRaw := os.Getenv("NFM_API_KEY")
	if envURL != "" || envKeyFile != "" || envKeyRaw != "" {
		key, err := nodeKey()
		if err != nil {
			return startupPairing{}, err
		}
		api, err := newAPI(envURL, key)
		if err != nil {
			return startupPairing{}, err
		}
		return startupPairing{Source: "env", ServerURL: api.base, APIKey: key}, nil
	}
	var saved persistedPairing
	found, err := readState(root, pairingFile, &saved)
	if err != nil {
		return startupPairing{}, fault("pair_storage")
	}
	if found {
		if saved.Version != 1 {
			return startupPairing{}, fault("pair_storage")
		}
		api, err := newAPI(saved.ServerURL, saved.APIKey)
		if err != nil {
			return startupPairing{}, fault("pair_storage")
		}
		if saved.InstanceID != "" && !hexToken(saved.InstanceID, 32) {
			return startupPairing{}, fault("pair_storage")
		}
		return startupPairing{
			Source:     "console",
			ServerURL:  api.base,
			APIKey:     saved.APIKey,
			InstanceID: saved.InstanceID,
		}, nil
	}
	if allowUnpaired {
		return startupPairing{Source: "none"}, nil
	}
	return startupPairing{}, fault("server_url_invalid")
}

func (w *workArea) initPairing(source, serverURL, instanceID string, api *apiClient) {
	w.pairingMu.Lock()
	defer w.pairingMu.Unlock()
	w.pairingSource = source
	w.pairedServerURL = strings.TrimRight(serverURL, "/")
	w.pairedInstance = instanceID
	w.pairedAPI = api
	if w.pairReady == nil {
		w.pairReady = make(chan struct{})
	}
}

func (w *workArea) pairingState() (paired bool, source, serverURL string) {
	w.pairingMu.Lock()
	defer w.pairingMu.Unlock()
	source = w.pairingSource
	serverURL = w.pairedServerURL
	paired = source == "env" || (source == "console" && w.pairedAPI != nil)
	return paired, source, serverURL
}

func (w *workArea) currentPairedAPI() *apiClient {
	w.pairingMu.Lock()
	defer w.pairingMu.Unlock()
	return w.pairedAPI
}

func (w *workArea) hasActiveWork() bool {
	for _, cp := range []string{"active.json", "active-2.json"} {
		if _, err := w.currentArea().root.Lstat(cp); err == nil {
			return true
		}
	}
	if w.board != nil && len(w.board.snapshot(0).Running) > 0 {
		return true
	}
	return false
}

func (w *workArea) probePairing(ctx context.Context, serverURL, apiKey, expectedInstance string) (*apiClient, string, error) {
	if w.pairProbe != nil {
		return w.pairProbe(ctx, serverURL, apiKey, expectedInstance)
	}
	candidate, err := newAPI(serverURL, apiKey)
	if err != nil {
		return nil, "", err
	}
	instanceID, err := candidate.discoverInstance(ctx, expectedInstance)
	if err != nil {
		candidate.http.CloseIdleConnections()
		return nil, "", err
	}
	return candidate, instanceID, nil
}

func (w *workArea) applyPairing(ctx context.Context, req pairingRequest) (pairingResult, error) {
	w.pairingMu.Lock()
	defer w.pairingMu.Unlock()
	if w.pairingSource == "env" {
		return pairingResult{}, fault("pair_managed_by_env")
	}
	resolved, err := resolvePairingRequest(req)
	if err != nil {
		return pairingResult{}, err
	}
	// 禁止复用控制台登录密钥作为节点 API 密钥，保持权限隔离。
	if w.pairConsole != nil && w.pairConsole.secret != ([32]byte{}) {
		if sha256.Sum256([]byte(resolved.APIKey)) == w.pairConsole.secret {
			return pairingResult{}, fault("pair_key_conflict")
		}
	}
	previouslyUnpaired := w.pairingSource == "none" || w.pairedAPI == nil
	var boundInstance string
	if w.node != nil {
		w.node.mu.RLock()
		boundInstance = w.node.identity.Instance
		w.node.mu.RUnlock()
	}
	if boundInstance == "" {
		boundInstance = w.pairedInstance
	}
	probeBound := boundInstance
	changingInstance := false
	if resolved.InstanceID != "" && boundInstance != "" && resolved.InstanceID != boundInstance {
		if w.hasActiveWork() {
			return pairingResult{}, fault("pair_busy")
		}
		probeBound = resolved.InstanceID
		changingInstance = true
	} else if resolved.InstanceID != "" && boundInstance == "" {
		probeBound = resolved.InstanceID
	}
	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	candidate, instanceID, err := w.probePairing(probeCtx, resolved.ServerURL, resolved.APIKey, probeBound)
	if err != nil {
		return pairingResult{}, err
	}
	if candidate == nil {
		return pairingResult{}, fault("network_interrupted")
	}
	if !hexToken(instanceID, 32) {
		candidate.http.CloseIdleConnections()
		return pairingResult{}, fault("worker_capability_missing")
	}
	if resolved.InstanceID != "" && instanceID != resolved.InstanceID {
		candidate.http.CloseIdleConnections()
		return pairingResult{}, fault("node_identity_mismatch")
	}
	if !previouslyUnpaired && boundInstance != "" && instanceID != boundInstance {
		if !changingInstance || w.hasActiveWork() {
			candidate.http.CloseIdleConnections()
			if changingInstance {
				return pairingResult{}, fault("pair_busy")
			}
			return pairingResult{}, fault("node_identity_mismatch")
		}
	}
	if previouslyUnpaired && w.node != nil {
		// 首次通过控制台完成配对时强制默认 paused，等待管理员核对目录授权后手动恢复。
		if err := w.node.ensurePaused(); err != nil {
			candidate.http.CloseIdleConnections()
			return pairingResult{}, err
		}
	}
	saved := persistedPairing{
		Version:    1,
		ServerURL:  resolved.ServerURL,
		APIKey:     resolved.APIKey,
		InstanceID: instanceID,
		PairedAtMS: time.Now().UnixMilli(),
	}
	if err := writeState(w.root, pairingFile, saved); err != nil {
		candidate.http.CloseIdleConnections()
		return pairingResult{}, fault("pair_storage")
	}
	w.pairingSource = "console"
	w.pairedServerURL = resolved.ServerURL
	w.pairedInstance = instanceID
	if w.pairConsole != nil {
		w.pairConsole.setHome(resolved.ServerURL)
	}
	if previouslyUnpaired {
		if candidate.renewals == nil {
			candidate.renewals = candidate.separate()
		}
		w.pairedAPI = candidate
		if w.node != nil {
			w.node.recoverAfterRepairing()
		}
		if w.pairReady != nil {
			w.pairOnce.Do(func() { close(w.pairReady) })
		}
	} else {
		candidate.http.CloseIdleConnections()
		if changingInstance && w.node != nil {
			if err := w.node.resetBinding("", ""); err != nil {
				return pairingResult{}, err
			}
		} else if w.node != nil {
			w.node.recoverAfterRepairing()
		}
		w.pairedAPI.updateCred(resolved.ServerURL, resolved.APIKey)
	}
	return pairingResult{
		Paired:        true,
		PairingSource: "console",
		ServerURL:     resolved.ServerURL,
		InstanceID:    instanceID,
		Rotated:       !previouslyUnpaired,
		Intake:        w.node.state(time.Now()),
	}, nil
}
