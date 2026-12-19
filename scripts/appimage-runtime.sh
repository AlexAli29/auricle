#!/bin/sh
# Fetch a fixed upstream binary, and reject replacement downloads.
set -eu
arch=$(uname -m)
case $arch in
  x86_64)  id=657374641; digest=617aa77314d57c8b8e4fae9c3f0b35af7b30d5529cb69e98f64f92510ed98a46 ;;
  aarch64) id=657373827; digest=9a72a744d221576c9347ec074243acc5c3c7568896b12714e0e82e9f0bf47900 ;;
  *) echo "Unsupported runtime architecture $arch" >&2; exit 1 ;;
esac
mkdir -p build
runtime=$(mktemp build/runtime.XXXXXXXX)
trap 'rm -f "$runtime"' EXIT
if ! curl -fsSL --retry 3 -H 'Accept: application/octet-stream' \
    "https://api.github.com/repos/AppImage/type2-runtime/releases/assets/$id" -o "$runtime"; then
    # Shared builders can exhaust the anonymous API quota. The release URL
    # can change its payload, so both routes must pass the same pinned hash.
    curl -fsSL --retry 3 \
        "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-$arch" -o "$runtime"
fi
echo "$digest  $runtime" | sha256sum --check --status
mv "$runtime" "build/runtime-$arch"
