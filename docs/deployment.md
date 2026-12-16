# NFM Server 首轮 NAS 验收部署

## 全新部署与 OA 目录权限

先看[群晖部署与目录权限](synology-access.md)。发行包内的 `compose.nas-web.yaml` 供 NAS 账号网页和 App 使用。需要 OA 时叠加 `compose.api-root.example.yaml`，在 `config/config.json` 追加对应的 `delegated_local` 根。只使用委托文件 API 可直接选 `compose.yaml`。启动前先核对服务 UID/GID、配置目录只读、状态目录私有可写和数据目录可遍历。

用发行包内支持 `--api-root` 的助手核对已保存的监听目录及启用应用有文件权限的根。

```sh
sudo /usr/bin/python3 -I -B setup_watch_access.py --check
```

为 OA 补权限时使用 `--api-root 实际授权根ID`，不指定根的交互授权只处理监听目录。应用授权、Docker 绑定和 DSM 实际服务身份须同时允许。用新上传意图完成登记、分片续写、提交及回读，再交给业务系统。下方早期部署记录中的镜像名称和测试目录仅供参考，请以本次交付包的 `artifact.json`、`.env.example` 和实际文件名为准。

## NAS 账号网页预览

2026-11-13 新增独立预览配置 `configs/nas-web.example.json` 与 `compose.nas-web.yaml`。该 Compose 可单独启动，镜像变体为 `nas-web-preview`，映射普通 NAS 本地用户的签名 SMB 会话。网页及 API 支持统一 HTTPS 路径前缀。具体配置、会话行为和用户验收见 [NAS 网页预览说明](nas-user-web-preview.md)。

网页编译后执行 `scripts/package.py --variant nas-web-preview`，构建过程会核对网页源码、嵌入资源及 vendor 补丁摘要。预览产物保存在独立子目录，NAS 已运行基线及其摘要继续作为历史验收依据。

```sh
docker compose -f compose.nas-web.yaml config
docker compose -f compose.nas-web.yaml up -d
```

群晖继承 ACL 时，新建配置需要在设置服务 UID／GID 后通过文件描述符 `fchmod(0600)` 并读回核验，私有状态目录同样核验 `0700`。创建模式参数的实际效果已在临时容器中单独验证。

启用 HTTPS 路由前需确认新增配置及平滑重载。普通 NAS HTTP 上传按本人权限执行，受限上传的管理员代办、App 发现与接入在各自阶段继续开发。


当前版本为 `0.1.0-dev`，用于专用测试根验证。已实现基础 API、文件作业与 HTTP 上传，容器运行和真实 NAS 权限需在本轮部署中核对。完整范围与进度见实施记录。

## 1. 交付内容和执行身份

交付包包含 Docker 镜像归档、Compose、配置样例、API 文档、依赖许可证和 SHA-256。首个构建目标为 Linux amd64。

首批文件后端为 `delegated_local`，管理员为应用明确授予挂载根和操作能力，文件访问使用容器运行账号的实际操作系统权限。普通 NAS 用户认证、按用户 SMB／WebDAV 执行、App 上传代办与媒体节点专用通道按后续阶段接入。

接口返回 `identity_model=explicit_service_delegation` 和 `nas_user_authentication=false`。NAS ACL、共享限制、属主与组继承需要用测试账号实际核对。

## 2. NAS 上准备测试空间

1. 核对 NAS 架构与 Docker／Container Manager 版本。
2. 建立可丢弃的专用文件根，例如 `/volume1/nfm-test`。
3. 为配置和状态建立独立目录，例如 `/volume1/docker/nfm-server/config` 和 `/volume1/docker/nfm-server/state`。
4. 选择已获得测试根及状态目录权限的服务账号，登记 UID／GID。
5. 文件根与服务配置／状态分别映射，确认宿主实际目录关系。状态卷保存实例、任务与上传记录。

默认工作盘采用 HDD。NAS 侧保存原文件和服务状态，媒体端的 CPU／HDD 性能及可选 SSD 对照在独立媒体实施计划推进。

首次联调请记录 NAS 局域网地址或已有 SSH Host、测试根、配置／状态目录和服务 UID／GID。读取与破坏性用例均使用该专用根，实际权限及容器运行结果回填实施记录。

## 3. 导入镜像并登记密钥

先按交付摘要核对文件，再在 NAS 导入归档。

```sh
docker load -i nfm-server-0.1.0-dev-linux-amd64-image.tar
docker image inspect nfm-server:0.1.0-dev-amd64
docker run --rm nfm-server:0.1.0-dev-amd64 keygen oa
```

保存一次性显示的 `api_key`，将 `key_sha256` 填入配置。OA 密钥由应用后端保管，服务配置只保存摘要。管理员重新载入配置需要单独登记 `kind=administrator` 的主体及独立密钥。

部署包的外部 `.sha256` 校验整个压缩包，解压后的 `SHA256SUMS` 校验镜像、配置样例、接口文档及许可证。`artifact.json` 保存二进制与镜像归档摘要、源码修订和待验证项目。Docker 归档已通过独立格式核验，NAS 执行结果仍需在本机部署后确认。

## 4. 配置和启动

- 将 `config/config.example.json` 复制为 `config/config.json`，填写摘要与实际授权。
- 将 `.env.example` 复制为 `.env`，填写 NAS 上的配置目录、状态目录、测试根、UID 和 GID。
- 配置目录整体只读挂载到容器，支持宿主编辑器原子替换配置文件后的重新载入。
- 首次使用一个并行作业、256 MiB 容器内存候选上限、192 MiB Go 软内存候选值、Go 并行度 1 及 CPU 权重 256，按 NAS 实测调整。
- 默认端口绑定 NAS 本机地址。局域网直连时填写 NAS 的实际 LAN 地址，HTTPS 可复用已有反向代理。

