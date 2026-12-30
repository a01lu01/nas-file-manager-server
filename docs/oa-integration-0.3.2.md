# NFM Server 0.3.2 · OA 联调增量指南

适用于 0.3.2 构建 1。请先通过 `GET capabilities` 核对实际版本。0.3.1 环境继续用[上一版指南](oa-integration-0.3.1.md)，开户、单人通知及补发沿用 [0.3.0](oa-integration-0.3.0.md)。本版保留 `/api/v1/`，离线包中的 `openapi.json` 和部署后的 `GET openapi.json` 提供机器可读契约。

## 接入前

以下路径相对于部署入口下的 `/api/v1/`。将样例中的根 ID、账号、日期与版本替换成测试数据。路径段和查询值各自按 UTF-8 编码。请求由 OA 后端发出，应用密钥只保存在后端。请求头使用 `Authorization: Bearer <应用密钥>`，JSON 请求使用 `Content-Type: application/json`。

1. `GET session` 确认当前应用，`GET roots` 找到可访问的根 ID 和功能。路径均相对授权根，不能传 NAS 绝对路径。
2. 管理员在「API 中心 → 应用与密钥」按需授权。旧密钥不会自动获得新增账号操作或培训权限。当前目录筛选沿用文件权限。递归搜索和归档限应用密钥访问的本地委托根，先看根能力 `files.search` 和 `files.archive`。培训能力为 `training.read`、`training.progress`。密钥授权不能代替服务账号在目标目录的实际权限。
3. 配有账号管理的 DSM 实例上，使用账号操作 `read` 调用 `GET nas/accounts/capabilities`，再结合 `operations` 和管理员设置决定展示哪些操作。账号操作和文件根权限分别授权。请勿假设其他机型支持 DSM 接口。

| 场景 | 需要的权限 |
| --- | --- |
| 查询到期日、修改到期日 | 账号 `expiration_read`，写入还须 `expiration_write` |
| 最近登录、变更记录、管理权限组 | 分别为账号 `login_read`、`history_read`、`group_manage`。员工调组仍用 `groups` |
| 批量通知 | 账号 `read`、`mail_send`、`batch_notify`，查询投递记录另需 `mail_read` |
| 文件收集 | 查列表和搜索需根 `list`，打包再加 `read`，建目录和上传需 `upload`，改名需 `move`、`jobs` 且根支持 `jobs.move` |
| 培训 | 已开启视频分享且可读的根上授权 `list`、`read`、`training_read`。查询及保存员工记录再加 `training_progress`。发放播放凭据无需给 OA 创建分享的权限 |

## 账号与权限

### 到期日和最近登录

`GET nas/accounts/staff01/expiration` 返回 `account_id`、`revision`、`status`、`date` 和 `time_basis`。采用 DSM 本地日期，`unlimited` 代表长期有效，`scheduled` 代表已设未来日期。仅这两种状态允许修改。`disabled`、`due_or_elapsed`、`unavailable` 都要先核实账号状态。未确认 NAS 时区时，Server 按 UTC+14 判断日期是否仍能确定在未来，边界当天不自动解禁。

向同一路径 POST 以下请求。`date` 为未来日期，最晚 2038-01-19，取消时显式传空字符串。写入后核对读回值。重复写或冲突收到 412 时先重新读取。

```json
{"account_id":"<本次查询的账号ID>","revision":"<本次查询的版本>","date":"2030-12-31"}
```

`GET nas/accounts/staff01/last-login` 分开报告 DSM 与 NFM。`available` 时显示 `last_login_local`，按 DSM 本地时间显示，不补 UTC 后缀。Server 只核对与该账号相关的最近 100 条连接日志中符合已知英文格式的成功事件。`no_verified_event` 表示当前窗口没有可证实的登录，`unavailable` 表示无法读取。两者均不可显示「从未登录」。可选 `nfm_login_ms` 和 `nfm_channel` 只描述 NFM 登录，不用 API 请求时间代替。

