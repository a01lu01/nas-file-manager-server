# NFM Server

An optional, self-hosted companion for NAS File Manager with server-side file operations, sharing, integration APIs and local media processing.

NFM Server 部署在自己的 NAS 或文件宿主上，负责文件操作、分享和跨系统接入。NAS 文件管理器可独立通过 SMB／WebDAV 连接 NAS。

## 项目进展

`0.1.0-dev` 的 Linux amd64 开发镜像已在群晖 DS920+ 上运行。统一分享、图库进阶和设置页更新已部署至 DS920+ 测试入口。网页交互和配套 App 联调待验收。[实施记录](docs/implementation-record.md#2026-12-08-统一分享图库与账号管理部署)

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

## 后续计划

- App 联调文件分享、服务端文件作业、上传收尾和可选图库。[对接说明](docs/app-next-server-handoff.md)
- 媒体机管理页面、办公室 Worker 调度及核查通知。
- 在实际环境配置并验收 OA 委托、DSM 账号与 ACL、欢迎邮件，以及 Slack／Teams 专属分享卡片。开发部署和验收进度见[实施记录](docs/implementation-record.md)。

## 设计文档

- [服务设计与权限边界](docs/design.md)
- [API 中心与 OA 集成](docs/api-center.md)
- [视频分享与稳定映射](docs/video-sharing.md)
- [文件夹与文档分享](docs/folder-and-document-sharing.md)
- [分享访问方式与观看统计](docs/video-analytics.md)
- [实施路线图与验证关卡](docs/roadmap.md)

## 独立维护

NFM Server 采用 Go 单进程与 SQLite，服务端与 App 独立发布。App 负责原协议连接与客户端体验，双方通过接口版本和能力检测协作。
