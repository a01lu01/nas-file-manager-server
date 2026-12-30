# NFM Server 当前 API 参考

0.3.3 构建 1 支持 [OA 外网直传与附件](#oa-直传与附件)和[单独确认删除成品](#成品核查)。应用密钥继续留在 OA 后端，客户端只接收单文件短期凭据。[接入步骤和异常处理](oa-integration-0.3.3.md)

0.3.2 新增[账号到期、登录证据、受管组、权限历史、批量通知、文件收集和培训](oa-integration-0.3.2.md)。节点可通过 `media.worker.task_filter.v1` 协商 `X-NFM-Task-Kinds`，图片任务返回 `task_number`，详见[节点兼容与升级](0.3.2-server-handoff.md)。

0.3.1 新增[账号资料、权限预览、邮件记录与临时凭据](oa-integration-0.3.1.md)，另见 [Webhook、媒体派发和绿联配置](0.3.1-server-handoff.md)。0.3.0 新增[图库维护、任务显示编号、逐人通知与补发](0.3.0-server-handoff.md)。所有路径均保留原认证要求。具体字段和错误条件请查看 API 中心 OpenAPI。

## NAS 会话及网页增量

2026-11-13 增加配置后的 NAS 本地用户会话。`POST /api/v1/session` 接受 JSON 账号与密码，签名 SMB 认证成功后设置限定路径的 HttpOnly／SameSite Cookie。`GET /api/v1/session` 查询本人身份，`POST /api/v1/session/logout` 撤销当前浏览器令牌。Cookie 写请求需要同源及 `X-NFM-Request: 1`。配置带路径前缀的 `public_url` 时，全部接口加相同前缀。

`POST /api/v1/directories` 接收 `root_id`、`path` 并排他创建文件夹。`GET /api/v1/uploads` 返回本人最近 100 条持久上传记录，单项查询继续返回实际已确认偏移。上传内容偏移通过既有 `?offset=` 参数传递。

NAS 主体只进入 `nas_smb` 根，固定 API Key 进入原有 `delegated_local` 根。实际权限交由对应 NAS 用户会话执行。`nas_user_authentication` 在配置并接入 NAS 后端时报告为 true。写入时网络故障导致结果无法确认可返回 `operation_result_uncertain`，任务状态为待核验。

认证、文件、任务和上传的详细契约随 OpenAPI 一同维护。[NAS 会话与文件语义](nas-user-web-preview.md)


0.3.3 构建 1 沿用 `v1`。授权、上传及分享兼容性见 [API 中心更新说明](0.2.4-api-center.md)。机器定义随 `internal/server/openapi.json` 提供，也可在认证后读取 `/api/v1/openapi.json`。

## 1. 身份和响应

请求使用 `Authorization: Bearer <API_KEY>`。每个应用、管理员与媒体节点配置独立 Key，普通认证在内存完成。根列表返回授权根 ID，文件路径使用该根下的 UTF-8 相对路径。

成功响应按接口返回对象，失败返回 `error.code` 与 `request_id`。权限、路径、冲突、源变化、超时、空间不足及结果待确认使用稳定代码。服务维护自己的任务／上传实例和幂等记录。

## 2. 已实现接口

| 方法与路径 | 内容 |
| --- | --- |
| `GET /healthz`、`GET /readyz` | 进程与数据库，返回版本／修订 |
| `GET /api/v1/capabilities` | 当前主体可用能力、实例及执行身份模型 |
| `GET /api/v1/roots` | 授权根及可选挂载清单。`catalog_only: true` 仅用于展示，`capabilities` 与 `permissions` 均为空 |
| `GET /api/v1/files` | `root`、`path`、`after`、`limit`，最多 200 项，按文件名码点排序 |
| `GET /api/v1/files/stat` | `root`、`path`，返回大小、修改时间和版本 |
| `GET /api/v1/files/content` | `root`、`path`、可选 `version`，标准 Range／ETag |
| `POST /api/v1/file-deletions` | 持久删除意图 |
| `POST /api/v1/file-copies` | 持久复制意图 |
| `GET /api/v1/jobs` | 本人最近 100 个任务 |
| `GET /api/v1/jobs/{id}` | 原任务状态与结果 |
| `POST /api/v1/jobs/{id}/cancel` | 停止派发并核对在途工作 |
| `POST /api/v1/uploads` | 上传前登记及同一意图去重 |
| `GET /api/v1/uploads/{id}` | 上传阶段及实际已收字节 |
| `PUT /api/v1/uploads/{id}/content?offset=...` | 实际偏移续写，单请求最多 8 MiB |
| `POST /api/v1/uploads/{id}/complete` | 原对象核验、排他提交及重复确认 |
| `POST /api/v1/uploads/{id}/cancel` | 上传停止及本人临时对象清理 |
| `POST /api/v1/admin/reload` | 管理员重新载入 Key／权限，其他配置变化通过重启应用 |

### OA 直传与附件

所有路径相对 `/api/v1/`。下表中 `{id}` 是上传会话 ID，`{ticket}` 是短票编号，`{file}` 取绑定结果的 `file_id`。批次和附件标识由 OA 分配。除了 Server 返回的客户端取件或上传地址，其余操作由 OA 后端执行。

| 方法与路径 | 用途 |
| --- | --- |
| `POST oa/uploads` | 按批登记，逐项指定目的地、大小、MIME、上传方式和归档方式 |
| `GET oa/uploads/{batch}`、`POST oa/uploads/{batch}/cancel` | 核对已登记项、取消未完成项，已确认的文件保留 |
| `POST transfer-tickets`、`POST transfer-tickets/batch` | 签发单项或批量短票，选择 `header` 或 `url` |
| `DELETE transfer-tickets/{ticket}` | 撤销一张票，上传会话仍可按权限查询 |
| `GET uploads/{id}`、`POST uploads/{id}/complete`、`POST uploads/{id}/cancel` | 复用上传状态、后端确认及取消。直传客户端使用签发返回的地址 |
| `POST oa/files`、`GET oa/files/{file}`、`GET oa/files/{file}/content` | 以路径和版本绑定，按文件标识查询、读取 |
| `GET oa/attachments/{attachment}/versions` | 查看当前可见历史，按 `before` 分页 |
| `GET oa/attachments/{attachment}/versions/{number}/content` | 下载历史版本 |
| `POST oa/attachments/{attachment}/versions/{number}/restore` | 使用幂等键恢复为新版本 |
| `POST nas/temporary-grants`、`GET nas/temporary-grants/{grant}`、`DELETE nas/temporary-grants/{grant}` | 申请、核对及提前收回指定 DSM 账号的临时目录授权 |

### 成品核查

以下操作供获授权的媒体管理界面使用。OA 直传权限不授予媒体成品删除权。

- `POST media-tasks/{id}/discard` 的清理范围仍限私有暂存。
- `GET media-tasks/{id}/delete-output?root=...` 预检，返回 `source`、`target`、`size_bytes`、`staged_bytes`、`attempt`、`proof`、`expires_ms`。先展示保留和删除对象，预检有效期五分钟。
- 用户确认后 `POST media-tasks/{id}/delete-output`，提交 `root_id`、原预检的 `attempt`、`proof`、`expires_ms` 和 `confirm: true`。`deleted: true` 表示共享成品已删除，若 `cleanup_pending: true`，仍需清理剩余私有暂存。过期、目标变化或权限冲突时重新核对。不得按名称另行删除。

## 3. 文件任务

复制和删除提交携带 `Idempotency-Key`，长度为 8～128。相同主体和意图返回原任务，内容变化返回 `idempotency_conflict`。源版本通过文件详情取得。

```json
{
  "root_id": "shared",
  "source_path": "测试目录",
  "source_version": "<文件详情返回的版本>"
}
```

复制额外接受 `target_parent` 及可选单文件名 `target_name`。空目标父路径表示根目录。提交新任务返回 202，重复提交返回 200。

任务区分 `queued`、`running`、`stopping`、`stopped`、`succeeded`、`failed`、`partial` 和 `needs_verification`。`confirmed_items/bytes` 统计已确认结果，`result.active_bytes/active_size` 表示当前临时复制进展。重复执行的新意图由调用方另发新幂等键。

## 4. 上传与 OA 目录选择

OA 从 `GET /roots` 读取挂载清单，保存 `roots[].id` 与根内相对路径。`locations[].volume` 和 `locations[].path` 用于展示。给定根 ID 和相对路径即可直接查询 `GET /files/stat`、读取 `GET /files/content` 或登记上传。若只保存了旧卷路径，应先由 OA 在本应用可见且授权的挂载中确认位置，遇到同名或未授权的条目请交由用户选择。空目录的起点使用 `.`。

「应用与密钥」使用 `mount_policy` 配置挂载的全局权限，目录例外按整组权限覆盖。管理端 `show_mounts` 可将尚未授权操作的位置列入清单。`catalog_only: true` 表示只显示目录信息，`available` 表示绑定就绪。根据每个根的 `capabilities` 决定可用操作。

NAS 账号管理、邮件通知和文档收集见 [OA 联调指南 · 账号、权限与邮件](oa-integration-0.3.0.md)。账号列表可选按 `state=enabled` 或 `state=disabled` 筛选。从首页传 `include_total=1` 可请求授权范围内的完整账号总数。系统完成账户清点后返回 `managed_total`，该计数独立于关键词和状态。

应用 `upload` 还依赖授权根、Docker 绑定和容器实际服务身份的目录及文件权限。`GET /api/v1/roots` 不探测写入。首次部署和新增根时请参照[群晖部署与目录权限](synology-access.md)核对。`POST /api/v1/directories` 也需要 `upload`。

登记同样使用幂等键。`size_bytes` 必须是非负整数，漏传、`null` 或负数会返回 `400`，上传空文件须显式传 `0`。

```json
{
  "root_id": "shared",
  "path": "视频/录像.mp4",
  "size_bytes": 10485760
}
```

同一主体、同一幂等键和同一请求重放，会返回先前的上传记录。HTTP `200` 可能仍为 `state=failed`。确认原登记失败、`received_bytes=0` 且没有成品时，先修复原因，再保留应用密钥、使用新 `Idempotency-Key` 重新登记。超时或结果待核对时仍用原意图查状态，避免重复提交。

调用方使用返回的 ID，分片请求携带明确 `Content-Length` 和正确 `offset`。网络中断后先查询 `received_bytes`，根据当前实际偏移继续。

服务为临时对象登记身份，写入结束后通过 `complete` 核对和提交。发布意图已持久保存时，重复 `complete` 依据原对象确认。目标已被其他对象占用时采用编号，实际名称通过 `final_path` 返回。

普通上传状态与临时清理结果分别读取。已提交正式文件在取消请求后保留，临时对象被替换时进入待核对。HTTP 内核的完整性等级为 `length_identity_and_fsync`。

## 5. 媒体核验接口

媒体核验默认关闭。启用后，管理主体可以明确送检，专门配置的节点可领取、续约、按范围读取绑定的两份媒体及回传报告。接口、配置、状态与续读条件见[换版核验任务接口](media-verification-api.md)。

完整接口字段、状态和 HTTP 响应以同时交付的 OpenAPI 及实际版本为准。

## 原生客户端与原协议上传

服务新增实例信息、原生客户端会话签发／撤销及 SMB／WebDAV 上传登记、查询、完成与取消接口。配置、信任前提、权限及提交顺序见[接入说明](native-client-and-upload-delegation.md)，完整字段见随包 OpenAPI。原生请求同时提供 Bearer 令牌及绑定的 `X-NFM-Client`。

## 已确认上传事件

配置根开启后，可使用 `GET /api/v1/upload-events` 按当前主体、根和游标读取已确认的文件发布记录。记录时机、保留、游标及兼容行为见[上传完成事件](upload-events.md)。

## 可选文件监测

管理员配置本地根映射后，`GET /api/v1/file-monitoring` 查询覆盖和事件计数，`GET /api/v1/file-monitoring/candidates` 查询当前账号实际可读的观察，`GET /api/v1/file-monitoring/changes` 分页读取变更历史，`POST /api/v1/file-monitoring/resume` 继续已知缺口的有界补查。历史额外要求列表授权，并核对两侧父目录的当前 NAS 枚举权限。外部写入保留写入中／待核验状态，精确匹配正式提交事件的记录可显示服务端已确认提交。 [外部文件变化监测](file-monitoring.md)

`POST /api/v1/file-monitoring/candidates/{id}/inspect` 使用 `root_id` 及列表中的 `version` 对稳定候选执行手动格式初检。返回 `inspection` 和是否复用同版本结果的 `cached`。最多读取 64 KiB／128 次，全局 1 个消费者、5 秒操作预算，缓存命中继续验证实际 NAS 权限和元数据。结果保存文件头识别及部分图片尺寸，完整媒体检查和准入随后接入媒体节点。完整字段以当前 OpenAPI 为准。

## 文件页分享

- `GET /api/v1/files?root=…&path=…&video_mappings=1` 在同一分页返回有权分享和发布的用户可见的映射状态。当前文件身份和版本须与登记一致。
- `GET /api/v1/files/share` 使用 `root`、`path`、`kind` 和 `version` 查询文件或文件夹的分享选项。同目录尾缀、配置的跨目录对应关系及已保留的换版候选会返回可核对的录像映射。每个对象使用当前 NAS 会话核对读取权限。
- `POST /api/v1/files/share` 使用 `root_id`、`path`、`kind`。视频提交列表中的 `version`，换版给出明确的 `video_id` 和 `mapping_revision`，选择媒体机成品时给出 `encoding_check_id`。结果包含链接、有效期和视频修订。核验和事务检查通过后提交发布及链接。
- 指定 `rules` 时，使用 `expires_ms`（Unix 毫秒）和 `access_mode`，并可设置 `passcode` 和 `allow_download`。提交需带 8 至 128 字符的 `Idempotency-Key`，重试沿用相同请求正文和标识。响应返回实际到期时间、访问方式、是否需要提取码和是否允许下载。
- 新分享地址使用 `/s/<短码>`，客户端直接使用响应中的 `url`。已发出的长链接继续适用原分享记录的有效期、撤销和访问规则。测试播放器原生控件时，可在分享页 URL 后附加 `controls=native` 查询参数。
- `GET /api/v1/shares` 支持跨目录列出当前主体可管理的视频、图片、Office、普通文件及文件夹分享。`kind` 和 `status` 可选，`after` 沿用响应的 `next_after`。列表含创建时间、到期时间和状态，现有读取权限有效时返回名称及相对路径，处于有效期且可读取时返回可复制链接。
- `POST /api/v1/folder-shares/revoke` 使用 `root_id` 和 `share_id` 撤销自己的文件夹分享。五类分享均可用 `POST /api/v1/shares/{id}/revoke` 并传 `kind` 统一撤销。
- 公开 `/s/{token}` 根据目标打开播放器或动态文件夹。录像 Range 带有固定版本的标签。版本切换后，旧视频流请求返回 `412`，播放页通过同一链接获取当前流地址。目录内容与读取权限在分页和实际播放时核对。
- 公开分享在授权成功后展示当前播放文件名。文件夹的 dir 和 file 均相对所分享的目录，使用 after 或 before 分页；从播放页返回会保留原分页和条目位置。

## 稳定视频登记与位置跟踪

`POST /api/v1/videos` 登记已初检的视频候选，`GET /api/v1/videos` 及按 ID 查询返回当前授权映射。`POST /api/v1/videos/{id}/verify` 核对已知源位置，`POST /api/v1/videos/{id}/relocate` 显式恢复同一源版本的新位置。修订防止迟到的确认覆盖新位置，记录独立于监测候选与历史保留。初始资产为 `header_only`、发布指针为空。

具有同根 `video_manage`、读取和列表授权的管理主体，可使用 `GET/POST /api/v1/videos/{id}/replacement` 查询和保存候选，或通过 `POST /api/v1/videos/{id}/replacement/keep` 保留当前版。初次保存返回 201；仍有效的同版本重复提交返回 200。若初检记录已淘汰，使用 GET 读取保留的决定。过期映射、已被占用的文件或普通提交此前已关闭的同版本候选均返回稳定冲突代码。

以 `POST /api/v1/videos/{id}/replacement/reopen` 显式恢复最近一次关闭的候选。再次核对原源资产、映射修订、成品对象及权限，保留旧决定，返回新候选 ID。旧决定的请求不能作用于新候选。[稳定视频映射](video-mapping.md)


## 管理与分享

- `GET /api/v1/admin/settings` 和 `POST /api/v1/admin/settings` 读取或提交带修订的卷、监测、录像关联、图库及媒体派发配置，重启生效。可用根及挂载由部署环境预先配置。
- `GET /api/v1/admin/applications` 和 `POST /api/v1/admin/applications` 管理委托根的应用和密钥。将返回的新密钥复制给调用端。[应用授权](api-center.md)
- `GET /api/v1/admin/application-calls`（`0.2.5` 新增，管理员只读）按 `application_id`、`request_id`、`operation`、`outcome`、`from_ms`、`through_ms`、`limit`（默认 50、最大 200）查询内存环形缓存（容量 2000）中的应用调用记录、上传阶段与 `403 permission_denied` 原因归因（`application_grant`、`mount_unavailable`、`read_only_root`、`service_account_fs`、`unknown`）及排障建议；不记录密钥、请求体、原始文件名或完整分享链接，不阻塞业务请求。
- `POST /api/v1/files/share` 支持 `image`、`folder`、`video`、`office` 和 `file`。应用显式要求复用时，若旧链接与请求的 `rules` 冲突，返回 `409 share_rules_conflict`，不返回旧链接。图片绑定当前文件版本，`POST /api/v1/image-shares/revoke` 撤销调用者的图片分享。`POST /api/v1/shares/{id}/access` 带 `kind` 和 `mode` 修改访问方式，允许 `anonymous`、`registered`、`account`。
- `GET /api/v1/media-tasks?root=...` 列出有权核查的自动任务。成品 Range 入口为 `GET /api/v1/media-tasks/{id}/preview?root=...`，`POST /api/v1/media-tasks/{id}/review` 使用 `root_id` 和 `decision` 记录 `approved` 或 `rework`。
- `GET /api/v1/galleries` 列出调用者可访问的可选图库。用 `GET /api/v1/galleries/{id}/entries` 按需列目录，`cover=1` 获取当前目录的首张符合条件的图片。文件继续用已有内容入口读取。
- `GET /api/v1/gallery-albums` 分页读取已授权相册。可指定 `gallery`、`sort=name|added|updated|recent|progress`、`direction=asc|desc` 及 `favorite=1`。加载下一页时使用响应的 `next_after`，并沿用筛选条件。整理状态以 `statuses` 返回。
- `POST /api/v1/galleries/{id}/scan` 请求后台重扫调用者可访问的指定图库。`POST /api/v1/galleries/{id}/albums/{album}/reading` 保存 `favorite`、当前 `image` 和从 1 起算的 `page`。相册图片仍按文件名自然升序获取。
