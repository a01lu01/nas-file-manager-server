# NFM 服务账号与单条通用 ACL 迁移方案

> 日期：2026-12-17 · 状态：**主服务已切换至 1471:100，重启助手已重绑，OA 端到端测试待指定路径**

**结论先行**：采用 **路线 2 + 选项 1**。在群晖 DSM 新建专用非管理员本地账号 **`nfm-svc`**（仅属 `users` 组），将 Docker 容器运行身份从 `UID 1039 (WenHongyu) + GroupAdd 65589 (nfm-service)` 迁移为 `nfm-svc`，彻底删除 `nfm-service` 群组与 Compose `group_add` 叠加层；所有纳入 NFM 监听或 API 委托的业务目录只保留一条服务账号规则。助手新授权使用以下模板，本次 DSM 手动授权见现场调整。

```text
user:nfm-svc:allow:rwxp-Da-R-c--:fd--
```

管理员登录 NFM 网页后台与员工日常文件浏览仍继续使用各自的真实 NAS 账号（例如 `WenHongyu`），不受本次服务账号迁移影响。

---

## 本次现场调整

- 管理员手动创建 `nfm-svc` 并配置 DSM 共享读写。已核对 UID 1471、主组 100，仅属 `users`。原组和 12 个共享根上的旧条目均已移除。以下现场基线留作迁移前对照。
- 12 个根各有一条 `user:nfm-svc:allow:rwxpdDaARWc--:fd--`。相对助手模板多出删除自身、写属性和写扩展属性。尊重管理员手动配置，助手只报告差异，不额外写入。
- 已停机核对私有备份和数据库副本，保留原上传意图。服务成品版本包含对象标识、体积、修改时间和模式位。4 个历史成品已按任务及尝试 ID 核对，大小和 SHA-256 全部一致，但切换前 4 个对象的 inode 均与库记录不符，文件权限为 `0700`，登记时为 `0600`。仅改属主或权限无法恢复原对象标识。此问题单独处理，保留数据库记录，不跳过版本检查。
- 此次只迁移配置、状态（含媒体成品）和临时空间、行政资料根下的 `.nfm-internal`，共 7 个私有目录和 9 个文件。核对过文件身份、字节摘要和修改时间。4 个成品仅更改属主后因旧用户继承规则变为 `000`，已在备份后将这 4 个私有文件设为 `0600`。新服务账号可读写，历史对象标识差异仍需单独处理。
- 当前容器为 `0.2.4` 构建 3，使用原镜像和端口，保留 17 层 Compose 和 20 个挂载。旧附加组层已移出活动配置。三个宿主脚本和重启绑定已归档更新，保留原控制功能。容器进程 UID/GID 为 `1471:100`，没有附加组。主服务健康，助手运行中，12 个共享 ACL 与切换前一致。
- 按管理员决定，4 个旧测试挂载暂时保留，停止沿用。未补写权限，未迁移 `identity-probe` 内任何私有目录，未改测试区配置或数据。待单独核对依赖后下线。后续测试路径由管理员重新指定。
- 人事课原上传意图已保留。此次未使用 OA 密钥，未在业务目录写测试文件，尚不能认定原分片上传 403 已通过端到端验证。下文描述最初的设计和迁移前基线，本节记录此次实际执行范围。

## 一、问题背景与 DS920+ 现场只读排查结论

2026-12-17 对公司 DS920+（`192.168.2.200`）线上实例执行只读核查，当前容器 `nfm-server-web-preview-20261113-nfm-server-1`（镜像 `nfm-server:0.2.4-build3-amd64`、`/readyz` 版本 `0.2.4` 构建 `3`、`c8f1db5`）及重启助手 `nfm-server-restart.service` 均处于健康运行状态，媒体机 `skyloong`（`192.168.2.120`）的 `nfm-media-worker.service` 为 `active`。针对 API 对接中出现的 `403` 问题，实测确认以下事实：

### 1. API 上传 403 的直接根因

