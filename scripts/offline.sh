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
cache=$(cd "$cache" && pwd)
tmp=$(mktemp -d "$cache/work.XXXXXXXX")
trap 'rm -r "$tmp"' EXIT
digest() {
 if command -v sha256sum >/dev/null; then sha256sum <"$1"; else shasum -a 256 <"$1"; fi | awk '{print $1}'
}
fetch() {
 file=$1
 url=${2:-$base/$file}
 sum=$(awk -v name="$file" '$2==name {print $1}' "${3:-release/assets.sha256}")
 [ "${#sum}" = 64 ] || { echo "$file unavailable for $tag" >&2; exit 1; }
 if [ ! -f "$cache/$file" ]; then
   curl --proto '=https' --proto-redir '=https' -fLsS --retry 3 --connect-timeout 25 --speed-limit 512 --speed-time 90 "$url" -o "$tmp/download"
   [ "$(digest "$tmp/download")" = "$sum" ] || { echo "Bad download: $file" >&2; exit 1; }
   mv "$tmp/download" "$cache/$file"
 fi
 [ "$(digest "$cache/$file")" = "$sum" ] || { echo "Corrupt cache: $cache/$file" >&2; exit 1; }
}
ids=$(echo "$1" | tr ',' ' ')
for id in $ids; do
 case "$id" in valkey-9.2.2|mysql-8.4|kubernetes|helm) ;; *) echo "Unknown component: $id" >&2;exit 2;; esac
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
# Use an isolated build tree. Never use the checkout's dist or another user's keys.
work=$tmp/build
mkdir -p "$work/dist" "$tmp/repo"
cp -R components scripts "$work/"
cp "$tool" "$work/dist/easydeploy"
helper() {
 fetch "$1"
 cp "$cache/$1" "$work/dist/$1"
 chmod 700 "$work/dist/$1"
}
for id in $ids; do
 src=$tmp/src-$id
 mkdir "$src"
 kind=${id%%-*}
 if [ "$kind" != valkey ]; then
   for platform in linux-amd64 linux-arm64 darwin-arm64; do helper "$kind-plugin-$platform"; done
 fi
 case "$kind" in
 valkey)
   for cpu in arm64 amd64; do helper "ed-proxy-$cpu"; done
   while read -r hash name; do
     fetch "$name" "https://download.valkey.io/releases/$name" components/valkey.sha256
     cp "$cache/$name" "$src/"
   done <components/valkey.sha256
   ;;
 mysql)
   if [ "$(uname -s)" = Linux ];then command -v bsdtar >/dev/null || { echo "Install bsdtar for RPM extraction" >&2; exit 2; };fi
   while read -r hash name;do
     case "$name" in *.x86_64.rpm) arch=x86_64;; *.aarch64.rpm) arch=aarch64;; *) exit 2;; esac
     fetch "$name" "https://repo.mysql.com/yum/mysql-8.4-community/el/9/$arch/$name" components/mysql/rpm.sha256
     cp "$cache/$name" "$src/"
   done <components/mysql/rpm.sha256
   ;;
 helm)
   while read -r name image config; do
     docker pull --platform linux/arm64 "$image" </dev/null
     test "$(docker image inspect --format '{{.Architecture}} {{.Id}}' "$image")" = "arm64 $config" || { echo "Wrong image: $image" >&2;exit 1; }
     docker save -o "$src/$name.tar" "$image"
   done <components/helm/images-arm64.lock
   ;;
 kubernetes)
   sh scripts/kubernetes-export.sh "$src" "${ED_K8S_BASE:?provide prepared kindest/node v1.34.0 container}" "${ED_K8S_PATCH:?provide prepared kindest/node v1.34.3 container}" arm64
   ;;
 esac
 (cd "$work" && sh "scripts/$kind-bundle.sh" "$src" "$tmp/repo/$id.edbundle" "$key")
 cp "$key.pub" "$tmp/repo/$id.pub"
done
ED_LOCAL_COMPONENTS=1 ED_BIN_DIR=$tmp ED_REPO=$tmp/repo ED_TOOL=$tool ED_SIGN_KEY=$key ED_COMPONENTS=$1 ED_OUTPUT=$2 sh scripts/release.sh
