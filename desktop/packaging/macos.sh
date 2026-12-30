#!/usr/bin/env bash
# Builds an UNSIGNED development PKG on macOS with the app and the CLI
# (docs/specs/2026-12-30-desktop-ui-design.md, 9.3). There are no Apple
# Developer ID certificates yet, so macOS refuses to open the package until the
# user allows it. Do not publish it.
#
# usage: macos.sh VERSION CLI
set -euo pipefail
version=$1 cli=$2
cd "$(dirname "$0")/.."

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
app="$work/root/Applications/agent-sandbox.app/Contents"
mkdir -p "$app/MacOS" "$app/Resources" "$work/root/usr/local/bin" "$work/icon.iconset"
install -m 0755 dist/agent-sandbox-desktop "$app/MacOS/agent-sandbox-desktop"
install -m 0755 "$cli" "$work/root/usr/local/bin/agent-sandbox"

for size in 16 32 128 256; do
  sips -z $size $size packaging/icon.png --out "$work/icon.iconset/icon_${size}x${size}.png" >/dev/null
done
iconutil -c icns "$work/icon.iconset" -o "$app/Resources/icon.icns"

# CFBundleShortVersionString allows only numbers.
cat >"$app/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>com.kubermatic.agent-sandbox</string>
  <key>CFBundleName</key><string>agent-sandbox</string>
  <key>CFBundleExecutable</key><string>agent-sandbox-desktop</string>
  <key>CFBundleIconFile</key><string>icon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>${version%%-*}</string>
  <key>CFBundleVersion</key><string>${version%%-*}</string>
  <key>LSMinimumSystemVersion</key><string>26.0</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
plutil -lint "$app/Info.plist"
codesign --force --sign - "$work/root/Applications/agent-sandbox.app" # ad hoc: Apple silicon runs no code without one

# By default the Installer would update a copy of the app that lies elsewhere.
pkgbuild --analyze --root "$work/root" "$work/components.plist"
plutil -replace 0.BundleIsRelocatable -bool NO "$work/components.plist"
out="dist/agent-sandbox-UNSIGNED-DEV-$version-macos-arm64.pkg"
pkgbuild --root "$work/root" --component-plist "$work/components.plist" --identifier com.kubermatic.agent-sandbox.pkg \
  --version "${version%%-*}" --min-os-version 26.0 --install-location / "$out"
echo "$out: unsigned development build, do not publish"
