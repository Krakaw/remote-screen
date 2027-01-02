#!/usr/bin/env bash
# Package the combined host and viewer on macOS with Go and Xcode tools.
set -euo pipefail
command -v makensis >/dev/null || { echo "Install makensis for the Windows installer: brew install makensis" >&2; exit 1; }
cd "$(dirname "$0")/.."
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p dist
stage=$(cd "$stage" && pwd)
cp README.md VIEWER.md THIRD_PARTY_NOTICES.txt "$stage/"

build() {
  GOOS=$1 GOARCH=$2 CGO_ENABLED=$3 go build -trimpath -ldflags="-s -w -X remote-screen/internal/update.Version=${RELEASE_TAG:-}" \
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
swift macos/icon.swift "$stage/app.iconset"
iconutil -c icns "$stage/app.iconset" -o "$contents/Resources/app.icns"
cp macos/Info.plist "$contents/"
if [[ -n "${RELEASE_VERSION:-}" ]]; then
  plutil -replace CFBundleShortVersionString -string "$RELEASE_VERSION" "$contents/Info.plist"
  plutil -replace CFBundleVersion -string "$RELEASE_VERSION" "$contents/Info.plist"
fi
plutil -lint "$contents/Info.plist"
"$stage/package" prepare "$stage"
codesign --force --sign "${CODESIGN_IDENTITY:--}" "$stage/$app"
codesign --verify --deep --strict "$stage/$app"
"$stage/package" assemble "$stage"

# Keep the ZIP for in-app updates and LAN downloads.
mkdir "$stage/installer"
ditto "$stage/$app" "$stage/installer/$app"
ln -s /Applications "$stage/installer/Applications"
dmg=remote-screen-macos.dmg
hdiutil create -quiet -format UDZO -fs HFS+ -volname "Remote Screen" \
  -srcfolder "$stage/installer" "$stage/$dmg"
hdiutil verify -quiet "$stage/$dmg"
mv "$stage/$dmg" dist/
for archive in "$stage"/remote-screen-*.zip; do
  unzip -tq "$archive"
  mv "$archive" dist/
done
# The installer adds SDL2 to the Windows ZIP. Update the version and hash together.
sdl=SDL2-2.32.10-win32-x64.zip
curl -fsSL --retry 3 -o "$stage/$sdl" "https://github.com/libsdl-org/SDL/releases/download/release-2.32.10/$sdl"
echo "6cf9706eefd0a4a06dc764007934d428afaf029fabdd408a9e646048c91e18fb  $stage/$sdl" | shasum -a 256 -c - >/dev/null
unzip -q dist/remote-screen-windows-x64.zip -d "$stage/windows"
unzip -q "$stage/$sdl" SDL2.dll README-SDL.txt -d "$stage/windows"
setup=remote-screen-windows-x64-setup.exe
makensis -V2 -WX "-DSTAGE=$stage/windows" "-DOUT=$stage/$setup" "-DVERSION=${RELEASE_VERSION:-dev}" windows/installer.nsi
mv "$stage/$setup" dist/
if [[ -d "dist/$app" ]]; then mv "dist/$app" "$stage/previous.app"; fi
ditto "$stage/$app" "dist/$app"
codesign --verify --deep --strict "dist/$app"
# Preserve the original command-line path for existing host scripts.
cp "$exe" "$stage/remote-screen-macos"
mv "$stage/remote-screen-macos" dist/

mv "$stage/remote-screen-windows-x64.exe" "$stage/remote-screen-linux-x64" dist/
