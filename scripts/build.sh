#!/usr/bin/env bash
# Package the combined host and viewer on macOS with Go, Xcode tools and librsvg.
set -euo pipefail
cd "$(dirname "$0")/.."
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p dist
stage=$(cd "$stage" && pwd)
cp README.md VIEWER.md THIRD_PARTY_NOTICES.txt "$stage/"

build() {
  GOOS=$1 GOARCH=$2 CGO_ENABLED=$3 go build -trimpath -ldflags="-s -w" \
    -o "$stage/$4" .
}
build windows amd64 0 remote-screen-windows-x64.exe
build linux amd64 0 remote-screen-linux-x64
go build -o "$stage/package" ./cmd/package

app="Remote Screen.app"
contents="$stage/$app/Contents"
mkdir -p "$contents/MacOS" "$contents/Resources" "$stage/app.iconset"
for arch in arm64 amd64; do
  MACOSX_DEPLOYMENT_TARGET=13.0 CC=/usr/bin/clang build darwin "$arch" 1 "$arch"
done
exe="$contents/MacOS/remote-screen"
lipo -create "$stage/arm64" "$stage/amd64" -output "$exe"
for arch in arm64 x86_64; do lipo -archs "$exe" | grep -qw "$arch"; done
for size in 16 32 128 256 512; do
  prefix="$stage/app.iconset/icon_${size}x${size}"
  rsvg-convert -w "$size" web/icon.svg -o "$prefix.png"
  rsvg-convert -w "$((size * 2))" web/icon.svg -o "$prefix@2x.png"
done
iconutil -c icns "$stage/app.iconset" -o "$contents/Resources/app.icns"
cat > "$contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Remote Screen</string>
  <key>CFBundleExecutable</key><string>remote-screen</string>
  <key>CFBundleIdentifier</key><string>local.remotescreen.app</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleIconFile</key><string>app</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>CFBundleShortVersionString</key><string>0.2.0</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSLocalNetworkUsageDescription</key><string>Host extra displays or connect to another computer on your local network.</string>
</dict></plist>
PLIST
plutil -lint "$contents/Info.plist"
"$stage/package" prepare "$stage"
codesign --force --sign - "$stage/$app"
codesign --verify --deep --strict "$stage/$app"
"$stage/package" assemble "$stage"
for archive in "$stage"/remote-screen-*.zip; do
  unzip -tq "$archive"
  mv "$archive" dist/
done
ditto "$stage/$app" "dist/$app"
codesign --verify --deep --strict "dist/$app"
# Preserve the original command-line path for existing host scripts.
cp "$exe" "$stage/remote-screen-macos"
mv "$stage/remote-screen-macos" dist/

mv "$stage/remote-screen-windows-x64.exe" "$stage/remote-screen-linux-x64" dist/
