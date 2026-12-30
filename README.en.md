# EasyDeploy

[简体中文](README.md) · [Download](https://github.com/feranwq/easydeploy/releases/tag/v0.9.0) · [Examples](examples/) · [Contributing](CONTRIBUTING.md) · [License](LICENSE)

**Deploy Kubernetes, MySQL, Valkey and Helm applications from one executable.** Prepare a signed kit on a connected machine, carry it into an isolated network and review each change before applying it.

EasyDeploy connects to Linux machines over SSH and manages existing Kubernetes clusters through a kubeconfig. The controller includes its plugins and Linux runners. Hosts need no Python, Ansible or persistent EasyDeploy agent.

## Choose a starting point

| Workload | Deployment options | Day-two operations |
| --- | --- | --- |
| [Kubernetes](docs/P6.md) | [Single node](examples/kubernetes-single.yaml), [workers](examples/kubernetes-multi.yaml), [three control planes](examples/kubernetes-ha.yaml) | Join and drain workers, snapshot etcd, renew certificates |
| [MySQL](docs/P5.md) | [Standalone](examples/mysql-standalone.yaml), [GTID replication](examples/mysql-replication.yaml), [three-member MGR](examples/mysql-mgr.yaml) | Switch primary, manage members, back up and restore a database |
| [Valkey](docs/P3.md) | [Standalone](examples/valkey-standalone.yaml), [replication](examples/valkey-replication.yaml), [Sentinel](examples/valkey-sentinel.yaml) | Inspect roles and health, uninstall while retaining data |
| [Helm](docs/P7.md) | MinIO, RabbitMQ, Elasticsearch, Prometheus and Grafana | Preview changes, upgrade and roll back individual releases |

The linked operation guides are in Chinese. This page covers the initial deployment in English.

## Try Valkey

### 1. Prepare the kit

Download the controller for your preparation machine, verify the file against the release's `assets.sha256`, rename it to `easydeploy` and run the following in a private directory. No checkout, Go installation or packaging script is required.

```sh
chmod +x easydeploy
./easydeploy package valkey -o cache-kit
```

The controller downloads and checks upstream binaries, signs the kit and verifies it by unpacking it. Back up the signing key separately. Transfer only the new `cache-kit` directory. To prepare a kit for a different controller platform, use the published binary with `--platform linux-amd64`, `linux-arm64` or `darwin-arm64`.

### 2. Verify and configure at the site

Verify the controller and `release.pub` fingerprints over an independent channel. Start in the parent directory of `cache-kit`. Select the executable matching your controller. The example assumes Linux AMD64. On Linux ARM64 use `easydeploy-linux-arm64`, and on Apple Silicon use `easydeploy`.

```sh
umask 077
ed=./cache-kit/easydeploy-linux-amd64
"$ed" release unpack cache-kit/full.edrelease v1 cache-kit/release.pub
"$ed" release verify v1 cache-kit/release.pub
"$ed" init --name cache --hosts 192.0.2.11
```

Use a new directory for each release. Replace the sample IP with your server's address. For Valkey, two comma-separated IPs select replication and three select Sentinel. Omit `--hosts` to enter addresses interactively. Review `cluster.yaml` and protect the separate `valkey.password` file. Configuration generation makes no SSH connection.

### 3. Review and install

Use a compatible Linux server with systemd. The example assumes root SSH through a loaded SSH agent and host keys verified in `~/.ssh/known_hosts`. Continue in the same shell.

```sh
valkey_site() {
  "$ed" "$@" -f cluster.yaml --offline \\
    --bundle v1/dist/valkey-9.2.2.edbundle --trust v1/dist/valkey-9.2.2.pub
}
valkey_site check
valkey_site install
valkey_site status
```

Review the plan and type `install` to confirm. In automation, review the preview and pass its complete digest with `--approve`. Preview again after deployment. An unchanged system should show zero changes.

Keep the configuration, credentials, controller state (by default `~/.easydeploy`) and backups outside versioned kit directories. Preserve the original paths when resuming a deployment. See [upgrades and recovery](docs/P8-upgrade.md) and [offline packaging](docs/P8-release.md).

## Kubernetes and Helm in v0.9.0

This release targets new deployments. It does not import legacy installer state. It retains the Kubernetes 1.34 ARM64 workflow and five packaged charts. Check [tested platforms](docs/P8-support.md) before deployment.

- **Kubernetes** selects the target node architecture independently of the controller. Use `--k8s-version 1.37.4` or `1.38.0` and `--k8s-arch amd64` or `arm64`. Prepare the matching binaries, runtime, network manifests and images. Update the example YAML's component version and every node's architecture. These versions support fresh installations. HA requires a separate TCP load balancer.
- **Helm** accepts [Bitnami-style configuration](examples/helm-bitnami.yaml) and generic charts. Configure the registry, storage class, ingress domain, class and TLS secret once. Override individual releases as needed. Supply accessible upstream images through Docker or prepared archives. See the [chart guide](docs/helm-charts.md).

```sh
./dist/easydeploy package kubernetes --k8s-version 1.38.0 --k8s-arch amd64 --assets inputs -o cluster-kit
./dist/easydeploy package helm -f examples/helm-bitnami.yaml -o apps-kit
```

### Kubernetes conformance testing

[The recorded run](https://github.com/feranwq/easydeploy/actions/runs/52771415313) downloaded the [v0.9.0-rc.1 Linux binaries](https://github.com/feranwq/easydeploy/releases/tag/v0.9.0-rc.1) and checked each version and SHA-256 before deployment. Each native Ubuntu VM hosted a control plane and a worker in separate systemd containers sharing one kernel. Both nodes were schedulable. The tests had network access.

| Kubernetes | AMD64 | ARM64 |
| --- | --- | --- |
| 1.37.4 | 462/462 | 462/462 |
| 1.38.0 | 467/467 | 467/467 |

These counts cover the official conformance subset. They apply to that build and topology only. **EasyDeploy has not received CNCF certification.** See [test evidence](docs/P9.md) and [reproduction instructions](docs/cncf/README.md).

## Contribute and report issues

Read the [contribution guide](CONTRIBUTING.md) before testing on disposable infrastructure. For ordinary bugs, [open an issue](https://github.com/feranwq/easydeploy/issues) with a minimal, redacted reproduction. Keep credentials, state databases, cluster snapshots and private logs out of public issues.

Original EasyDeploy work is licensed under [Apache-2.0](LICENSE). See [NOTICE](NOTICE) and [third-party software](THIRD_PARTY_NOTICES.md) for attribution and redistribution guidance.
