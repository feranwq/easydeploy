#!/usr/bin/env bash
# Dedicated GitHub-hosted VM only. The preinstalled Docker runtime is retired after packaging.
set -euo pipefail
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
sh scripts/build.sh &
build=$!
ed=$base/dist/easydeploy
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
wait "$build"
"$ed" package kubernetes --assets inputs --k8s-version "$version" --k8s-arch "$arch" -o kit
"$ed" release unpack kit/full.edrelease media kit/release.pub
"$ed" release verify media kit/release.pub
jq -e --arg v "$version" --arg a "$arch" '.Components.kubernetes | .Version==$v and .Targets==$a' media/release.lock.json
cp media/dist/kubernetes.edbundle/manifest.json "$base/evidence/"
sudo apt-get update -qq
sudo apt-get install -y conntrack openssh-server
sudo systemctl stop docker.socket docker containerd
sudo mkdir -p /opt/p9-original
for f in /etc/containerd /var/lib/containerd /etc/cni/net.d /opt/cni/bin;do
 if sudo test -e "$f";then sudo mv "$f" "/opt/p9-original/${f//\//_}";fi
done
for tool in kubeadm kubelet kubectl ctr crictl runc containerd;do
 for dir in /usr/local/bin /usr/local/sbin /usr/bin /usr/sbin;do
  if [[ -e $dir/$tool ]];then sudo mv "$dir/$tool" "/opt/p9-original/${dir//\//_}-$tool";fi
 done
done
sudo sysctl -w net.ipv4.ip_forward=1
sudo modprobe br_netfilter
sudo sysctl -w net.bridge.bridge-nf-call-iptables=1
sudo swapoff -a
# Ephemeral root SSH restricted to the VM's own IP, with a pinned host key.
ssh-keygen -q -t ed25519 -N '' -f testkey
sudo mkdir -p /root/.ssh /run/sshd
echo "from=\"$ip\",restrict $(cat testkey.pub)" |sudo tee -a /root/.ssh/authorized_keys >/dev/null
sudo systemctl start ssh
mkdir -p ~/.ssh
echo "$ip $(cat /etc/ssh/ssh_host_ed25519_key.pub)" >>~/.ssh/known_hosts
eval "$(ssh-agent -s)"
ssh-add testkey
sed -e "s/1.34.0/$version/" -e "s/arm64/$arch/" -e "s/192.0.2.11/$ip/" -e 's/storage: local/storage: none/' "$base/examples/kubernetes-single.yaml" >cluster.yaml
plugin(){ "$ed" plugin "$@" --bundle media/dist/kubernetes.edbundle --trust media/dist/kubernetes.pub --state-dir "$work/state" --timeout 25m; }
plugin validate
plugin install >plan
trap 'sudo journalctl -u containerd -u kubelet -n 15 --no-pager;sudo grep -Ei "error|failed|fatal|warning" /opt/easydeploy-k8s/init.log |tail -15' ERR
plugin install --approve "$(jq -er .digest plan)"
plugin verify
plugin install|jq -e '.changes==0'
sudo kubectl --kubeconfig=/etc/kubernetes/admin.conf get nodes -o json |jq -e --arg a "$arch" --arg v "v$version" '[.items[].status.nodeInfo|{architecture,kubeletVersion}]|select(length==1 and .[0].architecture==$a and .[0].kubeletVersion==$v)'|tee "$base/evidence/node.json"
sudo kubectl --kubeconfig=/etc/kubernetes/admin.conf version -o json|jq -e --arg v "v$version" '.serverVersion|select(.gitVersion==$v)'|tee "$base/evidence/server.json"
