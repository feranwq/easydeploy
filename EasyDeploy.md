# EasyDeploy 架构设计与分阶段开发计划

> 设计基线 v0.1 · P0 至 P7 已实现，详见 [P0/P1 验收](docs/P0-P1.md)、[P2 验收](docs/P2.md)、[Valkey P3 验收](docs/P3.md)、[P4 验收及平台矩阵](docs/P4.md)、[P5 验收](docs/P5-acceptance.md)、[P6 验收](docs/P6-acceptance.md) 和 [P7 验收](docs/P7-acceptance.md)。P8 已生成离线发布候选，独立交接待验收，见 [P8 验收](docs/P8-acceptance.md)。当前根目录就是新项目根目录，`installer/` 仅作只读参考。允许破坏性变更，不要求兼容旧 CLI、配置、目录布局和执行记录。

## 1. 产品目标与约束

面向私有化交付。工程师携带一个 Go 可执行文件，离线时再带一个资源包，输入服务器地址和认证方式，即可生成部署方案、检查环境、安装、验证并继续维护。简单场景用一条命令，复杂场景可以审阅并保存同一份配置。

| 目标 | 可检验的设计约束 |
|---|---|
| 客户准备工作少 | 控制端无需预装 Ansible、Python、Helm、kubectl、JDK 或容器运行时。标准远程路径只需 SSH、可用的提权方式和可执行的临时目录 |
| 广泛兼容 Linux | 分开记录控制端可运行、目标机可探测、特定组件组合已验证三个结论。缺失能力时指出节点、原因和解决办法 |
| 组件可独立交付 | 新增常规组件只发布组件包。核心不出现针对 MySQL、Redis 等组件名的调度分支 |
| 保护客户环境 | 先探测和展示差异，再执行获准的变更。默认保留现有仓库、防火墙、SELinux、网络和数据 |
| 适应离线现场 | 联网准备阶段解析资源，离线执行阶段只用锁定资源。断网、进程退出、机器重启后可继续 |
| 保留现场经验 | 每项旧调优都有来源、适用条件、理由、验证方法和迁移结论 |

**首版范围**为已提供的 Linux 主机、单控制端、本地状态、SSH 或本机执行。优先完成从探测到 Redis 集群维护的完整流程。云 API 购机、常驻控制服务、Web 控制台、分布式多写状态和自动接管存量生产集群均推迟到有明确需求时。云主机、虚拟机、裸金属从首版起均可作为已有主机接入。

## 2. 交付体验与统一配置

### 2.1 命令模型

| 操作 | 目标命令 | 行为 |
|---|---|---|
| 快速安装 | `easydeploy install redis --hosts 10.0.0.11-13 --mode sentinel` | 生成配置、检查、展示计划、确认后执行 |
| 交互向导 | `easydeploy init` | 收集地址、凭据引用、场景、组件和拓扑，输出可编辑配置 |
| 环境探测 | `easydeploy discover -f cluster.yaml` | 输出每台机器的事实及未知项 |
| 预检 | `easydeploy check -f cluster.yaml --offline --bundle site.edbundle` | 检查权限、资源、网络、依赖、磁盘及制品完整性 |
| 保存计划 | `easydeploy plan -f cluster.yaml -o site.plan` | 生成有序变更、风险、前置条件和制品摘要 |
| 执行 | `easydeploy apply site.plan` | 校验计划仍然适用，执行后生成验证报告 |
| 恢复 | `easydeploy resume RUN_ID` | 校验原计划和运行现场，重新判断未完成步骤 |
| 运维 | `easydeploy status`、`inspect`、`doctor`、`logs` | 查看期望、实际状态、差异、故障与脱敏日志 |
| 生命周期 | `scale`、`upgrade`、`backup`、`restore`、`rollback`、`uninstall` | 组件声明支持的操作均走统一计划和验证流程 |

向导、快捷命令、预设和直接编辑 YAML 共用一套校验器。快捷命令必须保存展开后的配置，允许工程师下次直接修改。非交互模式下遇到缺失输入或未授权风险时退出，支持 JSON 输出。约定退出码 0 成功、1 执行失败、2 配置或预检失败、3 计划失效、4 需要人工处理。

### 2.2 示例部署

```yaml
apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata:
  name: customer-a
spec:
  connection:
    user: deploy
    port: 22
    credentialRef: ssh/customer-a
    become: sudo
  nodes:
    - {name: n1, address: 10.0.0.11, zone: a}
    - {name: n2, address: 10.0.0.12, zone: b}
    - {name: n3, address: 10.0.0.13, zone: c}
  groups:
    data: [n1, n2, n3]
  components:
    - name: cache
      type: redis
      version: "7.4.0"
      mode: sentinel
      method: binary
      nodes: "@data"
      config:
        dataDir: /data/cache
        maxmemory: auto
        passwordRef: secrets/cache
```

