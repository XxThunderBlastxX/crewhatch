#!/bin/sh
# Packs the app as Crewhatch.app, to try it on this Mac. macOS shows
# notifications only from a packed app. packaging/mac.sh makes the installer.
set -eu
cd "$(dirname "$0")"
cargo build --release "$@"
packaging/mac-pack.sh target/release/crewhatch-desktop target
echo "Packed target/Crewhatch.app. Open it with: open desktop/target/Crewhatch.app"
