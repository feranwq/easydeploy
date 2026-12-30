// Package easydeploy contains only public, versioned inputs for offline delivery.
package easydeploy

import "embed"

//go:embed release/components.lock.json release/reviewed.json
//go:embed docs/P8.md docs/P8-support.md docs/P8-plugin.md docs/P8-upgrade.md
//go:embed examples/valkey-standalone.yaml examples/valkey-sentinel.yaml examples/valkey-replication.yaml
//go:embed examples/mysql-standalone.yaml examples/mysql-replication.yaml examples/mysql-mgr.yaml examples/mysql-external.yaml
//go:embed examples/kubernetes-single.yaml examples/kubernetes-multi.yaml examples/kubernetes-ha.yaml examples/helm.yaml examples/helm-bitnami.yaml docs/helm-charts.md
//go:embed components/valkey.sha256 components/mysql/rpm.sha256 components/valkey/*.tpl components/valkey/valkey.component.yaml components/valkey/valkey.schema.json
//go:embed components/helm/catalog components/helm/templates/main.yaml components/helm/images-arm64.lock
var Media embed.FS
