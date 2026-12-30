# NFM Server 历史文档归档

本目录存放已完成历史里程碑、被后续实现或运维文档完全取代的阶段性文档，仅作背景追溯使用。现行架构、部署与研发规划请以根目录及 `docs/` 中的活跃文档为准：

- 当前总览：[README.md](../../README.md)
- 当前研发排期与基线：[server-development-backlog.md](../server-development-backlog.md)
- 现场发布与部署台账：[implementation-record.md](../implementation-record.md)
- 接口参考与 API 中心：[api-reference.md](../api-reference.md) · [0.2.4-api-center.md](../0.2.4-api-center.md)
- 媒体节点与接入：[../worker/README.md](../../worker/README.md) · [media-worker-handoff.md](../media-worker-handoff.md)

## 历史版本验收快照（7 篇）

| 文档 | 原阶段 | 说明 |
| --- | --- | --- |
| [0.2.0-build2-stability.md](0.2.0-build2-stability.md) | 0.2.0 构建 2 | 2026-12-12 任务身份与媒体节点稳定性验收快照，内容已合并至部署台账 |
| [0.2.1-build2-verification.md](0.2.1-build2-verification.md) | 0.2.1 构建 2 | 2026-12-15 自动评估、容量预检与专用 Worker 验证记录 |
| [0.2.3-deployment.md](0.2.3-deployment.md) | 0.2.3 构建 1 | 2026-12-16 全量监听基准（冷扫/热扫基线）与接口中心前置部署记录 |
| [server-build7.md](server-build7.md) | 0.2.0 构建 7 | 设置页与媒体中心控制台阶段变更记录 |
| [server-build8.md](server-build8.md) | 0.2.0 构建 8 | inotify `max_user_watches` 与监听容量阶段变更记录 |
| [file-sharing-acceptance.md](file-sharing-acceptance.md) | 0.1.0-dev | 早期文件页视频分享清单验收记录，后续规则见 [video-sharing.md](../video-sharing.md) |
| [app-integration-baseline.md](app-integration-baseline.md) | 1.1.0-r4 App | 早期 App 联调基线，现行对接见 [app-next-server-handoff.md](../app-next-server-handoff.md) |

## 早期分步实施计划（2 篇）

| 文档 | 原阶段 | 说明 |
| --- | --- | --- |
| [server-implementation-plan.md](server-implementation-plan.md) | 0.1.x | 早期 Server D00–D13 分步开发计划，现行未完成事项见 [server-development-backlog.md](../server-development-backlog.md) |
| [media-worker-implementation-plan.md](media-worker-implementation-plan.md) | 0.1.x–0.2.0 | 早期局域网媒体服务器 W00–W12 分步实施计划，后续规划见 [media-worker-next-round.md](../media-worker-next-round.md) |
