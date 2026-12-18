# NFM Server 宿主机一致性备份与校验指南

> 适用版本：`0.2.6` 及后续维护窗口 · 脚本：`scripts/backup_restore.py` · 单元测试：`scripts/test_backup_restore.py`

本文档用于规范 DS920+（及其他 Linux 宿主机）在版本升级、配置变更或日常维护前对 NFM Server 执行**一致性快照备份与完整性校验**。

*(注：本阶段为任务 `08` 的轻量化前置交付，服务于 `0.2.6` 维护窗口与日常升级；跨 NAS 完整迁移演练及历史 Compose 叠加层收口安排在 `0.2.7`。)*

---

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

脚本自动调用 `docker inspect` 识别 `/var/lib/nfm/nfm.db`、`/etc/nfm/config.json`、`deployment.json` 以及全部 Compose 叠加层：

```bash
python3 scripts/backup_restore.py \
  --container nfm-server-web-preview-20261113-nfm-server-1 \
  --output-dir /volume1/nfm-backups/pre-0.2.6-$(date +%Y%m%d-%H%M%S)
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
  --output-dir /volume1/nfm-backups/cold-0.2.6-$(date +%Y%m%d-%H%M%S)
```

### 3. 校验备份包完整性（`--verify`）

```bash
python3 scripts/backup_restore.py \
  --verify /volume1/nfm-backups/pre-0.2.6-20261218-120000
```

`--verify` 会依次执行 4 项检查：

1. **口令与符号链接扫描**：确认目录内不含符号链接、不含 `secrets/` 或明文口令文件；
2. **`SHA256SUMS` 全量核对**：确认无缺失文件、无额外未登记文件、全部文件 SHA-256 一致；
3. **JSON 结构校验**：确认 `config.json`、`deployment.json`、`container-inspect.json`、`compose-layers.json`、`backup-manifest.json` 均可正常解析；
4. **SQLite 完整性校验**：以只读模式打开 `nfm.db` 并执行 `PRAGMA integrity_check`，确认返回 `ok`。

也可在备份目录内使用系统工具交叉验证哈希：

```bash
cd /volume1/nfm-backups/pre-0.2.6-20261218-120000 && sha256sum -c SHA256SUMS
```

---

## 三、最小回滚 / 还原步骤（维护窗口异常时）

若升级维护窗口中出现异常需要回滚到备份点，按以下顺序操作：

1. **校验目标备份包**：先运行 `python3 scripts/backup_restore.py --verify <BACKUP_DIR>`，确保返回 `"ok": true`。
2. **停止容器**：`docker stop -t 20 <container_name>`，确认容器已完全退出。
3. **清理残留 WAL 并还原数据库与配置**：
   - 将当前异常的 `nfm.db`（以及 `nfm.db-wal`、`nfm.db-shm`）移至临时故障留存目录；
   - 复制 `<BACKUP_DIR>/nfm.db` 到宿主机状态目录，并将属主与权限恢复为服务账号（如 `1471:100`、`0600`）；
   - 如配置有变更，同步还原 `<BACKUP_DIR>/config.json` 与 `<BACKUP_DIR>/deployment.json`（确认服务账号可读）；
   - 核对宿主机独立保管的 `/run/nfm-secrets` 口令挂载仍完整且权限为 `0400`。
4. **按原叠加层启动服务**：参照 `<BACKUP_DIR>/compose-layers.json` 中的 `layers` 顺序拉起服务（若需恢复旧镜像版本，先确认 `container-inspect.json` 中的原镜像标签/摘要）。
5. **健康与业务核验**：检查 `/readyz` 返回就绪，确认核心挂载目录、登录及分享链接恢复正常；若使用了重启助手，按部署说明重新 `--pin`。

---

## 四、本地单元测试

在仓库根目录执行：

```bash
python3 -m unittest discover -s scripts -p "test_backup_restore.py"
```