当前挂载在 `/srv/nfm-watches/*` 下的全部 **12 个真实业务共享**（`rw=True`）——`公共资源部`、`教学部`、`临时空间`、`人事课`、`市场管理中心`、`视频媒体库`、`暑托存档`、`行政资料`、`学问管家`、`卓越活动归档`、`卓越文件存档`、`资讯课`——在 `synoacltool -get` 下均同时存在以下 **2 条** `nfm-service` 规则：

1. `group:nfm-service:allow:r-----a-R-c--:f-i- (level:0)` —— 仅子文件，**只读**（缺少文件写 `w` 与追加 `p`）。
2. `group:nfm-service:allow:rwxp-Da-R-c--:-d-- (level:0)` —— 仅目录，读写及删除子项。

API 分片上传在目录内创建临时文件后，新文件继承第一条仅子文件只读规则，导致后续分片重新打开写入直接被 DSM 拒绝并返回 `403`。

### 2. 脚本设计缺陷与检查盲区

- **权限升级只追加不替换**：[setup_watch_access.py](../scripts/setup_watch_access.py) 将规则拆分为目录规则（`SUBMIT` / `READ` / `LIST` / `ENTER`）与文件规则（`FILES` / `API_FILES`），仅在“高权限已存在时跳过低权限”，而在由低权限（`FILES`）升到高权限（`API_FILES`）时直接执行 `synoacltool -add`，导致低权限条目保留并引发冲突；遇多余条目 `t.extra` 时也仅打印提示而不阻断。
- **根目录探针盲区**：[apply_storage_watches.py](../scripts/apply_storage_watches.py) 的 `probe_access()` 仅对挂载根目录本身检查 `R_OK | X_OK` 与 `W_OK | X_OK`，未校验子文件继承权限（`f-i-`），导致脚本回报“12 处读写被拒 0 处”，实际文件分片续写仍报 `403`。
- **线上脚本版本未同步**：NAS `/usr/local/etc/nfm-restart/setup_watch_access.py` 仍为旧版，尚未包含构建 3 的 `--api-root` 支持。

### 3. `UID 1039` 真实身份核对

- `/etc/passwd` 中 `UID 1039` 为个人管理员账号 **`WenHongyu`**（`1039:100`，位于 `administrators:101` 组内）。
- 容器当前配置为 `User: 1039:100`、`GroupAdd: ['65589']`（`nfm-service:x:65589:`），容器进程仅依赖附加组 `65589` 访问业务目录，刻意未携带 `administrators`。
- **结论**：不应将全盘业务共享 ACL 直接赋给 `WenHongyu`（UID 1039），避免把后台服务权限与个人管理员账号混为一谈。

---

## 二、身份边界与三道权限关口

NFM Server 在架构上将“人访问”和“后台/外部程序访问”彻底分离（见 [sessions.go](../internal/server/sessions.go)、[settings.go](../internal/server/settings.go)、[volume_folders.go](../internal/server/volume_folders.go)、[server.go](../internal/server/server.go)）：

| 操作场景 | 底层通道 | 实际使用的账号权限 | 是否使用 `nfm-svc` |
| --- | --- | --- | --- |
| **Web 管理后台登录与设置** | NAS 会话 + `administration.users` 校验 | **管理员本人 NAS 账号**（如 `WenHongyu`） | **否**（`nfm-svc` 不加入 `administrators` 或 `administration.users`） |
| **Web / App 文件浏览、下载、普通上传、新建、复制、移动、删除** | `nas_smb`（持登录者凭据连 NAS 本地 SMB） | **登录人本人 NAS 账号**（你登录即 `WenHongyu`，员工登录即员工本人） | **否**（设置页的「存储挂载」仅提供目录入口，不借用容器权限越权） |
| **后台文件监听 / 媒体监听** | Docker 本地挂载（`/srv/nfm-watches/...`） | **`nfm-svc`**（容器进程 UID） | **是** |
| **App 上传代收尾** | Docker 可写本地挂载 | **`nfm-svc`** + 核对原上传者身份 | **是** |
| **API 中心应用密钥（如 OA）** | `delegated_local`（复用同范围本地挂载） | **应用密钥授权 + `nfm-svc`** 双重校验 | **是**（受 API 中心勾选权限与目录例外约束） |

### 写入控制的三道关口

一个纳入 NFM 的目录能否被 `nfm-svc` 写入，依次受三道独立关口控制：

