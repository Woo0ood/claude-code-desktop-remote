#!/bin/sh
# Builds the macOS release archive: one universal binary (Apple silicon and Intel) with the licenses and READMEs.
# Usage: scripts/package-release.sh <version, e.g. v0.1.0>. Run from the repository root on macOS, after `make web`.
# Writes release/ccdr-macos.tar.gz and release/checksums.txt.
set -eu

version=${1:?usage: scripts/package-release.sh <version>}
test -f web/dist/index.html && test -f web/dist/admin/admin.html || { echo "build the web pages first: make web" >&2; exit 1; }

out=release
rm -rf "$out"
mkdir -p "$out/build" "$out/ccdr"

for arch in arm64 amd64; do
  GOOS=darwin GOARCH=$arch CGO_ENABLED=0 GOTOOLCHAIN=local \
    go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$out/build/ccdr-$arch" ./cmd/ccdr
done
lipo -create -output "$out/ccdr/ccdr" "$out/build/ccdr-arm64" "$out/build/ccdr-amd64"
# Apple silicon runs only signed code; an ad-hoc signature is enough for a program that is not notarized.
codesign --force --sign - "$out/ccdr/ccdr"

cp LICENSE README.md README.zh-CN.md "$out/ccdr/"
cp -R licenses "$out/ccdr/licenses"

tar -C "$out" -czf "$out/ccdr-macos.tar.gz" ccdr
(cd "$out" && shasum -a 256 ccdr-macos.tar.gz > checksums.txt)
rm -rf "$out/build"
echo "$out/ccdr-macos.tar.gz ($(lipo -archs "$out/ccdr/ccdr"))"
