#!/bin/sh
# On the preparation host, verify both upstream archives before extracting.
set -eu
if [ "$#" -ne 3 ]; then
 echo "usage: $0 ARCHIVE_DIR OUTPUT_DIR SIGNING_KEY" >&2
 exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -r "$tmp"' EXIT
mkdir "$tmp/input"
cp "$root"/components/valkey/* "$tmp/input/"
for arch in arm64 amd64; do
 case "$arch" in
  arm64) cpu=arm64; sum=91e8e3116b525bce117b61cb6ff4245ab848d25e75274245f8c5e8f2d83b9424 ;;
  amd64) cpu=x86_64; sum=b6c293fe97ca05fc189258ae5ebe8ff3efddfb68d4060305b2be024884ec7c73 ;;
 esac
 name="valkey-9.2.2-jammy-$cpu"
 archive="$1/$name.tar.gz"
 if command -v sha256sum >/dev/null; then result=$(sha256sum "$archive"); else result=$(shasum -a 256 "$archive"); fi
 if [ "${result%% *}" != "$sum" ]; then echo "wrong checksum: $archive" >&2;exit 1; fi
 tar -xzf "$archive" -C "$tmp"
 cp "$tmp/$name/bin/valkey-server" "$tmp/input/valkey-server-9.2.2-$arch"
 cp "$tmp/$name/share/LICENSE" "$tmp/input/VALKEY-LICENSE"
 cp "$root/dist/ed-proxy-$arch" "$tmp/input/"
done
"$root/dist/easydeploy" bundle build "$tmp/input" "$2" "$3"
"$root/dist/easydeploy" bundle verify "$2" "$3.pub"
