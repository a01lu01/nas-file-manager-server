# 换版核验任务接口

本接口支持管理账号明确送检已有换版候选或指定压缩试验。任务绑定原片版本及候选或压缩配置，节点领取、续租、读取、在媒体机检查并回传证据。既有核验任务、报告和私有成品记录继续可读。

Server 0.2.0 构建 6 增加[媒体中心与受管节点](media-center-build6.md)。以下示例继续走旧协议。只有配置为 `observe` 或 `managed` 的获准节点才协商 `media.worker.node.v1`。已绑定的 `managed` 节点在任务请求中附加 `X-NFM-Node-ID`，仅在获得 `media.worker.execution.v1` 时可在编码报告中增加 `report.execution_backend`。

## 配置与账号

默认关闭。管理员准备独立节点 Key，并在配置中加入仅面向媒体核验的 Worker 主体及明确根范围。下例只示意需要追加的字段。

```json
{
  "principals": [{
    "id": "media-check-node",
    "kind": "worker",
    "key_sha256": "<节点 Key 的 64 位十六进制 SHA-256>",
    "enabled": true,
    "grants": []
  }],
  "media_verification": {
    "workers": [{
      "principal_id": "media-check-node",
      "root_ids": ["nas-test"]
    }],
    "max_node_leases": 1,
    "max_read_streams": 1
  }
}
```

根须已开启文件监测。两个上限省略时均为 1，可显式增加到 4，后者是媒体输入、回传与回读共用的全局传输上限，不限制媒体机已经下载完成的本地计算并发。Worker 的普通文件权限必须为空；其读取能力来自任务，而不是目录授权。节点使用固定 Key 的 Bearer 认证，通过既有可信 HTTPS 部署访问；启用或更改根范围需要重启服务。禁用节点 Key 后，后续领取、续租和读取不能使用旧凭据。

送检账号需对应根的 `video_manage`、读取和列表权限，实际原视频、成品及父目录都必须可访问。真实 NAS 字节始终通过送检者现有 SMB 身份读取。账号凭据不写进任务、不交给 Worker；需要该身份在服务内仍有效。NAS 重启后须恢复账号会话。如监听缺口使映射修订失效，重新核对后再独立送检。

## 动作与版本绑定

| 接口 | 调用方 | 行为 |
| --- | --- | --- |
| `POST /api/v1/videos/{id}/replacement/checks` | 管理主体 | 使用 `root_id`、最新 `replacement_id`、当前 `mapping_revision`，并发送 8～128 字符的 `Idempotency-Key` |
| `GET /api/v1/videos/{id}/replacement/checks?root=...` | 管理主体 | 返回本人该视频的最近任务，未送检时 `check: null` |
| `POST /api/v1/videos/{id}/replacement/checks/{check}/cancel` | 创建该任务的管理主体 | 以 `root_id` 取消任务，候选仍保留 |
| `POST /api/v1/media-checks/claim` | 配置的 Worker | 请求体 `{}`；领取队列中可用任务或过期后可重领的任务 |
| `POST /api/v1/media-checks/{id}/renew` | 持有租约的 Worker | 请求体 `{"attempt_id":"..."}`，仅未过期的当前尝试能续约 |
| `POST /api/v1/media-checks/{id}/report` | 发起本次尝试的 Worker | 保存源与候选的摘要、解码证据和结构化结果 |
| `GET /api/v1/media-checks/{id}/inputs/{input}` | 持有租约的 Worker | 仅接受 `source` 或 `candidate`，无路径查询参数 |

- 首次送检返回 201，还在相同候选与修订的相同意图重试返回原任务。相同候选与修订已有活动任务时，新意图返回 `media_check_active`。待处理任务最多 64 条。当前版本支持 `queued`、`leased`、`cancelled`、`invalidated`、`attempts_exhausted` 和 `reported`。
- 任务固定视频 ID、源资产、发布指针、候选 ID、映射修订和两份文件的本地／NAS 对象版本。Worker 只收到任务摘要、尝试 ID、到期时刻及两个输入的媒体类型、字节数和读取版本。文件路径、NAS 登录信息及内部对象标识不返回。
- 租约每次 120 秒，推荐约 30 秒续约。空队列、没有权限可用的任务或节点占满时返回 204 和 `Retry-After: 30`。过期重领得到新尝试 ID，单任务最多 3 次，不接受旧尝试读或续租。
- 关闭候选、更换候选或源映射修订变化使原任务失效。取消只停止核验任务，不关闭候选、移动文件或删除文件。

## 读取输入

使用领取响应中的 `attempt_id` 作为 `X-NFM-Media-Attempt`；对每个输入发送该输入带引号的 `If-Match` 版本，以及精确闭区间 `Range: bytes=起始-结束`。单次最多 8 MiB，不能省略两端、使用后缀或多段 Range。返回 206、`ETag`、`Content-Range` 及对应长度。Worker 需检查这些值和实际字节数后再写入工作区。

