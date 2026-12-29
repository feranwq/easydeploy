#!/bin/sh
# Run on the controller after scripts/build.sh. Optional argument: trusted SSH inventory.
set -eu
cd "$(dirname "$0")/.."
tool=./dist/easydeploy
"$tool" version
for config in examples/*.yaml; do "$tool" validate -f "$config"; done
for arch in amd64 arm64; do
  "$tool" version | grep -Eq "^linux/$arch sha256=[0-9a-f]{64}$"
done
if [ "$(uname -s)" = Linux ]; then "$tool" discover -f examples/local.yaml; fi
if [ "$#" -gt 0 ]; then
 "$tool" discover -f "$1" --json
 "$tool" check -f "$1"
fi
# A signed data-only bundle must work for every built-in handler.
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
mkdir "$tmp/assets"
echo data >"$tmp/assets/fixture"
"$tool" bundle keygen "$tmp/key"
"$tool" bundle build "$tmp/assets" "$tmp/bundle" "$tmp/key"
for example in mysql-standalone kubernetes-single helm; do
  "$tool" plugin describe -f "examples/$example.yaml" --state-dir "$tmp/state" \
    --bundle "$tmp/bundle" --trust "$tmp/key.pub" | grep -F "\"Name\":\"${example%%-*}\""
done
if "$tool" __plugin unknown </dev/null; then exit 1; fi
