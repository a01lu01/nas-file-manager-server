# 第三方开源软件与内置二进制许可证声明

NFM Media Worker 桌面版随包内置了静态编译的 `ffmpeg` 与 `ffprobe` 二进制文件，用于本地视频探测、转码、完整解码与 PSNR 画质核验。应用启动及执行「自检（doctor）」时会对其 SHA-256 校验和与编解码能力进行核对。

## 1. FFmpeg / FFprobe

- **项目主页**：https://ffmpeg.org/
- **许可证**：GNU General Public License v3.0 (GPL-3.0) 或 GNU Lesser General Public License v2.1+（视各平台静态构建所启用编码器如 `libx264` 而定，包含 `libx264` 的完整版遵循 GPL-3.0）。
- **macOS (Apple Silicon `arm64`) 静态构建来源**：Martin Riedl FFmpeg macOS ARM64 Release Static Builds（https://ffmpeg.martin-riedl.de/）
- **Windows (`x86_64`) 静态构建来源**：BtbN/FFmpeg-Builds 官方 GPL 8.1 静态发行包（https://github.com/BtbN/FFmpeg-Builds）
- **对应源码获取**：FFmpeg 完整对应版本源码可从 https://ffmpeg.org/download.html 或上述构建发布页获取。

## 2. 桌面壳与依赖组件

- **Tauri 2**：Apache-2.0 / MIT（https://tauri.app/）
- **React**：MIT（https://react.dev/）
- **NFM Media Worker Go 执行内核**：遵循本仓库主项目许可协议，零第三方 Go 依赖。
