# 插件作者指南

控制端 JSON-RPC v1 通过独立的受信进程执行，目标机无需安装 SDK。使用源码 pkg/plugin/rpc.go 的 Serve，处理函数签名为 func(method string, p plugin.Request) (plugin.Result, error)。参考 cmd/ed-mysql、cmd/ed-kubernetes 和 cmd/ed-helm。

1. 确定组件类型、支持平台、拓扑、安装方式及生命周期。一个环境仅绑定一个插件，支持多个子实例时在内部构建有序依赖图，拒绝循环与未知节点。
2. 用 Describe 返回与类型一致的 Name 和动作列表。Validate 严格校验 Deployment、凭据引用和上次 State 的环境绑定。Observe 只读采集机器、集群、实例身份和健康。Plan 仅输出稳定动作和非敏感前置条件。不要把随机值或内存波动放进审批摘要。
3. 只在 Action 变更，逐步匹配 Step、复核身份与授权。依赖异常时停止下游。操作成功后返回非敏感 State，让核心原子提交状态和事件。不要直接写 SQLite。Verify 回读业务结果，不确定时停止，重跑原命令先探测现场。
4. 进程的 stdin/stdout 只承载 JSON 消息。凭据只通过私有文件或 agent 引用；诊断、错误、状态和参数均不得打印口令。插件具备控制端权限，没有沙箱。拒绝网络回退和未签名输入。
5. 按 类型-plugin-操作系统-架构 命名二进制，放入独立制品目录。用 bundle build INPUT OUTPUT KEY 构建，bundle verify OUTPUT PUBLIC_KEY 校验。登记版本、上游来源和信任根。当前 release pack 只允许四套已登记的组件，新类型还要补充源码白名单、模板和受审清单。
6. 至少验证正常安装、重复执行、错误签名、离线缺包、身份漂移、部分失败、恢复、升级和保留数据策略。记录未覆盖平台。业务数据与控制端状态分别备份。
