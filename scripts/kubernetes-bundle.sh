#!/bin/sh
# Usage: scripts/kubernetes-bundle.sh assets dist/kubernetes.edbundle PRIVATE_KEY
set -eu
src=$1
out=$2
key=$3
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
for arch in amd64 arm64;do
 if [ -f "$src/runtime-$arch.tgz" ];then
  for kind in runtime kube-1.34.0 kube-1.34.3 images-1.34.0 images-1.34.3;do
   gzip -t "$src/$kind-$arch.tgz"
   cp "$src/$kind-$arch.tgz" "$tmp/"
  done
 fi
done
test -f "$tmp/runtime-arm64.tgz" || test -f "$tmp/runtime-amd64.tgz"
cp "$src/kindnet.yaml" "$src/storage.yaml" "$tmp/"
for file in "$src"/addon-*.yaml;do
 if [ -f "$file" ];then cp "$file" "$tmp/";fi
done
cp dist/kubernetes-plugin-linux-arm64 dist/kubernetes-plugin-linux-amd64 "$tmp/"
for arch in amd64 arm64;do
 if [ -f "dist/kubernetes-plugin-darwin-$arch" ];then cp "dist/kubernetes-plugin-darwin-$arch" "$tmp/";fi
done
dist/easydeploy bundle build "$tmp" "$out" "$key"
