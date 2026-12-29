#!/bin/sh
# Requires the pinned Valkey and MySQL inputs, no production signing key.
set -eu
umask 077
cd "$(dirname "$0")/.."
ed=${ED_TOOL:-./dist/easydeploy}
export ED_REPO=${ED_REPO:-$PWD/dist}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export ED_SIGN_KEY=$tmp/key
reject() {
 if "$@" >"$tmp/rejected" 2>&1; then echo "unexpected success: $1 $2"; exit 1; fi
}
"$ed" bundle keygen "$tmp/key"
"$ed" bundle keygen "$tmp/wrong"
export ED_COMPONENTS=valkey-9.2.2
ED_OUTPUT=$tmp/base ED_BASE='' sh scripts/release.sh
full=$tmp/base/full.edrelease
"$ed" release unpack "$full" "$tmp/v1" "$tmp/key.pub"
cp release/reviewed.json "$tmp/v1/release/reviewed.json"
echo '# private site addition' >>"$tmp/v1/examples/valkey-standalone.yaml"
reject "$ed" release pack "$tmp/v1" "$tmp/leak" "$tmp/key" --components valkey-9.2.2
grep -q 'unreviewed release input' "$tmp/rejected"
test ! -e "$tmp/leak"
cp examples/valkey-standalone.yaml "$tmp/v1/examples/"
rm "$tmp/v1/release/reviewed.json"
reject "$ed" release unpack "$full" "$tmp/v1" "$tmp/key.pub"
reject "$ed" release unpack "$full" "$tmp/bad" "$tmp/wrong.pub"
test ! -e "$tmp/bad"
export ED_COMPONENTS=valkey-9.2.2,mysql-8.4
ED_OUTPUT=$tmp/update ED_BASE=$tmp/v1 sh scripts/release.sh
patch=$tmp/update/delta.edrelease
reject "$ed" release unpack "$patch" "$tmp/bad" "$tmp/key.pub"
"$ed" release unpack "$patch" "$tmp/v2" "$tmp/key.pub" --base "$tmp/v1"
"$ed" release verify "$tmp/v2" "$tmp/key.pub"
"$ed" bundle verify "$tmp/v2/dist/mysql-8.4.edbundle" "$tmp/v2/dist/mysql-8.4.pub" >/dev/null
reject "$ed" release unpack "$patch" "$tmp/bad" "$tmp/key.pub" --base "$tmp/v2"
touch "$tmp/v1/customer.key"
reject "$ed" release verify "$tmp/v1" "$tmp/key.pub"
rm "$tmp/v1/customer.key"
p=$tmp/v1/docs/P8.md
rm "$p"
ln -s "$PWD/docs/P8.md" "$p"
reject "$ed" release verify "$tmp/v1" "$tmp/key.pub"
rm "$p"
echo tamper >"$p"
reject "$ed" release unpack "$patch" "$tmp/bad" "$tmp/key.pub" --base "$tmp/v1"
echo tamper >>"$tmp/v2/release.lock.json"
reject "$ed" release verify "$tmp/v2" "$tmp/key.pub"
printf broken | dd of="$full" bs=1 seek=20000 conv=notrunc 2>/dev/null
reject "$ed" release unpack "$full" "$tmp/bad" "$tmp/key.pub"
test ! -e "$tmp/bad"
echo "P8 release tests passed"
