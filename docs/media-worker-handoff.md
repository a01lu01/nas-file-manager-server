# 媒体机对话接续记录

本记录同步 NAS 服务端与局域网媒体节点的接口、实测及交付进度。

## 下一轮交接

**2026-12-31 · 媒体机 0.3.3 构建 1 已加入内测更新，Linux 已部署。** [打包提交 2f533cd](https://github.com/a01lu01/nas-file-manager-server/commit/2f533cd4b2cbda9aa55a20cfca3072b43ff3ecf5) · [三端云构建](https://github.com/a01lu01/nas-file-manager-server/actions/runs/52882290037) · [11 项进度表](media-worker-next-round.md#本地实施与验收进度)

- 三端同一提交，手动安装包位于本地 `output/releases/0.3.3/build1/安装包/`。同级目录保留 BUILD.json、SHA256SUMS.txt 及各端签名清单。Windows x64 使用 EXE 手动安装，更新器使用 ZIP。Apple 芯片 Mac 使用临时签名的 DMG，已校验应用与内置工具，未公证。
- 群晖内测入口原先只允许清单和手动安装包，签名请求返回 404。已在原路径补充 `latest.json.sig` 和 Windows 自动更新 ZIP，保留 HTTPS 与内网限制。切换前核对 R1 清单与签名，保留旧包和回退副本。用 R1 原版更新代码对内网三平台逐一检查、验签、下载并核对摘要，另核对 Windows 手动下载。用户仍需实机确认安装、应用重启及配置保留。
- Linux 120 在空闲时切换用户级服务，沿用原工作盘、配对、资源配置及自动接单，8 条历史均保留。已核对运行程序摘要、自检、HTTPS 控制台、开机自启和重启计数。旧版本仍可回退。此处由管理员切换服务，客户端自动安装待测。

**出包前本地检查**

- 在隔离副本运行 Go 竞态测试，118 项通过。Mac 上跳过 Linux 控制台实际编码进度、图库竖图比例、资源组委派及 HDD 挂载检查 4 项。三平台 go vet 及 Windows、Linux amd64 测试程序交叉编译通过。
- Linux Web 34 项、桌面 17 项测试及两端生产构建通过。Mac Rust 库测试通过 8 项，保留原有的 ffmpeg_version 未读字段警告。桌面编译测试使用临时占位的外部二进制文件。Windows 通知和供电模块单独做了目标平台类型检查，完整程序运行仍待验证。
- [隔离升级回归](../scripts/test-worker-r1-upgrade.sh)从提交 0c42229 取出 R1 更新器，读取三平台模拟清单并验证拒绝无效签名。另测独立签名密钥、更新等待和回退。官网清单未更改。Mac 正式包仍需配置 [Developer ID 和公证](../worker/README.md#更新渠道与签名)。
- 桌面端先做 R1 单任务升级与配置保留，再核对记录、接单、托盘和断电策略。逐单确认启用后视频须经用户同意，图片会暂停。双任务仅在内测显式开启，正式版保持单任务。

- 在原六项上[追加候选 1、2、3、6、9](media-worker-next-round.md#本轮追加五项)。三端接入独立图标及正式更新渠道，Windows 与 macOS 增加逐单确认、任务估时和电源及托盘控制。
- Server 0.3.2 构建 1 已支持按类型领单与图片任务编号。视频可查询摘要并指定接取，图片逐单确认仍需配套。办公负载触发的自动让出、图库多规格、成品核查通知和跨机器调度另排。
- **前端要求**　每项界面改动必须严格按[前端设计规范](media-worker-next-round.md#前端设计规范)实施，对齐 Server 与 Linux Web 的设计风格。逐项写明复用的组件和验收点，视觉与交互由用户验证。
- **后续排期建议**　桌面版 [0.3.4 本地压缩](office-media-worker-plan.md#本地视频压缩)与 [0.3.5 提交到媒体中心](office-media-worker-plan.md#提交到媒体中心)分开交付。后者先与 Server 对齐提交授权、上传、去重派发和回执查询，暂未实施。

**2026-12-29 · 0.3.1 构建 4 修订 1（R1）已归档，原构建 4 停发。** [源码 0c42229](https://github.com/a01lu01/nas-file-manager-server/commit/0c42229b861c8dcf2aaba78f603c59d6cb1de6a4) · [句柄测试与验收步骤](media-worker-next-round.md#构建-4-r1-常驻句柄与回归)

- 使用 `output/releases/0.3.1/build4-r1/安装包/` 下的三端手动安装包。数字版本仍为 0.3.1（4），启动后确认左上角 R1。内测清单已签名。未部署，未改内网更新源。
- Windows 收紧子进程句柄继承和回收，常规监测复用 NVML。桌面收进托盘后暂停界面轮询。优先复测同事反馈的约 12 万句柄，分开记录桌面和处理内核的长期趋势。云端短测未复现现场规模，真实显卡与长时间运行待验收。
- Windows 和 Linux 来自云构建。Mac 云任务排队后取消，本机重编桌面与内核，验证临时副本切换和回退。双任务与跨构建自动安装验收继续留给 0.3.3 构建 1。

**2026-12-29 · 原构建 4 仅保留归档。** [打包提交 851ee18](https://github.com/a01lu01/nas-file-manager-server/commit/851ee18011b281eaeb480d56febc7a31aeeaeca2) · [Windows 与 Linux 打包工作流](https://github.com/a01lu01/nas-file-manager-server/actions/runs/52468488856)

- 合并重复启动与提示，记录启动阶段。Windows 的任务 5 中断原因仍待日志。NVIDIA 单任务接入原片和成品硬件核验。Linux 复测整段 CPU 时间下降，处理耗时略增，详见[实测表](media-worker-next-round.md#构建-4-的实施与验证)。
- 构建 3 升至 4 需要手动安装。构建 4 已接入内测签名更新，下一轮验证 0.3.1 构建 4 R1 → 0.3.3 构建 1 的确认、等待、切换与恢复。Linux 正式节点及群晖更新源仍维持原版本。Mac 执行器两次排队超时，已复用同源云端外壳，以最终提交在本机编译内核并重新打包。三端内测归档见本地 `output/releases/0.3.1/build4/`。
- [验收顺序](media-worker-next-round.md#跨版本升级与验收安排)先测 Windows、Mac 和 Linux 单任务，再安排 0.3.3 构建 1。Server 分支已推进至 0.3.1（2），分类型领单、图片编号及额外租约继续独立对接。

**媒体机 0.3.1 构建 3 · 三端内测，Linux 已部署。** [打包代码](https://github.com/a01lu01/nas-file-manager-server/commit/033da613f37fa821419866f279e0f739592a1eda)与[云端记录](https://github.com/a01lu01/nas-file-manager-server/actions/runs/51922001156)覆盖 Apple 芯片 Mac、Windows x64 和 Linux amd64。群晖内网更新目录保留旧安装包。本轮未改 Server 版本或云龙配置。

- Linux 原地升级前已确认空闲。部署自检就绪，HTTPS 管理入口返回新版和已配对状态。配置、节点身份、接单策略和控制台设置文件未变，旧二进制与启动配置已保留。
- [同源整片隔离复测](media-worker-next-round.md#构建-3-隔离复测)通过。直连默认单任务，Windows 已有首轮实测，RTX 5070 Ti 同源对照与 macOS 实机待测。Linux 的正式派发、回传与用户试听待验收。
- 现有 Server 可复用四类硬件许可。新版本仅在 Server 和本机均允许时加速。精确任务筛选涉及视频与图片两条领单路径，等待[Server 对接](media-worker-next-round.md#2-给-server-agent-的对接清单)。旧版无法安全限定的组合会暂停相应队列。
- 本地前端 42 项通过。Go 竞态测试含子用例通过 169 项，4 项受平台或测试环境限制跳过。云端顶层 Go 测试在 Linux 通过 99 项、跳过 11 项，Windows 通过 97 项、跳过 9 项，macOS 通过 101 项、跳过 5 项。Linux 现场另补测编码进度、双音轨保留、竖图比例、任务交集、本机预留与取消。

**媒体机 0.3.0 构建 2 · 代码已完成，待安装验收。** 总览「任务与接单」和连接快捷入口直达常规。普通设置保留最近页签。自检的单项按钮在结果出现后收起。桌面日志可筛选、展开详情和复制脱敏记录。两端支持 Server 任务编号、短 ID 回退和手动检查更新。[实施与验收清单](media-worker-next-round.md) · [打包说明](../worker/README.md)

- 视频领单已有 `check.task_number`，图片领单需 Server 补齐顶层 `task_number` 后才能显示完整编号。可对照同一个运行中任务及完成记录验证搜索和复制。
- 0.3.0 构建 1 手动升级。内测固定访问群晖独立目录 `/nfm-worker-updates/`，发行版固定访问官网。构建 2 已支持用户主动检查和确认下载。
- 本地两端前端一共 42 项测试通过，macOS 上 Go 竞态测试通过 96 项、跳过 4 项。后端调度、硬件授权和接单范围留待独立验证。

**独立项目**　[云龙视频资源调度](yunlong-video-scheduling-handoff.md)单独开发和部署。普通节点无需接入云龙。构建 3 仅修正[本机设置与并发依赖](media-worker-next-round.md#普通部署与本机并发)，保留已有公司部署兼容性。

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
