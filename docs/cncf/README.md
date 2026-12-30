# EasyDeploy 的 Kubernetes 一致性申请

[English reproduction template](reproduce.md.tmpl) · [产品信息模板](PRODUCT.yaml.tmpl) · [测试矩阵](../P9.md) · [CNCF 提交说明](https://github.com/cncf/k8s-conformance/blob/master/instructions.md)

**当前状态为测试通过、材料待确认、尚未申请。** EasyDeploy 通过 SSH 安装上游 Kubernetes，申报类别为 `installer`。本目录用于准备 Certified Kubernetes 一致性申请。项目加入 CNCF 的流程另行处理。

## 从原始报告生成草稿

从仓库根目录执行。下载需要 GitHub CLI 和对应仓库的 Actions 读取权限。工作流仅保留产物 14 天，过期后使用已归档的同一次运行原件，缺失时重新测试。

```sh
mkdir -p dist
gh run download 52771415313 -R feranwq/easydeploy -D dist/p9-52771415313
(cd dist/p9-52771415313 && shasum -a 256 -c ../../docs/P9.sha256)
go run ./tests/p9 prepare dist/p9-52771415313 dist/cncf-v0.9.0-rc.1 amd64
```

Linux 也可使用 `sha256sum -c`。已有原件时跳过下载。生成器按 tested 目录固定被测产品版本与摘要，只读取本轮审核过的证据，检查 Linux 控制端的版本和发布摘要、原始文件摘要、API Server、两个 kubelet 的版本和架构、JUnit 一致性用例以及 e2e 日志。它要求输出目录尚不存在。改用 `dist/cncf-arm64 arm64` 可复核另一架构。两组都保留备查，每个次版本选一份完整结果，切勿拼接。

| 目录 | 原始结果 | 拟用 PR 标题 |
| --- | --- | --- |
| `v1.37/easydeploy/` | 1.37.4，462 项通过 | Conformance results for v1.37/easydeploy |
| `v1.38/easydeploy/` | 1.38.0，467 项通过 | Conformance results for v1.38/easydeploy |

每个目录仅含英文复现说明 README.md、PRODUCT.yaml、原始 e2e.log 和 junit_01.xml。复现说明包含可在独立仓库运行的 GitHub Actions 工作流。测试用两台共享宿主内核的容器节点，使用可联网的临时 VM。保留完整的 [运行记录](https://github.com/feranwq/easydeploy/actions/runs/52771415313) 和摘要，供审查者核对范围。

## 提交前逐项确认

- [ ] 权利人确认 [Apache-2.0](../../LICENSE)、[署名](../../NOTICE) 和 [第三方声明](../../THIRD_PARTY_NOTICES.md)，核对可公开的源码、依赖、英文文档和发行物。发布后从干净环境复现。
- [ ] 查阅 [FAQ](https://github.com/cncf/k8s-conformance/blob/master/faq.md)、[参与条款](https://github.com/cncf/k8s-conformance/blob/master/terms-conditions/Certified_Kubernetes_Terms.md) 和 [参与表](https://github.com/cncf/k8s-conformance/blob/master/participation-form/Certified_Kubernetes_Form.md)。由有权签字的人按官方流程签署并确认备案。社区项目按 FAQ 核实签署身份。首次公开使用认证标志前复核条款中的 90 天要求。
- [ ] 在两份 PRODUCT.yaml 中将 `PENDING_SIGNED_APPLICANT` 替换为与参与表完全一致的主体，将 `CONTACT_PENDING` 替换为获准公开、有人维护的邮箱。确认所有 URL 可匿名访问。可选 [SVG 字标](easydeploy.svg) 经确认并公开托管后再填写 `product_logo_url`。
- [x] 已核实 [v0.9.0-rc.1](https://github.com/feranwq/easydeploy/releases/tag/v0.9.0-rc.1) 对应提交 `a8755c9222cd7c60923ae4d3efd490724ebfb047`。四组均使用公开的 Linux 二进制，已比对版本、摘要和上游完整必测清单。草稿按该预发布版填写，后续正式版需独立取证。
- [ ] 按提交当天的支持窗口检查各次版本。重新测试时同步更新工作流、[校验器](../../tests/p9/check.go)、[生成器](../../tests/p9/prepare.go)、两份模板与 [证据摘要](../P9.sha256)。用上游测试清单核对必测项，不能只看总数。
- [ ] 审阅原始日志和 XML，检查敏感信息。若有泄露风险，先处置并在干净环境重测。禁止编辑原始报告或上传私钥、kubeconfig、集群快照及完整 Sonobuoy 归档。
- [ ] 获授权后从 [上游仓库](https://github.com/cncf/k8s-conformance) 最新默认分支分别创建两个分支，各复制一个目录，每个 PR 仅一个提交、一个版本、一个产品、四个文件。检查上游 CI 及评审反馈。获批并满足条款后才使用相应认证标志。
