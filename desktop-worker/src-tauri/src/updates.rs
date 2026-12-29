use crate::binary_verify;
use serde_json::Value;
use std::{process::Stdio, time::Duration};
use tauri::{AppHandle, Manager};
use tokio::{process::Command, sync::Mutex};

static UPDATE_LOCK: Mutex<()> = Mutex::const_new(());

// A separate invocation of the bundled helper works when the node is stopped,
// unpaired or busy. Never accept a URL, executable or destination from JS.
#[tauri::command]
pub async fn worker_update(app: AppHandle, ticket: Option<String>) -> Result<Value, String> {
    let _guard = UPDATE_LOCK.try_lock().map_err(|_| "update_busy")?;
    let download = ticket.is_some();
    let helper = tauri::async_runtime::spawn_blocking({
        let app = app.clone();
        move || {
            let path = binary_verify::locate_bundled_binary("nfm-media-worker");
            let manifest = binary_verify::load_checksum_manifest(&app);
            let expected = manifest
                .binaries
                .get("nfm-media-worker")
                .ok_or("update_helper")?;
            if !path.is_absolute()
                || binary_verify::sha256_file(&path).as_ref().ok() != Some(expected)
            {
                return Err("update_helper");
            }
            Ok(path)
        }
    })
    .await
    .map_err(|_| "update_helper")??;
    let mut cmd = Command::new(helper);
    cmd.arg("update-check")
        .stdin(Stdio::null())
        .kill_on_drop(true)
        .env_remove("NFM_API_KEY")
        .env_remove("NFM_API_KEY_FILE");
    #[cfg(windows)]
    cmd.creation_flags(0x08000000);
    if let Some(ticket) = ticket {
        if ticket.len() != 64 || !ticket.bytes().all(|c| c.is_ascii_hexdigit()) {
            return Err("update_invalid".into());
        }
        let dir = app.path().download_dir().map_err(|_| "update_storage")?;
        cmd.arg(ticket).arg(dir);
    }
    let limit = Duration::from_secs(if download { 630 } else { 15 });
    let output = tokio::time::timeout(limit, cmd.output())
        .await
        .map_err(|_| "update_offline")?
        .map_err(|_| "update_helper")?;
    if !output.status.success() {
        let err: Value = serde_json::from_slice(&output.stderr).unwrap_or(Value::Null);
        return Err(err["code"]
            .as_str()
            .filter(|s| s.starts_with("update_"))
            .unwrap_or("update_helper")
            .to_owned());
    }
    serde_json::from_slice(&output.stdout).map_err(|_| "update_invalid".into())
}

#[tauri::command]
pub async fn install_update(
    app: AppHandle,
    manager: tauri::State<'_, std::sync::Arc<crate::SidecarManager>>,
    action: String,
    ticket: Option<String>,
) -> Result<Value, String> {
    let _guard = UPDATE_LOCK.try_lock().map_err(|_| "update_busy")?;
    let value = ticket.unwrap_or_default();
    if !matches!(action.as_str(), "start" | "cancel" | "status" | "commit")
        || (matches!(action.as_str(), "start" | "commit")
            && (value.len() != 64 || !value.bytes().all(|c| c.is_ascii_hexdigit())))
    {
        return Err("update_invalid".into());
    }
    let result = manager.update_action(&action, &value).await?;
    if result["phase"] == "switching" {
        // Only the worker can signal that its independent installer has
        // started and both slot ledgers are empty. Exit also stops Sidecar.
        app.exit(0);
    }
    Ok(result)
}