版本仅展示格式。每个 Deployment 对应一个独立交付环境。原 Target 的隔离职责由 Deployment 承担。节点的 zone 表示故障域，原 Zone 中各自独立的集群和安装方式用具名组件实例与显式引用表达。允许一套环境有多个 Redis、多个 K8s 集群或使用外部数据库。

- `name` 是实例名，`type` 选择插件，`mode` 表示拓扑，`method` 选择 binary、package、container、helm 或组件定义的实现。
- 节点名在环境内唯一。首次登记生成持久 ID，绑定机器指纹。地址可变，更换机器需显式 replace。服务器重排不改变成员 ID、主从角色或数据目录。
- 机器数量仅用于首次推荐。保存配置后拓扑固定，增加第三台 MySQL 不会自动将主从切换为 MGR。自动分配的初始角色、端口、成员 ID 写入绑定记录，运行中的主节点由组件实时查询。
- 配置优先级从低到高为组件默认值、场景预设、实例配置、显式命令行覆盖。列表默认整体替换，未知字段报错。导出结果保留引用，不落明文口令。
- 外部服务通过相同的 endpoint、TLS 和 credentialRef 输出供下游使用。只检查连通性和契约，不对外部服务执行安装、升级或销毁。

## 3. 总体架构

```mermaid
flowchart TD
    UI[CLI / 向导 / CI] --> Spec[配置校验及归一化]
    Spec --> Planner[Planner 生成资源和操作依赖图]
    Discovery[节点事实与组件观测] --> Planner
    Plugins[组件包与策略库] --> Planner
    Artifacts[制品解析与锁定] --> Planner
    State[(状态与执行日志)] --> Planner
    Planner --> Review[检查差异 / 风险 / 授权]
    Review --> Executor[Executor 调度和恢复]
    Executor --> State
    Executor --> Resources[标准资源操作]
    Resources --> Linux[Linux Provider]
    Linux --> Transport[本机 / SSH / 临时 Runner]
    Resources --> API[容器 / Kubernetes / Helm API]
    Executor --> Verify[组件及环境验收]
    Verify --> State
```

### 3.1 工程布局

在当前目录直接创建以下模块。按开发阶段逐步添加，避免提前铺设空框架。

```text
./
├── EasyDeploy.md
├── installer/                  旧版参考，禁止作为构建或运行依赖
├── go.mod
├── cmd/
│   ├── easydeploy/             控制端组合入口
│   └── runner/                 精简节点执行程序
├── internal/
│   ├── cli/ config/ inventory/  输入、校验、身份绑定
│   ├── discovery/ transport/    探测、SSH、本机传输
│   ├── planner/ executor/       依赖图、计划、调度、恢复
│   ├── component/ artifact/     插件加载、制品锁定与分发
│   └── state/ secrets/ diagnostics/
├── pkg/api/                    版本化数据结构与协议
├── pkg/sdk/                    独立插件使用的开发接口
├── providers/                  linux、container、kubernetes、helm
├── resources/                  文件、用户、服务、软件包、内核参数等
├── components/                 独立组件源码与测试
├── profiles/                   系统和工作负载策略
├── presets/                    单机、标准、高可用场景
├── tools/                      打包、签名、兼容性检查
└── tests/                      集成、断网、故障注入、兼容性测试
```

### 3.2 关键技术决策

| 边界 | 初选实现 | 限制 |
|---|---|---|
| 控制端 | Go、Cobra、YAML、JSON Schema、slog | 核心接口不依赖终端 UI，向导可用 Huh |
| 主机通道 | Go SSH、SFTP 或 SSH 流、标准输入输出 | 控制端发起连接，不在客户节点监听新端口 |
| 状态 | 纯 Go SQLite 驱动、本地事务、环境锁 | 单控制端写入，状态库不放在多机共享目录 |
| 规则与模板 | Go Template、受限 CEL 表达式 | 只开放显式函数，不允许模板直接执行系统命令 |
| 组件扩展 | 声明式 YAML 优先，复杂行为用版本化 JSON-RPC 子进程 | 核心不动态链接 Go .so；插件不得直接写状态库 |
| 云原生 | client-go、Helm SDK、OCI 制品接口 | 按需引入控制端，Runner 不携带这些 SDK |

核心只认识节点、资源、能力、依赖、操作和验证结果。插件定义业务语义，Provider 处理平台差异，Executor 决定执行时机。Provider 和插件均不得绕过调度器自行修改其他组件的资源。

## 4. 节点接入与 Linux 兼容性

### 4.1 临时 Runner

