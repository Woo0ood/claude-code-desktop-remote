#!/bin/sh
# Builds the release archives, each a ccdr/ folder with the program, the licenses and the READMEs:
# macOS, one universal binary (Apple silicon and Intel); Linux and Windows, x86-64 and arm64.
# Usage: scripts/package-release.sh <version, e.g. v0.1.0>. Run from the repository root on macOS, after `make web`.
# Writes release/ccdr-macos.tar.gz, release/ccdr-linux-amd64.tar.gz, release/ccdr-linux-arm64.tar.gz,
# release/ccdr-windows-amd64.zip, release/ccdr-windows-arm64.zip and release/checksums.txt.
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

docs() {
  cp LICENSE README.md README.zh-CN.md "$1/"
  cp -R licenses "$1/licenses"
}
docs "$out/ccdr"
COPYFILE_DISABLE=1 tar --no-xattrs -C "$out" -czf "$out/ccdr-macos.tar.gz" ccdr
echo "$out/ccdr-macos.tar.gz ($(lipo -archs "$out/ccdr/ccdr"))"

# Claude Code itself ships for Linux on x86-64 and arm64 only. Static binaries run on glibc and musl alike.
for arch in amd64 arm64; do
  dir="$out/linux-$arch"
  mkdir -p "$dir/ccdr"
  GOOS=linux GOARCH=$arch CGO_ENABLED=0 GOTOOLCHAIN=local \
    go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$dir/ccdr/ccdr" ./cmd/ccdr
  docs "$dir/ccdr"
  COPYFILE_DISABLE=1 tar --no-xattrs -C "$dir" -czf "$out/ccdr-linux-$arch.tar.gz" ccdr
  rm -rf "$dir"
  echo "$out/ccdr-linux-$arch.tar.gz"
done

# The Windows packaging step is portable and can also be exercised on Linux.
sh scripts/package-windows.sh "$version"

(cd "$out" && shasum -a 256 ccdr-macos.tar.gz ccdr-linux-amd64.tar.gz ccdr-linux-arm64.tar.gz \
  ccdr-windows-amd64.zip ccdr-windows-arm64.zip > checksums.txt)
rm -rf "$out/build"
