# NFM Server 下一轮 App 对接

当前 Server 为 [0.3.3 构建 1](0.3.3-server-handoff.md)。本次升级不要求更换 App 或媒体节点。管理员在「设置 → 目录增强」配置路径范围。App 继续按会话和目录查询能力，无需接入 OA 应用密钥。OA 短票使用独立的[业务接入流程](oa-integration-0.3.3.md)。

**0.2.8 遗留的 WebDAV 发现差异需在实际入口复核。** WebDAV 发现入口与 Server 绑定接口返回一致，但两者只列出 SMB。SMB 共享中的 `binding.json` 额外列出 WebDAV。升级前已存在此配置差异。应先由部署端核对 WebDAV 端点和对应共享映射，再用新连接验证自动发现。App 继续核对可信端点，未验证时沿用原协议。

以 `GET /api/v1/service` 和已认证的根目录能力为准。App 继续使用已建立的 NAS 服务增强会话及原有 SMB／WebDAV 连接。Server Web 后台只允许已配置的管理员登录，收件人仍按分享链接的访问规则进入。

## 文件分享

1. 在启用分享的根目录识别 `shares.create`、`shares.read_access`、`shares.reuse_existing`、`shares.file`。Server 会重新验证当前 NAS 账号的实际读取权限。只有视频管理员需要映射管理权限。
2. 调用 `POST /api/v1/files/share`，提供 `root_id`、`path`、`kind` 及当前文件 `version`。支持 `video`、`folder`、`image`、`office` 和普通 `file`。以当前接口返回的格式分类和授权为准。普通视频分享无需提供 `video_id`、`mapping_revision` 或 `encoding_check_id`。
3. 普通创建默认复用同一账号、同一对象仍有效的链接。显式传入 `new_link: false` 可表达相同意图。使用返回体的 `url`、`reused`、有效期与访问规则展示结果。复用保留链接现有规则。权限回收、过期和撤销会重新判断。
4. 用户明确选择另建链接时传入 `new_link: true` 和本次 `rules`。提供 `rules` 时均需一次操作对应的 `Idempotency-Key`，网络重试沿用该键。规则对象包含 `expires_ms`、`access_mode`、`allow_download` 和可选的 `passcode`。OA 在未提供 `new_link` 时继续沿用既有行为。
5. 复制、系统分享和微信 App 卡片使用 Server 返回的 URL。受保护的分享使用品牌标题、摘要和缩略图，验证前使用通用内容。匿名链接可显示本次文件名与类型。Web 管理通过 `GET /api/v1/shares`、`POST /api/v1/shares/{id}/revoke` 及现有规则、统计接口集中处理。

## 图库

[0.3.0 Server 联调说明](0.3.0-server-handoff.md#图库)包含当前相册整理、封面版本、重扫和进度冲突约定。Server 本地测试已完成，App 改动和跨端验收单独进行。

### 配套 Server 0.3.0 的 App 计划

与 Server 并行开发、联合验收，App 自身版本另定。[图库专项计划](gallery-library-plan.md#8-首批建议与下一轮进阶)

- 复用已有书架、排序分页、收藏和相册阅读器。封面优先取相册返回的 `cover_thumbnail`，缺失或超限时使用有权读取的首图或占位。正文通过原有 SMB／WebDAV 连接读原图。普通封面与正文均不主动请求 `derived-image`。明确拒绝访问时停止读取。
- 缓存图库目录、相册列表、封面与图片清单，复用现有原图磁盘缓存和已解码页。断网退出后保留待同步进度，联网后用既有进度基准处理冲突。缓存隔离、权限变更及离线有效期见[弱网与离线计划](gallery-library-plan.md#配套-app-的弱网与离线计划)。
- NAS 仅运行 Server，用两台设备验证同一账号续读、离线回写、主动回看及旧进度冲突。核对切换图库、返回书架位置、单页与滚动自然页序。未配置图库时保留文件夹手动相册入口。

### 现有接口与旧版兼容

- `GET /api/v1/galleries/{id}/albums/{album}/derived-image` 支持 `variant=cover|reading|compatible`。阅读及兼容图传入相册内的 `name`，如已持有当前条目版本可传 `version`。200 返回 JPEG 与 `X-NFM-Image-Width`、`X-NFM-Image-Height`、`X-NFM-Image-Orientation`。202 表示待处理，建议当前页面立即使用原图，按 `Retry-After` 限制后续查询。遇到能力不可用、超限或派生失败继续按既有逻辑显示原图。
- 保存进度调用 `POST /api/v1/galleries/{id}/albums/{album}/reading`，同时提供 `page`、`image` 和最近读取的 `base_read_ms`。首次写入基准为 0。HTTP 409 的 `gallery_progress_conflict` 附带 Server 当前 `reading`，将其作为新基准。用户确认回看后按最新基准写入，可保存比之前更早的页。单独提交 `favorite` 可独立变更收藏。
- 仅使用旧版派生图功能时，媒体节点需要与图库覆盖同一个已授权根。排队、下载和生成使用既有任务资源限制。源版本变化或权限收回后会重新验证。相册内仍按文件名顺序预览。

## 后台与 OA

- `GET /api/v1/nas/accounts/capabilities` 供 Web 和 OA 检测可用能力。账号状态写入使用 `POST /api/v1/nas/accounts/{name}/state`，提供 `account_id`、`enabled`。OA 单独委托 `state`。启用与停用后检查 DSM 回读状态。
- `GET /api/v1/nas/files/acl?root=…&path=…` 返回 `revision`、`version` 和实际 ACL。写入走同一路径的 POST，提供 `root_id`、`source_path`、`source_version` 和 `acl` 对象，在对象内提供 `acl_revision` 和具体变更。提供 `Idempotency-Key`，用持久任务跟踪单项、递归和部分结果。需要配置 `account_management.acl_roots` 和对应 `permissions` 委托。DSM 后端仅对已配置的受管目录及用户／组开放。[API 参考](api-center.md)
- `POST /integrations/slack/events` 需要 Slack 应用、工作区、注册域名、`links:read`／`links:write` 及本地密钥文件。配置位于 `share_unfurl.slack`，字段为 `app_id`、`team_id`、`signing_secret_file`、`bot_token_file`。[Slack 链接展开](https://docs.slack.dev/messaging/unfurling-links-in-messages/)
- `POST /integrations/teams/messages` 需要 Teams 应用与 Bot 注册、消息扩展及分享域名声明。配置项为 `share_unfurl.teams.app_id`。Teams 展开将验证 Bot Connector 签名及来源。[Teams 链接展开](https://learn.microsoft.com/en-us/microsoftteams/platform/messaging-extensions/how-to/link-unfurling)
- 0.2.8 在独立实例验证了真实 DSM 单人及单条批量开户，两封欢迎邮件均已确认收件。发信由 Server 处理，App 无需配置 SMTP。业务 OA 权限联调另行验收。[邮件验收范围](0.2.8-smtp.md#现场记录)
- Slack／Teams 仍待平台联调。普通 HTML 卡片已可用。App 交互和微信专属卡片由 App 对接轮接续。
