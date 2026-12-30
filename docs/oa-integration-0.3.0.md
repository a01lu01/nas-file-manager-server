# NFM Server · OA 联调指南

> 这是 0.3.0 的历史联调基线。邮箱与描述查询、调岗、独立邮件、短期凭据及事件通知见 [0.3.1 对接增量](oa-integration-0.3.1.md)。

**0.3.0 构建 1　/　API v1　/　账号、权限与邮件**

给 OA 开发、HR 流程负责人和 NAS 管理员。HR 决定本次是否通知、是否附初始密码。OA 负责审批、模板和预览，NFM Server 负责执行 DSM 账号操作、核对收件邮箱并投递。

> **从旧版升级先改这里。** 保存邮箱和发送邮件是两个决定。仅登记邮箱请明确传 `"notification":{"send":false}`。开户时省略 `notification` 会沿用实例的欢迎信配置，可能发信并附初始密码。账号已建好、邮件失败时，只处理邮件。

| 你要完成的事 | 先看 | 验收依据 |
| --- | --- | --- |
| 开通 OA 账号管理 | 01–02 | 当前应用能查账号能力、可用组和指定测试账号 |
| 员工入职、HR 选择发信 | 03–04 | 已绑定正确的账号 ID，业务组齐全，邮件符合本次选择 |
| 调岗、改邮箱、重置密码、离职 | 05 | 只改变审批范围内的账号与权限，回读符合预期 |
| 批量入职、邮件失败补发 | 06–07 | 按人区分开户、分组、权限和邮件结果 |
| 直接改共享或目录权限 | 08 | 仅在管理员明确开放的范围内执行 |
| 故障排查与联调验收 | 09–10 | 复查原操作，不重复开户、改密或投递 |
| 已接入的文档收集流程 | 附录 A–F | 文件应用密钥继续独立使用 |

## 01　接入地址与应用授权

在「API 中心」复制 HTTPS 基础地址，例如 `https://nfm.example.invalid/nfm-dev/api/v1`。下文路径都拼在它后面，保留反向代理前缀，`/api/v1` 只出现一次。示例中的主机、邮箱、账号、组、ID、时间戳和版本值均为虚构。联调先换成管理员批准的测试对象。

### 先分清三种权限

| 谁在操作 | 到哪里配置或核对 | 能回答的问题 |
| --- | --- | --- |
| OA 后端管理账号 | NFM「API 中心 → 应用与密钥」的 NAS 账号管理权限，查 `GET /nas/accounts/capabilities` | OA 能否开户、加组、停用或重置密码？ |
| 员工本人访问文件 | DSM 的账号、组、共享文件夹权限和子目录 ACL | 员工登录 NAS 后能否在指定目录读写？ |
| OA 后端收集附件 | 文件密钥的挂载授权，查 `GET /roots`，再验证目标目录 | OA 能否代业务流程上传附件？ |

**建议在「API 中心 → 应用与密钥」登记两个应用。** 账号应用使用 `NFM_ACCOUNT_API_KEY`，普通人事流程可以不授予文件目录访问权。原文档收集应用继续用 `NFM_API_KEY`。两者共用 `NFM_API_BASE`。员工登录 OA，流程审批通过后由 OA 后端调用 NFM。密钥、DSM 管理员凭据和 SMTP 授权码均不进入员工浏览器，OA 无需配置 DSM 管理密码或邮箱密码。

### 管理员勾选哪些权限

| `operations` 权限位 | 允许的操作 | 何时申请 |
| --- | --- | --- |
| `read` | 查账号能力、业务组、账号列表和详情 | 联调必备。与文件密钥的读取权限分别配置 |
| `create` | 单人开户、开户结果、批量预检与执行、开户邮件补发 | 入职。首次设定密码随开户完成 |
| `groups` | 开户时分组、加入或移出一个业务组 | 按部门或岗位授权 |
| `profile` | 修改邮箱和描述，也用于密码重置接口 | 人事资料变更 |
| `state` | 停用或恢复账号 | 离职、复职 |
| `credentials` | 配合 `profile` 重置已有账号密码 | 只给获准执行改密的流程 |
| `permissions` | 直接管理允许的共享权限、目录 ACL 和批量开户的共享授权 | 仅在第 08 节场景申请 |

常规入转离建议从 `read + create + groups + profile + state` 开始。分组授权已够用时，保留 `credentials` 和 `permissions` 关闭。邮件沿用本次账号操作的授权，是否可发送和能否附密另看实例能力。

### 请求约定

