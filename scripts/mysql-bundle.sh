#!/bin/sh
# Requires bsdtar for RPM extraction, plus a built controller and plugins.
set -eu
src=$1
out=$2
key=$3
tool=$PWD/dist/easydeploy
checks=$PWD/components/mysql/rpm.sha256
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
mkdir "$tmp/files"
if command -v bsdtar >/dev/null;then reader=bsdtar;else reader=tar;fi
(cd "$src"; if command -v sha256sum >/dev/null;then sha256sum -c "$checks";else shasum -a 256 -c "$checks";fi)
for pair in aarch64:arm64 x86_64:amd64;do
 for v in 8.4.8 8.4.9;do
  tree="$tmp/${pair#*:}-$v"
  mkdir "$tree"
  for pkg in server client client-plugins libs common icu-data-files;do
   f="$src/mysql-community-$pkg-$v-1.el9.${pair%:*}.rpm"
   "$reader" -C "$tree" -xf "$f"
  done
  (cd "$tree"; COPYFILE_DISABLE=1 tar cf "$tree/archive" usr/sbin/mysqld usr/bin/mysql usr/bin/mysqldump usr/lib64/mysql/private usr/lib64/mysql/libmysqlclient.so.* usr/lib64/mysql/plugin/group_replication.so usr/share/mysql-8.4 usr/share/doc; gzip -1 -c "$tree/archive" >"$tmp/files/mysql-$v-${pair#*:}.tgz")
 done
done
cp dist/mysql-plugin-linux-arm64 dist/mysql-plugin-linux-amd64 "$tmp/files/"
for f in dist/mysql-plugin-darwin-arm64 dist/mysql-plugin-darwin-amd64; do
 if test -f "$f";then cp "$f" "$tmp/files/";fi
done
"$tool" bundle build "$tmp/files" "$out" "$key"
