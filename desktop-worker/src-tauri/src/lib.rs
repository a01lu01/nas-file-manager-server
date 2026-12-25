mod binary_verify;
mod commands;
mod config;
mod host_cpu;
mod keychain;
mod power;
mod sidecar;
mod tray;

use sidecar::SidecarManager;
use std::sync::Arc;
use tauri_plugin_autostart::MacosLauncher;

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    let manager = Arc::new(SidecarManager::new());
    let manager_for_setup = Arc::clone(&manager);
    let manager_for_exit = Arc::clone(&manager);

    let app = tauri::Builder::default()
        .plugin(tauri_plugin_autostart::init(
            MacosLauncher::LaunchAgent,
            None,
        ))
        .plugin(tauri_plugin_dialog::init())
        .manage(manager)
        .setup(move |app| {
            tray::setup_tray(app)?;
            power::spawn_power_monitor(app.handle().clone(), manager_for_setup);
            Ok(())
        })
        .on_window_event(|window, event| {
            // 关闭窗口时默认隐藏到菜单栏/托盘常驻，真正退出由托盘菜单「退出并清理进程」触发。
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let _ = window.hide();
            }
        })
        .invoke_handler(tauri::generate_handler![
            commands::get_config,
            commands::parse_pairing_code,
            commands::save_config,
            commands::start_worker,
            commands::stop_worker,
            commands::set_intake_mode,
            commands::run_doctor,
            commands::get_status,
            commands::get_logs,
            commands::clear_logs,
            commands::inspect_cache,
            commands::clear_cache,
            commands::run_probe,
        ])
        .build(tauri::generate_context!())
        .expect("构建 NFM Media Worker 桌面端失败");

    app.run(move |_app_handle, event| {
        if let tauri::RunEvent::Exit = event {
            tauri::async_runtime::block_on(async {
                let _ = manager_for_exit.stop().await;
            });
        }
    });
}
