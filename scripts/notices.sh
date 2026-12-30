#!/bin/sh
# Collect module-root notices for the release targets from the selected Go toolchain.
set -eu
cd "$(dirname "$0")/.."
export LC_ALL=C CGO_ENABLED=0
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
for target in linux/amd64 linux/arm64 darwin/arm64; do
  GOOS=${target%/*} GOARCH=${target#*/} go list -mod=readonly -tags=embedded -deps \
    -f '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}} {{.Module.Version}} {{.Module.Dir}}{{end}}{{end}}' \
    ./cmd/easydeploy ./cmd/runner >>"$tmp/modules"
done
sort -u "$tmp/modules" >"$tmp/unique"
printf 'Go toolchain %s\n\n' "$(go env GOVERSION)"
cat "$(go env GOROOT)/LICENSE"
while read -r module version dir; do
  [ -n "$module" ] || continue
  [ -n "$dir" ] || { echo "Missing module directory for $module" >&2; exit 1; }
  found=no
  for file in "$dir"/LICENSE* "$dir"/COPYING* "$dir"/NOTICE*; do
    [ -f "$file" ] || continue
    case "${file##*/}" in LICENSE*|COPYING*) found=yes;; esac
    printf '\n\n--- %s %s / %s ---\n\n' "$module" "$version" "${file##*/}"
    cat "$file"
  done
  [ "$found" = yes ] || { echo "Review missing license for $module" >&2; exit 1; }
done <"$tmp/unique"
