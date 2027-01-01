#!/bin/sh
# Makes target/installers/Crewhatch-<version>-mac.dmg, for Apple and Intel Macs.
#
# To sign it:    MAC_SIGN_IDENTITY  "Developer ID Application: …", in the keychain
# and for Apple to approve it (notarize), a key from App Store Connect:
#                NOTARY_KEY_FILE, NOTARY_KEY_ID, NOTARY_ISSUER
set -eu
cd "$(dirname "$0")/.."
version=$(packaging/version.sh)
dmg=target/installers/Crewhatch-$version-mac.dmg
export MACOSX_DEPLOYMENT_TARGET=11.0
mkdir -p target/installers

for arch in aarch64 x86_64; do
  rustup target add "$arch-apple-darwin"
  cargo build --release --locked --bin crewhatch-desktop --target "$arch-apple-darwin"
done

stage=$(mktemp -d)
trap 'rm -rf "${stage:?}"' EXIT
mkdir "$stage/disk"
lipo -create -output "$stage/both" \
  target/aarch64-apple-darwin/release/crewhatch-desktop \
  target/x86_64-apple-darwin/release/crewhatch-desktop
python3 packaging/licences.py aarch64-apple-darwin x86_64-apple-darwin > "$stage/licences.txt"
LICENCES=$stage/licences.txt packaging/mac-pack.sh "$stage/both" "$stage/disk"
ln -s /Applications "$stage/disk/Applications"
hdiutil create -quiet -ov -volname Crewhatch -srcfolder "$stage/disk" -fs HFS+ -format UDZO "$dmg"

if [ -n "${MAC_SIGN_IDENTITY:-}" ]; then
  codesign --timestamp --sign "$MAC_SIGN_IDENTITY" "$dmg"
fi
if [ -n "${NOTARY_KEY_FILE:-}" ]; then
  xcrun notarytool submit "$dmg" --wait --timeout 30m \
    --key "$NOTARY_KEY_FILE" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER"
  # Keeps the approval in the file, so it opens without the internet too. This
  # fails when Apple said no.
  xcrun stapler staple "$dmg"
fi
echo "Made desktop/$dmg"
