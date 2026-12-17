# 媒体机 0.2.0 构建 6 · Docker Server 对接说明

2026-12-12。Worker 已完成独立实现和隔离测试。现场专用媒体机已启用构建 6 的受管协议。未配置协议的新部署仍默认兼容旧版。[构建 6 服务端与媒体机联合测试](media-center-build6.md)已完成隔离验证及现场切换，跨物理机接替待测。Server 负责队列、任务归属、发布和清理，所有 Worker 直接向 Server 领取任务。

- [双方分工和验收清单](media-worker-next-round.md)与[Server 媒体中心 D13.6～D13.10](archive/server-implementation-plan.md#下轮媒体中心与统一调度)
- [可执行的脱敏样例](../worker/testdata/node-v1-draft.json)含上报、响应、视频任务及让出请求。示例 ID、时间和数据来自模拟环境。测试 [TestDraftWireExamples](../worker/node_draft_test.go) 会校验字段、版本、预算与预设摘要。
- [原有任务接口](media-verification-api.md)与[本机控制台](media-console.md)继续可用。

## 1. 双方对接约定

1. 确认能力标识、心跳地址和节点绑定规则。一个安装实例只绑定一个 Server 实例和一个节点 ID。节点密钥的目录、任务种类和停用状态由 Server 核对。
2. 确认视频领取响应的 `dispatch`、不可变预设和主动让出接口。按节点和尝试校验续租、输入、成品和报告。在数据库内原子分配，旧尝试即便有本地文件也无权提交。
3. 确认原片复用授权、会话有效期和转移节点的条件。只有 Server 能决定重派。优先同机复用属于调度策略，不能让等待缓存的节点长期占用队列。
4. 确认图片任务按授权筛选、全局传输并发、节点管理页面与可选 Compose 服务。全局大文件传输建议从单路试测，与每台机器的计算槽分开设置。

以下路径相对 `NFM_SERVER_URL`，可保留反代子目录。本轮按构建 6 联调协议实现。四组既有样例保持原样。受管节点的可选执行方式上报见下文与两端回归测试。

## 2. 协商和上报

在现有 Worker 配置内设置 `node_protocol`。不要直接修改在线节点。每个测试实例使用独立的私有工作区与凭据。

| 值 | 行为 |
| --- | --- |
| `legacy` 或省略 | 沿用原协议和本地预设，不访问新心跳路径。已绑定节点的工作区拒绝直接降级 |
| `observe` | 认证后的能力列表明确缺少新能力，且从未绑定时，按旧协议运行。协商成功后上报并服从就绪、暂停和停用状态，仍使用原领取格式和本机预设 |
| `managed` | 需要节点能力和报告能力，接受 Server 下发的任务类型、预设修订和执行方式。本地预设编辑关闭 |

- **发现**。`GET /api/v1/capabilities` 沿用 `api_version=1`、`instance_id` 和 `media.verification.worker`。新增 `media.worker.node.v1`。统一调度下视频任务还需 `media.verification.report`。输出、评估、自动压缩分别沿用 `media.verification.output`、`media.assessment.worker` 和 `media.automatic_encoding.worker`。
- **绑定**。`POST /api/v1/media-worker/node/heartbeat` 返回 `200`。首报省略 `node_id`，携带随机 `installation_id` 及已确认的 `server_instance`。后续使用样例完整字段。三个 ID 都为 32 位小写十六进制。Server 按持有凭据和安装实例幂等绑定，重发首报须得到同一节点。Worker 在工作区写入 `node-identity.json`。`NFM_MEDIA_NODE` 仅作显示名。凭据只通过 HTTPS Bearer 发送，不进心跳正文。
- **采样**。`system` 表示整机，`system.limits` 表示当前进程的 CPU 集合、配额和内存限制。缺失或空值表示未知，资源百分比可为零。`running` 仅提供任务 ID、种类、阶段与进度。工作盘使用上一次调度统计，首次未知时空闲槽报零。首报仍需返回允许的预设，避免双方等待对方先就绪。只保留最近快照即可。
- **回应**。`state` 取 `ready`、`paused`、`disabled`。`report_seconds` 取 5 至 60 秒，`valid_seconds` 为周期的 2 至 5 倍。建议空闲、忙碌和有人查看时分别为 30、10、5 秒，有效期取三倍。Worker 从请求发出时计时。Server 用自身接收时间判断新鲜度。`allow` 可取 `verification`、`assessment`、`encoding`、`automatic_encoding`、`preview`、`heif`。空授权不派任务。
- **异常**。心跳调用预算 8 秒，JSON 上限 64 KiB，失败后 5 秒重试。心跳失败或过期先停止新接单，进行中的任务仍独立续租。心跳明确停用、身份不匹配或 401／403 会取消执行。暂停允许在途任务收尾。节点心跳、任务续租和领取轮询分开，不能凭缺一次心跳立即重派。

## 3. 任务匹配与恢复

- **视频**。统一调度继续使用 `POST /api/v1/media-checks/claim` 和 `X-NFM-Work-Bytes`。任务请求额外带 `X-NFM-Node-ID`，Server 须和当前密钥核对。无任务返回 `204`，可带 `Retry-After`。成功响应保留 `Date`、`attempt_id`、`lease_expires_ms` 等原字段，新增 `dispatch.node_id`。Server 在选择任务时要核对允许种类，不能仅靠领取请求是否包含预设来区分权限。
- **预设**。心跳响应最多 16 个完整修订。Worker 下一次上报返回支持的 `profiles` 与不支持的 `rejected`，仅向 Server 申领支持的修订。评估与编码任务在 `dispatch.profile` 带完整设置，并与 `check.profile` 的名称及修订匹配。执行中保持原修订。修订算法见 [selectProfile](../worker/encode_config.go)。按结构体字段顺序紧凑序列化设置，线程数明确为正值，省略带 `omitempty` 的零值。限制帧率时在 JSON 前加 `frame-interval-selection-v1\n`，其中末尾为一个换行字节，再取 SHA-256 小写十六进制。可用样例中的 `course-avc` 对照。
- **计算方式**。编码的 `dispatch.backends` 至少含 `cpu`。可另允许 `nvdec-nvenc`，仍受本地工具、云龙授权、可用时段和输出核验约束。仅 GPU 的任务当前拒领。CPU 镜像不会声明 GPU 或 HEIF 导出能力。
- **图片**。继续用现有图片领取路径。`heif=1` 需要本机工具和 HEIF 接单权限。Server 按节点过滤预览与导出，Worker 在收到任务时会复核种类。每台最多一个图片消费者。领取路径为 `POST /api/v1/media-worker/gallery-images/claim?heif=0` 或相同路径的 `heif=1`，可附加短等待参数。
- **让出与恢复**。接单后开工前复核，因本地资源或预设不匹配无法开工时，对归属明确的视频尝试调用 `POST /api/v1/media-checks/{check_id}/yield`。正文见样例 `yield`。返回 `204` 表示已释放，`409 media_check_lease_lost` 表示旧尝试已失效。未确认释放时由 Server 按租约裁决。重启后先核对实例、节点、资源和原任务尝试。已保存的报告可以幂等补交。其余任务需续租成功才恢复读写，不能给无力开工的尝试反复续租。
- **可选执行记录**。服务端向受管节点声明 `media.worker.execution.v1`。支持此扩展且已绑定的 Worker 在压缩报告中发送 `report.execution_backend`，取 `cpu` 或 `nvdec-nvenc`。按实际成片方式记录，显卡忙时回退成功应报 `cpu`。旧 Worker、旧 Server、未协商和无结果的情况均可省略，原片核验和自动评估无需此字段。
- **本机接单**。`auto` 按授权处理，`manual` 跳过自动评估与自动压缩，`paused` 暂停新领取。设置与修订存于 `node-intake.json`。本地限制和 Server 授权同时生效。`max_slots` 可设 1，已有共享资源调度的专用节点可设 2。`memory_reserve_bytes` 可设置额外可用内存下限，默认值 0 关闭此项。

## 4. 原片复用

Server 在可复用的前序任务和后续编码任务中给出相同的 64 位小写十六进制 `dispatch.source_id`。前序任务须有 Server 接受的报告。后续任务显式附带 `dispatch.reuse`，引用前序任务、尝试及原片 SHA-256，不能只按名称或文件大小认定相同。

Worker 核对本机节点、Server 实例、源身份、版本、文件状态、摘要与保留时间。命中时将原片分块复制到新尝试的私有目录并回读校验。能省下 NAS 到 Worker 的原片读取，仍需在本机预留独立空间。未命中时经当前尝试的 Range 通道读取，若与授权摘要不符则终止。`completed_cache_hours=0` 关闭复用。同一尝试原有的断点状态优先。跨机器重新取源，不共享工作目录。

## 5. 同机镜像的独立验证

在 Linux amd64、cgroup v2 和有 Docker 权限的非 root 账户下，从 `worker/` 运行下列命令。验证脚本使用临时目录、占位密钥和合成素材，运行时禁用网络。

```sh
docker build -t nfm-media-worker:local .
sh deploy/check-container.sh nfm-media-worker:local
```

[镜像默认配置](../worker/deploy/container.json)提供一个 CPU 执行槽，工作配额 32 GiB，保留 10 GiB，限速 12 MiB/s。以下为后续 Compose 约束。

- 独立 Worker 用户默认 `10001:10001`，可按工作盘属主覆盖。挂载独立 HDD 目录至 `/work`，预建当前运行用户拥有的私有 `/work/jobs`，权限 `0700`。需要自定义配置时只读挂载 `/etc/nfm-media/config.json`。SSD 按实测需要启用。
- 独立密钥文件只读挂到 `/run/secrets/nfm-node`，属主为运行用户，权限 `0600`。配置通过证书校验的 HTTPS `NFM_SERVER_URL`。不挂载 NAS 数据卷、Server 状态库或 Docker 套接字。
- 显式设置 CPU 和内存上限。容器无法读取配额、内存上限低于 512 MiB、工作盘未挂载或工具版本不符时拒绝启动。`cpu_list=auto` 按进程可用 CPU 和配额选核。工具版本和许可记录在 `/usr/share/nfm-media/` 及 `/usr/share/doc/` 下。
- 一体机默认只运行 Server。可选 Compose 服务、同机网络路径和实际播放负载留给联合验证。现有 DS920+ 继续由独立媒体机处理计算。

## 6. 实测与下一步

| 验证范围 | 结果 |
| --- | --- |
| 本地与控制台 | Go 竞态测试、主机与 Linux amd64 静态检查通过。19 项前端测试、类型检查和生产构建通过。视觉与交互待用户验收 |
| 专用媒体机隔离测试 | 58 项 Linux 顶层测试通过。含 HDD、横竖屏与旋转、可变帧率、时间戳抖动、HEIF、GPU 与资源回退。无明确色彩标记的合成片触发 `gpu_layout_differs` 并回退 CPU，明确标记 BT.709 的样片通过 GPU 编码与忙时回退。保留输出检查 |
| 原 Server 的临时 HTTPS 实例 | 读取 57,952,526 字节并完成两段各 540 帧带音频的核验。模拟报告和写入偏移回执丢失，恢复后回传并回读 12,714,458 字节，SHA-256 一致。未连接生产 NAS |
| 新节点模拟服务 | 两个独立身份争用同一任务仅一个取得执行权。旧尝试重启后停止读写。模拟命中原片副本时没有发起原片 GET。后续已用构建 6 Server 验证原子领取，跨物理机重派仍待测 |
| 构建 6 双方联调 | 在专用媒体机临时 HTTPS 服务上测试，两个独立 Worker 只产生一份有效尝试。同节点编码未重复请求原片，成品回读摘要一致。新旧协议自动压缩均通过。样例与前一轮独立测试不同，见[分项记录](media-center-build6.md) |
| Linux CPU 容器 | 1.5 核配额、1 GiB 内存下选择 1 个解码线程。挂载缺失、错误密钥权限、工具清单、本地编码和重启自检通过。测试镜像 FFmpeg 与 ffprobe 为 `6.1.1-3ubuntu5`，taskset 为 `2.39.3` |

联调按旧协议回归、独立节点观察、受管手动任务、双节点竞争和故障恢复、自动任务的顺序推进。首次使用可丢弃样例，保留原片。先核对发布与分享连续性，再考虑自动清理。停止试验时暂停接单，核对所有未决尝试，保留原工作区和构建 5 的独立运行方式。
