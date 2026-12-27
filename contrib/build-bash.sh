#!/bin/sh
# build-bash.sh builds the release of GNU bash that docs/PORT.md pins, with
# its official patches, into a folder outside the repository:
#
#   contrib/build-bash.sh [DIR]
#
# DIR is /var/tmp/hail-bash by default. The script makes DIR/bash-5.3.20. It
# holds the sources, the program bash, the helper programs of the tests of
# bash, and the folder install. The script leaves a build that is there
# already.
#
# bash is under the GPLv3. It is not part of hail, and the repository never
# holds a file of it (D8). The script refuses a file whose SHA-256 is not the
# one below. The signatures of the archive and of each patch were good on
# 2026-12-27 (docs/PORT.md).
#
# The release and the level here must be the same as PinnedBash in
# internal/compat/golden.go. The build needs curl, patch, make and a C
# compiler.
set -eu

release=5.3
level=20
url=https://ftp.gnu.org/gnu/bash

# sums has a line for each file: its SHA-256, and its path under url. The
# patches are in the order in which they apply.
sums="
0d5cd86965f869a26cf64f4b71be7b96f90a3ba8b3d74e27e8e9d9d5550f31ba bash-5.3.tar.gz
1f608434364af86b9b45c8b0ea3fb3b165fb830d27697e6cdfc7ac17dee3287f bash-5.3-patches/bash53-001
e385548a00130765ec7938a56fbdca52447ab41fabc95a25f19ade527e282001 bash-5.3-patches/bash53-002
f245d9c7dc3f5a20d84b53d249334747940936f09dc97e1dcb89fc3ab37d60ed bash-5.3-patches/bash53-003
9591d245045529f32f0812f94180b9d9ce9023f5a765c039b852e5dfc99747d0 bash-5.3-patches/bash53-004
cca1ef52dbbf433bc98e33269b64b2c814028efe2538be1e2c9a377da90bc99d bash-5.3-patches/bash53-005
29119addefed8eff91ae37fd51822c31780ee30d4a28376e96002706c995ff10 bash-5.3-patches/bash53-006
c0976bbfffa1453c7cfdd62058f206a318568ff2d690f5d4fa048793fa3eb299 bash-5.3-patches/bash53-007
097cd723cbfb8907674ac32214063a3fd85282657ec5b4e544d2c0f719653fb4 bash-5.3-patches/bash53-008
eee30fe78a4b0cb2fe20e010e00308899cfc613e0774ebb3c8557a1552f24f8c bash-5.3-patches/bash53-009
cf76f1cce2ea300c18bff9f002d21f280cc931acd17c28518110b93fe6e72569 bash-5.3-patches/bash53-010
0298df8f5ea2a31d3be43ed7d269c5b3c7c342dd5b570bea7f64d66dcbbe7531 bash-5.3-patches/bash53-011
d71379b39bebaedaf123414414e77fb458a0a43b9ad3116594c6df7ca6754573 bash-5.3-patches/bash53-012
042f9cda967e24bf4211944697441e93d06ff42b4b998629a98a1b249279f200 bash-5.3-patches/bash53-013
bd4360b401d38507e358783dcad8536a99c6789f0d3a5bd0cfb8c4a34144696c bash-5.3-patches/bash53-014
55b79ceee2fc27f6767eed697e939a7eb2fe2a28c01556bd75f18d581014f46e bash-5.3-patches/bash53-015
9ea29b266b7d24cb34d0ff3f1c4631e4d527bfe2d1ef15d17cdb924bf31ef767 bash-5.3-patches/bash53-016
443b927b45c1558ca72052410f8b8f6e5152b617ed707061a2781d4375b0d1c3 bash-5.3-patches/bash53-017
ae715d76c50341d7d7095e9a8d2eeed1ca9546152c2ac7289206f90cf30ac697 bash-5.3-patches/bash53-018
a25c581e4d0057dea3833918438a930e2e86ee4c6dc17fe15267b7f04cbc4e3d bash-5.3-patches/bash53-019
df217ed3a9122aa2286d9b67bbe348661b6a9db262b580c29150dae55d532896 bash-5.3-patches/bash53-020
"

dir=${1:-/var/tmp/hail-bash}
mkdir -p "$dir"
dir=$(cd "$dir" && pwd)
dest=$dir/bash-$release.$level

if [ -x "$dest/install/bin/bash" ]; then
	echo "$dest is already built"
	exit 0
fi
if [ -e "$dest" ]; then
	echo "build-bash.sh: $dest is there, and holds no finished build. Remove it first." >&2
	exit 1
fi

tmp=$(mktemp -d "$dir/.build-bash-XXXXXX")
trap 'rm -rf "$tmp"' EXIT
echo "$sums" | while read -r sum path; do
	[ -n "$sum" ] || continue
	file=$tmp/${path##*/}
	curl -fsSL --retry 3 -o "$file" "$url/$path"
	echo "$sum  $file" | sha256sum -c --quiet - || {
		echo "build-bash.sh: $url/$path does not have the pinned SHA-256" >&2
		exit 1
	}
	case $path in
	*.tar.gz) tar -xzf "$file" -C "$tmp" --no-same-owner ;;
	*) patch -s -p0 -d "$tmp/bash-$release" <"$file" ;;
	esac
done

# bash keeps the path of its prefix, so the sources move before the build.
mv "$tmp/bash-$release" "$dest"
cd "$dest"
jobs=$(getconf _NPROCESSORS_ONLN)
./configure --prefix="$dest/install" -q
make -s -j"$jobs"
make -s recho zecho printenv xcase
make -s install
echo "built bash $release.$level in $dest"
