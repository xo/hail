#!/bin/bash
# build.sh builds C tmux, the reference of the port (D104), from the checkout
# in upstream/tmux:
#
#   test/oracle/build.sh
#
# It builds the commit that docs/upstream/upstreams.tsv names: matched, or
# base while matched is empty. ORACLE_COMMIT names another commit. The build
# goes into test/.oracle/COMMIT, with the regression scripts of that commit
# beside it, and test/.oracle/current is a link to it. git ignores both.
#
# It needs git, autoconf, automake, pkg-config, bison, a C compiler, and the
# headers of libevent, ncurses, utf8proc and libpng.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
checkout=$root/upstream/tmux
[ -e "$checkout/.git" ] || {
	echo "build.sh: no checkout in $checkout. docs/TMUX-UPSTREAM.md says how to make it" >&2
	exit 1
}

commit=${ORACLE_COMMIT:-$(awk -F'\t' '$1 == "tmux" { print ($8 != "" ? $8 : $7) }' "$root/docs/upstream/upstreams.tsv")}
commit=$(git -C "$checkout" rev-parse --verify "$commit^{commit}")
dir=$root/test/.oracle/$commit

if [ ! -x "$dir/tmux" ]; then
	rm -rf "$dir"
	mkdir -p "$dir"
	git -C "$checkout" archive "$commit" | tar -x -C "$dir"
	(
		cd "$dir"
		{
			sh autogen.sh
			./configure --enable-images --enable-utf8proc
			make -j"${JOBS:-4}"
		} > build.log 2>&1 || {
			tail -n 30 build.log >&2
			echo "build.sh: the build failed. The log is $dir/build.log" >&2
			exit 1
		}
	)
fi
ln -sfn "$commit" "$root/test/.oracle/current"
echo "$dir/tmux: $("$dir/tmux" -V)"
