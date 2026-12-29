# P5 验收记录 · 2026-12-28

[部署手册](P5.md) · [插件协议](P5-plugin.md) · [自动验收脚本](../tests/p5.sh)

## 最终包实测

在 OrbStack 的三台 Debian 12 ARM64 节点上运行 MySQL Community，每台 2 CPU、2 GiB。事先准备 root SSH、systemd 和 libaio1、libnuma1、libncurses6 等系统库。以防火墙限制 IPv4 出站，只允许回环、测试节点及管理机，拒绝非回环 IPv6 出站。将已签名归档、公钥和 Linux ARM64 控制端复制到第三台，在该机解包运行全流程，部署期间无需公网。此前也使用 macOS ARM64 控制端联调。

最终脚本退出码 0。三种模式都从 8.4.8 初始化，再执行安装预览均为零变更。每次操作独立启动控制端进程，共用持久状态。

| 场景 | 通过依据 |
|---|---|
| 单机与恢复 | 写入 app.proof 后备份，改坏 SQL 文件触发 digest mismatch。换回原文件恢复至独立实例，查询得到 skip_networking=1 和业务值 offline |
| 两机 GTID 主从 | 无新鲜备份拒绝切换。暂停 SQL 回放后 verify 报复制异常，恢复回放并备份，切至 n2。经 n1 代理写入返回 server_id=2，原主能读到两行 |
| 三节点 MGR | 重复 server_id 被拒绝。备份后从 n1 切至 n2，经 n3 代理写入命中 n2 |
| 主节点停服 | systemctl 停止 n2，代理新连接命中其他成员并写入第三行。n2 重新入组后读到三行 |
| 成员与升级 | 再次备份，n2 退出并加入，滚动升级到 8.4.9。逐台比对 server_id 和 server_uuid 均未变化，三台各有三行，最终 verify 通过 |

最终升级记录为 `p5mgr9916~4UTRI52LIXI4DBAYK53SBMGKUC`。三台均报告 3 个在线成员，n2 可写，n1、n3 只读。各成员 GTID 一致，为 `7d312224-39a0-4830-8144-2e3113db3360:1-4:1000001`。

## 开发中另行验证

- 使用空状态目录遇到已有数据拒绝接管，8000 MiB 的超额内存配置被拒绝。暂停复制回放时切主被阻断。
- 同时停止 n1、n3 后，切主和升级均报 MGR quorum or member health invalid，代理拒绝请求。启动两台后 verify 通过。
- 另一轮 MGR 升级后在 n3 隔离恢复业务库，核对初始化、计划切主、故障选举和升级后的四行数据。混合版本直接指定高版本主节点曾遇到 MySQL 3910，改为先逐台升级从成员，再限制原主写入、等待 GTID 追平、让原主退组并由升级后的多数派选举。重试可跳过已完成升级的成员。
- 外部实例固定证书摘要时只读探测成功，错误摘要被拒绝。抽查预览、状态库与事件日志，未检出测试管理员或业务明文口令。
- Go 1.27.4 常规及内嵌构建测试、go vet、go mod verify、冒烟及 P2 断网回归通过。两种架构共 24 个 MySQL RPM 与仓库元数据校验值匹配。dist/SHA256SUMS 所列文件均通过校验。

## 复测

仅使用三台可销毁的空闲测试机。脚本自动批准变更、停库和切主，保留 MGR 服务和含凭据、备份的临时目录。控制端准备 Bash、OpenSSL、ssh、ssh-keygen，使用权限 0600 的专用无口令测试私钥和经独立核实的 Ed25519 主机记录。按[部署手册](P5.md)准备运行库和签名包。以下地址和密钥路径需替换。

```bash
export ED_TOOL="$PWD/dist/easydeploy-linux-arm64"
export ED_BUNDLE="$PWD/dist/mysql-8.4.edbundle"
export ED_TRUST="$PWD/dist/mysql-8.4.pub"
export ED_KEY=/secure/test/id_ed25519
export ED_KNOWN=/secure/test/known_hosts
tests/p5.sh --disposable-hosts 192.0.2.11 192.0.2.12 192.0.2.13
```

如需复现断网条件，在事先准备好依赖后限制所有测试机和控制端出站，保留管理、SSH 和节点间通信。脚本本身不修改防火墙。检查完成后销毁测试机并清理输出的私有目录。

| 本轮开发包 | SHA-256 |
|---|---|
| mysql-8.4.edbundle.tar.gz | `3601c0774da04ab4842e71759f58a0b2a1a806bfb8e088124078ed0f91c0736d` |
| mysql-8.4.pub | `d06ee4f947cc39c5dae2ef94085a35bd0a6e3f520dedfbb7c9a43b5d9b8557e3` |
| manifest.json | `66202193be85a93faf1af120c1d1da35f2c3cd538b56747cf7384ebbbca6d83c` |

## 边界

AMD64 仅构建，其他发行版尚未实装 P5。主从仅支持原主在线的计划切换。MGR 实测为停服务及已绑定成员 3→2→3，未验证网络分区、断电和任意新节点扩容。代理只路由新连接。恢复限停写窗口下单业务库逻辑备份，未做全实例或时间点恢复。复制 TLS 尚未完整校验主机名。开发签名仅供本轮复测，正式交付应使用独立保管的签名密钥。
