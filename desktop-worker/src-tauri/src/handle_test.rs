// Windows-only test harness. The fixture invokes the production command
// handlers without a visible window, credentials, pairing, tray, or a NAS.
use super::*;
use crate::commands;
use std::sync::Arc;
use tauri::Manager;

#[link(name = "kernel32")]
extern "system" {
    fn GetProcessHandleCount(process: isize, count: *mut u32) -> i32;
}

fn handles() -> u32 {
    let mut count = 0;
    assert_ne!(unsafe { GetProcessHandleCount(-1, &mut count) }, 0);
    count
}

#[tauri::command]
fn measure_handles(app: AppHandle, mode: String, group: u32) {
    let n = handles();
    eprintln!("shell mode={mode} group={group} handles={n}");
    let values = app.state::<StdMutex<Vec<u32>>>();
    let mut counts = values.lock().unwrap();
    if group == 0 {
        counts.clear();
    }
    counts.push(n);
    if mode == "error" || (counts.len() == 5 && n > counts[0] + 64 && n > counts[2] + 32) {
        app.exit(2);
    } else if mode == "done" {
        app.exit(0);
    }
}

#[test]
#[ignore = "requires the isolated IPC fixture and an embedded WebView2 runtime"]
fn windows_shell_handles() {
    let manager = Arc::new(SidecarManager::new());
    for _ in 0..80 {
        manager.push_log("host", "started");
    }
    tauri::async_runtime::block_on(async {
        let mut child = Command::new(std::env::var_os("NFM_HANDLE_TEST_BIN").unwrap())
            .arg("-test.run=^TestHandleStatusPeer$")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .kill_on_drop(true)
            .spawn()
            .unwrap();
        let mut lines = BufReader::new(child.stdout.take().unwrap()).lines();
        let line = lines.next_line().await.unwrap().unwrap();
        let ipc_addr = ready_address(&line).unwrap().unwrap();
        *manager.process.lock().await = Some(ActiveProcess {
            _stdin: child.stdin.take(),
            child,
            ipc_addr,
            ipc_token: "t".repeat(48),
            cpu_task: None,
        });
    });
    manager.sample_handles();
    let mut ctx = tauri::generate_context!();
    ctx.config_mut().app.windows.clear();
    let app = tauri::Builder::default()
        .any_thread()
        .manage(manager.clone())
        .manage(StdMutex::new(Vec::<u32>::new()))
        .invoke_handler(tauri::generate_handler![
            commands::runtime_snapshot,
            commands::get_status,
            commands::get_logs,
            measure_handles
        ])
        .setup(|app| {
            let app_handle = app.handle().clone();
            std::thread::spawn(move || {
                std::thread::sleep(Duration::from_secs(100));
                app_handle.exit(3);
            });
            tauri::WebviewWindowBuilder::new(
                app,
                "main",
                tauri::WebviewUrl::App("index.html".into()),
            )
            .visible(false)
            .build()?;
            Ok(())
        })
        .build(ctx)
        .unwrap();
    let exit = app.run_return(|_, _| {});
    tauri::async_runtime::block_on(manager.stop()).unwrap();
    assert_eq!(exit, 0);
}