1. **第一道（DSM 文件系统 ACL）**：NAS 宿主机共享/目录上赋予 `nfm-svc` 的基础权限。
2. **第二道（Docker 挂载模式）**：Compose 挂入容器的读写属性（只开媒体监听时为只读 `:ro`，启用代收尾时为读写 `:rw`）。
3. **第三道（NFM 业务与密钥授权）**：Web 开关与 API 中心为每把应用密钥配置的全局 `mount_policy` 与单目录 `overrides`。

---

## 三、方案对比与最终选型

### 1. 主体路线对比（已选定：路线 2）

| 对比项 | 路线 1：保留 `nfm-service` 空组 | **路线 2（已选定）：新建 `nfm-svc` 并删组** |
| --- | --- | --- |
| 权限主体 | 保留现有空组 `nfm-service (65589)` | DSM 新建非管理员本地账号 **`nfm-svc`**（仅属 `users:100`） |
| 容器配置 | 维持 `User: 1039:100` + `GroupAdd: ['65589']` | `User` 改为 `<新UID>:100`，**移除 `group_add` 叠加层** |
| 旧组处理 | 保留 `nfm-service` 群组 | 迁出后彻底移除旧规则并删除 `nfm-service` 群组 |
| 运维理解度 | 需解释“容器 UID 是 `WenHongyu`、实际靠附加组 `nfm-service` 干活” | 容器进程与 NAS 文件授权主体统一为 `nfm-svc`，彻底与个人账号解耦 |
| 切换成本 | 零停机、不动状态目录属主与重启绑定 | 需一次性短暂停机迁移私有目录属主、调整 Compose 层并重绑重启助手 |

### 2. 单条 ACL 档位对比（已选定：选项 1）

| 对比项 | **选项 1（已选定）：全盘唯一 1 种规则** | 选项 2：每目录仅 1 条，但分只读/读写两档 |
| --- | --- | --- |
| 规则形态 | 统一为 `user:nfm-svc:allow:rwxp-Da-R-c--:fd--` | 只读目录 `r-x---a-R-c--:fd--`；读写目录 `rwxp-Da-R-c--:fd--` |
| 权限升级处理 | 一次到位，无需再为只读升读写修改 NAS ACL | 升读写时由脚本执行 `synoacltool -replace` 原位替换，避免产生第二条 |
| 只读目录如何保护 | 由**第二道（Docker `:ro`）+ 第三道（NFM 授权）**阻断容器写入 | 在宿主机文件系统第一道关口也保持物理只读 |
| 维护复杂度 | **最低**：整台 NAS 只认这一条规则，网页切换代收尾或开放 OA 上传后不折腾 ACL | 需维护两档状态并在切换功能时重新授权 |

### 3. 安全边界

- **账号隔离**：`nfm-svc` 仅属于 `users (100)`，严禁加入 `administrators`，不加入 `config.json` 的 `administration.users`，在 DSM 中关闭其不需要的应用与访问入口，仅作为 Docker 运行身份使用。
- **单条规则最小边界**：`rwxp-Da-R-c--:fd--` 包含目录与子文件的读写、执行/遍历及删除子项（`D`），但**不包含删除目录自身（`d`）、更改权限（`C`）及接管所有权（`o`）**；保留既有业务目录上的 `deny` 规则与员工权限，不递归重写下级独立 ACL。
- **作用范围**：DSM 不支持且严禁对 `/volume1` 根目录整卷放权；授权严格按 NFM 明确挂载的业务共享或独立子目录逐个写入，绝不涉及系统目录、`docker` 根目录或 `homes`。

---

## 四、代码、脚本、测试与打包修改清单

经全仓库检索确认，**Go 服务端核心代码（`internal/`）与 API 契约无需改动**（不硬编码 `nfm-service` 或具体 ACL 掩码）。修改集中在宿主机脚本、测试、Compose 样例与少数前端文案：

### 1. 宿主机脚本与测试

