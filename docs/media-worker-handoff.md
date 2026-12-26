# 媒体机对话接续记录

本记录同步 NAS 服务端与局域网媒体节点的接口、实测及交付进度。

## 下一轮交接

**媒体机 0.3.0 构建 2 · 收集反馈中。** 本轮包括[发行版官网更新与局域网内测](media-worker-next-round.md#6-媒体机检查与获取更新)、[同步 Server 任务编号](media-worker-next-round.md#同步-server-任务编号)、[统一自检结果显示](media-worker-next-round.md#自检单项按钮与结果显示)和[桌面端运行日志事件列表](media-worker-next-round.md#运行日志的日常查看方式)。发行版固定走官网，构建 2 内测包只用公司局域网地址，两者不自动切换。内测出包前核定清单地址，无需等待 Server 增加安装包分发接口。Server 端仍需补齐图片领单响应的 `task_number`。视频领单已有 `check.task_number`。等构建 1 测试反馈汇总后统一实施、出包和验收。

**下次后端更新**　[拆分公司资源调度](media-worker-next-round.md#拆分公司资源调度)。前端工作区已移除设置开关，后端尚未拆分。优先核对 `local_settings.go`、`console_settings.go`、`resource_scheduler.go` 与 `resource_nvenc.go`，同步处理旧设置兼容、GPU 自检和实际执行。

### Worker 0.2.9 构建 2 · 本地提交

[本机设置](media-console.md#本机设置)合并为「常规」「性能」「存储与传输」。维护弹窗保留五项自检、诊断导出及恢复默认确认。沿用构建 1 的配置接口和生效顺序，未部署。后续界面验收重点检查本机快捷入口、跨分页编辑和维护弹窗的取消与确认。

### Worker 0.2.9 构建 1

- 在 `codex/media-worker` 的四页控制台上增加[本机设置](media-console.md#本机设置)。本地候选，未替换运行中的服务，桌面安装包版本保持独立。
- 新增带登录会话的本机接口 `GET /api/settings`、`POST /api/settings`、`POST /api/settings/checks` 和 `POST /api/settings/cache`。保存带完整字段和修订，旧修订返回 409。恢复默认需提交当前修订与 `reset: true`，不重置配对。清理需先检查，提交 `clear` 时须明确确认。
- Server 可选对接基于 `codex/server-0.2.9` 的 `a374991`。随本地 Linux 候选提供 `server-task-filter.patch`，尚未合入 Server。Server 在能力列表声明 `media.worker.task_filter.v1` 后，Worker 才会在视频及图片领单请求中发送 `X-NFM-Task-Kinds`。取值为逗号分隔的 `verification,encoding,assessment,automatic_encoding,preview,heif` 子集。服务端在派发前与原有授权、预设、任务参数取交集。无该请求头时保持原有行为。
- 旧 Server 继续接单。视频依次要求核验、压缩、评估，启用 HEIC 时需允许预览。无法表达的筛选组合禁止保存，服务降级时跳过不兼容的领单类别。独立筛选的对接验收应验证仅压缩、仅 HEIC、越权类型无任务、旧客户端兼容。
- macOS 上 Go 竞态测试通过 87 项，跳过 4 项平台与资源相关测试。控制台 27 项测试、TypeScript、生产构建、三目标 Go Vet 和编译通过。配套补丁在隔离副本通过 `go test ./internal/server` 和正反向应用检查。尚待 Linux 运行、实际调度与 GPU、备用工作盘和用户界面验收。
- 现场顺序建议先核对原配对和有效设置，再用两个标签页验证修订冲突。运行任务期间调整限速并保存，确认本机生效值仅在任务结束后变化。对照 Server 授权检查接单，最后检查并清理可丢弃的测试副本。不要用真实在途任务模拟故障。

### 共用 Worker 0.2.7 构建 2 · 本地验证

Linux 基线 `3680630` 和桌面基线 `a2d7bca` 已合入 `codex/media-worker`。后续修改、三平台测试和打包都从这一分支的同一提交开始。旧版本分支用于复现历史产物。Server 版本分支有各自的开发进度，联调时分别记录 Server 和 Worker 的提交号。[构建与验证说明](../worker/README.md)

合并后共用线程预算、纯 `tmcd` 过滤和 MP4 时间码写入控制、FFmpeg 版本上报与失效尝试清理。原片变更、消失或版本前提失效时释放本地执行槽，临时超时保留续传检查点。桌面打包沿用 macOS 预览包签名和验签步骤。

本机 macOS 竞态测试和 120 的隔离 Linux 测试各通过 73 项，控制台通过 20 项。三个目标均通过 Go Vet 和编译。Windows 运行、真实 GPU 和专用硬盘样片测试另行验收。构建 2 尚未发布。

### Linux 0.2.7 构建 1 · 部署记录

专用 Worker `0.2.7` 构建 1 对齐 Server 0.2.7 的发布批次，兼容 0.2.6 引入的无 `threads` 受管预设，并为纯 `tmcd` 时间码轨补齐 CPU／NVENC 转码规则。部署时沿用节点身份、原配置、工作目录和云龙队列设置。现场验收核对接单、完整转码和成品回读。[新版构建说明](../worker/README.md)

本地通过 Worker 竞态测试、Linux 目标 Vet、两项 Server 预设接口测试、控制台构建及 20 项前端测试。FFmpeg 8.1.1 合成样片复现了仅用 `-dn` 时的时间码轨重建。使用 `-write_tmcd 0` 后，MP4 保留一条视频和两条原样 AAC 音轨，两条音轨的数据摘要均与源文件一致。NVENC 已验证输出参数，实际 GPU 运行待现场验收。

Linux amd64 候选产物位于 `output/releases/0.2.7/build1/worker-linux-amd64/nfm-media-worker`，SHA-256 为 `067dbc34184b21f5de7e0d6a6d06a720f2918f6202609793abdaa1f930514a51`。

2026-12-22 已在专用媒体机 192.168.2.120 上线。通过用户级 systemd 服务的 `99-nfm-build027-1.conf` 切换执行文件，保留构建 9 和原启动覆盖配置作为回退。切换前无在途任务，切换后服务保持开机自启动及自动接单。控制台返回 `0.2.7` 构建 1，运行程序摘要与候选产物一致。

在 120 使用现有 FFmpeg 6.1.1 实跑含 `tmcd` 的合成 MOV，成品完整解码 48 帧，两条 AAC 音轨的数据摘要一致，MP4 不含时间码轨。Worker 原绑定的 Server 0.2.6 实例核对一致，受管队列只读查询返回 HTTP 200。

2026-12-17，线上专用媒体机（`192.168.2.120`）运行 `0.2.0` 构建 9（`nfm-media-worker.service` 为 `active`），已在 Server 升级至 `0.2.5 构建 1` 后确认重连（`media_node_connected managed=true build=9`）。桌面端（Windows / Mac）跨平台工作流正在独立推进（`docs/desktop-media-worker-implementation-plan.md` 与 `worker/`）。

2026-12-15，专用 Worker 已升级到构建 8，控制台改为直接 HTTPS 访问，使用媒体机 Linux 服务账号登录。详见[部署记录](media-console.md#构建-8-直连与登录)。自动接单已恢复，后续核对实际密码登录、节点心跳和预设，再测试业务任务。

2026-12-15，[Server 构建 7](archive/server-build7.md) 与专用 Worker 构建 7 已上线。Worker 通过 Linux 60 项测试和[隔离联调](media-console.md#构建-7-验证记录)。现场恢复自动接单后，两次受管心跳和两份预设修订均已核对。构建 6 目录仍承载当前配置与工作区，须保留。详见[切换与回退记录](media-console.md#构建-7-现场切换记录)。后续优先核对实际业务任务，再验证跨机接替。

构建 6 的媒体机改动已完成隔离验证，默认沿用原直连协议。请先看[节点接入说明和实测](media-worker-node-draft.md)及[可供接口测试使用的样例](../worker/testdata/node-v1-draft.json)。现场已接入受管协议，见[联合部署记录](media-center-build6.md#现场切换记录)。

2026-12-12，已确定由 NFM Server 统一调度。专用媒体机与办公室 Worker 各自直连 Server。下一轮从[两侧对接清单](media-worker-next-round.md#2-给-server-agent-的对接清单)开始，先确认样例、身份、任务尝试、预设修订及兼容规则。媒体机侧与 Server 侧分别开发和提交。构建 5 及其工作区已保留用于回退，一体机双容器已纳入[下一轮部署计划](media-worker-next-round.md#4-一体机部署计划)。

## 1. 已确认方向

- 独立 `nfm-media-worker`，提供 CPU 基础路径和可配置的云龙共享 GPU 调度。
- HDD 默认，SSD 按相同条件的完整任务实测收益及配置选择启用。
- W00 先核验 CPU／NUMA、同机负载、实际工作盘及空间，比较单片同节点、单片跨节点和双片分节点候选。
- NAS 服务持有任务、源版本、发布和清理，Worker 通过独立 Key 及任务专属 HTTP 通道处理。

## 2. 当前可复用内核

- 版本与能力查询、固定 Key 内存认证、权限更新。
- 文件元数据／Range 读取及源版本条件。
- HTTP 登记／续写／提交／取消的受管对象内核。
- SQLite 持久任务、幂等、停止及结果待核对。
- D08 可对稳定候选手动执行有界格式初检，缓存绑定本地观察版本及实际 NAS 读取版本，识别格式和 PNG／JPEG／GIF 尺寸。该结果供后续准入复用，媒体节点仍需完整解析、解码及处理规则核验。
- D09 第一批保存稳定视频 ID、初始源资产和双侧对象／版本，按配对事件及父目录身份跟踪位置，独立于监测候选和历史保留。初始资产保持 `header_only`，发布指针为空。D13 继续绑定此资产、版本、任务及尝试，再执行输出核验、来源关系和发布。[当前映射契约](video-mapping.md)
- D09 已增加手动换版候选及保留决定。候选包含源资产／预期修订、成品双侧对象与版本，当前状态是 `pending_media_check` 或 `kept_current`。后续 D13 应以当前任务／尝试及专属成品回读证据衔接，不把手动选定、同名、文件头初检或已关闭候选当作可发布依据。

当前通用文件接口面向显式委托的应用主体。D13.1 已增加首批任务专属读取契约，可为人工选定的换版候选送检、领取、续租及取消。Worker 无普通文件权限，读取原片／候选须固定任务、尝试及文件版本。[换版核验任务接口](media-verification-api.md)

## 3. 后续接口出口

D13.1 的固定 Key、送检、领取／续约、取消和双输入 Range 已在独立测试配置实施。D13.2 接报告回传、持久回执、私有成品分段回传和实际回读。真实站点启用时使用独立节点 Key、指定根、成品容量及选定配置。D13.3～D13.5 衔接资产发布、旧会话引用、保留和清理。

独立 [Worker 子项目](../worker/README.md) 已接领取、输入范围读取、报告和成品回传。命名配置 `course-avc` 提供 CRF 27、等比限制到 1080P／30 FPS 的课程试压档，参数可按真实课程样片调整。用户反馈先前 4K AAC 试看片未发现明显音画不同步。含未识别 `apac` 的完整源文件仍留待核对。

真实 DS920+ 的独立 r11 实例已完成最大课程录像试压和读回。常驻 Worker 随后用隔离云龙 API 在媒体机验证 GPU 排队时的 CPU 回退，以及 RTX 3060 编码、租约释放、NAS 私有成品回传及读回。 [联调记录](implementation-record.md#2026-11-20-常驻媒体机与云龙资源联调)

W05 已用群晖隔离实例和实际媒体机验证单视频稳定分享、核验后手动换版、旧会话续读、恢复原片及撤销。正式队列联调、持续授权与清理留待后续阶段。 [W05 实测记录](implementation-record.md#2026-11-21-单视频分享与手动换版验收)

## 自动准入与评估

监测根可按目录启用自动评估。NAS 仅检查完成证据及元数据，持久记录源版本和规则修订。媒体机沿用同一节点 Key、租约和 Range 下载，在本地用 ffprobe 作出评估。已核验的推荐压缩输入保留在任务工作区，便于下一阶段复用。当前联调范围为建议压缩、跳过及待核对，后续接自动压缩与回传，桌面端后续直接向 Server 领取执行任务。[配置和验收边界](lan-media-worker.md#首批自动准入与评估)

## 4. 当前进度入口

详细媒体方案见[媒体实施计划](archive/media-worker-implementation-plan.md)，服务端实际完成项见[实施记录](implementation-record.md)，当前 API 见[接口参考](api-reference.md)。
