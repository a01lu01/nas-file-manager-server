use crate::binary_verify::{self, BinaryCheckItem};
use crate::config;
use crate::host_cpu;
use crate::keychain;
use rand::RngCore;
use serde::{Deserialize, Serialize};
use std::collections::VecDeque;
use std::process::Stdio;
use std::sync::{
    atomic::{AtomicU64, Ordering},
    Mutex as StdMutex,
};
use std::time::{Duration, Instant};
use tauri::AppHandle;
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::process::{Child, ChildStdin, Command};
use tokio::sync::Mutex as AsyncMutex;

#[cfg(all(test, target_os = "windows"))]
#[path = "handle_test.rs"]
mod handle_test;

const MAX_LOG_ENTRIES: usize = 300;

#[derive(Debug, Clone, Serialize)]
pub struct LogEntry {
    pub ts: i64,
    pub stream: String,
    pub line: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct DoctorReport {
    pub ok: bool,
    pub binaries: Vec<BinaryCheckItem>,
    pub worker_doctor: Option<serde_json::Value>,
    pub error: Option<String>,
}

#[derive(Debug, Clone, Serialize)]
pub struct SaveConfigResult {
    pub applied_live: bool,
    pub pending: bool,
    pub restart_required: bool,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct CacheSummary {
    pub files: u64,
    pub bytes: u64,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ProbeResult {
    pub ok: bool,
    #[serde(default)]
    pub details: Vec<String>,
}

#[derive(Debug, Clone, Serialize)]
pub struct SidecarStatus {
    pub running: bool,
    pub ipc_addr: Option<String>,
    pub power_state: String,
    pub cooldown_remaining_secs: u64,
    pub last_error: Option<String>,
    pub worker: Option<serde_json::Value>,
}

struct ActiveProcess {
    child: Child,
    // 保持 stdin 句柄开启；一旦关闭或宿主异常退出，Go 侧 watchDesktopStdin 会立即触发优雅停机。
    _stdin: Option<ChildStdin>,
    ipc_addr: String,
    ipc_token: String,
    cpu_task: Option<tokio::task::JoinHandle<()>>,
}

impl Drop for ActiveProcess {
    fn drop(&mut self) {
        if let Some(handle) = self.cpu_task.take() {
            handle.abort();
        }
    }
}

struct PowerState {
    mode: String,
    cooldown_until: Option<Instant>,
}

impl Default for PowerState {
    fn default() -> Self {
        Self {
            mode: "normal".to_string(),
            cooldown_until: None,
        }
    }
}

fn ready_address(line: &str) -> Result<Option<String>, &'static str> {
    if let Ok(v) = serde_json::from_str::<serde_json::Value>(line) {
        if v["event"] == "ipc_ready" {
            let addr = v["addr"]
                .as_str()
                .and_then(|v| v.parse::<std::net::SocketAddrV4>().ok())
                .filter(|a| a.ip().is_loopback() && a.port() != 0)
                .ok_or("start_read")?;
            return Ok(Some(addr.to_string()));
        }
    }
    Ok(None)
}

struct Attempt {
    id: u64,
    origin: &'static str,
    reason: &'static str,
    pid: Option<u32>,
    exit: Option<i32>,
    begin: Instant,
}

impl Attempt {
    fn new(id: u64, origin: &'static str) -> Self {
        Self {
            id,
            origin,
            reason: "start_config",
            pid: None,
            exit: None,
            begin: Instant::now(),
        }
    }

