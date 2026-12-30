# NFM 监听目录登记性能优化方案

> 日期：2026-12-17 · 状态：**已定稿，待 Codex 按本文实施**

**执行目标**：针对 DS920+（4 核 CPU、HDD、btrfs、Linux 4.4.302+）上约 78,711 个 `inotify` 监听目录重启登记耗时过长的问题，在不改变非 root 容器安全边界、不引入第三方依赖、不依赖 Linux 5.1+ `fanotify` 的前提下，按本文规定的**单一明确目标值**完成两项改造：
1. **Docker 硬件与 Go 运行时参数调整**（`GOMAXPROCS=2`、`cpu_shares=512`、`mem_limit=512m`、`GOMEMLIMIT=384MiB`）；
2. **`internal/files/` 与 `internal/monitor/` 四项代码优化**（消除 $O(D^2)$ 重复路径查找、`watch_index_v2` 的目录 `mtime` 剪枝、浅层与热目录优先恢复、Linux `Getdents` 零分配目录过滤与定值节流）。

---

## 一、瓶颈定位（基于源码实证）

对照 [walker.go](../internal/monitor/walker.go)、[controller.go](../internal/monitor/controller.go)、[recovery.go](../internal/monitor/recovery.go) 与 [root.go](../internal/files/root.go)，当前启动登记慢主要由以下四个瓶颈叠加引起：

