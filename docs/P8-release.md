# 离线打包

下载准备机对应的 [EasyDeploy](https://github.com/feranwq/easydeploy/releases/tag/v0.9.0-rc.1)，核对文件摘要并将它命名为 easydeploy。以下命令可以在空目录执行，组件清单、上游摘要、模板和客户手册均已内置。输出目录必须不存在。

```sh
chmod +x easydeploy
./easydeploy package valkey -o site
./easydeploy package valkey mysql --platform linux-amd64 -o database
./easydeploy package --components valkey,mysql --platform all -o portable
./easydeploy package --help
```

默认复用当前控制端。--platform 可指定 linux-amd64、linux-arm64、darwin-arm64，以逗号分隔或选择 all。跨平台需要访问对应版本的 GitHub Release，程序核对当前二进制及下载文件的 SHA-256。此参数只决定交付哪些控制端，Valkey 和 MySQL 目标制品均含两个 Linux 架构，Kubernetes 与 Helm 目标仍限 ARM64。

| 组件 | 准备方式 |
|---|---|
| valkey 或 valkey-9.2.2 | 自动从 download.valkey.io 下载两份 Jammy 归档 |
| mysql 或 mysql-8.4 | 自动从 repo.mysql.com 获取 EL9 双架构 RPM，原生读取 zstd 和 CPIO，不安装 RPM |
| helm | 默认用 Docker 拉取并导出五个 ARM64 镜像，检查架构、标签、配置摘要。请使用专用 Docker 环境，拉取可能更新同名标签 |
| kubernetes 或 k8s | 用 --k8s-base 和 --k8s-patch 指定按 [P6](P6.md) 准备的两个 ARM64 构建容器。支持 ED_K8S_BASE 和 ED_K8S_PATCH。先核对上游来源和 pause:3.10.1，工具不会启动特权容器 |

已有可信上游导出时，以下命令不调用 Docker。仅指定其中一个组件时，只需准备对应子目录。

```sh
./easydeploy package helm kubernetes --assets ./inputs -o cluster
```

- inputs/helm 放五个单镜像 Docker save 文件，分别为 prometheus.tar、grafana.tar、rabbitmq.tar、minio.tar 和 elasticsearch.tar。
- inputs/kubernetes 放 runtime-arm64.tgz、kube-1.34.0-arm64.tgz、kube-1.34.3-arm64.tgz、images-1.34.0-arm64.tgz、images-1.34.3-arm64.tgz、kindnet.yaml 和 storage.yaml。程序检查归档格式，来源和版本由提供方在签名前核实。

## 缓存、签名与增量

--cache 或 ED_CACHE 可指定下载缓存，默认 ~/.cache/easydeploy/版本。复用 Valkey 与 MySQL 下载时重新核对摘要，损坏时移除被指出的缓存文件再试。--key 或 ED_SIGN_KEY 可指定签名私钥，默认 ~/.config/easydeploy/release.key。两个默认路径遵守 XDG 设置。首次自动生成私钥和同名 .pub，备份两者，私钥权限 0600。组件和外层清单由准备机签名，交付时通过独立渠道核实控制端和公钥指纹。只分发输出目录。

```sh
./easydeploy release unpack site/full.edrelease v1 site/release.pub
./easydeploy package valkey mysql --base v1 -o update
./easydeploy release unpack update/delta.edrelease v2 site/release.pub --base v1
./easydeploy release verify v2 site/release.pub
```

增量需要同一密钥与匹配的旧展开目录，组件列表要包括所有希望保留的组件。准备机需要空间同时容纳缓存、组件、归档及展开副本。交付前程序自动展开回读并验签。按 [客户手册](P8.md) 在现场操作。

## 维护者使用已有组件库

下文仅面向持有旧版签名组件库的源码维护者。

## 准备

- 组件仓库是本地目录。按 release/components.lock.json 的键存放同名 .edbundle 目录及 .pub 公钥。例如 valkey-9.2.2.edbundle 和 valkey-9.2.2.pub。预先归档 P3、P5、P6、P7 签名产物，每次发布只取锁定版本。仓库不需要 HTTP 服务。本仓库的 dist 被忽略，仅克隆源码不能生成完整介质。
- 新组件先核实来源、再分发许可、平台、版本、插件兼容性和离线生命周期。用 bundle verify 校验内层签名，复核 manifest.json 和公钥原始字节的 SHA-256 后更新组件锁。修改客户手册、组件锁或示例时人工审阅差异，确认没有现场数据，再用 sha256sum 或 shasum -a 256 更新 release/reviewed.json 中对应项。禁止发布任务自动认可新摘要。
- 使用 Go 1.27.4 和已缓存的 go.mod 依赖。全量构建预留至少 10 GiB 空间。在私有目录用原生控制端执行一次 bundle keygen /secure/release，单独保管私钥及备份，权限 0600。分发 .pub 并经独立渠道确认指纹。此密钥独立于组件及现场迁移密钥。

## 本地打包

从项目根目录执行。以下以 Linux x86_64 构建机为例，Apple Silicon 改用 ED_TOOL=./dist/easydeploy，Linux ARM64 用 ./dist/easydeploy-linux-arm64。

```sh
set -eu
export GOPROXY=off GOTOOLCHAIN=local
go mod verify
GOOS=darwin GOARCH=arm64 ALL_LINUX=1 sh scripts/build.sh
export ED_TOOL=./dist/easydeploy-linux-amd64
export ED_REPO=/srv/easydeploy/components
sh tests/p8.sh
export ED_SIGN_KEY=/secure/release
ED_OUTPUT="$PWD/dist/rc-full" sh scripts/release.sh
```

脚本要求新输出目录。默认全量。按需选择组件时使用 ED_COMPONENTS，提供 ED_BASE 时需指向旧版已验签展开目录。以下从 Valkey 扩到 Valkey 与 MySQL，增量选择列表包含所有希望保留的组件。

```sh
ED_COMPONENTS=valkey-9.2.2 ED_OUTPUT="$PWD/dist/base" sh scripts/release.sh
"$ED_TOOL" release unpack dist/base/full.edrelease /tmp/ed-base "$ED_SIGN_KEY.pub"
ED_COMPONENTS=valkey-9.2.2,mysql-8.4 ED_BASE=/tmp/ed-base \
  ED_OUTPUT="$PWD/dist/patch" sh scripts/release.sh
```

脚本回读、展开和核验后输出控制端、发布公钥、文档、签名清单、归档、SHA256SUMS。完整交付输出目录，勿交付上一级 dist、私钥、现场配置或旧状态。校验和用于传输检查，信任来自独立确认的启动程序与公钥。增量按整文件 SHA-256 复用，更新大型镜像会传输完整的新文件。版本目录要分开保留。签名不防旧版重放，另行核对目标锁摘要。

## GitHub 发布

推送与 PR 在托管 Runner 执行测试。推送 v 标签额外校验 release/tag、控制端版本及构建摘要，创建草稿。只有标签任务获得写权限。不需要私有 Runner、对象存储或现场签名密钥。

发布者使用 golang:1.27.4-alpine 和 scripts/build.sh 构建三个平台，维护工具清单 release/assets.sha256 和上游摘要。审核草稿后发布，禁止添加第三方软件包、镜像、签名私钥和客户离线介质。发布验证任务从公开标签匿名下载并在临时目录构建 Valkey 样例，测试完成后不上传介质。