每段读取前核对任务、租约、父目录和本地／SMB 对象版本。流式读取期间按秒复核授权及租约，且始终受该段及请求超时约束。读取中断时只有完整核对过的区间可用于续读；版本变化拒绝复用。版本不是内容 SHA-256。

| 结果 | Worker 行为 |
| --- | --- |
| 204 | 无可领任务，按 `Retry-After` 轮询 |
| 409 `media_check_lease_lost` | 结束旧尝试，不以旧尝试 ID 续读 |
| 409 `media_check_owner_unavailable` | 送检身份暂不可用，等其恢复，勿绕过授权 |
| 409 `source_changed`／412 `precondition_failed` | 停止此版本的读取，等待重新核对或送检 |
| 416 `media_check_invalid_range` | 核对固定版本的总字节数、端点与单段上限 |
| 429 `queue_full` | 尊重 `Retry-After`，不要并发增加读负载 |

## 报告与回执

服务通过 `media.verification.report` 声明此能力。按 OpenAPI 发送 `attempt_id` 与 `report`。每份输入包含固定版本和大小、流摘要、HDD 回读摘要、轨道计数、媒体时长、解码时间和视频帧数。节点先把报告落盘，再回传。探测或解码确定失败时提供失败输入及稳定原因码，例如 `audio_codec_unsupported`。网络超时、节点取消等仍走租约及重试流程。

首次入库前用原送检主体重新打开两份已绑定对象并校验版本与权限。DB 在同一事务确认当前任务、尝试与租约，保存不可覆盖的报告并关闭该租约。相同尝试和内容重试返回原时间戳，即使原租约已结束。相同尝试提交不同内容返回 `media_report_conflict`。摘要不一致、版本或尺寸与任务不符、报告字段不合法返回 `media_report_invalid`。任务取消、换版撤销或重新领取后，旧尝试没有首提权限。

回执及送检者查询返回结果摘要。`decoded` 表示节点报告完整解码成功。`needs_review` 表示发现时长、轨道、帧数、画面元数据或体积差异。`input_failed` 指明未通过的输入及原因。结果保留关联的候选或配置、映射修订及回读证据，供独立的发布步骤核对。

## 私有成品回传与回读

管理员可在 `media_verification` 下显式配置 `output_storage`。其中 `capacity_bytes` 限制全部成品预约总量，`reserve_bytes` 为该卷上的空间余量。服务将试验成品写入数据卷的私有 `media-outputs` 目录。配置生效后节点能力包含 `media.verification.output`。容量记录覆盖未完成或过期的成品，回收阶段另行授权和实施。

手动压缩任务由 `POST /api/v1/videos/{id}/encoding/checks` 建立。管理主体提交 `root_id`、当前 `mapping_revision` 和配置 `profile`，格式为 `{"name":"…","revision":"…"}`，并发送原有格式的 `Idempotency-Key`。使用媒体机 `doctor` 返回的配置名与摘要。Source 及当前最新人工决定随任务固定。管理者的最新任务仍可使用原有查询／取消接口。已有待核验的人工候选优先处理。

只有主动声明了对应配置摘要的节点才会领取压缩任务。输出接口沿用当前节点 Key 与 `X-NFM-Media-Attempt`。

| 接口 | 当前尝试行为 |
| --- | --- |
| `POST /api/v1/media-checks/{id}/output` | 用 `size_bytes` 和 `sha256` 预约该尝试的唯一私有成品，同内容返回既有记录 |
| `GET /api/v1/media-checks/{id}/output` | 查询服务持久确认的下一字节偏移 `offset` 及当前状态 |
| `PUT /api/v1/media-checks/{id}/output/content?offset=…` | 写入对应字节，单段最多 8 MiB；最终段落盘、关闭后返回 `ready` 及输出版本 |
| `GET /api/v1/media-checks/{id}/output/content` | 用封存版本的 `If-Match` 及闭区间 Range 逐段实际读回 |
| `POST /api/v1/media-checks/{id}/report` | 比较本地成品和实际回读摘要，再将同版本的成品与报告一起登记 |

写入应答丢失时先查询偏移。确认位置来自持久记录，未确认的尾字节会在继续写入前截回。读回前及报告首提时重新核对成品指纹，报告还会重新打开并核对原片及送检权限。摘要不吻合、对象变化、任务取消或租约更换都会挡住核验登记。无法处理源输入的任务可在保留源证据后报告明确失败原因。

回读一致表示收到的私有成品与节点本地成品字节吻合。达到媒体核验条件的成品可进入[手动发布验收](video-sharing.md#w05-首批验收范围)。