1. 校验 SSH 主机密钥。首次接入允许交互确认或预置指纹，指纹变化阻断连接。区分登录账号和提权身份，支持密钥、SSH Agent、交互密码及 sudo。
2. 通过最小远程命令识别内核和架构，选择控制端内嵌或签名包中的 Runner。标准路径需要可用的 SSH 命令执行环境及架构探测手段。可显式指定架构。禁止假设已安装 Bash、Python、rsync、curl、tar 或 jq。
3. 在权限受限、可执行的工作目录上传与校验 Runner。若临时目录 noexec，检查客户指定目录。禁止自动更改挂载策略。无法执行时报告可用的只读检查范围。
4. 通过 SSH 标准流交换带长度限制的结构化消息。握手协商协议版本、功能、架构和摘要。请求包含 runID、stepID、attempt、deadline、action 和参数，返回 changed、observed、errorCode 及脱敏诊断。大文件走独立流，校验后原子替换。
5. 默认普通权限探测，按任务申请所需权限。结束清理本次工作目录。异常断开后仅清理有本工具归属标记且无活跃任务的残留。Runner 不常驻，业务服务和持久配置独立运行。

`discover/check/plan` 允许临时上传、执行和清理探测程序，不得持久修改客户的系统配置、服务、仓库和业务数据。无临时写入权限时降级为只读 SSH 探测，无法确认的能力标记 unknown。

### 4.2 能力模型与平台选择

| 事实类别 | 采集重点 |
|---|---|
| 平台 | os-release、内核、CPU 架构及指令集、libc 类型和版本、包管理器、服务管理器 |
| 系统能力 | cgroup、namespace、内核模块、sysctl 可写性、SELinux、时间同步、重启要求 |
| 资源 | CPU、可用内存、进程限制、文件系统、挂载参数、磁盘容量和已有数据 |
| 网络 | 管理地址、业务地址、默认路由、DNS、MTU、节点互通、端口占用、防火墙、可用入口方式 |
| 部署上下文 | 云或虚拟化信息、故障域、已有服务和版本、可提权范围、离线资源可用性 |

能力取值为满足、不满足、未知，附事实来源。先依据能力匹配安装方法和制品，再使用发行版配置修正特例。架构独立于发行版，禁止由麒麟推断 ARM 或由非 ARM 推断 AMD64。必需能力未知时先补测，仍不确定则停止相关部署。

Linux Provider 按能力拆分为包管理（DNF/YUM、APT，后续 Zypper、APK）、服务（优先 systemd，后续 OpenRC）、防火墙、网络、存储、内核和用户管理。通用二进制优先解决路径差异，动态库依赖必须显式声明。容器安装仍需要宿主机运行时和内核检查。不可变系统仅开放实际可用的路径。

### 4.3 云、虚拟机与裸金属

组件声明入口、端口、存储和网络要求。已有 SLB、外部 DNS、经验证可使用的 VIP + Keepalived、HAProxy 都可作为入口实现。多网卡主机分别配置 SSH 地址、集群通信地址和对外地址。无法确认二层或云平台地址漂移能力时不自动启用 VIP。云安全组由客户管理时输出端口清单并实测连通性。

存储默认使用已挂载目录。裸盘初始化、格式化、覆盖数据必须独立计划并绑定设备稳定标识。磁盘仅凭 /dev/sdX 名称不得执行破坏性操作。

## 5. 组件协议与资源模型

### 5.1 组件包

```text
redis/
├── component.yaml             元数据、协议、能力和生命周期
├── schema.json                实例配置校验
├── defaults.yaml              默认参数
├── versions.yaml              版本、平台、依赖和制品选择
├── topology/                  节点分配与拓扑约束
├── tasks/                     安装、配置、升级、备份与移除
├── templates/                 服务与业务配置
├── tuning/                    组件提出的调优要求
├── bin/                       可选的控制端插件
└── tests/                     配置样例、预期计划和验收用例
```

```yaml
apiVersion: easydeploy.io/v1alpha1
kind: Component
metadata:
  name: redis
  version: "1.0.0"
spec:
  methods: [binary, container, helm]
  topologies:
    standalone: {nodes: 1}
    replication: {minNodes: 2}
    sentinel: {minNodes: 3}
  provides: [redis.endpoint, redis.credentials]
  lifecycle:
    install: tasks/install.yaml
    upgrade: tasks/upgrade.yaml
    backup: tasks/backup.yaml
    uninstall: tasks/uninstall.yaml
```

组件包版本、业务软件版本、引擎协议版本分别管理。示例展示目标能力，实际发布只声明通过测试的组合。加载顺序为验签、协议兼容检查、结构校验、版本选择、拓扑校验、依赖展开、资源生成。相同类型允许多个实例，端口、服务名和数据目录按实例隔离。

### 5.2 声明式与编程式扩展

普通组件通过 YAML 组合资源。第一批实现 directory、file、template、user、artifact、service、sysctl、port 和 health。后续按真实组件需求补齐 package、firewall、certificate、container、helmRelease 等。每个资源提供稳定 ID、归属、当前值、目标值、比较规则、执行动作和验证条件。

