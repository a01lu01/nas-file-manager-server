use crate::sidecar::SidecarManager;
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime};
use tauri::AppHandle;

const SLEEP_JUMP_THRESHOLD_SECS: u64 = 20;
const WAKE_COOLDOWN_SECS: u64 = 60;

/// 跨平台系统休眠/合盖唤醒监听任务。
/// 通过对比单调时钟与系统挂钟差值检测挂起恢复（兼容 macOS 与 Windows，无需不稳定 FFI）：
/// 唤醒后若检测到 Worker 此前在运行，立即清理旧 Sidecar 进程树并进入 60 秒冷却期再自动恢复。
pub fn spawn_power_monitor(app: AppHandle, manager: Arc<SidecarManager>) {
    tauri::async_runtime::spawn(async move {
        let mut last_wall = SystemTime::now();
        let mut last_mono = Instant::now();
        let mut interval = tokio::time::interval(Duration::from_secs(1));
        #[cfg(windows)]
        let mut next_sample = Instant::now();
        loop {
            interval.tick().await;
            #[cfg(windows)]
            if Instant::now() >= next_sample {
                manager.sample_handles();
                next_sample = Instant::now() + Duration::from_secs(60);
            }
            let now_wall = SystemTime::now();
            let now_mono = Instant::now();

            let mono_elapsed = now_mono.saturating_duration_since(last_mono).as_secs();
            let wall_elapsed = now_wall
                .duration_since(last_wall)
                .map(|d| d.as_secs())
                .unwrap_or(0);

            last_wall = now_wall;
            last_mono = now_mono;

            if wall_elapsed > mono_elapsed.saturating_add(SLEEP_JUMP_THRESHOLD_SECS) {
                let was_running = manager.is_running().await;
                manager.push_log("host", "wake");

                if was_running {
                    manager.set_power_state("sleeping", None);
                    let _ = manager.stop().await;
                    manager.set_power_state(
                        "cooldown",
                        Some(Duration::from_secs(WAKE_COOLDOWN_SECS)),
                    );
                    let epoch = manager.stop_epoch();
                    manager.push_log("host", "cooldown");
                    tokio::time::sleep(Duration::from_secs(WAKE_COOLDOWN_SECS)).await;
                    manager.set_power_state("normal", None);
                    let _ = manager.start(&app, "wake", epoch).await;
                }
            }
        }
    });
}
