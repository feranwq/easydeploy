# Contributing to EasyDeploy

[English overview](README.en.md) · [中文说明](README.md) · [Architecture](EasyDeploy.md) · [Plugin protocol](docs/P5-plugin.md)

Bug reports, deployment evidence, documentation corrections and code changes are welcome. You can write in English or Chinese.

## Report a problem

Search [existing issues](https://github.com/feranwq/easydeploy/issues) first. Include the controller version or Git commit, controller and target OS/CPU, Linux distribution, topology, component versions, expected behavior and the smallest reproducer. State whether the site was offline. Use documentation addresses such as 192.0.2.11.

Remove tokens, IPs identifying real systems, keys, passwords, kubeconfigs, private hostnames and customer data. Keep security-sensitive details private. Use GitHub's private vulnerability reporting if available. Otherwise ask for a private contact channel without publishing the vulnerability.

## Build and test

Use Go 1.26 or newer, a POSIX shell, gzip and sha256sum or shasum. CI uses Go 1.27.4. The first build needs module downloads. From a clean checkout, run these commands in order.

```sh
go mod verify
go test ./...
go vet ./...
sh scripts/build.sh
go test -tags=embedded ./...
go vet -tags=embedded ./...
./dist/easydeploy version
```

The build script first embeds the two Linux runners. Use `ALL_LINUX=1 sh scripts/build.sh` to cross-build Linux controllers. A cross-build only checks compilation. On a disposable Linux development machine, run `sh tests/smoke.sh` and `sh tests/p2.sh` as CI does.

## Make a focused change

1. Branch from the intended base and keep unrelated work out of the diff. Place component behavior in its plugin. Keep user-facing operations in the single controller.
2. Add a regression test for the issue. For changes to deployment state, exercise a second plan, an interrupted operation and mismatched input where applicable. Preserve explicit approval and host identity checks.
3. Update examples and the affected guides. If changing signed templates or embedded delivery files, review the content before updating the corresponding hashes in `release/reviewed.json`. Avoid changing published release checksums for a development build.
4. Run `gofmt` on the Go files you changed, rerun the checks above and inspect `git diff --check`. For a dependency change, review `go.mod`, `go.sum` and [third-party notices](THIRD_PARTY_NOTICES.md).
5. Open a pull request explaining the problem, approach, compatibility impact and rollback path. List actual test results and any untested combinations. Attach only sanitized evidence.

## Integration and conformance tests

Use disposable hosts and a separate state directory for each cluster. Some scripts install system services, modify network settings or start privileged containers. Read their prerequisites before running them. Do not point them at your current Kubernetes context or production hosts.

The [P9 instructions](docs/cncf/README.md) distinguish a local report check from a full cluster run. Report the exact product commit, node architecture, Kubernetes patch, topology and evidence. Keep all mandatory conformance cases enabled. A passing test does not authorize use of certification marks.

## Contribution terms

By intentionally submitting a contribution for inclusion, you offer it under the project's [Apache License 2.0](LICENSE), subject to its terms. Only submit work you have the right to contribute. Retain third-party copyright notices, identify sources and describe modifications to imported work.
