# 离线发布流程

GitHub Releases 仅托管三个平台的 easydeploy 和公共校验清单，插件与代理随控制端一起构建，最终介质由使用方本地生成。先核实源码标签和 release/assets.sha256 的来源。以下在受信的版本源码根目录运行。需要 Linux x86_64、Linux ARM64 或 Apple Silicon，准备 curl、tar、awk 和 sha256sum 或 shasum。

```sh
sh scripts/offline.sh valkey-9.2.2 "$PWD/dist-valkey"
```

可用组件以英文逗号分隔，例如 valkey-9.2.2,mysql-8.4。脚本从 release/tag 下载所需项目工具并核对 release/assets.sha256。第三方软件不经过项目的 GitHub Releases。

| 参数 | 获取方法 | 准备机要求 |
|---|---|---|
| valkey-9.2.2 | 从 download.valkey.io 获取两种架构的 Jammy 包，校验 components/valkey.sha256，保留许可证 | tar、gzip |
| mysql-8.4 | 从 repo.mysql.com 获取 EL9 双架构 8.4.8 和 8.4.9 RPM，按 components/mysql/rpm.sha256 验证 | Linux 需 bsdtar，macOS 使用系统 tar |
| helm | 从 components/helm/images-arm64.lock 指定的 Docker Hub 仓库拉取五个 ARM64 镜像，校验配置 ID 和架构后导出 | 专用 Docker 环境，pull 可能更新本地同名标签，旧镜像下架时停止 |
| kubernetes | 从上游 kindest/node v1.34.0 和 v1.34.3 的容器导出运行时、二进制与镜像 | 按 [P6](P6.md) 准备两个专用 ARM64 容器，核对 [来源摘要](P6-acceptance.md)，补齐 pause:3.10.1。设置 ED_K8S_BASE 和 ED_K8S_PATCH 为这两个容器名 |

Kubernetes 的上游镜像、容器身份和运行状态由准备者核验，脚本不自动启动特权容器。现场不依赖外网。用户私钥在准备机签署各组件和最终清单，release.lock.json 记录实际组件摘要。旧版固定组件仓库仍可走下文独立流程。

默认缓存位于 ~/.cache/easydeploy/标签，ED_CACHE 可指定绝对目录。重复使用时重新校验，损坏时仅移除提示的损坏文件后重试。使用可执行的私有缓存目录。首次打包自动创建 ~/.config/easydeploy/release.key 和 .pub，遵守 XDG 路径，或通过 ED_SIGN_KEY 指定独立绝对路径。私钥和缓存均应保存在输出目录以外。新版本使用同一私钥，设置 ED_BASE 指向旧版展开目录即可生成增量。交付前经独立渠道核实控制端和公钥指纹，按 [操作手册](P8.md) 验证。外层签名代表本地制作者。GitHub 不接收最终介质或现场密钥。

## 使用已有组件库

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
