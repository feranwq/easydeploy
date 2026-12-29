#!/bin/sh
# Compatibility for older build pipelines. End users run easydeploy package directly.
set -eu
cd "$(dirname "$0")/.."
[ "$#" = 2 ] || { echo "usage: $0 COMPONENTS OUTPUT" >&2; exit 2; }
tool=${ED_TOOL:-./dist/easydeploy}
exec "$tool" package "$1" --platform all -o "$2"