    fn record(&self, event: &str) -> String {
        format!(
            "{event} attempt={} from={} pid={} reason={} exit={} ms={}",
            self.id,
            self.origin,
            self.pid.unwrap_or(0),
            self.reason,
            self.exit
                .map(|e| e.to_string())
                .unwrap_or_else(|| "none".into()),
            self.begin.elapsed().as_millis()
        )
    }
}

#[derive(Serialize)]
pub struct RuntimeSnapshot {
    status: SidecarStatus,
    log_revision: u64,
    logs: Option<Vec<LogEntry>>,
    #[cfg(windows)]
    handles: Option<crate::handle_stats::HandleStats>,
}

pub struct SidecarManager {
    #[cfg(windows)]
    handles: StdMutex<crate::handle_stats::HandleStats>,
    log_revision: AtomicU64,
    process: AsyncMutex<Option<ActiveProcess>>,
    // Only lifecycle changes hold this gate. Status polling remains independent.
    lifecycle: AsyncMutex<Option<Result<(), String>>>,
    finished: AtomicU64,
    stops: AtomicU64,
    logs: StdMutex<VecDeque<LogEntry>>,
    power: StdMutex<PowerState>,
    last_error: StdMutex<Option<String>>,
    client: reqwest::Client,
}

impl SidecarManager {
    pub fn new() -> Self {
        let client = reqwest::Client::builder()
            .no_proxy()
            .timeout(Duration::from_secs(5))
            .build()
            .unwrap_or_else(|_| reqwest::Client::new());
        Self {
            #[cfg(windows)]
            handles: StdMutex::default(),
            log_revision: AtomicU64::new(0),
            process: AsyncMutex::new(None),
            lifecycle: AsyncMutex::new(None),
            finished: AtomicU64::new(0),
            stops: AtomicU64::new(0),
            logs: StdMutex::new(VecDeque::with_capacity(MAX_LOG_ENTRIES)),
            power: StdMutex::new(PowerState::default()),
            last_error: StdMutex::new(None),
            client,
        }
    }

    pub fn push_log(&self, stream: &str, line: impl Into<String>) {
        let text = line.into();
        if text.trim().is_empty() {
            return;
        }
        if let Ok(mut buf) = self.logs.lock() {
            if buf.len() >= MAX_LOG_ENTRIES {
                buf.pop_front();
            }
            self.log_revision.fetch_add(1, Ordering::Relaxed);
            buf.push_back(LogEntry {
                ts: chrono::Utc::now().timestamp_millis(),
                stream: stream.to_string(),
                line: if stream == "host" {
                    text
                } else {
                    crate::runtime_log::project(&text)
                },
            });
        }
    }

    pub fn get_logs(&self) -> Vec<LogEntry> {
        self.logs
            .lock()
            .map(|b| b.iter().cloned().collect())
            .unwrap_or_default()
    }

    pub fn clear_logs(&self) {
        if let Ok(mut b) = self.logs.lock() {
            self.log_revision.fetch_add(1, Ordering::Relaxed);
            b.clear();
        }
    }

    pub fn set_last_error(&self, err: Option<String>) {
        if let Ok(mut guard) = self.last_error.lock() {
            *guard = err;
        }
    }

    pub fn set_power_state(&self, mode: &str, cooldown: Option<Duration>) {
        if let Ok(mut guard) = self.power.lock() {
            guard.mode = mode.to_string();
            guard.cooldown_until = cooldown.map(|d| Instant::now() + d);
        }
    }

    pub fn power_snapshot(&self) -> (String, u64) {
        if let Ok(mut guard) = self.power.lock() {
            if guard.mode == "cooldown" {
                if let Some(until) = guard.cooldown_until {
                    let now = Instant::now();
                    if now >= until {
                        guard.mode = "normal".to_string();
                        guard.cooldown_until = None;
                        return ("normal".to_string(), 0);
                    }
                    let remain = until.saturating_duration_since(now).as_secs();
                    return ("cooldown".to_string(), remain);
                }
            }
            return (guard.mode.clone(), 0);
        }
        ("normal".to_string(), 0)
    }

    pub async fn is_running(&self) -> bool {
        self.active_ipc().await.is_some()
    }

    pub fn stop_epoch(&self) -> u64 {
        self.stops.load(Ordering::SeqCst)
    }

    pub async fn start(
        self: &std::sync::Arc<Self>,
        app: &AppHandle,
        origin: &'static str,
        epoch: u64,
    ) -> Result<(), String> {
        self.start_once(origin, epoch, async |attempt| {
            self.launch(app, attempt).await
        })
        .await
    }

