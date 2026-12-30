# NFM Server · OA 联调指南

本文沿用 API v1。部署 0.3.0 后，请同时阅读[OA 账号通知、批量操作与安全补发](0.3.0-server-handoff.md#oa-账号通知)。旧版开户按实例配置发送欢迎信，先查能力，避免用正式员工做试发。

| OA 流程 | 首次联调 | 成功判据 |
| --- | --- | --- |
| 入职、调动、离职 | 先查账号能力、可用 DSM 权限组和测试账号 | 回读确认账号、组成员关系或启停状态 |
| 文档收集 | 先列出授权挂载，再选定测试目录并上传样件 | 上传返回 `completed`，按 `final_path` 回查文件大小 |

## 01　准备地址和应用密钥

1. 在 NFM Server 的「API 中心」复制 API 基础地址。保留反向代理路径和末尾的 `/api/v1`，例如 `https://nfm.example.invalid/nfm-dev/api/v1`。下文的接口路径均拼接在该地址后。
2. 在「API 中心 → 应用与密钥」分别登记文档收集应用和 NAS 账号管理应用。已发放的文档收集密钥可用于原文件流程。账号应用只勾选需要的「NAS 账号管理权限」，文件目录授权留空并关闭仅显示目录名称的选项。
3. OA 后端按流程选择密钥，发送 `Authorization: Bearer <应用密钥>`。JSON 请求用 UTF-8 和 `Content-Type: application/json`。由 OA 校验员工能查看的文件、可办理的人员及操作范围。密钥和初始密码由后端按敏感信息管理，日志仅记录请求 ID、业务单据和结果码。

| 配置变量 | 用途 | 授权 |
| --- | --- | --- |
| `NFM_API_BASE` | 两条流程共用的 HTTPS API 基础地址 | 以管理员交付的地址和路径为准 |
| `NFM_API_KEY` | 文档收集应用密钥，配套 Python 脚本读取此变量，也可交互输入 | 常用 `list`、`read`、`upload`。用 `mount_policy` 设置全局权限，目录例外整组覆盖 |
| `NFM_ACCOUNT_API_KEY` | 账号管理应用密钥，由 OA 后端保管 | 入离职流程用 `read`、`create`、`groups`、`state`。按需增加 `profile` 或密码重置权限 |

首次联调用对应的密钥请求 `GET /capabilities`，核对 `api_version: 1` 以及实际部署的 `version` 和 `build`。具体账号操作的开通情况以 `GET /nas/accounts/capabilities` 为准。

## 02　读取账号能力、权限组和人员列表

| 方法与路径 | 响应和用法 |
| --- | --- |
| `GET /nas/accounts/capabilities` | `operations` 是当前密钥的账号权限，`user_prefix` 是配置的用户名限制，`groups_source` 表示 DSM 实时组或静态组。`shares`、`acl_roots` 表示可委托的共享权限与目录 ACL 范围。 |
| `GET /nas/groups` | `groups` 是当前可管理组名数组。`groups_source: "dsm"` 表示实时读取 DSM 本地业务组。OA 按原样保存组名，编辑或提交前可刷新。 |
| `GET /nas/accounts?q=…&offset=…` | `q` 可选，按账号名做不区分大小写的包含匹配。首次省略 `offset`，之后用 `next_offset` 请求下一页，字段缺失即结束。 |
| `GET /nas/accounts/{name}` | 按账号名回读 `id`、`name`、`groups`。修改接口把本次回读的 `id` 填入请求的 `account_id`。 |

账号查询需要 `read`。列表每页最多 50 个可管理账号。`next_offset` 是服务端游标，页未满时仍按游标决定是否继续。换搜索词时从首页开始。列表的 `state` 可能为 `enabled`（启用）、`disabled`（停用）或 `scheduled`（定时到期）。单项详情以身份和组为主，展示启停状态时使用列表或启停接口的响应。

当前公司部署从 DSM 实时获取可管理的业务组，通过成员关系分配 NAS 权限。开户和调动均使用 `/nas/groups` 返回的组名。账号详情可能带有 `users` 等系统组，组编辑器仅使用当前可管理组列表。`shares`、`acl_roots` 为空时，OA 流程使用分组授权。专门配置了共享或目录 ACL 的其他部署，可在 API 中心查阅 `/nas/shares/{share}/permissions` 和 `/nas/files/acl`，相应接口需要 `permissions` 及配置的目标范围。

在已从后端配置注入 `NFM_API_BASE` 和 `NFM_ACCOUNT_API_KEY` 的 Bash 或 zsh 中，可运行以下只读请求。`curl` 从标准输入接收授权头。

```sh
account_api() {
  : "${NFM_API_BASE:?请先配置 API 基础地址}" "${NFM_ACCOUNT_API_KEY:?请先注入账号应用密钥}"
  printf 'Authorization: Bearer %s\n' "$NFM_ACCOUNT_API_KEY" |
    curl -sS -i --proto '=https' -H @- "$@"
}

base="${NFM_API_BASE%/}"
account_api "$base/capabilities"
account_api "$base/nas/accounts/capabilities"
account_api "$base/nas/groups"
account_api --get "$base/nas/accounts" --data-urlencode 'q=oa-demo-user01'
```

## 03　入职开户并分组

1. 确认密钥有 `create`，传 `groups` 时再确认有 `groups`。用户名需以字母或数字开头，最多 64 个字符，可包含字母、数字、点、下划线和连字符。有 `user_prefix` 时须匹配前缀。系统账号、服务配置保护的账号及管理员受服务端限制。
2. OA 按入职单生成稳定的 `Idempotency-Key`，先保存再请求。键长 8 至 128 字节。用支持 JSON 的 HTTP 客户端从后端注入符合 DSM 策略的初始密码。下方密码、邮箱和组名只是示例。
3. 请求 `POST /nas/accounts`。`username`、`password` 必填。`groups`、`email`、`description` 按业务需要传入。

```http
POST /nfm-dev/api/v1/nas/accounts HTTP/1.1
Host: nfm.example.invalid
Authorization: Bearer <账号应用密钥>
Content-Type: application/json
Idempotency-Key: oa-open-demo-0001

{
  "username": "oa-demo-user01",
  "password": "<由 OA 后端注入初始密码>",
  "email": "employee@example.invalid",
  "description": "OA 联调",
  "groups": ["OA联调组"]
}
```

| 响应 `state` | OA 后续处理 |
| --- | --- |
| `completed` | 读取 `account.id`，再按账号名回读 `groups`，确认业务组齐全后办结。 |
| `partial` | 账号可能已创建。按姓名与 `account.id` 核对 DSM 当前组，只补仍缺少的组。 |
| `needs_verification` | 服务端尚未确认开户结果。查原意图并核对该账号，结果未明时暂停自动开户。 |
| `failed` | 读取 `error_code`，由管理员核对或修正问题。只有确认未创建账号且原意图已失败后，才用新业务键发起新开户。 |

`201` 或 `200` 均需检查响应中的 `state`。若超时或响应丢失，用同一密钥及 `Idempotency-Key` 查询 `GET /nas/account-openings`。同键且相同开户意图重发会返回原记录，改了用户名、邮箱、说明或组后会返回 `idempotency_conflict`。初始密码不参与意图比对。后续改密按第 04 节调用 `/profile`，开户结果只回传账号摘要。

**开户前**，先从 `GET /nas/accounts/capabilities` 核对 `welcome_mail` 和 `welcome_mail_includes_password`。功能是否开启以本次响应为准。不因 `not_sent` 重试开户或补发。

启用欢迎邮件后，开户成功且填写了 `email` 才会触发投递。单人开户读取 `mail`，批量开户读取每条的 `mail_step`。`sent` 表示 SMTP 已接受，收件情况需另行确认。[两种开户方式的收件验收](0.2.8-smtp.md#现场记录)

**对接 0.3.0 时**，查询 `custom_notifications`。支持时由 OA 管理模板，通过 `notification` 逐人传入本次决定。新接口省略该字段时沿用部署策略。指定 `{"notification":{"send":false}}` 可明确跳过发信。[OA 请求与补发](0.3.0-server-handoff.md#oa-账号通知)

## 04　员工调动、资料变更和离职

先用 `GET /nas/accounts/{name}` 回读身份，使用返回的规范账号名和 `id`。各写接口接收 `account_id` 以确认操作对象。收到 `412 precondition_failed` 时先重新核对 OA 员工与 NAS 账号的对应关系，再决定是否提交。

| 方法与路径 | 授权 | 请求体（示例） |
| --- | --- | --- |
| `POST /nas/accounts/{name}/group` | `groups` | `{"account_id":"<当前 id>","group":"OA联调组","member":true}` |
| `POST /nas/accounts/{name}/profile` | `profile` | `{"account_id":"<当前 id>","email":"employee@example.invalid","description":"已调动"}` |
| `POST /nas/accounts/{name}/profile` | `profile` 和 `credentials` | `{"account_id":"<当前 id>","password":"<由 OA 后端注入新密码>"}` |
| `POST /nas/accounts/{name}/state` | `state` | `{"account_id":"<当前 id>","enabled":false}` |

- **调动**　每次请求只改一个组，`member: true` 加入，`member: false` 移出。OA 比较当前组和审批目标，只变更该工单负责的组。每一步以响应和回读确认，失败后核对当前组再补剩余项。
- **资料**　邮箱和说明按需传入。省略的字段保留原值，显式传空字符串可清空。服务端完成资料回读后返回账号摘要。
- **重置密码**　OA 后端通过应用自身的交付渠道把新密码交给员工。接口返回的账号摘要不含密码。收到 `operation_result_uncertain` 时先核实这次变更的结果。
- **离职**　提交 `enabled: false` 并核对 `state: "disabled"`。复职时由 OA 授权后提交 `enabled: true`，核对 `state: "enabled"`。停用保留账号和其组成员关系，移除具体权限组时单独提交相应操作。

## 05　批量开户

每批 1 至 50 人。OA 先预览并让经办人确认，再提交异步批次。预览和提交均使用 `create`，带 `groups` 需要 `groups` 权限。当前使用 DSM 群组授权的部署按下方样例传入 `groups` 即可。

```json
{
  "items": [
    {
      "username": "oa-demo-user02",
      "password": "<由 OA 后端注入初始密码>",
      "groups": ["OA联调组"]
    }
  ]
}
```

| 方法与路径 | 联调动作 |
| --- | --- |
| `POST /nas/account-batches/preview` | 发送 `items`，检查 `valid`、`blocked` 及每条 `issues`。预览只校验。 |
| `POST /nas/account-batches` | 带持久化的 `Idempotency-Key` 和同一批清单。首次 `202`，重放原意图 `200`。保存批次 `id`。 |
| `GET /nas/account-batches` | 查看同一应用最近最多 50 批。 |
| `GET /nas/account-batches/{id}` | 查询当前批次及 `items`。列表与详情可使用 `read` 或 `create`，批次按应用隔离。 |
| `POST /nas/account-batches/{id}/cancel` | 取消尚未运行的条目，在执行的条目可完成。用详情核对最终状态和已完成结果。 |
| `POST /nas/account-batches/{id}/items/{item}/retry` | 用详情里的条目 `id` 重试 `failed` 或 `stopped` 项，响应 `202` 表示重新入队。此操作保留已确认完成的步骤。 |

- 预览 `valid: true` 才能提交。常见问题是 `already_exists`、`duplicate_in_batch`、`protected_user` 或 `invalid_group`。修正清单后再预览。首次提交超时后，以原键重发相同 POST 找回批次。
- 查询详情直至 `completed`、`partial`、`failed` 或 `stopped`。经办人查看失败和停止条目时同时读取 `state`、`account_step`、`groups_step`、`shares_step`、`mail_step` 及 `error_code`。验收已开户且已分组的条目时再回查该账号。`shares_step: "skipped"` 在未申请共享权限时正常。
- 若重启或停止后出现 `password_unavailable`，核实账号确实尚未创建后，用 `{"password":"<由后端补交初始密码>"}` 重试这一条。初始密码只在运行时内存保留。同键再提交整批不会补充丢失的密码。若开户结果不确定或返回 `conflict`，先核对 DSM 账号，按当前实际状态处理。
- **0.2.8 邮件补发**　上例未填写 `email`，不会发送欢迎邮件。若已填写邮箱且开户条目为 `completed`，仅在 `mail_step` 为 `failed` 或 `needs_verification` 时核对收件情况，再按需调用原条目的 `retry-mail`。补发无需重试开户。[单人和批量补发参数](0.2.8-smtp.md#投递状态与补发)

## 06　账号联调验收与错误处理

| 演练 | 通过条件 |
| --- | --- |
| 密钥隔离 | 账号密钥可读账号能力和权限组，文件操作拒绝。文件密钥调用账号接口返回 `403`。 |
| 入职开户 | 在指定的测试账号上开户并分组。使用原键复查或重发只取得同一个结果。 |
| 调动与离职 | 加入和移出测试组均能回读确认。停用返回 `disabled`，恢复启用返回 `enabled`。 |
| 批量开户 | 预览能拦截重复账号和无效组。有效批次显示各条结果，已完成条目保留原结果。 |
| 保护边界 | 正常人员可办理。受保护账号的变更请求被服务端拒绝。 |

| 错误或状态 | 处理方式 |
| --- | --- |
| `400 invalid_request` | 核对 JSON 字段、账号命名、当前可管理组、幂等键。批量配置错误先看预览。 |
| `401 unauthorized` | 检查密钥是否完整、停用或已轮换，以及所用实例和 Bearer 请求头。 |
| `403 permission_denied` | 核对 `operations`、密钥用途和账号保护范围。密码重置需同时有 `profile` 与 `credentials`。 |
| `409 conflict` / `idempotency_conflict` | 查当前账号或原意图。保留原开户键和处理记录，避免重复开户。 |
| `409 operation_result_uncertain` / `412 precondition_failed` | 回读账号、组和状态，重新核对目标身份。 |
| `422 capability_unavailable` / `nas_management_rejected` | 联系 NFM 管理员检查 DSM 账号管理后端、账号范围或 DSM 密码策略。开户也可能把拒绝记录在 `200` 的 `state: "failed"` 中。 |
| `503 nas_management_unavailable` / `504 timeout` | 提供请求 ID 和发生时间，确认 DSM 后端可用。写请求结果不明时先查询原意图或当前目标状态。 |

排查时提供 `X-Request-ID` 或响应中的 `request_id`、时间、接口、状态码和业务单号。密码、密钥、授权头及完整人员请求体均留在 OA 后端。

## 07　用文件密钥先跑通一个附件

| 接入项 | 当前值 |
| --- | --- |
| API 基础地址 | 取自 `NFM_API_BASE` |
| 每个请求都带的请求头 | `Authorization: Bearer <完整应用密钥>` |
| 只读起点 | `GET /roots` → `GET /files?root=api-mount-example01&path=.` |
| 写入成功判据 | `state=completed`，取得 `final_path`，再查询详情核对大小 |

密钥由管理员单独交付。请在 OA 后端保管，调用时使用完整密钥，保留 `Bearer` 后的一个空格。应用密钥代表整个 OA 应用。由 OA 校验员工能选哪些目录、看哪些附件。不要在前端、URL、请求日志或工单中放入密钥。

### 第一步　只读确认目录

使用配套的 `nfm_collect.py`。Python 3.10 及以上版本即可，无需安装第三方库。将终端切到脚本所在目录，设置 `NFM_API_BASE` 或在子命令前加 `--base`。Windows 可将 `python3` 换成 `py -3`。运行时按提示输入密钥本身，输入会隐藏。后端也可通过 `NFM_API_KEY` 注入，脚本不会保存密钥。

```sh
python3 nfm_collect.py --base "https://nfm.example.invalid/nfm-dev/api/v1" roots
python3 nfm_collect.py --root api-mount-example01 ls "."
```

第一条的占位地址换为实际 API 基础地址。后续命令假定已设置 `NFM_API_BASE`，也可继续逐条加 `--base`。第二条使用返回的实际根 ID。第一条查看 `scope.roots` 中的 `id`、`label`、`permissions` 和 `read_only`。这里的 `scope` 是脚本合并两次查询后增加的外层，直接调用 `GET /roots` 时读取顶层 `roots`。第二条会逐页列出根下内容。目录为空时，`items: []` 也是正常结果。

### 第二步　主动验证写入

仅在获准用于测试的业务挂载下执行。将末尾的业务幂等键换成本次联调的唯一编号。网络中断时用原值续传。已明确登记失败的附件，先按第 11 节处理。

```sh
python3 nfm_collect.py --root api-mount-example01 demo oa-demo-20261216-001
python3 nfm_collect.py --root api-mount-example01 ls "OA联调/资料收集"
```

`demo` 会逐级创建 `OA联调/资料收集`，把 12 字节的测试文本分两次发送，提交后查详情。控制台最后一段 JSON 应出现 `completed` 和实际文件路径。原命令重复执行会查回同一上传记录。改用新编号再次上传同名文件时，服务端会保留旧文件并给新文件编号。脚本不会删除文件。

### 第三步　换成自己的测试附件

```sh
python3 nfm_collect.py --root api-mount-example01 mkdir "OA联调/资料收集/2026-12"
python3 nfm_collect.py --root api-mount-example01 upload "./申请表.pdf" "OA联调/资料收集/2026-12/申请表.pdf" oa-form-20261216-001-v1
```

第一个路径是本机已有的文件，第二个是远端目标，必须含文件名。`upload` 要求父目录已存在。可以用 `python3 nfm_collect.py status 上传ID` 查进度，用 `python3 nfm_collect.py --root api-mount-example01 stat "实际相对路径"` 查成品。换授权根时，使用 `python3 nfm_collect.py --root 实际根ID ls "."`，写入前再确认落点。

## 08　让 OA 选对目录

所有接口路径都接在上面的 API 基础地址之后。实例有 `/nfm-dev` 等反代前缀时一并保留，`/api/v1` 只拼接一次。POST 的 JSON 使用 UTF-8 和 `Content-Type: application/json`。下面的响应只列联调必需字段，样例 ID 和文件内容仅作演示。

### 接口速查

| 目的 | 方法与路径 | 主要参数或结果 |
| --- | --- | --- |
| 查实例限制 | `GET /capabilities` | 单文件和分片上限 |
| 取目录和权限 | `GET /roots` | `roots[].id` 与 `locations` |
| 列当前层 | `GET /files` | 查询 `root`、`path`、`limit`、`after` |
| 查详情 | `GET /files/stat` | 查询 `root`、`path`，返回 `directory`、`size`、`version` |
| 建单层目录 | `POST /directories` | JSON 传 `root_id`、`path` |
| 登记上传 | `POST /uploads` | 幂等键及 JSON 中的 `root_id`、`path`、`size_bytes` |
| 发一片 | `PUT /uploads/{id}/content` | 查询 `offset`，请求体为原始字节 |
| 查进度 | `GET /uploads/{id}` | `state`、`received_bytes` |
| 提交 | `POST /uploads/{id}/complete` | 请求体为空，成功后取 `final_path` |

### 用 cURL 快速查询

可选。以下命令适用于已安全注入 `NFM_API_KEY` 的 Bash 或 zsh 终端。授权头通过标准输入传给 cURL，不要打开命令跟踪或详细请求日志。

```sh
base="${NFM_API_BASE%/}"
printf 'Authorization: Bearer %s\n' "$NFM_API_KEY" |
  curl -sS -H @- "$base/roots"

printf 'Authorization: Bearer %s\n' "$NFM_API_KEY" |
  curl -sS -H @- --get "$base/files" \
    --data-urlencode 'root=api-mount-example01' \
    --data-urlencode 'path=.' \
    --data-urlencode 'limit=100'
```

### 目录清单返回值（节选）

```http
GET /nfm-dev/api/v1/roots HTTP/1.1
Host: nfm.example.invalid
Authorization: Bearer <完整应用密钥>
```

```json
{
  "roots": [{
    "id": "api-mount-example01",
    "label": "资料收集区",
    "backend": "delegated_local",
    "read_only": false,
    "mounted": true,
    "available": true,
    "catalog_only": false,
    "permissions": ["list", "read", "upload"],
    "capabilities": ["files.list", "files.stat", "files.range", "uploads.http"],
    "locations": [{"volume":"办公卷","path":"资料收集区","directory":""}]
  }, {
    "id": "api-mount-example",
    "label": "业务资料",
    "mounted": true,
    "available": true,
    "catalog_only": true,
    "permissions": [],
    "capabilities": [],
    "locations": [{"volume": "办公卷", "path": "业务资料", "directory": ""}]
  }]
}
```

| OA 要做的事 | 应使用的字段 |
| --- | --- |
| 填充目录选择器 | 用 `roots[].label` 显示，`roots[].id` 作选项值。同名时同时显示 ID。不要默认选第一项。 |
| 显示挂载位置 | 有 `locations` 时用 `volume`、`path` 展示卷和位置。`directory` 有值时，它是该入口在授权根内的起始相对目录。空值从 `.` 开始。 |
| 只有授权根，没有位置 | 直接将 `label` 作为入口，从 `.` 浏览。可选的 `volumes` 可能为空或缺失，不要因此隐藏 `roots`。 |
| 决定能否写入 | 核对所选根的 `read_only=false`、`permissions` 包含 `upload` 且 `capabilities` 包含 `uploads.http`。真实写入还受目录权限与空间限制。 |
| 保存目录选择 | 保存 `root_id` 和根内相对路径。GET 查询参数叫 `root`，新建和登记上传的 JSON 字段叫 `root_id`。 |

### 如何切换真实共享

1. 读取 `roots` 数组，保留 `catalog_only: true` 的项目，显示卷名、路径和「未授权」。只用 `volumes` 或预先按 `files.list` 过滤都会漏掉这些项目。上例的 `api-mount-example` 为占位值，接入时使用实际返回的 `id`。
2. 管理员在「API 中心 → 应用与密钥 → 编辑授权」为密钥设置全局权限，覆盖现有和未来新增挂载。文档收集通常需要列目录、读取、上传。高级配置的目录例外整组替换全局权限，空例外禁止操作，恢复继承后重新跟随全局。开启「也显示未授权操作的目录名称和路径」可列出未授权的挂载。保存后重新请求 `/roots`，无需换密钥。
3. OA 按每个根的 `capabilities` 显示操作。`files.list` 可进入，`files.stat` 可查详情，`files.range` 可下载，`uploads.http` 可新建目录和上传。仅上传时可提交已知路径。`available: false` 表示绑定尚未就绪。旧根可以没有 `mounted`、`available` 和 `catalog_only` 字段。
4. 例如位置显示「办公卷 / 业务资料」，进入该位置时传 `root=<返回的 id>`、`path=.`，进入下级传 `path=资料收集`。登记附件时 `root_id` 仍为同一个 ID，`path` 填 `资料收集/表格.xlsx`。路径里不加卷名、挂载名或宿主绝对路径。命令行示例为 `python3 nfm_collect.py --root <实际ID> ls .`，请替换整个占位符。
5. 如果已选根消失或权限被撤回，请停用对应操作并刷新清单。不要改写到其他根。

### 路径如何拼接

假设界面显示「资料收集区 → OA联调 → 资料收集」。查询用 `root=api-mount-example01`、`path=OA联调/资料收集`。根下的第一个子项直接用它的名字。若入口的 `directory` 是 `收件箱`，则从该目录进入子项 `12月` 时传 `收件箱/12月`，只加一次前缀。

- 用 `/` 分隔层级。根目录查询用 `.`，新增目标写 `OA联调`，避免 `./OA联调`、`/OA联调`、连续斜杠、尾斜杠、`..` 和反斜杠。路径上限为 4,096 个 UTF-8 字节。
- `/volume1/...`、卷名、展示名称、根 ID 都不要重复拼入 `path`。不要操作 `.nfm-internal` 和 `.nfm-upload-` 等内部保留名称。
- 查询参数交给 HTTP 库编码一次。文件名中的 `+`、`#`、`%`、`&` 应分别编码为 `%2B`、`%23`、`%25`、`%26`。JSON 请求体直接传原始字符串。

本流程使用 `list`、`read`、`upload`。**新建文件夹使用上传权限**。其余已授权的 `delete`、`copy`、`jobs` 用于删除、复制和任务操作，文档收集无需调用这些接口，也无需调用分享接口。

## 09　列文件与新建文件夹

### 浏览当前层

```http
GET /nfm-dev/api/v1/files?root=api-mount-example01&path=.&limit=100 HTTP/1.1
Host: nfm.example.invalid
Authorization: Bearer <完整应用密钥>
```

```json
{
  "items": [
    {"name": "OA联调", "directory": true, "size": 0, "modified_ms": 1797388800000, "version": "v1"},
    {"name": "模板.pdf", "directory": false, "size": 10240, "modified_ms": 1797388800000, "version": "v2"}
  ],
  "ordering": "filename_codepoint",
  "more": false,
  "next_after": ""
}
```

- `directory=true` 是文件夹。`name` 是当前项名称。只查一层，进入文件夹时由 OA 将当前路径与 `name` 拼接，再请求 `GET /files`。
- `limit` 默认 100，允许 1 至 200。`more=true` 时将 `next_after` 原值作为下一页的 `after`，保持 `root`、`path` 不变。它是文件名游标，最后一页返回 `more=false`。切目录时清空游标。
- `size` 是字节数，目录大小不能当作子文件总量。`modified_ms` 是 Unix 毫秒时间。`version` 是不透明版本标识，按字符串原样保存。

### 建立层级

先查 `GET /files/stat`，参数为 `root` 和待建的 `path`。已有目录则复用。仅在返回 `404 not_found` 时创建。以下两段 JSON 各发一次 `POST /directories`，先父后子。

```json
{"root_id":"api-mount-example01","path":"OA联调"}
```

```json
{"root_id":"api-mount-example01","path":"OA联调/资料收集"}
```

成功返回 `201` 和目录详情。并发创建遇到 `409 conflict` 或请求结果不明时，再查同一路径的 `/files/stat`。只有 `directory=true` 才能继续。同名普通文件须中止并调整目标。

## 10　上传并确认入库

### 1　登记本次上传

先调用 `GET /capabilities` 读取 `max_upload_bytes` 和 `max_chunk_bytes`。单文件上限以该实例的返回值为准。0.2.6 的单次 PUT 上限为 8 MiB（8,388,608 字节），配套脚本普通上传每片最多 4 MiB。

```http
POST /nfm-dev/api/v1/uploads HTTP/1.1
Host: nfm.example.invalid
Authorization: Bearer <完整应用密钥>
Content-Type: application/json
Idempotency-Key: oa-demo-20261216-001

{"root_id":"api-mount-example01","path":"OA联调/资料收集/联调 +#%&.txt","size_bytes":12}
```

首次登记返回 `201`，原意图重试返回 `200`。记下响应的 `id`。`size_bytes` 填完整文件的字节数，漏传、`null` 或负数返回 `400`。空文件显式填 `0`，登记后跳过 PUT，直接提交。

```json
{"id":"示例上传ID","state":"registered","expected_size":12,"received_bytes":0}
```

**幂等键要先存后发。** 为每一个 OA 附件版本生成唯一键，例如收集单号与附件 ID、版本号的组合，或持久化的 UUID。服务要求 8 至 128 字节。超时重试用同一键、同一文件、同一目标。服务端未对源文件内容做全文比对，即使大小相同，换了内容也必须换键。登记响应丢失时可用原键重发相同登记请求以找回 ID。

### 2　按字节偏移发送

`PUT /uploads/{id}/content?offset=0` 的请求体是原始二进制。每片发送 `Content-Type: application/octet-stream` 和准确的 `Content-Length`。禁用未知长度分块发送，不包装为 multipart、JSON 或 Base64。`{id}` 替换为登记响应的 `id`。

演示文本为 `NFM OA demo\n`，末尾是一个 LF 字节。为了演示偏移，脚本分为两片发送。

| 请求 | 实际请求体 | Content-Length | 正常响应 |
| --- | --- | --- | --- |
| `PUT /uploads/{id}/content?offset=0` | `NFM OA` | `6` | `200` · `receiving` · `received_bytes=6` |
| `PUT /uploads/{id}/content?offset=6` | 一个空格、`demo` 和 LF | `6` | `200` · `ready` · `received_bytes=12` |

同一上传 ID 串行写入。下一片从上一次响应的 `received_bytes` 开始。超时或收到 `409 offset_mismatch` 时先 `GET /uploads/{id}`，再从返回的偏移定位原文件。偏移可以落在某个原分片的中间。

### 3　提交并查成品

`ready` 表示字节已收齐。发送 `POST /uploads/{id}/complete`，带授权头，请求体留空。返回 `200` 后检查状态和实际路径。

```json
{
  "state": "completed",
  "root_id": "api-mount-example01",
  "received_bytes": 12,
  "final_path": "OA联调/资料收集/联调 +#%& (1).txt"
}
```

同名时原文件会保留，返回路径可能带 ` (1)` 等编号。用 `GET /files/stat` 的 `root=api-mount-example01` 和 `path=<final_path>` 查询成品。确认 `directory=false` 且 `size` 与源文件一致后，将 `root_id`、`final_path`、`id`、`size`、`version` 与 OA 附件绑定。不要将 `temporary_path` 或用户最初填写的名字当成最终路径。

若需取回文件，调用 `GET /files/content` 并传 `root`、`path`。可追加 `version` 锁定版本。响应是文件字节，版本变动返回 `412`。OA 应先校验员工访问权，再由后端读取内容。

## 11　失败后从哪里继续

**有 `upload` 仍收到 `403`**

1. 查看 `GET /roots` 和实际请求的 `root_id`。应用授权、Docker 绑定和服务账号在目标目录的文件权限都要满足。把错误码、请求 ID、上传 ID 和时间交给管理员。管理员可在「API 中心 → 调用日志」区分登记、分片打开临时文件、写入和提交阶段，核对应用授权、挂载读写模式与容器服务账号在目标父目录及临时文件上的实际权限。
2. 有上传 ID 时先查 `GET /uploads/{id}`。登记响应丢失时，按原幂等键和原请求体查询原意图。HTTP `200` 也可能返回旧的 `failed` 记录，务必读 `state`。
3. 如果状态确认是 `failed`，且 `received_bytes=0`、无成品，管理员修复后保留原应用密钥，用**新的 `Idempotency-Key`** 重新登记。保存新上传 ID，按新记录继续。未确认结果、正在上传或正在提交时沿用原意图，避免重复上传。

| 状态或错误 | OA 后端的处理 |
| --- | --- |
| `registered` / `receiving` | 读取 `received_bytes`，从相同源文件的该字节偏移续传。 |
| `ready` | 发送 `POST /uploads/{id}/complete`。若提交超时，先查上传状态。 |
| `completed` | 复用 `final_path`，核对成品后补写 OA 记录。避免重复创建附件。 |
| `preparing` / `committing` / `cancelling` | 先按同一上传 ID 复查。持续未结束时记录请求 ID，转人工核验。 |
| `needs_verification` / `upload_result_uncertain` | 停止自动重传，核对上传记录和实际目标。不要据同名文件存在认定成功。 |
| `failed` / `cancelled` | 保留原因。纠正后需要重新上传时创建新意图。 |
| `400 invalid_request` / `invalid_path` | 检查字段名、相对路径、文件大小、分片长度、偏移和 JSON。勿额外传未定义字段。 |
| `401 unauthorized` | 核对完整应用密钥、Bearer 前缀、是否被停用或轮换。 |
| `403 permission_denied` | 重查 `GET /roots`。确认根 ID、`permissions`、`read_only`。按当前上传 ID 查状态，再依据本节步骤决定续传或重新登记。 |
| `404 not_found` | 核对部署前缀、父目录、文件路径或上传 ID。只为确认缺失的业务目录执行新建。 |
| `409 conflict` / `idempotency_conflict` | 前者先查是否为已有目录。后者核对原业务键是否改用了不同参数。 |
| `409 offset_mismatch` / `upload_incomplete` | 停止发送，查询现有上传 ID 的状态和偏移，再决定续传或提交。 |
| `413` / `429` / `5xx` | 分别检查大小限制、降低并发并退避、核查服务。任何结果不明的写入先查状态。 |

错误通常包含 `error.code`、可选的 `error.field` 和 `error.reason`，以及 `request_id`。排查时提供发生时间、请求方法、接口路径、HTTP 状态、错误码和 `X-Request-ID`。不要发送授权头、完整请求日志或附件内容。

## 12　文件联调验收

| 用例 | 通过条件 |
| --- | --- |
| 挂载清单 | 显示仅可见的目录且不发起子目录请求。新增挂载继承全局权限，例外目录按单独设置校验。 |
| 只读浏览 | 找到已授权业务挂载并核对卷内路径。切换层级和翻页没有重复拼根。 |
| 两级文件夹 | 连续执行两次仅保留一套目录。遇同名文件时提示冲突。 |
| 特殊字符与空文件 | 中文、空格、`+#%&` 的文件名可查询。空文件提交后大小为 0。 |
| 断网重试 | 使用超过 8 MiB 的样件，中断后按原 ID 和偏移继续。最终文件与原件一致。 |
| 同名与重复提交 | 相同业务键重试只有一个结果。新业务键上传同名文件，原件保留，OA 保存新 `final_path`。 |

在管理员指定的联调位置用样件核对写入、续传、提交和成品回读。接入方可从「API 中心 → 接口参考」或同一基础地址下的 `GET /openapi.json` 查询完整接口定义。