- 所有请求使用 `Authorization: Bearer <应用密钥>`。有 JSON 请求体时用 UTF-8 和 `Content-Type: application/json`。路径中的单个变量及查询参数分别编码一次。
- 单人开户、正式批量开户、携带 `notification` 的人事变更（包括 `send:false`）均带 `Idempotency-Key`。先把键与审批单、步骤绑定，再发请求。键长 8–128 字节，无控制字符。推荐 UUID 或独立业务编号，如 `hr-onboard-001-create-v1`。
- 重试时保持原应用、原键和原业务参数。不同人、调岗的不同步骤、后续真正的新操作分别用新键。单独补发邮件按第 07 节处理。
- 日志只记业务编号、脱敏对象、接口、结果码和 `X-Request-ID`。关闭请求体、授权头和邮件内容的日志采集。联调期间只使用指定测试邮箱。

## 02　先用只读请求查清范围

下列 Bash / zsh 示例假设后端已安全注入基础地址和账号密钥。授权头由标准输入传入 cURL。请关闭命令跟踪，不要将密钥写进脚本或共享终端记录。

```sh
nfm_oa_get() {
  : "${NFM_API_BASE:?请配置 API 基础地址}" "${NFM_ACCOUNT_API_KEY:?请注入账号应用密钥}"
  printf 'Authorization: Bearer %s\n' "$NFM_ACCOUNT_API_KEY" |
    curl -q -sS -i --proto '=https' -H @- --get "${NFM_API_BASE%/}$1" "${@:2}"
}
nfm_oa_get /nas/accounts/capabilities
nfm_oa_get /nas/groups
nfm_oa_get /nas/accounts --data-urlencode 'q=oa-demo' \
  --data-urlencode 'offset=0' --data-urlencode 'include_total=1'
```

### 能力响应示例

`GET /nas/accounts/capabilities` 返回当前应用的有效授权。请根据实际结果显示按钮，示例仅演示一种配置。

```json
{
  "backend": "synology_dsm",
  "operations": ["read", "create", "groups", "profile", "state"],
  "user_prefix": "oa-",
  "groups_source": "dsm",
  "groups": ["OA联调组", "OA项目组"],
  "shares": [],
  "acl_roots": null,
  "welcome_mail": true,
  "custom_notifications": true,
  "welcome_mail_includes_password": false
}
```

此例允许开户、分组和人事通知，隐藏重置密码、直接改共享权限、附初始密码三个入口。`welcome_mail` 指示欢迎邮件配置，`custom_notifications` 指示逐次通知能力，`welcome_mail_includes_password` 指示是否允许首次开户附密。能力缺失或为假时禁用对应选项，勿借省略通知字段退回旧策略。能力查询成功仍需用测试邮箱核实投递。

### 账号、群组与分页

| 接口 | OA 处理方式 |
| --- | --- |
| `GET /nas/groups` | 读取 `groups`。`groups_source=dsm` 为实时 DSM 业务组，`static` 为配置的名单。用原始组名提交，提交前刷新 |
| `GET /nas/accounts?q=oa&group=OA联调组&state=enabled&offset=0&include_total=1` | `q` 按账号名忽略大小写做包含匹配，最多 128 字节。`group` 只传一个允许的精确组名。`state` 可传 `enabled` 或 `disabled`，不筛选时省略。可组合使用 |
| `GET /nas/accounts/{name}` | 回读 `id`、`name`、`groups`。修改前核对 OA 已绑定的身份，原样传回 `account_id`。不要从详情推断当前邮箱、密码或启停状态 |

列表每页最多 50 个账号。只要响应有 `next_offset`，就用该值和原筛选条件继续，页未满也一样。改变筛选条件从首页重查。`managed_total` 仅在首页请求且完成清点时可能返回，表示全部可管理账号数，筛选命中数需另计。列表的 `state` 还可能出现 `scheduled`（定时到期）。

组选择器只展示当前允许的业务组。详情可能含默认的 `users`，不要把它加入待撤销列表。排除系统账号、管理账号、受保护账号和管理员组。OA 的部门名与 DSM 组名应显式映射，避免同名猜测。

## 03　HR 如何决定发给谁、发什么

### 建议的表单流程

1. HR 核对账号、员工邮箱、批准的权限组。单独设置「发送邮件」和「附初始密码」，建议两项默认关闭。
2. 只有首次开户、勾选发送、邮箱有效且实例允许时，才展示附密选项。HR 选择内置欢迎信或 OA 模板。预览展示最终文字，密码处只显示「由 Server 在首次发送时追加」。
3. OA 保存这次决定。勾选发送后若能力不可用，先提示经办人重新选择。只有经办人同意跳过才改为 `send:false`。
4. 提交后分开显示「账号处理」和「邮件投递」。员工改变邮箱后，先核对新地址再决定是否发送。

