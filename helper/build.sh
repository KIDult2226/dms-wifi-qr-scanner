#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../bin/wifi-qr-camera-linux-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ../bin/wifi-qr-camera-linux-arm64 .
chmod 755 ../bin/wifi-qr-camera ../bin/wifi-qr-camera-linux-*
ls -la ../bin
