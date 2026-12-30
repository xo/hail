#!/bin/sh
# build-references.sh builds the pinned releases of the programs that the
# applets follow, into a folder outside the repository, by default
# /var/tmp/hail-refs/pinned:
#
#   contrib/build-references.sh [-C DIR] [NAME...]
#
# internal/cmd/appletgolden records only the answers of the release that
# applets/manifest.yaml pins (D51), and a system moves on to later releases.
# Put DIR/bin first on PATH, and then record:
#
#   TMPDIR=/dev/shm PATH=/var/tmp/hail-refs/pinned/bin:$PATH \
#     go run ./internal/cmd/appletgolden cat
#
# With no NAME, the script builds each program of the list below. It leaves a
# program that is there already. The test of applets/manifest.yaml compares
# the releases below with the manifest. The build needs a C compiler, make,
# xz and bzip2. It needs bison for iproute2, the headers of readline for bc,
# meson, ninja and the headers of libusb and libudev for usbutils, and cargo for
# inotify-tools. rsync needs the headers of xxHash, zstd, lz4, OpenSSL, libacl and libattr.
#
# Most programs are under the GPL. They are not part of hail, and the
# repository never holds them (rule 6 of AGENTS.md). The checksums below are
# of archives whose signature or published checksum was good on 2026-12-25, on
# 2026-12-29 for pv, and on 2026-12-30 for binutils, inotify-tools, parallel and
# rsync. entr publishes no checksum, so its line holds the one that the archive
# of its tag had on 2026-12-30.
set -eu

dir=/var/tmp/hail-refs/pinned
if [ "${1:-}" = -C ]; then
	dir=${2:?the option -C needs a folder}
	shift 2