| 文件 | 需要修改的内容 |
| --- | --- |
| [scripts/setup_watch_access.py](../scripts/setup_watch_access.py) | ① 移除 `GROUP = "nfm-service"`、`GROUP_TOOL`、`dedicated_group()`、`compose.nfm-access.json`（`group_add`）生成及加组重建分支；<br>② 从运行容器 `Config.User` 解析数字 UID 并反查 `/etc/passwd` 用户名，校验 UID > 0、账号存在且不属于 `administrators` 组，ACL 主体前缀改为 `user:<用户名>:`；<br>③ 合并 `SUBMIT` / `READ` / `LIST` / `ENTER` / `FILES` / `API_FILES` 拆分，按目录汇总监听与 `--api-root` 最高需求，统一产出唯一 1 条 `rwxp-Da-R-c--:fd--`（针对“仅穿越上级目录”若仍保留 `media_directory` 子路径场景需单独保留 `LIST`/`ENTER` 或统一按绑定根处理）；<br>④ 检测到同一目录存在旧版多条规则、低权限单条或 `group:nfm-service` 残留时：同主体兼容升级改用 `synoacltool -replace` 原位替换（`Target.undo()` 对称回滚），发现同主体多条规则、旧 `nfm-service` 残留或父级继承冲突时在 `--check` 中明确报错阻断，不再静默追加第二条。 |
| [scripts/nfm_restart_agent.py](../scripts/nfm_restart_agent.py) | ① 调整 `AccessAdjustment.prepare()`，去掉 `dedicated_group()` 与 `GroupAdd` 校验，改为按运行容器 UID 解析服务账号并复用单条 `user:<账号>` 授权模型；<br>② 更新 `--allow-watch-access` 帮助说明（移除服务组表述）；<br>③ `deployment()` 与 `control.sock` 鉴权原本已动态读取容器 `User`，重新 `--pin` 后自动适配新 UID。 |
| [scripts/apply_storage_watches.py](../scripts/apply_storage_watches.py) | `probe_access()` 已按容器真实 `Uid`/`Gid`/`Groups` 检验；可选补充对子文件写入继承或单条 `fd--` 状态的说明，减少“根目录可写但文件 403”的误判。 |
| [scripts/test_setup_watch_access.py](../scripts/test_setup_watch_access.py) | 同步更新单元测试：覆盖数字 UID 反查账号、拒绝 `administrators` 组账号、单条 `fd--` 规则生成、`-replace` 原位替换与回滚、禁止生成第二条以及检测旧 `nfm-service` 残留。 |
| [scripts/test_nfm_restart_agent.py](../scripts/test_nfm_restart_agent.py) | 更新 `AccessAdjustment` 与 `deployment()` 测试用例，移除 `GroupAdd` 依赖，验证非管理员服务账号与单条 ACL 校验。 |
| [compose.watch-access.example.yaml](../compose.watch-access.example.yaml) 与 [scripts/package.py](../scripts/package.py) | 废弃 `NFM_WATCH_GID` / `group_add` 叠加模板（可从发行包清单移除或标注废弃）。 |

### 2. 前端三语文案（可选，随下次构建生效）

> 仅修改宿主机脚本无需重打 Docker 镜像；若需界面术语彻底一致，可在下一次出包时一并调整。

- [web/src/i18n.ts](../web/src/i18n.ts) 中把以下 3 组文案里的“服务组 / service group / 服務群組”统一为“服务账号 / service account / 服務帳戶”（与同文件中既有的 `watchReadDenied`、`watchWriteDenied` 及 `api-center-messages.ts` 保持一致）：
  - `watchGrantNote`
  - `watchManualGrant`
  - `watchChildDenied`

---

## 五、README 与搭建说明文档修改清单