    async fn start_once(
        &self,
        origin: &'static str,
        epoch: u64,
        launch: impl AsyncFnOnce(&mut Attempt) -> Result<(), String>,
    ) -> Result<(), String> {
        let seen = self.finished.load(Ordering::SeqCst);
        let mut last = self.lifecycle.lock().await;
        if self.stop_epoch() != epoch {
            return Ok(());
        }
        // A caller arriving during startup observes that attempt, even on failure.
        if self.finished.load(Ordering::SeqCst) != seen {
            if let Some(result) = last.as_ref() {
                return result.clone();
            }
        }
        if self.is_running().await {
            return Ok(());
        }
        let mut attempt = Attempt::new(seen + 1, origin);
        let result = launch(&mut attempt)
            .await
            .map_err(|_| attempt.reason.to_string());
        self.set_last_error(result.as_ref().err().cloned());
        self.push_log(
            "host",
            attempt.record(if result.is_ok() {
                "started"
            } else {
                "startup_error"
            }),
        );
        *last = Some(result.clone());
        self.finished.fetch_add(1, Ordering::SeqCst);
        result
    }

    async fn launch(
        self: &std::sync::Arc<Self>,
        app: &AppHandle,
        attempt: &mut Attempt,
    ) -> Result<(), String> {
        let cfg = config::load_config(app)?;
        let server_url = config::validate_server_url(&cfg.server_url)?;
        let api_key = keychain::load_api_key()?
            .ok_or_else(|| "尚未保存节点 API Key，请先配置并保存".to_string())?;

        attempt.reason = "start_tools";
        let bins = binary_verify::resolve_binaries(&cfg.custom_ffmpeg, &cfg.custom_ffprobe);
        let (all_ok, checks) =
            binary_verify::verify_all_binaries(app, &bins, !cfg.custom_ffmpeg.trim().is_empty());
        if !all_ok {
            let failed: Vec<String> = checks
                .into_iter()
                .filter(|c| !c.exists || !c.checksum_ok)
                .map(|c| format!("{} (exists={}, sha_ok={})", c.name, c.exists, c.checksum_ok))
                .collect();
            let msg = format!("内置二进制自检未通过: {}", failed.join(", "));
            return Err(msg);
        }

        let tool_version = binary_verify::extract_ffmpeg_tool_version(&bins.ffmpeg)?;
        let runtime_cfg_path = config::write_worker_runtime_config(
            app,
            &cfg,
            &bins.ffmpeg,
            &bins.ffprobe,
            &tool_version,
        )?;

        let mut token_bytes = [0u8; 32];
        rand::thread_rng().fill_bytes(&mut token_bytes);
        let ipc_token = hex::encode(token_bytes);

        let mut cmd = Command::new(&bins.worker);
        cmd.arg("run")
            .arg("-config")
            .arg(&runtime_cfg_path)
            .arg("-desktop-ipc")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped())
            .kill_on_drop(true);

        #[cfg(windows)]
        {
            cmd.creation_flags(0x08000000); // CREATE_NO_WINDOW
        }

        attempt.reason = "start_spawn";
        let mut child = cmd
            .spawn()
            .map_err(|e| format!("启动 nfm-media-worker Sidecar 失败: {e}"))?;

        attempt.pid = child.id();
        attempt.reason = "start_pipe";
        let mut stdin = child
            .stdin
            .take()
            .ok_or_else(|| "无法获取 Sidecar stdin 管道".to_string())?;
        let stdout = child
            .stdout
            .take()
            .ok_or_else(|| "无法获取 Sidecar stdout 管道".to_string())?;
        let stderr = child
            .stderr
            .take()
            .ok_or_else(|| "无法获取 Sidecar stderr 管道".to_string())?;

        // 仅通过 stdin 首行 JSON 注入敏感凭据与回环令牌，不经过命令行参数或环境变量。
        let bootstrap = serde_json::json!({
            "server_url": server_url,
            "api_key": api_key,
            "ipc_token": ipc_token,
            "policy": config::to_ipc_policy_payload(&cfg),
        });
        let mut line =
            serde_json::to_string(&bootstrap).map_err(|e| format!("序列化启动凭据失败: {e}"))?;
        line.push('\n');
        stdin
            .write_all(line.as_bytes())
            .await
            .map_err(|e| format!("向 Sidecar 写入启动凭据失败: {e}"))?;
        stdin
            .flush()
            .await
            .map_err(|e| format!("刷新 Sidecar stdin 失败: {e}"))?;