| HR 选择 | 开户请求中的 `notification` 值 | 实际行为 |
| --- | --- | --- |
| 只登记邮箱 | `{"send":false}` | 保存合法的 `email`，不发信。不要附主题、正文或附密选项 |
| 内置欢迎信，不附密码 | `{"send":true}` | 使用内置账号名、权限组、登录说明和官网信息 |
| OA 自定义，不附密码 | `{"send":true,"subject":"…","body":"…"}` | 发送 OA 渲染好的纯文本 |
| 首发允许附初始密码 | 在上述两种发信配置之一加入 `"include_initial_password":true` | 仅在实例允许时由 Server 追加。批量时每人单独决定 |
| 旧客户端未传字段 | 整个 `notification` 缺省 | 开户沿用实例策略，有邮箱时可能发信并附密码。改组、资料和启停默认不通知 |

> **不要让序列化程序丢掉 `false`。** 发送前检查实际 JSON。`{"notification":{}}` 缺少必填的 `send`。缺省字段或 `null` 也无法明确表达「不发信」。旧实例不支持本流程时先暂停写入，确认版本和配置。

### 邮箱与模板约束

- 开户收件地址填在账号的 `email`。每人只允许一个纯邮箱地址，最多 254 字节，去掉显示名、空格和收件人列表。发送前由 Server 核对 DSM 账号与邮箱。账号变更通知读取该人的 DSM 邮箱，修改邮箱同时发送时核对**新地址**。
- 改组、资料更新、改密、停用和恢复如需发信，必须同时填写 `subject` 和 `body`。主题 1–120 字符，无控制字符。正文 1–8,000 字符，可用换行和制表符。两者均不能全为空白。
- OA 在提交前完成姓名、部门、登录说明等变量替换。自定义正文会替换内置信件，需要账号名、权限组、官网或登录地址时由 OA 自行写入。Server 不渲染模板表达式，不提供任意收件人、抄送、附件或独立群发接口。
- 禁止在主题、正文、链接或模板变量里拼接初始密码、新密码或密钥。密码重置通知和所有补发均不附密码。需要交付密码时使用公司批准的独立渠道。
- OA 为补发保留受控的模板版本、原始渲染参数及发送选项，确保能重现同一份文字，包括换行。Server 的通知记录只保留内容摘要和投递相关信息，无法替 OA 还原正文。

## 04　单人入职与分组

### 第一步　提交一份开户申请

`POST /nas/accounts` 需要 `create`。分组时另需 `groups`。示例用 OA 自定义欢迎信，不附密码。正式接入务必替换全部占位值，特别是密码，避免把示例文字当作真实初始密码。

```http
POST /nfm-dev/api/v1/nas/accounts HTTP/1.1
Host: nfm.example.invalid
Authorization: Bearer <由后端注入账号应用密钥>
Content-Type: application/json
Idempotency-Key: hr-onboard-001-create-v1
```

```json
{
  "username": "oa-demo-001",
  "password": "<由后端在提交时注入独立初始密码>",
  "email": "user01@example.invalid",
  "description": "入职联调",
  "groups": ["OA联调组"],
  "notification": {
    "send": true,
    "subject": "NAS 账号已开通",
    "body": "你好，你的账号为 oa-demo-001，已加入 OA联调组。\n请按公司登录指引访问授权目录。"
  }
}
```

| 字段 | 约束 |
| --- | --- |
| `username` | 必填，1–64 位。首位为英文字母或数字，其余可加点、下划线、连字符。遵守 `user_prefix` |
| `password` | 必填，仅写，最多 256 个 UTF-8 字节，无控制字符，还需符合 DSM 的密码策略 |
| `email`、`description` | 可选。明确发送时邮箱必填。描述最多 240 个 UTF-8 字节，无控制字符 |
| `groups` | 可选，组名来自第 02 节，不重复。单人开户不传 `shares` |
| `notification` | 按第 03 节显式传递。只保存邮箱时把整个对象替换成 `{"send":false}` |

### 第二步　读懂返回的两个 ID 和两个结果

下面的返回示例代表**开户已完成，邮件投递失败**。OA 应保留员工账号绑定，进入第 07 节的邮件核对流程。

