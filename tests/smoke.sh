#!/bin/sh
# Run on the controller after scripts/build.sh. Optional argument: trusted SSH inventory.
set -eu
cd "$(dirname "$0")/.."
tool=./dist/easydeploy
"$tool" version
for config in examples/*.yaml; do "$tool" validate -f "$config"; done
for arch in amd64 arm64; do
  hash=$(awk -v file="runner-$arch" '$2==file {print $1}' dist/SHA256SUMS)
  test -n "$hash"
  "$tool" version | grep -F "linux/$arch sha256=$hash" >/dev/null
done
if [ "$(uname -s)" = Linux ]; then "$tool" discover -f examples/local.yaml; fi
if [ "$#" -gt 0 ]; then
 "$tool" discover -f "$1" --json
 "$tool" check -f "$1"
fi
