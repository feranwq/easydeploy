# 支持范围与限制

0.9.0 为开源工具发布版。下表为各阶段的历史实测范围，客户生产交付需独立验收。release.lock.json 记录本次实际携带的版本、大小、摘要和来源索引，本地构建的组件由准备机签名，实际公钥与清单摘要见 release.lock.json。未选组件不可部署。内置插件跟随控制端升级。更新控制端后重新生成审批计划。

| 能力 | 已有实测 | 边界 |
|---|---|---|
| 控制端 | macOS ARM64、Linux ARM64 | Linux AMD64 已在 P9 测试双节点安装 |
| Valkey 9.2.2 二进制 | P3 Debian 12 ARM64 单机、主从、Sentinel、保留数据卸载 | AMD64 有制品，未列生产支持 |
| MySQL 8.4.8、8.4.9 | P5 Debian 12 ARM64 单机、GTID 主从、三节点 MGR、切换和补丁升级 | 单业务库逻辑恢复，复制 TLS 未完整校验主机名 |
| Kubernetes 1.37.4、1.38.0 | P9 Ubuntu 24.04 AMD64、ARM64，双节点共享宿主内核 | 全新安装，不含跨次版本升级 |
| Kubernetes 1.34.0、1.34.3 | P6 Debian 12 ARM64，单机、多节点、三控制平面和 Worker 升级 | 仅 ARM64 节点，外置 LB、本地卷、集群内 DNS，未实测公有云 |
| Helm Chart 1.0.0 | P7 Debian 12 ARM64，五种单实例，Prometheus 配置升级回滚 | 仅 ARM64，未验跨软件版本、分布式存储或数据迁移 |

P6、P7 是共享内核 systemd 容器测试。Rocky、麒麟、CentOS、Ubuntu、openEuler 及其他未列出组合尚未通过本轮全生命周期门槛。开发包使用特定旧版组件，包括 bitnamilegacy MinIO，正式投产前需审查来源、许可证、支持周期和安全更新。无跨控制端并发管理或自动灾备能力。
