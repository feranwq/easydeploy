# EasyDeploy

[English](README.en.md) · [贡献指南](CONTRIBUTING.md) · [Apache-2.0](LICENSE) · [第三方声明](THIRD_PARTY_NOTICES.md)

**用一个命令行工具，在 Linux 服务器上部署和维护 Kubernetes、MySQL、Valkey 与 Helm 应用。**

下载一个可执行文件，按需制作离线包。到现场后，通过 SSH 管理主机，或用 kubeconfig 管理已有集群。部署前可以看到将要修改的内容，部署后可以用同一份配置检查状态、规划升级。

[下载 v0.9.0](https://github.com/feranwq/easydeploy/releases/tag/v0.9.0) · [离线交付手册](docs/P8.md) · [配置示例](examples/) · [实测范围](docs/P8-support.md) · [升级与恢复](docs/P8-upgrade.md)

## 从一台机器到一个集群

以 Valkey 为例，填入服务器地址，EasyDeploy 会按主机数量选择默认拓扑。下面三种配置任选一种，在空目录中运行。生成配置时不会连接服务器。

```sh
# 一台，单机
./easydeploy init --name cache --hosts 192.0.2.11

# 两台，主从复制
./easydeploy init --name cache --hosts 192.0.2.11,192.0.2.12

# 三台，Sentinel 高可用
./easydeploy init --name cache --hosts 192.0.2.11,192.0.2.12,192.0.2.13
```

省略 `--hosts` 可按提示输入地址。生成的 `cluster.yaml` 可以直接阅读和修改，密码单独保存在 `valkey.password`。其他组件从下表的 YAML 示例开始。

| 我要部署 | 部署方式 | 后续维护 |
| --- | --- | --- |
| [Kubernetes](docs/P6.md) | [单机](examples/kubernetes-single.yaml)、[多节点](examples/kubernetes-multi.yaml)、[三控制平面](examples/kubernetes-ha.yaml) | 节点加入与排空、etcd 快照、证书续期、分步升级 |
| [MySQL](docs/P5.md) | [单机](examples/mysql-standalone.yaml)、[GTID 主从](examples/mysql-replication.yaml)、[三节点 MGR](examples/mysql-mgr.yaml)、[已有实例](examples/mysql-external.yaml) | 主从切换、成员管理、滚动升级、逻辑备份与隔离恢复 |
| [Valkey](docs/P3.md) | [单机](examples/valkey-standalone.yaml)、[主从](examples/valkey-replication.yaml)、[Sentinel](examples/valkey-sentinel.yaml) | 健康检查、角色查看、保留数据卸载 |
| [Helm 应用](docs/P7.md) | [MinIO、RabbitMQ、Elasticsearch、Prometheus、Grafana](examples/helm.yaml) | 依赖检查、按 release 升级和回滚 |

## 第一次离线部署

下面用一台服务器部署 Valkey。准备机和现场控制机使用相同平台，目标服务器使用 systemd，已通过 SSH Agent 配置 root 登录并核实 `known_hosts`。将示例 IP 换成实际地址。

### 1. 在联网电脑上打包

从 [GitHub Releases](https://github.com/feranwq/easydeploy/releases/tag/v0.9.0) 下载对应平台的程序，对照 `assets.sha256` 核验后命名为 `easydeploy`。无需克隆仓库、安装 Go 或维护打包脚本。

```sh
chmod +x easydeploy
./easydeploy package valkey -o cache-kit
```

程序会下载并校验上游制品，生成签名包，再解包复核。把整个 `cache-kit` 目录带到内网。签名私钥留在准备机，另行备份。现场通过独立渠道核对控制端和 `release.pub` 的摘要。

### 2. 在现场控制机上验签并生成配置

在 `cache-kit` 所在的父目录执行。macOS ARM64 包内程序名为 `easydeploy`，Linux 请按架构把第一行改为 `ed=./cache-kit/easydeploy-linux-amd64` 或 `ed=./cache-kit/easydeploy-linux-arm64`。

```sh
ed=./cache-kit/easydeploy
umask 077
"$ed" release unpack cache-kit/full.edrelease v1 cache-kit/release.pub
"$ed" release verify v1 cache-kit/release.pub
"$ed" init --name cache --hosts 192.0.2.11
```

使用新的 `v1` 目录。如果已在现场生成配置，跳过最后一行。把配置、口令和运行状态放在版本目录之外，后续换包时可以继续使用。

### 3. 预检、安装、查看状态

在同一个终端继续。下面的函数仅用于复用组件包和公钥路径。

```sh
valkey_site() {
  "$ed" "$@" -f cluster.yaml --offline \
    --bundle v1/dist/valkey-9.2.2.edbundle --trust v1/dist/valkey-9.2.2.pub
}

valkey_site check
valkey_site install
valkey_site status
```

`valkey_site install` 先列出变更。核对目标主机和操作后，在交互终端输入 `install` 才会执行。部署完成后再次预览，配置和主机状态未变化时应显示 `0 changes`。自动化执行可用 `--approve` 传入本次计划的完整摘要。

## 日常维护

- **少装依赖。** 组件插件随控制端一起更新。远程主机无需 Python、Ansible 或常驻 Agent。主机部署需要 SSH、基础命令和组件所需的系统能力，详见[主机预检](docs/P0-P1.md)。
- **换版本时保留现场配置。** 将新包解到新目录，保留原 YAML、密钥、状态目录和备份。可制作[增量包](docs/P8-release.md)，只传输变化的文件。数据库恢复与应用回滚分别按[恢复手册](docs/P8-upgrade.md)操作。
- **交接时能查清改了什么。** `release.lock.json` 记录交付版本和文件摘要。主机资源任务可按运行 ID [查日志和恢复执行](docs/P2.md)。多个部署共用一个系统参数时，EasyDeploy 会合并约束并在释放时检查其他使用者。[系统调优与共享资源](docs/P4.md) · [配置示例](examples/valkey-p4.yaml)

### 按需组合离线包

```sh
./easydeploy package mysql valkey -o database-kit
./easydeploy package valkey --platform linux-amd64 -o customer-kit
```

`--platform` 选择现场控制端，目标服务器的架构由组件包决定。Kubernetes 和 Helm 打包需要 Docker 环境或预导出的 `--assets`。参见[制品准备与缓存](docs/P8-release.md)。

### 多个 Helm 应用共用一套入口配置

使用包含 Helm 重构的控制端，在 [Bitnami 示例](examples/helm-bitnami.yaml) 中统一填写镜像仓库、存储类、域名、Ingress Class 和 TLS Secret。应用可单独覆盖域名或关闭入口。通用 Chart 可以指定 Service 和端口。

```sh
./easydeploy package helm -f examples/helm-bitnami.yaml -o apps-kit
```

这个示例需要本地部署文件和相应镜像来源。省略 `-f` 时仍可生成内置五组件包。详见 [Chart 接入手册](docs/helm-charts.md) 和 [Helm 验收记录](docs/P7-acceptance.md)。

## Kubernetes 一致性测试

[v0.9.0-rc.1 发布制品的实测结果](docs/P9.md)覆盖 Kubernetes 1.37.4 和 1.38.0 的 AMD64、ARM64 双节点组合，共执行 1,858 项官方一致性用例，全部通过。每组的两个节点共享一台原生架构虚拟机的内核。测试集群可联网。EasyDeploy 尚未获得 CNCF 认证。[复现与申请准备](docs/cncf/README.md)

## 选型前请确认

`v0.9.0` 面向新建环境。接替旧部署前请阅读[迁移评估](docs/installer-migration.md)。端到端验证主要覆盖 Debian 12 ARM64。Kubernetes 1.37.4 和 1.38.0 支持 AMD64、ARM64 全新安装。原有 ARM64 1.34.0 可升级到 1.34.3。三控制平面需提前提供独立的四层负载均衡入口。其他发行版、架构及云网络请对照[实测范围](docs/P8-support.md)评估。

[MySQL 验收](docs/P5-acceptance.md) · [Kubernetes 验收](docs/P6-acceptance.md) · [离线交付验收](docs/P8-acceptance.md) · [架构设计](EasyDeploy.md) · [插件 SDK](docs/P5-plugin.md)

<details>
<summary>进阶用法 · SSH 连接、主机探测和系统资源管理</summary>

以下示例使用从源码构建的 `dist/easydeploy`。使用下载版时替换为本地程序路径。

### 探测主机

Linux 本机可执行 `./dist/easydeploy discover -f examples/local.yaml`。远程探测可复制 [单机例子](examples/standalone.yaml)，把地址和登录用户改成自己的值。最小远程配置如下。

```yaml
apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: demo}
spec:
  connection:
    user: deploy
    credentialRef: agent
    become: sudo
  nodes:
    - {name: n1, address: 192.0.2.11}
```

请先通过可信渠道核对并登记服务器主机密钥。默认读取 ~/.ssh/known_hosts，可用 --known-hosts 指定其他文件，也可在节点上提供 fingerprint 字段固定 OpenSSH SHA256 指纹。协商优先选择 Ed25519，请核对对应的主机密钥。未知或变化的指纹会终止连接，不自动信任。

```sh
./dist/easydeploy validate -f cluster.yaml
./dist/easydeploy discover -f cluster.yaml --json
./dist/easydeploy check -f cluster.yaml --timeout 45s
```

- credentialRef 支持 agent、file:/绝对路径、ssh/密钥文件名（相对 ~/.ssh）和 prompt（交互输入 SSH 密码）。加密私钥在终端提示输入口令。不要把秘密写入 YAML 或命令行。
- SSH 默认端口 22，默认账号 root，默认无提权。普通账号可 discover。check 需要 root 或声明 become: sudo 并通过 sudo -n true。这仅证明该命令可执行，不能保证未来所有部署动作均已授权。
- SSH 远端需要 POSIX shell、uname、mktemp、cat、chmod、rm、rmdir、sha256sum 和可执行的临时目录。默认 /tmp，可通过 spec.connection.workDir 指向已存在的其他绝对路径。无需 Python、rsync、curl 或常驻 Agent。
- discover 输出系统、架构、内核、CPU、内存、工作目录剩余空间及权限。JSON 额外包含网卡地址、机器标识摘要、软件包工具、服务管理器、cgroup 等。报告含基础设施信息，请按内部资料保管。validate --json 是脱敏的归一化摘要，省略组件私有配置，不可直接用作部署配置。
- 退出码 0 成功、1 执行失败、2 输入或预检失败、3 计划失效、4 需要人工核对。报告中每台主机独立给出 errorCode。Runner 不可用时保留 SSH 获取的基础事实，缺失的数值不能解释为真实容量。
- [配置 Schema](internal/config/deployment.schema.json) 约束核心字段，组件 config 暂为扩展对象，组件版本、拓扑和安装参数将在插件阶段校验。

更多内容见[架构与计划](EasyDeploy.md)和[测试及迁移记录](docs/P0-P1.md)。

### 管理文件和系统服务

在 Linux 上可先运行 `tests/p2.sh`。它仅写入自己的临时目录，覆盖签名、计划、审批、重复执行、漂移、备份、旧计划拒绝与资源损坏。下面的手工示例会创建 /tmp/easydeploy-p2-message.txt，若文件已存在且未登记则停止。请在独立工作目录保管密钥，签名私钥仅留在准备机。

```sh
ed=$PWD/dist/easydeploy
config=$PWD/examples/resources.yaml
work=$(mktemp -d)
cd "$work"
mkdir input
echo hello >input/message.txt
"$ed" bundle keygen signing
"$ed" bundle build input site.edbundle signing
"$ed" bundle verify site.edbundle signing.pub
"$ed" plan -f "$config" --bundle site.edbundle --trust signing.pub -o site.plan
```

检查计划中的文件路径、节点和服务影响，使用输出的完整摘要授权。apply 会真实写入文件或操作服务。每份计划只执行一次，重复部署需重新 plan，输出路径也应换新。配置、资源包和可信公钥必须保留在原路径。

```sh
"$ed" apply site.plan --approve REVIEWED_DIGEST
"$ed" logs RUN_ID
"$ed" resume INTERRUPTED_RUN_ID
```

将大写占位符替换为实际摘要或运行 ID。首次执行前可按需运行 `check -f cluster.yaml --offline --bundle site.edbundle --trust signing.pub`，该命令同时检查主机管理权限。计划始终从本地资源包解析文件。更多操作和限制见 [P2 使用与验收](docs/P2.md)。

</details>

## 构建与验证

使用 Go 1.26 或更高版本、POSIX shell、gzip 和 sha256sum 或 shasum。首次构建需要能获取 go.mod 中的依赖。请使用构建脚本，它会先编译两个 Linux Runner，再将它们压缩并嵌入控制端。普通 go build 仅适合开发和本机探测。

```sh
go test ./...
go vet ./...
ALL_LINUX=1 scripts/build.sh
tests/smoke.sh
./dist/easydeploy version
./dist/easydeploy validate -f examples/ha.yaml --json
```

默认输出本机控制端 dist/easydeploy。ALL_LINUX=1 额外生成两个 Linux 控制端。运行时只分发适合控制机的一个文件。dist/SHA256SUMS 包含本次构建的产物摘要。默认版本 0.9.0，可用 VERSION 覆盖。构建无需读取 installer/。
