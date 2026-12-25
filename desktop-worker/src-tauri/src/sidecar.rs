use crate::binary_verify::{self, BinaryCheckItem};
use crate::config;
use crate::host_cpu;
use crate::keychain;
use rand::RngCore;
use serde::{Deserialize, Serialize};
use std::collections::VecDeque;
use std::process::Stdio;
use std::sync::Mutex as StdMutex;
use std::time::{Duration, Instant};
use tauri::AppHandle;
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::process::{Child, ChildStdin, Command};
use tokio::sync::Mutex as AsyncMutex;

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

pub struct SidecarManager {
    process: AsyncMutex<Option<ActiveProcess>>,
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
            process: AsyncMutex::new(None),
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
            buf.push_back(LogEntry {
                ts: chrono::Utc::now().timestamp_millis(),
                stream: stream.to_string(),
                line: text,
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
        let mut guard = self.process.lock().await;
        if let Some(active) = guard.as_mut() {
            match active.child.try_wait() {
                Ok(None) => return true,
                Ok(Some(status)) => {
                    self.push_log("host", format!("Worker 进程已退出 ({status})"));
                    *guard = None;
                }
                Err(e) => {
                    self.push_log("host", format!("检查 Worker 进程状态失败: {e}"));
                    *guard = None;
                }
            }
        }
        false
    }

    pub async fn start(self: &std::sync::Arc<Self>, app: &AppHandle) -> Result<(), String> {
        if self.is_running().await {
            return Ok(());
        }

        let cfg = config::load_config(app)?;
        let server_url = config::validate_server_url(&cfg.server_url)?;
        let api_key = keychain::load_api_key()?
            .ok_or_else(|| "尚未保存节点 API Key，请先配置并保存".to_string())?;

        let bins = binary_verify::resolve_binaries(&cfg.custom_ffmpeg, &cfg.custom_ffprobe);
        let (all_ok, checks) = binary_verify::verify_all_binaries(
            app,
            &bins,
            !cfg.custom_ffmpeg.trim().is_empty(),
        );
        if !all_ok {
            let failed: Vec<String> = checks
                .into_iter()
                .filter(|c| !c.exists || !c.checksum_ok)
                .map(|c| format!("{} (exists={}, sha_ok={})", c.name, c.exists, c.checksum_ok))
                .collect();
            let msg = format!("内置二进制自检未通过: {}", failed.join(", "));
            self.set_last_error(Some(msg.clone()));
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

        let mut child = cmd
            .spawn()
            .map_err(|e| format!("启动 nfm-media-worker Sidecar 失败: {e}"))?;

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
        let mut line = serde_json::to_string(&bootstrap)
            .map_err(|e| format!("序列化启动凭据失败: {e}"))?;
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
        tokio::spawn(async move {
            let mut reader = BufReader::new(stderr).lines();
            while let Ok(Some(l)) = reader.next_line().await {
                stderr_mgr.push_log("stderr", l);
            }
        });

        let mut stdout_reader = BufReader::new(stdout).lines();
        let ready_addr = tokio::time::timeout(Duration::from_secs(15), async {
            while let Ok(Some(l)) = stdout_reader.next_line().await {
                if let Ok(val) = serde_json::from_str::<serde_json::Value>(&l) {
                    if val.get("event").and_then(|v| v.as_str()) == Some("ipc_ready") {
                        if let Some(addr) = val.get("addr").and_then(|v| v.as_str()) {
                            return Ok::<String, String>(addr.to_string());
                        }
                    }
                }
                self.push_log("stdout", l);
            }
            Err("Sidecar 在返回 ipc_ready 前已退出，请查看运行日志".to_string())
        })
        .await
        .map_err(|_| "等待 Sidecar IPC 就绪超时（15 秒）".to_string())?;

        let ipc_addr = match ready_addr {
            Ok(addr) => addr,
            Err(e) => {
                let _ = child.kill().await;
                let _ = child.wait().await;
                self.set_last_error(Some(e.clone()));
                return Err(e);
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
        self.set_last_error(None);
        self.push_log("host", format!("Worker Sidecar 已启动，IPC 地址: {ipc_addr}"));
        Ok(())
    }

    pub async fn stop(&self) -> Result<(), String> {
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
                self.push_log("host", "Worker 优雅退出超时，强制终止子进程");
                let _ = proc.child.kill().await;
                let _ = proc.child.wait().await;
            }
        }
        self.push_log("host", "Worker Sidecar 已停止");
        Ok(())
    }

    async fn active_ipc(&self) -> Option<(String, String)> {
        let mut guard = self.process.lock().await;
        if let Some(active) = guard.as_mut() {
            if let Ok(None) = active.child.try_wait() {
                return Some((active.ipc_addr.clone(), active.ipc_token.clone()));
            }
            *guard = None;
        }
        None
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
        self.push_log("host", format!("已切换接单模式为: {mode}"));
        Ok(())
    }

    pub async fn apply_settings(&self, cfg: &config::DesktopConfig) -> Result<Option<bool>, String> {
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
                "运行策略已保存，等待当前任务结束后生效"
            } else {
                "运行策略已即时生效"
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

    pub async fn query_status(&self) -> SidecarStatus {
        let target = {
            let mut guard = self.process.lock().await;
            if let Some(active) = guard.as_mut() {
                match active.child.try_wait() {
                    Ok(None) => Some((active.ipc_addr.clone(), active.ipc_token.clone())),
                    Ok(Some(status)) => {
                        let msg = format!("Worker 进程意外退出 ({status})");
                        self.push_log("host", msg.clone());
                        if !status.success() {
                            self.set_last_error(Some(msg));
                        }
                        *guard = None;
                        None
                    }
                    Err(e) => {
                        self.set_last_error(Some(format!("读取 Worker 进程状态失败: {e}")));
                        *guard = None;
                        None
                    }
                }
            } else {
                None
            }
        };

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
        let (all_ok, binaries) = binary_verify::verify_all_binaries(
            app,
            &bins,
            !cfg.custom_ffmpeg.trim().is_empty(),
        );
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
            self.push_log("host", "节点运行中，已完成内置组件完整性校验");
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
                    self.push_log("host", "自检（doctor）通过");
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
                    self.push_log("host", format!("自检失败: {msg}"));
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