```yaml
steps:
  - id: config
    type: template
    source: redis.conf.tpl
    destination: "{{ .Paths.Config }}/redis.conf"
    mode: "0600"
    notify: [restart]
  - id: restart
    type: service
    name: "{{ .ServiceName }}"
    action: restart
    trigger: onChange
    dependsOn: [config]
```

同一服务的多次变更合并为一次重载或重启。即使配置无变化，仍要单独检查服务应处于运行状态。任意命令属于显式逃生口，必须声明前置检查、超时、成功判据、重试安全性和敏感参数，默认禁止自动重放。

复杂组件采用编译期注册的 Go 插件，统一链接到 easydeploy。控制端启动自身作为 JSON-RPC 工作进程，组件包只需提供业务制品和模板。首版方法为 Describe、Validate、Observe、Plan、Verify，特殊变更通过受控 Action 执行。插件返回资源或操作图，主程序记录和调度。跨组件依赖使用具名输出，消费者只获得所需字段和凭据引用。插件进程隔离不构成安全沙箱，只运行可信、版本锁定的插件。

### 5.3 有状态组件的操作边界

| 组件 | 首次创建 | 后续维护的关键条件 |
|---|---|---|
| Redis | 单机、主从、Sentinel 分开建模。初始主节点只选一次 | 从实际复制关系及 Sentinel 获取当前主节点。切换后重跑不得复原旧主。Cluster 分片迁移单列功能 |
| MySQL | 持久分配 server_id，确认空数据目录后初始化。主从和 MGR 使用不同流程 | 查询复制、成员、主节点及仲裁状态。无多数派时停止自动变更，禁止无条件重新 bootstrap |
| Kubernetes | 独立建模运行时、控制平面入口、首节点初始化、其余节点加入、CNI 和插件 | 核对集群身份、证书、节点健康、etcd 仲裁。控制平面逐台变更，每步验证后继续 |
| Helm | 绑定明确的集群实例、namespace、release、Chart 和 values 摘要 | 逐个记录 release 结果，失败阻断下游。应用回滚不能代替持久数据恢复 |

## 6. 计划、执行与恢复

### 6.1 计划生成

1. 归一化配置，校验实例引用、节点、拓扑和方法，锁定组件包与软件版本。
2. 探测节点和已有服务，区分已管理资源、可共享资源和未知归属。发现存量数据库默认停止初始化，单独设计 adopt。
3. 展开依赖、计算机器资源预算、合并系统策略。检查端口、目录、服务、网段及磁盘冲突。循环依赖输出完整引用链。
4. 以资源为单位执行 Observe → Diff，生成无变化、创建、修改、替换、移除、人工处理等结果。仅配置中缺失资源时默认报告孤立项，明确授权才移除。
5. 生成操作 DAG，附原因、影响节点、前后值摘要、服务中断、权限、制品、验证与补偿策略。固定输入和观测快照必须得到相同的计划摘要。
6. 保存目标环境 ID、配置摘要、状态代次、节点绑定、关键事实、插件和制品摘要、审批范围。执行前重验，不因可用内存等瞬时波动误判，关键前提改变则重新规划。

### 6.2 调度语义

同一环境只允许一个写操作。独立节点限流并发，单节点包管理、同一文件和同一服务互斥。集群操作增加最大不可用数量和健康屏障。扩容先放通已有成员所需规则，再加入并验证新成员，最后更新代理与消费者。缩容先迁移负载或数据，再退出成员并清理关联配置。

步骤状态为 pending、running、succeeded、failed、blocked、unknown、skipped。调度器先提交执行意图，再发出请求，验证成功后落库。只对可重试且幂等的操作进行有限退避重试。依赖失败时阻断下游，默认停止派发新变更并收集在途结果。

### 6.3 状态与恢复

| 记录 | 关键内容 |
|---|---|
| environments / nodes | 环境 UUID、状态代次、稳定节点 ID、机器指纹、地址和故障域 |
| instances / bindings | 组件实例、成员 ID、初始角色、端口、归属和输出引用 |
| resources | 期望摘要、最近一次验证值、变化前快照引用和资源所有者 |
| plans / runs / steps | 计划摘要、授权、执行意图、尝试次数、结果、时间和错误分类 |
| artifacts / backups | 锁定版本、内容摘要、备份位置、校验结果和恢复条件 |

默认将每个环境放在控制端独立的私有状态目录。SQLite 事务保证本地状态一致性，不能保证远端操作恰好执行一次。断线后将结果不确定的步骤标记为 unknown，恢复时先观测。若目标已满足则补记成功，若明确未执行且可重试则继续，无法判断则给出人工恢复指引。

例如 MySQL 已初始化但 SSH 回执丢失，恢复时检查实例身份、数据目录和服务状态，绝不按超时直接重做初始化。控制端迁移需导出一致性状态快照、锁文件及受保护的密钥材料，原控制端停止写入。状态丢失时禁止把已有集群当空环境。

