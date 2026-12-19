#!/usr/bin/env bash
# Assemble exactly one plugin, without dependencies on the source tree.
set -euo pipefail
cd "$(dirname "$0")/.."
dest=${1:-build/omarchy/io.github.alexali29.auricle}
mkdir -p "$(dirname "$dest")"
if [[ -e "$dest" || -L "$dest" ]]; then
  echo "Choose an unused export directory: $dest" >&2
  exit 1
fi
stage=$(mktemp -d "$(dirname "$dest")/.export.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
cp -R integrations/omarchy/. "$stage/"
cp LICENSE "$stage/"
for family in pro pro1 pro3 classic open open3 max; do
  mkdir -p "$stage/art/$family"
  src=ui/auricle_ui/products/$family
  if [[ $family == max ]]; then
    cp "$src/device.png" "$stage/art/$family/"
  else
    cp "$src"/{bud-left,bud-right,case-closed,case-left,case-right,case-open}.png "$stage/art/$family/"
  fi
done
if command -v omarchy-plugin-validate >/dev/null; then
  omarchy plugin validate "$stage"
fi
mv -T "$stage" "$dest"
echo "$dest"
