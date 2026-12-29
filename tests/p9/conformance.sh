#!/usr/bin/env bash
set -euo pipefail
[[ ${RUNNER_ENVIRONMENT:-} == github-hosted && -s evidence/server.json ]] || exit 2
umask 077
export KUBECONFIG=$(mktemp)
sudo cat /etc/kubernetes/admin.conf >"$KUBECONFIG"
trap 'rm "$KUBECONFIG"' EXIT
./sonobuoy run --mode=certified-conformance --kubernetes-version "v$1" --wait=10800
archive=$(./sonobuoy retrieve)
./sonobuoy results "$archive"|tee evidence/summary.txt
for f in junit_01.xml e2e.log;do tar -xOf "$archive" "plugins/e2e/results/global/$f" >"evidence/$f";test -s "evidence/$f";done
grep -Eq 'Status: +passed' evidence/summary.txt
