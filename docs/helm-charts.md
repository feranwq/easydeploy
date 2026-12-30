# 按部署文件接入 Helm

从 [Bitnami NGINX 示例](../examples/helm-bitnami.yaml) 开始。每个环境管理一个 namespace。只接入可信 Chart，模板有权创建 Kubernetes 资源。旧版五组件包继续使用 [P7](P7.md) 的命令与配置。

## 只在环境里配置一次

- `config.global` 除 `domain` 和 `ingress` 外传入 Bitnami 的 `global`。例如 `imageRegistry`、`imagePullSecrets: [registry-auth]` 和 `defaultStorageClass`。旧写法 `storageClass` 在未指定新字段时转成 `defaultStorageClass`。具体支持由 Chart 决定。
- `global.ingress.enabled: true` 为声明了顶层 ingress 的 Bitnami Chart 配置 `<release>.<domain>`。无入口的 Chart 跳过。共享配置包含 `ingressClassName`、`annotations`、`tls.enabled` 和 `tls.secretName`。TLS 通过 `extraTls` 引用已有 Secret。提前准备 namespace、证书、域名解析、Ingress Controller、存储类和拉取凭据。
- 单个 release 可以设 `ingress: {enabled: false}`，或 `ingress: {hostname: portal.example.com}`。多入口使用下方的 `ingresses`，键为 Chart values 的实际路径，默认域名前缀取路径去掉末尾的 `.ingress`。同一域名跨 release 会报错。
- 覆盖顺序从低到高为公共配置、release 入口配置、`valuesFiles` 数组中的文件、内联 `values`。对象递归合并，数组整体替换。文件相对于部署文件，限同目录及子目录。凭据使用已有 Secret 引用。
- `provider: generic` 可在环境或 release 级设置。仅向已声明 global 对象的 Chart 传递公共 global。可在 values 中直接配置原生入口，或指定 Service 与数字端口，由插件追加一个同 namespace、路径为 `/` 的 Ingress，随 Helm revision 升级及回滚。两种方式选其一。

下面是两种 release 写法，替换成本地已有的 Chart 和服务名后放进 `config.releases`。

```yaml
- name: metrics
  chart: charts/monitoring.tgz
  ingresses:
    prometheus.ingress: {}
    alertmanager.ingress: {hostname: alerts.apps.example.com}
- name: portal
  provider: generic
  chart: charts/portal.tgz
  dependsOn: [metrics]
  valuesFiles: [values/portal.yaml]
  ingress: {service: portal-http, port: 8080}
```

## 制作与部署

准备机只需 EasyDeploy 和用于导出镜像的 Docker。OCI 输入要求版本与 Chart tgz 的 SHA-256，示例已固定两者。也可指定相对路径的本地 tgz，子 Chart（含 common）须已包含在归档中。检查镜像仓库是否仍提供所选版本，需要时调整 values 指向可用的兼容镜像。镜像使用带 tag 的引用。准备机可改用 `--assets ./inputs`，从 `inputs/helm/*.tar` 读取每个文件一个 tag 的 docker save 归档。此时配合本地 tgz 可断网打包。

```sh
easydeploy package helm -f site.yaml --image-arch arm64 -o offline
# 现场，用独立渠道核对公钥
easydeploy release unpack offline/full.edrelease media offline/release.pub
easydeploy release verify media offline/release.pub
# 在每台 Linux 节点先检查，再使用输出的摘要批准镜像导入
easydeploy bundle load-images media/dist/helm.edbundle media/dist/helm.pub
easydeploy bundle load-images media/dist/helm.edbundle media/dist/helm.pub --approve "$BUNDLE_DIGEST"
# 控制端
helm_site() {
  easydeploy plugin "$@" -f site.yaml --bundle media/dist/helm.edbundle --trust media/dist/helm.pub
}
helm_site render
helm_site install
helm_site install --approve "$PLAN_DIGEST"
helm_site verify
helm_site upgrade --member web
helm_site rollback --member web --target-version 1
```

升级和回滚同样要复核各自的计划，再追加 `--approve` 与当次摘要执行。保留状态目录、历史镜像及证书。控制端 kubeconfig 用绝对路径，权限 0600。部署文件与 values 文件单独交付，离线端保留相同的 chart 字段，无需复制源 tgz 或访问 OCI。现场修改 values 后先运行 render，新增镜像或更换 Chart 必须重新打包。

`--image-arch` 默认取准备机架构，单包支持一种 Linux 节点架构（amd64 或 arm64）。`--platform` 独立选择控制端。镜像首次从可信来源取得后锁定归档、tag 和配置摘要。部署预检使用节点上报的 tag，镜像 ID 由 load-images 核对。常规工作负载的容器与初始化容器强制使用 Never。带镜像的运行钩子需自行设置 Never。模板预览假定首次安装，依赖在线 lookup、动态生成镜像或由 Operator 额外拉取镜像的 Chart 需要单独评估。

如果刚完成导入却提示节点未上报镜像，先核对 `crictl images` 与 `kubectl get nodes -o jsonpath='{.items[*].status.images[*].names}'`。等待 kubelet 更新后重新生成计划。节点镜像数量较多时需检查 kubelet 的 `nodeStatusMaxImages`。无需为刷新清单重启生产节点。