```json
{
  "id": "11111111111111111111111111111111",
  "username": "oa-demo-001",
  "created_ms": 1798070400000,
  "state": "completed",
  "account": {
    "id": "nas-2001-0123456789abcdef",
    "name": "oa-demo-001",
    "groups": ["users", "OA联调组"]
  },
  "mail": "failed",
  "mail_stamp": 1798070401023
}
```

- 外层 `id` 标识这次开户记录。**员工绑定用 `account.id`**，下一次变更把它作为 `account_id`。回读 `GET /nas/accounts/oa-demo-001`，确认 ID 和已批准的组一致。
- `state` 说明开户结果，`mail` 单独说明邮件结果。`201` 可能伴随部分成功，`200` 也可能是旧结果或失败，请始终读取响应体。

| `state` | OA 下一步 |
| --- | --- |
| `completed` | 核实账号和组，独立处理 `mail` |
| `partial` | 账号已创建但分组未全部确认。刷新详情，只补缺少的组。需要通知时可在最后一次真实分组变更中发送 |
| `needs_verification` | 核对原开户记录和 DSM 现状，暂缓任何新开户 |
| `failed` | 查 `error_code`。确认未创建账号，修正原因后方可用新业务键重新申请 |

### 第三步　超时或丢失响应

使用原应用请求 `GET /nas/account-openings`，带上原 `Idempotency-Key: hr-onboard-001-create-v1`，无需传密码或请求体。仍使用 `create` 权限。若未找到结果，先核对应用、键和员工当前身份。原请求需要重放时保持同一键和相同参数。密码不参与开户意图比对，改密码再重发同一开户键不能重置密码。

## 05　调岗、修改邮箱、改密与离职

每条变更先用 `GET /nas/accounts/{name}` 核对 OA 员工与 NAS 账号的绑定。下面以 `oa-demo-001` 为例。每一条 POST 都带独立的 `Idempotency-Key` 和显式 `notification`，即使不发信也保持这两个字段。

### 调岗只修改审批涉及的组

先比较员工当前组与审批目标。假设要从「OA联调组」转到「OA项目组」，且两个组不允许同时拥有，可按审批顺序先移出旧组再加入新组。每一步都用 `POST /nas/accounts/oa-demo-001/group`，一次只改一个组。不相关的项目组和系统组原样保留。

**移出旧组**，步骤键 `hr-transfer-001-remove-v1`。

```json
{
  "account_id": "nas-2001-0123456789abcdef",
  "group": "OA联调组",
  "member": false,
  "notification": {"send": false}
}
```

**加入新组并通知**，步骤键 `hr-transfer-001-add-v1`。先确认上一步已完成。

```json
{
  "account_id": "nas-2001-0123456789abcdef",
  "group": "OA项目组",
  "member": true,
  "notification": {
    "send": true,
    "subject": "NAS 权限已更新",
    "body": "你的账号已加入 OA项目组。请重新登录并核对项目资料目录。"
  }
}
```

两步独立生效。第二步失败时标记待处理，根据当前组只补剩余步骤。对于已达到目标的组或状态，跳过多余请求，避免用新键再次触发通知。全部完成后回读组，并请测试员工登录验证相应目录。

### 修改邮箱或说明

`POST /nas/accounts/oa-demo-001/profile`，步骤键 `hr-email-001-v1`。此例把更改通知发到经 DSM 核对的**新邮箱**。

```json
{
  "account_id": "nas-2001-0123456789abcdef",
  "email": "new01@example.invalid",
  "description": "项目组联调",
  "notification": {
    "send": true,
    "subject": "NAS 联系邮箱已更新",
    "body": "这封邮件用于确认新的联系邮箱。如非本人申请，请联系管理员。"
  }
}
```

只修改发生变化的字段。省略 `email` 或 `description` 会保留原值，明确提交 `""` 会清空。清空邮箱时请传 `send:false`。账号查询不会返回可供 OA 自动回填的邮箱，不能把未返回的邮箱转成空字符串回写。

### 重置已有账号的密码

同一 `POST /nas/accounts/oa-demo-001/profile`，需 `profile + credentials`，另用步骤键 `hr-reset-001-v1`。这里选择不发邮件。若要发重置提醒，传完整主题和正文，仅告知「密码已更新」，另行交付新密码。

```json
{
  "account_id": "nas-2001-0123456789abcdef",
  "password": "<由后端注入新的独立密码>",
  "notification": {"send": false}
}
```

### 离职停用与复职恢复

`POST /nas/accounts/oa-demo-001/state`，步骤键 `hr-disable-001-v1`。离职时核对响应 `state=disabled`。如需通知，先确认该邮箱仍由员工本人使用。