### 权限组和工单

- 创建用 `POST nas/groups`，例如 `{"name":"training2027","description":"培训资料管理员"}`。静态名单须预先允许该组名，动态模式仍排除系统组、管理员组和受保护组。
- `GET nas/groups/training2027` 获取 `gid` 和 `revision`。向同一路径 POST `{"revision":"<当前版本>","description":"培训资料审核员"}`。本版只改说明，保留名称与成员，避免使按名称配置的访问规则失效。员工调组走原有调岗预览与确认流程。
- 经办权限变更时可附 `X-NFM-Actor: staff01` 和 `X-NFM-Ticket: HR-2027-001`，每个头最多 128 字节。两者是 OA 声明，真实调用应用由密钥识别。
- `GET nas/permission-history?actor=staff01&ticket=HR-2027-001`，另可按 `target`、`from_ms`、`until_ms` 筛选。每页最多 100 条，把正数 `next_before` 作为下次 `before`，0 结束。只记录升级后本应用经 NFM 执行的受支持操作，包括调组、共享或目录权限变更、到期日及组资料变更。部分完成、结果待核实的记录需结合请求 ID 和任务查询。DSM 直接操作及历史变更不补录。

## 批量通知

OA 先把部门映射为受管账号 ID，可与权限组合并。`POST nas/notice-batches/preview` 只预览，最多指定 16 个组，名单上限 100 人。示例使用模拟账号，不发送口令。

```json
{
  "account_ids":["<员工账号ID>"],
  "groups":["training2027"],
  "notification":{"send":true,"subject":"培训安排","body":"请登录 OA 查阅培训安排。"}
}
```

1. 核对 `eligible`、`skipped`、`items` 及 `revision`。去重后的名单不含收件邮箱。停用、缺邮箱或不符合条件的账号跳过，超限应拆分后重新预览。
2. 人工确认后，`POST nas/notice-batches` 带回原请求并增加 `"confirm":true,"revision":"<预览版本>","offset":0`。在头部设置该批次固定的 `Idempotency-Key`，长度 8 至 128 字节。保留相同收件条件与正文。每次最多投递 5 人，按返回的 `next_offset` 继续，字段消失即结束。中断时以原键重试同页。名单冻结后仍逐人核对身份和邮箱。
3. 保存每人返回的 `business_key`、`mail`、`mail_stamp`。`GET nas/mail-records` 查询单人时将 `business_key` 作为 `Idempotency-Key`。SMTP 接受不代表到达收件箱。
4. 失败或结果不明先核实。确需单独补发时，`POST nas/accounts/staff01/notice/retry-mail` 用该人的 `business_key` 作幂等键，提交 `account_id`、`confirm:true`、最新 `mail_stamp` 和相同的 `notification`。已成功的收件人不可重复补发。

## 文件收集和归档

| 步骤 | 调用与结果处理 |
| --- | --- |
| 分层建目录 | 依次 `POST directories`，传 `{"root_id":"inbox","path":"2027"}`、`{"root_id":"inbox","path":"2027/01"}`。冲突时用 `GET files/stat?root=inbox&path=2027/01` 确认是目录。保留成功项，仅重试失败项 |
| 上传 | 沿用 `POST uploads` → `PUT uploads/{id}/content?offset=…` → `POST uploads/{id}/complete`。中断先查询 `GET uploads/{id}` 的 `received_bytes` |
| 同目录改名 | 通过 `GET files/stat` 取得源 `version`，`POST file-moves` 传下方 JSON 和唯一 `Idempotency-Key`。按 `GET jobs/{id}` 查询最终状态，响应丢失可用原键和原请求重试。目标重名不覆盖，仅变更大小写不支持 |
| 查当前目录 | `GET files?root=inbox&path=2027/01&q=report&type=file`。`q` 是文件名包含匹配，不区分大小写。`type` 可用 `file` 或 `directory`。先筛选再分页，沿用 `after` |
| 递归搜索 | `GET files/search?root=inbox&path=2027&q=report&type=file&limit=100`。每次最多扫描 1024 项，返回上限 1 至 200。`more=true` 时即使空页也要将 `next_cursor` 带作 `cursor`，维持同一密钥、根、路径和条件。游标单次有效，90 秒过期，失效后重新开始并按路径去重 |
| 下载 ZIP | `GET files/archive?root=inbox&path=2027/01` 只接受子目录。最多扫描 20000 项、打包 4096 项、原始文件总量不超过 2 GiB。按原字节流式打包，超限先拆分。下载后验证 ZIP 目录和 CRC，若代理保留尾部响应头还应核对 `X-NFM-Archive-Status: complete`。单凭 HTTP 200 不能判定归档成功 |

