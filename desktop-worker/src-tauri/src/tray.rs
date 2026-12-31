use crate::{notifications, sidecar::SidecarManager};
use serde_json::{json, Value};
use std::{
    collections::HashMap,
    sync::{Arc, Mutex},
};
use tauri::menu::{Menu, MenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{App, AppHandle, Emitter, Manager};

type Labels = HashMap<String, String>;
type Item = MenuItem<tauri::Wry>;
#[derive(Default)]
struct View {
    labels: Labels,
    last: HashMap<String, (String, bool)>,
    keys: [String; 2],
    token: String,
    timed: bool,
    manual: bool,
    error: Option<&'static str>,
}
struct Controls {
    items: HashMap<&'static str, Item>,
    view: Mutex<View>,
}

#[tauri::command]
pub fn update_menu_locale(app: AppHandle, labels: Labels) -> Result<(), String> {
    if labels.len() > 64 || labels.values().any(|s| s.len() > 240 || s.contains('\0')) {
        return Err("invalid".into());
    }
    let controls = app.state::<Controls>();
    let mut v = controls.view.lock().map_err(|_| "menu")?;
    v.labels = labels;
    Ok(())
}

fn show(app: &AppHandle, update: bool) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.unminimize();
        if window.show().is_ok() {
            let _ = window.emit("nfm-window-visible", true);
        }
        let _ = window.set_focus();
        if update {
            let _ = window.emit("nfm-check-updates", ());
        }
    }
}
pub fn dispatch(app: &AppHandle, action: &str, token: String) {
    let host = app.clone();
    let manager = host.state::<Arc<SidecarManager>>().inner().clone();
    let action = action.to_string();
    tauri::async_runtime::spawn(async move {
        let result = match action.as_str() {
            "paused" | "auto" | "manual" => manager.set_intake_mode(&action).await,
            _ => manager
                .post_control("control", &json!({"action":action,"token":token}))
                .await
                .map(|_| ()),
        };
        if let Err(e) = result {
            let controls = host.state::<Controls>();
            if let Ok(mut v) = controls.view.lock() {
                v.error = Some(match e.as_str() {
                    "yieldClosed" => "yieldClosed",
                    "offerGone" => "offerGone",
                    _ => "controlFailed",
                })
            };
        }
    });
}

fn click(app: &AppHandle, id: &str) {
    match id {
        "show" | "update" | "offer" => show(app, id == "update"),
        "quit" => {
            notifications::change([""; 5]);
            let manager = app.state::<Arc<SidecarManager>>().inner().clone();
            let host = app.clone();
            tauri::async_runtime::spawn(async move {
                let _ = manager.stop().await;
                host.exit(0);
            });
        }
        "pause" => dispatch(app, "paused", String::new()),
        "hour" => dispatch(app, "hour", String::new()),
        "resume" | "yield0" | "yield1" => {
            let controls = app.state::<Controls>();
            let Ok(v) = controls.view.lock() else {
                return;
            };
            if id == "resume" {
                dispatch(
                    app,
                    if v.timed {
                        "resume"
                    } else if v.manual {
                        "manual"
                    } else {
                        "auto"
                    },
                    String::new(),
                );
            } else {
                let key = &v.keys[usize::from(id == "yield1")];
                if !key.is_empty() {
                    dispatch(app, "yield", key.clone());
                }
            }
        }
        _ => {}
    }
}

fn eta(row: &Value, unknown: &str) -> String {
    let fmt = |s: u64| format!("{:02}:{:02}:{:02}", s / 3600, s / 60 % 60, s % 60);
    match (row["eta"]["low"].as_u64(), row["eta"]["high"].as_u64()) {
        (Some(low), Some(high)) => format!("{}–{}", fmt(low), fmt(high)),
        _ => unknown.into(),
    }
}

