#!/bin/bash
# Makes target/installers/Crewhatch-<version>-windows-setup.exe. Runs on
# Windows in Git Bash and needs Inno Setup 6, which GitHub's machines have.
#
# To sign it, set WINDOWS_SIGN_STORETYPE and what sign-windows.sh says with it.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(packaging/version.sh)
mkdir -p target/installers target/windows

cargo build --release --locked --bin crewhatch-desktop
cp target/release/crewhatch-desktop.exe target/windows/Crewhatch.exe
# A new Windows doesn't have Microsoft's C library, so it must be built in.
if grep -qai 'vcruntime140' target/windows/Crewhatch.exe; then
  echo "The program needs vcruntime140.dll. Is desktop/.cargo/config.toml there?" >&2
  exit 1
fi
python packaging/licences.py x86_64-pc-windows-msvc > target/windows/licences.txt

options=("//DVersion=$version")
if [ -n "${WINDOWS_SIGN_STORETYPE:-}" ]; then
  packaging/sign-windows.sh target/windows/Crewhatch.exe
  # Inno Setup signs the installer and the uninstaller with this. $f is the
  # file, and $q a quotation mark.
  bash=$(cygpath -w "$(command -v bash)")
  script=$(cygpath -m "$PWD/packaging/sign-windows.sh")
  options+=("//DSign" "//Screwhatch=\$q$bash\$q \$q$script\$q \$f")
fi
"${ISCC:-/c/Program Files (x86)/Inno Setup 6/ISCC.exe}" //Qp "${options[@]}" packaging/windows.iss
echo "Made desktop/target/installers/Crewhatch-$version-windows-setup.exe"
