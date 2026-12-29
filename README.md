# EasyDeploy

## 本地生成离线介质

[GitHub Releases](https://github.com/feranwq/easydeploy/releases) 每个平台只提供一个 easydeploy 和公共校验清单。MySQL、Kubernetes、Helm 以 Go 插件形式编入主程序，Valkey 与 MySQL 代理内置于 Linux Runner。第三方软件从上游获取，在联网准备机本地校验、签名、生成离线包。以下 Valkey 示例无需 Go、Docker 或 GitHub 账号。

```sh
git clone --depth 1 --branch v0.8.0-rc.3 https://github.com/feranwq/easydeploy.git
cd easydeploy
sh scripts/offline.sh valkey-9.2.2 "$PWD/dist-valkey"
```

可选 valkey-9.2.2、mysql-8.4、helm、kubernetes，多个组件以英文逗号分隔。MySQL 需要支持 RPM 的 tar，Helm 需要 Docker，Kubernetes 需先准备两个上游构建容器。请备份 ~/.config/easydeploy/release.key，勿将私钥交给客户。将输出目录复制到现场，按 [操作手册](docs/P8.md) 验签和安装。详见 [下载缓存、增量包及发布说明](docs/P8-release.md)。

## 能力与状态

P8 离线交付候选已提供全量与增量介质、版本锁、控制端迁移和脱敏诊断。见 [客户手册](docs/P8.md)、[发布流程](docs/P8-release.md)、[支持范围](docs/P8-support.md)、[验收记录](docs/P8-acceptance.md)。尚未通过独立交接和生产认证。

0.8.0-rc.3 支持主机发现、离线包签名校验、资源计划、执行和恢复。控制端支持 Linux 和 macOS，目标端为 Linux AMD64 或 ARM64。P2 通过 spec.resources 管理文件、已有 systemd 单元和 TCP 检查。P3 支持签名组件包、Valkey 单机、主从、Sentinel、可选本机代理和保留数据卸载。

P4 增加能力预检、签名 RPM/DEB 离线安装、实例级 systemd 限制、时间与日志检查、TCP 和 firewalld 策略，以及跨部署的 sysctl 约束合并和安全释放。参见[示例](examples/valkey-p4.yaml)、[实际支持矩阵与复测](docs/P4.md)和[旧调优迁移清单](docs/P4-migration.md)。

## Helm 与中间件

P7 使用控制端 Helm SDK 管理 MinIO、RabbitMQ、Elasticsearch、Prometheus 和 Grafana。支持签名离线包、按 release 预览和升级、依赖检查、版本回滚。参见 [使用手册](docs/P7.md)、[配置示例](examples/helm.yaml)、[验收记录](docs/P7-acceptance.md)。当前包适用于 Linux ARM64 节点。

## Kubernetes

P6 通过内置插件部署 kubeadm 单机、独立 Worker 或三个控制平面。提供 containerd、Kindnet、CoreDNS、可选本地动态卷、etcd 快照、证书续期及分步升级。当前离线包面向 ARM64 节点。参见 [部署手册](docs/P6.md)、[验收记录](docs/P6-acceptance.md) 和 [HA 示例](examples/kubernetes-ha.yaml)。

## MySQL 与插件

P5 提供 MySQL 单机、两机 GTID 主从、三机 MGR、外部实例只读接入、健康代理、切主、成员管理、补丁滚动升级与隔离逻辑恢复。入口为 `easydeploy plugin`，需要与平台匹配的控制端、签名包和公钥。参见 [部署与操作](docs/P5.md)、[验收记录](docs/P5-acceptance.md) 和 [插件 SDK](docs/P5-plugin.md)。

```sh
dist/easydeploy plugin describe -f examples/mysql-mgr.yaml --bundle dist/mysql-8.4.edbundle --trust dist/mysql-8.4.pub
```

## 快速部署 Valkey

使用匹配控制端的 easydeploy、签名目录 valkey-9.2.2.edbundle 及从可信渠道取得的公钥。若使用压缩包，先解压。下例要求已通过 SSH Agent 和 known_hosts 接入三台 Linux 主机。需要 systemd，默认 root。

```sh
mkdir site
cd site
cp ../dist/easydeploy ../dist/valkey-9.2.2.pub .
tar xzf ../dist/valkey-9.2.2.edbundle.tar.gz
./easydeploy init --name demo --hosts 192.0.2.11,192.0.2.12,192.0.2.13
./easydeploy check --offline --bundle valkey-9.2.2.edbundle --trust valkey-9.2.2.pub
./easydeploy install --bundle valkey-9.2.2.edbundle --trust valkey-9.2.2.pub
./easydeploy status --bundle valkey-9.2.2.edbundle --trust valkey-9.2.2.pub
```

替换示例地址。init 将在当前目录创建 cluster.yaml 和 valkey.password，保管好生成的密码、配置和控制端状态库。交互式 install 展示计划后需输入 install，非交互模式使用 --approve 授权。请在独立交付目录运行，避免将现场配置和密钥打入分发包。参阅 [P3 离线打包、部署和验收](docs/P3.md)。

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

默认输出本机控制端 dist/easydeploy。ALL_LINUX=1 额外生成两个 Linux 控制端。运行时只分发适合控制机的一个文件。dist/SHA256SUMS 包含本次构建的产物摘要。默认版本 0.8.0-rc.3，可用 VERSION 覆盖。构建无需读取 installer/。

## 探测主机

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

## 运行 P2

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
"$ed" apply site.plan --approve <计划摘要>
"$ed" logs <运行ID>
"$ed" resume <中断的运行ID>
```

命令中的尖括号及内容替换为实际值。首次执行前可按需运行 `check -f cluster.yaml --offline --bundle site.edbundle --trust signing.pub`，该命令同时检查主机管理权限。计划始终从本地资源包解析文件。更多操作和限制见 [P2 使用与验收](docs/P2.md)。
