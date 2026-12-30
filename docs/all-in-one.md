# 一体机部署与回退

适用于有余量的 Linux NAS。基础文件、分享和图库服务只需 Server。同机转码可选，首轮使用 CPU 单槽和独立私有工作区。低功耗 NAS 建议继续使用独立媒体机。本文按 Docker Compose v2 编写。

## 1. 先验证 Server

普通部署使用 `compose.yaml`，群晖或绿联分别选择 `compose.nas-web.yaml` 或 `compose.ugos.example.yaml`。只选一份基础文件，保留现有项目名、部署目录、环境文件和所有挂载覆盖层。先按 [Server 0.3.3 升级与 OA 接入](0.3.3-server-handoff.md) 确认登录、文件读写及 HTTPS 入口。只部署 Server 时省略 Worker 覆盖文件。即使没有激活 profile，Compose 也会提前解析传入文件里的必填变量。

## 2. 准备独立媒体节点

### 0.3.3 同机部署候选

Linux amd64 可独立选用 [Worker 0.3.1 构建 4 R1](https://github.com/a01lu01/nas-file-manager-server/actions/runs/52479953851) 内测产物。Server 包随附 `deploy/Dockerfile.media-worker-release`，未内置 Worker 或自动启用。请在独立构建机上准备空目录，仅放入此配方与核对过的二进制。不要将项目密钥、工作目录、NAS 部署目录作为构建上下文。以下在解压后的 Server 发布目录执行。先根据发行记录核实来源，再校验文件。

```sh
set -e
archive=NFM-Media-Worker-0.3.1-b4-linux-amd64.tar.gz
echo "f879e4265b45f5a59d148377bbaed7d939ff4400325283a53e69e214e7972db6  $archive" | sha256sum -c -
context=$(mktemp -d)
tar -xOf "$archive" nfm-media-worker > "$context/nfm-media-worker"
cp deploy/Dockerfile.media-worker-release "$context/Dockerfile"
docker build --platform linux/amd64 -t nfm-media-worker:0.3.1-build4-r1-amd64 "$context"
docker save -o worker-r1.tar nfm-media-worker:0.3.1-build4-r1-amd64
sha256sum worker-r1.tar > worker-r1.tar.sha256
```

生成镜像时需要 Ubuntu 软件源。基础层和工具版本可随源更新，另行保留导出摘要与镜像 ID。隔离试验使用同一二进制和宿主只读工具，不能代替上述完整运行时镜像验收。目标 NAS 核对导出摘要后导入，并将下方 `NFM_WORKER_IMAGE` 换成上述标签。旧镜像、旧工作目录和独立节点密钥保留至验收结束。

### 节点配置

1. Server 离线包提供 `compose.media-worker.example.yaml` 和 `deploy/media-worker-managed.json`。另备与宿主架构匹配、支持 managed 协议的 Worker 镜像，核对其发行摘要后用 `docker load -i <镜像归档>` 导入。若自行构建，在选定的 Worker 发行源码根目录按其说明执行 `docker build -t nfm-media-worker:local ./worker`。离线包没有 Worker 源码，Compose 也不自动构建或联网拉取。
2. 在媒体中心登记独立节点，先暂停接单。只授权验收目录和需要的任务类型。用独立非管理员 UID/GID，创建专属 HDD 工作区及其 `jobs` 子目录，归该用户所有，权限 `0700`。独立节点密钥文件由该用户持有，权限 `0600`，放在工作区和业务共享以外。密钥内容不写入 Compose 或环境文件。不要复用其他节点的绑定、工作目录或凭据。
3. 将下列变量按实际路径追加到该项目使用的环境文件。URL 填容器可访问且证书受信任的 Server 入口，保留反代前缀，省略 `/api/v1`。容器内的 `127.0.0.1` 指向容器自身。

```dotenv
NFM_WORKER_IMAGE=nfm-media-worker:local
NFM_WORKER_HTTPS_URL=https://nas.example.test/nfm/
NFM_WORKER_UID=10001
NFM_WORKER_GID=10001
NFM_WORKER_HDD=/srv/nfm-worker/private-hdd
NFM_WORKER_KEY_FILE=/srv/nfm-worker/secrets/node.key
NFM_WORKER_CPUS=2
NFM_WORKER_MEMORY=2g
```

`NFM_WORKER_IMAGE` 建议填写导入的确切版本标签。CPU 和内存仅限制 Worker 容器，线程数另由节点配置和编码器控制。随包配置把 `/work/jobs` 的任务空间上限定为 32 GiB，工作盘预留 10 GiB，传输限速 12 MiB/s，完成缓存保留 24 小时。按可用空间调整配置再启动。工作区只有 Worker 写入。配置与密钥只读，容器没有业务卷、Server 状态库、Docker 套接字和对外端口。此示例没有开启 GPU。

## 3. 核对并单独启动 Worker

下例以单层 `compose.yaml` 为例。在原项目目录运行。若原部署有多层配置，将函数中的 `-f compose.yaml` 替换为原项目完整参数，最后追加 Worker 覆盖。使用重启助手管理 Server 时，保留已绑定的 Server 配置与管理方式。无需把 Worker 加入助手。

```sh
nfm_worker_compose() {
  docker compose -f compose.yaml -f compose.media-worker.example.yaml --profile media-worker "$@"
}
nfm_worker_compose config --quiet
nfm_worker_compose config --services
nfm_worker_compose up -d --no-build --no-deps nfm-media-worker
nfm_worker_compose ps nfm-media-worker
```

核对媒体中心的节点身份、心跳、接单状态、执行能力和目录授权。看不到心跳时先检查容器内 DNS、证书、节点凭据、工作目录和可用空间。确定配置正确后，开放一项手动任务，定向派发可丢弃的样片，保留原片。检查成品回传与试播，同时比较开启前后的文件浏览、上传、视频拖动、CPU、内存及磁盘负载。

## 4. 暂停、升级与回退

- 临时让出资源时在媒体中心暂停接单，等待在途任务、租约和回传结束。需要停机时再运行 `nfm_worker_compose stop nfm-media-worker`。核对 Server 仍能登录、读取和播放。恢复时重新启动该服务，核对心跳后按需恢复接单。
- 升级前保存旧镜像标签、配置和停机后的私有工作区快照。导入新镜像，只修改 `NFM_WORKER_IMAGE` 和需要调整的 Worker 配置，重新校验并执行上面的单服务启动命令。单独升级 Server 时按原部署方式操作，仅重建 `nfm-server`。
- 回退前先暂停、排空，核对切换后提交的成品和任务。使用旧镜像及兼容的绑定和工作区。已迁移且不向后兼容的状态需按 Worker 发行说明恢复。保留新结果供核对。避免执行整组 `down` 或 `--remove-orphans`，防止影响同项目的其他服务。

## 验收边界

0.3.3 构建 1 已验证三种基础模板与可选 Worker 叠加配置。绿联隔离项目采用独立状态、私有网络、合成文件和 Worker 0.3.1 构建 4 R1 二进制，工具由宿主以只读方式提供。单槽 CPU 转码、回传、Range 读取、六轮并发文件和分享操作、容器重建后注册与暂停通过。测试已停止，未接入业务挂载。[详细数据](implementation-record.md#2026-12-30-docker-033-构建-1-部署与验证)

该测试节点没有启用 HEIC 解码。手动转图需选择支持 HEIF 的节点并开启目录能力。Mac 上的合成图片验证与同机视频验证分开记录。完整 Ubuntu 运行时镜像、真实 UGOS 账号权限、整机重启、长片与硬件加速仍待现场验证。