        let stderr_mgr = std::sync::Arc::clone(self);
        let mut stderr_task = tokio::spawn(async move {
            let mut reader = BufReader::new(stderr).lines();
            let mut code = None;
            while let Ok(Some(l)) = reader.next_line().await {
                if let Ok(v) = serde_json::from_str::<serde_json::Value>(&l) {
                    if v["status"] == "stopped" {
                        code = match v["code"].as_str() {
                            Some("workspace_busy") => Some("start_locked"),
                            Some(
                                "workspace_permissions"
                                | "workspace_unavailable"
                                | "workspace_quota",
                            ) => Some("start_storage"),
                            Some("policy_invalid" | "policy_damaged") => Some("start_policy"),
                            _ => None,
                        };
                    }
                }
                stderr_mgr.push_log("stderr", l);
            }
            code
        });

        let mut stdout_reader = BufReader::new(stdout).lines();
        let result = tokio::time::timeout(Duration::from_secs(15), async {
            loop {
                let line = stdout_reader
                    .next_line()
                    .await
                    .map_err(|_| "start_read")?
                    .ok_or("start_exit")?;
                if let Some(addr) = ready_address(&line)? {
                    break Ok::<_, &'static str>(addr);
                }
                self.push_log("stdout", line);
            }
        })
        .await
        .unwrap_or(Err("start_timeout"));
        let ipc_addr = match result {
            Ok(addr) => addr,
            Err(reason) => {
                let status =
                    match tokio::time::timeout(Duration::from_millis(300), child.wait()).await {
                        Ok(s) => s,
                        Err(_) => {
                            let _ = child.start_kill();
                            child.wait().await
                        }
                    };
                attempt.exit = status.ok().and_then(|s| s.code());
                let reason_code =
                    tokio::time::timeout(Duration::from_millis(300), &mut stderr_task)
                        .await
                        .ok()
                        .and_then(Result::ok)
                        .flatten();
                stderr_task.abort();
                attempt.reason = reason_code.unwrap_or(reason);
                return Err(attempt.reason.into());
            }
        };

        // 持续消费 stdout 防止管道写满阻塞 Go Worker。
        let stdout_mgr = std::sync::Arc::clone(self);
        tokio::spawn(async move {
            while let Ok(Some(l)) = stdout_reader.next_line().await {
                stdout_mgr.push_log("stdout", l);
            }
        });

        // macOS 端由 Rust 通过 Mach host_statistics 低开销采集主机 CPU 时钟，每 2 秒通过回环 IPC 注入 Go Worker。
        let cpu_task = if host_cpu::sample_cpu_ticks().is_some() {
            let client = self.client.clone();
            let cpu_url = format!("http://{ipc_addr}/api/desktop/host-cpu");
            let token = ipc_token.clone();
            Some(tokio::spawn(async move {
                let mut ticker = tokio::time::interval(Duration::from_secs(2));
                loop {
                    ticker.tick().await;
                    if let Some((total, idle)) = host_cpu::sample_cpu_ticks() {
                        let _ = client
                            .post(&cpu_url)
                            .bearer_auth(&token)
                            .json(&serde_json::json!({ "total": total, "idle": idle }))
                            .send()
                            .await;
                    }
                }
            }))
        } else {
            None
        };

        let mut guard = self.process.lock().await;
        *guard = Some(ActiveProcess {
            child,
            _stdin: Some(stdin),
            ipc_addr: ipc_addr.clone(),
            ipc_token,
            cpu_task,
        });
        #[cfg(windows)]
        if let Ok(mut handles) = self.handles.lock() {
            handles.new_worker();
            handles.sample(guard.as_ref().map(|p| &p.child));
        }
        attempt.reason = "ready";
        Ok(())
    }

