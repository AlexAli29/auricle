#!/usr/bin/env bash
# Render both modes in the same real shell. Keep reference captures out of Pages.
set -euo pipefail
cd "$(dirname "$0")/.."
out=build/omarchy-qa
dest=site/assets/omarchy
mkdir -p "$dest"
for locale in ru en; do
  for theme in tokyo-night catppuccin-latte; do
    python3 scripts/verify-omarchy.py --demo --theme "$theme" --lang "$locale"
    for mode in anc transparency; do
      name="$locale-$theme-$mode"
      magick "$out/$name.png" -quality 95 "$dest/$name.webp"
      magick "$out/$name.png" -crop 800x1260+800+0 +repage -quality 95 "$dest/$name-mobile.webp"
    done
  done
done
cp "$dest/en-tokyo-night-anc.webp" integrations/omarchy/preview.webp
