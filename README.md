# NFM Server

An optional, self-hosted companion for NAS File Manager with server-side file operations, sharing, integration APIs and local media processing.

NFM Server 部署在自己的 NAS 或文件宿主上，负责文件操作、分享和跨系统接入。NAS 文件管理器可独立通过 SMB／WebDAV 连接 NAS。

## 项目进展

`0.1.0-dev` 的 Linux amd64 开发镜像已在群晖 DS920+ 上运行并完成内网联调。公开仓库包含可运行源码、设计文档与路线图。本轮文件页、分享和图库更新已部署至 DS920+ 测试入口。网页交互和配套 App 联调待验收。[实施记录](docs/implementation-record.md#2026-12-04-文件页分享与图库相册集)

| 能力 | 开发版已实现 |
| --- | --- |
| 文件管理 | 群晖账号登录后，按权限浏览已配置的存储卷和目录。支持上传、下载、目录复制和递归删除。HTTP 上传支持断点续传与正式提交核验。 |
| 文件分享 | 从文件页分享单张图片、单个视频或整个文件夹。可选完全免登录、免登录并登记名称、登录后访问三种方式。网页播放器支持倍速和本地续看。 |
| 录像监测与换版 | 按管理员选定的目录监听文件变更。稳定视频 ID 跟踪改名和移动，匹配到符合规则的压缩成品后可沿用已有分享链接。监测记录支持搜索、筛选和 CSV 导出。 |
| API 中心 | 登记应用、按目录授权、轮换密钥。提供接口搜索、OpenAPI、cURL 与 JavaScript 示例，以及在线只读试调用，供 OA 和内部工具接入。 |
| 局域网媒体处理 | 独立媒体机按设定范围领取任务，完成 CPU 压缩、成品回传与回读校验。管理员可在任务页试播并确认成品。工作盘默认 HDD，SSD 按实测需要启用。 |
| 可选图库 | 把现有 NAS 目录登记为图库，在授权范围内读取目录清单和封面位置。 |

管理员统一配置访问入口、目录范围和授权。需要对外分享时，由管理员确认完整 HTTPS 地址。普通文件浏览使用 NAS 账号，内部系统通过独立 API Key 访问已授权的目录。

## 后续计划

- App 接入服务端文件作业、上传收尾和可选图库。
- 媒体机管理页面、办公室 Worker 调度及核查通知。
- Server 候选新增 Office 文档分享、观看统计、同根移动、图库封面，以及可配置的 NAS 账号管理与欢迎邮件。开发部署和验收进度见[实施记录](docs/implementation-record.md)。

## 设计文档

- [服务设计与权限边界](docs/design.md)
- [API 中心与 OA 集成](docs/api-center.md)
- [视频分享与稳定映射](docs/video-sharing.md)
- [文件夹与文档分享](docs/folder-and-document-sharing.md)
- [分享访问方式与观看统计](docs/video-analytics.md)
- [实施路线图与验证关卡](docs/roadmap.md)

## 独立维护

NFM Server 采用 Go 单进程与 SQLite，服务端与 App 独立发布。App 负责原协议连接与客户端体验，双方通过接口版本和能力检测协作。
