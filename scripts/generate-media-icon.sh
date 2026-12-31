#!/bin/sh
# Run on macOS with Xcode and the desktop npm dependencies installed.
set -eu
cd "$(dirname "$0")/.."
ictool="$(xcode-select -p)/../Applications/Icon Composer.app/Contents/Executables/ictool"
master=desktop-worker/src-tauri/icons/app-icon.png
"$ictool" media.icon --export-image --output-file "$PWD/$master" --platform macOS --rendition Default --width 1024 --height 1024 --scale 1
sips -Z 128 "$master" --out desktop-worker/public/icon.png >/dev/null
cp desktop-worker/public/icon.png worker/console/public/icon.png
sips -Z 32 "$master" --out desktop-worker/src-tauri/icons/tray.png >/dev/null
cd desktop-worker
node_modules/.bin/tauri icon src-tauri/icons/app-icon.png
