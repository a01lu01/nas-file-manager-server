# NFM Server 宿主机一致性备份与校验指南

> 源码脚本位于 `scripts/backup_restore.py`，发行包位于根目录。下文 `scripts/` 前缀用于源码目录，解压发行包后省略。使用 `--help` 核对实际支持的选项。

## 0.3.3 升级与回退

本次验证路径为 0.3.2 构建 1（SQLite 24）升级至 0.3.3 构建 1（SQLite 28）。本地已验证冷备还原并再次升级。群晖执行了升级，现场保留回退材料。[升级清单](0.3.3-server-handoff.md#升级前先确认)

- 维护窗口先暂停接单、上传和 OA 业务写入。保留原镜像、部署配置、各层挂载和重启助手绑定。停机时核对私有成品，按需传 `--media-outputs`。校验通过后再切换。
- 数据库包含上传状态、附件版本关系和临时授权记录。共享中的历史版本、上传临时区及业务文件须另行保护。热备不会将这些文件一并复制。
- 回退前先保存升级后的变更，并单独核对 DSM 上尚有效或待回收的授权。旧库无法处理新增授权的到期回收。还原旧库和匹配文件再启动旧镜像，核对链接、上传偏移和实际权限。

## 一、备份内容与一致性原理

每次执行备份会在指定的空目录内生成如下文件（目录权限 `0700`，文件权限 `0600`）：

| 文件 / 目录 | 说明 |
| --- | --- |
| `nfm.db` | 通过 Python 标准库 `sqlite3.Connection.backup()` 生成的一致性快照；在 WAL 模式下可安全执行在线热备（自动合并 `-wal` 中已提交事务），停机后可加 `--stopped` 执行冷备。 |
| `config.json` | 服务端主配置副本（备份时自动校验 JSON 语法合法）。 |
| `deployment.json` | 部署元信息清单（存在时自动纳入，可选）。 |
| `container-inspect.json` | 目标容器的 `docker inspect` 快照（自动对环境变量中含 `PASS`/`SECRET`/`TOKEN`/`KEY`/`CREDENTIAL`/`AUTH`/`COOKIE` 的键值做 `<REDACTED>` 脱敏）。 |
| `compose-layers.json` 与 `compose-layers/` | 按启动顺序记录 Compose 项目目录、项目名、各叠加层源路径、体积、SHA-256 及归档副本。 |
| `backup-manifest.json` | 本次备份的时间（UTC）、主机名、热备/冷备模式、各项来源路径与口令排除策略记录。 |
| `SHA256SUMS` | 标准 `sha256sum` 格式校验清单，覆盖备份目录内除自身外的全部文件。 |

### 安全红线（明文口令严格隔离）

脚本内置强制排除策略，**严禁将任何明文口令目录或私钥文件纳入备份包**：

- 自动排除并拒绝任何位于 `/run/nfm-secrets`、`secrets/`、`.secrets/`、`nfm-secrets/` 下的路径；
- 拒绝后缀为 `.secret`、`.key`、`.pem`、`.p12`、`.pfx`、`.env` 或文件名包含口令/凭据关键词的文件；
- `--verify` 阶段也会反向扫描整个备份目录，若发现被误放的口令目录或敏感文件将直接判定校验失败。

> **运维提示**：DSM 管理账号口令文件、会话密钥等敏感凭据请由管理员独立离线保管，不要存放在普通备份包内。

---

## 二、常用命令示例

### 1. 按运行中容器自动发现并执行热备（推荐）

先将 `NFM_CONTAINER` 设为实际容器名。脚本自动调用 `docker inspect` 识别 `/var/lib/nfm/nfm.db`、`/etc/nfm/config.json`、`deployment.json` 以及全部 Compose 叠加层：

```bash
python3 scripts/backup_restore.py \
  --container "$NFM_CONTAINER" \
  --output-dir /volume1/nfm-backups/pre-0.3.3-$(date +%Y%m%d-%H%M%S)
```

> 若部署启用了独立重启助手（例如 DS920+ 位于 `/usr/local/etc/nfm-restart/deployment.json`，与容器挂载目录分离），建议额外显式传入 `--deployment /usr/local/etc/nfm-restart/deployment.json` 一并归档。

### 2. 停机维护窗口执行冷备

容器停止后加上 `--stopped`（无非空 `-wal` 文件时使用 `immutable=1` 只读打开，避免在数据目录产生新的 root 属主 sidecar 文件）：

```bash
python3 scripts/backup_restore.py \
  --stopped \
  --db /path/to/state/nfm.db \
  --config /path/to/config/config.json \
  --deployment /path/to/deployment.json \
  --container-inspect /path/to/container-inspect.json \
  --compose-file /path/to/compose.yaml \
  --compose-file /path/to/compose.override.yaml \
  --output-dir /volume1/nfm-backups/cold-0.3.3-$(date +%Y%m%d-%H%M%S)
```

### 3. 校验备份包完整性（`--verify`）

```bash
python3 scripts/backup_restore.py \
  --verify /volume1/nfm-backups/pre-0.3.3-20261218-120000
```

`--verify` 会依次执行 4 项检查：

1. **口令与符号链接扫描**：确认目录内不含符号链接、不含 `secrets/` 或明文口令文件；
2. **`SHA256SUMS` 全量核对**：确认无缺失文件、无额外未登记文件、全部文件 SHA-256 一致；
3. **JSON 结构校验**：确认 `config.json`、`deployment.json`、`container-inspect.json`、`compose-layers.json`、`backup-manifest.json` 均可正常解析；
4. **SQLite 完整性校验**：以只读模式打开 `nfm.db` 并执行 `PRAGMA integrity_check`，确认返回 `ok`。

也可在备份目录内使用系统工具交叉验证哈希：

```bash
cd /volume1/nfm-backups/pre-0.3.3-20261218-120000 && sha256sum -c SHA256SUMS
```

---

## 三、最小回滚 / 还原步骤（维护窗口异常时）

若升级维护窗口中出现异常需要回滚到备份点，按以下顺序操作：

1. **校验目标备份包**：先运行 `python3 scripts/backup_restore.py --verify <BACKUP_DIR>`，确保返回 `"ok": true`。
2. **停止容器**：`docker stop -t 20 <container_name>`，确认容器已完全退出。
3. **清理残留 WAL 并还原数据库与配置**：
   - 将当前异常的 `nfm.db`（以及 `nfm.db-wal`、`nfm.db-shm`）移至临时故障留存目录；
   - 复制 `<BACKUP_DIR>/nfm.db` 到宿主机状态目录，并将属主与权限恢复为服务账号（如 `12001:100`、`0600`）；
   - 如配置有变更，同步还原 `<BACKUP_DIR>/config.json` 与 `<BACKUP_DIR>/deployment.json`（确认服务账号可读）；
   - 核对宿主机独立保管的 `/run/nfm-secrets` 口令挂载仍完整且权限为 `0400`。
4. **按原叠加层启动服务**：参照 `<BACKUP_DIR>/compose-layers.json` 中的 `layers` 顺序拉起服务（若需恢复旧镜像版本，先确认 `container-inspect.json` 中的原镜像标签/摘要）。
5. **健康与业务核验**：检查 `/readyz` 返回就绪，确认核心挂载目录、登录及分享链接恢复正常；若使用了重启助手，按部署说明重新 `--pin`。

---

## 四、0.2.7 停机备份私有成品并在新位置还原

发布包解压后，可直接运行根目录下的 `backup_restore.py`。从源码仓库运行时，路径为 `scripts/backup_restore.py`。0.2.7 构建 2 起支持使用群晖自带的 Python 3.8 还原私有成品。

1. 在原实例停机后，指向实际状态目录下的数据库及 `media-outputs`。脚本按数据库记录纳入私有成品，并对已写完的成品核对大小和原有摘要。文件目录、传输临时区和独立口令挂载按现有部署另行迁移。
2. 使用 `--restore-from` 解到一个尚未存在的目录。会校验备份清单，再生成 `config/config.json`、`state/nfm.db` 和已纳入的 `state/media-outputs`。数据库随备份保留实例 ID、分享签名密钥、任务和既有链接记录。
3. 用新 NAS 的服务身份获得这两个目录的用途权限，对照归档的挂载层重建业务目录及口令绑定。使用同一备份点的文件、数据库与私有成品。业务文件移动到不同文件系统后，核对旧链接绑定的对象身份。
4. 若还原了私有成品，先运行现有 `nfm-server repair-media-outputs -check -data <新状态目录>`；通过长度和摘要核对后，按该工具的 `-apply` 流程更新成品文件身份。身份核对完成后再启动实例。核对有效链接、已撤销链接、待核查成品和未完成任务，最后按新挂载重绑重启助手。 [Compose 收口说明](compose-compaction.md)

```sh
python3 backup_restore.py --stopped \
  --db /volume1/docker/nfm-server/state/nfm.db \
  --config /volume1/docker/nfm-server/config/config.json \
  --media-outputs /volume1/docker/nfm-server/state/media-outputs \
  --output-dir /volume1/nfm-backups/maintenance-copy

python3 backup_restore.py \
  --restore-from /volume1/nfm-backups/maintenance-copy \
  --output-dir /volume1/docker/nfm-server-restored
```

可选的 `--compose-file` 和 `--deployment` 继续用于归档原有叠加层和部署元信息。在线快照仍可用于数据库和配置备份，私有成品采用停机选项。

## 五、本地单元测试


在仓库根目录执行：

```bash
python3 -m unittest discover -s scripts -p "test_backup_restore.py"
```
