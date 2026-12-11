#!/bin/sh
# fetch-applet-sources.sh fetches the pinned releases of GNU coreutils,
# BusyBox, toybox and icdiff into a folder outside the repository, by default
# /var/tmp/hail-suites:
#
#   contrib/fetch-applet-sources.sh [DIR]
#
# The test of applets/manifest.yaml then reads the names of the commands
# from their sources (W80):
#
#   HAIL_COREUTILS_SRC=DIR/coreutils-9.12 HAIL_BUSYBOX_SRC=DIR/busybox-1.38.0 \
#     HAIL_TOYBOX_SRC=DIR/toybox-0.8.15 go test ./applets
#
# The test suites of the releases test the applets later (W87). The
# sources of coreutils and BusyBox are under the GPL, toybox is under the
# 0BSD license, and icdiff is under the PSF license. They are not part of
# hail, and the repository never
# holds them (rule 6 of AGENTS.md). docs/APPLETS.md names
# the pinned releases, and the checksums below are of those archives.
set -eu

dir=${1:-/var/tmp/hail-suites}

coreutils=9.12
coreutils_sum=a480198559733e9b3da999e90543ac6f888a2caa544d8d664c5a1f17e528e210
busybox=1.38.0
busybox_sum=34f9ea6ff8636f2c9241153b9114eefa9e65674a45318ae1ef95bb5f31c53bb2
toybox=0.8.15
toybox_sum=44e2bab43dfe2c171743297631ce558c6d9ed38b87a66fd751cef617574b375e
# icdiff is the reference of the applets icdiff and git-icdiff, and its
# test.sh is their suite (W133). The archive is the one that GitHub makes of
# the tag release-2.0.10, at commit e8dd4a30.
icdiff=2.0.10
icdiff_sum=0db463ddf9006c671170022cae2ce6ef101b0da6329ab59ae90a534ef57fea5e

# fetch URL SUM NAME fetches the archive at URL, checks its SHA-256 sum,
# and unpacks it into DIR/NAME.
fetch() {
	url=$1
	sum=$2
	name=$3
	if [ -d "$dir/$name" ]; then
		echo "$dir/$name is already there"
		return
	fi
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/hail-applets-fetch.XXXXXX")
	archive=$tmp/$(basename "$url")
	curl -fsSL -o "$archive" "$url"
	if [ "$(sha256sum "$archive" | cut -d' ' -f1)" != "$sum" ]; then
		echo "fetch-applet-sources.sh: the checksum of $url is wrong" >&2
		rm -rf "$tmp"
		exit 1
	fi
	mkdir "$tmp/src"
	tar -xf "$archive" -C "$tmp/src"
	if [ ! -d "$tmp/src/$name" ]; then
		echo "fetch-applet-sources.sh: the archive holds no folder $name" >&2
		rm -rf "$tmp"
		exit 1
	fi
	mkdir -p "$dir"
	mv "$tmp/src/$name" "$dir/$name"
	rm -rf "$tmp"
	echo "fetched $name into $dir/$name"
}

fetch "https://ftp.gnu.org/gnu/coreutils/coreutils-$coreutils.tar.xz" "$coreutils_sum" "coreutils-$coreutils"
fetch "https://busybox.net/downloads/busybox-$busybox.tar.bz2" "$busybox_sum" "busybox-$busybox"
fetch "https://landley.net/toybox/downloads/toybox-$toybox.tar.gz" "$toybox_sum" "toybox-$toybox"
fetch "https://github.com/jeffkaufman/icdiff/archive/refs/tags/release-$icdiff.tar.gz" "$icdiff_sum" "icdiff-release-$icdiff"
