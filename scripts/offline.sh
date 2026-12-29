#!/bin/sh
# Use a trusted, versioned source checkout. Never execute unchecked downloads.
set -eu
umask 077
cd "$(dirname "$0")/.."
[ "$#" = 2 ] || { echo 'usage: sh scripts/offline.sh valkey-9.2.2 OUTPUT' >&2; exit 2; }
tag=$(cat release/tag)
base="https://github.com/feranwq/easydeploy/releases/download/$tag"
cache=${ED_CACHE:-${XDG_CACHE_HOME:-$HOME/.cache}/easydeploy/$tag}
key=${ED_SIGN_KEY:-${XDG_CONFIG_HOME:-$HOME/.config}/easydeploy/release.key}
case "$key" in /*) ;; *) echo 'Use an absolute signing key path' >&2; exit 2;; esac
case "$1" in ''|,*|*,|*,,*|*[!a-z0-9.,-]*) exit 2;; esac
case "$(uname -s)-$(uname -m)" in
 Darwin-arm64) native=easydeploy;;
 Linux-x86_64) native=easydeploy-linux-amd64;;
 Linux-aarch64|Linux-arm64) native=easydeploy-linux-arm64;;
 *) echo 'Unsupported controller platform' >&2; exit 2;;
esac
mkdir -p "$cache"
tmp=$(mktemp -d "$cache/work.XXXXXXXX")
trap 'rm -r "$tmp"' EXIT
digest() {
 if command -v sha256sum >/dev/null; then sha256sum <"$1"; else shasum -a 256 <"$1"; fi | awk '{print $1}'
}
fetch() {
 file=$1
 sum=$(awk -v name="$file" '$2==name {print $1}' release/assets.sha256)
 [ "${#sum}" = 64 ] || { echo "$file unavailable for $tag" >&2; exit 1; }
 if [ ! -f "$cache/$file" ]; then
   curl --proto '=https' --proto-redir '=https' -fLsS --retry 3 "$base/$file" -o "$tmp/download"
   [ "$(digest "$tmp/download")" = "$sum" ] || { echo "Bad download: $file" >&2; exit 1; }
   mv "$tmp/download" "$cache/$file"
 fi
 [ "$(digest "$cache/$file")" = "$sum" ] || { echo "Corrupt cache: $cache/$file" >&2; exit 1; }
}
for id in $(echo "$1" | tr ',' ' '); do
 case "$id" in valkey-9.2.2|mysql-8.4|kubernetes|helm) ;; *) exit 2;; esac
 fetch "$id.tar.gz"
 tar -xzf "$cache/$id.tar.gz" -C "$tmp"
done
for bin in easydeploy-darwin-arm64 easydeploy-linux-amd64 easydeploy-linux-arm64; do
 fetch "$bin"
 cp "$cache/$bin" "$tmp/${bin%-darwin-arm64}"
 chmod 700 "$tmp/${bin%-darwin-arm64}"
done
tool=$tmp/$native
test "v$("$tool" version | awk 'NR==1 {print $2}')" = "$tag"
if [ ! -e "$key" ] && [ ! -e "$key.pub" ]; then
 mkdir -p "$(dirname "$key")"
 "$tool" bundle keygen "$key"
 echo "Keep the private signing key outside the delivery: $key" >&2
fi
ED_BIN_DIR=$tmp ED_REPO=$tmp ED_TOOL=$tool ED_SIGN_KEY=$key ED_COMPONENTS=$1 ED_OUTPUT=$2 sh scripts/release.sh
