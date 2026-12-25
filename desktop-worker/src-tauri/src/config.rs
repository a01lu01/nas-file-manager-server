use base64::engine::general_purpose::{URL_SAFE, URL_SAFE_NO_PAD};
use base64::Engine;
use serde::{Deserialize, Serialize};
use std::fs;
use std::path::{Path, PathBuf};
use tauri::{AppHandle, Manager};
use url::Url;

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
pub struct TimeWindow {
    pub start: String,
    pub end: String,
    #[serde(default = "default_timezone")]
    pub timezone: String,
}

#[derive(Debug, Clone, Serialize, Deserialize, PartialEq)]
#[serde(default)]
pub struct DesktopPolicyConfig {
    pub jobs: Vec<String>,
    pub hours: Option<TimeWindow>,
    pub encode_threads: usize,
    pub max_load: u8,
    pub memory_gib: u64,
    pub timeout_s: u64,
    pub x264: bool,
    pub x265: bool,
    pub gpu_enabled: bool,
    pub gpu_backend: String,
    pub gpu_device: i32,
    pub gpu_quality: u8,
    pub gpu_preset: String,
    pub gpu_min_vram_mib: u32,
    pub gpu_fallback_cpu: bool,
    pub gpu_hours: Option<TimeWindow>,
    pub reserve_gib: u64,
    pub cache_hours: u32,
    pub reuse: bool,
    pub auto_clean: bool,
    pub rate_mib_s: u64,
    pub range_kib: u64,
    pub gallery_wait_s: u32,
}

fn default_timezone() -> String {
    "Asia/Shanghai".to_string()
}

fn default_jobs() -> Vec<String> {
    vec![
        "verification".to_string(),
        "encoding".to_string(),
        "assessment".to_string(),
        "automatic_encoding".to_string(),
        "preview".to_string(),
        "heif".to_string(),
    ]
}

impl Default for DesktopPolicyConfig {
    fn default() -> Self {
        Self {
            jobs: default_jobs(),
            hours: None,
            encode_threads: 0,
            max_load: 75,
            memory_gib: 4,
            timeout_s: 14400,
            x264: true,
            x265: true,
            gpu_enabled: true,
            gpu_backend: "auto".to_string(),
            gpu_device: -1,
            gpu_quality: 26,
            gpu_preset: "balanced".to_string(),
            gpu_min_vram_mib: 0,
            gpu_fallback_cpu: true,
            gpu_hours: None,
            reserve_gib: 8,
            cache_hours: 24,
            reuse: true,
            auto_clean: true,
            rate_mib_s: 24,
            range_kib: 4096,
            gallery_wait_s: 4,
        }
    }
}

/// 保存在本地的非敏感桌面端配置（节点密钥绝不写入此文件，仅存入系统 Keychain / Credential Manager）。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct DesktopConfig {
    pub server_url: String,
    #[serde(default)]
    pub server_instance: String,
    #[serde(default)]
    pub node_id: String,
    #[serde(default)]
    pub node_label: String,
    #[serde(default)]
    pub work_dir: String,
    #[serde(default)]
    pub threads: usize,
    #[serde(default = "default_quota_gib")]
    pub quota_gib: u64,
    #[serde(default)]
    pub auto_start: bool,
    #[serde(default)]
    pub custom_ffmpeg: String,
    #[serde(default)]
    pub custom_ffprobe: String,
    #[serde(default)]
    pub policy: DesktopPolicyConfig,
}

fn default_quota_gib() -> u64 {
    64
}

impl Default for DesktopConfig {
    fn default() -> Self {
        Self {
            server_url: String::new(),
            server_instance: String::new(),
            node_id: String::new(),
            node_label: default_hostname(),
            work_dir: String::new(),
            threads: 0,
            quota_gib: default_quota_gib(),
            auto_start: false,
            custom_ffmpeg: String::new(),
            custom_ffprobe: String::new(),
            policy: DesktopPolicyConfig::default(),
        }
    }
}

#[derive(Debug, Clone, Serialize)]
pub struct DesktopConfigView {
    pub server_url: String,
    pub server_instance: String,
    pub node_id: String,
    pub node_label: String,
    pub work_dir: String,
    pub threads: usize,
    pub quota_gib: u64,
    pub auto_start: bool,
    pub has_api_key: bool,
    pub custom_ffmpeg: String,
    pub custom_ffprobe: String,
    pub policy: DesktopPolicyConfig,
}

