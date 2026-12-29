#!/bin/sh
# Input: one docker save archive per catalog entry, named <chart>.tar
set -eu
src=$1
out=$2
key=$3
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
mkdir "$tmp/assets"
while read -r name image port uid path memory;do
  dir="$tmp/$name"
  mkdir "$dir"
  cp -R components/helm/templates "$dir/"
  printf 'apiVersion: v2\nname: %s\nversion: 1.0.0\nappVersion: "%s"\n' "$name" "${image##*:}" >"$dir/Chart.yaml"
  cat >"$dir/values.yaml" <<EOF
image: $image
port: $port
uid: $uid
path: $path
memory: $memory
storageClass: standard
revision: initial
prometheusService: prometheus
EOF
  COPYFILE_DISABLE=1 tar -C "$tmp" -czf "$tmp/assets/$name.tgz" "$name"
  cp "$src/$name.tar" "$tmp/assets/$name.tar"
done <components/helm/catalog
cp components/helm/images-*.lock "$tmp/assets/"
cp dist/helm-plugin-* "$tmp/assets/"
dist/easydeploy bundle build "$tmp/assets" "$out" "$key"
