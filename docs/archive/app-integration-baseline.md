# App 联调服务端基线

2026-12-03 冻结，供 App 1.1.0-r4 的 A09～A11 对接使用。接口和验收项以本基线为起点，新增字段随服务端候选版本交接。[服务端联调路线图](../roadmap.md#同轮-app-联调交接)

## 运行版本

| 项目 | 核对结果 |
| --- | --- |
| 验收入口 | 现有 DS920+ 的 HTTPS `/nfm-dev/` 入口，保留端口和路径前缀。[部署指南](../deployment.md#当前验收入口) |
| 服务版本 | `0.1.0-dev`，API 版本 `1` |
| 运行修订 | `snapshot-a0ae961a5fa5bd3b`，HTTPS 就绪响应与镜像修订标签一致 |
| 已运行镜像 | `nfm-server:0.1.0-dev-volume-media-api-center-layout-amd64`，`linux/amd64`，容器健康 |
| Docker 镜像配置 ID | `sha256:0f3e501145e30365e1e6c238cc56ab90558b37765291865009d00b3208022082` |
| OpenAPI SHA-256 | `47a3896d35d199c1c8ba09d20148c2b78d06898567394caadc15f0a1aff62508`，实测响应包含 69 个路径，响应正文与本地 OpenAPI 文件的 SHA-256 一致 |

运行修订来自构建时的源码快照。冻结标识使用运行修订、镜像配置 ID 和接口摘要。本机忽略目录下的 [基线实测记录](../../output/validation/app-integration/2026-12-03/baseline.json) 包含实际入口、实例和专用验收目录映射，供 App 开发联调使用。可提交的 [A09 JSON 夹具](../fixtures/app-a09-v1.json) 使用虚构地址、账号和返回数据。

## A09 会话与只读能力

服务端候选增加部署绑定和逐根能力，详见 [A09 增量接口](../app-discovery-and-root-capabilities.md)。本基线的表格继续对应已部署的运行修订。

1. 本轮实测采用部署者确认的开发绑定。探针将指定 HTTPS 主机名连接到已知 NAS 局域网地址，核验系统 CA、主机名和已知实例，SSH 只读核对同一容器的配置。App 的验收连接也从部署者提供的绑定取得 HTTPS 基址、实例和根映射，独立核对所用 SMB／WebDAV 连接。普通部署的可信自动发现继续按 D01 验证。
2. `GET api/v1/service` 可匿名访问。将相对 API 路径接在以斜杠结尾的服务基址后，保留 `/nfm-dev/`。按已核验的绑定检查服务名、API 版本、`base_url`、`instance_id` 和 `client_sessions`。受信绑定成立且标识一致后才发送凭据；带凭据请求固定目标 HTTPS 上下文并拒绝重定向。
3. `POST api/v1/client-sessions` 以 JSON 发送 `instance_id`、`client_id`、`username`、`password`。服务以配置中的签名 SMB 后端核验当前 NAS 账号。返回 `access_token`、`token_type`、`instance_id`、`client_id`、`username`、`expires_ms`，到期时间为毫秒。客户端标识使用 8～64 个 ASCII 字母、数字、下划线或连字符。会话内存保存，App 复用安装侧标识，便于查询已登记的上传任务。
4. 后续请求携带 `Authorization: Bearer <access_token>` 和对应的 `X-NFM-Client`。通过 `GET api/v1/session` 核对本人身份，经 `GET api/v1/capabilities` 和 `GET api/v1/roots` 取得服务能力和授权根；`GET api/v1/openapi.json` 同样需要鉴权。换账号、令牌过期或撤销、服务重启及实例变化时重新核验本连接的会话与授权。主动撤销调用 `POST api/v1/client-sessions/revoke`。
5. `capabilities` 汇总账号所有授权根的功能。文件菜单先匹配同一 NAS、协议入口、完整目录前缀和 `root_id`，再使用该根的 `permissions`、`read_only`、`video_sharing` 等字段。卷入口的 `volumes.locations` 描述服务端网页位置。目录真实读写仍由 NAS ACL 决定。服务端当前对 SMB 根的 `revision` 返回空串；涉及写入和分享时从文件 `stat` 获取版本，并按该接口的规则提交。

### 实测权限

| 受限账号可见根 | 文件操作 | 发布能力 |
| --- | --- | --- |
| `nas-test` | 允许列表、读取、上传、复制、删除作业及受约束的上传提交和清理。根内仍按账号 ACL 检查。 | 本账号在此根的分享和发布标志为关闭。 |
| `w05-sample`、`recording-pilot` | 两个根都只读。 | 本账号的分享和发布标志为开启，具体目标继续由分享接口校验。 |
| 未授权的 OA 测试根 | 根清单省略，查询目录返回 `403 permission_denied`。 | 由 OA 独立授权。 |

SSH 从当前配置核对，三个可见根中仅 `nas-test` 有受限上传委托。App 的真实上传入口需核对当前根的实际协议能力。现阶段可用验收记录的显式测试映射联调；面向其他部署的逐根协议能力由服务端补齐后接入。App 可先接入会话、只读目录和错误状态。

### 错误样例

响应形状为 `{"error":{"code":"unauthorized"},"request_id":"..."}`。HTTP 状态、稳定原因码和请求 ID 用于映射用户提示与诊断。[错误响应实现](../../internal/server/server.go#L354)

| HTTP 与原因码 | 处理 |
| --- | --- |
| `401 unauthorized` | 清理当前失效会话并按连接状态重新核验。缺少或错用客户端标识、令牌已撤销也返回此码。登录请求返回此码时提示检查 NAS 账号及访问权限。 |
| `403 permission_denied` | 以当前账号、目录和目标文件权限为准，刷新该根的状态。 |
| `412 precondition_failed` | 核对实例及部署绑定，暂停对变化实例的会话提交。 |
| `400 invalid_request` | 核对客户端标识、JSON 和参数。 |
| `422 capability_unavailable` | 按当前部署提供可用的原 SMB／WebDAV 功能。 |
| `429 queue_full`、`503 nas_unavailable`、`504 timeout` | 保留具体原因。读取可重新核验；已有写任务先查原结果。 |

## A10／A11 接入边界

| 项目 | 本基线可用的接口或后续交接点 |
| --- | --- |
| A10 递归删除、同根目录复制 | `POST api/v1/file-deletions`、`POST api/v1/file-copies` 提交 `root_id`、`source_path` 和 `source_version`。复制另带目标父路径及名称。创建时使用 `Idempotency-Key`，以 `GET api/v1/jobs/{id}` 查询、`POST api/v1/jobs/{id}/cancel` 取消。 |
| A10 受限上传收尾 | `POST api/v1/protocol-uploads` 带 `Idempotency-Key` 和 `root_id`、`path`、`size_bytes`、`protocol`。持久上传与流式上传均按返回的 `temporary_path` 沿原协议写入，关闭句柄后再提交同 ID 的 `/complete`，检查最终文件和清理状态。 |
| A11 分享 | 现有本人会话接口 `GET api/v1/files/share` 查询选择，`POST api/v1/files/share` 创建或复用视频、图片和文件夹分享。使用服务端返回的完整 HTTPS `url` 和 `expires_ms`，访问方式读取管理接口。分享地址设置和 OA 分享权限随本轮新增服务能力单独核对。 |
| A11 图库 | `GET api/v1/galleries` 和 `GET api/v1/galleries/{id}/entries` 返回授权图库及按需目录内容。将 `next_after` 作为下页的 `after` 参数，`cover=1` 取首图。尺寸字段缺失时沿用 App 原图读取。 |
| 视频压缩成品落位 | 已有任务、私有回传回读、人工核查及发布接口。写入授权共享目录后的 `root_id`、相对路径、版本与发布状态随本轮成品落位功能交接。 |

首次提交响应丢失时，可用原始请求、原幂等键及相同的账号、客户端和服务实例找回文件作业或受限上传任务。有任务 ID 后按 ID 查询。只有取得明确终态才向用户展示成功；部分完成及待核对保留原任务和原因。[受限上传和恢复](../native-client-and-upload-delegation.md)

## 验收记录与交接

- 当前镜像的真实 NAS 只读探针完成 22 项检查，覆盖 HTTPS、匿名拒绝、实例校验、本人会话、客户端标识、能力、权限、只读参考文件、图库封面和撤销。另确认同一只读文件经 Docker 接口的 SMB 后端和直连 WebDAV 返回的 24 字节完全一致。使用原有专用受限账号，本次 NAS 文件操作为只读。
- SMB／WebDAV 原协议写入收尾此前在已授权夹具上验证过。App 两条真实上传入口、App 文件作业、普通部署的可信自动发现及媒体成品落位仍按后续批次验收。[原协议既有实测](../native-client-and-upload-delegation.md#当前开发-nas-结果)
- App 对话可用本页和 JSON 夹具开始 A09。后续服务端每次更新接口，同步公开字段、原因码及候选修订，真实 NAS 联调时连同对应 Worker 和 App 版本一并记录。
