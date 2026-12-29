#!/bin/sh
# On the connected release builder only. Never called by install or restore.
set -eu
[ "$#" -eq 1 ] || { echo "usage: $0 NEW_RPM_DIRECTORY" >&2;exit 2; }
checks="$(cd "$(dirname "$0")/.." && pwd)/components/mysql/rpm.sha256"
mkdir -m 700 "$1"
cd "$1"
while read -r hash file;do
 case "$file" in
 *.x86_64.rpm) arch=x86_64 ;;
 *.aarch64.rpm) arch=aarch64 ;;
 *) exit 2 ;;
 esac
 curl --fail --silent --show-error --retry 3 --proto '=https' -o "$file" "https://repo.mysql.com/yum/mysql-8.4-community/el/9/$arch/$file"
done <"$checks"
if command -v sha256sum >/dev/null;then sha256sum -c "$checks";else shasum -a 256 -c "$checks";fi
