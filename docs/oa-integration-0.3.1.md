# OA 联调增量 · NFM Server 0.3.1 构建 1–2

适用 API v1。旧有开户、批量创建、启用停用、修改邮箱与逐人通知沿用 [0.3.0 指南](oa-integration-0.3.0.md)。下文示例使用虚构数据。每次把占位的账号 ID、应用标识、目录 ID 和版本换成查询结果。不要把真实凭据贴入工单。

## 1. 先核对授权

API 基址为部署地址加 `/api/v1/`，保留反向代理路径前缀。OA 后端请求使用 `Authorization: Bearer <应用密钥>`，JSON 体使用 `Content-Type: application/json`。账号应用有 `read` 时先调 `GET nas/accounts/capabilities`，检查 `operations`、`groups`、`custom_notifications`。管理员在「API 中心 → 应用与密钥」选择所需操作，原密钥不会自动增加以下四项。

| 操作 | 新权限 | 还需核对 |
| --- | --- | --- |
| 查邮箱、描述、按邮箱查人 | `profile_read` | 账号 `read` 和受管人员范围 |
| 核对员工实际目录权限 | `access_read` | 目标根 `list`、`read` 及可核验的 NAS 映射 |
| 向已登记邮箱发送独立提醒及补发 | `mail_send` | 发信服务开启，账号可用且有邮箱 |
| 查询本应用邮件记录 | `mail_read` | 原业务操作属于同一应用 |

账号管理使用 DSM 后端。绿联的本地用户登录支持和群晖账号管理分开验收。OA 不能通过账号查询接口访问未授权文件。请求失败保留 HTTP 状态、`error.code` 和 `request_id` 供排查。

## 2. 入职、花名册与调岗

- `POST nas/account-availability` 传 `{"name":"staff001"}`，需 `create`。`available`、`occupied`、`invalid_or_protected` 分别表示当前可用、已占用、名称无效或受保护。仍需在提交开户时重查。
- `POST nas/account-lookup` 传 `{"email":"staff@example.org"}`，无匹配时读取空列表，多人使用同一邮箱须由经办人选定。列表返回 `next_offset` 时用 `?offset=...` 继续查询。保存选中账号的 `id` 作为员工绑定依据。
- 同一路径传 `{"account_ids":["id-a","id-b"]}`，一次最多 50 人，逐项读取 `items[].account` 或 `items[].error_code`。示例为以下节选。

```json
{"items":[{"account_id":"id-a","account":{"id":"id-a","name":"staff001","state":"enabled","groups":["sales"],"profile_status":"available","has_email":true,"email":"staff@example.org","description":"培训负责人"}},{"account_id":"id-b","error_code":"not_found"}]}
```

`profile_status=available` 时才使用邮箱和描述。`has_email=false` 表示没有登记邮箱。`restricted` 表示没有资料权限，`unavailable` 表示本次未读到资料。后两种情况均保留 OA 原值。开户或更新时省略 `notification` 与显式要求不发信不同，若只保存邮箱请传 `"notification":{"send":false}`。

`GET nas/accounts/staff001/access` 列出该应用可查询的共享，带 `?root=ROOT_ID&path=.` 可核查根目录。子目录用根内相对路径并经 URL 编码。`items[].permissions` 的 `read/create/write/rename/delete` 值为 `allow`、`deny` 或 `unknown`。未知时留待核对。`GET roots` 仅表示应用自身授权。实际写入仍以账号、目标子目录和协议限制为准。

调岗使用 `POST nas/accounts/staff001/groups` 和 `groups` 权限。先发送 `{"account_id":"id-a","add":["training"],"remove":["sales"]}`。审批通过后原样带回 `plan.revision`。

```json
{"account_id":"id-a","add":["training"],"remove":["sales"],"revision":"替换为本次预览的版本","apply":true}
```

`state=completed` 才算全部成功。`state=partial` 时保存 `confirmed` 和 `failed`，重新查人、重新预览差异、只处理剩余项。HTTP 412 也需要重查。调用超时先读取结果，避免重新执行已完成的移组。

## 3. 独立发送通知与复核

OA 后端保存审批后的纯文本与本应用唯一业务号，`Idempotency-Key` 为 8–128 字节。`POST nas/accounts/staff001/notice` 的请求体示例如下。

```json
{"account_id":"id-a","notification":{"send":true,"subject":"培训资料核对","body":"请在周五前登录 OA 确认培训资料。"}}
```

Server 核对当前邮箱。独立提醒不接收目标邮箱，也不附初始密码。请求丢失时优先用原业务号查询 `GET nas/mail-records`。可按 `username`、`account_id`、`from_ms`（含）、`until_ms`（不含）、`mail`、`offset` 筛选，每页最多 50 条。返回状态包括 `not_sent`、`sending`、`sent`、`failed`、`needs_verification`。`sent` 仅表示 SMTP 已接受。未确认时请先核实是否已经送达。

确认需要补发时，使用原 `Idempotency-Key` 请求 `POST nas/accounts/staff001/notice/retry-mail`，保留原通知正文，并带上失败记录的 `mail_stamp`。

```json
{"account_id":"id-a","confirm":true,"mail_stamp":1790000000000,"notification":{"send":true,"subject":"培训资料核对","body":"请在周五前登录 OA 确认培训资料。"}}
```

若收件地址变化或记录已更新，停止补发并重新审批。开户、调岗中的原有单组变更及账号状态通知仍使用相应业务的补发接口。批量调组和独立提醒可以分步骤审批。

## 4. 文档收集与课程播放

| 步骤 | OA 后端 | 员工客户端 |
| --- | --- | --- |
| 定位 | `POST files/resolve` 传 `{"path":"/volume1/共享/培训.mp4"}`。用返回的 `root_id`、`path` 和 `version` 确定目标。409 时用 `matches` 重新选根 | 不向浏览器下发应用密钥 |
| 读取 | `POST transfer-tickets`，如 `{"purpose":"play","root_id":"training","path":"培训.mp4","ttl_seconds":300,"origin":"https://oa.example.org"}`。也支持 `preview`、`download`，最长 600 秒 | API 基址拼接返回的 `endpoint`，携带 `Authorization: Bearer <token>` 请求 GET 或 HEAD。视频支持 `Range` 和 206 |
| 上传 | 先按原流程 `POST uploads`，再 `POST transfer-tickets` 传 `{"purpose":"upload","upload_id":"匹配的会话 ID","ttl_seconds":1800,"origin":"https://oa.example.org"}`。最长 3600 秒 | GET 确认 `received_bytes`，PUT `?offset=...` 发送原始字节，POST 完成。断线先查偏移。OA 最后核对原会话状态和目标 |
| 撤销 | `DELETE transfer-tickets/{ticket}`，路径参数取签发结果的 `id` | 票据过期、重启、撤权或文件版本变化后重新向 OA 校验授权 |

签发结果中 `token` 为短期敏感值，禁止放进查询串、日志、埋点或持久化缓存。跨域场景使用精确的 HTTPS 来源。直接设置 `<video src>` 无法附加所需的 Bearer 头，客户端应使用能附加请求头和 Range 的受控读取方式，或由 OA 代理媒体请求。

## 5. 事件订阅

由部署管理员配置 `webhooks`，接收端仅接受已验签的通知。按 `event_id` 去重，使用 `occurred_ms` 和业务对象当前状态核对乱序结果。查询 `GET webhook-deliveries?subscription_id=...` 复查本应用投递。详情见[配置与事件名](0.3.1-server-handoff.md#事件订阅)。业务写入完成后若响应超时，优先读取当前状态，避免仅凭未收到事件就重复提交。
