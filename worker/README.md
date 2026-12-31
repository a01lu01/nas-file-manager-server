# NFM 媒体核验 Worker

Linux 专用媒体机与 macOS、Windows 桌面端共用这个 Go 模块。当前开发版本为 `0.3.3` 构建 1，节点在本地工作盘处理视频核验、压缩和 HEIC 主图转换，通过任务租约回传结果。[服务端核验接口](../docs/media-verification-api.md)

在 `codex/media-worker` 上维护共用代码。Linux 服务和桌面安装包从同一提交的 `worker/` 构建。平台差异放在对应的 Go 平台文件中。[桌面工程](../desktop-worker/)负责窗口、配对和进程管理，安装包版本单独维护。[三平台验证](../.github/workflows/worker-desktop-build.yml)和[桌面打包](../.github/workflows/desktop-worker-package.yml)均使用所选提交。

Linux 常驻媒体机的[设置](../docs/media-console.md#本机设置)分为「常规」「性能」「存储与传输」三页。在「本机」查看生效值，点击「配置本机」直达对应区域。自检、导出诊断和恢复默认值集中在设置页右侧的「维护」中。桌面 IPC 与离线命令沿用各自的启动配置。

Server 的画质预设可以省略 `threads`。编码线程上限设为 0 时沿用本机 `decode_threads`，云龙共享资源模式下无指定值时沿用最多 18 个编码线程的默认配置。设置独立上限后，无指定值的预设使用该上限，已指定值的取两者较小值。历史预设保留原修订，执行时将其中的线程数限制在本机上限内。

视频源含纯 QuickTime `tmcd` 时间码数据轨时可以压缩。CPU 和 NVENC 都使用 `-dn -write_tmcd 0` 生成 MP4，避免封装器从元数据重新生成时间码轨。轨道布局、时间戳和帧数仍参与核验，AAC 音轨直接复制。其他数据轨、字幕及不支持的编解码格式仍按原规则处理。

## 0.3.3 构建 1 · 待实机验收

[11 项实施与验收进度](../docs/media-worker-next-round.md#本地实施与验收进度)按平台列出仍需验证的内容。[三端内测包](https://github.com/a01lu01/nas-file-manager-server/actions/runs/52882290037)已加入群晖内网更新，Linux 服务已升级。R1 可从维护面板检查更新。正式渠道未发布。

- **记录**　Linux Web 和桌面端提供宽屏详情、单项删除、清空以及手动核查与撤销。清空包含筛选外的本机历史，范围固定在打开确认框时，保留活动任务、恢复检查点及随后完成的记录。手动完成保留原结果，不向 Server 补报成功。以上操作不删除媒体文件。
- **桌面端**　首次打开总览时适配窗口，手动调整后记住正常尺寸及最大化状态。可重新适配总览。任务预计时间取自可比记录，样本不足时显示待估算。
- **接单**　派发类型与接单前确认分开设置。逐单确认时，先从 Server 获取视频摘要，确认后只领取指定任务。系统通知不可用时可在应用内操作。当前 Server 的图片接口缺少摘要和指定领取，开启逐单确认会暂停图片接单。Linux 节点继续按原策略运行。
- **供电与暂停**　桌面端可设置仅接通电源时接单。暂停一小时只影响新单。用户可选择在断电源后继续或让出已有任务。开始回传后不能让出，Server 未确认回队时保留检查点。
- **图标**　在装有 Xcode、Icon Composer 和桌面端依赖的 Mac 上，从仓库根目录执行 `sh scripts/generate-media-icon.sh`。源文件为 [media.icon](../media.icon/)，同步后重建两端前端及系统安装包。

### 更新渠道与签名

1. 在完整 Git 历史下执行 `bash scripts/test-worker-r1-upgrade.sh` 检查 R1 的三平台清单兼容性、签名拒绝和回退。实际安装另用候选包验证，保留原配置、任务和回执。
2. [打包工作流](../.github/workflows/desktop-worker-package.yml)的 `internal-preview` 继续使用内网地址及内测公钥。`release` 留空两个内网参数，更新目录固定为 `https://nfm.skyloong.cc/updates/media-worker/`。设置仓库变量 `NFM_RELEASE_UPDATE_PUBLIC_KEY`，值为独立的 32 字节 Ed25519 公钥，采用无填充 base64url 编码。缺失、格式不符或与内测公钥相同时停止正式构建。
3. 正式 Mac 包使用 [package-mac.sh](../desktop-worker/package-mac.sh)。配置变量 `NFM_APPLE_TEAM_ID`、`NFM_MAC_IDENTITY`（完整 Developer ID Application 身份）、`NFM_NOTARY_KEY_ID`、`NFM_NOTARY_ISSUER`。将 P12 证书、口令和公证密钥分别放在工作流机密 `NFM_CERTIFICATE_BASE64`、`NFM_CERTIFICATE_PASSWORD`、`NFM_NOTARY_P8_BASE64` 中。签名 Mac 也可使用已安装的对应证书和钥匙串配置 `NFM_NOTARY_PROFILE`。内测临时签名不含公证，仍可能遇到系统拦截。
4. 先完成包的签名、公证及最终摘要，再在签名机校对提交和三语说明。在签名机设置与正式构建一致的公钥，以权限 `0600` 保管 `~/.config/nfm-media-worker/keys/release-ed25519.pem`，运行 `node worker/sign-update.mjs release <产物目录...>`。清单私钥不进仓库和云构建。内测继续使用下文的独立命令。签名不会自动发布，安排分发前仍需同渠道实机更新和失败回退验收。

## 0.3.1 构建 4 的更新与验收

- 桌面端合并同时到达的自动启动、手动启动及唤醒请求。在运行日志按启动尝试查看失败阶段、退出码和耗时。历史异常与当前状态分开显示。
- 普通直连 NVIDIA 节点对兼容片源尝试 NVDEC 全片核验，分别显示原片与成品的实际解码方式、耗时和 CPU 复核原因。核验不占用未授权的 GPU。共享调度继续走原核验路径。内测可在进程启动前设置 `NFM_VERIFY_DECODER=cpu`，保留相同编码参数进行对照。
- 构建 3 首次升到 4 请手动安装。后续内测自动更新使用独立的 Ed25519 签名。在签名 Mac 的仓库根目录运行 `node worker/sign-internal-update.mjs <三个平台的产物目录>`。签名脚本核对三语说明和文件摘要。只分发产物、校验文件、`latest.json.sig` 和 `latest.json`。Windows 同时提供手动 EXE 和原位更新 ZIP。内测私钥只存签名机。
- 已启动的桌面节点在设置或托盘检查更新。未保存的表单需先处理。确认后下载，验证完成才暂停接新任务，两路检查点完成后切换。切换前可以取消。在 Linux 原生用户服务的「设置 → 维护」可执行同样操作。当前支持标准名称的 `nfm-media-worker.service` 和同一用户的 `systemd-run --user`。容器、直接命令行启动和系统级服务仍由管理员部署。
- Mac 支持用户可写的 `/Applications` 或 `~/Applications` 下的 `NFM Media Worker.app`。Windows 需要当前用户安装在 LocalAppData 的标准 NSIS 布局。上版程序和本机策略快照保留在安装位置的独立更新目录。新版本需通过本机启动检查才接单，NAS 暂时离线不会触发回退。升级结果可在更新窗口查看。应用临时签名和更新清单签名用途各自独立。

## 构建 3 沿用的行为

- 先确认 Server 的节点授权和本机任务类型、编码器及硬件开关。两端均允许时才使用硬件。普通节点可直接运行，无需接入公司调度服务。旧 Server 无法表达部分任务组合时，媒体机会暂停相应队列，防止领取未启用的任务。
- 在任务详情核对原片核验、编码、成品核验和传输耗时。兼容的 NVIDIA 任务使用硬件解码，按需在显存内缩放。固定帧率片源保留精确时间基。兼容性重试最多一次，仍不通过才按任务策略处理。
- 直连默认每次一个任务。内部构建仅在启动前显式设置 NFM_NVENC_DUAL_TRIAL=1、受管模式和资源条件允许时，才会为第二条手动 H.264 任务尝试接单。仍需每次派单许可。正式渠道忽略此试验开关。

- 0.3.0 构建 1 需手动升级。桌面端在「设置 → 维护」或托盘／菜单栏检查更新，确认后下载到系统下载目录。大小、SHA-256 均匹配才保留安装包。请等任务结束，退出桌面端再安装。Linux 在「设置 → 维护」检查，运维人员核验后择时部署，保留旧程序及原配置。
- 手动触发 [打包工作流](../.github/workflows/desktop-worker-package.yml)，勾选 `include_linux` 可同步生成 Linux 运维包。`internal-preview` 需要独立 HTTPS 目录 `update_site` 和内网 IPv4 `update_lan`。地址由构建时确定，按域名校验证书，固定连接内网 IP。`release` 仅访问 `https://nfm.skyloong.cc/updates/media-worker/`，构建时两个内网参数均须留空。更新与节点配对相互独立。
- 每次更新 [三语摘要](release-notes.json) 和程序版本后，构建脚本检查内核实际版本与渠道。将每份产物按 `darwin-arm64/`、`windows-amd64/`、`linux-amd64/` 分目录托管，先放版本文件，最后替换各自的 `latest.json`。静态服务须允许各平台清单、`latest.json.sig`、安装包及 Windows 同名 ZIP 在同一 HTTPS 目录直接返回 200，禁用重定向。发布前核对版本文件，最后切换签名和清单。内测目录限定内网。产物生成不会自动开通托管。
- 从构建 2 升级后回归快捷入口、自检、任务编号、搜索与事件日志。历史记录及旧 Server 未传编号时显示短 ID。详见[构建 3 计划与验收](../docs/media-worker-next-round.md)。

## Linux 构建与运行

在本目录使用 Go 1.27 构建。程序依赖媒体机已有的 `taskset`、FFmpeg 和 ffprobe。当前配置样例经过 Ubuntu 24.04 amd64 的实际检查。

```sh
rtk proxy env GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags '-s -w' -o nfm-media-worker .
```

把配置保存到节点私有目录。将 `work_directory` 指向预先建立、归运行账户所有且权限为 `0700` 的工作目录。工作目录必须位于配置中的独立挂载下。修改 CPU 列表前先核对实际的 NUMA 拓扑和可用 CPU。FFmpeg 和 ffprobe 的版本应同时与配置吻合。

```sh
rtk proxy ./nfm-media-worker doctor -config worker.json
```

收到 `ready` 后可用单次命令连接已启用 `media.verification.worker` 的测试服务。NAS 启用了 `media.assessment.worker` 时，Worker 优先领取手动任务，其后可自动评估配置范围内已确认写完的录像。评估只使用本地工作盘和 `ffprobe`，任务使用与 `doctor` 输出完全一致的预设摘要。[自动准入说明](../docs/lan-media-worker.md#首批自动准入与评估)节点 Key 文件由运行账户持有，权限为 `0600`，内容是一行与服务端主体匹配的 `nfm.<principal_id>.<token>`。HTTPS 使用系统证书信任。测试环境可提供专用信任根。

```sh
rtk proxy env NFM_SERVER_URL=https://nas.example.test/nfm-dev/ \
  NFM_API_KEY_FILE=/data/nfm-media-worker/node.key \
  ./nfm-media-worker check-once -config worker.json
```

## 工作目录与结果

- 一个工作目录同一时刻只接受一个进程。样例配置限制保留数据共 128 GiB，预留磁盘 20 GiB。原片和候选串行读取，按 4 MiB 分段，以 24 MiB/s 作为起始流量预算，实际段长同时受服务端上限约束。
- 每个任务和尝试各有独立目录。每累计约 64 MiB 或读完一份输入写入检查点。重新运行时续租同一次尝试，先回读并校验已经提交的前缀。任务过期或失效时返回 `previous_attempt_expired`，保留已有数据供核对。
- `report_recorded` 表示收到 NAS 的入库回执，`local_report_saved` 用于仅支持读取的旧服务。报告在 `<任务 ID>/<尝试 ID>/report.json` 及同一任务的 `latest-report.json`，包含双份 SHA-256、文件版本、容器、轨道、解码帧数和观察项。
- 回执丢失时，重新运行 `check-once` 会重发当前尝试已落盘的报告。`report_stale` 表示原尝试或对象已失效，本地证据仍可查看。已经入库的同份报告保留原时间戳。
- `no_task` 附带服务建议的重试间隔。这个入口一次处理一个明确送检的任务。成品上传、发布和文件保留由后续步骤管理。

## 本地压缩样片

```sh
rtk proxy ./nfm-media-worker encode-local -config worker.json -source /data/nfm-media-worker/sample.mov -profile trial-avc
```

从 `encoding_profiles` 指定命名配置。可配置 CPU 编码器（`libx264`／`libx265`）、速度档、CRF 和编码线程数，编码器受节点配置的 CPU 范围约束。每次须明确选择配置，任务和报告固定其 SHA-256，`doctor` 可查看节点支持的名字和摘要。`trial-avc` 用于复现原尺寸、原帧率的试验。`course-avc` 是独立的课程录像样例，使用 `libx264 / fast / CRF 27`，在命令中用 `-profile course-avc` 选用。

课程配置的 `max_short_edge` 为 1080，沿用 App 等比限制画面短边的规则。普通 16:9 横屏最高 1920×1080，9:16 竖屏最高 1080×1920。旋转方向和显示比例随文件保留，小尺寸保持原样。`max_fps` 为 30，按原始时间戳在每个帧间隔中最多保留一帧。帧间隔的起点避开常见的时间戳微小抖动，低帧率源的原有节奏和可变帧率中的空档随时间戳保留。启用帧率上限时，配置摘要同时绑定抽帧算法修订。`keyframe_interval_seconds` 为 2，约每两秒安排一个关键帧供拖动定位。三个参数都可以按配置调整，省略或写 0 时停用该项。

Worker 保持源时间轴和全部 AAC 音轨，生成 faststart MP4。覆盖单视频轨的 8-bit SDR H.264／HEVC、无音轨或 AAC 多音轨。源视频的有限范围或全范围随输出保留。额外类型、未知编码或 HDR 进入人工核对。文件和报告放在私有 HDD 试验目录。报告包含体积、完整解码、轨道、时间戳和三段最多一秒的 PSNR 抽样。缩小输出时以同尺寸的源画面为参照，降帧后的抽样按时间戳对齐。

## 明确派发的压缩任务

在配置了 NAS 私有成品区后，管理员可提交指定视频的压缩任务，绑定 `doctor` 给出的配置名和摘要。使用原有 `check-once` 领取。节点只领取本机拥有同一配置摘要的任务。成品通过当前租约回传并实际逐段读回，比较全文件 SHA-256 后提交报告。网络断开后沿用已落盘的编码结果、查询 NAS 已确认偏移再传。源文件、目标发布和最终 ACL 由后续阶段管理。[成品回传契约](../docs/media-verification-api.md#私有成品回传与回读)

## 按作用域自动压缩

Docker 设置页可为已有媒体策略切换派发方式。手动模式继续保留已明确提交的任务，自动模式由 NAS 决定哪些已完成写入的候选可以领取。媒体机在本地检查格式和压缩收益，适合处理的任务沿用同一份源文件压缩、回传及回读。结果在 Docker 的「任务」页查看和核查。审核通过的成品可在对应视频的发布页选择，源文件保留。

## Server 文件页转换与领取等待

Server 0.2.0 构建 1 的「转为 JPEG」复用本节点的 HEIF 主照片处理。输入上限 24 MiB，主图最多 6400 万像素，JPEG 上限 16 MiB。Worker 应用照片方向，输出去除 EXIF、GPS、XMP。Server 核对源版本和写回内容后，用不覆盖的名称存入原目录，保留原图。HDR 与色彩可能变化。

HEIC／HEIF 可通过 `heif_ffmpeg` 指向单独安装、支持 HEIF 的 FFmpeg 可执行文件。受管节点须配置该项才能领取主照片导出任务。原生旧协议节点也可使用支持 HEIF 的主 `ffmpeg`。图片解码工具的配置独立于视频编码工具及预设。

`gallery_wait_seconds` 默认 0，可设为 1 至 10，让空闲节点有界等候图像任务。旧 Server 忽略等待参数，旧 Worker 继续领取图库派生，同版 Worker 可领取 HEIF 主图导出。

## HEIC／HEIF 主照片转换

使用媒体机已有且可读取 HEIF 的 FFmpeg 和 ffprobe，复用同一套工作盘及 CPU 配置。与容器指定主项精确匹配后写入 JPEG，保留主照片的显示方向，只输出主照片。生成端不写入 EXIF、GPS 或 XMP。HDR 及色彩可能变化。输入与目标在本机，目标须是尚不存在的 `.jpg` 或 `.jpeg` 文件。旧 FFmpeg 对部分 HEIF 会返回工具失败。官方符合性样例 C002 已在媒体机以独立的 FFmpeg 8.1.1 核对。

```sh
rtk proxy ./nfm-media-worker heif-local -config worker.json -source /data/nfm-media-worker/image.heic -output /data/nfm-media-worker/image.jpg -quality 90
```

## 验证

```sh
rtk proxy go test -race ./...
rtk proxy go vet ./...
```

媒体机使用生成的样片运行 `TestInspectionWithHDDMediaFixtures`。从服务端测试包运行 `TestMediaWorkerWithLiveReadOnlyFixture` 可在同一媒体机以隔离 HTTPS 实例复验真实路由。两个测试读取 `NFM_WORKER_FIXTURE_DIR` 下的 `source.mov` 和 `same-node.mp4`，后者还从 `NFM_WORKER_INTEROP_BIN` 读取已构建的可执行文件路径。将 `TMPDIR` 指向专用 HDD 测试目录。合成样片和 CPU 布局测量由 `tools/hdd-baseline.py` 生成。

课程配置的 `TestCourseProfileWithHDDMediaFixtures` 从 `NFM_WORKER_COURSE_FIXTURE_DIR` 读取五份 4 秒合成样片，均包含 H.264 及一条 AAC 音轨。`wide.mov` 为 2560×1440／60 FPS，`portrait.mov` 为 1440×2560／59.94 FPS，`rotation.mov` 是横屏样片加 90° 旋转标记，`small.mov` 为 960×540／24 FPS，`vfr.mov` 从横屏样片移除 1.5 至 2.25 秒内的视频帧并保留 AAC。测试另外生成近 30 FPS 的时间戳抖动夹具，检查所有 120 帧保留。运行时同样将 `TMPDIR` 指向 `/data` 下的私有测试目录。

## 云龙队列协同模式

共享资源模式由 `run -config <配置路径>` 和配置中的 `shared_resources` 启用。使用 [systemd 服务模板](deploy/nfm-media-worker.service) 提供整个进程树的 2000% CPU 配额和 50 权重。Linux cgroup v2 与 systemd 255 的委派子组为软件处理及 GPU 编解码分别提供 1800% 和 200% 限额。服务账户需要对独立 HDD 工作目录和指定 GPU 设备的访问权限。

在原配置中设置 `decode_threads: 36`，保留软件配置的 `threads: 18`，并增加以下字段。按主机实际拓扑确认 NUMA CPU 集合。将 NAS 的 `media_verification.max_node_leases` 设为 2，允许该节点同时保有两项任务。下载、上传和回读校验共享一个通道。

```json
{
  "shared_resources": {
    "coordinator_url": "https://toolbox.example/enterprise/v1",
    "numa0_cpus": "0-17,40-57",
    "numa1_cpus": "20-37,60-77",
    "gpu_ffmpeg": "/usr/local/libexec/ffmpeg-8.1.1-nvidia",
    "gpu_preset": "p5",
    "gpu_cq": 34.5,
    "gpu_hold_seconds": 900,
    "gpu_min_free_mib": 1024
  }
}
```

为云龙独立资源凭据配置 `NFM_RESOURCE_KEY_FILE`，文件权限为 `0600`。NAS 节点继续用 `NFM_API_KEY_FILE`。GPU 工具使用带 CUDA、HEVC NVDEC 和 H.264 NVENC 的 FFmpeg 8.1.1。P5 与 CQ 34.5 是课程样片候选参数，可按画质和体积调整。可选 `gpu_window` 包含 `start`、`end` 和默认 `Asia/Shanghai` 的 `timezone`，支持跨午夜。协同接口不可达时通过本机 NUMA 负载选 CPU。

首轮 GPU 支持无需缩放和旋转的 1080p 范围内 8 位 SDR HEVC，输出为 H.264。原片继续进行软件完整解码。GPU 退出后释放租约，成品再进入 CPU 校验槽，检查全片解码、布局、逐帧显示时间戳及画质。GPU 执行或校验失败时，用已落盘的原片重跑一次软件编码。实际编码后端、版本与回退原因随本地候选及检查报告保存。手动 `check-once` 和 `encode-local` 沿用软件处理。