    pub async fn stop(&self) -> Result<(), String> {
        let mut last = self.lifecycle.lock().await;
        self.stops.fetch_add(1, Ordering::SeqCst);
        *last = None;
        let active = {
            let mut guard = self.process.lock().await;
            guard.take()
        };
        let Some(mut proc) = active else {
            return Ok(());
        };

        let url = format!("http://{}/api/desktop/shutdown", proc.ipc_addr);
        let _ = self
            .client
            .post(&url)
            .bearer_auth(&proc.ipc_token)
            .timeout(Duration::from_secs(2))
            .send()
            .await;

        // 关闭 stdin 触发 watchDesktopStdin 的 EOF 立即停机路径。
        drop(proc._stdin.take());

        match tokio::time::timeout(Duration::from_secs(8), proc.child.wait()).await {
            Ok(_) => {}
            Err(_) => {
                self.push_log("host", "forced_stop");
                let _ = proc.child.kill().await;
                let _ = proc.child.wait().await;
            }
        }
        self.push_log("host", "stopped");
        Ok(())
    }

    async fn active_ipc(&self) -> Option<(String, String)> {
        let mut guard = self.process.lock().await;
        if let Some(active) = guard.as_mut() {
            match active.child.try_wait() {
                Ok(None) => return Some((active.ipc_addr.clone(), active.ipc_token.clone())),
                Ok(Some(status)) => {
                    self.set_last_error(Some("worker_exited".into()));
                    self.push_log(
                        "host",
                        format!("exited exit={}", status.code().unwrap_or(-1)),
                    );
                    *guard = None;
                }
                Err(_) => {
                    // An OS query error is not evidence that the process exited.
                    self.push_log("host", "state_error");
                    return Some((active.ipc_addr.clone(), active.ipc_token.clone()));
                }
            }
        }
        None
    }

    pub async fn post_control(
        &self,
        route: &str,
        payload: &serde_json::Value,
    ) -> Result<serde_json::Value, String> {
        let (addr, token) = self.active_ipc().await.ok_or("worker_stopped")?;
        let response = self
            .client
            .post(format!("http://{addr}/api/desktop/{route}"))
            .bearer_auth(token)
            .json(payload)
            .timeout(Duration::from_secs(8))
            .send()
            .await
            .map_err(|_| "control_failed")?;
        let ok = response.status().is_success();
        let body: serde_json::Value = response.json().await.map_err(|_| "control_failed")?;
        if !ok {
            return Err(body["error"].as_str().unwrap_or("control_failed").into());
        }
        Ok(body)
    }

    pub async fn update_action(
        &self,
        action: &str,
        ticket: &str,
    ) -> Result<serde_json::Value, String> {
        let (addr, token) = self.active_ipc().await.ok_or("update_stopped")?;
        let res = self
            .client
            .post(format!("http://{addr}/api/desktop/update"))
            .bearer_auth(token)
            .json(&serde_json::json!({"action":action,"ticket":ticket}))
            .timeout(Duration::from_secs(15))
            .send()
            .await
            .map_err(|_| "update_helper")?;
        if !res.status().is_success() {
            return Err("update_busy".into());
        }
        res.json().await.map_err(|_| "update_invalid".to_string())
    }

    pub async fn set_intake_mode(&self, mode: &str) -> Result<(), String> {
        if !matches!(mode, "auto" | "paused" | "manual") {
            return Err(format!("不支持的接单模式: {mode}"));
        }
        let (addr, token) = self
            .active_ipc()
            .await
            .ok_or_else(|| "Worker 尚未启动".to_string())?;
        let url = format!("http://{addr}/api/desktop/intake");
        let resp = self
            .client
            .post(&url)
            .bearer_auth(&token)
            .json(&serde_json::json!({ "mode": mode }))
            .send()
            .await
            .map_err(|e| format!("切换接单模式请求失败: {e}"))?;
        if !resp.status().is_success() {
            let body = resp.text().await.unwrap_or_default();
            return Err(format!("切换接单模式失败: {}", format_worker_error(&body)));
        }
        self.push_log("host", format!("intake_{mode}"));
        Ok(())
    }