pub fn refresh(app: &AppHandle, snapshot: Option<Value>) {
    let handle = app.clone();
    // Native menu operations are main-thread-only. Reuse the same menu handles.
    let _ = app.run_on_main_thread(move || {
        let state = handle.state::<Controls>();
        let Ok(mut v) = state.view.lock() else {
            return;
        };
        if v.labels.is_empty() {
            return;
        }
        let labels = v.labels.clone();
        let t = |k: &str| labels.get(k).cloned().unwrap_or_else(|| "NFM Media".into());
        let set = |v: &mut View, id: &str, s: String, on: bool| {
            if v.last.get(id).is_some_and(|x| x.0 == s && x.1 == on) {
                return;
            }
            let Some(item) = state.items.get(id) else {
                return;
            };
            if item.set_text(&s).is_ok() && item.set_enabled(on).is_ok() {
                v.last.insert(id.to_owned(), (s, on));
            }
        };
        let active = snapshot.is_some();
        let s = snapshot.unwrap_or_default();
        let d = &s["decision"];
        let paused = s["mode"] == "paused";
        if active && !paused {
            v.manual = s["mode"] == "manual";
        }
        v.timed = d["until"].as_i64().unwrap_or(0) > 0;
        let timed = v.timed;
        let status = if let Some(code) = v.error.take() {
            t(code)
        } else if !active {
            t("trayStopped")
        } else if paused {
            t("intakePaused")
        } else if timed {
            let end = chrono::DateTime::from_timestamp_millis(d["until"].as_i64().unwrap_or(0))
                .map(|dt| dt.with_timezone(&chrono::Local).format("%H:%M").to_string())
                .unwrap_or_default();
            format!("{} {}", t("timedPause"), end)
        } else if let Some(block) = d["block"].as_str() {
            t(block)
        } else if let Some(msg) = d["notice"].as_str().filter(|m| labels.contains_key(*m)) {
            t(msg)
        } else if s["running"][0].is_null() {
            t("trayIdle")
        } else {
            "NFM Media".into()
        };
        set(&mut v, "show", t("trayShow"), true);
        set(&mut v, "status", status, false);
        set(&mut v, "update", t("updateCheck"), true);
        set(&mut v, "hour", t("pauseHour"), active && !paused && !timed);
        set(&mut v, "pause", t("intakePaused"), active && !paused);
        set(
            &mut v,
            "resume",
            t("trayResume"),
            active && (paused || timed),
        );
        set(&mut v, "quit", t("trayExit"), true);
        for i in 0..2 {
            let r = &s["running"][i];
            let name = r["taskNumber"]
                .as_str()
                .or_else(|| r["id"].as_str().and_then(|id| id.get(..8)))
                .unwrap_or("—");
            let phase = r["phase"].as_str().unwrap_or("prepare");
            let progress = match (r["done"].as_u64(), r["total"].as_u64()) {
                (Some(done), Some(total)) if total > 0 => {
                    format!(" {}%", done.saturating_mul(100) / total)
                }
                _ => String::new(),
            };
            let line = if r.is_null() {
                format!("{} · —", i + 1)
            } else {
                let remaining = if phase.starts_with("wait_") {
                    String::new()
                } else {
                    format!(
                        " · {} {}",
                        t("remainingTime"),
                        eta(r, &t("estimateUnknown"))
                    )
                };
                format!("{} · {}{}{}", name, t(phase), progress, remaining)
            };
            set(&mut v, &format!("row{i}"), line, false);
            let key = if r["canYield"] == true {
                r["key"].as_str().unwrap_or_default()
            } else {
                ""
            };
            v.keys[i] = key.into();
            set(
                &mut v,
                &format!("yield{i}"),
                format!("{} · {}", t("trayYield"), name),
                !key.is_empty(),
            );
        }
        let p = &d["offer"];
        let token = p["token"].as_str().unwrap_or("");
        set(
            &mut v,
            "offer",
            if token.is_empty() {
                t("askEach")
            } else {
                t("offerTitle")
            },
            !token.is_empty(),
        );
        if v.token != token {
            v.token = token.into();
            let desc = format!(
                "{} · {} · {} {}",
                t(p["kind"].as_str().unwrap_or("")),
                p["processor"].as_str().unwrap_or_default(),
                t("estimateJob"),
                eta(p, &t("estimateUnknown"))
            );
            notifications::change([
                token,
                &t("offerTitle"),
                &desc,
                &t("acceptJob"),
                &t("skipJob"),
            ]);
        }
    });
}
pub fn setup_tray(app: &App) -> tauri::Result<()> {
    notifications::initialize(app.handle());
    let menu = Menu::new(app)?;
    let mut items = HashMap::new();
    for (id, text) in [
        ("show", "打开控制台"),
        ("status", "NFM Media"),
        ("row0", "1 · —"),
        ("yield0", "立即让出 · —"),
        ("row1", "2 · —"),
        ("yield1", "立即让出 · —"),
        ("offer", "接单前逐项确认"),
        ("hour", "暂停 1 小时"),
        ("pause", "暂停接单"),
        ("resume", "恢复接单"),
        ("update", "检查更新…"),
        ("quit", "退出并清理进程"),
    ] {
        let item = MenuItem::with_id(
            app,
            id,
            text,
            matches!(id, "show" | "quit" | "update"),
            None::<&str>,
        )?;
        menu.append(&item)?;
        items.insert(id, item);
    }
    app.manage(Controls {
        items,
        view: Mutex::new(View::default()),
    });
    TrayIconBuilder::with_id("nfm-worker-tray")
        .menu(&menu)
        .tooltip("NFM Media Worker")
        .on_menu_event(|host, event| click(host, event.id.as_ref()))
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                show(tray.app_handle(), false)
            }
        })
        .icon(tauri::image::Image::from_bytes(include_bytes!(
            "../icons/tray.png"
        ))?)
        .build(app)?;
    Ok(())
}
#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn duration_range_or_unknown() {
        assert_eq!(eta(&Value::Null, "?"), "?");
        assert_eq!(
            eta(&json!({"eta":{"low":2,"high":3661}}), "?"),
            "00:00:02–01:01:01"
        );
    }
}
