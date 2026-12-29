#!/bin/sh
# Run only on a dedicated, disposable Linux test machine as root.
# Requires systemd, a Valkey CLI, and the unpacked signed release.
set -eu
if [ "${1:-}" != "--disposable-host" ] || [ "$(id -u)" != 0 ] || [ ! -d /run/systemd/system ];then
 echo 'Usage on an isolated Linux systemd machine: tests/p3.sh --disposable-host' >&2
 exit 2
fi
base=$(cd "$(dirname "$0")/../dist" && pwd)
tool="$base/easydeploy-linux-$(case $(uname -m) in aarch64) echo arm64;;x86_64) echo amd64;;*)exit 1;;esac)"
cli=${VALKEY_CLI:-valkey-cli}
command -v "$cli" >/dev/null
work=$(mktemp -d)
echo "Temporary state and credential: $work (retained for inspection)"
cd "$work"
"$tool" init --name "qa$$" --hosts 127.0.0.1
sed -i '/address: 127.0.0.1/c\        - address: localhost\n          transport: local' cluster.yaml
sed -i '/passwordRef:/a\            port: 16389' cluster.yaml
run() {
 "$tool" "$@" --json --state-dir "$work/state" --bundle "$base/valkey-9.2.2.edbundle" --trust "$base/valkey-9.2.2.pub"
}
approve() {
 run "$1" >review.json
 digest=$(sed -n 's/.*"digest":"\([0-9a-f]*\)".*/\1/p' review.json)
 test "${#digest}" = 64
 run "$1" --approve "$digest"
}
vk() { VALKEYCLI_AUTH="$(cat valkey.password)" "$cli" --raw -p 16389 "$@"; }
approve install
test "$(vk SET p3 offline)" = OK
run status | grep '"healthy":true'
approve install >repeat.json
grep '"changes":0' repeat.json
approve uninstall
approve install
test "$(vk GET p3)" = offline
approve uninstall
echo 'P3 offline standalone passed; destroy the test machine after inspection.'
