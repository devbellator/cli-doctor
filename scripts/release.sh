#!/bin/sh
set -eu

version=${1:?Usage: scripts/release.sh vX.Y.Z OUTPUT_DIRECTORY}
dest=${2:?Supply an output directory}
case "$version" in v[0-9]*) ;; *) echo "Expected a v-prefixed release tag" >&2; exit 1 ;; esac
mkdir -p "$dest"
dest=$(cd "$dest" && pwd)
cd "$(dirname "$0")/.."
if ! grep -Fxq "version=$version" install.sh; then
  echo "Set the version in install.sh to $version before building." >&2
  exit 1
fi
cp install.sh "$dest/install.sh"
for os in darwin linux; do
  for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -buildvcs=false -trimpath \
      -ldflags="-s -w -X main.version=${version#v}" -o "$dest/cli-doctor-$os-$arch" .
  done
done
cd "$dest"
set -- cli-doctor-darwin-amd64 cli-doctor-darwin-arm64 cli-doctor-linux-amd64 cli-doctor-linux-arm64 install.sh
if command -v sha256sum >/dev/null 2>&1; then
  sha256sum "$@" > SHA256SUMS
else
  shasum -a 256 "$@" > SHA256SUMS
fi
