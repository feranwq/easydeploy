#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0
version=${VERSION:-0.8.0-rc.2}
case "$version" in *[!A-Za-z0-9._+-]*) exit 2;; esac
target=${GOOS:-$(go env GOHOSTOS)}
arch=${GOARCH:-$(go env GOHOSTARCH)}
umask 022
mkdir -p dist
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
build() {
 GOOS="$1" GOARCH="$2" go build -tags=embedded -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w -buildid= -X easydeploy/pkg/api.Version=$version" -o "$3" "$4"
}
for cpu in amd64 arm64; do
 build linux "$cpu" "dist/ed-proxy-$cpu" ./cmd/ed-proxy
 build linux "$cpu" "$tmp/runner-$cpu" ./cmd/runner
 gzip -n -c "$tmp/runner-$cpu" > "internal/transport/runner-$cpu.gz"
done
build "$target" "$arch" "dist/helm-plugin-$target-$arch" ./cmd/ed-helm
for cpu in amd64 arm64;do build linux "$cpu" "dist/helm-plugin-linux-$cpu" ./cmd/ed-helm;done
build "$target" "$arch" "dist/kubernetes-plugin-$target-$arch" ./cmd/ed-kubernetes
for cpu in amd64 arm64;do build linux "$cpu" "dist/kubernetes-plugin-linux-$cpu" ./cmd/ed-kubernetes;done
build "$target" "$arch" "dist/mysql-plugin-$target-$arch" ./cmd/ed-mysql
for cpu in amd64 arm64;do build linux "$cpu" "dist/mysql-plugin-linux-$cpu" ./cmd/ed-mysql;done
build "$target" "$arch" "$tmp/easydeploy" ./cmd/easydeploy
cp "$tmp"/runner-* "$tmp"/easydeploy dist/
set -- easydeploy helm-plugin-linux-amd64 helm-plugin-linux-arm64 kubernetes-plugin-linux-amd64 kubernetes-plugin-linux-arm64 mysql-plugin-linux-amd64 mysql-plugin-linux-arm64 runner-amd64 runner-arm64 ed-proxy-amd64 ed-proxy-arm64
if [ "$target" != linux ];then set -- "$@" "helm-plugin-$target-$arch" "kubernetes-plugin-$target-$arch" "mysql-plugin-$target-$arch";fi
if [ "${ALL_LINUX:-0}" = 1 ]; then
 for cpu in amd64 arm64; do
  build linux "$cpu" "dist/easydeploy-linux-$cpu" ./cmd/easydeploy
  set -- "$@" "easydeploy-linux-$cpu"
 done
fi
(
 cd dist
 if command -v sha256sum >/dev/null; then
  sha256sum "$@"
 else
  shasum -a 256 "$@"
 fi
) > dist/SHA256SUMS
