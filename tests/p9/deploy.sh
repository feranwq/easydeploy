#!/usr/bin/env bash
# Dedicated GitHub-hosted VM only. Run two disposable systemd nodes on a private bridge.
set -Eeu -o pipefail
trap 'echo "P9 failed at line $LINENO"' ERR
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && ! -e /etc/kubernetes/admin.conf ]] || exit 2
umask 077
version=$1
arch=$(go env GOARCH)
ip=$(ip route get 1.1.1.1 | awk '/src/{for(i=1;i<NF;i++)if($i=="src"){print $(i+1);exit}}')
echo "Testing $version on $arch"
mkdir evidence
base=$PWD
work=$(mktemp -d)
if [[ ${P9_RELEASE:-false} == true ]]; then
 tag=$(cat release/tag)
 [[ $tag =~ ^v[0-9a-zA-Z.+-]+$ ]]
 file=easydeploy-linux-$arch
 ed=$work/$file
 curl -fsSL --retry 5 --retry-all-errors "https://github.com/feranwq/easydeploy/releases/download/$tag/$file" -o "$ed"
 awk -v f="$file" '$2==f' release/assets.sha256 > evidence/controller.sha256
 (cd "$work" && sha256sum -c "$base/evidence/controller.sha256")
 chmod +x "$ed"
 "$ed" version | tee evidence/controller.txt
 [[ $(awk 'NR==1 {print $2}' evidence/controller.txt) == "${tag#v}" ]]
else
 sh scripts/build.sh &
 build=$!
 ed=$base/dist/easydeploy
fi
cd "$work"
assets=$PWD/inputs/kubernetes
mkdir -p "$assets" kube/usr/bin runtime/{usr/local/{bin,sbin},opt/cni/bin}
fetch(){ curl --retry 4 --retry-all-errors -fsSL "$1" -o "$2"; }
for tool in kubeadm kubectl kubelet;do
 url=https://dl.k8s.io/release/v$version/bin/linux/$arch/$tool
 fetch "$url" "$tool"
 fetch "$url.sha256" "$tool.sha256"
 echo "$(cat "$tool.sha256")  $tool" | sha256sum -c -
 install "$tool" kube/usr/bin/
