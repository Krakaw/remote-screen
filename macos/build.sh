#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist
tmp=$(mktemp -d dist/build.XXXXXXXX)
trap 'rm -rf "$tmp"' EXIT
app="$tmp/Remote Screen.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources" "$tmp/App.iconset"
cp macos/Info.plist "$app/Contents/"
swift macos/icon.swift "$tmp/App.iconset"
iconutil -c icns "$tmp/App.iconset" -o "$app/Contents/Resources/RemoteScreen.icns"

export MACOSX_DEPLOYMENT_TARGET=13.0 CGO_ENABLED=1
for arch in arm64 amd64; do
    GOARCH=$arch go build -trimpath -o "$tmp/$arch" .
done
lipo -create "$tmp/arm64" "$tmp/amd64" -output "$app/Contents/MacOS/remote-screen"
codesign --force --sign "${CODESIGN_IDENTITY:--}" "$app"
codesign --verify --strict "$app"
rm -rf "dist/Remote Screen.app"
mv "$app" dist/
echo "Built dist/Remote Screen.app"
