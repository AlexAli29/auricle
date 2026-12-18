#!/bin/sh
# Bundle the client only. Systemd services must outlive the AppImage mount.
set -eu
cd "$(dirname "$0")/.."
runtime=${APPIMAGE_RUNTIME:?Set APPIMAGE_RUNTIME to a verified AppImage type-2 runtime for the target}
desktop=${1:-desktop/target/release/auricle-desktop}
arch=${2:-$(uname -m)}
out="build/Auricle-$arch.AppImage"
stage=$(mktemp -d build/AppDir.XXXXXX)
trap 'rm -rf "$stage"' EXIT
install -Dm755 "$desktop" "$stage/usr/bin/auricle-desktop"
ln -s usr/bin/auricle-desktop "$stage/AppRun"
cp data/dev.auricle.Desktop.desktop "$stage/"
cp data/icons/dev.auricle.Auricle.svg "$stage/"
ln -s dev.auricle.Auricle.svg "$stage/.DirIcon"
install -Dm644 LICENSE "$stage/usr/share/licenses/auricle/LICENSE"
install -Dm644 build/THIRD_PARTY.txt "$stage/usr/share/licenses/auricle/THIRD_PARTY.txt"
mksquashfs "$stage" "$stage.squashfs" -noappend -no-progress -all-root -comp zstd
cat "$runtime" "$stage.squashfs" >"$out"
rm "$stage.squashfs"
chmod +x "$out"