```json
{
  "account_id": "nas-2001-0123456789abcdef",
  "enabled": false,
  "notification": {"send": false}
}
```

停用会保留账号和组关系。复职前复核历史组与新岗位，审批后用新键提交 `enabled:true`，核对 `state=enabled`。如果原状态是 `scheduled`，先确认是否要解除定时到期安排。

### 变更结果示例

变更响应顶层的 `id` 就是账号 ID。带通知对象时另有 `notification_id` 和 `mail`。以下为加入新组的示例，后续可按第 07 节核对投递。

```json
{
  "id": "nas-2001-0123456789abcdef",
  "name": "oa-demo-001",
  "groups": ["users", "OA项目组"],
  "notification_id": "22222222222222222222222222222222",
  "mail": "needs_verification",
  "mail_stamp": 1798070501123
}
```

携带 `notification` 的变更可以用**同一应用、同一路径、同一幂等键和相同请求**取回已记录结果。`GET /nas/account-openings` 只查询开户，无法查询人事变更。省略通知对象的旧式变更不会建立这条通知记录。结果不确定时先核对 DSM，尤其不要自动重复改密。

## 06　批量开户与按人处理

每批 1–50 人，请求体上限 2 MiB。`notification` 放在每个 `items[]` 内。预检也需要提供密码，所以同样禁止记录原始请求。以下第一位员工用内置欢迎信且不附密，第二人仅登记邮箱。

```json
{
  "items": [
    {
      "username": "oa-demo-002",
      "password": "<由后端注入第二人的独立密码>",
      "email": "user02@example.invalid",
      "groups": ["OA联调组"],
      "notification": {"send": true}
    },
    {
      "username": "oa-demo-003",
      "password": "<由后端注入第三人的独立密码>",
      "email": "user03@example.invalid",
      "groups": ["OA项目组"],
      "notification": {"send": false}
    }
  ]
}
```

| 步骤 | 调用与处理 |
| --- | --- |
| 1 · 预检 | `POST /nas/account-batches/preview`。不会开户或发信。检查 `valid`、`ready`、`blocked` 和 `items[].issues`，`index` 从 0 开始。解决 `duplicate_in_batch`、`already_exists`、`invalid_group`、`invalid_notification` 等问题 |
| 2 · 提交 | HR 确认且预检通过后，原顺序和原内容发到 `POST /nas/account-batches`，加整批独有的幂等键。首次 `202`，重放可返回 `200`。保存批次 `id`，接受任务后还需查最终结果 |
| 3 · 查询 | `GET /nas/account-batches/{id}` 看逐人结果。`GET /nas/account-batches` 列本应用近期批次。查询需 `read` 或 `create`。批次 ID 丢失时也可用原键与原参数重放正式提交 |
| 4 · 停止 | `POST /nas/account-batches/{id}/cancel` 请求停止尚未执行的条目。已成功的操作保留，仍需复查执行中的条目 |
| 5 · 续办 | 仅 `failed` 或 `stopped` 条目用 `POST /nas/account-batches/{id}/items/{item}/retry`。已完成且只有邮件失败时走第 07 节 |

预检和正式发起需 `create`，包含分组另需 `groups`。按人记录 `items[].id`（条目 ID）、`account_id`（员工账号 ID）、`account_step`、`groups_step`、`shares_step`、`mail_step`、`error_code`、`updated_ms`。路径里的 `{item}` 用条目 ID，不能用数组序号或员工账号 ID。

- 批次可能经历 `queued`、`running`、`stopping`，结束时有 `completed`、`partial`、`failed`、`stopped`。逐项核实。未请求的组或共享步骤可显示 `skipped`。条目已完成时邮件仍可能是 `sending`。
- 服务中断后可能出现 `notification_unavailable` 或 `password_unavailable`。用原条目的 `retry` 补交同样的通知对象，含原来的 `send:false`，去掉附密字段。只有开户步骤尚未完成且确认账号未创建时，才在请求顶层单独提供 `password`。
- 有直接共享授权需求时，条目还可带 `"shares":[{"share":"联调共享","permission":"ro"}]`。要求 `permissions` 和允许的共享。该步骤可为新用户建立权限项。只做部门分组时省略即可。

## 07　邮件失败时如何单独补发

**先看账号操作是否已完成，再看邮件。** 单人开户与人事变更读 `mail`，批量读每个人的 `mail_step`。在 OA 页面分开显示这两个结果，避免邮件失败把已创建的账号显示为「开户失败」。

