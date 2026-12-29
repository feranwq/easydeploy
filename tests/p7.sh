#!/bin/sh
# Fresh disposable namespace only. Deliberately exceeds a memory limit.
set -eu
test "$1" = --disposable-cluster
: "${ED_TOOL:?}" "${ED_BUNDLE:?}" "${ED_TRUST:?}" "${KUBECONFIG:?}"
umask 077
work=$(mktemp -d)
echo "Private state $work"
sed "s@/etc/easydeploy/admin.kubeconfig@$KUBECONFIG@" "$(dirname "$0")/../examples/helm.yaml" >"$work/base"
sed 's/chart: prometheus}/chart: prometheus, values: {revision: second}}/' "$work/base" >"$work/good"
sed -e 's/revision: second/revision: broken, memory: 1Mi/' -e 's/values: {existingSecret: grafana/values: {revision: pending, existingSecret: grafana/' -e '/namespace: middleware/a\
        timeoutSeconds: 15
' "$work/good" >"$work/bad"
run(){
 file=$1;shift
 "$ED_TOOL" plugin "$@" -f "$work/$file" --state-dir "$work/state" --bundle "$ED_BUNDLE" --trust "$ED_TRUST"
}
apply(){
 run "$@" >"$work/preview" || return 1
 hash=$(sed -n 's/.*"digest":"\([0-9a-f]*\)".*/\1/p' "$work/preview")
 test "${#hash}" = 64 || return 1
 run "$@" --approve "$hash"
}
other(){
 kubectl -n middleware get pods -l 'app.kubernetes.io/instance!=prometheus' -o custom-columns=UID:.metadata.uid --no-headers |sort
}
apply base install
run base install |grep '"changes":0'
other >"$work/before"
test "$(wc -l <"$work/before")" -eq 4
apply good upgrade
if apply bad upgrade >"$work/failure" 2>&1;then exit 1;fi
grep 'upgrade/prometheus' "$work/failure"
if apply bad upgrade --member grafana >"$work/blocked" 2>&1;then exit 1;fi
grep 'blocked by prometheus' "$work/blocked"
apply good rollback --member prometheus --target-version 2
run good verify
run good install |grep '"changes":0'
other >"$work/after"
cmp "$work/before" "$work/after"