#[derive(Debug, Clone, Deserialize)]
pub struct SaveConfigInput {
    pub server_url: String,
    #[serde(default)]
    pub server_instance: String,
    #[serde(default)]
    pub node_id: String,
    #[serde(default)]
    pub node_label: String,
    #[serde(default)]
    pub work_dir: String,
    #[serde(default)]
    pub threads: usize,
    #[serde(default = "default_quota_gib")]
    pub quota_gib: u64,
    #[serde(default)]
    pub auto_start: bool,
    pub api_key: Option<String>,
    #[serde(default)]
    pub custom_ffmpeg: String,
    #[serde(default)]
    pub custom_ffprobe: String,
    #[serde(default)]
    pub policy: DesktopPolicyConfig,
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ParsedPairingCode {
    pub url: String,
    #[serde(default)]
    pub instance_id: String,
    #[serde(default)]
    pub node_id: String,
    pub key: String,
    #[serde(default)]
    pub label: String,
}

fn default_hostname() -> String {
    std::env::var("COMPUTERNAME")
        .or_else(|_| std::env::var("HOSTNAME"))
        .unwrap_or_else(|_| "office-desktop".to_string())
}

pub fn app_data_root(app: &AppHandle) -> Result<PathBuf, String> {
    let dir = app
        .path()
        .app_data_dir()
        .map_err(|e| format!("无法获取应用数据目录: {e}"))?;
    fs::create_dir_all(&dir).map_err(|e| format!("无法创建应用数据目录: {e}"))?;
    Ok(dir)
}

pub fn config_file_path(app: &AppHandle) -> Result<PathBuf, String> {
    Ok(app_data_root(app)?.join("desktop-config.json"))
}

pub fn load_config(app: &AppHandle) -> Result<DesktopConfig, String> {
    let path = config_file_path(app)?;
    if !path.exists() {
        return Ok(DesktopConfig::default());
    }
    let raw = fs::read_to_string(&path).map_err(|e| format!("读取配置失败: {e}"))?;
    serde_json::from_str(&raw).map_err(|e| format!("解析配置失败: {e}"))
}

pub fn save_config_file(app: &AppHandle, cfg: &DesktopConfig) -> Result<(), String> {
    let path = config_file_path(app)?;
    let raw = serde_json::to_string_pretty(cfg).map_err(|e| format!("序列化配置失败: {e}"))?;
    fs::write(&path, raw).map_err(|e| format!("写入配置失败: {e}"))
}

/// 校验并规范化 NAS HTTPS 地址，强制要求 https://。
pub fn validate_server_url(raw: &str) -> Result<String, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() {
        return Err("请填写 NAS HTTPS 地址".to_string());
    }
    let parsed = Url::parse(trimmed).map_err(|e| format!("NAS 地址格式无效: {e}"))?;
    if parsed.scheme() != "https" {
        return Err("安全策略要求 NAS 地址必须使用 https://".to_string());
    }
    if parsed.host_str().unwrap_or("").is_empty() {
        return Err("NAS 地址缺少主机名".to_string());
    }
    Ok(trimmed.to_string())
}

/// 解析一键配对串：nfm-worker://pair?v=1&data=<base64url(JSON)>
pub fn parse_pairing_code(raw: &str) -> Result<ParsedPairingCode, String> {
    let trimmed = raw.trim();
    let parsed_url = Url::parse(trimmed).map_err(|e| format!("配对串格式无效: {e}"))?;
    if parsed_url.scheme() != "nfm-worker" || parsed_url.host_str() != Some("pair") {
        return Err("配对串必须以 nfm-worker://pair 开头".to_string());
    }
    let mut data_b64 = None;
    for (k, v) in parsed_url.query_pairs() {
        if k == "data" {
            data_b64 = Some(v.into_owned());
        }
    }
    let encoded = data_b64.ok_or_else(|| "配对串缺少 data 参数".to_string())?;
    let bytes = URL_SAFE_NO_PAD
        .decode(encoded.as_bytes())
        .or_else(|_| URL_SAFE.decode(encoded.as_bytes()))
        .map_err(|e| format!("配对串 Base64URL 解码失败: {e}"))?;
    let payload: ParsedPairingCode =
        serde_json::from_slice(&bytes).map_err(|e| format!("配对串 JSON 解析失败: {e}"))?;
    validate_server_url(&payload.url)?;
    if payload.key.trim().len() < 16 {
        return Err("配对串中的节点密钥无效".to_string());
    }
    Ok(payload)
}

/// 解析或创建实际工作区（返回 mount_dir 与 work_dir，确保满足 Go Worker 的 pathWithin 与 0700 权限要求）。
pub fn prepare_work_directories(
    app: &AppHandle,
    cfg: &DesktopConfig,
) -> Result<(PathBuf, PathBuf), String> {
    let base = if cfg.work_dir.trim().is_empty() {
        app_data_root(app)?.join("workspace")
    } else {
        PathBuf::from(cfg.work_dir.trim())
    };
    fs::create_dir_all(&base).map_err(|e| format!("创建工作区根目录失败: {e}"))?;
    let canonical_base = fs::canonicalize(&base).unwrap_or(base);
    let work_dir = canonical_base.join("work");
    fs::create_dir_all(&work_dir).map_err(|e| format!("创建工作区子目录失败: {e}"))?;

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(&work_dir, fs::Permissions::from_mode(0o700));
    }

    let canonical_work = fs::canonicalize(&work_dir).unwrap_or(work_dir);
    // Windows 下 fs::canonicalize 返回 \\?\ 前缀，去掉该前缀以与 Go filepath.Clean/EvalSymlinks 保持一致。
    Ok((
        strip_windows_verbatim(canonical_base),
        strip_windows_verbatim(canonical_work),
    ))
}

