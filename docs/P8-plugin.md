# 插件作者指南

插件是 internal/plugins 下的 Go 包。每个包实现 New() plugin.Handler 并在 internal/plugins/registry.go 登记。构建 easydeploy 时静态链接所有实现，无需维护插件可执行文件。每次操作由同一 easydeploy 启动自身的独立工作进程，保留超时终止与状态隔离。内部协议见 pkg/plugin/rpc.go。控制端不会执行离线包中的旧版插件。

1. 确定组件类型、支持平台、拓扑、安装方式及生命周期。一个环境仅绑定一个插件，支持多个子实例时在内部构建有序依赖图，拒绝循环与未知节点。
2. 用 Describe 返回与类型一致的 Name 和动作列表。Validate 严格校验 Deployment、凭据引用和上次 State 的环境绑定。Observe 只读采集机器、集群、实例身份和健康。Plan 仅输出稳定动作和非敏感前置条件。不要把随机值或内存波动放进审批摘要。
3. 只在 Action 变更，逐步匹配 Step、复核身份与授权。依赖异常时停止下游。操作成功后返回非敏感 State，让核心原子提交状态和事件。不要直接写 SQLite。Verify 回读业务结果，不确定时停止，重跑原命令先探测现场。
4. 进程的 stdin/stdout 只承载 JSON 消息。凭据只通过私有文件或 agent 引用；诊断、错误、状态和参数均不得打印口令。插件具备控制端权限，没有沙箱。拒绝网络回退和未签名输入。
5. 使用 bundle build INPUT OUTPUT KEY 和 bundle verify OUTPUT PUBLIC_KEY 管理第三方资源和配置模板。组件包不包含控制端插件。新增组件时同步更新内置注册表、脚本、组件目录、发布白名单与示例。测试运行 sh tests/smoke.sh。
6. 至少验证正常安装、重复执行、错误签名、离线缺包、身份漂移、部分失败、恢复、升级和保留数据策略。记录未覆盖平台。业务数据与控制端状态分别备份。
