mod binary_verify;
mod commands;
mod config;
#[cfg(any(windows, test))]
mod handle_stats;
mod host_cpu;
mod keychain;
mod notifications;
mod power;
mod runtime_log;
mod sidecar;
mod tray;
mod updates;

use sidecar::SidecarManager;
use std::sync::Arc;
use tauri::Emitter;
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
            power::spawn_power_monitor(app.handle().clone(), Arc::clone(&manager_for_setup));
            // 启动时自动检测已配对凭据并异步拉起节点，避免阻塞或崩溃主窗口。
            let auto_handle = app.handle().clone();
            let auto_mgr = Arc::clone(&manager_for_setup);
            let epoch = auto_mgr.stop_epoch();
            tauri::async_runtime::spawn(async move {
                let configured = config::load_config(&auto_handle)
                    .map(|c| !c.server_url.trim().is_empty())
                    .unwrap_or(false);
                if configured && keychain::has_api_key() {
                    let _ = auto_mgr.start(&auto_handle, "auto", epoch).await;
                }
            });
            Ok(())
        })
        .on_window_event(|window, event| {
            // 关闭窗口时默认隐藏到菜单栏/托盘常驻，真正退出由托盘菜单「退出并清理进程」触发。
            if let tauri::WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                if window.hide().is_ok() {
                    let _ = window.emit("nfm-window-visible", false);
                }
            }
        })
        .invoke_handler(tauri::generate_handler![
            updates::worker_update,
            updates::install_update,
            tray::update_menu_locale,
            commands::edit_history,
            commands::desktop_control,
            commands::get_config,
            commands::parse_pairing_code,
            commands::save_config,
            commands::start_worker,
            commands::stop_worker,
            commands::set_intake_mode,
            commands::run_doctor,
            commands::runtime_snapshot,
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