fi
case $dir in
/*) ;;
*) dir=$PWD/$dir ;;
esac

gnu=https://ftpmirror.gnu.org
kernel=https://cdn.kernel.org/pub/linux/utils/net

# list has a line for each program: the name in the manifest, the release,
# the SHA-256 sum, and the URL of the archive.
list="
bc 1.08.2 ae470fec429775653e042015edc928d07c8c3b2fc59765172a330d3d87785f86 $gnu/bc/bc-1.08.2.tar.gz
binutils 2.47 154ab23b60070e8f27013c22977f1129425d67d1e8acd6e13010e617811e4cff $gnu/binutils/binutils-2.47.tar.xz
coreutils 9.13 10eecd69e248a3c78c8103acbedb28eaa40e8d411f0f2bc779ba1c016daa78f9 $gnu/coreutils/coreutils-9.13.tar.xz
cpio 2.15 937610b97c329a1ec9268553fb780037bcfff0dcffe9725ebc4fd9c1aa9075db $gnu/cpio/cpio-2.15.tar.bz2
diffutils 3.12 7c8b7f9fc8609141fdea9cece85249d308624391ff61dedaf528fcb337727dfd $gnu/diffutils/diffutils-3.12.tar.xz
entr 5.9 0ef2ce7db728167844a91904944cd07c7ccc6fd3041b849cad861224d106a845 https://github.com/eradman/entr/archive/refs/tags/5.9.tar.gz
findutils 4.11.0 bfd19cb06cc71f3352d567e90284d8cdac02ac89774bbeadf0b533b0c11432fd $gnu/findutils/findutils-4.11.0.tar.xz
gawk 5.4.1 07f6f7342b7febe4313fc2c2542ad93d64fe20ad8717200109f105a826f5fd37 $gnu/gawk/gawk-5.4.1.tar.xz
grep 3.12 2649b27c0e90e632eadcd757be06c6e9a4f48d941de51e7c0f83ff76408a07b9 $gnu/grep/grep-3.12.tar.xz
gzip 1.15 9aa0cc780dec156b8282844833b342ab7cb08c25d2cd9a1869cdd0df31deff48 $gnu/gzip/gzip-1.15.tar.xz
inotify-tools 4.26.318 73d10616ed8c9a635d3d7fe7bab9bde81083d545c8a945157e7c3aa184c750de https://github.com/inotify-tools/inotify-tools/releases/download/4.26.318/inotify-tools-4.26.318.tar.gz
iproute2 7.4.0 4aeec92e1997e8a01ed67dd3677f243dd8c4342f972e82e7cd57dfdad92ec250 $kernel/iproute2/iproute2-7.4.0.tar.xz
lz4 1.12.0 90da509d3f0e5d4c6457ab1046a32c986a8e0785ab899086df1cffbcc2220954 https://github.com/lz4/lz4/releases/download/v1.12.0/lz4-1.12.0.tar.gz
lsscsi 0.32 0a800e9e94dca2ab702d65d72777ae8cae078e3d74d0bcbed64ba0849e8029a1 https://sources.buildroot.net/lsscsi/lsscsi-0.32.tgz
ncompress 5.0 96ec931d06ab827fccad377839bfb91955274568392ddecf809e443443aead46 https://github.com/vapier/ncompress/archive/refs/tags/v5.0.tar.gz
parallel 20261122 95d3f68a482561c68fbc1a136b7e10098b7068493451b53380b322388403aa6f $gnu/parallel/parallel-20261122.tar.bz2
patch 2.8.1 3240c7959c5347c8ed347e3c4201c0337bf4240d5cf09d68889e58eeaba30e17 $gnu/patch/patch-2.8.1.tar.xz
pv 1.12.7 5326ed7ee95ef18039390c0b17891ac28985ac7c7a4235070fab767c1fe37bd8 https://codeberg.org/ivarch/pv/releases/download/v1.12.7/pv-1.12.7.tar.gz
rsync 3.5.3 5e7bf581746e89bceb8f07ee0737e8e507ce8502a939354a24da1411c4dc8446 https://download.samba.org/pub/rsync/src/rsync-3.5.3.tar.gz
sed 4.10 b8e72182b2ec96a3574e2998c47b7aaa64cc20ce000d8e9ac313cc07cecf28c7 $gnu/sed/sed-4.10.tar.xz
sharutils 4.15.2 2b05cff7de5d7b646dc1669bc36c35fdac02ac6ae4b6c19cb3340d87ec553a9a $gnu/sharutils/sharutils-4.15.2.tar.xz
sysstat 12.8.0 8aa2054c56c941ab30e1b14ad2e0076a7e6d6bf01f50e22d954885b8a7f9a679 https://github.com/sysstat/sysstat/archive/v12.8.0/sysstat-12.8.0.tar.gz
tar 1.35 4d62ff37342ec7aed748535323930c7cf94acf71c3591882b26a7ea50f3edc16 $gnu/tar/tar-1.35.tar.xz
time 1.10 e8c29fb4ab599d8478e41e8618f50db8aede9c90af27d0d2ef28ae50d5de09c3 $gnu/time/time-1.10.tar.gz
usbutils 020 20287d68fcd9ebb50a05ba0645a4af7583bd8dfc7307215ba121e4bc6d057aa1 https://cdn.kernel.org/pub/linux/utils/usb/usbutils/usbutils-020.tar.xz
which 2.26 758dc7d6fb44b9a2812a2884cacc6d19227dd3258d165357381a752cfa94f4b2 $gnu/which/which-2.26.tar.gz
"

jobs=$(getconf _NPROCESSORS_ONLN)

die() {
	echo "build-references.sh: $*" >&2
	exit 1
}

# compile NAME PREFIX builds the sources in the working directory, and
# installs them into the folder PREFIX.
compile() {
	name=$1
	prefix=$2
	set -- --prefix="$prefix"
	case $name in
	bc)
		# The variable history works only with readline.
		set -- "$@" --with-readline
		;;
	binutils)
		# A build of a system often lacks Mach-O and the processors of other
		# systems. The applets nm and size know them. The archive of 2.47 says that
		# it is under development, and then adds a date to its release.
		sed -i 's/^development=true/development=false/' bfd/development.sh
		./configure "$@" --enable-targets=all --disable-gas --disable-gdb --disable-gprofng \
			--disable-gold --disable-ld --disable-nls --disable-plugins --without-zstd
		make -j"$jobs" MAKEINFO=true all-binutils
		mkdir -p "$prefix/bin"
		cp binutils/readelf binutils/size "$prefix/bin/"
		cp binutils/nm-new "$prefix/bin/nm"
		return
		;;
	coreutils)
		# The applets kill and uptime follow other programs.
		set -- "$@" --enable-no-install-program=stdbuf,kill,uptime --with-openssl=no
		;;
	cpio | sharutils)
		# These sources are older than C23, where bool is a keyword and an
		# empty list of parameters means that there are none.
		CFLAGS="-O2 -std=gnu17 -fcommon -w"
		export CFLAGS
		;;
	tar)
		# The names of three functions of tar are in libacl since 2.4.
		set -- "$@" --without-posix-acls
		;;
	gzip)
		# The scripts of gzip keep the path of the grep that configure
		# finds, and grep then names itself by that path.
		set -- "$@" GREP=grep
		;;
	entr)
		./configure
		make -j"$jobs" entr
		mkdir -p "$prefix/bin"
		cp entr "$prefix/bin/"
		return
		;;
	inotify-tools)
		# Cargo.lock holds the checksums of the crates that cargo fetches.
		CARGO_HOME=$PWD/cargo cargo build --release --locked --bin inotifywait
		mkdir -p "$prefix/bin"
		cp target/release/inotifywait "$prefix/bin/"
		return
		;;
	iproute2)
		./configure
		make -j"$jobs" SUBDIRS="lib ip misc"
		mkdir -p "$prefix/bin"
		cp ip/ip misc/ss "$prefix/bin/"
		return
		;;
	lz4)
		make -j"$jobs" -C programs lz4
		make -C programs PREFIX="$prefix" install
		return
		;;
	ncompress)
		make PREFIX="$prefix" CFLAGS="-O2 -std=gnu89 -w" install_core
		return
		;;
	rsync)
		# The archive holds the manuals, so nothing makes them again.
		set -- "$@" --with-included-popt --disable-md2man --enable-xxhash --enable-zstd --enable-lz4
		;;
	sysstat)
		# The other programs need folders of the system for their data.
		./configure "$@" --disable-nls --disable-file-attr
		make -j"$jobs" iostat mpstat
		mkdir -p "$prefix/bin"
		cp iostat mpstat "$prefix/bin/"
		return
		;;
	usbutils)
		meson setup build
		meson compile -C build lsusb
		mkdir -p "$prefix/bin"
		cp build/lsusb "$prefix/bin/"
		return
		;;
	esac
	./configure "$@" && make -j"$jobs" && make install || return 1
	case $name in
	gawk)
		# Without MPFR, gawk 5.4.1 prints 0 for an empty element of an array.
		if ! "$prefix/bin/gawk" --version | grep -q MPFR; then
			echo "gawk needs the headers of MPFR, which are in libmpfr-dev on Debian and Ubuntu"
			return 1
		fi
		;;
	gzip)
		# The applet uncompress follows ncompress.
		rm "$prefix/bin/uncompress"
		;;
	esac
}

# build NAME RELEASE SUM URL fetches, checks and builds one program.
build() {
	prefix=$dir/$1-$2
	if [ -e "$prefix/.built" ]; then
		echo "$prefix is already there"
	else
		work=$(mktemp -d "$dir/build.XXXXXX")
		archive=$work/$(basename "$4")
		curl -fsSL -o "$archive" "$4" || die "cannot fetch $4"
		[ "$(sha256sum "$archive" | cut -d' ' -f1)" = "$3" ] || die "the checksum of $4 is wrong"
		tar -xf "$archive" -C "$work"
		(cd "$work/$1-$2" && compile "$1" "$prefix") > "$work/log" 2>&1 < /dev/null ||
			die "the build of $1 $2 failed, see $work/log"
		# A build that stopped leaves no mark, so the next run repeats it.
		touch "$prefix/.built"
		rm -rf "$work"
		echo "built $1 $2 into $prefix"
	fi
	for p in "$prefix"/bin/*; do
		ln -sf "$p" "$dir/bin/"
	done
}

mkdir -p "$dir/bin"
names=" $* "
for name in "$@"; do
	case $list in
	*"
$name "*) ;;
	*) die "no program $name in the list" ;;
	esac
done
echo "$list" | while read -r name release sum url; do
	[ -n "$name" ] || continue
	case $names in
	"  " | *" $name "*) build "$name" "$release" "$sum" "$url" ;;
	esac
done