1. **$O(D^2)$ 重复路径逐级检查**：[walker.go](../internal/monitor/walker.go#L77-L94) 的 `openChecked` 每次打开目录都先调用 `root.Check(name)`（内部 `checkPath` 对每一级路径分量依次 `Lstat`），随后 [controller.go](../internal/monitor/controller.go#L335) 的 `addWatch` 又调用 `m.stat(name)` 再执行一遍完整 `checkPath(name)` 与 `Lstat`。深层目录仅登记单个目录就会触发数十次内核路径遍历。
2. **重启恢复后的双倍全盘 `ReadDir`**：[controller.go](../internal/monitor/controller.go#L188-L189) 在调用 `restoreIndex(ctx)` 恢复 `m.seed` 后，仍启动 `startWalk(&m.registration, ".")` 从根遍历全部目录；虽然跳过重复 `inotify_add_watch`，但仍对全量 78,711 个目录重做 `open + fstat + ReadDir`，把目录内全部普通文件再读一遍。
3. **目录批大小过小且普通文件消耗预算**：[walker.go](../internal/monitor/walker.go#L111-L186) 固定 `ReadDir(32)`，且时间片 `budget=512` 按**普通文件与目录的总条目数**扣减；遇到含数千个文件的目录会跨多轮 tick 卡住进度。同时并发槽 `pool` 容量仅为 `2`，空闲 tick 间隔为 `15ms`，空闲单批时间片仅 `12ms`（最多 `128` 步），吞吐受限。
4. **字典序恢复导致热目录等待冷归档**：[recovery.go](../internal/monitor/recovery.go#L124) 按 `Name` 字典序落盘并恢复索引，靠前路径中的历史冷归档目录会阻塞后序共享顶层及近期活跃目录优先挂上 `watch`。

---

## 二、Docker 硬件与 Go 运行时资源调整（单一目标定值）

请严格按以下**唯一目标值**修改 [compose.nas-web.yaml](../compose.nas-web.yaml) 与 [compose.yaml](../compose.yaml) 的默认值，并在后续线上部署覆盖层中生效（不得取更低保守值）：

| 参数 / 环境变量 | 原默认值 | 目标定值 | 调整说明 |
| --- | --- | --- | --- |
| `NFM_GO_MAX_PROCS` / `GOMAXPROCS` | `1` | **`2`** | DS920+ 共 4 核，分配 2 核给 NFM 并行处理登记、HTTP 请求、SQLite 与 GC，保留 2 核给 DSM 与 SMB 服务 |
| `NFM_CPU_SHARES` / `cpu_shares` | `256` | **`512`** | 提高 CPU 争抢权重，减少后台任务并发时的登记停顿 |
| `NFM_MEMORY_LIMIT` / `mem_limit` | `256m` | **`512m`** | 避免 7.8 万目录映射、`watch_index` 序列化与 8 MiB 分片并发触发频繁 GC 或 OOM，同时保留足够宿主机页面缓存 |
| `NFM_GO_MEMORY_LIMIT` / `GOMEMLIMIT` | `192MiB` | **`384MiB`** | 固定为容器内存上限的 75%，保留 128 MiB 运行时栈与堆外缓冲 |

> **部署边界**：线上修改容器资源参数时，不得用普通 `docker compose down/up` 覆盖现有部署；必须保留既有 Compose 层链、动态监听挂载、`nfm-svc` 服务身份与 `restart: always` 策略，并先停用再重新 `--pin` 绑定后启动 `nfm-server-restart.service`。

---

## 三、代码优化实施方案（全部参数定死单一值）

### 优化 1：消除本地挂载的 $O(D^2)$ 重复路径检查

- **涉及文件**：[root.go](../internal/files/root.go)、[walker.go](../internal/monitor/walker.go)、[controller.go](../internal/monitor/controller.go)
- **实施细节**：
  1. 在 [root.go](../internal/files/root.go) 为本地文件根（`!r.Remote`）新增方法 `OpenDirectoryNoFollow(name string) (File, Info, error)`：
     - 先执行 `Path(name, false)` 校验路径格式（保留对 `.`、`..`、空段、`.nfm-internal` 等非法路径的拦截）；
     - 直接调用 `r.FS.OpenFile(name, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)`（依赖 Go `os.Root` 在内核按分量限制 `O_NOFOLLOW`，防止符号链接与根目录逃逸）；
     - 对已打开句柄调用一次 `file.Stat()`，校验 `info.IsDir()` 与 `r.sameDevice(info)`（禁止跨设备挂载点），失败则关闭句柄返回错误；
     - 取消此处逐级循环调用 `checkPath(name)`。
  2. 在 [walker.go](../internal/monitor/walker.go) 的 `openChecked` 中：当 `!root.Remote` 时调用 `root.OpenDirectoryNoFollow(name)`；保留远程 SMB 根的 `root.Check(name)` 路径不变。`openChecked` 返回 `files.File` 与 `files.Info`（直接携带 `Identity` 与 `ModifiedMS`/纳秒时间戳）。
  3. 在 [controller.go](../internal/monitor/controller.go) 的 `addWatch` 核对改名窗口时：当挂载为本地目录（`!root.Remote`）时，不再调用包含循环 `checkPath` 的 `m.stat(name)`，改为直接执行一次 `root.FS.Lstat(relative)` 并核对 `sameDevice(info)`、`info.IsDir()` 及 `identity(info) == identity`；仅对远程根保留原 `m.stat(name)` 路径。

---

### 优化 2：索引升级为 `watch_index_v2` 并实现目录 `mtime` 剪枝

- **涉及文件**：[recovery.go](../internal/monitor/recovery.go)、[walker.go](../internal/monitor/walker.go)、[controller.go](../internal/monitor/controller.go)
- **数据结构定义**：
  - 存储键名：`watch_index_v2/<RootID>`。
  - `checkpointLimit`：固定 `16 << 20`（`16 MiB`）。
  - 索引有效期：固定 `30` 天（`30 * 24 * time.Hour`）。
  - `checkpointEntry` 结构体字段：
    - `Name string`
    - `Identity string`
    - `ModTimeNS int64`（目录的 `ModTime().UnixNano()`）
    - `Children int`（该目录下直接子目录数量）
  - `watchedDirectory` 增加字段 `modTimeNS int64`。
- **精确执行逻辑**：
  1. **兼容读取**：`restoreIndex(ctx)` 优先读取 `watch_index_v2/<RootID>`；若不存在，则尝试回退读取旧键 `watch_index_v1/<RootID>`（读取 `v1` 时记为 `needsFullWalk = true`，保留旧条目用于优先恢复 watch，但仍走完整遍历补全 `ModTimeNS` 并在完成后落盘为 `watch_index_v2/<RootID>`）。
  2. **剪枝判定条件**：仅当同时满足 `v2` 索引解析校验通过、`!m.hardGap`、索引内覆盖全部已启用的 `watchMount` 根前缀且 `Scope == m.indexScope()` 时，进入增量恢复模式（不执行全盘 `startWalk(&m.registration, ".")`）。
  3. **增量恢复（`restoreOne()`）**：
     - 打开 `e.Name` 并校验 `Identity`：
     - **情况 A（目录存在且 `Identity == e.Identity`）**：先调用 `m.addWatch` 挂上监听；随后比对实时 `info.ModTime().UnixNano()` 与 `e.ModTimeNS`：
       - 若两者严格相等：认为停机期间该目录直属子项未发生增删改名，**直接跳过 `ReadDir`**，不将该目录加入 `m.registration` 扫描队列；
       - 若不相等：将该目录加入 `m.registration` 队列（只扫描这一个变化过的目录及其新发现的子目录，不重扫已验证未变的同级目录）。
     - **情况 B（目录不存在或 `Identity != e.Identity`）**：说明停机期间目录被删除或被替换，将其直接父目录（`path.Dir(e.Name)`，根下则 `.`）加入 `m.registration` 队列做局部补扫。
  4. **安全回退**：遇到以下任一情况，立即回退为全量 `startWalk(&m.registration, ".")` 遍历：无有效 `v2` 索引、索引 JSON 损坏或超限、`m.hardGap == true`、配置修订/挂载范围变化（`Scope` 不匹配），或任一已启用 `watchMount` 根未包含在索引中。
  5. **落盘条件**：`saveIndex` 在登记结束或停机前将当前 `m.watches` 写入 `watch_index_v2/<RootID>`；运行期通过 `inotify` 收到直属子目录创建/删除/改名事件时更新对应父目录的 `modTimeNS` 与 `indexDirty = true`，确保热目录变化后索引持续有效。

---

### 优化 3：浅层与热目录优先恢复顺序

- **涉及文件**：[recovery.go](../internal/monitor/recovery.go)
- **精确排序规则**：无论是 `saveIndex` 落盘前排序还是 `restoreIndex` 装载 `m.seed` 前排序，统一按以下三级确定性规则排序：
  1. **浅层目录优先**：计算路径深度 `depth`（`.` 为 `0`，不含 `/` 的一级子目录为 `1`，含 1 个 `/` 的二级子目录为 `2`，以此类推）。所有 `depth <= 2` 的目录严格排在 `depth > 2` 之前，且内部按 `depth` 升序；
  2. **热目录优先**：对于其余目录（`depth > 2`），按 `ModTimeNS` **降序**排列（最近修改过的目录最先恢复）；
  3. **确定性兜底**：同级别按 `Name` 字典序升序排列。

---

### 优化 4：Linux `Getdents` 零分配目录过滤与定值节流参数

- **涉及文件**：[controller.go](../internal/monitor/controller.go)、[walker.go](../internal/monitor/walker.go)、[recovery.go](../internal/monitor/recovery.go)，并新增平台文件 `internal/monitor/readdir_linux.go`（`//go:build linux`）与 `internal/monitor/readdir_other.go`（`//go:build !linux`）。
- **Linux `Getdents` 目录过滤**：
  1. 在登记模式（`scan == false`）且挂载为本地根（`!root.Remote`）时，`directoryWalk` 不再调用构造完整 `[]fs.DirEntry` 的 `ReadDir`，改为调用 `readSubdirs(walkBuf, file)`（Linux 下通过 `unix.Getdents(int(fd), walkBuf)` 读取原始目录项）。
  2. 遍历 `linux_dirent64` 记录：
     - 跳过 `.`、`..`、符号链接（`d_type == unix.DT_LNK`）、普通文件（`d_type == unix.DT_REG`）及非目录类型；
     - 仅保留 `d_type == unix.DT_DIR`，当遇到少数文件系统返回的 `d_type == unix.DT_UNKNOWN` 时回退调用 `root.FS.Lstat(path.Join(current, name))` 判定是否为真实目录（且非符号链接）；
     - 保留 `observablePath` 对 `@eaDir`、`#recycle`、`.nfm-internal` 的过滤规则。
  3. 仅提取子目录名后才计入条目推进，彻底消除含海量照片/文档的目录因构造并丢弃大量 `fs.DirEntry` 带来的堆分配与预算空耗。
  4. 非 Linux 平台（`readdir_other.go`）及补差扫描模式（`scan == true`，需发现普通文件补缺口）继续沿用原有 `ReadDir` 逻辑。
- **节流与批处理参数定值表**（Codex 必须严格采用下表定值，不得自行改小）：

| 参数位置 | 原值 | 目标定值 | 说明 |
| --- | --- | --- | --- |
| [controller.go](../internal/monitor/controller.go#L140) 全局并发槽 `pool` 容量 | `2` | **`3`** | 与 `GOMAXPROCS=2` 及 HDD 随机寻道甜点匹配 |
| [recovery.go](../internal/monitor/recovery.go#L60) 空闲登记 `interval()` | `15ms` | **`10ms`** | 加快空闲期间登记轮转节奏 |
| [recovery.go](../internal/monitor/recovery.go#L62) 让路状态 `interval()` | `100ms` | **`100ms`** | 保持不变：有前台负载、事件积压或存储等待时立刻让路 |
| [recovery.go](../internal/monitor/recovery.go#L57) `SaveWaitUS` 让路阈值 | `150000` | **`150000`** | 保持不变（单位：微秒） |
| [walker.go](../internal/monitor/walker.go#L122) 空闲单批时间片 `span` | `12ms` | **`35ms`** | 减少协程频繁切换与锁开销 |
| [walker.go](../internal/monitor/walker.go#L121) 空闲单批最大步数 `steps` | `128` | **`256`** | 匹配增大的时间片，避免提前退出批次 |
| [walker.go](../internal/monitor/walker.go#L111) 让路单批时间片 `span` | `5ms` | **`5ms`** | 保持不变，保障前台浏览/播放优先 |
| [walker.go](../internal/monitor/walker.go#L186) `ReadDir` 批大小 | `32` | **`256`** | 用于 `scan == true` 补查及非 Linux 路径 |
| [walker.go](../internal/monitor/walker.go#L126) 单批条目预算 `budget` | `512` | **`4096`** | 配合 `Getdents` 过滤，防止大目录卡顿 |
| `internal/monitor/readdir_linux.go` `Getdents` 缓冲大小 | 无 | **`65536`** | 固定 `64 KiB`（`64 << 10`），挂在 `directoryWalk` 上复用，不逐目录重新分配 |

---

## 四、实施顺序与安全约束

1. **实施顺序**：
   - 第 1 步：更新 [compose.nas-web.yaml](../compose.nas-web.yaml) 与 [compose.yaml](../compose.yaml) 的 4 个资源默认定值；
   - 第 2 步：在 [root.go](../internal/files/root.go) 实现并单测 `OpenDirectoryNoFollow`（含符号链接拒绝、跨设备拒绝、非法保留路径拒绝）；
   - 第 3 步：在 [recovery.go](../internal/monitor/recovery.go)、[walker.go](../internal/monitor/walker.go)、[controller.go](../internal/monitor/controller.go) 与新增 `readdir_linux.go` / `readdir_other.go` 中落地 `watch_index_v2`、增量 `mtime` 剪枝、三级优先级排序与定值节流参数；
   - 第 4 步：补齐定向回归测试与本地基准测试，运行全量静态检查与竞态测试；
   - 第 5 步：出 Linux `amd64` 镜像并在公司 DS920+ 空闲窗口升级部署（同步重绑 `nfm-server-restart.service`）。
2. **安全与代码约束**：
   - 保留工作区所有既有未提交改动，不做无关文件重构或格式化；
   - 不引入任何新的第三方 Go 依赖；
   - 严禁放宽 `O_NOFOLLOW`、`sameDevice`、`.nfm-internal` / `@eaDir` / `#recycle` 过滤、非 root 运行身份（`nfm-svc`）或 `cap_drop: [ALL]`；
   - 保留 [server.go](../internal/server/server.go#L464-L467) 既有的前台请求让路行为。

---

## 五、验证与量化验收标准

### 1. 本机自动验证（修改完成后必须全通过）

- 执行全量测试与静态检查：
  ```sh
  rtk proxy go test -race ./...
  rtk proxy go vet ./...
  ```
- 既有核心回归必须全部通过，包括但不限于 [recovery_test.go](../internal/monitor/recovery_test.go) 中的 `TestWarmIndexReopensAndVerifies`、`TestPausedScanOutlivesRestart`、`TestPressureYieldsRegistration`、`TestLongOpenWritersDoNotThrottleIdleRegistration`。
- 新增以下 **5 项定向测试**：
  1. **热重启零 `ReadDir` 剪枝**：`watch_index_v2` 命中且目录 `mtime` 未变时，只执行打开与挂 watch，子目录不再被 `ReadDir`；
  2. **停机期间局部变更补扫**：仅修改 1 个子目录的 `mtime`（增删子目录）或删除 1 个已索引目录，验证仅该受影响目录及其父目录被增量扫描，其余未变目录不重扫；
  3. **`v1` 索引兼容与损坏回退**：存在 `watch_index_v1` 或损坏 `watch_index_v2` 时不报错崩溃，安全回退为全量遍历并在完成后写回有效 `watch_index_v2`；
  4. **浅层与热目录排序**：混合深层旧目录、深层热目录与浅层目录时，验证 `seed` 严格按 `depth <= 2` 优先、其余按 `ModTimeNS` 降序恢复；
  5. **Linux `Getdents` 过滤与安全边界**：混合大量普通文件、子目录、软链接及 `@eaDir`/`#recycle`/`.nfm-internal` 时，仅普通真实子目录被登记，软链接与跨设备目录被拒绝。

### 2. 量化基准测试（本机 `go test -bench`）

在隔离临时目录构建固定规模夹具：**`10000` 个子目录（最大深度 `6` 级）+ `50000` 个普通文件**，分别运行优化前（旧路径）与优化后（新路径）基准对比并输出数据：
- **冷启动全量登记**：对比总耗时、`ReadDir`/syscall 次数与堆内存分配；
- **热重启增量登记（`99%` 目录未变、`1%` 目录发生子目录增删）**：实测 `ReadDir` / `Getdents` 目录扫描调用次数下降必须达到 **`90%` 以上**，并记录总耗时改善比例。

### 3. DS920+ 线上部署后验收（交由用户及现场实测确认）

- 确认容器 `User` 为 `nfm-svc`、`Health` 为 `healthy`、`GOMAXPROCS=2`、`mem_limit=512m`、`GOMEMLIMIT=384MiB`、`cpu_shares=512`，`nfm-server-restart.service` 为 `active`；
- 在业务挂载目录数不变的前提下，实测并对比优化前后 **第 1 次全量冷登记耗时** 与 **第 2 次容器重启（命中 `watch_index_v2`）登记耗时**，记录容器峰值内存（RSS）、目录监听覆盖数（对照 [storage-watches.md](storage-watches.md)）及网页浏览/视频播放前台流畅度。
