#!/bin/bash
# Destructive fault injection: disposable machines only. Requires SSH agent,
# known_hosts, root, systemd and valkey-cli on each test host.
set -euo pipefail
if [[ $# != 4 || $1 != --disposable-hosts ]];then
 echo "usage: $0 --disposable-hosts IPv4-a IPv4-b IPv4-c" >&2
 exit 2
fi
shift
hosts=("$@")
base=$(cd "$(dirname "$0")/../dist" && pwd)
tool=${ED_TOOL:-$base/easydeploy}
client=${VALKEY_CLI:-valkey-cli}
[[ $client =~ ^[a-zA-Z0-9_./-]+$ ]]
work=$(mktemp -d)
echo "Private test state: $work"
cd "$work"
site="e2e$$"
remote() {
 local n=$1
 shift
 ssh -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile="$HOME/.ssh/known_hosts" "root@${hosts[$n]}" "$@"
}
for i in 0 1 2;do remote "$i" "command -v $client && test -d /run/systemd/system";done
vk() {
 local n=$1 port=$2
 shift 2
 # Only fixed test arguments are used below. The credential goes over stdin.
 remote "$n" "export VALKEYCLI_AUTH=\$(cat); $client --raw -p $port $*" <valkey.password
}
run() {
 "$tool" "$@" --json --state-dir "$work/state" --bundle "$base/valkey-9.2.2.edbundle" --trust "$base/valkey-9.2.2.pub"
}
approve(){
 run "$1" >review.json
 local digest
 digest=$(sed -n 's/.*"digest":"\([0-9a-f]*\)".*/\1/p' review.json)
 test "${#digest}" = 64
 run "$1" --approve "$digest"
}
ids(){
 for i in 0 1 2;do remote "$i" "systemctl show -p InvocationID 'ed-$site-cache-*.service' | sort";done
}
"$tool" init --name "$site" --hosts "$1,$2,$3"
awk '{print} /passwordRef:/{print "            port: 9381\n            sentinelPort: 29381\n            proxyPort: 19381"}' cluster.yaml >stage
mv stage cluster.yaml
"$tool" check --offline --bundle "$base/valkey-9.2.2.edbundle" --trust "$base/valkey-9.2.2.pub"
approve install
run status | grep '"healthy":true'
test "$(vk 2 19381 SET before stable)" = OK
for i in 1 2;do
 for _ in {1..20};do if [[ $(vk "$i" 9381 GET before) = stable ]];then break;fi;sleep 1;done
 test "$(vk "$i" 9381 GET before)" = stable
done
unit=ed-$site-cache-server
trap 'remote 0 "systemctl start $unit"' EXIT
remote 0 "systemctl stop $unit"
for _ in {1..60}; do
 sleep 1
 elected=$(vk 1 29381 sentinel get-master-addr-by-name cache|sed -n 1p)
 if [[ $elected == "$2" || $elected == "$3" ]] && [[ $(vk 2 19381 SET after promoted) == OK ]];then break;fi
done
[[ $elected == "$2" || $elected == "$3" ]]
remote 0 "systemctl start $unit"
trap - EXIT
for _ in {1..60};do
 if [[ $(vk 0 9381 GET after) == promoted ]];then break;fi
 sleep 1
done
test "$(vk 0 9381 GET after)" = promoted
for _ in {1..12};do
 if run status | grep '"healthy":true';then break;fi
 sleep 2
done
run status | grep '"healthy":true'
ids >before.ids
sed 's/node-001/swap/g;s/node-003/node-001/g;s/swap/node-003/g' cluster.yaml >swap
# Reverse the member selector only. Node names stay bound to their IPs.
awk '/^    connection:/{rest=1} FNR==NR{if(!rest)print;next} /^    connection:/{tail=1} tail{print}' swap cluster.yaml >reordered
mv reordered cluster.yaml
approve install >repeat.json
grep '"changes":0' repeat.json
ids | cmp before.ids -
test "$(vk 0 29381 sentinel get-master-addr-by-name cache|sed -n 1p)" = "$elected"
approve uninstall
echo "Sentinel acceptance passed. Destroy the disposable machines after inspection."
