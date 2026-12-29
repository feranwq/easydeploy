#!/bin/sh
# Extract assets from two prepared, trusted build containers (see docs/P6.md).
set -eu
out=$1
base=$2
patch=$3
arch=$4
mkdir -p "$out"
docker exec "$base" tar czf - usr/local/bin/containerd usr/local/bin/containerd-shim-runc-v2 usr/local/bin/ctr usr/local/bin/crictl usr/local/sbin/runc opt/cni/bin >"$out/runtime-$arch.tgz"
docker exec "$base" cat /kind/manifests/default-cni.yaml >"$out/kindnet.yaml"
docker exec "$base" cat /kind/manifests/default-storage.yaml >"$out/storage.yaml"
for i in 0 3; do
 node=$base
 if [ "$i" = 3 ];then node=$patch;fi
 test "$(docker exec "$node" kubeadm version -o short)" = v1.34.$i
 docker exec "$node" tar czf - usr/bin/kubeadm usr/bin/kubectl usr/bin/kubelet >"$out/kube-1.34.$i-$arch.tgz"
 docker exec "$node" sh -ec '
 images=$(ctr -n k8s.io images ls -q | grep -vE "sha256|-(arm64|amd64):" | grep -E "^(docker.io/kindest/|registry.k8s.io/)" )
 if [ "$1" = 3 ];then images=$(echo "$images"|grep -E "/kube-|/etcd:");else echo "$images"|grep -qx registry.k8s.io/pause:3.10.1;fi
 ctr -n k8s.io images export --platform linux/"$2" /tmp/ed-export.tar $images
 gzip -1c /tmp/ed-export.tar
 rm /tmp/ed-export.tar' sh "$i" "$arch" > "$out/images-1.34.$i-$arch.tgz"
 gzip -t "$out/images-1.34.$i-$arch.tgz"
done
