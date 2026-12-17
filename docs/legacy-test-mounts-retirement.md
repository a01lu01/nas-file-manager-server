# 旧测试区配置与挂载下线排查清单

> 排查日期：2026-12-17 · 状态：**已完成线上只读核查，待同事完成 OA 测试并由管理员确认部署窗口后执行下线**

**说明**：本清单对应 [0.2.5 开发计划](server-development-backlog.md) 第 04 项。已完成对公司 DS920+（`192.168.2.200`）容器 `nfm-server-web-preview-20261113-nfm-server-1` 的只读排查。既已下线的 `oa-pilot` 验收根不再重复处理；所有线上目录、测试文件与历史数据库记录在下线时继续保留，不执行删除。

---

## 一、待下线的 4 个旧测试挂载

| 根 ID | 宿主机路径 | 容器挂载路径 | 挂载权限 | 备注 |
| --- | --- | --- | --- | --- |
| `nas-test` | `/volume1/docker/nfm-server-dev-20261113/files/identity-probe` | `/srv/nfm-upload-delegation/nas-test` | `rw=True` | 原属主 `WenHongyu`，未向新服务账号 `nfm-svc` 补写权限 |
| `recording-pilot` | `/volume1/docker/nfm-server-dev-20261113/files/recording-acceptance-20261124/原片` | `/srv/nfm-recording-pilot/original` | `rw=False` | 历史录像验收原片目录 |
| `recording-pilot` | `/volume1/docker/nfm-server-dev-20261113/files/recording-acceptance-20261124/成品` | `/srv/nfm-recording-pilot/encoded` | `rw=False` | 历史录像验收成品目录 |
| `w05-sample` | `/volume1/docker/nfm-server-dev-20261113/files/w05-acceptance-20261121` | `/srv/nfm-w05-sample` | `rw=False` | W05 单视频分享历史样本目录 |

---

## 二、`config.json` 配置依赖（脱敏汇总）

只读检查 `/etc/nfm/config.json` 后确认，上述 3 个旧根标识在配置文件的以下段落仍有引用（下线时需整套清理，不能只删挂载不删配置，否则服务启动配置校验或目录打开会报错）：

| 配置段落 | 引用的旧根 ID | 现况摘要 |
| --- | --- | --- |
| `roots` | `nas-test`、`w05-sample`、`recording-pilot` | 均为 `backend: "nas_smb"`（`nas-test` 为 `read_only: false`，其余两项 `read_only: true`） |
| `file_monitoring` | `nas-test`、`w05-sample`、`recording-pilot` | 历史文件监测根配置 |
| `video_sharing` | `nas-test`、`w05-sample`、`recording-pilot` | 历史视频分享/发布根配置 |
| `galleries` | `nas-test` | 历史验收图库根配置 |
| `media_verification` | `nas-test` | 包含 `workers[].root_ids` 中的 `nas-test` 引用 |
| `administration` | `recording-pilot` | 管理策略中对旧根的引用 |

> 注：经只读核查，`volumes[].locations` 中已不包含上述 3 个旧根。移除 `media_verification.workers[].root_ids` 中的 `nas-test` 前，需确认 `workers` 的业务范围配置（如 `follow_media_watches` 与其余授权根）仍合法有效。

---

## 三、SQLite 历史数据引用统计（只读实测）

`nfm.db` 中共有 **14 张表** 保留了上述 3 个旧根的历史记录；下线配置与挂载时**保留这些历史表记录不删表、不删行**，避免影响历史审计与既有分享链接的关联查询：

