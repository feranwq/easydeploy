# P8 交付候选验收

2026-12-29，EasyDeploy 0.8.0-rc.1，Go 1.27.4，协议 1。结论为本地技术验收通过，独立交接待验收。没有公开发布。详见 [支持范围](P8-support.md) 和 [构建说明](P8-release.md)。

## 介质

本地 dist/EasyDeploy-0.8.0-rc.1/full.edrelease 共 2,018,195,456 字节。以下为本次候选记录。验签前通过可信渠道确认启动程序与公钥，不能只依赖同盘摘要。

| 文件 | SHA-256 |
|---|---|
| full.edrelease | 6bb4ce3cb741395c6cab412a2abbf2c226a88eb0b043da4b1e0f5c08645dadeb |
| release.lock.json | 30a3c043c255ce97cb1329bdc48db6c902189664a493da84b730da27934111ec |
| release.pub | fa015d043d03fef3469a5639fcfc5fbee46636f558df7f77664b41eddaa8378e |
| easydeploy | a1c4285b4ae2fef8b9d2610d2c963f4ac6144af99623f24e65b3efb15b884da0 |
| easydeploy-linux-amd64 | 22c7fe061e5bbd915669a759c4f513cf5ab100ff16f2e425123c0195018e7f6a |
| easydeploy-linux-arm64 | 0cfc1e1d00ee6de6d058a74eac20de53a402c9c5fb1d678069a223b9ccf7a97a |

- macOS ARM64 构建调度和回读，Linux ARM64 无网络容器内 SHA256SUMS、release unpack、release verify 共 71 个文件通过，四个组件逐一 bundle verify 通过。白名单只纳入三个控制端、固定文档与模板、组件锁、已锁定的签名组件和公钥。现场状态和凭据不在清单中。内层二进制来源仍需发布方审核。
- dist/P8-incremental-demo 下 base/full.edrelease 为 Valkey 基线，add-mysql/delta.edrelease 新增 MySQL，断网展开后从 23 个文件增至 37 个。验证了整文件复用和介质扩充，未模拟未来版本的数据库格式迁移。
- 本次使用一次性测试签名密钥。后续正式版使用持久发布密钥和全量包重新建立信任，不能以此次测试介质为跨密钥增量基线。

## 断网实跑

独立 Docker internal 网络，两台控制端、两个 Debian 12.11 ARM64 systemd 节点，共享 7.2.12-orbstack-00394-gbecdd6130068 内核。节点有基础命令和运行库，通过 SSH 部署。安装使用同轮 Valkey 与 Kubernetes 签名子集包，随后用最终控制端复查。测试期间修正客户手册 check 参数。此次由开发者执行，允许使用测试脚本，不能代替独立工程师交接。

| 场景 | 实测结果 |
|---|---|
| Valkey 9.2.2 单机 | check、安装、认证写入和健康检查通过。加密导出后在第二台控制端导入，另行配置 SSH、密码与 YAML，安装重跑零变更 |
| 故障与数据保留 | 停止 systemd 服务后检测异常，一项修复恢复健康。保留数据卸载再装仍可读原键。最终 diagnose 代次 5、事件 18、无活动任务 |
| Kubernetes 1.34.0 多节点 | kubeadm 初始化、Worker 加入、排空退出、重新加入通过。扩容验证限于已登记节点 |
| 备份和升级 | 生成 etcd 快照，依次升级控制面及 Worker 到 1.34.3，两节点 Ready，最终全量包的 validate、status、verify 均通过。未在本轮恢复 etcd |

MySQL、Helm 本轮验证交付完整性，业务实测见 [P5](P5-acceptance.md) 与 [P7](P7-acceptance.md)。Linux AMD64 仅交叉构建。未新增跨发行版、独立虚机、断电或裸金属生产认证。

## 回归与放行

- go mod verify、go test ./...、go vet ./... 及后两项的 embedded 标签版本通过。sh tests/smoke.sh 和 Linux 断网 sh tests/p2.sh 通过。
- sh tests/p8.sh 覆盖增量复用、缺失或错误基线、错误公钥、锁和负载损坏、额外文件、符号链接、未审批模板、拒绝覆盖及失败后无目标目录。引擎测试覆盖活动任务、密钥权限、环境绑定、错误密钥、拒绝覆盖、状态和审计保留、诊断脱敏。
- actionlint 1.7.9 使用 .github/actionlint.yaml 验证通过。项目根目录没有 Git 元数据，GitHub Actions、受保护标签和发布环境尚未实际联调。
- 正式放行前由没有参与开发的工程师只凭候选介质、可信指纹和手册在全新断网主机重复预检、安装、扩容、备份升级、故障恢复、控制端迁移、保留数据卸载和重装读回。记录平台、版本、拓扑、步骤、脱敏结果和签字。核验授权、来源及生产支持矩阵后再发布。
