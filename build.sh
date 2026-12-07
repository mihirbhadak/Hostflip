#!/bin/sh
# Local build for Windows + Linux (works from any OS with Go). The macOS app is built by
# .github/workflows/build.yml, because the Mac tray code can only be compiled on a Mac.
set -e
mkdir -p dist
export CGO_ENABLED=0
V="-X main.version=${VERSION:-dev}"
GOOS=windows GOARCH=amd64 go build -ldflags "-s -w -H=windowsgui $V" -o dist/Hostflip-windows.exe .
GOOS=linux   GOARCH=amd64 go build -ldflags "-s -w $V" -o dist/hostflip-linux-amd64 .
GOOS=linux   GOARCH=arm64 go build -ldflags "-s -w $V" -o dist/hostflip-linux-arm64 .
ls -l dist