文件变更使用临时写入、校验、保留旧版本和原子替换。回滚前检查资源未被第三方再次修改。数据库升级、成员删除和磁盘操作无通用回滚，必须声明备份、恢复演练和停止条件。卸载默认保留数据及外部资源。

## 7. 调优策略与旧版经验迁移

### 7.1 策略模型

每条策略记录 ID、来源、理由、适用条件、作用域、约束、风险等级、执行前值、验证和恢复方式。按基础、平台特例、环境、工作负载、客户策略收集要求。必需约束不得被后续默认值覆盖。最低值取最大，最高值取最小，区间无交集或精确值冲突时停止并展示所有来源。推荐项允许客户覆盖。内核不支持某项时，必需项报错，可选项记录跳过原因。

```yaml
id: elasticsearch.max-map-count
when: '"elasticsearch" in node.componentTypes'
scope: node
resource:
  type: sysctl
  key: vm.max_map_count
  minimum: 262144
severity: required
verify: readback
```

示例阈值取自旧配置，迁移时需按组件版本复核。优先使用实例级服务限制和独立配置片段。主机共享参数由单一资源负责，多组件引用时记录所有使用者。最后一个使用者卸载后，仅在当前值仍为工具写入值且策略允许时恢复。

资源预算先扣除系统、已有负载和客户保留量，再满足组件最低要求，剩余部分按预设分配。MySQL Buffer Pool、Redis maxmemory、JVM heap 和 K8s 可调度资源分别考虑进程额外开销，避免重复分配。无法满足最低值时阻断计划并给出缺口。

### 7.2 旧版参考索引

| 旧实现 | 提取内容 | 新版处理 |
|---|---|---|
| [部署机初始化](installer/init.sh) | 发行版、架构与依赖 | 内嵌 Runner 与能力探测，禁止全局搬走原软件源 |
| [配置流程](installer/deploy/parser/parser.py)、[主机分组](installer/deploy/parser/ansible_zone.py) | 跨环境变量、节点分配、服务地址 | 具名实例输出、稳定绑定、显式依赖 |
| [编排入口](installer/ansible/product.yml)、[扩容](installer/deploy/commands/service_scaleup.py) | 角色顺序、白名单、关联服务重配 | 拓扑约束、DAG、变更通知和健康屏障 |
| [事实与内存等级](installer/ansible/roles/always/tasks/main.yml)、[MySQL 模板](installer/ansible/roles/mysql/templates/my.cnf.j2) | 内存分级与 InnoDB 参数 | 用原分级建立回归样例，再引入混部预算 |
| [系统准备](installer/ansible/roles/common/tasks/prepare-system.yml)、[内核参数](installer/ansible/roles/common/tasks/os-sysctl-limit.yml)、[服务调优](installer/ansible/roles/common/tasks/os-systemd.yml) | 麒麟 NSS、文件句柄、网络、日志、DHCP 等 | 逐条确认适用条件，删除无依据的全局副作用，写入后回读 |
| [Redis](installer/ansible/roles/redis/tasks/main.yml)、[MySQL](installer/ansible/roles/mysql/tasks/main.yml) | 主从、哨兵、MGR、代理、备份 | 组件专属生命周期与真实角色观测 |
| [K8s 准备脚本](installer/ansible/roles/internal/kubernetes/files/k8s-installer/k8s-prepare.sh)、[默认值](installer/ansible/roles/internal/kubernetes/defaults/main.yml) | 运行时、网络、镜像、内核及架构差异 | 将系统操作归回 Provider，版本和镜像归入制品清单 |
| [离线分发](installer/ansible/roles/repo/tasks/prepare-packages.yml)、[Helm 配置](installer/deploy/parser/helm_zone.py) | 离线包、Chart 和参数 | 按节点解析制品，绑定集群和 release |

建立迁移清单，逐项标记保留、按条件调整、淘汰或待实测。每项附旧文件位置、新实现、验收用例和理由。无需逐行翻译旧任务。旧目录不参与打包、插件扫描、测试执行或密钥导入。

## 8. 离线交付与安全边界

### 8.1 制品流水线

1. 联网准备机根据配置和目标平台集合执行 `easydeploy bundle build -f cluster.yaml --platforms linux/amd64,linux/arm64`。离线现场可先导出脱敏事实清单，带回准备机精确解析依赖。
2. 递归锁定 Runner、组件包、独立插件、二进制、RPM/DEB 依赖、OCI 镜像、Chart 和模板。记录版本、来源、平台约束、大小、摘要和签名。校验多平台镜像的实际目标架构。
3. 按内容摘要去重，生成签名清单与 .edbundle。信任根独立配置。支持本地目录和包文件，后续添加 HTTP、OCI、S3 来源。禁止安装阶段解析 latest。
4. 进入现场先离线验证签名、完整性、磁盘余量和依赖闭包。资源缺失时列出节点及缺项，任何持久变更前退出。离线模式禁用公网回退，包括软件包脚本、Chart 依赖和镜像拉取。
5. 仅分发每台机器缺少的内容，支持续传和最终摘要校验。系统包使用隔离仓库配置。K8s 可选择预导入镜像或内部镜像仓库，检查实际启动时不会请求公网。

