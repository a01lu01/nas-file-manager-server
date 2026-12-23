use crate::config::{self, DesktopConfig, DesktopConfigView, ParsedPairingCode, SaveConfigInput};
use crate::keychain;
use crate::sidecar::{DoctorReport, LogEntry, SidecarManager, SidecarStatus};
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
    })
}

#[tauri::command]
pub fn parse_pairing_code(code: String) -> Result<ParsedPairingCode, String> {
    config::parse_pairing_code(&code)
}

#[tauri::command]
pub fn save_config(app: AppHandle, input: SaveConfigInput) -> Result<(), String> {
    let server_url = config::validate_server_url(&input.server_url)?;
    if let Some(ref key) = input.api_key {
        if !key.trim().is_empty() {
            keychain::store_api_key(key)?;
        }
    }

    let cfg = DesktopConfig {
        server_url,
        server_instance: input.server_instance.trim().to_string(),
        node_id: input.node_id.trim().to_string(),
        node_label: input.node_label.trim().to_string(),
        work_dir: input.work_dir.trim().to_string(),
        threads: input.threads,
        quota_gib: input.quota_gib.max(8),
        auto_start: input.auto_start,
        custom_ffmpeg: input.custom_ffmpeg.trim().to_string(),
        custom_ffprobe: input.custom_ffprobe.trim().to_string(),
    };
    config::save_config_file(&app, &cfg)?;

    let autolaunch = app.autolaunch();
    if cfg.auto_start {
        let _ = autolaunch.enable();
    } else {
        let _ = autolaunch.disable();
    }

    Ok(())
}

#[tauri::command]
pub async fn start_worker(
    app: AppHandle,
    manager: State<'_, Arc<SidecarManager>>,
) -> Result<(), String> {
    manager.inner().start(&app).await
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