| 投递状态 | 建议显示 | 处理 |
| --- | --- | --- |
| `not_sent` | 未发送 | 经办人选择跳过，或未满足发送条件。不能用补发接口追加首封邮件 |
| `sending` | 发送中 | 等待并复查。持续约 2 分钟仍无明确结果时，查询可能显示 `needs_verification` |
| `sent` | 邮件服务器已接收 | 不自动重发。是否进收件箱需由收件人确认，可先查垃圾邮件 |
| `failed` | 投递失败 | 先核对收件地址与失败原因，再判断能否补发 |
| `needs_verification` | 待核对收件 | 原邮件可能已经到达。先找收件人或邮件管理员核对，再由经办人决定 |

### OA 何时显示「补发邮件」

1. 账号操作已经完成。邮件状态为 `failed` 或 `needs_verification`。经办人核实确需补发，并确认账号仍是原员工、原邮箱仍有效。
2. 取得下表要求的**最新正整数**。不要使用本机时间或创建时间。没有有效值就停止，例如账号变更完成但 DSM 邮箱核对失败，可能只有 `mail:failed` 而无 `mail_stamp`。
3. 使用原应用，每次人工确认后提交一次 `confirm:true`。显式发信的请求必须带回原 `notification`，原文、空格和换行一致，去掉 `include_initial_password`。旧开户最初省略通知对象时，补发也省略。不要提供密码。
4. 保存新返回的投递状态。超时先查原结果，遇到 `412` 刷新并核实，不循环补发。补发不改账号、不重置密码、不会发往改后的另一地址。

| 情况 | POST 路径 | 参数来源 |
| --- | --- | --- |
| 单人开户 | `/nas/account-openings/retry-mail` | 需 `create` 和原开户幂等键。用 `GET /nas/account-openings` 的 `mail_stamp` |
| 批量单人 | `/nas/account-batches/{id}/items/{item}/retry-mail` | 需 `create`。取已完成条目最新的 `updated_ms` 填入 `mail_stamp`。无需另造幂等键，返回该条目 |
| 人事变更 | `/nas/accounts/{name}/{operation}/retry-mail` | 用原变更幂等键、账号 `account_id` 和变更结果的 `mail_stamp`。`operation` 取 `group`、`profile` 或 `state`，沿用对应操作授权 |

**单人示例**　沿用第 04 节 `hr-onboard-001-create-v1`，将示例戳替换为最新结果。

```json
{
  "confirm": true,
  "mail_stamp": 1798070401023,
  "notification": {
    "send": true,
    "subject": "NAS 账号已开通",
    "body": "你好，你的账号为 oa-demo-001，已加入 OA联调组。\n请按公司登录指引访问授权目录。"
  }
}
```

**批量示例**　第 06 节第一位员工如需补发内置欢迎信，使用该人的 `updated_ms`。第二人原先选择不发，不提供补发入口。

```json
{
  "confirm": true,
  "mail_stamp": 1798070601456,
  "notification": {"send": true}
}
```

**调岗示例**　`POST /nas/accounts/oa-demo-001/group/retry-mail`，沿用第 05 节的 `hr-transfer-001-add-v1`。

```json
{
  "account_id": "nas-2001-0123456789abcdef",
  "confirm": true,
  "mail_stamp": 1798070501123,
  "notification": {
    "send": true,
    "subject": "NAS 权限已更新",
    "body": "你的账号已加入 OA项目组。请重新登录并核对项目资料目录。"
  }
}
```

## 08　按需委托共享与目录权限

日常入职和调岗优先用第 05 节的组成员关系。只有需要直接改权限，且管理员明确开放下列范围时才接入本节。`shares` 或 `acl_roots` 为空时隐藏对应入口。两类接口都不接受 `notification`。

### 共享文件夹权限

1. 确认 `operations` 含 `permissions`，共享名称列在 `shares`。`GET /nas/shares/{share}/permissions` 返回可操作的 `entries` 和当前 `revision`。
2. 经办人选中现有条目，用 `POST /nas/shares/{share}/permissions` 提交这一项。`type` 为 `user` 或 `group`，`permission` 为 `ro`（只读）、`rw`（读写）、`na`（无访问权）。`na` 不等于移除显式条目。直接修改接口只更新已有主体。
3. 用 GET 返回的原始 `revision` 替换示例值。成功后回读。若收到 `412`，先比较最新授权再重新审批，不覆盖别人的调整。

```json
{
  "revision": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "entry": {"type": "group", "name": "OA联调组", "permission": "ro"}
}
```