### 8.2 权限、凭据和审计

- 控制端优先使用 SSH Agent、系统密钥存储或受保护的外部凭据引用。离线生成的口令和证书私钥加密保存，解锁材料与状态备份分离。重跑复用已有凭据，轮换需单独操作。
- 日志、计划、错误、命令行历史、插件输出和诊断包禁止包含明文秘密。仅向有需要的步骤短时提供解密内容，敏感配置限制文件权限。
- 审计记录操作人、时间、环境、计划摘要、节点、变更原因和验证结论。重启、网络切换、成员移除和数据销毁明确列出影响范围。通用自动确认不得覆盖数据销毁授权。
- 诊断包默认只收集脱敏事实、版本、依赖图、失败原因与必要日志，留在本地供工程师检查。

## 9. 分阶段开发计划

按验收结果推进。前期优先证明可部署、可重跑、可恢复，再扩展组件与发行版。每阶段都交付代码、自动化用例、可复现命令和对应的测试记录。阶段编号表示依赖顺序，暂不承诺日历工期。

### P0 · 工程基线与参考样例

- 在根目录初始化 Go module、构建脚本、CLI 和 Runner 入口。先验证控制端及 linux/amd64、linux/arm64 Runner 独立构建。建立版本、协议号和制品摘要输出。
- 定义配置 Schema、归一化规则、节点 ID、错误码和脱敏规范。准备单机、两机主从、三机高可用、外部数据库、混合架构五类脱敏样例。
- 建立旧版经验清单和测试环境快照。优先整理 Redis、公共系统调优和离线依赖。构建上下文使用明确白名单。
- **验收**：不依赖 installer 即可构建。合法配置稳定展开，重复节点、无效引用和未知字段明确报错。发布物不包含旧目录、凭据或测试私钥。

### P1 · SSH、Runner 与主机发现（依赖 P0）

- 实现本机和远程通道、指纹校验、sudo、临时目录检查、协议协商、上传、校验及清理。
- 完成 discover、check、结构化报告和基础平台匹配。先覆盖一台 RPM 系及一台 DEB 系最小化虚拟机，再增加真实 ARM64 环境。
- **验收**：目标端无 Python、rsync、curl 时正常探测。指纹变化、权限不足、架构不符、noexec 和掉线可区分。探测前后系统配置及服务状态不变。

### P2 · 计划与可靠执行（已验收）

- 实现资源接口、本地状态库、环境锁、DAG、并发上限、风险审批、超时、恢复和 JSON 日志。先用文件、小型测试服务和健康检查贯通。
- 实现本地签名资源包、摘要缓存、离线预检和按需传输，供后续真实组件直接使用。
- **验收**：第二次 apply 无变更、无重启。修改受管文件可识别漂移。模拟写入后断线、进程退出、重复执行、并发申请环境锁、计划过期和资源损坏，结果符合第 6 节规则。

### P3 · 首个完整组件 Valkey（已验收）

本阶段按最新需求采用 Valkey 9.2.2。上文 Redis 示例保留为设计参考。实际使用的协议、参数、支持范围和限制见 [P3 文档](docs/P3.md)。

- 实现组件加载、Schema、模板、版本选择、拓扑和健康检查。先交付 binary + systemd 单机，再加入主从、Sentinel、代理和具名多实例。
- 完成最小向导、install、status、resume 和保留数据的 uninstall。通过独立测试组件包验证扩展协议。Redis Cluster 分片模式另设后续用例。
- **验收**：全断网完成单机、两机主从和三机 Sentinel。验证写入与复制、故障切换、地址列表重排、重复部署和中途失败恢复。新增测试组件无需重编译核心。

### P4 · 调优与平台扩展（已实现，按平台分级验收）

使用同一 Valkey 9.2.2 签名包。五种 ARM64 发行版与 Debian AMD64 转译环境完成部署和重启验证。Rocky 8.10 运行库不兼容，麒麟仅模拟能力测试。[平台矩阵和复现步骤](docs/P4.md)记录实际验证边界，另见[旧版公共角色迁移清单](docs/P4-migration.md)。

- 迁移公共策略、RPM/DEB 包管理、时间同步、日志、网络、防火墙及系统服务。建立客户自定义策略与参数冲突报告。
- 将同一 Valkey 包扩展到 Rocky、CentOS、麒麟、Ubuntu、Debian、openEuler 的优先组合，逐个登记差异和未支持原因。
- **验收**：客户已有仓库和无关服务不被覆盖。调优兼容、冲突、缺失内核参数、重启后持久化、卸载共享资源均有用例。原有每项公共调优均有迁移结论。

