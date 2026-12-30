# Third-party software in EasyDeploy

The [Apache License 2.0](LICENSE) applies to original EasyDeploy work. Third-party code, names, logos and artifacts retain their respective terms.

## Code and fixtures in this tree

- [tests/p9/kindnet.yaml](tests/p9/kindnet.yaml) comes from the Kubernetes SIGs [kind](https://github.com/kubernetes-sigs/kind) node image. The fixture references kindnetd v20250512-df8de77b. The Kubernetes Authors distribute kind under [Apache-2.0](https://github.com/kubernetes-sigs/kind/blob/main/LICENSE). EasyDeploy fills in the Pod subnet at deployment time.
- [go.mod](go.mod) identifies module versions. The controller links Helm, Kubernetes clients, Cobra, the Go MySQL driver and other dependencies. The MySQL driver uses [MPL-2.0](https://github.com/go-sql-driver/mysql/blob/v1.9.3/LICENSE). Its corresponding upstream source is available at [go-sql-driver/mysql v1.9.3](https://github.com/go-sql-driver/mysql/tree/v1.9.3).

## Preparing a binary distribution

After building with the release toolchain, generate a license appendix for the Go modules used by the controller and its embedded Linux runners.

```sh
sh scripts/notices.sh > dist/THIRD_PARTY_NOTICES.txt
```

Distribute LICENSE, NOTICE, this guide and the generated appendix with the release. The script includes the Go toolchain license and module-root license, copying and notice files. Review nested packages, bundled native code, modifications and any source-availability obligations separately. This inventory does not cover external artifacts obtained during packaging.

## Offline kits

A kit can contain upstream Kubernetes binaries and images, containerd, runc, CNI plugins, Valkey, MySQL, Helm charts and workload images. Check the exact versions in the signed inventory and the original suppliers' terms before redistributing a kit. Retain required notices and applicable source or source offers. A signature verifies the kit's origin and integrity. It does not grant redistribution rights.
