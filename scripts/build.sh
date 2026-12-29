#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0
version=${VERSION:-0.8.0-rc.4}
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
 build linux "$cpu" "$tmp/runner-$cpu" ./cmd/runner
 gzip -n -c "$tmp/runner-$cpu" > "internal/transport/runner-$cpu.gz"
done
build "$target" "$arch" "$tmp/easydeploy" ./cmd/easydeploy
cp "$tmp/easydeploy" dist/
set -- easydeploy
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
