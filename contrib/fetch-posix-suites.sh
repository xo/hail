#!/bin/bash
# fetch-posix-suites.sh fetches the POSIX test suites that
# internal/cmd/compat runs, each at a pinned commit, into a folder outside
# the repository:
#
#   contrib/fetch-posix-suites.sh [DIR]
#
# DIR is /var/tmp/hail-suites by default. The suites are the tests of yash
# (GPLv2), the shell tests of smoosh (MIT) and modernish (ISC). The
# repository never holds a file of them. CONTRIBUTING.md says how to run
# them.
#
# The script makes DIR/yash, DIR/smoosh and DIR/modernish. It refuses an
# archive whose SHA-256 is not the pinned one. It writes the commit into the
# file .hail-pin of each folder, and the harness refuses a folder of another
# commit. Where a C compiler is on the path, it builds the helper programs
# of the tests, as the make files of the suites do. A test that needs a
# missing helper is skipped or fails under every shell alike.
#
# Each pin here must be the same as in internal/compat (YashPin, SmooshPin
# and ModernishPin).
set -euo pipefail

dir=${1:-/var/tmp/hail-suites}

# fetch NAME REPOSITORY COMMIT SHA256 fetches the archive of the commit of
# the repository on GitHub into DIR/NAME.
fetch() {
	local name=$1 repo=$2 commit=$3 sum=$4
	local dest=$dir/$name
	if [ -f "$dest/.hail-pin" ] && [ "$(cat "$dest/.hail-pin")" = "$commit" ]; then
		echo "$dest is at $commit"
		return
	fi
	local tmp
	tmp=$(mktemp -d "$dir/.fetch-$name-XXXXXX")
	curl -fsSL -o "$tmp/archive.tar.gz" "https://codeload.github.com/$repo/tar.gz/$commit"
	local got
	got=$(sha256sum "$tmp/archive.tar.gz" | cut -d' ' -f1)
	if [ "$got" != "$sum" ]; then
		echo "error: the archive of $repo at $commit has the SHA-256 $got, and the pin is $sum" >&2
		rm -rf "$tmp"
		exit 1
	fi
	mkdir "$tmp/src"
	tar -xzf "$tmp/archive.tar.gz" -C "$tmp/src" --strip-components=1 --no-same-owner
	printf '%s\n' "$commit" > "$tmp/src/.hail-pin"
	rm -rf "$dest"
	mv "$tmp/src" "$dest"
	rm -rf "$tmp"
	echo "fetched $repo at $commit into $dest"
}

# build OUT SOURCE compiles one helper program of a suite.
build() {
	if [ -x "$1" ]; then
		return
	fi
	if ! command -v cc > /dev/null; then
		echo "warning: no cc on the path, so $1 is not built" >&2
		return
	fi
	cc -O -o "$1" "$2"
}

mkdir -p "$dir"

# The release 2.61 of yash.
fetch yash magicant/yash 519475a68692ba3c375e40a62a39b2b48d4a431f \
	b651a04bccafa20a1e730f73fd86c707dc1a0322ed08b135fe52665f5ca897a2
# The last commit of smoosh on its main branch, on 2026-11-30.
fetch smoosh mgree/smoosh cc67dbe6a4953e51431997eac025b5e3f46c3d2d \
	3c666e8b986491728095232db41920d0f2b2d04bfa935b94077357a6755a20e0
# The release 0.16.5 of modernish.
fetch modernish modernish/modernish bcbcab32698d717fd2b72f15646c638e19cc82e2 \
	42a0e164ba92e5382958f088a1622a4c519db1ef209ba78b7d1986ab7084b3c7

# The tests of yash run checkfg to find whether they have a terminal of
# their own.
build "$dir/yash/tests/checkfg" "$dir/yash/tests/checkfg.c"
# Some shell tests of smoosh run these programs from $TEST_UTIL.
for p in argv fds getenv readdir; do
	build "$dir/smoosh/tests/util/$p" "$dir/smoosh/tests/util/$p.c"
done
