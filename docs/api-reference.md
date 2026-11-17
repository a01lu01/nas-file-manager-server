# NFM Server 当前 API 参考

## NAS 会话及网页增量

2026-11-13 增加配置后的 NAS 本地用户会话。`POST /api/v1/session` 接受 JSON 账号与密码，签名 SMB 认证成功后设置限定路径的 HttpOnly／SameSite Cookie。`GET /api/v1/session` 查询本人身份，`POST /api/v1/session/logout` 撤销当前浏览器令牌。Cookie 写请求需要同源及 `X-NFM-Request: 1`。配置带路径前缀的 `public_url` 时，全部接口加相同前缀。

`POST /api/v1/directories` 接收 `root_id`、`path` 并排他创建文件夹。`GET /api/v1/uploads` 返回本人最近 100 条持久上传记录，单项查询继续返回实际已确认偏移。上传内容偏移通过既有 `?offset=` 参数传递。

NAS 主体只进入 `nas_smb` 根，固定 API Key 进入原有 `delegated_local` 根。实际权限交由对应 NAS 用户会话执行。`nas_user_authentication` 在配置并接入 NAS 后端时报告为 true。写入时网络故障导致结果无法确认可返回 `operation_result_uncertain`，任务状态为待核验。

认证、文件、任务和上传的详细契约随 OpenAPI 一同维护。[NAS 会话与文件语义](nas-user-web-preview.md)


API 版本为 `v1`，服务开发版本为 `0.1.0-dev`。机器定义随 `internal/server/openapi.json` 提供，也可在认证后读取 `/api/v1/openapi.json`。

## 1. 身份和响应

请求使用 `Authorization: Bearer <API_KEY>`。每个应用、管理员与媒体节点配置独立 Key，普通认证在内存完成。根列表返回授权根 ID，文件路径使用该根下的 UTF-8 相对路径。

成功响应按接口返回对象，失败返回 `error.code` 与 `request_id`。权限、路径、冲突、源变化、超时、空间不足及结果待确认使用稳定代码。服务维护自己的任务／上传实例和幂等记录。

## 2. 已实现接口

| 方法与路径 | 内容 |
| --- | --- |
| `GET /healthz`、`GET /readyz` | 进程与数据库，返回版本／修订 |
| `GET /api/v1/capabilities` | 当前主体可用能力、实例及执行身份模型 |
| `GET /api/v1/roots` | 授权根及权限，返回根修订 |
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

## 4. 上传

登记同样使用幂等键。

```json
{
  "root_id": "shared",
  "path": "视频/录像.mp4",
  "size_bytes": 10485760
}
```

调用方使用返回的 ID，分片请求携带明确 `Content-Length` 和正确 `offset`。网络中断后先查询 `received_bytes`，根据当前实际偏移继续。

服务为临时对象登记身份，写入结束后通过 `complete` 核对和提交。发布意图已持久保存时，重复 `complete` 依据原对象确认。目标已被其他对象占用时采用编号，实际名称通过 `final_path` 返回。

普通上传状态与临时清理结果分别读取。已提交正式文件在取消请求后保留，临时对象被替换时进入待核对。HTTP 内核的完整性等级为 `length_identity_and_fsync`。

## 5. 服务与后续媒体接口

当前主体为管理员显式授权的服务应用。普通 NAS 用户会话、App 原协议上传代办和媒体租约／任务专属数据入口按各自阶段实现。媒体节点目前可进行 Key 认证和能力查询，任务接口在 D13 接通后联调。

完整接口字段、状态和 HTTP 响应以同时交付的 OpenAPI 及实际版本为准。

## 原生客户端与原协议上传

服务新增实例信息、原生客户端会话签发／撤销及 SMB／WebDAV 上传登记、查询、完成与取消接口。配置、信任前提、权限及提交顺序见[接入说明](native-client-and-upload-delegation.md)，完整字段见随包 OpenAPI。原生请求同时提供 Bearer 令牌及绑定的 `X-NFM-Client`。

## 已确认上传事件

配置根开启后，可使用 `GET /api/v1/upload-events` 按当前主体、根和游标读取已确认的文件发布记录。记录时机、保留、游标及兼容行为见[上传完成事件](upload-events.md)。

## 可选文件监测

管理员配置本地根映射后，`GET /api/v1/file-monitoring` 查询覆盖和事件计数，`GET /api/v1/file-monitoring/candidates` 查询当前账号实际可读的观察，`GET /api/v1/file-monitoring/changes` 分页读取变更历史，`POST /api/v1/file-monitoring/resume` 继续已知缺口的有界补查。历史额外要求列表授权，并核对两侧父目录的当前 NAS 枚举权限。外部写入保留写入中／待核验状态，精确匹配正式提交事件的记录可显示服务端已确认提交。 [外部文件变化监测](file-monitoring.md)

`POST /api/v1/file-monitoring/candidates/{id}/inspect` 使用 `root_id` 及列表中的 `version` 对稳定候选执行手动格式初检。返回 `inspection` 和是否复用同版本结果的 `cached`。最多读取 64 KiB／128 次，全局 1 个消费者、5 秒操作预算，缓存命中继续验证实际 NAS 权限和元数据。结果保存文件头识别及部分图片尺寸，完整媒体检查和准入随后接入媒体节点。完整字段以当前 OpenAPI 为准。

## 稳定视频登记与位置跟踪

`POST /api/v1/videos` 登记已初检的视频候选，`GET /api/v1/videos` 及按 ID 查询返回当前授权映射。`POST /api/v1/videos/{id}/verify` 核对已知源位置，`POST /api/v1/videos/{id}/relocate` 显式恢复同一源版本的新位置。修订防止迟到的确认覆盖新位置，记录独立于候选与历史保留。OpenAPI 当前为 39 条路径，初始资产为 `header_only`、发布指针为空。[稳定视频映射](video-mapping.md)
