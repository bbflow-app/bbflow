#!/bin/sh
# make release-assets calls this script after the frontend build.
set -eu
version=${1:?Usage: sh scripts/package-release.sh VERSION}
printf '%s\n' "$version" | LC_ALL=C grep -Eq '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' || {
    printf 'Release version must have the form 0.0.1\n' >&2
    exit 1
}
cd "$(dirname "$0")/.."
output=bin/releases/v$version
# Require a fresh output directory so stale assets cannot enter a release.
mkdir -p bin/releases
mkdir "$output"
stage=$(mktemp -d "$output/.stage.XXXXXX")
trap 'rm -rf "$stage"' EXIT
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath \
    -ldflags "-X main.instanceDirName=.bbflow -X main.version=$version" \
    -o "$stage/bbflow" ./cmd/bbflow
cp LICENSE "$stage/LICENSE"
cp internal/webui/dist/assets/licenses.txt "$stage/THIRD_PARTY_NOTICES.txt"
COPYFILE_DISABLE=1 tar -czf "$output/bbflow_${version}_darwin_arm64.tar.gz" -C "$stage" bbflow LICENSE THIRD_PARTY_NOTICES.txt
rm -rf "$stage"
cp internal/install/install.sh "$output/install.sh"
printf '{"version":"%s","pluginApiVersions":[2,3]}\n' "$version" > "$output/release.json"
(cd "$output" && shasum -a 256 ./*.tar.gz install.sh release.json | sed 's|  ./|  |' > checksums.txt)
printf 'Release assets: %s\n' "$output"