### P5 · MySQL 与复杂插件（已实现，按下列边界验收）

采用 [JSON-RPC v1](docs/P5-plugin.md)。实际入口为 `easydeploy plugin OPERATION`，每个部署管理一个实例。MySQL 8.4.8 和 8.4.9 的二进制模式、切主、三节点组复制和单业务库逻辑备份见 [P5 部署说明](docs/P5.md)。成员增减验收覆盖第三台已绑定机器退出与重新加入，升级覆盖 MGR 8.4.8 至 8.4.9。

- 固化 JSON-RPC 协议和插件 SDK。实现单机、主从、三节点 MGR、健康代理、备份及隔离恢复，接入外部 MySQL。完成 server_id 绑定与内存预算。
- 分开实现初始化、加入成员、滚动升级和成员退出。变更前核对版本兼容性、备份及复制状态。
- **验收**：写入样例数据后切换主节点、重启控制端、增减成员，核查数据和身份。已有数据目录、重复 ID、失去仲裁、复制异常和备份不可用均阻断相关危险操作。实际恢复备份并比对数据。

### P6 · Kubernetes 基础设施（已实现，复用 P5 插件协议）

[部署手册](docs/P6.md) · [验收记录](docs/P6-acceptance.md)。本阶段以 IPv4、外部四层入口、固定控制平面、预登记 Worker 和本地动态卷为范围。云网络按模拟环境验收。

- 分离 containerd、kubeadm、控制平面入口、CNI、DNS、存储和附加组件。实现单机、三控制平面、独立 Worker 和外部 LB。准备离线镜像、证书和加入凭据的生命周期管理。
- 完成节点扩缩容、排空、健康等待、etcd 备份和分步升级。多网卡与云网络单列用例。
- **验收**：断网初始化后验证节点 Ready、跨节点 Pod 通信、DNS、Service 和声明的存储能力。模拟首节点初始化后掉线、加入失败、单控制平面宕机。验证恢复不重复建群，升级保持仲裁。

### P7 · Helm 与中间件迁移（首批五项已实现）

[部署手册](docs/P7.md) · [验收记录](docs/P7-acceptance.md)。使用一个命名空间内的 release 依赖图，主机与 Kubernetes 保持独立部署状态。迁移范围是单实例部署和运维，存量业务数据迁移及其余组件另行安排。

- 集成 Helm SDK、已有 kubeconfig 和新建集群输出。支持离线 Chart、values 差异、等待、逐 release 验证与回滚。
- 优先迁移 MinIO、RabbitMQ、Elasticsearch、Prometheus、Grafana，再根据客户实际使用范围处理 Kafka、ZooKeeper、GlusterFS、OpenResty 等。明确每个组件支持的安装方式和生命周期。
- **验收**：部署一套 K8s + 主机数据库 + Redis + Helm 监控的混合环境。单个 release 失败可定位，依赖项暂停，无关实例不被重装。外部数据库未发生管理操作。

### P8 · 交付与发布（依赖 P7）

[发布流程](docs/P8-release.md) · [客户手册](docs/P8.md) · [支持矩阵](docs/P8-support.md) · [插件指南](docs/P8-plugin.md) · [升级恢复](docs/P8-upgrade.md) · [验收证据](docs/P8-acceptance.md)

- 完善多平台离线打包、增量更新、组件仓库、签名验证、插件作者指南、客户操作手册、故障诊断与控制端迁移。
- 发布各平台和组件的实测支持表、已知限制、版本锁文件、恢复手册及独立升级说明。未验证的组合不得标注为生产支持。
- **验收**：独立工程师仅凭发布物和手册，在全新断网环境完成预检、安装、扩容、升级、故障恢复、状态迁移与保留数据卸载。交付包中不得含客户环境信息。

### P9 · Kubernetes 多版本、双架构和一致性认证（依赖 P6、P8）

