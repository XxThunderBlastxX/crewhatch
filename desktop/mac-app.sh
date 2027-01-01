#!/bin/sh
# Packs the app as Crewhatch.app, to try it on this Mac. macOS shows
# notifications only from a packed app. It isn't signed for other computers.
set -eu
cd "$(dirname "$0")"
cargo build --release "$@"
app=target/Crewhatch.app
rm -rf "$app"
mkdir -p "$app/Contents/MacOS"
cp target/release/crewhatch-desktop "$app/Contents/MacOS/Crewhatch"
version=$(sed -n 's/^version = "\(.*\)"/\1/p' Cargo.toml | head -1)
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Crewhatch</string>
  <key>CFBundleIdentifier</key><string>Crewhatch.Desktop</string>
  <key>CFBundleExecutable</key><string>Crewhatch</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
codesign --force --sign - "$app"
echo "Packed $app. Open it with: open desktop/$app"