```json
{"root_id":"inbox","source_path":"2027/01/draft.txt","source_version":"<源版本>","target_parent":"2027/01","target_name":"report.txt"}
```

搜索和打包共用一个执行名额。429 时退避再试。搜索是动态视图，取消后停止续查。中途改动、撤权或网络中断后不要交付残包。内部目录、上传临时文件及链接不纳入收集。

## 培训和跨设备续播

课程路径为 `files/training/{video_id}`，每次附 `?root=inbox`。用已发布视频的稳定 `video_id`，不要使用公开分享链接或文件路径。OA 负责从已登录员工身份生成稳定的 `employee_id`。该字段只在 OA 后端赋值，访问员工记录也由 OA 控制。

1. GET 课程路径，保存 `version`。`timing`、`resolution` 为 `available` 时可用 `duration_ms`、`width` 和 `height`。`cover=embedded` 时 GET 课程路径下的 `/cover?root=inbox&version=<版本>`。缺失时展示占位。Server 只读取已有信息与有限的容器元数据，不在查询时转码。
2. POST `/play?root=inbox`（相对课程路径），传 `{"version":"<版本>","ttl_seconds":300}`。有效期 1 至 600 秒，可附精确 HTTPS `origin`。201 返回 `endpoint`、`token`、`expires_ms` 和 `id`。在 API 基址下访问返回的 `endpoint`，使用 `Authorization: Bearer <短期token>`，支持 GET、HEAD 和 Range。不要将应用密钥或播放令牌拼入 URL。提前撤销用应用密钥调用 `DELETE transfer-tickets/{id}`。
3. POST `/records?root=inbox`，传 `{"employee_id":"emp-42","version":"<版本>"}`，读取 `revision`、`position_ms`、`duration_ms`、`watched_ms`、`completion_percent` 和 `updated_ms`。首次修订为 0。
4. POST `/progress?root=inbox`，例如一段 60 秒的课程实际连续播放了前 15 秒。请以查询到的修订号为准。

```json
{"employee_id":"emp-42","version":"<版本>","revision":0,"position_ms":15000,"duration_ms":60000,"intervals":[{"from_ms":0,"to_ms":15000}]}
```

只报实际播放区间，拖动不算观看。每次最多 128 段，时长上限 48 小时。无法读取时长时由 OA 首次保存确定。重叠区间去重，本例完播率为 25。回看可单独重设位置，不清除历史覆盖率。记录按应用、员工、视频与发布版本隔离。遇到 412 先重新读取课程和进度，换版需重新取片，同版多端冲突先核对最新位置再提交。旧版本的播放凭据和进度不能套用到新版。

## 故障交接

记录方法、接口、时间、`request_id`、`error.code` 和任务或会话 ID。403 先核对应用权限、根目录授权、服务账号实际权限与 NAS 管理范围。409 先查询现状。412 重新读取版本或预览。结果未知的写操作先查记录，不换新幂等键重复提交。日志、工单与截图中移除授权头、收件地址和员工敏感信息。
