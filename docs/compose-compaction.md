# NFM Server · Compose 收口与迁移

0.2.7 提供 Compose 收口预览工具。输入当前部署实际使用的全部叠加层，按容器标签 `com.docker.compose.project.config_files` 的顺序传入各文件。项目目录与项目名也使用现有值，以便正确解析相对路径和 `.env`。

解包后的脚本位置如下。示例中的项目、路径和层名请替换为当前部署的实际值。

```sh
python3 compact_compose.py \
  --docker /usr/local/bin/docker \
  --project-dir /volume1/docker/nfm-server \
  --project-name nfm-server \
  --compose-file /volume1/docker/nfm-server/compose.yaml \
  --compose-file /volume1/docker/nfm-server/compose.host.yaml \
  --compose-file /volume1/docker/nfm-server/compose.nfm-watches.json \
  --output-dir /volume1/docker/nfm-server/compact-preview
```

| 输出层 | 内容 |
| --- | --- |
| `compose.base.json` | Compose 项目的基础服务、运行约束及其他项目资源 |
| `compose.host.json` | 镜像、运行身份、端口和环境配置 |
| `compose.mounts.json` | 配置、状态、NAS 业务目录等固定挂载 |
| `compose.nfm-watches.json` | 只在现有部署启用动态监听挂载时生成。启用后按此顺序放在最后，由现有助手继续维护 |

工具用 Compose 解析原栈和候选栈，核对有效配置一致后才写入新的预览目录。已解析的端口、UID／GID、启动参数、固定及动态挂载均参与比较。敏感环境变量应使用独立 `env_file` 或口令文件挂载。预览文件为私有权限，保留原层及各自的修订用于回退。

群晖预装的 Compose 2.20.1 无法识别预览所需的 `config --no-env-resolution`。在 NAS 上用 `--compose-bin /path/to/docker-compose` 指定支持该选项的独立 Compose 可执行文件即可。收口预览后，仍用当前 NAS 的 Compose 对原栈与候选栈运行 `config --format json`，比对实际启动所用的解析结果。

实际切换放在维护窗口。先做停机备份并核对镜像、原有副本、运行身份和绑定目录，检查没有在途的写入或成品发布。用同一项目名按工具输出的层顺序启动，核对就绪与代表性授权目录。启用了重启助手的安装在变更后按既有流程重新固定部署，动态挂载层继续满足助手的宿主机属主要求。切换失败时，用备份清单中的原层顺序和原镜像恢复。 [备份与还原](backup-and-restore.md)

跨 NAS 迁移时，先按备份指南在独立位置恢复，再逐项替换新 NAS 的挂载源路径、服务身份和反向代理入口。保留原实例的数据库及签名信息，复制私有成品后运行既有身份核验工具。实际 NAS 上的路径和 ACL 在启用服务前逐项验证。
