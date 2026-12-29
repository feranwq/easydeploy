# 控制端插件协议 v1

[Go SDK](../pkg/plugin/rpc.go) 和 [MySQL 实现](../cmd/ed-mysql/main.go) 采用 JSON-RPC 2.0。每次 CLI 命令启动一个受信进程，生命周期内顺序调用。控制端先验签、校验全部制品，再按组件类型、控制端 OS 和架构选择可执行文件。例如 mysql-plugin-linux-arm64。类型来自 spec.components，核心不按数据库名称调度。

插件与部署者权限相同。进程隔离没有沙箱保证，只有信任发布者时才可使用该包。密钥内容由插件在运行时按引用读取，不经 argv、计划或 RPC 结果传递。插件禁止直接写 SQLite。

## 消息

stdin 与 stdout 各承载一条 JSON 对象流。每个请求与响应各占一行，stdout 不能输出调试文本。请求 id 是递增正整数，不支持批处理和通知。外层字段为 jsonrpc、id、method、params。响应含原 id 以及 result 或 error。无效协议返回 -32600，未知方法返回 -32601，插件业务错误返回 -32000。控制端拒绝错配响应和版本。单次命令的响应流总上限 16 MiB，备份和二进制走独立数据流。

| params 字段 | 约定 |
|---|---|
| Protocol | easydeploy.plugin/v1 |
| EnvironmentID | 环境首次创建时生成的稳定标识 |
| Deployment | 原始 YAML 字节，JSON 使用 Base64。只在配置中写入凭据引用 |
| Assets | 已验签的逻辑文件名到本地缓存路径的映射，文件名为 SHA-256 |
| Operation、Member、Backup、Version | 业务动作、目标节点、备份绝对路径和目标版本 |
| State | 核心上次成功提交的 JSON 状态，首次为 null |
| Step | 当前获准的单个操作标识，仅 Action 使用 |

result 的 Protocol 由 SDK 注入。Name 必须与组件类型一致。Actions 表示能力列表或按顺序执行的操作图，Report 为公开报告，State 是等待提交的新状态。状态中只放非敏感绑定、文件摘要和必要元数据。

## 方法与执行顺序

1. Describe 返回插件名称及能力。Validate 校验拓扑、字段、版本、绑定和本地输入。
2. Observe 采集现场身份、复制状态、角色和资源。status 到此结束。verify 还会执行 Verify。
3. Plan 返回操作序列和稳定的前置条件。将可变的容量与统计数据放在 Observe，稳定的目标和身份放在 Plan。预览阶段禁止写目标系统。
4. 用户携带 --approve 重跑。核心重新生成计划，对比包含环境代次、请求、配置、包摘要、动作与稳定报告的审批摘要。核心在每个 Action 前写运行事件，成功后把绑定与完成事件一起提交。插件按顺序核对动作，变更前重查现场。
5. Verify 回读实际状态，验证身份、可用性和目标角色。执行中断后重新调用原动作预览，依据已提交状态和现场决定下一步。不要直接重放失败的 SQL。当前插件使用独立的操作检查点，P2 的 resume 和 abandon 不操作插件任务。可执行 easydeploy logs RUN_ID 查看审计事件。

新插件可实现 `func(method string, p plugin.Request) (plugin.Result, error)`，从 main 调用 `plugin.Serve(os.Stdin, os.Stdout, handler)`。处理函数需保持当次命令内的计划和现场连接。所有方法均须避免在错误、状态或报告中包含口令。参见 [RPC 往返、拒绝未授权动作与协议错误测试](../pkg/plugin/rpc_test.go)。
