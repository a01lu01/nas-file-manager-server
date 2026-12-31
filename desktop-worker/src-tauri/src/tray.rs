use crate::sidecar::SidecarManager;
use std::sync::Arc;
use tauri::menu::{Menu, MenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{App, Emitter, Manager};

struct UpdateItem(MenuItem<tauri::Wry>);

#[tauri::command]
pub fn update_menu_locale(app: tauri::AppHandle, locale: String) -> Result<(), String> {
    let label = match locale.as_str() {
        "en" => "Check for Updates…",
        "zh-TW" => "檢查更新…",
        _ => "检查更新…",
    };
    app.state::<UpdateItem>()
        .inner()
        .0
        .set_text(label)
        .map_err(|e| e.to_string())
}

pub fn setup_tray(app: &App) -> tauri::Result<()> {
    let show_item = MenuItem::with_id(app, "show", "打开控制台", true, None::<&str>)?;
    let pause_item = MenuItem::with_id(app, "pause", "暂停接单", true, None::<&str>)?;
    let resume_item = MenuItem::with_id(app, "resume", "恢复接单", true, None::<&str>)?;
    let quit_item = MenuItem::with_id(app, "quit", "退出并清理进程", true, None::<&str>)?;

    let updates = MenuItem::with_id(app, "update", "检查更新…", true, None::<&str>)?;
    let menu = Menu::with_items(
        app,
        &[&show_item, &pause_item, &resume_item, &updates, &quit_item],
    )?;
    app.manage(UpdateItem(updates));

    let mut builder = TrayIconBuilder::with_id("nfm-worker-tray")
        .menu(&menu)
        .tooltip("NFM Media Worker")
        .on_menu_event(|app_handle, event| match event.id.as_ref() {
            "show" | "update" => {
                if let Some(window) = app_handle.get_webview_window("main") {
                    let _ = window.unminimize();
                    if window.show().is_ok() {
                        let _ = window.emit("nfm-window-visible", true);
                    }
                    let _ = window.set_focus();
                    if event.id.as_ref() == "update" {
                        let _ = window.emit("nfm-check-updates", ());
                    }
                }
            }
            "pause" => {
                let manager = app_handle.state::<Arc<SidecarManager>>().inner().clone();
                tauri::async_runtime::spawn(async move {
                    let _ = manager.set_intake_mode("paused").await;
                });
            }
            "resume" => {
                let manager = app_handle.state::<Arc<SidecarManager>>().inner().clone();
                tauri::async_runtime::spawn(async move {
                    let _ = manager.set_intake_mode("auto").await;
                });
            }
            "quit" => {
                let manager = app_handle.state::<Arc<SidecarManager>>().inner().clone();
                let handle = app_handle.clone();
                tauri::async_runtime::spawn(async move {
                    let _ = manager.stop().await;
                    handle.exit(0);
                });
            }
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                let app_handle = tray.app_handle();
                if let Some(window) = app_handle.get_webview_window("main") {
                    let _ = window.unminimize();
                    if window.show().is_ok() {
                        let _ = window.emit("nfm-window-visible", true);
                    }
                    let _ = window.set_focus();
                }
            }
        });

    let icon = tauri::image::Image::from_bytes(include_bytes!("../icons/tray.png"))?;
    builder = builder.icon(icon);

    builder.build(app)?;
    Ok(())
}
