# NFM Server 部署指南

本文以 **0.3.3 构建 1 · Linux amd64** 为例。已有实例请先看[升级与验收](0.3.3-server-handoff.md)，沿用原项目名、账号、配置、状态目录和挂载层。全新部署从下面选择一个基础模板。源码仓库中的示例位于 `configs/`、`scripts/`，解压发行包后分别在 `config/` 和包根目录。

## 全新部署与 OA 目录权限

| 目标 | 基础 Compose 文件 | 配置要点 |
| --- | --- | --- |
| 仅委托文件 API | `compose.yaml` | 从 `config/config.example.json` 起步，指定授权根和应用密钥摘要 |
| 群晖管理页、App 与 SMB 会话 | `compose.nas-web.yaml` | 参考 `config/nas-web.example.json`，指定管理员、实际共享和访问入口。见[群晖权限](synology-access.md) |
| 绿联 UGOS | `compose.ugos.example.yaml` | 提供与挂载匹配的只读共享索引 `NFM_UGOS_INDEX`，核对本机账号和共享清单。见[绿联接入说明](0.3.1-server-handoff.md) |

需要 OA 时，在已配置的委托根上按应用授权。新增静态根可叠加 `compose.api-root.example.yaml`，同时在 `config/config.json` 配置对应 `delegated_local` 根。动态目录按[挂载与授权说明](storage-watches.md#供-oa-使用的挂载目录)核对。可选媒体节点另见[一体机部署](all-in-one.md)。

## NAS 账号网页预览

先选择管理账号、可见目录和实际可用的 HTTPS 入口。使用反向代理时，`public_url` 保留完整路径前缀。配置文件、工作状态和业务挂载分离。登录与 App 发现参见[NAS 网页说明](nas-user-web-preview.md)和[原协议上传代收尾](native-client-and-upload-delegation.md)。

## 1. 交付内容和执行身份

交付包包含 Docker 镜像归档、Compose、配置样例、接口文档、许可证和 SHA-256。Server 自带管理网页，基础文件、分享和图库服务不依赖 Worker。

- `nas_smb` 按已登录的 NAS 账号核对实际权限。管理页面只允许授权管理员进入。
- `delegated_local` 需要应用授权、Docker 挂载和服务账号的文件权限同时满足。根列表有 `upload` 仍可能因子目录权限不足而写入失败。
- 群晖建议单独创建只属于 `users` 的非管理员服务账号。先核对 UID／GID 和现有继承权限。若需接入邮件，参阅 [SMTP 配置与验收](0.2.8-smtp.md)。

## 2. NAS 上准备测试空间

1. 核对 NAS 架构与 Docker／Container Manager 版本。
2. 建立可丢弃的专用文件根，例如 `/volume1/nfm-test`。
3. 为配置和状态建立独立目录，例如 `/volume1/docker/nfm-server/config` 和 `/volume1/docker/nfm-server/state`。
4. 选择已获得测试根及状态目录权限的服务账号，登记 UID／GID。
5. 文件根与服务配置／状态分别映射，确认宿主实际目录关系。状态卷保存实例、任务与上传记录。

默认工作盘采用 HDD。NAS 侧保存原文件和服务状态，媒体端的 CPU／HDD 性能及可选 SSD 对照在独立媒体实施计划推进。

首次联调请记录 NAS 局域网地址或已有 SSH Host、测试根、配置／状态目录和服务 UID／GID。读取与破坏性用例均使用该专用根，实际权限及容器运行结果回填实施记录。

## 3. 导入镜像并登记密钥

先按交付摘要核对文件，再在 NAS 导入归档。以下以 0.3.3 构建 1 的 Linux amd64 包为例，实际镜像标签以 `artifact.json` 的 `image_tag` 为准。

```sh
docker load -i nfm-server-0.3.3-build1-linux-amd64-image.tar
docker image inspect nfm-server:0.3.3-build1-amd64
docker run --rm nfm-server:0.3.3-build1-amd64 keygen oa
```

保存一次性显示的 `api_key`，将 `key_sha256` 填入配置。OA 密钥由应用后端保管，服务配置只保存摘要。管理员重新载入配置需要单独登记 `kind=administrator` 的主体及独立密钥。

部署包的外部 `.sha256` 校验整个压缩包，解压后的 `SHA256SUMS` 校验镜像、配置样例、接口文档及许可证。`artifact.json` 保存二进制与镜像归档摘要、源码修订和待验证项目。Docker 归档已通过独立格式核验，NAS 执行结果仍需在本机部署后确认。

升级和迁移前可使用随包的 `backup_restore.py` 保存一致性状态。存在多个历史 Compose 叠加层时，先运行 `compact_compose.py` 核对候选栈的有效配置。[备份还原说明](backup-and-restore.md) · [Compose 收口流程](compose-compaction.md)

## 4. 配置和启动

- 仅在全新目录将选定模板复制为 `config/config.json`。填写摘要与实际授权，按需缩小示例中的写入、删除和任务权限。
- 新装将 `.env.example` 复制为 `.env`，填写配置目录、状态目录、测试根、UID 和 GID。将 `NFM_IMAGE` 显式设为 `artifact.json` 中的 `image_tag`，本例为 `nfm-server:0.3.3-build1-amd64`。打包时自动替换模板标签，直接使用源码模板也要核对这个值。
- 配置目录整体只读挂载到容器，支持宿主编辑器原子替换配置文件后的重新载入。
- 首次使用一个并行作业、256 MiB 容器内存候选上限、192 MiB Go 软内存候选值、Go 并行度 1 及 CPU 权重 256，按 NAS 实测调整。
- 默认端口绑定 NAS 本机地址。局域网直连时填写 NAS 的实际 LAN 地址，HTTPS 可复用已有反向代理。

以下使用群晖单层配置示范。其他部署要替换基础文件，并在每条命令中按原顺序提供全部 `-f` 参数。先确认 `config --images` 显示正确标签。

```sh
docker compose -f compose.nas-web.yaml config --quiet
docker compose -f compose.nas-web.yaml config --images
docker compose -f compose.nas-web.yaml up -d --no-deps nfm-server
docker compose -f compose.nas-web.yaml ps nfm-server
```

容器以只读根文件系统和显式数据挂载运行。服务工作数据写入状态卷、授权文件根及其任务临时区。

DS920+ 的本次 DSM 7.2.1／Docker 24.0.2 宿主支持内存限制、CPU shares 和 cpuset，CFS period／quota 未启用。默认 Compose 使用相对 CPU 权重及 Go 执行并行度，Go 并行度表示同时执行 Go 代码的预算，实际容器 CPU 消耗按运行结果计量。

本次 NAS 新建目录会继承群晖 ACL，`mkdir` 的初始模式会显示为 `777`。部署前为新服务配置／状态目录确认私有权限，调整已有目录权限时先核对目标与授权。

服务刚创建的私有任务目录会通过目录句柄设置 `0700` 后核验，再写入任务数据。已有私有区的权限不符合要求时返回 `private_directory_permissions`，由管理员核对来源、任务及目录内容后处理。

## 5. 首轮验收顺序

1. `/healthz` 检查进程，`/readyz` 检查数据库，核对版本和构建修订。
2. 使用应用 Key 请求能力及根列表，核对实际执行模式和授权。
3. 用中文、空格及特殊字符文件验证列表、详情、完整下载与 Range。
4. 上传小文件，验证错误偏移、断点续写、重复完成、同名编号和取消。
5. 在专用根复制空目录及多级目录，核对原文件、目标内容和不覆盖。
6. 在专用根删除测试目录，验证取消、剩余恢复和任务结果。
7. 重启容器，核对排队任务、待核对任务及上传恢复。
8. 修改密钥／授权后重新载入，确认旧 Key 与已撤销权限的实际行为。

记录 NAS 型号、系统／Docker 版本、执行 UID／GID、真实权限、文件系统、耗时、CPU／内存和错误原因。较大文件和批量压力在小规模验证后进行。

## 6. 已知范围和恢复

- API 中心的应用授权、DSM 账号操作和 App 实际文件访问权限分开核对。新建根时请先在专用目录完成一次上传、提交和回读。
- 复制核验覆盖流长度、源版本、文件同步和目录结构，完整摘要回读按后续能力增加。
- 普通数据操作支持常规文件和目录，目录处理当前深度上限为 128，链接／特殊文件按对应原因返回。
- PUT 分片每次最多 8 MiB，提供实际长度，偏移从会话状态读取。新版 OA 表单单文件最多 64 MiB，还受业务规则、反代及 Server 限制。
- `completed` 表示提交核验完成，`cancelled` 表示上传停止，清理未知通过 `error_code=cleanup_result_unknown` 单独呈现。
- `needs_verification` 保留原任务和相关对象，核对后继续处理。查询记录缺失保持结果待确认语义。
- 删除失败或取消时，服务尝试排他恢复剩余对象。原路径已被复用时，保留任务临时区和原记录供管理员核对。
- 一个状态目录由一个服务进程持有，升级前保存配置、数据库及相关任务区，停止服务后复制完整状态卷可形成首轮离线备份。

从 0.3.2 构建 1 升级到 0.3.3 构建 1 后数据库版本为 28。按[备份与回退说明](backup-and-restore.md)保留旧版配置和冷备。

## 7. 从源码准备包

开发机使用 Go 1.27 系列及 Python 3。在仓库根目录执行。已包含经过校验的 Web 资源。若改动过前端，先在 `web/` 执行 `npm ci`、`npm test` 和 `npm run build`，再回仓库根目录。

```sh
go test -race ./...
go vet ./...
python3 scripts/package.py --arch amd64
```

打包工具使用绑定输入摘要的源码快照，记录工具链、来源修订、二进制和镜像摘要。相同二进制输入可复用已核验成品，文档和配置重新入包。Docker 镜像格式检查和实际 NAS 容器运行分别记账。

本例输出到 `output/releases/0.3.3/build1/linux-amd64/`。网页左上角显示服务版本与构建号。部署后用 `/readyz` 和 `artifact.json` 核实运行时修订。文档单独更新不会改变已部署的镜像。

## 卷级入口与监测设置

`volumes` 定义文件页的卷入口。每项用 `locations` 把已有授权根放到它在卷内的相对路径，原根 ID 供文件操作、分享和监测使用。已将卷根作为授权根的部署可用空路径直接浏览整卷。群晖按 SMB 共享分配权限时，在对应卷下登记这些共享的实际相对位置。卷入口通过已登录账号的列表权限筛选。

```json
{
  "volumes": [
    {"id": "volume1", "label": "/volume1", "locations": [
      {"root_id": "teaching", "path": "教学部"}
    ]}
  ],
  "administration": {
    "users": ["<授权的 NAS 管理账号>"],
    "monitor_mounts": [
      {"id": "teaching", "root_id": "teaching", "path": "/srv/nfm-monitor/teaching"}
    ]
  }
}
```

在「设置 → 存储挂载」选择浏览位置，再在「设置 → 目录增强」按目录配置递归任务、上传代收尾和媒体增强。新增本地绑定时需要同步挂载并重建服务。权限开关和绑定范围见[使用流程](storage-watches.md#使用流程)。压缩筛选和自动派发另在「设置 → 媒体处理」配置，首次联调建议使用手动任务。

## 内网和外网访问

选择实际可达的 HTTPS 地址并保留反向代理子路径。默认 Compose 绑定本机，外部访问需另行配置反代、证书、DNS 及防火墙。浏览器与小程序的取件地址取自 `public_url`，应在外网检查实际地址和证书。OA 直传还需核对跨域预检、分片体积、超时及 Range。代理日志不要记录密钥、直传凭据或含票路径。

## 当前验收入口

使用本次部署的 HTTPS 入口和专用测试目录。旧版本安装示例中的测试共享无需创建或恢复。

- **目录与权限**　用管理员核对映射和增强范围。群晖可在发行目录运行 `sudo /usr/bin/python3 -I -B setup_watch_access.py --check` 只读检查。单项 API 根追加 `--api-root 实际授权根ID`。核对后再决定是否需要授权。
- **媒体**　手动派发样片，试播并核对回传位置。按[成品核查说明](0.3.3-server-handoff.md#核查成品)分别验证清理暂存、取消确认和删除测试成品。使用支持转图的节点单独验证 HEIC。
- **文件与分享**　复查原分享、撤销后的访问、图库进度和目录内刷新。为同一测试文件创建链接、改名后复查，避免用业务文件演练删除。
- **OA**　按[联调顺序](oa-integration-0.3.3.md#5-联调自测顺序)分别检查业务授权与文件访问。网页、小程序和真实 DSM 账号各自记录结果。
