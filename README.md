# NFM Server

An optional, self-hosted companion for NAS File Manager with server-side file operations, sharing, integration APIs and local media processing.

NFM Server 部署在自己的 NAS 或文件宿主上，负责文件操作、分享和跨系统接入。NAS 文件管理器可独立通过 SMB／WebDAV 连接 NAS。

## 部署与目录权限

新装或接入 OA 时，先看[群晖部署与目录权限](docs/synology-access.md)。用仅属 users 的非管理员账号 nfm-svc 运行容器。监听与 API 共用一条可继承的服务账号规则，先运行 `setup_watch_access.py --check` 核对，再按需指定授权根。应用密钥的授权范围始终由管理员单独设置。

## 项目进展

`0.2.5 · 构建 1`（提交 `cfb67dd`）的 Linux amd64 镜像已部署到群晖 DS920+ 验收环境，专用媒体机 Worker（`0.2.0 · 构建 9`）在线联调。主服务已切换至单一非管理员服务账号 `nfm-svc`（`1471:100`，12 处业务共享通用单条读写 ACL），集成 `watch_index_v2` 目录 `mtime` 剪枝监听与资源参数调优（`512m / 512 / 384MiB / 2`）、`repair-media-outputs` 历史成品核验工具，并在 API 中心新增内存级应用调用日志与 `403` 阶段归因。[实施记录](docs/implementation-record.md#2026-12-17-docker-025-构建-1-验收部署) · [未完成计划](docs/server-development-backlog.md)

| 能力 | 开发版已实现 |
| --- | --- |
| 文件管理 | 群晖账号登录后，按权限浏览已配置的存储卷和目录。支持上传、下载、目录复制和递归删除。HTTP 上传支持断点续传与正式提交核验。 |
| 文件分享 | 在开启分享的目录中，NAS 账号凭实际读取权限从 App 创建文件或文件夹链接。普通创建复用有效链接。管理员集中管理各类型分享，链接支持网页卡片。 |
| 录像监测与换版 | 按管理员选定的目录监听文件变更。稳定视频 ID 跟踪改名和移动，匹配到符合规则的压缩成品后可沿用已有分享链接。监测记录支持搜索、筛选和 CSV 导出。 |
| API 中心 | 登记应用、按目录授权、轮换密钥。提供接口搜索、OpenAPI、cURL 与 JavaScript 示例，以及在线只读试调用，供 OA 和内部工具接入。 |
| Web 任务 | 查看复制、移动、删除、上传及 SMB／WebDAV 上传代收尾的进度和结果，也可查看媒体核验、压缩、图库扫描和文件监测补查。授权管理员可查看其他账号在可读挂载点的任务摘要。 |
| 局域网媒体处理 | 独立媒体机按设定范围领取任务，完成 CPU 压缩、成品回传与回读校验。管理员可在任务页试播并确认成品。工作盘默认 HDD，SSD 按实测需要启用。 |
| 可选图库 | 把现有 NAS 目录登记为图库，按权限读取相册、记录进度并使用媒体节点生成的封面及阅读图。 |

Web 后台由管理员统一管理入口、目录和授权。需要对外分享时，由管理员确认完整 HTTPS 地址。普通账号在 App 使用 NAS 服务增强，内部系统通过独立 API Key 访问已授权的范围。

## 媒体处理与部署

**只使用文件管理、分享和 API 时，部署 NFM Server 即可。** 视频压缩、HEIC／HEIF 转 JPEG 和图库预览图生成由可选的 NFM Media Worker 执行。Worker 将成品交回 Server 并回读校验。Server 管理成品发布、分享链接和原片保留策略。

| 使用场景 | 部署方式 | 当前进度 |
| --- | --- | --- |
| 轻量 NAS | NAS 运行 Server，局域网内的独立媒体机直接领取任务 | 已在群晖 DS920+ 与 Linux 媒体机上联调 |
| 高性能一体机 NAS（All-in-One） | 一份 Docker Compose 管理两个容器，默认只启动 Server，按需启用同机 Worker | 已纳入下一轮，双容器配置尚未发布 |
| 多台电脑协作 | 专用媒体机、同机 Worker 和办公室电脑分别连接 Server，共用任务队列 | 统一调度和桌面端接入待实现 |

**一体机部署计划**采用独立工作目录，允许管理员单独限制 Worker 的 CPU、内存、磁盘并发和 GPU 使用，也可以暂停本机接单，优先保障文件传输和在线播放。

下一轮将由 **Server 统一调度**。管理员可在媒体中心查看各节点的负载和任务，管理压缩预设与自动派发规则。每台 Worker 都直接向 Server 领取任务、回报结果。即使专用媒体机关机，其他符合条件的节点仍可接单。

当前可按[独立媒体机部署说明](worker/README.md)接入 Linux Worker，在[媒体机控制台](docs/media-console.md)查看本机任务、处理记录、CPU、内存、GPU 和显存占用。

## 后续计划

- App 联调文件分享、服务端文件作业、上传收尾和可选图库。[对接说明](docs/app-next-server-handoff.md)
- 先验证多节点直连、掉线重派和一体机资源限制，再接入办公室 Mac 与 Windows 电脑。[媒体机实施计划](docs/media-worker-next-round.md)
- 在实际环境配置并验收 OA 委托、DSM 账号与 ACL、欢迎邮件，以及 Slack／Teams 专属分享卡片。开发部署和验收进度见[实施记录](docs/implementation-record.md)。

## 设计文档

- [服务设计与权限边界](docs/design.md)
- [API 中心与 OA 集成](docs/api-center.md)
- [视频分享与稳定映射](docs/video-sharing.md)
- [文件夹与文档分享](docs/folder-and-document-sharing.md)
- [分享访问方式与观看统计](docs/video-analytics.md)
- [实施路线图与验证关卡](docs/roadmap.md)
- [历史里程碑与早期计划归档](docs/archive/README.md)

## 独立维护

NFM Server 采用 Go 单进程与 SQLite，服务端与 App 独立发布。App 负责原协议连接与客户端体验，双方通过接口版本和能力检测协作。
