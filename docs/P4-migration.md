# 公共角色迁移清单

来源为 [common/tasks](../installer/ansible/roles/common/tasks)。下列数字只记录旧配置，P4 不默认下发这些值。显式启用主机参数前需评估本机全部负载。生产环境不应直接套用测试阈值。

## 内核及限制

来源为 [os-sysctl-limit.yml](../installer/ansible/roles/common/tasks/os-sysctl-limit.yml)。表中标为按需的标量可通过 spec.tuning 声明。每项统一读取 /proc/sys，审批后写入并回读，重启后用 status 检查。只在最终释放且符合恢复条件时写回原值。内存、网络协议行为和 IPv6 相关选项均建议标为高风险。

| 旧键及旧值 | 迁移结论、适用条件和核验 |
|---|---|
| fs.aio-max-nr 1048576 | 异步 IO 密集的数据库按需设下限，对比 aio-nr |
| fs.file-max 1048576 | 按需设下限，核对 file-nr，避免降低系统已有容量 |
| fs.inotify.max_user_watches 16777216 | 大量文件监控时按需设下限，评估内核内存 |
| fs.nr_open 1048576 | 按需保证不低于服务的文件句柄上限 |
| kernel.pid_max 1048576 | 进程密集节点按需设下限，先看 cgroup PID 限制 |
| net.core.netdev_max_backlog 65535 | 接收队列丢包时按需设置，对比 softnet_stat |
| net.core.somaxconn 65535 | 按服务并发需求合并下限，对比 ListenOverflows |
| net.ipv4.ip_local_port_range 32768–65000 | 多值且可能与保留端口冲突，P4 拒绝自动修改，现场核对保留端口 |
| net.ipv4.tcp_fin_timeout 15 | 按需评估 FIN_WAIT2 堆积及慢客户端 |
| net.ipv4.tcp_max_syn_backlog 65535 | SYN 堆积时按需提高下限，核对丢弃计数 |
| net.ipv4.tcp_max_tw_buckets 1048576 | 高连接周转节点按需调整，核对 sockstat 与内存 |
| net.ipv4.tcp_slow_start_after_idle 0 | 按需进行链路压测，保留系统拥塞控制默认行为 |
| net.ipv4.tcp_tw_reuse 1 | 需复核内核语义与 NAT 场景，按需精确指定 |
| net.netfilter.nf_conntrack_max 8388608 | 有连接跟踪模块时按需设置，核对当前连接数和内存 |
| net.nf_conntrack_max 8388608 | 仅旧核存在时选用，避免同时配置两个别名。缺失按严重性跳过或阻断 |
| vm.swappiness 0 | 按内存压力与换页情况评估，保留客户策略 |
| vm.overcommit_memory 0 | 考虑 fork、快照与内存预算再指定，拒绝多个相互矛盾的精确值 |
| vm.max_map_count 262144 | 需要大量映射的实例按需声明下限，核对进程 maps |
| net.ipv4.tcp_keepalive_time 60 | 根据中间设备空闲回收周期设置，测试实际断链时间 |
| net.ipv4.tcp_keepalive_probes 3 | 根据链路丢包率评估可容忍的探测失败次数 |
| net.ipv4.tcp_keepalive_intvl 10 | 按需限制重试间隔，连同前两项核对 |
| net.ipv6.conf.all.disable_ipv6 及 default.disable_ipv6 | 分别影响已有接口和后续接口。仅显式指定，须先排除 IPv6 管理链路及依赖 |
| sysctl -p，忽略错误 | 取消全局重载，外部文件不动，写入失败直接报告 |
| 20-nproc.conf、全局 soft/hard nofile 1048576 | 不覆盖 PAM。进程数量由客户 cgroup 管理，文件上限用组件 limitNOFILE，核对 systemctl show |

## 其余公共任务

| 来源 | 原操作 | 结论与核验 |
|---|---|---|
| prepare-system.yml | 批量安装通用包和麒麟包集 | 仅对显式依赖安装签名包内的 RPM/DEB，核对包名、版本、安装结果和仓库文件摘要 |
| prepare-system.yml | 更新内核、设置默认启动项、安装 Corretto 和 JAVA_HOME | 停止通用初始化。内核和启动项由管理员维护，JDK 随实际依赖提供，Valkey 不需要 |
| prepare-system.yml | 禁用 SELinux | 保留，发现阶段读取 enforce，检查实际启动错误 |
| prepare-system.yml | 麒麟 nsswitch hosts、重启 nscd | 采集 hostsNSS，使用明确 IPv4。无解析要求时不改 NSS，不重启缓存服务 |
| prepare-system.yml | 主机改名及写 hosts | 保留客户命名，核对 machine-id、SSH 指纹与配置地址 |
| prepare-system.yml | 删除 sudo requiretty | 保留 sudoers，免交互提权失败时停止 |
| prepare-system.yml | 启动 crond | 有实际依赖时显式启动 crond.service 或 cron.service，检查 active |
| os-ntp.yml | 修改时区、移除 ntp、写公共 NTP 和离线 chrony 配置 | 保留时区与时间源，不访问预设公网地址。先在现场配置合规时钟源 |
| os-ntp.yml | 启动 chronyd、检查 sources、burst 和 makestep | time 检查 NTPSynchronized，显式提供服务名才在未同步时尝试启动并等待。不强制跳时 |
| os-log.yml | 每小时 logrotate、创建 cronlog | 不改全局 cron，组件使用 journal，独立文件轮转留给有此需要的组件 |
| os-log.yml | 覆盖 rsyslog.conf、打开 UDP、服务 override、重启并启用 | 保留现有配置。journal 检查服务，按需启动现有 rsyslog 服务，绝不默认开放 UDP |
| os-systemd.yml | journald 持久化、总量 4G、单文件 256M、重启 | 保留主机存储配额，按实例配置 logRateBurst 和 30 秒窗口，回读服务属性 |
| os-systemd.yml | CentOS 7 binfmt_misc automount 重启 | 旧版本特例退出公共流程，当前包要求更高的 systemd 和运行库 |
| os-systemd.yml | 检测 DHCP，安装 dhclient-enter-hooks | 保留客户 DHCP/DNS，采集地址与默认接口，tcp 检测指定链路 |
| os-firewall.yml | 安装、停止、启用防火墙和开放 SSH | 不改变管理口与防火墙启停状态，检查已有 firewalld 或按审批添加精确来源与端口 |
| whitelist.yml | 所有区域主机、应用 VIP 和数据库 VIP 加入 trusted | 不授权整个主机。对客户端或 VIP 分别指定来源网段，核对运行时和永久规则 |
| os-others.yml | 公共脚本目录、K8s 启停脚本 | 不全局下发，Kubernetes 生命周期归 P6 |
| os-others.yml | nginx 用户、btop 及软链 | 使用实例 DynamicUser，诊断工具由管理员选择，不写入全局 PATH |

完整支持范围和复测步骤见 [P4 验收](P4.md)。