```sh
docker compose config
docker compose up -d
docker compose ps
docker compose logs --tail 50 nfm-server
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

- 当前 API 使用显式服务授权，NAS 用户自动登录与组规则仍待 D01 真实后端验证。
- 复制核验覆盖流长度、源版本、文件同步和目录结构，完整摘要回读按后续能力增加。
- 普通数据操作支持常规文件和目录，目录处理当前深度上限为 128，链接／特殊文件按对应原因返回。
- 上传每个 HTTP 请求最多 8 MiB，并携带实际长度和正确偏移。实际偏移从状态接口读取。
- `completed` 表示提交核验完成，`cancelled` 表示上传停止，清理未知通过 `error_code=cleanup_result_unknown` 单独呈现。
- `needs_verification` 保留原任务和相关对象，核对后继续处理。查询记录缺失保持结果待确认语义。
- 删除失败或取消时，服务尝试排他恢复剩余对象。原路径已被复用时，保留任务临时区和原记录供管理员核对。
- 一个状态目录由一个服务进程持有，升级前保存配置、数据库及相关任务区，停止服务后复制完整状态卷可形成首轮离线备份。

管理页面、分享、统计、事件／图库、NAS 账号权限管理和媒体租约接口继续按分步计划推进。运行验证完成前记录为开发验收状态。

## 7. 从源码准备包

开发机使用 Go 1.27 系列及 Python 3，执行相关 Go 测试后生成静态 Linux 包。

```sh
go test -race ./...
go vet ./...
python3 scripts/package.py --arch amd64
```

打包工具使用绑定输入摘要的源码快照，记录工具链、来源修订、二进制和镜像摘要。相同二进制输入可复用已核验成品，文档和配置重新入包。Docker 镜像格式检查和实际 NAS 容器运行分别记账。

网页左上角在 NFM Server 名称下显示版本号，格式为 `v<服务版本>+<短构建修订>`。每次修改服务端或网页后，通过现有打包流程出包，短修订随实际编译输入自动更新。部署后可用 `/readyz` 或包内 `artifact.json` 查看完整修订。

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

管理员可在服务端「设置」选择卷入口、监听目录、录像文件名后缀、跨目录关联／自动换版规则、图库及自动派发。挂载由部署方明确提供，只读挂载到它实际对应的 NAS 共享目录。填写相对挂载的目录后才会注册监听。更改保存在服务状态库，服务重启时核对并采用更新。首次配置卷只开启按需浏览。

媒体自动派发复用监测根的 `automatic_media` 规则和已授权的媒体节点。显式使用 `dispatch: "manual"` 可关闭自动领取。开启 `dispatch: "automatic"` 后，支持该能力的 Worker 对已完成的同一源输入先评估，需要压缩时继续在同一任务中编码、回传及回读。早期配置省略 `dispatch` 时按原评估流程执行。


录像后缀与跨目录规则均作用于已登记录像关联的根。自动换版要求两个目录都在监听范围。停用监听时可在同次保存移除关联的自动换版规则。


## 当前验收入口

在公司内网打开现有 `/nfm-dev/` HTTPS 入口，用已获授权的 NAS 账号登录。部署切换后重新登录一次可恢复按账号访问的文件与分享。服务端文件页以 `/volume1` 展示已登记并有权限访问的目录，实际业务目录保留按需核对。

### 先测媒体链路

1. 打开「文件 → /volume1 → docker → nfm-server-dev-20261113 → files → identity-probe → read-write → 自动压缩验收」，找到 `自动压缩验收样片.mp4`。使用该文件的分享按钮创建原片链接，先在另一个标签页确认原片可以播放。
2. 打开「任务 → 媒体任务」，选择「NFM 测试目录」，点击刷新。找到同名任务并点击「试播成品」。核对画面、声音和进度拖动，再点「确认成品」。
3. 回到原文件的分享弹窗，选择「使用媒体机已核验的压缩成品」，点击「发布并分享」。重新打开第一步保存的链接，核对同一链接播放压缩版。源文件保留在原目录。
4. 用 NFM App 复测时，SMB 地址直接填写 `smb://<NAS 局域网地址>/docker/nfm-server-dev-20261113/files/identity-probe/read-write/自动压缩验收`。选择直接上传一段不同名称的短 MOV 或 MP4，建议用 60 FPS 的 SDR 视频且小于 128 MiB。传完后到任务页刷新，观察自动领取与成品状态。已满足压缩预设的片段可能显示跳过。

媒体机常驻进程以单任务 CPU 模式运行，使用 HDD 工作区。自动派发只在这一个验收子目录启用。HEIC／HEIF 转 JPEG 用同一部署中的独立工具配置和本地命令验证。[媒体机命令](../worker/README.md#heicheif-主照片转换)

### 再测网页管理

- 进入 `/volume1` 后浏览「教学部」和测试目录，点击面包屑回到卷入口。用真实账号核对各自可见范围。
- 在「文件监测」选择对应根，切换候选、目录变化和视频映射，按样片名称或目录筛选并导出 CSV。设置页显示卷、允许的监听挂载、换版规则与图库。保存设置后重启服务生效。
- 在「read-write → 图库验收」分享 `验收图片.png`，再分享该文件夹。在「分享」依次调整免登录、登记姓名、NAS 账号登录，并用无痕窗口打开同一链接检查页面与权限。可用手机和电脑各试一次。
- 管理员可在「API 中心」为「API 验收目录」创建临时应用，先只授予列目录与读取。核对应用可列出 `测试文件.txt`，轮换时旧密钥失效，停用后新密钥也失效。新密钥只在创建或轮换时展示。
