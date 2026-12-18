#!/bin/bash
# Build all formats from one staged install, without changing the host.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$1
debarch=$2
arch=$3
: "${APPIMAGE_RUNTIME:?provide a verified type-2 runtime}"
case "$arch" in
    x86_64) machine="Advanced Micro Devices X86-64" ;;
    aarch64) machine=AArch64 ;;
    *) echo "Unsupported architecture: $arch" >&2; exit 1 ;;
esac
stage=$PWD/build/deb-v2
for elf in "$APPIMAGE_RUNTIME" "$stage"/usr/bin/{auricled,auricle-agent,auricle-desktop}; do
    LC_ALL=C readelf -h "$elf" | grep -F 'Machine:' | grep -F "$machine" ||
        { echo "Expected $arch in $elf" >&2; exit 1; }
done

tmp=$(mktemp -d "$PWD/build/packages.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp"/{out,rpm/stage,arch}
cp "build/auricle_${version}_${debarch}.deb" "$tmp/out/"
cp -a "$stage/usr" "$tmp/rpm/stage/"
tools=()
if [[ $(uname -m) != "$arch" ]]; then
    strip=$(command -v llvm-strip)
    objdump=$(command -v llvm-objdump)
    tools=(--define "__strip $strip" --define "__objdump $objdump")
fi
rpmbuild -bb "${tools[@]}" --target "$arch" --define "_dbpath $tmp/rpm/db" \
    --define "_topdir $tmp/rpm" --define "dist %{nil}" packaging/auricle.spec
cp "$tmp/rpm/RPMS/$arch/auricle-$version-1.$arch.rpm" "$tmp/out/"

cp packaging/PKGBUILD "$tmp/arch/"
(
    cd "$tmp/arch"
    AURICLE_STAGE="$stage" PKGEXT=.pkg.tar.zst PKGDEST="$tmp/out" CARCH="$arch" \
        makepkg --nodeps --noconfirm
)
test -s "$tmp/out/auricle-$version-1-$arch.pkg.tar.zst"
scripts/build-appimage.sh "$stage/usr/bin/auricle-desktop" "$arch"
cp "build/Auricle-$arch.AppImage" "$tmp/out/Auricle-$version-$arch.AppImage"
mkdir -p build/release
cp "$tmp"/out/* build/release/
