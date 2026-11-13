# 服务端技术选择与当前支持边界

记录日期为 2026-11-13，实施分支为 `codex/server-foundation`。起点提交为 `d966f6d`，开工时已有文档改动保留在工作区。

## 1. 运行与持久化

- 采用 Go 单进程 HTTP 服务及 SQLite，使用标准库路由、流式响应和配置解码。
- 当前开发工具链固定为 Go `1.27.4`，模块语言版本为 `1.27.0`，SQLite 驱动固定为 `modernc.org/sqlite v1.62.0`。依赖与校验和随 `go.mod`、`go.sum` 保存。
- SQLite 使用 WAL、FULL 同步和单连接串行写入，受理意图与关键结果持久确认。数据目录配置在本机持久卷，与授权文件根分开。
- 普通 API Key 校验使用内存配置与恒定时间摘要比较。密钥启停／重置通过管理员重新载入配置生效。
- HTTP 文件响应支持 Range、ETag 和源版本条件，持续读取跟随请求取消，密钥撤销在后续读取检查生效。

Go 文件访问使用绑定目录句柄的 `os.Root`，文件读取额外拒绝链接和特殊文件，根内跨文件系统对象按当前支持范围处理。[Go 下载](https://go.dev/dl/)、[os.Root 文档](https://pkg.go.dev/os#Root)、[SQLite WAL](https://www.sqlite.org/wal.html)、[SQLite 驱动](https://modernc.org/sqlite)

## 2. 首批执行身份

首批实现为管理员明确配置的 `delegated_local` 挂载根，操作受 API 根／能力授权及容器执行账号的实际文件权限共同约束。OA 使用独立 Key，媒体节点另用自己的 Key。

普通 App 的 NAS 身份核验与按用户 SMB／WebDAV 执行后端继续按 D01 验证。接口明确返回 `identity_model=explicit_service_delegation` 和 `nas_user_authentication=false`，部署记录单独登记真实 NAS 权限结果。

Worker 普通文件接口保持任务范围隔离，节点文件数据通过后续专用任务契约接入。媒体 Worker 由另一个对话实施，服务端维护版本化契约及模拟夹具。

## 3. 任务恢复

幂等键绑定主体与请求指纹，重复请求返回原任务。排队任务可在重启后继续领取，已运行的写任务进入 `needs_verification`，等待按对象和阶段核对。停止记录、部分结果和结果未知分别呈现。

服务端开发版本为 `0.1.0-dev`。本机已取得经官方 SHA-256 校验的 Go 工具链，Linux amd64 静态构建和 Docker 归档格式核验已通过。首个镜像已在 DS920+ 的 Docker 24.0.2／DSM 7.2.1 运行，真实 NAS 的后续结果维护在实施记录。当前 Mac 开发机没有 Docker 引擎。

## 4. 开发交付

- `scripts/package.py` 从绑定摘要的源码快照生成静态 ELF、Docker 可导入归档及完整部署包，保存来源修订、工具链、平台和 SHA-256。
- 相同输入复用已校验二进制，文档、配置及第三方许可证重新入包。镜像使用 `scratch`、单服务进程和显式数据卷。
- 默认容器用户为 `65532:65532`，实际 NAS 使用 Compose 指定已授权服务 UID／GID。单个状态目录由单个进程锁持有。
- DS920+ 本次宿主未启用 CFS quota，默认 Compose 使用 CPU shares、单作业和 `GOMAXPROCS` 预算，内存限制按宿主支持设置。
- NAS 可能为新建目录继承 ACL，服务仅对刚创建的私有目录通过句柄设置 `0700` 后核验。数据库以 `0600` 准备并检查常规文件，SQLite 新日志沿用私有权限。
- 第一目标为 DS920+ 对应的 Linux amd64。宿主支持范围以实际 NAS 结果登记，arm64 继续按对应平台验证。
- 第三方依赖许可证随镜像与部署包保存，项目自身发行许可在对外发布前单独确定。
