#!/bin/bash
# Opens the installed app on a pretend screen and keeps a picture of it.
set -euo pipefail
cd "$(dirname "$0")/.."
mkdir -p shots
desktop-file-validate /usr/share/applications/crewhatch-desktop.desktop
export DISPLAY=:97
Xvfb $DISPLAY -screen 0 1200x860x24 >/dev/null 2>&1 &
screen=$!
trap 'kill $app $manager $screen 2>/dev/null || true' EXIT
app='' manager=''
sleep 1
openbox >/dev/null 2>&1 &
manager=$!
dbus-run-session -- crewhatch-desktop > shots/linux.txt 2>&1 &
app=$!
sleep 10
cat shots/linux.txt
kill -0 $app
xwininfo -root -tree | grep '"Crewhatch"'
xwd -root -silent | convert xwd:- shots/linux.png
# A window that stayed blank has hardly any colours.
colours=$(identify -format %k shots/linux.png)
echo "$colours colours"
[ "$colours" -gt 50 ]
