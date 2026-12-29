# P7 验收 · 2026-12-29

[部署与边界](P7.md) · [配置](../examples/helm.yaml) · [复测脚本](../tests/p7.sh)

## 环境

测试使用 macOS ARM64 上的 OrbStack。Linux 控制端、Debian 12 ARM64 systemd 特权容器节点接入 Docker internal 网络，共享宿主内核。控制端没有公网路由。联网制品准备和离线安装分开进行。没有在客户环境运行测试。

通过 P6 插件在两台独立空白节点先后创建单机 Kubernetes 1.34.0 集群，导出权限 0600 的 kubeconfig。第一轮手工导入五个本地镜像，第二轮用最终发布物在新节点执行 bundle load-images。控制端通过 Helm SDK 访问 API，不调用本地 Helm 程序。使用 P6 standard 动态本地卷，节点运行 containerd 2.1.3。主机 MySQL 和 Valkey 在集群外另一台节点运行，同机另设独立数据目录和端口的外部 MySQL 实例，仅授予 observer 登录权限。

## 验收结果

| 用例 | 观察 |
|---|---|
| 离线导入 | 预览验证签名、五个归档、镜像配置 ID 和 ARM64 架构。首次试验发现 CRI 异步更新导致过早报错，加入等待后重试，跳过已匹配镜像并补齐其余镜像 |
| 前置检查 | 节点还未上报 Elasticsearch 镜像时拒绝执行。节点受磁盘压力污点影响不可调度时也拒绝执行。清理测试缓存、更新节点状态后再批准 |
| 混合环境 | P6 最终集群 UID 为 eb9903c8-0066-4dc6-8aec-8696d9fd6709。P5 主机 MySQL 8.4.8、P3 Valkey 9.2.2 和五个 Helm release 同时运行，升级前后读取 app.p7 得到 offline，Redis 协议 GET p7 得到 mixed |
| 外部数据库 | 独立 MySQL 的 server_id 为 77，通过 TLS 证书摘要固定连接。两轮 verify 的服务端查询日志共四次 SELECT，只读取 server_id、server_uuid、version、read_only。观察期间没有 DDL、DML 或管理命令 |
| 初装 | 最终任务 release-qa~U7VSUAT3HYXKMTF6IKD2WK4L4Z，5 个 Deployment 均 1/1 Ready。重复安装 changes=0 |
| 升级 | 仅调整 Prometheus 的 values.revision，计划只有 upgrade/prometheus。Helm 修订号由 1 到 2，验证成功 |
| 失败隔离 | 同时计划变更 Prometheus 和 Grafana。Prometheus 内存降到 1 MiB 后 Pod OOMKilled，等待 15 秒超时。任务 release-qa~MW2R2PWRUNXAGHYV54B42SR2YY 在 upgrade/prometheus 停止，修订号 3 标记 failed。再单独请求 Grafana 升级，被依赖检查拒绝 |
| 回滚 | 任务 release-qa~P3U4TQA3YTUGIRPWN3WYUU63ZS 以修订号 2 为目标，生成修订号 4，状态 deployed。verify 通过，恢复目标 YAML 后零变更。对比五个 Pod 的 UID，仅 Prometheus 改变，其余四个 release 仍为 1 |
| 服务检查 | 回滚后 Prometheus ready 返回成功，Grafana health 返回 database ok，默认数据源为 http://prometheus:9090。MinIO live 请求成功，RabbitMQ diagnostics ping 成功，Elasticsearch 带认证的集群健康结果 green |

Go 常规及 embedded 测试、两种模式 go vet、go mod verify、smoke 均通过。单元测试覆盖图排序、循环和缺失依赖、values 字段差异、待处理修订保护以及镜像标签和配置摘要不匹配。运行中预览、审批、注入故障和 Pod UID 比对采用分步命令，仓库内复测脚本是对应流程的封装，做了语法检查。

## 复测与制品

按照部署手册准备空白的 middleware 命名空间、四个 Secret、standard 存储、镜像和可调度节点。仅在可销毁集群执行，脚本自动批准操作并故意制造 OOM。复测机需 kubectl 以比较 Pod UID。测试保留 release 和私有状态目录。

```sh
export ED_TOOL="$PWD/dist/easydeploy-linux-arm64"
export ED_BUNDLE="$PWD/dist/helm.edbundle"
export ED_TRUST="$PWD/dist/helm.pub"
export KUBECONFIG=/secure/admin.kubeconfig
tests/p7.sh --disposable-cluster
```

| 文件 | SHA-256 |
|---|---|
| helm.edbundle.tar | 0b717e619e2483d9fbe554cafc5bb2ef711d9062067fbb51e597d8c1b9a3d286 |
| helm.pub | 333bc87b390d8849f4c1e6a7c93d6af8c42dece4aeadb115c806ee87c72bf1c2 |
| manifest.json | e28f1217f1c64aabd09bf77a34286dff9b63a84b02c080185e5c2f1e48dea8fa |

真实升级与故障回滚覆盖 Prometheus 的 Helm values 修订。没有验证五种软件跨版本升级、旧业务数据迁移、HA、中间件灾备、AMD64 目标或生产负载。外部数据库测试在独立实例上进行，应用监控覆盖 Grafana 数据源和 Prometheus 就绪性，不包含主机采集器验收。