    pub async fn apply_settings(
        &self,
        cfg: &config::DesktopConfig,
    ) -> Result<Option<bool>, String> {
        let Some((addr, token)) = self.active_ipc().await else {
            return Ok(None);
        };
        let url = format!("http://{addr}/api/desktop/settings");
        let payload = config::to_ipc_policy_payload(cfg);
        let resp = self
            .client
            .post(&url)
            .bearer_auth(&token)
            .json(&payload)
            .send()
            .await
            .map_err(|e| format!("推送运行策略失败: {e}"))?;
        if !resp.status().is_success() {
            let body = resp.text().await.unwrap_or_default();
            return Err(format!("应用运行策略失败: {}", format_worker_error(&body)));
        }
        let json: serde_json::Value = resp
            .json()
            .await
            .map_err(|e| format!("解析策略响应失败: {e}"))?;
        let pending = json
            .get("policy")
            .and_then(|p| p.get("pending"))
            .and_then(|v| v.as_bool())
            .unwrap_or(false);
        self.push_log(
            "host",
            if pending {
                "policy_pending"
            } else {
                "policy_applied"
            },
        );
        Ok(Some(pending))
    }

    pub async fn cache_action(&self, action: &str, confirm: bool) -> Result<CacheSummary, String> {
        let (addr, token) = self
            .active_ipc()
            .await
            .ok_or_else(|| "Worker 尚未启动，请先启动节点后再检查或清理缓存".to_string())?;
        let url = format!("http://{addr}/api/desktop/settings/cache");
        let resp = self
            .client
            .post(&url)
            .bearer_auth(&token)
            .timeout(Duration::from_secs(15))
            .json(&serde_json::json!({ "action": action, "confirm": confirm }))
            .send()
            .await
            .map_err(|e| format!("缓存维护请求失败: {e}"))?;
        if !resp.status().is_success() {
            let body = resp.text().await.unwrap_or_default();
            return Err(format!("缓存维护失败: {}", format_worker_error(&body)));
        }
        resp.json::<CacheSummary>()
            .await
            .map_err(|e| format!("解析缓存结果失败: {e}"))
    }

    pub async fn run_probe(&self, probe: &str) -> Result<ProbeResult, String> {
        if !matches!(probe, "server" | "disk" | "tools" | "encoders") {
            return Err(format!("不支持的自检项目: {probe}"));
        }
        let (addr, token) = self
            .active_ipc()
            .await
            .ok_or_else(|| "Worker 尚未启动，请先启动节点后再执行在线自检".to_string())?;
        let url = format!("http://{addr}/api/desktop/settings/checks");
        let resp = self
            .client
            .post(&url)
            .bearer_auth(&token)
            .timeout(Duration::from_secs(15))
            .json(&serde_json::json!({ "probe": probe }))
            .send()
            .await
            .map_err(|e| format!("自检请求失败: {e}"))?;
        if !resp.status().is_success() {
            let body = resp.text().await.unwrap_or_default();
            return Err(format!("执行自检失败: {}", format_worker_error(&body)));
        }
        resp.json::<ProbeResult>()
            .await
            .map_err(|e| format!("解析自检结果失败: {e}"))
    }

    #[cfg(windows)]
    pub fn sample_handles(&self) {
        // Don't hold up lifecycle transitions, IPC, or sleep/wake detection.
        if let (Ok(child), Ok(mut stats)) = (self.process.try_lock(), self.handles.try_lock()) {
            stats.sample(child.as_ref().map(|p| &p.child));
        }
    }

    pub async fn runtime_snapshot(&self, known: Option<u64>) -> RuntimeSnapshot {
        let status = self.query_status().await;
        let buf = self.logs.lock().unwrap_or_else(|err| err.into_inner());
        // Take the cursor and rows under the same lock, even when the ring wraps.
        let log_revision = self.log_revision.load(Ordering::Relaxed);
        let logs = (known != Some(log_revision)).then(|| buf.iter().cloned().collect());
        RuntimeSnapshot {
            status,
            log_revision,
            logs,
            #[cfg(windows)]
            handles: self.handles.lock().ok().map(|stats| stats.clone()),
        }
    }

