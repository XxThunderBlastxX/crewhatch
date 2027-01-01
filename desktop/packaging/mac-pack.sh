#!/bin/sh
# Puts a built program into Crewhatch.app: mac-pack.sh <program> <folder>
# It is signed with MAC_SIGN_IDENTITY. Without one the signature says nothing
# about who made it, and the app only opens freely on the Mac that built it.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
program=$1
app=${2:?a folder to put it in}/Crewhatch.app
version=$("$here/version.sh")
rm -rf "${app:?}"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$program" "$app/Contents/MacOS/Crewhatch"
cp "$here/../assets/icon/icon.icns" "$app/Contents/Resources/Crewhatch.icns"
[ -z "${LICENCES:-}" ] || cp "$LICENCES" "$app/Contents/Resources/licences.txt"
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Crewhatch</string>
  <key>CFBundleIdentifier</key><string>Crewhatch.Desktop</string>
  <key>CFBundleExecutable</key><string>Crewhatch</string>
  <key>CFBundleIconFile</key><string>Crewhatch</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>LSApplicationCategoryType</key><string>public.app-category.business</string>
  <key>NSHighResolutionCapable</key><true/>
</dict></plist>
PLIST
if [ -n "${MAC_SIGN_IDENTITY:-}" ]; then
  # Apple only approves apps with the hardened runtime and a real time stamp.
  codesign --force --options runtime --timestamp --sign "$MAC_SIGN_IDENTITY" "$app"
else
  codesign --force --options runtime --sign - "$app"
fi
