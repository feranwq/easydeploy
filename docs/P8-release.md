# 离线发布流程

GitHub Releases 托管单独的控制端与组件，最终介质由使用方本地生成。先核实源码标签和 release/assets.sha256 的来源。以下在受信的版本源码根目录运行。需要 Linux x86_64、Linux ARM64 或 Apple Silicon，准备 curl、tar、awk 和 sha256sum 或 shasum。

```sh
sh scripts/offline.sh valkey-9.2.2 "$PWD/dist-valkey"
```

本次公开附件只有三个控制端、Valkey 组件、许可证和摘要。脚本按 release/tag 拉取指定版本，先验 SHA-256 再执行或展开，并核验内层组件签名和锁。多组件参数用英文逗号分隔，未发布的组件会报错。暂不公开的组件可用下文的本地仓库流程。不要从不可信来源获取脚本和摘要。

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

发布者先用 scripts/build.sh 构建三个平台，按 release/assets.sha256 的名称记录摘要。组件附件为同名 .edbundle 目录与 .pub 的 tar.gz，归档只包含这两项。维护版本锁与资产摘要，审核第三方来源、许可和内容后才将对应项加入下载清单。提交并推送标签后，用 gh release upload 将组件和许可证补入草稿。逐个核对附件摘要，确认无私钥、客户数据及 .edrelease 后手动发布。已发布版本不覆盖，修复通过新标签分发。若组件仍在审核中，勿将其列入公开摘要。
