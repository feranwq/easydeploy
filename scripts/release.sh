#!/bin/sh
# Run after building Darwin arm64 and both Linux controllers.
set -eu
umask 077
cd "$(dirname "$0")/.."
: "${ED_REPO:?absolute component store}" "${ED_SIGN_KEY:?private signing seed}" "${ED_OUTPUT:?new output directory}"
tool=${ED_TOOL:-./dist/easydeploy}
components=${ED_COMPONENTS:-valkey-9.2.2,mysql-8.4,kubernetes,helm}
mkdir "$ED_OUTPUT"
tmp=$(mktemp -d "$ED_OUTPUT/.build-XXXXXX")
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/dist" "$tmp/out"
cp -R docs examples release "$tmp/"
for bin in easydeploy easydeploy-linux-amd64 easydeploy-linux-arm64; do
 cp "${ED_BIN_DIR:-dist}/$bin" "$tmp/dist/"
done
for name in valkey-9.2.2 mysql-8.4 kubernetes helm; do
 case ",$components," in
 *,"$name",*) cp -R "$ED_REPO/$name.edbundle" "$ED_REPO/$name.pub" "$tmp/dist/";;
 esac
done
set --
archive=full.edrelease
if [ -n "${ED_BASE:-}" ]; then
 set -- --base "$ED_BASE"
 archive=delta.edrelease
fi
cp "$ED_SIGN_KEY.pub" "$tmp/out/release.pub"
local_flag=
if [ "${ED_LOCAL_COMPONENTS:-0}" = 1 ]; then local_flag=--local-components; fi
"$tool" release pack $local_flag "$tmp" "$tmp/out/$archive" "$ED_SIGN_KEY" --components "$components" "$@"
"$tool" release unpack "$tmp/out/$archive" "$tmp/site" "$tmp/out/release.pub" "$@"
"$tool" release verify "$tmp/site" "$tmp/out/release.pub"
cp "$tmp/site"/dist/easydeploy* "$tmp/site"/release.* "$tmp/out/"
cp "$tmp/site/docs/P8.md" "$tmp/site/docs/P8-support.md" "$tmp/site/docs/P8-upgrade.md" "$tmp/out/"
(
 cd "$tmp/out"
 if command -v sha256sum >/dev/null; then sha256sum ./*; else shasum -a 256 ./*; fi
) > "$tmp/SHA256SUMS"
mv "$tmp/out/"* "$tmp/SHA256SUMS" "$ED_OUTPUT/"
