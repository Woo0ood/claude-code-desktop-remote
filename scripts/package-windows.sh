#!/bin/sh
# Build portable Windows release ZIPs on macOS or Linux after building the web.
# Usage: sh scripts/package-windows.sh v0.1.0 (from the repository root).
set -eu
version=${1:?usage: scripts/package-windows.sh <version>}
test -f web/dist/index.html && test -f web/dist/admin/admin.html || { echo "build the web pages first: make web" >&2; exit 1; }

mkdir -p release
out=$(cd release && pwd)
stage=$(mktemp -d "$out/.windows.XXXXXX")
trap 'rm -rf "$stage"' 0
for arch in amd64 arm64; do
  dir="$stage/$arch"
  mkdir -p "$dir/ccdr"
  GOOS=windows GOARCH=$arch CGO_ENABLED=0 GOTOOLCHAIN=local \
    go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$dir/ccdr/ccdr.exe" ./cmd/ccdr
  cp LICENSE README.md README.zh-CN.md "$dir/ccdr/"
  cp -R licenses "$dir/ccdr/licenses"
  archive="$stage/ccdr-windows-$arch.zip"
  (cd "$dir" && zip -q -X -r "$archive" ccdr)
  mv "$archive" "$out/"
  echo "release/ccdr-windows-$arch.zip"
done