fn strip_windows_verbatim(path: PathBuf) -> PathBuf {
    #[cfg(windows)]
    {
        if let Some(s) = path.to_str() {
            if let Some(stripped) = s.strip_prefix(r"\\?\") {
                return PathBuf::from(stripped);
            }
        }
    }
    path
}

/// 将桌面配置转换为 Go Sidecar 回环 IPC 接受的 desktopPolicyPayload JSON。
pub fn to_ipc_policy_payload(cfg: &DesktopConfig) -> serde_json::Value {
    let p = &cfg.policy;
    let cache_hours = p.cache_hours.min(8760);
    serde_json::json!({
        "node_label": cfg.node_label.trim(),
        "threads": cfg.threads,
        "quota_gib": cfg.quota_gib.clamp(8, 4096),
        "jobs": p.jobs,
        "hours": p.hours,
        "encode_threads": p.encode_threads,
        "max_load": p.max_load.min(100),
        "memory_gib": p.memory_gib.min(1024),
        "timeout_s": p.timeout_s.clamp(30, 86400),
        "x264": p.x264,
        "x265": p.x265,
        "gpu_enabled": p.gpu_enabled,
        "gpu_backend": if p.gpu_backend.trim().is_empty() { "auto" } else { p.gpu_backend.trim() },
        "gpu_device": p.gpu_device.clamp(-1, 65535),
        "gpu_quality": p.gpu_quality.clamp(1, 51),
        "gpu_preset": if p.gpu_preset.trim().is_empty() { "balanced" } else { p.gpu_preset.trim() },
        "gpu_min_vram_mib": p.gpu_min_vram_mib.min(8192),
        "gpu_fallback_cpu": p.gpu_fallback_cpu,
        "gpu_hours": p.gpu_hours,
        "reserve_gib": p.reserve_gib.clamp(1, 4096),
        "cache_hours": cache_hours,
        "reuse": p.reuse && cache_hours > 0,
        "auto_clean": p.auto_clean && cache_hours > 0,
        "rate_mib_s": p.rate_mib_s.clamp(1, 256),
        "range_kib": p.range_kib.clamp(256, 8192),
        "gallery_wait_s": p.gallery_wait_s.min(10),
    })
}

/// 生成供 Go Worker 读取的非敏感 JSON 配置文件路径。
pub fn write_worker_runtime_config(
    app: &AppHandle,
    cfg: &DesktopConfig,
    ffmpeg_path: &Path,
    ffprobe_path: &Path,
    tool_version: &str,
) -> Result<PathBuf, String> {
    let (mount_dir, work_dir) = prepare_work_directories(app, cfg)?;
    let logical_cpus = std::thread::available_parallelism()
        .map(|n| n.get())
        .unwrap_or(4);
    let threads = if cfg.threads > 0 {
        cfg.threads.min(logical_cpus)
    } else {
        // 默认保留部分核心给办公前台，Apple Silicon / Windows 均取安全子集
        (logical_cpus / 2).clamp(2, 6).min(logical_cpus)
    };
    let quota_bytes = cfg.quota_gib.clamp(8, 4096) * 1024 * 1024 * 1024;
    let reserve_bytes = cfg.policy.reserve_gib.clamp(1, 4096) * 1024 * 1024 * 1024;
    let memory_reserve_bytes = cfg.policy.memory_gib.min(1024) * 1024 * 1024 * 1024;
    let range_bytes = cfg.policy.range_kib.clamp(256, 8192) * 1024;
    let rate_bytes = cfg.policy.rate_mib_s.clamp(1, 256) * 1024 * 1024;
    let cache_hours = cfg.policy.cache_hours.min(8760);
    let gallery_wait = cfg.policy.gallery_wait_s.min(10);
    let timeout_s = cfg.policy.timeout_s.clamp(30, 86400);
    let cpu_list = if logical_cpus <= 1 {
        "0".to_string()
    } else {
        format!("0-{}", logical_cpus - 1)
    };
    let runtime_json = serde_json::json!({
        "node_protocol": "managed",
        "completed_cache_hours": cache_hours,
        "work_mount": mount_dir.to_string_lossy(),
        "work_directory": work_dir.to_string_lossy(),
        "work_quota_bytes": quota_bytes,
        "disk_reserve_bytes": reserve_bytes,
        "memory_reserve_bytes": memory_reserve_bytes,
        "range_bytes": range_bytes,
        "rate_bytes_per_second": rate_bytes,
        "gallery_wait_seconds": gallery_wait,
        "ffmpeg": ffmpeg_path.to_string_lossy(),
        "ffprobe": ffprobe_path.to_string_lossy(),
        "tool_version": tool_version,
        "cpu_list": cpu_list,
        "decode_threads": threads,
        "decode_timeout_seconds": timeout_s
    });
    let path = app_data_root(app)?.join("worker-runtime.json");
    let content = serde_json::to_string_pretty(&runtime_json)
        .map_err(|e| format!("生成运行配置失败: {e}"))?;
    fs::write(&path, content).map_err(|e| format!("写入运行配置失败: {e}"))?;
    Ok(path)
}
