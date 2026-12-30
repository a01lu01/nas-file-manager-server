# NFM Server 0.3.3 构建 1 · OA 直传与附件联调

旧应用可继续使用[原有上传与账号接口](oa-integration-0.3.2.md)。以下路径都相对反向代理前缀下的 `/api/v1/`。以部署实例导出的 OpenAPI 为准。联调先用独立验收目录，不在真实员工目录上试撤权。

**先选上传流程。** 已经跑通 `POST uploads` 的业务可以继续原流程。需要网页／小程序直传、跨目录批次、NFM 内容校验或 OA 审批后归档时，改用 `POST oa/uploads`。新登记的单文件表单采用 POST 传文件，手动归档由 OA 后端另行确认。不要混用两套客户端提交逻辑。

## 1. 开通与外网入口

先由 OA 后端使用 `Authorization: Bearer <应用密钥>` 调用 `GET capabilities`、`GET roots`。JSON 请求带 `Content-Type: application/json`。选择已授权的根 ID 和存在的根内目录。`catalog_only: true` 只表示可见。服务账号的挂载、读写权限与应用授权分别核对，尤其要实测目标子目录。旧密钥不会自动增加权限。

| 场景 | 必要授权 | 还要检查 |
| --- | --- | --- |
| 浏览目录并选取文件 | `list`、按需 `read` | 目标根与路径可用，写入前先建好父目录 |
| 新版直传、查询与确认 | `oa_direct` + `upload` | 私有暂存和目标目录可写，提供 `attachment_id` 时还需 `oa_files` |
| URL 取件、Office 页和派生图 | `oa_direct` + `read` | 按需绑定原件 `version`，预览页与内容地址分别使用 |
| 绑定普通文件、查询或读取历史 | `oa_files` + `read` | 恢复旧版还需 `oa_direct` + `upload`，保留原版本 |
| 临时授予 DSM 子目录权限 | 账号操作 `temporary_grants` + 目标根 `list`、`read` | 写模式再加 `upload`，仅限管理员指定的受管共享 |

`oa_direct` 和 `oa_files` 在根上授权。`temporary_grants` 属于账号操作。三项均由管理员按需打开。

OA 后端验证员工和业务权限，持有应用密钥。网页和小程序只拿单文件短票。配置可从外网访问的 HTTPS 入口和 `public_url`，包含反代子路径。代理需转发 OPTIONS、Range、Authorization、Content-Type、查询参数及上传请求体，设置合适的请求大小和超时，关闭直传路径的敏感日志和缓存。网页跨域签发时填精确的 `origin`，如 `https://oa.example.org`，包含实际非默认端口，不带路径、通配符或尾斜线，小程序按实际环境登记请求、上传、下载和业务域名。不要将应用密钥、短票、带票 URL、Office 页片段写入日志或长期保存。

[DSM 反代示例](../deploy/nginx-dsm.nfm-server-dev.conf.example)只允许本机和示例网段，请按实际对外入口核对访问范围。示例将单次请求体限制为 9 MiB，表单还要计入 multipart 开销。若收到 HTTP 413 且没有 NFM 请求 ID，先检查各层代理的大小限制。大文件可在登记时选择分片上传，每片都要小于代理上限。

## 2. 登记、签发、传输、确认

OA 按业务预分配 `batch_id` 和唯一 `item_id`。编号使用字母或数字开头的 1–96 个 ASCII 字母、数字、点、下划线或连字符。以下为 `POST oa/uploads`，样例大小应换成文件的实际字节数。一次 1 至 100 项，`size_bytes` 和 `max_size_bytes` 均为正整数字节数。即使 HTTP 200，也要按 `item_id` 检查每项的 `id`、`state` 或 `error_code`。同应用、同批、同项、同参数重试复用会话。允许顶层 `root_id` 和 `directory` 为单文件名补前缀，跨目的地建议每项写完整相对路径。