done
tar czf "$assets/kube-$version-$arch.tgz" -C kube usr/bin
cp "$base/tests/p9/kindnet.yaml" "$assets/"
echo '# no local PV provider for this test' >"$assets/storage.yaml"
images=$(kube/usr/bin/kubeadm config images list --kubernetes-version "v$version")
images="$images $(awk '/image:/{print $2}' "$assets/kindnet.yaml")"
for image in $images;do docker pull "$image";done
docker save $images |gzip -1 >"$assets/images-$version-$arch.tgz"
# Download only release assets whose GitHub API digest matches the bytes.
asset(){
 local repo=$1 tag=$2 file=$3 sha
 sha=$(awk -v f="$file" '$2==f {print $1}' "$base/tests/p9/sha256")
 echo "Checking $file"
 [[ $sha =~ ^sha256:[0-9a-f]{64}$ ]]
 fetch "https://github.com/$repo/releases/download/$tag/$file" "$file"
 echo "${sha#sha256:}  $file"|sha256sum -c -
}
asset containerd/containerd v2.4.4 containerd-2.4.4-linux-$arch.tar.gz
tar xzf containerd-*.tar.gz -C runtime/usr/local bin/containerd bin/containerd-shim-runc-v2 bin/ctr
asset opencontainers/runc v1.6.1 runc.$arch
install runc.$arch runtime/usr/local/sbin/runc
asset containernetworking/plugins v1.10.0 cni-plugins-linux-$arch-v1.10.0.tgz
tar xzf cni-*.tgz -C runtime/opt/cni/bin
asset kubernetes-sigs/cri-tools v1.38.0 crictl-v1.38.0-linux-$arch.tar.gz
tar xzf crictl-*.tar.gz -C runtime/usr/local/bin
tar czf "$assets/runtime-$arch.tgz" -C runtime usr/local opt/cni/bin
asset vmware-tanzu/sonobuoy v0.57.6 sonobuoy_0.57.6_linux_$arch.tar.gz
tar xzf sonobuoy_*.tar.gz sonobuoy
install sonobuoy "$base/sonobuoy"
if [[ -n ${build:-} ]]; then wait "$build"; fi
"$ed" package kubernetes --assets inputs --k8s-version "$version" --k8s-arch "$arch" -o kit
"$ed" release unpack kit/full.edrelease media kit/release.pub
"$ed" release verify media kit/release.pub
jq -e --arg v "$version" --arg a "$arch" '.Components.kubernetes | .Version==$v and .Targets==$a' media/release.lock.json
cp media/dist/kubernetes.edbundle/manifest.json "$base/evidence/"
sudo modprobe br_netfilter
sudo modprobe overlay
docker build -t ed-p9-node "$base/tests/p9"
docker network create p9
ssh-keygen -q -t ed25519 -N '' -f testkey
mkdir -p ~/.ssh
eval "$(ssh-agent -s)"
ssh-add testkey
for node in k1 k2;do
 docker run -d --name "$node" --hostname "$node" --network p9 --privileged --cgroupns=private \
  -v "/boot/config-$(uname -r):/boot/config-$(uname -r):ro" -v /var -v /opt -v /lib/modules:/lib/modules:ro --tmpfs /run --tmpfs /tmp --security-opt seccomp=unconfined \
  --sysctl net.ipv4.ip_forward=1 ed-p9-node sh -ec 'ssh-keygen -A; mount --make-rshared /; exec /sbin/init'
 docker cp testkey.pub "$node:/root/.ssh/authorized_keys"
 docker exec "$node" chown root:root /root/.ssh/authorized_keys
 docker exec "$node" chmod 600 /root/.ssh/authorized_keys
 for i in {1..30};do
  if docker exec "$node" systemctl is-active --quiet ssh;then break;fi
  sleep 1
 done
 addr=$(docker inspect -f '{{.NetworkSettings.Networks.p9.IPAddress}}' "$node")
 echo "$addr $(docker exec "$node" cat /etc/ssh/ssh_host_ed25519_key.pub)" >>~/.ssh/known_hosts
 ssh -o BatchMode=yes -o StrictHostKeyChecking=yes "root@$addr" 'uname -m; cat /proc/1/cgroup; cat /etc/machine-id'
 if [[ $node == k1 ]];then ip=$addr;else worker=$addr;fi
done
sed -e "s/1.34.0/$version/" -e "s/arm64/$arch/" -e "s/192.0.2.11/$ip/" -e "s/192.0.2.12/$worker/" -e 's/storage: local/storage: none/' "$base/examples/kubernetes-multi.yaml" >cluster.yaml
plugin(){ "$ed" plugin "$@" --bundle media/dist/kubernetes.edbundle --trust media/dist/kubernetes.pub --state-dir "$work/state" --timeout 25m; }
plugin validate
plugin install >plan
trap 'for n in k1 k2;do docker exec "$n" journalctl -u containerd -u kubelet -n 10 --no-pager;docker exec "$n" sh -c "grep -Ei \"error|failed|fatal|warning\" /opt/easydeploy-k8s/*.log | tail -12" || true;done' ERR
plugin install --approve "$(jq -er .digest plan)"
plugin verify
plugin install|jq -e '.changes==0'
docker exec k1 cat /etc/kubernetes/admin.conf >"$base/admin.conf"
export KUBECONFIG="$base/admin.conf"
install kube/usr/bin/kubectl "$base/kubectl"
"$base/kubectl" taint node k1 node-role.kubernetes.io/control-plane-
"$base/kubectl" get nodes -o json |jq -e --arg a "$arch" --arg v "v$version" '[.items[].status.nodeInfo|{architecture,kubeletVersion}]|select(length==2 and all(.[];.architecture==$a and .kubeletVersion==$v))'|tee "$base/evidence/node.json"
"$base/kubectl" version -o json|jq -e --arg v "v$version" '.serverVersion|select(.gitVersion==$v)'|tee "$base/evidence/server.json"
