# P6 验收记录 · 2026-12-28 至 29

[操作手册](P6.md) · [集群复测入口](../tests/p6-cluster.sh) · [数据面测试](../tests/p6.sh)

## 环境与范围

在 macOS ARM64 上使用 OrbStack 的隔离 Docker 网络。Linux ARM64 控制端经 SSH 管理独立的 Debian 12 systemd 特权容器。节点共享宿主内核，移除基础镜像中的运行时、kubelet 服务和 CNI 二进制后再部署。测试环境保留容器专用的 cgroup 适配。实际运行 kubeadm、kubelet、containerd 2.1.3、etcd、Kindnet、CoreDNS、kube-proxy 和 local-path-provisioner。没有运行 kind create cluster。测试网为 internal，控制端无公网路由，节点仅在内部网通信。测试应用镜像由本地导入，集群组件来自签名包。

| 场景 | 实际检查与结果 |
|---|---|
| 单机 | n7 在 172.29.67.17 接受 SSH，InternalIP 为业务网 172.29.66.17。Ready，重复安装零变更，etcd 快照和管理员配置权限均为 0600，renew 完成，重新 verify 通过 |
| 初始化后掉线 | kubeadm 成功后强制停止控制端容器。重启后执行原 install，恢复前后 kube-system UID 均为 7c830ee8-5a7e-4a4f-a359-375e87ddcce3 |
| 多节点 | n1 控制平面与 n2 Worker。占用 n2 的 TCP 10250 触发真实预检失败。检查令牌已撤销，释放后仅执行 join 和 addons，UID 仍为 5da433a3-06b7-4804-b99f-edb88d613de1。排空、恢复调度、退出再加入均成功 |
| 三控制平面 | n3、n4、n5 与 Worker n6，经独立 TCP 入口通信。控制平面每台一个 etcd 成员。初装和升级后四节点均 Ready |
| 单控制平面故障 | 拒绝 n3 非回环入站并暂停整个节点。经外部入口创建和读取 p6-failover ConfigMap，n4、n5 的 etcd 分别确认提交。恢复后直连 n3 读回 majority，升级后再次读到同值 |
| 分步升级 | 两节点及四节点由 1.34.0 升到 1.34.3，每步前后检查全部 etcd 端点，HA 最终三台 etcd 为 3.6.5-0。HA 任务 edp6-ha~2ECDW6H7X7ED52CJHXNTHT7WGG，UID 保持 0fd553a1-1b36-4b47-8a00-39d3feee2fc9。约 12 小时后用发布包复验通过 |
| 业务流量 | 单机、两机、HA 均实测 Pod IP、ClusterIP、服务全域名三种路径，返回 ed-p6-proof。删除并重建服务端 Pod，仅读原 PVC 再次通过。HA 升级后从 10.246.0.4 到 10.246.4.11、10.96.234.68 和 proof.ed-p6-qa.svc.cluster.local 再次通过 |
| 快照 | HA 样本 1994784 字节，传输 SHA-256 为 ce88a969a859dbed5adbeb8a85e1fb72ada0214ba3920cbb75a8f969e178ac21。独立核对末尾 32 字节与正文 SHA-256 一致。单元测试拒绝损坏快照 |

开发中修复 SSH 会话提前超时、容器内 conntrack 写入失败和回环 DNS 转发。升级与故障注入在开发包上执行，后续增强逐成员检查、令牌回收、快照校验及本地卷保护。发布包重新执行三种拓扑 verify、双网卡单机安装与恢复。Go 常规和 embedded 测试、两种模式 go vet、go mod verify、冒烟、P2 断网回归及 dist/SHA256SUMS 均通过。

发布包另从四台空白节点 n8 至 n11 完成 HA 安装，任务 edp6-final~TEXAHNWVFSPFEEXJEAQNKM4CDM。四台 Ready，重复安装零变更。检查无剩余 bootstrap token、kubeadm-certs 或临时加入配置。重挂载后从 n8 的 10.248.0.4 访问 n11 的 10.248.3.5、Service 10.96.214.215 和域名均读回 ed-p6-proof。

## 发布包与复现

- dist/kubernetes.edbundle.tar 共 559950336 字节，SHA-256 为 c459bda1641c641aae2fff39a169ff17e36e2f0cbb6183d5bfe6e80fa6b09111。
- dist/kubernetes.pub 的 SHA-256 为 0c262c246d213d338a10cfe9dd13ea49ddb242780b525b38e054b596ade368f0。
- 基础及升级镜像层来自 kindest/node 的 v1.34.0 和 v1.34.3，ARM64 清单摘要分别为 3229b411042d457a44ea8807e90520e4b7da8700a8617ed20f0c4cb799bebe2b、55cc745d5da0ef8c7a24a9f25f2df7cc6af0fadf85cf24bd639d2c2f02bacfab。另补入 pause:3.10.1。

复测需要专用空白环境、已核实的 SSH 主机记录及 root agent，按手册修改示例并启用 local 存储。以下示例从项目根目录运行，控制端为 Linux ARM64。脚本自动批准和升级，保留集群与私有测试目录。测试完成后销毁环境。复测脚本整合了本次分步命令，封装层仅做语法检查，实际数据面脚本已多次执行。

```bash
mkdir -p /tmp/ed-probe
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/ed-probe/p6probe ./tests/p6probe
tar -C /tmp/ed-probe -cf - p6probe | docker import - edp6-probe:local
docker save edp6-probe:local > /tmp/probe.tar
export ED_TOOL="$PWD/dist/easydeploy-linux-arm64"
export ED_BUNDLE="$PWD/dist/kubernetes.edbundle"
export ED_TRUST="$PWD/dist/kubernetes.pub"
export ED_CLIENT_NODE=k1
tests/p6-cluster.sh --disposable-cluster cluster.yaml 192.0.2.11 k4 192.0.2.14 /tmp/probe.tar
```

## 验收边界

- 云网络用隔离子网、双网卡和独立四层转发进程模拟。未验证真实公有云、跨可用区、裸机、其他发行版或 AMD64 目标。入口测试进程只验证连接回退，生产需另配可用性和健康检查。
- 故障用例覆盖暂停单台控制平面与实际多数派读写。升级检查为逐步采样，未持续量测全程零中断。两节点拓扑的单控制平面升级期间观察到 API 短时不可用。
- 扩缩限预登记 Worker。存储是节点本地卷，未验证分布式持久化或数据迁移。etcd 验证到备份和摘要，未做灾难恢复。无自定义附加组件实装、跨小版本升级或 CA 轮换验收。