| 类别 | 文件 | 修改要点 |
| --- | --- | --- |
| **活跃说明（须同步更新）** | [README.md](../README.md) | 将宿主机助手的“服务组权限”表述改为“服务账号单条目录权限”。 |
| **活跃说明（须同步更新）** | [docs/synology-access.md](synology-access.md) | 全面简化：删除 `nfm-service` 空组、`group_add` 及 `--api-root` 叠加 `API_FILES` 的说明；改为“新建非管理员账号 `nfm-svc` → 填入 `NFM_UID`/`NFM_GID` → 每目录唯一 1 条 `user:nfm-svc:allow:rwxp-Da-R-c--:fd--`”；明确区分服务账号与网页登录管理员账号。 |
| **活跃说明（须同步更新）** | [docs/storage-watches.md](storage-watches.md) | 移除专用组、`compose.watch-access.example.yaml`、`NFM_WATCH_GID` 及双规则相关表述，统一为服务账号单条权限。 |
| **活跃说明（须同步更新）** | [docs/0.2.4-api-center.md](0.2.4-api-center.md) | 说明复用业务挂载开通 API 上传时与监听共用同 1 条 `fd--` 规则，不再叠写第二条规则或引发低权限覆盖 403。 |
| **活跃说明（须同步更新）** | [docs/deployment.md](deployment.md) | 补充“专用非管理员服务账号 `nfm-svc`”建号、私有目录属主与 `--check` 核对步骤。 |
| **历史归档（保持原样）** | [docs/implementation-record.md](implementation-record.md)、[docs/server-build8.md](archive/server-build8.md)、[docs/0.2.2-media.md](0.2.2-media.md)、[docs/0.2.3-watch-plan.md](0.2.3-watch-plan.md) | 保留历史验收原始记录不回改；待线上迁移实际完成验收后，仅在 `implementation-record.md` 末尾追加一条新记录。 |

---

## 六、流程与逻辑梳理

### A. 改造完成后的全新部署标准流程

1. **DSM 建号（一次性）**：创建专用非管理员本地账号 `nfm-svc`（仅属 `users`，不入 `administrators`），记录 `id nfm-svc` 的数字 UID 和 GID `100`。
2. **准备部署目录**：将 `config/`（`config.json` 权限 `0600`）、`state/`（`0700`）及媒体成品私有目录属主设为 `nfm-svc:users`；`.env` 填入 `NFM_UID=<新UID>`、`NFM_GID=100`；`config.json` 的 `administration.users` 填入真实管理员账号（如 `WenHongyu`）。
3. **启动并绑定重启助手**：启动 NFM Server，安装 `/usr/local/etc/nfm-restart/` 脚本并执行 `--pin` 绑定，启用 `nfm-server-restart.service`。
4. **添加挂载与统一授权**：
   - 管理员用本人账号登录管理页，添加存储挂载并配置监听目录；
   - 运行新版 `setup_watch_access.py`（或网页一键授权），对选定业务目录写入唯一 1 条 `user:nfm-svc:allow:rwxp-Da-R-c--:fd--`；
   - 后续在 API 中心将挂载开放给 OA（列目录/读取/上传/复制/移动/删除/分享）时，底层 ACL 无需再次补权，不再产生第二条规则。

### B. 现有 DS920+ 平滑迁移步骤（严格按序执行）

> **核心原则：先加新权、再切容器与属主、验证通过后再删旧组。**

1. **准备与备份（不停机）**
   - 在 DSM 创建新非管理员账号 `nfm-svc`（仅属 `users:100`），记录新 UID。
   - 确认当前无活动文件作业、无正在进行的上传、无有效媒体租约。
   - 备份：12 个业务共享当前 ACL 快照、`config/`、`state/`（SQLite 及签名密钥）、媒体成品目录、当前 Compose 覆盖层清单及 `/usr/local/etc/nfm-restart/deployment.json`。
2. **先写入 `nfm-svc` 单条 ACL（旧组暂保留）**
   - 为 12 个业务共享写入单条 `user:nfm-svc:allow:rwxp-Da-R-c--:fd--`，核对无 `deny` 冲突或共享级只读拦路。
3. **停服务并迁移私有目录属主**
   - 停止 `nfm-server-restart.service` 与 NFM 容器 `nfm-server-web-preview-20261113-nfm-server-1`。
   - 将所有容器私有目录及其内部文件（按 `0700` / `0600`）变更属主为 `<新UID>:100`：
     - `/etc/nfm` 对应的宿主 `config/` 目录及 `config.json`
     - `/var/lib/nfm` 对应的宿主 `state/` 目录及 `nfm.db`、`-wal`、`-shm`、锁文件等
     - 媒体成品私有目录（`media_outputs`）及其全部成品文件
     - 业务共享内若存在未清理的 `.nfm-internal` 私有任务目录，一并核对属主
