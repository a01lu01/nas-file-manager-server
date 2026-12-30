# NFM Server

An optional, self-hosted companion for NAS File Manager with server-side file operations, sharing, integration APIs and local media processing.

NFM Server 部署在自己的 NAS 或文件宿主上，负责文件操作、分享和跨系统接入。NAS 文件管理器可独立通过 SMB／WebDAV 连接 NAS。

## 当前版本

**0.3.3 构建 1** 已部署至群晖。绿联在独立容器和测试目录中完成升级、OA 文件传输和同机 CPU 转码验证，测试结束后已停止容器。真实 OA 网页与微信小程序外网联调、DSM 临时授权、用户照片和长时间负载仍待验收。

| 你想做什么 | 先看哪里 |
| --- | --- |
| 部署或从源码构建 | [部署指南](docs/deployment.md) · [群晖目录权限](docs/synology-access.md) · [绿联与同机 Worker](docs/all-in-one.md) |
| 从 0.3.2 升级 | [升级与验收清单](docs/0.3.3-server-handoff.md) · [备份还原](docs/backup-and-restore.md) · [Compose 收口](docs/compose-compaction.md) |
| 让 OA 直传、预览和管理附件 | [0.3.3 联调指南](docs/oa-integration-0.3.3.md) · [接口索引](docs/api-reference.md) · [OpenAPI](internal/server/openapi.json) |
| 对接账号、权限、邮件和培训 | [账号与邮件](docs/oa-integration-0.3.0.md) · [资料、权限与事件](docs/oa-integration-0.3.1.md) · [账号生命周期、通知与培训](docs/oa-integration-0.3.2.md) |
| 配置图片转换或核查压缩成品 | [目录增强](docs/storage-watches.md#使用流程) · [清理暂存与删除成品](docs/0.3.3-server-handoff.md#核查成品) |
| 查看测试依据和剩余工作 | [构建 1 验证记录](docs/implementation-record.md#2026-12-30-docker-033-构建-1-部署与验证) · [验收进度](docs/server-development-backlog.md#033--目录增强oa-与一体机) |

### 本版变化

- **目录增强**可按目录分别控制录像关联、视频压缩和手动 HEIC／HEIF 转 JPEG。原片保留，节点必须支持相应格式。
- **媒体成品核查**提供两个独立操作。「清理暂存」保留共享目录中的成品。「删除成品」需要二次确认，只处理有保存回执且核对一致的成品和剩余暂存。
- **OA** 后端签发单文件短期凭据，网页或小程序直接与 NFM 传输文件。支持多目标上传、手动确认归档、Office 预览、临时目录授权、附件历史和普通文件追踪。新增授权默认关闭。

升级前请保留配置、挂载和停机备份。SQLite 从版本 24 升到 28。应用密钥只由业务后端保管。管理员按需授予目录和操作权限，并核对容器运行账号的实际访问能力。

## 功能概览

| 能力 | 用途 |
| --- | --- |
| 文件管理 | 群晖账号登录后，按权限浏览已配置的存储卷和目录。支持上传、下载、目录复制和递归删除。HTTP 上传支持断点续传与正式提交核验。 |
| 文件分享 | 在开启分享的目录中，NAS 账号凭实际读取权限从 App 创建文件或文件夹链接。普通创建复用有效链接。管理员集中管理各类型分享，链接支持网页卡片。 |
| 录像监测与换版 | 按管理员选定的目录监听文件变更。稳定视频 ID 跟踪改名和移动，匹配到符合规则的压缩成品后可沿用已有分享链接。监测记录支持搜索、筛选和 CSV 导出。 |
| API 中心 | 登记应用、按目录授权、轮换密钥。提供接口搜索、OpenAPI、cURL 与 JavaScript 示例，以及在线只读试调用，供 OA 和内部工具接入。 |
| Web 任务 | 查看复制、移动、删除、上传及 SMB／WebDAV 上传代收尾的进度和结果，也可查看媒体核验、压缩、图库扫描和文件监测补查。授权管理员可查看其他账号在可读挂载点的任务摘要。 |
| 局域网媒体处理 | 独立媒体机按设定范围领取任务，完成 CPU 压缩、成品回传与回读校验。管理员可在任务页试播并确认成品。工作盘默认 HDD，SSD 按实测需要启用。 |
| 可选图库 | 管理员选择已挂载的 NAS 目录，Server 按访问权限增量索引并按需提供普通封面。保留个人收藏和进度，基础图库无需媒体节点。 |

Web 后台由管理员统一管理入口、目录和授权。需要对外分享时，由管理员确认完整 HTTPS 地址。普通账号在 App 使用 NAS 服务增强，内部系统通过独立 API Key 访问已授权的范围。

## 媒体处理与部署

**文件管理、分享、OA 和基础图库只需 Server。** Server 负责记录任务、选择可用节点、核验成品和维护分享。视频压缩、HEIC／HEIF 转 JPEG 等处理按需接入 Worker。图库索引与普通封面由 Server 提供，相册浏览和阅读在 App 内完成。

| 场景 | 部署与验证 |
| --- | --- |
| 轻量 NAS | NAS 运行 Server，局域网媒体机领取任务。已在群晖和独立 Linux 节点联调。 |
| 一体机 NAS | 默认只启动 Server。需要转码时选配独立的 Worker 容器和工作目录。已验证限额下的短片 CPU 转码。完整运行时镜像、长片和硬件加速需要单独验证。 |
| 办公电脑协作 | [桌面 Worker](docs/office-media-worker-plan.md) 与多台物理机接替执行按独立批次验收。 |

[媒体中心与节点](docs/media-center-build6.md) · [媒体机控制台](docs/media-console.md) · [App 对接](docs/app-next-server-handoff.md) · [SMTP 配置与验收](docs/0.2.8-smtp.md)

## 版本记录

- [0.3.3 构建 1](docs/0.3.3-server-handoff.md)　目录增强、成品删除保护、OA 直传与附件、一体机部署配方。
- [0.3.2 构建 1](docs/0.3.2-server-handoff.md)　节点按任务类型领取、图片任务编号、OA 文件收集与企业培训。
- [0.3.1](docs/0.3.1-server-handoff.md)　授权和账号资料、事件与邮件、指定媒体机派发、绿联兼容及文件操作后刷新。
- [0.3.0](docs/0.3.0-server-handoff.md)　独立图库、统一任务编号和 OA 逐人通知。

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
