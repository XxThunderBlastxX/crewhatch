#!/bin/bash
# Makes a .deb for Debian and Ubuntu, and a .tar.gz for other systems, in
# target/installers. It works on systems at least as new as the one it runs on.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(packaging/version.sh)
mkdir -p target/installers
out=$PWD/target/installers
arch=$(dpkg --print-architecture)
name=crewhatch-desktop

cargo build --release --locked --bin $name
stage=$(mktemp -d)
trap 'rm -rf "${stage:?}"' EXIT
root=$stage/deb
install -Dm755 target/release/$name "$root/usr/bin/$name"
install -Dm644 packaging/$name.desktop "$root/usr/share/applications/$name.desktop"
install -Dm644 assets/icon/icon.png "$root/usr/share/icons/hicolor/512x512/apps/$name.png"
install -d "$root/usr/share/doc/$name"
python3 packaging/licences.py "$(rustc -vV | sed -n 's/^host: //p')" > "$root/usr/share/doc/$name/copyright"

# The same files for any other system.
plain=$stage/crewhatch-$version
cp -r "$root/usr" "$plain"
cat > "$plain/README" <<README
Copy these folders into ~/.local, or into /usr/local for everyone:

  cp -r bin share ~/.local/

Then open Crewhatch from the menu, or start crewhatch-desktop. It needs a
graphics driver with Vulkan, and the libraries xkbcommon and fontconfig.
README
tar -C "$stage" --owner=0 --group=0 -czf "$out/Crewhatch-$version-linux-$arch.tar.gz" "crewhatch-$version"

# The packages with the libraries it is linked to. The tool wants this file.
mkdir "$stage/debian"
touch "$stage/debian/control"
needs=$(cd "$stage" && dpkg-shlibdeps -O "$root/usr/bin/$name" | sed -n 's/^shlibs:Depends=//p')
install -d "$root/DEBIAN"
# Vulkan and Wayland are opened while it runs, so the list above misses them.
cat > "$root/DEBIAN/control" <<CONTROL
Package: $name
Version: $version
Architecture: $arch
Maintainer: Crewhatch <noreply@localhost>
Section: net
Priority: optional
Installed-Size: $(du -sk "$root/usr" | cut -f1)
Depends: $needs, libvulkan1, libwayland-client0
Recommends: mesa-vulkan-drivers | vulkan-icd, gnome-keyring | org.freedesktop.secrets, xdg-desktop-portal
Description: Team chat where some teammates are AI
 Crewhatch without a browser. It talks to your own Crewhatch server.
CONTROL
dpkg-deb --root-owner-group --build "$root" "$out/Crewhatch-$version-linux-$arch.deb" >/dev/null
echo "Made Crewhatch-$version-linux-$arch.deb and .tar.gz in desktop/target/installers"
