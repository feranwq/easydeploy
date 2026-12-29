#!/bin/sh
# Linux, no systemd or network needed. All writes stay inside a temporary directory.
set -eu
tool="$(cd "$(dirname "$0")/.." && pwd)/dist/easydeploy"
dir=$(mktemp -d)
trap 'rm -r "$dir"' EXIT
cd "$dir"
mkdir input
echo first >input/demo.conf
cat >site.yaml <<YAML
apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: acceptance}
spec:
  nodes: [{name: self, address: localhost, transport: local}]
  resources:
    - {id: demo, node: self, type: file, artifact: demo.conf, path: $dir/out}
YAML
"$tool" bundle keygen sign
"$tool" bundle build input bundle sign
plan() {
 "$tool" plan --state-dir state -f site.yaml --bundle bundle --trust sign.pub -o "$1.plan" > "$1.log"
 cat "$1.log"
}
apply() {
 "$tool" apply --state-dir state "$1.plan" --approve "$(awk 'END{print $NF}' "$1.log")"
}
plan one
plan repeat
cmp one.plan repeat.plan
apply one
cmp input/demo.conf out
stat -c '%i %Y' out >initial
plan two
grep -q '^0 changes' two.log
apply two
stat -c '%i %Y' out | cmp initial -
if apply one; then exit 1; else test "$?" = 3; fi
echo drift >out
plan three
grep -q drift=true three.log
apply three
cmp input/demo.conf out
grep -q drift out.ed-backup-*
plan stale
echo '# changed' >> site.yaml
if apply stale; then exit 1; else test "$?" = 3; fi
echo corrupt >bundle/manifest.sig
if plan_corrupt=$("$tool" plan --state-dir state -f site.yaml --bundle bundle --trust sign.pub -o corrupt.plan); then exit 1; fi
cmp input/demo.conf out
echo "P2 acceptance passed"
