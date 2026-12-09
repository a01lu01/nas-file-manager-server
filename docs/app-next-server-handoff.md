# NFM Server 下一轮 App 对接

DS920+ 的既有 `/nfm-dev/` 测试入口已运行 `0.1.0-dev+fc29250681e8`。沿用已验证的 NAS 服务发现与信任配置。

以 `GET /api/v1/service` 和已认证的根目录能力为准。App 继续使用已建立的 NAS 服务增强会话及原有 SMB／WebDAV 连接。Server Web 后台只允许已配置的管理员登录，收件人仍按分享链接的访问规则进入。

## 文件分享

1. 在启用分享的根目录识别 `shares.create`、`shares.read_access`、`shares.reuse_existing`、`shares.file`。Server 会重新验证当前 NAS 账号的实际读取权限。只有视频管理员需要映射管理权限。
2. 调用 `POST /api/v1/files/share`，提供 `root_id`、`path`、`kind` 及当前文件 `version`。支持 `video`、`folder`、`image`、`office` 和普通 `file`。以当前接口返回的格式分类和授权为准。普通视频分享无需提供 `video_id`、`mapping_revision` 或 `encoding_check_id`。
3. 普通创建默认复用同一账号、同一对象仍有效的链接。显式传入 `new_link: false` 可表达相同意图。使用返回体的 `url`、`reused`、有效期与访问规则展示结果。复用保留链接现有规则。权限回收、过期和撤销会重新判断。
4. 用户明确选择另建链接时传入 `new_link: true` 和本次 `rules`。提供 `rules` 时均需一次操作对应的 `Idempotency-Key`，网络重试沿用该键。规则对象包含 `expires_ms`、`access_mode`、`allow_download` 和可选的 `passcode`。OA 在未提供 `new_link` 时继续沿用既有行为。
5. 复制、系统分享和微信 App 卡片使用 Server 返回的 URL。受保护的分享使用品牌标题、摘要和缩略图，验证前使用通用内容。匿名链接可显示本次文件名与类型。Web 管理通过 `GET /api/v1/shares`、`POST /api/v1/shares/{id}/revoke` 及现有规则、统计接口集中处理。

## 图库

- `GET /api/v1/galleries/{id}/albums/{album}/derived-image` 支持 `variant=cover|reading|compatible`。阅读及兼容图传入相册内的 `name`，如已持有当前条目版本可传 `version`。200 返回 JPEG 与 `X-NFM-Image-Width`、`X-NFM-Image-Height`、`X-NFM-Image-Orientation`。202 表示待处理，建议当前页面立即使用原图，按 `Retry-After` 限制后续查询。遇到能力不可用、超限或派生失败继续按既有逻辑显示原图。
- 保存进度调用 `POST /api/v1/galleries/{id}/albums/{album}/reading`，同时提供 `page`、`image` 和最近读取的 `base_read_ms`。首次写入基准为 0。HTTP 409 的 `gallery_progress_conflict` 附带 Server 当前 `reading`，将其作为新基准。用户确认回看后按最新基准写入，可保存比之前更早的页。单独提交 `favorite` 可独立变更收藏。
- 媒体节点需要与图库覆盖同一个已授权根。排队、下载和生成使用既有任务资源限制。源版本变化或权限收回后会重新验证。相册内仍按文件名顺序预览。

## 后台与 OA

- `GET /api/v1/nas/accounts/capabilities` 供 Web 和 OA 检测可用能力。账号状态写入使用 `POST /api/v1/nas/accounts/{name}/state`，提供 `account_id`、`enabled`。OA 单独委托 `state`。启用与停用后检查 DSM 回读状态。
- `GET /api/v1/nas/files/acl?root=…&path=…` 返回 `revision`、`version` 和实际 ACL。写入走同一路径的 POST，提供 `root_id`、`source_path`、`source_version` 和 `acl` 对象，在对象内提供 `acl_revision` 和具体变更。提供 `Idempotency-Key`，用持久任务跟踪单项、递归和部分结果。需要配置 `account_management.acl_roots` 和对应 `permissions` 委托。DSM 后端仅对已配置的受管目录及用户／组开放。[API 参考](api-center.md)
- `POST /integrations/slack/events` 需要 Slack 应用、工作区、注册域名、`links:read`／`links:write` 及本地密钥文件。配置位于 `share_unfurl.slack`，字段为 `app_id`、`team_id`、`signing_secret_file`、`bot_token_file`。[Slack 链接展开](https://docs.slack.dev/messaging/unfurling-links-in-messages/)
- `POST /integrations/teams/messages` 需要 Teams 应用与 Bot 注册、消息扩展及分享域名声明。配置项为 `share_unfurl.teams.app_id`。Teams 展开将验证 Bot Connector 签名及来源。[Teams 链接展开](https://learn.microsoft.com/en-us/microsoftteams/platform/messaging-extensions/how-to/link-unfurling)
- 当前实例有一个图库与媒体节点授权范围重叠。DSM 管理和 Slack／Teams 集成当前未配置，真实 OA、DSM 写入与欢迎邮件仍需实际凭据和受管测试范围。普通 HTML 卡片已可用。App 交互和微信专属卡片由 App 对接轮接续。
