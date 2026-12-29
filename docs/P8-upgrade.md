# 更新、迁移与恢复

每次升级前停止其他写入，保存控制端状态、独立密钥、旧版介质和业务备份。确认新旧版本矩阵。控制端更新不会自动升级业务服务。

## 介质更新

```sh
./ed release verify v1 release.pub
./ed release unpack patch.edrelease v2 release.pub --base v1
./ed release verify v2 release.pub
```

基线不符时获取匹配增量或使用全量包。不要覆盖 v1。不接受来源不明的降级包。核对目标版本和清单摘要，再切换控制端和组件路径，预览并检查差异。尚未变更业务或状态格式时，可切回 v1。已变更时先确认业务和状态兼容性，不得直接回放旧快照。密钥轮换使用独立可信公钥和全量包。

## 控制端迁移

```sh
./ed state diagnose ENV --state-dir state
./ed state keygen transfer.key
./ed state export ENV site.snapshot transfer.key --state-dir state
./ed state import ENV site.snapshot transfer.key --state-dir new-state
./ed state diagnose ENV --state-dir new-state
```

ENV 为 metadata.name。只迁移空闲环境，先停写旧控制端。每次生成新的 32 字节密钥，密钥与加密快照分开传递。逐环境导入空目录，保留环境名称。快照仅包含当前 SQLite 状态及审计，缓存可从介质重建。配置、主机指纹、SSH 授权、口令、kubeconfig、数据库和 etcd 快照另行安全迁移，保持引用路径一致。检查诊断计数、status、verify 和重跑计划后再切换。切换后旧控制端保持停用，防止双写。迁移密钥丢失无法恢复快照。

## 诊断与业务恢复

- diagnose 只输出代次、锁定任务标志、资源与事件计数等。进一步在现场用 ./ed logs RUN_ID --state-dir state 查看事件，不向外部发送原始状态、密钥或完整日志。
- 摘要不匹配时停止操作，重新核实独立公钥、介质完整性和现场变化。SSH 指纹变化须人工核实。遇到环境锁检查其他进程。不要通过删除锁文件或状态强行接管。
- 通用资源中断后先检查日志，再使用 resume 和原审批摘要。插件重跑原操作预览，用实际检查点恢复。Kubernetes 首节点已有 admin.conf 时先确认 API 和 kube-system UID；部分初始化检查 /opt/easydeploy-k8s 中私有日志，严禁盲目 reset。
- Kubernetes 升级前先用 plugin backup --backup before.snapshot，再 plugin upgrade --target-version 1.34.3，逐项预览并批准。保持原初装 YAML。升级顺序为控制平面再 Worker，每步要求 etcd 健康。API 可能短时中断。快照不包含 PV，灾备恢复须独立演练。
- MySQL 先停写并备份，使用 plugin backup --backup app.sql，恢复用 plugin restore --member n1 --backup app.sql，隔离核对业务行后再人工决定切换。MGR 只在仲裁和备份可用时执行 plugin upgrade --target-version 8.4.9。
- Helm 回滚生成新修订，随后恢复目标 YAML，检查服务和 PVC 数据。镜像、历史记录或依赖缺失时先恢复前置条件。回滚不能还原数据。Valkey 保留数据卸载后用同一配置、身份和状态重装。
