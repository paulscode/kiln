#!/bin/sh
# Rebuild everything in the brand set that is derived from the SVG masters:
#
#   1. icon.svg (repo root, the StartOS package icon) = icon-master.svg without comments and indentation
#   2. the PNG exports in this directory, drawn by headless Chrome
#
#   assets/brand/render.sh            # from anywhere in the repository
#   CHROME=chromium assets/brand/render.sh
#
# Chrome draws an SVG that has a viewBox and no width/height to fill the window, so the window
# size is the output size. --default-background-color=00000000 keeps the PNG transparent.
set -eu

CHROME="${CHROME:-google-chrome}"
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"

sed -e 's/<!--.*-->//' -e 's/^ *//' "$here/icon-master.svg" | tr -d '\n' > "$root/icon.svg"
printf '\n' >> "$root/icon.svg"
size=$(wc -c < "$root/icon.svg")
echo "icon.svg  $size bytes"
# StartOS refuses a package icon over 40 KiB.
[ "$size" -le 40960 ] || { echo "icon.svg is over 40960 bytes" >&2; exit 1; }

shot() { # <source> <png> <width> <height>
  "$CHROME" --headless=new --disable-gpu --hide-scrollbars --force-device-scale-factor=1 \
    --default-background-color=00000000 --window-size="$3,$4" \
    --screenshot="$2" "file://$1" >/dev/null 2>&1
  echo "$(basename "$2")  ${3}x${4}  $(wc -c < "$2") bytes"
}

shot "$root/icon.svg"            "$here/icon-512.png"       512  512
shot "$root/icon.svg"            "$here/icon-192.png"       192  192
shot "$root/icon.svg"            "$here/logo.png"           480  480
shot "$here/social-preview.svg"  "$here/social-preview.png" 1280 640
shot "$here/contact-sheet.html"  "$here/contact-sheet.png"  1400 1760
