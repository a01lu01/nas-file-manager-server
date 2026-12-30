# App 可信部署绑定与逐目录能力

本页记录 1.1.0-r4 服务端候选的 A09 增量接口。历史实测结果见 [App 联调服务端基线](archive/app-integration-baseline.md)，新版参见[App 对接说明](app-next-server-handoff.md)。

## 管理员配置

在服务端部署配置加入可选的 `client_discovery`。下面是示例域名。SMB 共享名和相对目录继续读各根的 `smb.share` 和 `smb.prefix`。WebDAV 的 `path` 是以 `base_url` 为起点、解码后的相对路径，留空表示该入口根目录。

```json
{
  "public_url": "https://nas.example.test:5301/nfm-dev/",
  "client_discovery": {
    "smb": ["smb://nas.example.test/"],
    "webdav": [{
      "base_url": "https://nas.example.test:5300/",
      "roots": [{"root_id": "test", "path": "Data/project"}]
    }]
  }
}
```

根映射由部署者核对实际 SMB／WebDAV 目标后登记。配置拒绝含凭据、查询参数、路径回退的入口，以及重叠的 WebDAV 根路径。WebDAV 增强入口采用 HTTPS。两个 HTTPS 基址都保留端口和路径前缀，以斜杠结尾。

## 发现入口和信任

`GET api/v1/deployment-binding` 在已配置部署中返回 `binding_version=1`、`api_version`、`service`、`instance_id`、`base_url` 和 `nas_endpoints`。端点数组每项使用 `protocol`、`base_url`。未配置时返回 `404 not_found`。已配置时 `GET api/v1/service` 增加 `deployment_binding: true`。

管理员可通过已受信的 NAS HTTPS 入口发布固定路由 `/.well-known/nas-file-manager`，把该路由反代到同一部署的绑定接口。固定路由由管理员配置，调用不需要 NAS 密码，返回只含服务标识和入口。App 的起始入口取自部署者受控下发的配置。SMB 客户端同样可使用受控下发的 HTTPS 发现地址。确认原始 NAS 连接、返回的协议端点、目标 HTTPS 身份、API 版本和服务实例一致后，再向服务申请本人会话。任一身份未核实则保持原协议连接，凭据只提交给已验证的地址，拒绝重定向。

服务自己返回的绑定信息用于比对，在经独立授权的发布渠道上才作为可信配置使用。自动发现的 App 端实现、反代部署和现场核对由对应验收批完成。

## 逐目录能力

`GET api/v1/roots` 的每个已授权根新增 `capabilities`，沿用原能力字符串。本人原生会话在部署配置了发现时还返回该根 `protocol_mappings`。其中 `base_url` 是已发布端点，`path` 是解码后的完整相对前缀，SMB 另带 `share`。按协议、地址、共享名及路径分段匹配，根 ID 用于后续 API 请求。功能按当前根与具体文件 ACL 判定。

- `jobs.copy` 和 `jobs.delete` 要求当前根可写且有对应作业授权。
- `uploads.smb_finalize`、`uploads.webdav_finalize` 还要求本人上传授权、收尾授权及已配置代理根。启用发现的部署在原生会话中只公布已映射的协议，也在登记新任务前按该协议核对。
- `uploads.protocol_cleanup` 表示独立清理授权。已经登记的任务仍按原任务归属、版本及当前授权查询、完成或清理。
- `GET api/v1/capabilities` 保留当前账号能力汇总。旧部署的受控手工映射可继续对接。缺少逐根能力时按已有基线的验收映射处理，未知根回到原协议。

本批自动测试覆盖配置校验、公共发现不暴露目录映射、根权限隔离及原生上传协议能力。现用 NAS 的 A09 探针继续作为升级前基线，候选部署后按原受限账号和专用夹具复验。

## Server 本轮候选和 App 交接

Server 已可返回 `/.well-known/nas-file-manager`。DSM 反向代理示例提供可信 HTTPS 起始地址的映射；本轮 DS920+ 已启用服务前缀内的发现链接，原 NAS 来源的固定发现入口继续由部署者配置。本人发现和能力接口继续使用各自授权。其中同根移动使用 `jobs.move`，受限上传使用 `uploads.smb_deferred_finalize`／`uploads.webdav_deferred_finalize`，图库列表可携带 `cover_thumbnail`。App 1.1.0-r5 在 Server／Web 本轮结束后接入并完成真机联调。

该轮接口与验收边界见 [App r5 联调交接记录](implementation-record.md#2026-12-05-server-r5-候选部署与-app-交接)。