    pub async fn query_status(&self) -> SidecarStatus {
        let target = self.active_ipc().await;
        let (power_state, cooldown_remaining_secs) = self.power_snapshot();
        let last_error = self.last_error.lock().ok().and_then(|g| g.clone());

        let Some((addr, token)) = target else {
            return SidecarStatus {
                running: false,
                ipc_addr: None,
                power_state,
                cooldown_remaining_secs,
                last_error,
                worker: None,
            };
        };

        let url = format!("http://{addr}/api/desktop/status");
        let worker_json = match self.client.get(&url).bearer_auth(&token).send().await {
            Ok(resp) if resp.status().is_success() => resp.json::<serde_json::Value>().await.ok(),
            _ => None,
        };

        SidecarStatus {
            running: true,
            ipc_addr: Some(addr),
            power_state,
            cooldown_remaining_secs,
            last_error,
            worker: worker_json,
        }
    }

    pub async fn run_doctor(&self, app: &AppHandle) -> DoctorReport {
        let cfg = match config::load_config(app) {
            Ok(c) => c,
            Err(e) => {
                return DoctorReport {
                    ok: false,
                    binaries: Vec::new(),
                    worker_doctor: None,
                    error: Some(e),
                }
            }
        };

        let bins = binary_verify::resolve_binaries(&cfg.custom_ffmpeg, &cfg.custom_ffprobe);
        let (all_ok, binaries) =
            binary_verify::verify_all_binaries(app, &bins, !cfg.custom_ffmpeg.trim().is_empty());
        if !all_ok {
            return DoctorReport {
                ok: false,
                binaries,
                worker_doctor: None,
                error: Some("部分内置二进制缺失或 SHA-256 校验失败".to_string()),
            };
        }

        let tool_version = match binary_verify::extract_ffmpeg_tool_version(&bins.ffmpeg) {
            Ok(v) => v,
            Err(e) => {
                return DoctorReport {
                    ok: false,
                    binaries,
                    worker_doctor: None,
                    error: Some(e),
                }
            }
        };

        // 节点已在运行中时，工作区已由当前 Sidecar 持锁；不再重复拉起离线 doctor 进程以避免 workspace_busy。
        if self.is_running().await {
            self.push_log("host", "verified");
            return DoctorReport {
                ok: true,
                binaries,
                worker_doctor: Some(serde_json::json!({
                    "status": "ok",
                    "running": true,
                    "mode": "live"
                })),
                error: None,
            };
        }

        let runtime_cfg_path = match config::write_worker_runtime_config(
            app,
            &cfg,
            &bins.ffmpeg,
            &bins.ffprobe,
            &tool_version,
        ) {
            Ok(p) => p,
            Err(e) => {
                return DoctorReport {
                    ok: false,
                    binaries,
                    worker_doctor: None,
                    error: Some(e),
                }
            }
        };

        let mut cmd = Command::new(&bins.worker);
        cmd.arg("doctor").arg("-config").arg(&runtime_cfg_path);
        #[cfg(windows)]
        {
            cmd.creation_flags(0x08000000);
        }

        match cmd.output().await {
            Ok(out) => {
                let stdout = String::from_utf8_lossy(&out.stdout).trim().to_string();
                let stderr = String::from_utf8_lossy(&out.stderr).trim().to_string();
                let parsed = serde_json::from_str::<serde_json::Value>(&stdout).ok();
                if out.status.success() {
                    self.push_log("host", "doctor_ok");
                    DoctorReport {
                        ok: true,
                        binaries,
                        worker_doctor: parsed,
                        error: None,
                    }
                } else {
                    let raw = if !stderr.is_empty() {
                        stderr
                    } else if !stdout.is_empty() {
                        stdout
                    } else {
                        format!("doctor 返回非零状态码: {}", out.status)
                    };
                    let msg = format_worker_error(&raw);
                    self.push_log("host", "doctor_error");
                    DoctorReport {
                        ok: false,
                        binaries,
                        worker_doctor: parsed,
                        error: Some(msg),
                    }
                }
            }
            Err(e) => DoctorReport {
                ok: false,
                binaries,
                worker_doctor: None,
                error: Some(format!("执行 doctor 失败: {e}")),
            },
        }
    }
}

fn format_worker_error(raw: &str) -> String {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return "未知错误".to_string();
    }
    if let Ok(val) = serde_json::from_str::<serde_json::Value>(trimmed) {
        let code = val
            .get("code")
            .and_then(|v| v.as_str())
            .or_else(|| val.get("error").and_then(|v| v.as_str()));
        if let Some(code) = code {
            return match code {
                "workspace_busy" => "节点正在运行中，工作区已锁定".to_string(),
                "policy_busy" => "当前有任务正在执行或处于维护状态，请稍后再试".to_string(),
                "policy_invalid" => "运行策略参数校验未通过，请检查输入项".to_string(),
                "policy_changed" => "运行策略已被其他操作更新，请刷新后重试".to_string(),
                "policy_damaged" => "本地策略文件异常，请重置为默认设置".to_string(),
                "policy_identity" => "节点尚未完成身份绑定，请先启动并连接 Server".to_string(),
                "policy_write" => "工作区目录不可写，请检查磁盘权限与剩余空间".to_string(),
                "unpaired" => "节点尚未配对或未连接 Server".to_string(),
                "encoder_unavailable" => "未检测到可用的视频编码器".to_string(),
                "policy_gpu" => "当前节点未启用或不支持 GPU 加速".to_string(),
                "gpu_busy" => "GPU 当前正忙，请稍后再试".to_string(),
                "gpu_encode_failed" => "GPU 编码自检失败，请检查驱动或回退 CPU".to_string(),
                other => other.to_string(),
            };
        }
    }
    trimmed.to_string()
}