| 数据表 | `nas-test` | `recording-pilot` | `w05-sample` | 下线影响说明 |
| --- | ---: | ---: | ---: | --- |
| `folder_shares` | 1 | 3 | 3 | 历史文件夹分享记录；移除根后对应旧分享将不再提供实际文件访问 |
| `gallery_derivatives` | 16 | 0 | 0 | 历史图库派生缓存索引 |
| `image_shares` | 1 | 2 | 0 | 历史单图分享记录 |
| `media_checks` | 3 | 0 | 1 | 历史媒体核查/编码任务记录（对应任务 03 中的 4 份私有成品） |
| `monitor_candidates` | 116 | 37 | 1 | 历史监测候选记录 |
| `monitor_changes` | 81 | 29 | 29 | 历史监测变更日志 |
| `monitor_roots` | 1 | 1 | 1 | 历史监测状态行 |
| `protocol_uploads` | 61 | 0 | 0 | 历史 SMB/WebDAV 协议上传记录 |
| `upload_event_retention` | 2 | 0 | 0 | 历史上传事件保留游标 |
| `upload_events` | 12 | 0 | 0 | 历史上传完成事件 |
| `uploads` | 38 | 0 | 0 | 历史 HTTP 上传记录 |
| `video_assets` | 6 | 28 | 1 | 历史视频资产登记 |
| `video_publications` | 6 | 28 | 1 | 历史视频发布版本 |
| `video_shares` | 8 | 20 | 1 | 历史视频分享记录（含已撤销/过期或有效验收链接） |

---

## 四、安全下线顺序（待批准窗口后执行）

1. **前置确认与备份**：
   - 确认同事当前 OA 测试已完成或不受本窗口短暂重启影响，确认无在途文件作业、上传与有效媒体租约；
   - 确认 [0.2.5 第 03 项](server-development-backlog.md) 的历史媒体成品身份核对是否已先完成或在停机时同步核对；
   - 备份当前 `/etc/nfm/config.json`、`/var/lib/nfm/nfm.db`（及 `-wal`/`-shm`）、当前 17 层 Compose 叠加清单与 `/usr/local/etc/nfm-restart/deployment.json`。
2. **检查是否仍有有效对外分享**：
   - 在 SQLite 只读核对 `video_shares`、`folder_shares`、`image_shares` 中归属这 3 个旧根的 `revoked_ms=0 AND expires_ms > 当前时间戳` 的记录，确认是否需要先手动撤销或可直接随着根移除失效。
3. **停用重启助手与更新配置/挂载**：
   - 执行 `systemctl stop nfm-server-restart.service` 与容器优雅停止；
   - 编辑私有 `config.json` 副本，移除 `roots`、`file_monitoring`、`video_sharing`、`galleries`、`media_verification.workers[].root_ids`、`administration` 中对 `nas-test`、`w05-sample`、`recording-pilot` 的引用，并通过 `nfm-server -check-config` 校验通过；
   - 保留其余 Compose 叠加层、动态监听挂载（`compose.nfm-watches.json`）、`1471:100` 服务身份、状态卷与端口，**仅通过增量覆盖层或清理对应历史测试卷声明移除上述 4 个 `/srv/nfm-*` 挂载**（禁止普通 `docker compose down/up` 覆盖现有部署）。
4. **重新绑定重启助手并启动服务**：
   - 启动容器并确认 `/readyz` 返回 `ok`、`Health: healthy`；
   - 备份旧 `deployment.json`，对新容器执行 `nfm_restart_agent.py --pin`，启动 `nfm-server-restart.service` 并确认 `active`。
5. **原目录与历史文件处理**：
   - 保留 `/volume1/docker/nfm-server-dev-20261113/files/` 下的原目录、文件及数据库历史记录，不执行删除；后续新建测试均使用管理员另行指定的路径。

---

## 五、下线后验收清单

- [ ] `docker inspect` 确认上述 4 个旧 `/srv/` 挂载均已消失，保留的业务挂载（12 个 `/srv/nfm-watches/*`）数量与读写模式一致。
- [ ] 容器 `User: 1471:100`、`Health: healthy`，HTTPS `/nfm-dev/` 页面、`/healthz` 与 `/readyz` 均返回 `200`。
- [ ] `setup_watch_access.py --check` 通过，12 个业务共享读取/写入拒绝均为 `0`。
- [ ] 现有 API 中心应用列表、授权范围与 OA 密钥状态不变，媒体机 `skyloong` 心跳正常，`nfm-server-restart.service` 为 `active`。
