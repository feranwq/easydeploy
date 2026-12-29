#!/usr/bin/env bash
# Run inside a disposable systemd machine. Supply a private work directory
# outside /tmp so the second phase can read the same state after reboot.
set -euo pipefail
[[ $EUID == 0 && ${1:-} == --disposable-host && $# == 3 && $3 == /* ]] || exit 2
base=$(cd "$(dirname "$0")/../dist" && pwd)
case $(uname -m) in aarch64) arch=arm64;; x86_64) arch=amd64;; *) exit 2;;esac
tool=$base/easydeploy-linux-$arch
param=/proc/sys/net/ipv4/tcp_keepalive_time
fragment=/etc/sysctl.d/99-zz-easydeploy-net.ipv4.tcp_keepalive_time.conf
if [[ $2 == install ]];then mkdir -m700 "$3";fi
cd "$3"
run(){
 "$tool" "$1" -f "$2.yaml" --timeout "${ED_P4_TIMEOUT:-60s}" --state-dir state --json --bundle "$base/valkey-9.2.2.edbundle" --trust "$base/valkey-9.2.2.pub" "${@:3}"
}
approve(){
 run "$@" >review
 local digest
 digest=$(sed -n 's/.*"digest":"\([0-9a-f]*\)".*/\1/p' review)
 [[ ${#digest} == 64 ]]
 run "$@" --approve "$digest"
}
repos(){
 for dir in /etc/apt /etc/yum.repos.d /etc/dnf;do
 if [[ -d $dir ]];then find "$dir" -type f -exec sha256sum {} +;fi
 done | LC_ALL=C sort
}
vk(){
 exec 3<>/dev/tcp/127.0.0.1/16394
 printf 'AUTH %s\r\n%s\r\n' "$(cat valkey.password)" "$1" >&3
 read -rt 5 reply <&3; [[ $reply == $'+OK\r' ]]
 read -rt 5 reply <&3; [[ $reply == "$2"$'\r' ]]
 exec 3>&-
}
serviceID(){ systemctl show -p InvocationID --value systemd-journald.service; }
case $2 in
install)
 test ! -e "$fragment"
 cat "$param" >original
 test "$(cat original)" -gt 300
 repos >baseline
 serviceID >journal
 "$tool" init --hosts 127.0.0.1 --name p4qa$$
 sed -i '/address: 127.0.0.1/c\        - address: localhost\n          transport: local
 /passwordRef:/a\            port: 16394
 /type: valkey/a\          limitNOFILE: 65536\n          logRateBurst: 5000' cluster.yaml
 cat >>cluster.yaml <<'EOF'
    platform:
        - {id: clock, kind: time}
        - {id: logs, kind: journal}
    tuning:
        - {id: fast, component: cache, key: net.ipv4.tcp_keepalive_time, maximum: 300, source: workload, severity: required, risk: medium, reason: test, restore: true}
        - {id: slow, key: net.ipv4.tcp_keepalive_time, minimum: 100, severity: required, risk: medium, reason: test, restore: true}
        - {id: optional, key: net.nf_conntrack_max, exact: 1000, severity: recommended, risk: medium, reason: test}
EOF
 test ! -e /proc/sys/net/nf_conntrack_max
 sed 's/severity: recommended/severity: required/' cluster.yaml >missing.yaml
 if run install missing >problem;then exit 1;fi
 grep 'missing required' problem
 "$tool" check --timeout "${ED_P4_TIMEOUT:-60s}" --offline --json --bundle "$base/valkey-9.2.2.edbundle" --trust "$base/valkey-9.2.2.pub" >check.json
 approve install cluster
 grep -q 'skipped: missing' review
 test "$(cat "$param")" = 300
 vk 'SET p4 40' +OK
 test "$(systemctl show -p LimitNOFILE --value ed-p4qa$$-cache-server)" = 65536
 test "$(systemctl show -p LogRateLimitBurst --value ed-p4qa$$-cache-server)" = 5000
 cat >second.yaml <<'EOF'
apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: second}
spec:
    nodes: [{name: self, address: localhost, transport: local}]
    platform: [{id: route, kind: tcp, address: 127.0.0.1, port: 16394}]
    tuning:
        - {id: shared, key: net.ipv4.tcp_keepalive_time, exact: 180, severity: required, risk: medium, reason: test, restore: true}
EOF
 sed 's/exact: 180/exact: 400/' second.yaml >conflict.yaml
 if run install conflict >problem;then exit 1;fi
 grep -q 'fast' problem;grep -q 'shared' problem
 test "$(cat "$param")" = 300
 approve install second
 test "$(cat "$param")" = 180
 run install cluster >repeat;grep -q '"changes":0' repeat
 test "$(cat journal)" = "$(serviceID)"
 repos >after;cmp baseline after
 awk '{print $22}' /proc/1/stat >pid1
 echo 'P4 install passed'
 ;;
verify)
 test "$(cat pid1)" != "$(awk '{print $22}' /proc/1/stat)"
 test "$(cat "$param")" = 180
 run status cluster >status;grep -q '"healthy":true' status
 vk 'INCR p4' :41
 serviceID >journal
 approve uninstall cluster
 test "$(cat "$param")" = 180
 grep -q shared "$fragment"; ! grep -q fast "$fragment"
 approve uninstall second
 test "$(cat "$param")" = "$(cat original)"
 test ! -e "$fragment"
 sed '/platform:/d' second.yaml >drift.yaml
 approve install drift
 echo 222 >"$param"
 approve uninstall drift
 test "$(cat "$param")" = 222
 test ! -e "$fragment"
 cat original >"$param"
 repos >after;cmp baseline after
 test "$(cat journal)" = "$(serviceID)"
 echo 'P4 reboot, shared release and drift passed'
 ;;
*) exit 2;;
esac
