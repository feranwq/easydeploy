#!/usr/bin/env bash
set -euo pipefail
[[ ${RUNNER_ENVIRONMENT:-} == github-hosted && -s evidence/server.json ]] || exit 2
umask 077
export KUBECONFIG
KUBECONFIG=$(mktemp)
mv admin.conf "$KUBECONFIG"
export PATH="$PWD:$PATH"
diagnose(){
 ./sonobuoy status || true
 kubectl -n sonobuoy get pods || true
 kubectl -n sonobuoy get events --field-selector type=Warning | tail -15 || true
 df -h /
}
trap 'diagnose; rm "$KUBECONFIG"' EXIT
# --wait uses minutes. The aggregation timeout is in seconds.
./sonobuoy run --mode=certified-conformance --kubernetes-version "v$1" --plugin-env=e2e.E2E_EXTRA_GINKGO_ARGS=--procs=4 --wait=205 --timeout=11700 &
child=$!
# Preserve the diagnostic stream independently of the Sonobuoy worker.
# Never publish the full cluster snapshot or kubeconfig.
log=$(mktemp)
for i in $(seq 1 90);do
 pod=$(kubectl -n sonobuoy get pods -o name 2>/dev/null |grep '^pod/sonobuoy-e2e-' |head -1 || true)
 if [[ -n "$pod" ]];then
  kubectl -n sonobuoy logs -f "$pod" -c e2e --pod-running-timeout=6m >"$log" &
  break
 fi
 sleep 2
done
collect(){
 grep -E '(^Ran [0-9]+ of|^FAIL!|^SUCCESS!|^Summarizing|^\[FAIL\]|^  \[FAIL\]|^Will run|^Running in parallel|^Test Suite Failed|^Test Suite Passed)' "$log" |cut -c1-350 > evidence/test-summary.txt || true
 tail -50 evidence/test-summary.txt
 grep -E 'Failed to pull image|[Uu]nexpected error|Expected success|[Tt]imed out waiting|[Ff]ailed to create|^[[:space:]]*Error:|\[FAILED\]' "$log" |cut -c1-220|tail -80 >evidence/reasons.txt || true
}
trap 'collect; diagnose; rm "$KUBECONFIG" "$log"' EXIT
for i in $(seq 1 210);do
 sleep 60
 kill -0 "$child" 2>/dev/null || break
 ./sonobuoy status || true
 if (( i%10==0 ));then collect;fi
 if (( i>=6 )) && kubectl -n sonobuoy get pods --no-headers | grep -E 'ImagePullBackOff|ErrImagePull|CrashLoopBackOff|CreateContainerConfigError';then
  diagnose
  kill "$child" || true
  exit 1
 fi
done
ret=0
wait "$child" || ret=$?
archive=$(./sonobuoy retrieve)
./sonobuoy results "$archive"|tee evidence/summary.txt
tar -tzf "$archive"|grep 'plugins/e2e/results'|head -20 || true
for f in junit_01.xml e2e.log;do
 path=$(tar -tzf "$archive" |grep -E "^([.]/)?plugins/e2e/results/global/${f}$")
 tar -xOf "$archive" "$path" >"evidence/$f"
 test -s "evidence/$f"
done
awk '/Plugin:/{e2e=($2=="e2e")} e2e && /Status:/{passed=($2=="passed")} END {exit !passed}' evidence/summary.txt
exit "$ret"
