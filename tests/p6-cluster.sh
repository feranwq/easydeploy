#!/usr/bin/env bash
# Root SSH via agent and verified known_hosts. Use only an isolated fresh site.
set -euo pipefail
umask 077
[[ $# == 6 && $1 == --disposable-cluster ]] || {
 echo "usage: $0 --disposable-cluster deployment.yaml first-control-IP server-node server-IP probe.tar" >&2
 exit 2
}
: "${ED_TOOL:?}" "${ED_TRUST:?}" "${ED_BUNDLE:?}"
config=$2
control=$3
server=$4
target=$5
image=$6
work=$(mktemp -d)
echo "Private test state $work"
remote(){ ssh -o BatchMode=yes -o StrictHostKeyChecking=yes "root@$1" "${@:2}"; }
ed(){ "$ED_TOOL" plugin "$@" --bundle "$ED_BUNDLE" --trust "$ED_TRUST" --state-dir "$work/state" --timeout 45m -f "$config"; }
approve(){
 ed "$@" >"$work/preview"
 local digest
 digest=$(sed -n 's/.*"digest":"\([0-9a-f]*\)".*/\1/p' "$work/preview")
 [[ ${#digest} == 64 ]]
 ed "$@" --approve "$digest"
}
ed validate
approve install
ed install >"$work/repeat"
grep -q '"changes":0' "$work/repeat"
ed verify
first=$(remote "$control" "kubectl --kubeconfig=/etc/kubernetes/admin.conf get nodes -l node-role.kubernetes.io/control-plane -o jsonpath='{.items[*].metadata.name}'")
# Prefer the actual node name even if the OS hostname differs.
client=${ED_CLIENT_NODE:-${first%% *}}
for ip in "$control" "$target";do
 remote "$ip" ctr -n k8s.io images import - <"$image"
done
remote "$control" sh -s -- --disposable-cluster "$server" "$client" <"$(dirname "$0")/p6.sh"
remote "$control" kubectl --kubeconfig=/etc/kubernetes/admin.conf wait --for=delete namespace/ed-p6-qa --timeout=120s
approve backup --backup "$work/etcd.snapshot"
approve upgrade --target-version 1.34.3
ed verify
