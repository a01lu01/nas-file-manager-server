use crate::config::{self, DesktopConfig, DesktopConfigView, ParsedPairingCode, SaveConfigInput};
use crate::keychain;
use crate::sidecar::{
    CacheSummary, DoctorReport, LogEntry, ProbeResult, SaveConfigResult, SidecarManager,
    SidecarStatus,
};
use std::sync::Arc;
use tauri::{AppHandle, State};
use tauri_plugin_autostart::ManagerExt;

#[tauri::command]
pub fn get_config(app: AppHandle) -> Result<DesktopConfigView, String> {
    let cfg = config::load_config(&app)?;
    let auto_start = app
        .autolaunch()
        .is_enabled()
        .unwrap_or(cfg.auto_start);
    Ok(DesktopConfigView {
        server_url: cfg.server_url,
        server_instance: cfg.server_instance,
        node_id: cfg.node_id,
        node_label: cfg.node_label,
        work_dir: cfg.work_dir,
        threads: cfg.threads,
        quota_gib: cfg.quota_gib,
        auto_start,
        has_api_key: keychain::has_api_key(),
        custom_ffmpeg: cfg.custom_ffmpeg,
        custom_ffprobe: cfg.custom_ffprobe,
        policy: cfg.policy,
    })
}

#[tauri::command]
pub fn parse_pairing_code(code: String) -> Result<ParsedPairingCode, String> {
    config::parse_pairing_code(&code)
}

#[tauri::command]
pub async fn save_config(
    app: AppHandle,
    input: SaveConfigInput,
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<SaveConfigResult, String> {
    let server_url = config::validate_server_url(&input.server_url)?;
    let prev = config::load_config(&app).unwrap_or_default();
    let api_key_changed = input
        .api_key
        .as_deref()
        .map(|k| !k.trim().is_empty())
        .unwrap_or(false);
    if let Some(ref key) = input.api_key {
        if !key.trim().is_empty() {
            keychain::store_api_key(key)?;
        }
    }

    let cfg = DesktopConfig {
        server_url: server_url.clone(),
        server_instance: input.server_instance.trim().to_string(),
        node_id: input.node_id.trim().to_string(),
        node_label: input.node_label.trim().to_string(),
        work_dir: input.work_dir.trim().to_string(),
        threads: input.threads,
        quota_gib: input.quota_gib.clamp(8, 4096),
        auto_start: input.auto_start,
        custom_ffmpeg: input.custom_ffmpeg.trim().to_string(),
        custom_ffprobe: input.custom_ffprobe.trim().to_string(),
        policy: input.policy,
    };
    config::save_config_file(&app, &cfg)?;

    let autolaunch = app.autolaunch();
    if cfg.auto_start {
        let _ = autolaunch.enable();
    } else {
        let _ = autolaunch.disable();
    }

    let restart_required = api_key_changed
        || prev.server_url.trim() != server_url
        || prev.work_dir.trim() != cfg.work_dir
        || prev.custom_ffmpeg.trim() != cfg.custom_ffmpeg
        || prev.custom_ffprobe.trim() != cfg.custom_ffprobe;

    if !manager.inner().is_running().await {
        return Ok(SaveConfigResult {
            applied_live: false,
            pending: false,
            restart_required: false,
        });
    }
    if restart_required {
        return Ok(SaveConfigResult {
            applied_live: false,
            pending: false,
            restart_required: true,
        });
    }

    match manager.inner().apply_settings(&cfg).await? {
        Some(pending) => Ok(SaveConfigResult {
            applied_live: true,
            pending,
            restart_required: false,
        }),
        None => Ok(SaveConfigResult {
            applied_live: false,
            pending: false,
            restart_required: false,
        }),
    }
}

#[tauri::command]
pub async fn inspect_cache(
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<CacheSummary, String> {
    manager.inner().cache_action("inspect", false).await
}

#[tauri::command]
pub async fn clear_cache(
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<CacheSummary, String> {
    manager.inner().cache_action("clear", true).await
}

#[tauri::command]
pub async fn run_probe(
    probe: String,
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<ProbeResult, String> {
    manager.inner().run_probe(&probe).await
}

#[tauri::command]
pub async fn start_worker(
    app: AppHandle,
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<(), String> {
    manager.inner().start(&app, "manual", manager.stop_epoch()).await
}

#[tauri::command]
pub async fn stop_worker(manager: State<'_, Arc<SidecarManager>>) -> Result<(), String> {
    manager.inner().stop().await
}

#[tauri::command]
pub async fn set_intake_mode(
    mode: String,
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<(), String> {
    manager.inner().set_intake_mode(&mode).await
}

#[tauri::command]
pub async fn run_doctor(
    app: AppHandle,
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<DoctorReport, String> {
    Ok(manager.inner().run_doctor(&app).await)
}

#[tauri::command]
pub async fn runtime_snapshot(
    manager: State<'_, Arc<SidecarManager>>,
    known: Option<u64>,
) -> Result<crate::sidecar::RuntimeSnapshot, String> {
    Ok(manager.inner().runtime_snapshot(known).await)
}

#[tauri::command]
pub async fn get_status(
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<SidecarStatus, String> {
    Ok(manager.inner().query_status().await)
}

#[tauri::command]
pub fn get_logs(manager: State<'_, Arc<SidecarManager>>) -> Vec<LogEntry> {
    manager.inner().get_logs()
}

#[tauri::command]
pub fn clear_logs(manager: State<'_, Arc<SidecarManager>>) {
    manager.inner().clear_logs();
}

#[tauri::command]
pub async fn edit_history(
    manager: State<'_, Arc<SidecarManager>>,
    edit: serde_json::Value,
) -> Result<(), String> {
    manager
        .inner()
        .post_control("history", &edit)
        .await
        .map(|_| ())
}

#[tauri::command]
pub async fn desktop_control(
    manager: State<'_, Arc<SidecarManager>>,
    action: serde_json::Value,
) -> Result<(), String> {
    // Power observations only come from the native monitor.
    match action["action"].as_str() {
        Some("settings" | "hour" | "resume" | "dismiss" | "accept" | "skip" | "yield") => manager
            .inner()
            .post_control("control", &action)
            .await
            .map(|_| ()),
        _ => Err("invalid".into()),
    }
}
