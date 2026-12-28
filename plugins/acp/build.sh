#!/bin/sh
# Build every entry from macOS with Xcode command line tools.
set -eu
cd "$(dirname "$0")"
for os in darwin linux windows; do
  for arch in arm64 amd64; do
    cgo=0
    suffix=
    if [ "$os" = darwin ]; then cgo=1; fi
    if [ "$os" = windows ]; then suffix=.exe; fi
    GOOS=$os GOARCH=$arch CGO_ENABLED=$cgo go build -trimpath -ldflags='-s -w' -o "bin/$os-$arch/acp$suffix" .
  done
done
