use serde::{Deserialize, Serialize};
use sha2::{Digest, Sha256};
use std::collections::HashMap;
use std::fs::{self, File};
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::Command;
use tauri::{AppHandle, Manager};

#[derive(Debug, Clone, Serialize)]
pub struct BinaryCheckItem {
    pub name: String,
    pub path: String,
    pub exists: bool,
    pub sha256: String,
    pub expected_sha256: String,
    pub checksum_ok: bool,
    pub version_line: String,
}

#[derive(Debug, Clone, Deserialize, Default)]
pub struct ChecksumManifest {
    #[serde(default)]
    pub ffmpeg_version: String,
    #[serde(default)]
    pub binaries: HashMap<String, String>,
}

pub struct ResolvedBinaries {
    pub worker: PathBuf,
    pub ffmpeg: PathBuf,
    pub ffprobe: PathBuf,
}

fn exe_name(base: &str) -> String {
    #[cfg(windows)]
    {
        format!("{base}.exe")
    }
    #[cfg(not(windows))]
    {
        base.to_string()
    }
}

fn target_triple() -> &'static str {
    #[cfg(all(target_os = "macos", target_arch = "aarch64"))]
    {
        "aarch64-apple-darwin"
    }
    #[cfg(all(target_os = "macos", target_arch = "x86_64"))]
    {
        "x86_64-apple-darwin"
    }
    #[cfg(all(target_os = "windows", target_arch = "x86_64"))]
    {
        "x86_64-pc-windows-msvc"
    }
    #[cfg(all(target_os = "linux", target_arch = "x86_64"))]
    {
        "x86_64-unknown-linux-gnu"
    }
}

/// 定位随 Tauri externalBin 打包的内置二进制文件。
pub fn locate_bundled_binary(base_name: &str) -> PathBuf {
    if let Ok(current_exe) = std::env::current_exe() {
        if let Some(dir) = current_exe.parent() {
            let direct = dir.join(exe_name(base_name));
            if direct.exists() {
                return direct;
            }
            let suffixed = dir.join(exe_name(&format!("{base_name}-{}", target_triple())));
            if suffixed.exists() {
                return suffixed;
            }
        }
    }
    PathBuf::from("binaries").join(exe_name(&format!("{base_name}-{}", target_triple())))
}

pub fn resolve_binaries(custom_ffmpeg: &str, custom_ffprobe: &str) -> ResolvedBinaries {
    let worker = locate_bundled_binary("nfm-media-worker");
    let ffmpeg = if custom_ffmpeg.trim().is_empty() {
        locate_bundled_binary("ffmpeg")
    } else {
        PathBuf::from(custom_ffmpeg.trim())
    };
    let ffprobe = if custom_ffprobe.trim().is_empty() {
        locate_bundled_binary("ffprobe")
    } else {
        PathBuf::from(custom_ffprobe.trim())
    };
    ResolvedBinaries {
        worker,
        ffmpeg,
        ffprobe,
    }
}

pub fn load_checksum_manifest(app: &AppHandle) -> ChecksumManifest {
    let mut candidates = Vec::new();
    if let Ok(res_dir) = app.path().resource_dir() {
        candidates.push(res_dir.join("resources").join("sidecar-checksums.json"));
        candidates.push(res_dir.join("sidecar-checksums.json"));
    }
    candidates.push(PathBuf::from("resources/sidecar-checksums.json"));
    for path in candidates {
        if let Ok(raw) = fs::read_to_string(&path) {
            if let Ok(parsed) = serde_json::from_str::<ChecksumManifest>(&raw) {
                return parsed;
            }
        }
    }
    ChecksumManifest::default()
}

pub fn sha256_file(path: &Path) -> Result<String, String> {
    let mut file = File::open(path).map_err(|e| format!("无法打开文件 {}: {e}", path.display()))?;
    let mut hasher = Sha256::new();
    let mut buf = [0u8; 64 * 1024];
    loop {
        let n = file
            .read(&mut buf)
            .map_err(|e| format!("读取文件校验和失败: {e}"))?;
        if n == 0 {
            break;
        }
        hasher.update(&buf[..n]);
    }
    Ok(hex::encode(hasher.finalize()))
}

pub fn probe_version_line(path: &Path, args: &[&str]) -> String {
    let mut cmd = Command::new(path);
    cmd.args(args);
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        cmd.creation_flags(0x08000000);
    }
    match cmd.output() {
        Ok(out) if out.status.success() => String::from_utf8_lossy(&out.stdout)
            .lines()
            .next()
            .unwrap_or("")
            .trim()
            .to_string(),
        _ => String::new(),
    }
}

/// 从 `ffmpeg version <VER> ...` 首行提取 Go Worker `tool_version` 所需的精确版本前缀。
pub fn extract_ffmpeg_tool_version(ffmpeg_path: &Path) -> Result<String, String> {
    let line = probe_version_line(ffmpeg_path, &["-version"]);
    let rest = line
        .strip_prefix("ffmpeg version ")
        .ok_or_else(|| format!("无法识别内置 ffmpeg 版本输出: {line}"))?;
    let ver = rest
        .split_whitespace()
        .next()
        .unwrap_or("")
        .trim()
        .to_string();
    if ver.len() < 5 {
        return Err(format!("内置 ffmpeg 版本字符串异常: {line}"));
    }
    Ok(ver)
}

pub fn verify_all_binaries(
    app: &AppHandle,
    bins: &ResolvedBinaries,
    using_custom_ffmpeg: bool,
) -> (bool, Vec<BinaryCheckItem>) {
    let manifest = load_checksum_manifest(app);
    let specs = [
        ("nfm-media-worker", &bins.worker, &["version"][..], true),
        ("ffmpeg", &bins.ffmpeg, &["-version"][..], !using_custom_ffmpeg),
        ("ffprobe", &bins.ffprobe, &["-version"][..], !using_custom_ffmpeg),
    ];

    let mut all_ok = true;
    let mut items = Vec::with_capacity(specs.len());
    for (name, path, args, enforce_manifest) in specs {
        let exists = path.exists();
        let sha256 = if exists {
            sha256_file(path).unwrap_or_default()
        } else {
            String::new()
        };
        let expected = if enforce_manifest {
            manifest.binaries.get(name).cloned().unwrap_or_default()
        } else {
            String::new()
        };
        let checksum_ok = exists && (expected.is_empty() || expected.eq_ignore_ascii_case(&sha256));
        if !checksum_ok {
            all_ok = false;
        }
        let version_line = if exists {
            probe_version_line(path, args)
        } else {
            String::new()
        };
        items.push(BinaryCheckItem {
            name: name.to_string(),
            path: path.to_string_lossy().to_string(),
            exists,
            sha256,
            expected_sha256: expected,
            checksum_ok,
            version_line,
        });
    }
    (all_ok, items)
}