4. **切换容器 `user` 并移除 `group_add` 层**
   - 保留现有全部基础 Compose 层、版本覆盖层与动态监听挂载层（`compose.nfm-watches.json`），**仅移除** `backups/nfm-service-access-xjw8tl6u/compose.service-access.json`（含 `group_add: ['65589']`），并将服务 `user` 改为 `<新UID>:100`（不直接执行普通 `docker compose down/up` 覆盖原部署）。
   - 启动并检查容器：`User` 为 `<新UID>:100`、`GroupAdd` 为空、`Health` 为 `healthy`、`/readyz` 返回 `ok`。
5. **升级并重绑重启助手**
   - 将新版 `setup_watch_access.py`、`nfm_restart_agent.py` 及配套 `apply_storage_watches.py` 同步到 `/usr/local/etc/nfm-restart/`。
   - 备份旧 `deployment.json` 后执行 `--pin`，生成匹配新 UID 与新 Compose 层链的绑定记录（`control.sock` 将自动 `chown` 给新 UID），重启 `nfm-server-restart.service` 并确认 `active`。
6. **验收通过后清理旧 `nfm-service` 组**
   - 逐项完成下方验收清单后再清理：
     - 从 12 个业务共享逐一移除旧的 2 条 `group:nfm-service:...` ACL 条目；
     - 确认系统无其他依赖后执行 `synogroup --del nfm-service` 删除 `nfm-service` 群组；
     - 再次运行新版 `setup_watch_access.py --check` 复查。

### C. 迁移必须注意的 4 个关键防坑点

1. **服务端严格校验 `os.Geteuid()` 属主**：[media_outputs.go](../internal/server/media_outputs.go) 与 [media_storage.go](../internal/server/media_storage.go) 均要求目录/文件属主严格等于当前进程 `os.Geteuid()` 且权限为 `0700` / `0600`。迁移遗漏 `media_outputs` 或 `state/` 属主会导致媒体回读、任务写库直接失败。
2. **4 个历史测试挂载与子目录独立继承**：当前容器还保留 `/volume1/docker/nfm-server-dev-20261113/files/` 下的 4 个历史测试挂载（`identity-probe`、`recording-acceptance-20261124/原片`、`recording-acceptance-20261124/成品`、`w05-acceptance-20261121`，原属主为 `WenHongyu`）。迁移时需提前决定它们是否保留给 `nfm-svc` 并补齐访问权限；同时核对业务共享内是否存在关闭了 ACL 继承的子目录。
3. **保留现有多层 Compose 叠加链**：线上当前由 18 个 Compose 文件层层叠加（含 `compose.024-build3.json` 与 `compose.nfm-watches.json`）。切换时必须保留其余层并仅剔除 `compose.service-access.json`（及调整 `user`），避免丢失端口、动态监听挂载或状态卷配置。
4. **重启助手控制套接字属主**：旧 `deployment.json` 锁死了原 `user`、`service_groups` 与层列表摘要，不先停服务并重绑 `--pin` 会触发 `deployment_changed`，旧 `control.sock` 也会拒绝新 UID 连接。

### D. 迁移后验收清单

- [ ] `WenHongyu` 登录 `/nfm-dev/` 管理页正常，文件浏览（`nas_smb`）按本人权限工作。
- [x] `docker inspect` 显示 `User: 1471:100`、`GroupAdd` 为空、`Health: healthy`，`/readyz` 返回 `200`。
- [x] `nfm-server-restart.service` 为 `active`，绑定与现有容器一致，控制套接字由 UID 1471 持有且容器可见。
- [ ] 网页一键重启与配置保存的交互验收。
- [x] 12 个业务共享均只存在 **1 条** 服务账号可继承读写规则（本机使用管理员选定的 DSM 读写），无任何 `group:nfm-service` 残留；新版 `setup_watch_access.py --check` 全绿。
- [x] NFM 启动后收到受管媒体节点的首次心跳。
- [ ] 持续心跳及媒体机侧运行状态另行确认。
- [ ] 使用 OA 应用密钥在指定授权目录完成一次完整上传验证：**登记 → 两段分片续传 → 提交 → 回读**，确认 `403` 问题消除。