[P9 部署与验收](docs/P9.md) · [双架构一致性测试](https://github.com/feranwq/easydeploy/actions/runs/52691022316)

**目标**：由 EasyDeploy 在原生 Linux AMD64、ARM64 上部署上游 Kubernetes。每组测试记录版本、架构、环境、安装结果及一致性结果。首轮目标是 1.37.4、1.38.0 各两种架构，保留 1.34.0 → 1.34.3 旧包回归。版本窗口按 [CNCF 要求](https://github.com/cncf/k8s-conformance/blob/master/faq.md) 在提交前复核。

| 阶段 | 实施内容 | 完成条件 |
| --- | --- | --- |
| P9.1 项目准备 | 确认权利人、Apache-2.0 许可和第三方声明，整理英文文档、Logo、贡献指南、维护联系人 | 发布主体确认许可及签署权限，文档可从空白环境复现 |
| P9.2 版本管理 | 按组件版本及节点架构选择 kubeadm、kubelet、kubectl、运行时和镜像，检查签名包完整性，保留原有升级保护 | 版本、架构或制品不匹配时拒绝执行，改 YAML 不能绕过升级流程 |
| P9.3 部署矩阵 | 在独立临时虚拟机执行四组打包、验签、SSH 安装、verify 和重复预览，记录 API、节点版本和就绪状态 | 每组使用真实内核和对应 CPU，重复计划零变更，容器模拟及交叉编译单列 |
| P9.4 一致性 | 在上述集群运行 Sonobuoy certified-conformance，保留目标版本的官方 e2e.log 和 junit_01.xml，失败时定位并重测 | 不过滤、不跳过必测项，核对完整结果，工具启动或部分用例成功均不算通过 |
| P9.5 申请 | 按 [提交规范](https://github.com/cncf/k8s-conformance/blob/master/instructions.md) 准备 Installer 类型 PRODUCT.yaml、复现说明和测试结果，逐版本审查 | 经授权签署协议及提交 PR，获批后再使用认证标志 |
| P9.6 持续维护 | 每个新次版本更新矩阵，发布前复测，按认证窗口滚动续期 | 追踪版本、构建、制品摘要、测试时间和结果链接，年度复核 |

[P9 申请准备与复现](docs/cncf/README.md)已整理许可证、英文材料与按次版本生成草稿的命令。[v0.9.0-rc.1 的四组发布制品复测](docs/P9.md)已通过。申请前仍需确认权利人、签署主体和公开邮箱。

测试仅使用专用临时节点，控制端状态、SSH 私钥、kubeconfig、etcd 快照不得公开。自动化测试与认证提交分开，未通过的组合逐项记录。首轮新版本范围为全新安装，跨次版本升级、混合架构、HA 及生产环境验收需独立取证。

## 10. 兼容性矩阵与发布门槛

| 覆盖层次 | 首批目标 | 后续扩展 |
|---|---|---|
| 控制端 | Linux amd64、arm64 | macOS 等工程师常用系统 |
| 目标端 | Rocky 8/9/10、CentOS 7 与 Stream、麒麟 V10、Ubuntu 22.04/24.04、Debian 12/13、openEuler | RHEL、AlmaLinux、Anolis、Alibaba Cloud Linux、UOS、SUSE、Alpine |
| 架构 | amd64、arm64 | 按可获得的硬件和组件制品评估 LoongArch、RISC-V |
| 环境 | 最小化虚拟机、云主机、裸金属、完全断网 | 混合架构、受限网络、只读系统、非 systemd |
| 场景 | 单机、两机主从、三机高可用、外部服务 | 多集群、多故障域、异构存储与网络 |

以上是测试候选集。每条支持记录必须绑定系统小版本、内核、架构、组件版本、拓扑、安装方法、引擎构建号和测试日期。区分未测、仅探测、部署通过、生命周期通过、不支持。老系统可以只提供探测或部分组件，禁止用跳过关键检查换取绿色结果。

- **每次提交**：配置和协议兼容、计划快照、循环依赖、资源差异、策略合并、脱敏和故障注入单测。
- **合并前**：最小 RPM 与 DEB 虚拟机端到端验证，包含重复执行、SSH 中断和离线缺包。容器测试可用于快速反馈，内核、systemd、重启和网络验证使用独立机器。
- **版本发布前**：对声明支持的组合执行安装、重跑、恢复、升级、卸载和业务读写验证。保留执行报告、失败现场摘要、制品清单和已知例外。没有真实 ARM 或国产系统证据时保持未测标志。

## 11. 首轮开发任务单

首轮以 P0 和 P1 为限，目标是让工程师拿一个可执行文件，安全地得到客户机器的兼容性报告。

- [x] 定义 Go module 路径、工具链版本、构建目标及可复现的版本元数据。
- [x] 实现 `version`、`validate` 和 Deployment 样例，固定 YAML 到归一化模型的测试结果。
- [x] 定义 NodeFacts、Capability、Transport、Runner 请求与响应，建立本机模拟通道。
- [x] 打通 SSH 主机密钥校验、提权、Runner 架构选择、握手和异常清理。
- [x] 实现 `discover` 与 `check`，同时输出表格和脱敏 JSON。
- [x] 在 SSH 会话无法调用 Python 的 RPM、DEB 环境及可获得的 ARM64 机器上验证，保存首份兼容性报告并标明缺测项。
- [x] 评审探测结果能否支撑 Redis 的平台选择、端口、数据目录和资源检查，再进入 P2。

后续需求以新增组件、Provider 或策略为首选扩展点。需要修改核心协议时，记录触发场景、对旧组件包的影响、协议版本和迁移办法。
