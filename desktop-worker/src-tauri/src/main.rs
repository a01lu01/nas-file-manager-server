// 在 Windows 发布版中隐藏控制台黑窗
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

fn main() {
    nfm_media_worker_desktop_lib::run();
}