```json
{"batch_id":"meeting-2027","items":[
  {"item_id":"photo-1","root_id":"ROOT_A","path":"收集/合影.jpg","size_bytes":321982,"mode":"single","commit_mode":"manual","allowed_mime_types":["image/jpeg"],"max_size_bytes":10485760,"validate_content":true,"attachment_id":"meeting-cover"},
  {"item_id":"video-1","root_id":"ROOT_B","path":"录像/开场.mp4","size_bytes":27123134,"mode":"resumable","commit_mode":"auto","allowed_mime_types":["video/mp4"],"max_size_bytes":52428800,"validate_content":true}
]}
```

1. 后端 `POST transfer-tickets`，请求 `{"purpose":"upload","upload_id":"登记返回的 id","delivery":"header","ttl_seconds":600}`。`header` 返回相对 `endpoint` 和 `token`，客户端拼接 API 基址，使用 `Authorization: Bearer <token>`。`delivery:"url"` 直接使用 `url`，不要再带 Authorization。
2. `single` 最多 64 MiB。向票据地址 POST multipart，唯一字段 `file`。网页使用 `FormData.append("file", file)`，让浏览器生成 boundary。小程序用 `wx.uploadFile`，`name` 填 `file`。目标路径取登记值。`resumable` 用 `PUT <票据地址>?offset=0` 传二进制，单块 1 字节至 8 MiB，声明实际长度。下一块以 `GET uploads/{id}` 的 `received_bytes` 为准。断线或丢响应先查再续。
3. 自动模式在校验通过后归档。手动模式到达 `ready` 仍是私有暂存，OA 后端确认后 `POST uploads/{id}/complete`。只有 `completed` 才计入业务完成。按 `GET oa/uploads/{batch}` 对账。`upload.ready` 和 `upload.completed` 可能重投、延迟或乱序，按应用和上传 ID 去重。
4. 上传票最长 3600 秒，读取票最长 600 秒，临时授权可进一步缩短。服务重启或票过期重新签发。`DELETE transfer-tickets/{ticket_id}` 只撤票。取消单项用 `POST uploads/{id}/cancel`，整批用 `POST oa/uploads/{batch}/cancel`。未完成会话最长 7 天，空闲 24 小时或就绪后 24 小时过期，以最早者为准。取消不会撤回已落位文件。

`validate_content` 必须为 true。支持 JPEG、PNG、WebP、MOV、MP4、PDF、DOC/XLS/PPT 及 DOCX/XLSX/PPTX。白名单应与目标后缀和实际内容匹配。体积受业务和 Server 双重限制，Office 压缩包可另设 `max_unpacked_bytes`，解压总量最多 64 MiB。结构校验不保证所有设备能解码。失败、状态待核对或权限变化时先查原会话，避免更换 ID 重复提交。

### OA 如何判断一项是否完成

例如，登记返回以下节选时，只给第一项签票。第二项没有会话 ID，先排查根授权和目标目录，OA 自己保留未登记成功的明细。批次查询只返回当前应用仍可访问的已登记项。

```json
{"batch_id":"meeting-2027","items":[
  {"item_id":"photo-1","id":"<上传会话 ID>","state":"registered","received_bytes":0},
  {"item_id":"video-1","error_code":"permission_denied"}
]}
```

| `GET uploads/{id}` 状态 | OA 下一步 |
| --- | --- |
| `registered`、`receiving` | 使用原会话。分片按 `received_bytes` 从原文件续传，偏移冲突时重新查询。表单上传不拼接残片。 |
| `validating`、`committing`、`cancelling` | 等待并复查。客户端超时后不重复登记。 |
| `ready` | 内容校验已通过，尚未归档。核对业务单、人员和附件版本，确认后由 OA 后端完成，拒绝则取消。 |
| `completed` | 核对 `root_id`、`final_path`、`size_bytes`、`version` 和 `completed_ms` 后入账。同名时以实际落位路径为准。 |
| `failed`、`expired`、`cancelled` | 查看 `error_code` 和清理状态。确认终态、处理原因后，再为新提交分配新的明细号。 |
| `needs_verification` | 保留原 ID，核对文件和任务。结果不明时停止自动重试。 |

