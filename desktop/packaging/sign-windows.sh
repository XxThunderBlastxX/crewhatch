#!/bin/bash
# Signs one Windows program with jsign, which knows most places that keep
# certificates: https://ebourg.github.io/jsign/
#
#   WINDOWS_SIGN_STORETYPE   the kind of place: ESIGNER, CERTUMCLOUD, DIGICERTONE, …
#   WINDOWS_SIGN_KEYSTORE    its address or file, where it needs one
#   WINDOWS_SIGN_STOREPASS   how to sign in there
#   WINDOWS_SIGN_ALIAS       which certificate, where there are several
#   WINDOWS_SIGN_KEYPASS     a second secret, where it needs one
#   JSIGN                    jsign's .jar
set -euo pipefail
file=$1
# Inno Setup passes C:\ paths.
if command -v cygpath >/dev/null; then file=$(cygpath -m "$file"); fi
options=(--storetype "$WINDOWS_SIGN_STORETYPE")
[ -z "${WINDOWS_SIGN_KEYSTORE:-}" ] || options+=(--keystore "$WINDOWS_SIGN_KEYSTORE")
[ -z "${WINDOWS_SIGN_ALIAS:-}" ] || options+=(--alias "$WINDOWS_SIGN_ALIAS")
# "env:" keeps the secrets out of the list of running programs.
[ -z "${WINDOWS_SIGN_STOREPASS:-}" ] || options+=(--storepass env:WINDOWS_SIGN_STOREPASS)
[ -z "${WINDOWS_SIGN_KEYPASS:-}" ] || options+=(--keypass env:WINDOWS_SIGN_KEYPASS)
# The time stamp keeps the signature good after the certificate has ended.
java -jar "$JSIGN" "${options[@]}" --alg SHA-256 --name Crewhatch \
  --tsaurl "${WINDOWS_SIGN_TSA:-http://timestamp.digicert.com}" --tsmode RFC3161 --tsretries 3 "$file"
