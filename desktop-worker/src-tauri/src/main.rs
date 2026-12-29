// 在 Windows 发布版中隐藏控制台黑窗
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

// The independent updater copies this executable into its private staging
// directory. Exchange whole bundles atomically, including on rollback.
#[cfg(target_os = "macos")]
fn exchange(exe: &std::path::Path) -> std::io::Result<()> {
    use std::{ffi::CString, os::unix::ffi::OsStrExt};
    extern "C" {
        fn renamex_np(
            from: *const std::ffi::c_char,
            to: *const std::ffi::c_char,
            flags: u32,
        ) -> i32;
    }
    let stage = exe.parent().ok_or(std::io::ErrorKind::InvalidInput)?;
    let root = stage.parent().ok_or(std::io::ErrorKind::InvalidInput)?;
    if !exe.ends_with("exchange")
        || !root.ends_with(".nfm-media-worker-updates")
        || !stage
            .file_name()
            .unwrap_or_default()
            .as_bytes()
            .starts_with(b"stage-")
    {
        return Err(std::io::ErrorKind::InvalidInput.into());
    }
    let old = root.parent().unwrap().join("NFM Media Worker.app");
    let new = stage.join("next.app");
    for app in [&old, &new] {
        if !app.symlink_metadata()?.is_dir()
            || !app.join("Contents/MacOS/nfm-media-worker").is_file()
        {
            return Err(std::io::ErrorKind::InvalidInput.into());
        }
    }
    let a = CString::new(old.as_os_str().as_bytes())?;
    let b = CString::new(new.as_os_str().as_bytes())?;
    const RENAME_SWAP: u32 = 2;
    // SAFETY: both NUL-terminated paths live for the entire system call.
    if unsafe { renamex_np(a.as_ptr(), b.as_ptr(), RENAME_SWAP) } != 0 {
        return Err(std::io::Error::last_os_error());
    }
    Ok(())
}
// The executable is the last Windows file switched. If the machine lost
// power during an earlier step, the old shell can restore the original
// helper/tool set before it verifies or launches a sidecar.
#[cfg(any(windows, test))]
fn recover_windows(exe: &std::path::Path) -> std::io::Result<()> {
    use std::fs;
    use std::path::Path;
    let dir = exe.parent().ok_or(std::io::ErrorKind::InvalidInput)?;
    let base = dir.join(".nfm-updates");
    let pending = base.join("pending.json");
    if !pending.try_exists()? {
        return Ok(());
    }
    let data: serde_json::Value = serde_json::from_slice(&fs::read(pending)?)?;
    let stage = Path::new(
        data["Stage"]
            .as_str()
            .ok_or(std::io::ErrorKind::InvalidData)?,
    );
    if stage.parent() != Some(base.as_path())
        || !stage
            .file_name()
            .unwrap_or_default()
            .to_string_lossy()
            .starts_with("stage-")
        || stage.canonicalize()?.parent() != Some(base.canonicalize()?.as_path())
    {
        return Err(std::io::ErrorKind::InvalidData.into());
    }
    // A completed switch is decided by the local IPC health handshake.
    if !stage.join("nfm-media-worker-desktop.exe").try_exists()? {
        return Ok(());
    }
    let guard = fs::OpenOptions::new()
        .read(true)
        .write(true)
        .create(true)
        .truncate(false)
        .open(base.join("transaction.lock"))?;
    guard
        .try_lock()
        .map_err(|_| std::io::ErrorKind::WouldBlock)?;
    for name in [
        "nfm-media-worker.exe",
        "ffmpeg.exe",
        "ffprobe.exe",
        "resources/sidecar-checksums.json",
        "_up_/THIRD_PARTY_LICENSES.md",
    ] {
        let backup = stage.join("previous").join(name);
        if stage.join(name).try_exists()? || !backup.try_exists()? {
            continue;
        }
        if !backup.symlink_metadata()?.is_file() {
            return Err(std::io::ErrorKind::InvalidData.into());
        }
        fs::rename(backup, dir.join(name))?;
    }
    Ok(())
}

fn main() {
    #[cfg(windows)]
    if std::env::current_exe()
        .and_then(|p| recover_windows(&p))
        .is_err()
    {
        std::process::exit(1);
    }
    #[cfg(target_os = "macos")]
    if std::env::args_os().nth(1).as_deref() == Some(std::ffi::OsStr::new("--nfm-exchange")) {
        std::process::exit(
            if std::env::current_exe().and_then(|p| exchange(&p)).is_ok() {
                0
            } else {
                1
            },
        );
    }
    nfm_media_worker_desktop_lib::run();
}

#[cfg(test)]
mod tests {
    use std::fs;
    #[test]
    fn interrupted_windows_replace_repairs_only_installed_files() {
        let dir = std::env::temp_dir().join(format!("nfm-stage-test-{}", rand::random::<u64>()));
        let stage = dir.join(".nfm-updates/stage-test");
        fs::create_dir_all(stage.join("previous")).unwrap();
        fs::write(stage.join("nfm-media-worker-desktop.exe"), "candidate").unwrap();
        fs::write(dir.join("ffmpeg.exe"), "new").unwrap();
        fs::write(dir.join("ffprobe.exe"), "untouched").unwrap();
        fs::write(stage.join("ffprobe.exe"), "candidate").unwrap();
        for name in ["ffmpeg.exe", "ffprobe.exe"] {
            fs::write(stage.join("previous").join(name), "backup").unwrap();
        }
        fs::write(
            dir.join(".nfm-updates/pending.json"),
            serde_json::json!({"Stage":stage}).to_string(),
        )
        .unwrap();
        for _ in 0..2 {
            super::recover_windows(&dir.join("nfm-media-worker-desktop.exe")).unwrap();
        }
        assert_eq!(fs::read(dir.join("ffmpeg.exe")).unwrap(), b"backup");
        assert_eq!(fs::read(dir.join("ffprobe.exe")).unwrap(), b"untouched");
        fs::remove_dir_all(dir).unwrap();
    }
    #[test]
    #[cfg(target_os = "macos")]
    fn swap_and_restore_application() {
        let dir = std::env::temp_dir().join(format!("nfm-exchange-test-{}", rand::random::<u64>()));
        let stage = dir.join(".nfm-media-worker-updates/stage-test");
        let old = dir.join("NFM Media Worker.app/Contents/MacOS/nfm-media-worker");
        let next = stage.join("next.app/Contents/MacOS/nfm-media-worker");
        for (path, value) in [(&old, "old"), (&next, "new")] {
            fs::create_dir_all(path.parent().unwrap()).unwrap();
            fs::write(path, value).unwrap();
        }
        for value in ["new", "old"] {
            super::exchange(&stage.join("exchange")).unwrap();
            assert_eq!(fs::read_to_string(&old).unwrap(), value);
        }
        fs::remove_dir_all(dir).unwrap();
    }
}
