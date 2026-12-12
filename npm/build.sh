#!/bin/sh
# Builds the universal macOS binary the npm package ships. Run by `npm pack` and `npm publish`.
set -eu
cd "$(dirname "$0")"
out=$PWD/bin
for arch in arm64 amd64; do
    (cd ../chtui && CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -buildvcs=false -ldflags "-s -w" -o "$out/chtui-$arch" .)
done
lipo -create -output "$out/chtui" "$out/chtui-arm64" "$out/chtui-amd64"
rm "$out/chtui-arm64" "$out/chtui-amd64"
codesign --force --sign - "$out/chtui"
