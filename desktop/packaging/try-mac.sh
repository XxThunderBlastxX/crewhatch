#!/bin/sh
# Opens the app from the newest installer, and checks its signature.
set -eu
cd "$(dirname "$0")/.."
dmg=target/installers/Crewhatch-$(packaging/version.sh)-mac.dmg
disk=$(mktemp -d)
app=
trap '[ -z "$app" ] || kill "$app" 2>/dev/null || true; sleep 1; hdiutil detach -quiet "$disk"' EXIT
hdiutil attach -quiet -nobrowse -readonly -mountpoint "$disk" "$dmg"
ls -l "$disk"
codesign --verify --deep --strict --verbose=2 "$disk/Crewhatch.app"
lipo -archs "$disk/Crewhatch.app/Contents/MacOS/Crewhatch"
# Says whether another Mac would open it. Without signing it wouldn't.
spctl --assess --type execute --verbose=2 "$disk/Crewhatch.app" || true
CREWHATCH_DESKTOP_PROFILE=try-installer "$disk/Crewhatch.app/Contents/MacOS/Crewhatch" &
app=$!
sleep 6
kill -0 "$app"
echo "The app opened and kept running."
