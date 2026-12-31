#!/bin/sh
# Cross-compile all plugin entries without a C toolchain.
set -eu
cd "$(dirname "$0")"
for os in darwin linux windows; do
  for arch in arm64 amd64; do
    suffix=
    if [ "$os" = windows ]; then suffix=.exe; fi
    GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o "bin/$os-$arch/acp$suffix" .
  done
done