### 子目录或文件的访问控制列表（ACL）

- 条件为 `permissions`、管理员指定的可写 `acl_roots`，以及同一应用在该根的文件 `list` 和 `read` 权限。建议用单独授权的应用验证，避免给日常 HR 密钥增加业务文件访问权限。
- `GET /nas/files/acl?root=api-mount-example01&path=OA联调` 返回 `acl`、`is_inherited`、`change_permission`、`version`、`revision`。确认目标和可修改状态后，分别把 `version` 放入 `source_version`、`revision` 放入 `acl.acl_revision`。
- `POST /nas/files/acl` 带独立的 `Idempotency-Key`。以下示例只对一个测试目录设置读取权限。`mode` 还支持 `modify`、`deny`、`remove`。明确拒绝和移除本层规则的效果不同。不要默认递归修改、切断继承或试改在用目录。

```json
{
  "root_id": "api-mount-example01",
  "source_path": "OA联调",
  "source_version": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "acl": {
    "acl_revision": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
    "owner_type": "group",
    "owner_name": "OA联调组",
    "mode": "read",
    "recursive": false
  }
}
```

首次提交返回 `202`，重放可能返回 `200`。使用原应用和任务 `id` 查询 `GET /jobs/{id}`，待任务完成后重新读取 ACL。最后以员工账号实测目标目录，核实继承和其他组对最终访问权的影响。

## 09　OA 持久化与故障排查

| 建议分开保存 | 内容 |
| --- | --- |
| 人员绑定 | OA 员工标识、所属 NAS 实例、规范用户名、NAS 账号 ID、上次核对时间 |
| 审批步骤 | 工单、步骤、应用标识、幂等键、操作结果、开户记录 ID 或批次及条目 ID |
| 邮件结果 | 是否选择发送、是否选择首发附密、模板版本、`notification_id`（如有）、`mail` 或 `mail_step`、当前可用的补发依据 |
| 排障依据 | 时间、HTTP 方法、脱敏接口路径、状态码、`error.code` 和 `request_id`。可用 `X-Request-ID` 到「API 中心 → 调用日志」核对 |

错误响应通常可从 `error.code` 和可选的 `error.field`、`error.reason` 定位。HTTP 成功返回的开户结果还要看 `state`、`error_code` 和邮件状态。不要在工单粘贴原始 HTTP 请求或完整人员信息。

| 返回值 | 优先检查 |
| --- | --- |
| `400 invalid_request` | 用户名前缀、组名、邮箱、`send` 布尔值、主题和正文是否成对、幂等键、未知字段 |
| `401 unauthorized` | Bearer 格式、完整密钥、应用停用或轮换 |
| `403 permission_denied` | 是否误用文件密钥、`operations` 是否包含所需组合、附密开关、共享和 ACL 根授权 |
| `404 not_found` | 基础地址、原应用、原键、账号受管范围、批次与条目 ID |
| `409 idempotency_conflict` | 原业务键被用于不同操作、参数、发送决定或文案。先找回原记录 |
| `409 operation_result_uncertain` | 操作可能已生效。人工核对 DSM 当前结果，禁止自动再改一次密码 |
| `412 precondition_failed` | 账号绑定、共享或 ACL 版本、原邮箱、邮件戳、原通知内容是否已变化 |
| `422 capability_unavailable` / `nas_management_rejected` | 分别检查实例能力、DSM 策略及管理授权。批量预检还应查条目 `issues` |
| `503` / `504` / 连接中断 | 先回查原操作。读请求可退避重试，写请求不要自动更换业务键 |

## 10　给开发和 HR 的联调清单

只用指定测试账号、测试组和可确认收件的内部测试邮箱。先做前四项，之后按开放的能力补测。下面是**待执行的验收用例**，示例值不能作为现场测试记录。

| 场景 | 应看到的结果 |
| --- | --- |
| 1 · 密钥隔离 | 账号应用可读能力与组，未授权的文件应用不能管理账号 |
| 2 · 仅存邮箱 | 传 `send:false`，人已创建、组正确、`mail=not_sent`，测试邮箱未收到欢迎信 |
| 3 · 自定义欢迎信 | 同键提交两次只开户一次。收件人、标题、换行正确，正文无密码，确认实际收件 |
| 4 · 调岗和离职 | 仅调整指定组，员工可访问范围符合审批。停用后状态准确，复职前复核组 |
| 5 · 初始密码选项 | 能力关闭时隐藏入口。允许且有测试批准时，只在首次开户选择附密，补发和改密通知均不含密码 |
| 6 · 改邮箱 | 用两个受控地址，确认通知只到新地址。旧地址对应的历史补发不得转投新地址 |
| 7 · 批量 | 先预检，确认没有开户或发信。正式批次逐人核对，发与不发互不影响 |
| 8 · 补发与重复点击 | 在隔离环境模拟投递失败。确认账号仍有效，原邮件戳补发后状态更新，旧戳不能重复发信 |
| 9 · 保护与冲突 | 只在测试对象上验证越权操作、错误账号 ID 和过期版本被拒绝。不得试改正式管理员 |