#[cfg(test)]
mod startup_tests {
    use super::*;
    #[test]
    fn handshake_only_accepts_local_worker() {
        assert_eq!(
            ready_address(r#"{"event":"ipc_ready","addr":"127.0.0.1:3000"}"#).unwrap(),
            Some("127.0.0.1:3000".into())
        );
        assert!(ready_address(r#"{"event":"ipc_ready","addr":"example.com:443"}"#).is_err());
        assert_eq!(ready_address("other").unwrap(), None);
    }
    #[tokio::test]
    async fn log_cursor_tracks_append_wrap_and_clear() {
        let m = SidecarManager::new();
        let first = m.runtime_snapshot(None).await;
        assert!(first.logs.unwrap().is_empty());
        m.push_log("host", "start");
        let second = m.runtime_snapshot(Some(first.log_revision)).await;
        assert_eq!(second.logs.unwrap().len(), 1);
        let known = Some(second.log_revision);
        assert!(m.runtime_snapshot(known).await.logs.is_none());
        for _ in 0..MAX_LOG_ENTRIES {
            m.push_log("host", "tick");
        }
        let full = m.runtime_snapshot(known).await;
        assert_eq!(full.logs.unwrap().len(), MAX_LOG_ENTRIES);
        m.clear_logs();
        let empty = m.runtime_snapshot(Some(full.log_revision)).await;
        assert!(empty.logs.unwrap().is_empty());
        assert!(!empty.status.running);
    }
    #[tokio::test]
    async fn overlapping_requests_share_one_result_and_old_wake_cannot_restart() {
        let m = SidecarManager::new();
        let first = m.start_once("auto", 0, async |attempt| {
            attempt.reason = "start_timeout";
            tokio::task::yield_now().await;
            Err("redacted".into())
        });
        let second = m.start_once("manual", 0, async |_| panic!("duplicate launch"));
        let (a, b) = tokio::join!(biased; first, second);
        assert_eq!(a, Err("start_timeout".into()));
        assert_eq!(a, b);
        assert_eq!(m.get_logs().len(), 1);
        assert!(!m.get_logs()[0].line.contains("redacted"));
        m.stop().await.unwrap();
        m.start_once("wake", 0, async |_| panic!("old wake"))
            .await
            .unwrap();
        m.start_once("manual", m.stop_epoch(), async |_| Ok(()))
            .await
            .unwrap();
        assert!(m.last_error.lock().unwrap().is_none());
    }

    #[tokio::test]
    async fn stopping_cancels_old_wake_and_clears_shared_failure() {
        let m = SidecarManager::new();
        let old = m.stop_epoch();
        *m.lifecycle.lock().await = Some(Err("start_exit".into()));
        m.stop().await.unwrap();
        assert!(m.lifecycle.lock().await.is_none());
        assert_ne!(old, m.stop_epoch());
    }
}