短票的 `expires_ms` 与上传会话的 `session_expires_ms` 独立。传输阶段还看 `idle_expires_ms`，就绪后改看 `ready_expires_ms`。字段为 Unix 毫秒。若短票已过期而会话仍可接收，按原 `id` 重签。`ready` 时直接走 OA 确认流程。事件接收按[订阅与验签说明](0.3.1-server-handoff.md#事件订阅)配置，手动归档流程同时订阅 `upload.ready` 和 `upload.completed`。按 `event_id` 去重，并以会话查询结果核对业务状态。

## 3. 读取、预览与历史

- `POST transfer-tickets` 可传 `{"purpose":"preview","root_id":"ROOT_A","path":"收集/报告.docx","delivery":"url"}`。Office 文件（DOC、DOCX、XLS、XLSX、PPT、PPTX）预览上限为 50 MiB。打开完整 `preview_url`，保留 `#` 后的片段。原件读取使用票据地址。预览和原件共用同一撤票范围。视频播放使用 `purpose:"play"` 并支持 Range，下载用 `purpose:"download"`。可附 `version` 防止同路径换档。
- 当页批签用 `POST transfer-tickets/batch`，请求为 `{"items":[...]}`，最多 100 项，按请求顺序逐项读取凭据或错误。图片预览可加 `variant:"thumbnail"`（长边 320）或 `"screen"`（长边 1600），不填取原件。视频 `"cover"` 仅取已有封面，缺失用占位。
- `POST oa/files` 传 `root_id`、`path`、`version` 绑定普通文件。保存响应的 `file_id`，将其代入 `GET oa/files/{file}` 查当前状态，追加 `/content` 读取。仅采信可核对的身份和成对移动证据。移出权限范围、原名被复用或外部事件缺失时停止读并人工核对。
- 登记时传一致的 `attachment_id`，成功提交才增加附件版本。`GET oa/attachments/{attachment}/versions` 查历史，`next_before` 大于 0 时将其作为下一页的 `before`。追加 `/{number}/content` 下载指定版本。`POST oa/attachments/{attachment}/versions/{number}/restore` 带 8–128 字节、重试保持一致的 `Idempotency-Key` 生成新版本。各版占用真实目录空间，保留原文件，无另外的永久备份，不自动清理。外部删除或修改后旧记录不能保证恢复。

## 4. DSM 临时授权

仅管理员在账号管理中配置的受管共享可用。显式 `acl_roots` 优先，未设时只接受宿主索引核实且已开放的共享。需要根 `list`、`read`，写还需 `upload`。OA 后端 `POST nas/temporary-grants`，带 `X-NFM-Actor`、`X-NFM-Ticket`、`Idempotency-Key`，请求含 `account`、`root_id`、`directory`（已存在的子目录）、`mode`（`read` 或 `write`）与未来的 `expires_ms`（Unix 毫秒，最长 90 天）。保存 `grant_id`，在依赖该权限的登记、文件绑定和读票中传入，不能把独立的应用权限当成员工本人授权。

`GET nas/temporary-grants/{grant}` 查询，`DELETE` 同路径提前撤销。仅 `active` 表示该授权已生效。`pending`、`revoking` 需要复查，`revoked` 或 `expired` 才表示该增量已收回，`needs_verification` 交管理员核对。账号可能仍具有其他独立权限。到期后依赖该授权的操作停止。DSM 离线时原生访问是否已收回须等恢复回读，人工变更冲突需管理员核对。不得通过扩大基础权限消除失败。

## 5. 联调自测顺序

1. 在两个已授权的测试目录分别传一张照片和一段视频，确认手动模式在 OA 放行前没有正式文件，自动模式只归档一次。再用一项无权目标核对逐项失败。
2. 让视频短票过期，查偏移、重签并续传。撤销另一张票，确认旧票和 Office 预览页不能重新取件。长视频跨 10 分钟、浏览器与小程序都要单独验证。
3. 对同一附件提交两版，下载并恢复第一版，核对新旧版本。用 `file_id` 检查一次可追踪的文件改名及一次同名替换。`needs_verification` 时不要自动关联替换文件。
4. 用专用 DSM 账号确认临时读写权的增加和撤回，并核对原有权限。模拟通过的用例仍需真实 NAS 确认。

异常反馈附 `request_id`、批号、明细号与状态，勿附凭据。