### 离线开发包

`oa-examples.json` 按场景列出请求体和响应示例，所有内容均为静态样例。`openapi.json` 是本版本的完整接口契约。离线导入时将服务地址设置为「HTTPS 主机 + 反代前缀」，例如 `https://nfm.example.invalid/nfm-dev`，契约中的接口路径已包含 `/api/v1`。实际调用地址遵循第 01 节。`nfm_collect.py` 仅供下面的文件流程，账号对接无需运行。

## 附录 A　用文件密钥先跑通一个附件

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

仅在获准用于测试的业务挂载下执行。将末尾的业务幂等键换成本次联调的唯一编号。网络中断时用原值续传。已明确登记失败的附件，先按附录 E处理。

```sh
python3 nfm_collect.py --root api-mount-example01 demo oa-demo-030-001
python3 nfm_collect.py --root api-mount-example01 ls "OA联调/资料收集"
```

`demo` 会逐级创建 `OA联调/资料收集`，把 12 字节的测试文本分两次发送，提交后查详情。控制台最后一段 JSON 应出现 `completed` 和实际文件路径。原命令重复执行会查回同一上传记录。改用新编号再次上传同名文件时，服务端会保留旧文件并给新文件编号。脚本不会删除文件。

### 第三步　换成自己的测试附件

```sh
python3 nfm_collect.py --root api-mount-example01 mkdir "OA联调/资料收集/2026-12"
python3 nfm_collect.py --root api-mount-example01 upload "./申请表.pdf" "OA联调/资料收集/2026-12/申请表.pdf" oa-form-030-001-v1
```

第一个路径是本机已有的文件，第二个是远端目标，必须含文件名。`upload` 要求父目录已存在。可以用 `python3 nfm_collect.py status 上传ID` 查进度，用 `python3 nfm_collect.py --root api-mount-example01 stat "实际相对路径"` 查成品。换授权根时，使用 `python3 nfm_collect.py --root 实际根ID ls "."`，写入前再确认落点。

## 附录 B　让 OA 选对目录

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
  curl -q -sS --proto '=https' -H @- "$base/roots"

printf 'Authorization: Bearer %s\n' "$NFM_API_KEY" |
  curl -q -sS --proto '=https' -H @- --get "$base/files" \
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

## 附录 C　列文件与新建文件夹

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

## 附录 D　上传并确认入库

### 1　登记本次上传

先调用 `GET /capabilities` 读取 `max_upload_bytes` 和 `max_chunk_bytes`。单文件上限以该实例的返回值为准。按实例返回的分片上限发送，配套脚本普通上传每片最多 4 MiB。

```http
POST /nfm-dev/api/v1/uploads HTTP/1.1
Host: nfm.example.invalid
Authorization: Bearer <完整应用密钥>
Content-Type: application/json
Idempotency-Key: oa-demo-030-001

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

## 附录 E　失败后从哪里继续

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

## 附录 F　文件联调验收

| 用例 | 通过条件 |
| --- | --- |
| 挂载清单 | 显示仅可见的目录且不发起子目录请求。新增挂载继承全局权限，例外目录按单独设置校验。 |
| 只读浏览 | 找到已授权业务挂载并核对卷内路径。切换层级和翻页没有重复拼根。 |
| 两级文件夹 | 连续执行两次仅保留一套目录。遇同名文件时提示冲突。 |
| 特殊字符与空文件 | 中文、空格、`+#%&` 的文件名可查询。空文件提交后大小为 0。 |
| 断网重试 | 使用超过 8 MiB 的样件，中断后按原 ID 和偏移继续。最终文件与原件一致。 |
| 同名与重复提交 | 相同业务键重试只有一个结果。新业务键上传同名文件，原件保留，OA 保存新 `final_path`。 |

在管理员指定的联调位置用样件核对写入、续传、提交和成品回读。接入方可从「API 中心 → 接口参考」或同一基础地址下的 `GET /openapi.json` 查询完整接口定义。
